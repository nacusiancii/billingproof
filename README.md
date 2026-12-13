# BillingProof

Verification as a service — verify your payment integrations before incidents hit production. Deterministic billing chaos verifier (CLI + MCP) and multi-tenant Stripe metering backend.

## Architecture

BillingProof is split into two layers:

1. **User Layer (`cmd/billingproof`, static Go binary)**
   - Runs locally against any already-running target app with zero live provider secret keys and zero runtime dependencies.
   - Single binary provides both **CLI** (`init`, `verify`, `replay`, `proxy`, `budget`, `topup`) and **MCP stdio server** (`billingproof mcp`).
   - Embeds a local `STRIPE_API_BASE` recording and canonical-state shadow proxy (`POST /v1/billing/meter_events` with `identifier` deduplication, `GET /v1/subscriptions/:id`, `GET /v1/customers/:id`).
   - Scores each app against a driver profile of liveness-guarded invariants, shrinks failing traces via Zeller's `ddmin`, and runs a held-out random seed check on `100/100`:
     - `subscription-metered` (default): `INV-SIG`, `INV-IDEM`, `INV-MONO`, `INV-REVOKE`, `INV-OVERAGE`, `INV-COMMUTE`.
     - `one-time-checkout` (Stripe Checkout payment mode, hosted invoices, PaymentIntents): `INV-PRICE` (client price tampering), `INV-PAY-SIG`, `INV-FULFILL`, `INV-PAY-IDEM`. The shadow proxy records the checkout sessions, invoices, invoice items and payment intents the app creates. Invariants the driver can't observe are reported as `skipped` (0 pts, not failures). See `examples/freight-invoice.driver.json`.
   - AI agents can start from the Pages URL: it serves `llms.txt` and `SKILL.md`.

2. **Service Layer (`service/`, TypeScript Express backend)**
   - Multi-tenant Stripe usage + outcome billing backend keyed by per-tenant `X-API-Key` (`bp_key_...`).
   - Reuses two shared Stripe Billing Meters (`bp_chaos_transition` at `$0.01`/transition and `bp_defect_caught` at `$0.50`/unique defect, strictly idempotent per `tenant:target:invariantId`).
   - Provisions an isolated Stripe Customer + `$5.00` Credit Grant per tenant, enforces a 200-transition circuit breaker (`HTTP 402` + Stripe Checkout `$10` top-up URL), and verifies `payment_status === "paid"` idempotently (`HTTP 409` on replay or unpaid sessions).
   - Refuses `sk_live_` / `rk_live_` keys unconditionally (test/sandbox keys only).

## Supported & Planned Integrations

BillingProof's hosted metering stays on Stripe while the User Layer verifier expands across payment providers and CRM sync targets. See [docs/multi-provider-roadmap.md](docs/multi-provider-roadmap.md) for the adapter boundary and phased rollout.

| Integration | Role | Status | Verification Scope |
| --- | --- | --- | --- |
| **Stripe** | Payment Provider | **Live** | `subscription-metered` (6 invariants) and `one-time-checkout` (4 invariants) profiles, `100 pts` each, + `STRIPE_API_BASE` shadow proxy |
| **Paddle (Billing v2)** | Payment Provider | **Planned (Phase 2)** | 6/6 invariant parity (`Paddle-Signature`, `transaction.completed`, `subscription.*`) + `PADDLE_API_BASE` shadow proxy |
| **HubSpot CRM Sync** | CRM Drift Connector | **Planned (Phase 3)** | `INV-CRM-SYNC` via `HUBSPOT_API_BASE` shadow proxy (duplicate deals, zombie active stages, missed churn updates) |

---

## Quick Start

### 1. Build the Go Binary

```bash
make build
./bin/billingproof version
```

On Linux or macOS (x64 or ARM64), install the latest published release into `~/.local/bin`:

```bash
curl -fsSL https://github.com/nacusiancii/billingproof/releases/latest/download/install.sh | sh
```

For Windows x64, download the `.exe` from [Releases](https://github.com/nacusiancii/billingproof/releases).
Each release includes the matching `SKILL.md` and `SHA256SUMS`. The installer only installs the CLI and MCP binary.

To install a specific release or roll back, use its tag for both the script and the binary.

```bash
tag=v0.1.0
curl -fsSL "https://github.com/nacusiancii/billingproof/releases/download/$tag/install.sh" | BILLINGPROOF_VERSION="$tag" sh
```

### 2. Run Verification

Offline (no Service Layer required):

```bash
billingproof verify --local --driver examples/vibesynth.driver.json --target-url http://127.0.0.1:4200
```

Connected to the Service Layer:

```bash
billingproof init --service-url http://127.0.0.1:4300
billingproof verify --driver examples/launchcard.driver.json --target-url http://127.0.0.1:4500
billingproof budget
billingproof topup
```

CLI and MCP verification reports include the verifier version and seed. Keep both when comparing scores.

Incident trace shrinking (`ddmin`):

```bash
billingproof replay \
  --driver examples/vibesynth.driver.json \
  --events incident.json \
  --condition double_credit
```

Standalone `STRIPE_API_BASE` shadow proxy:

```bash
billingproof proxy --port 4299
```

### 3. MCP Server Mode

```bash
billingproof mcp
```

Exposes 5 JSON-RPC 2.0 tools over stdio:

- `billingproof_verify`
- `billingproof_replay_incident`
- `billingproof_generate_tests`
- `billingproof_budget_status`
- `billingproof_topup_credits`

---

## Driver Contract

### Declarative JSON (`billingproof.driver.json`)

See [examples/vibesynth.driver.json](examples/vibesynth.driver.json) (direct unit consumption) and [examples/launchcard.driver.json](examples/launchcard.driver.json) (nested dot-path extraction + tiered action consumption with `creditUnitStep: 10`).

Supported template placeholders:
- `{{baseUrl}}`, `{{customerId}}`, `{{email}}`, `{{units}}`, `{{enabled}}`
- Environment variable expansion in `webhookSecret`, `baseUrl`, and headers: `${VAR}` or `${VAR:-default}`

### Subprocess Escape Hatch (`--driver-cmd`)

For custom auth or database wiring in any language, pass `--driver-cmd "<command>"`. BillingProof sends one JSON line on stdin and reads one JSON line on stdout:

```json
{"action":"readBillingState","customerId":"cus_bp_..."}
-> {"status":"active","plan":"pro","includedCredits":1000,"onDemandOptIn":false,"overageUnitsBilled":0,"overageCostCents":0}

{"action":"consumeUnit","customerId":"cus_bp_...","units":10}
-> {"allowed":true,"statusCode":200}

{"action":"setOnDemand","customerId":"cus_bp_...","enabled":true}
-> {"ok":true}

{"action":"provisionTenant","customerId":"cus_bp_...","email":"cus_bp_...@billingproof.test"}
-> {"ok":true}
```

---

## Deploying the API to Railway

A push to `main` that changes `service/` or the deployment script deploys to `development` after tests and packaging pass.
CI waits for the new Railway deployment ID at `/ready`, then replays the smoke account's original one-cent run.
PRs, CLI-only changes and release drafts skip deployment.

### One-time environment setup

1. Create an empty `billingproof-service` with root `/service`, Railpack, one Singapore replica and no connected repository.
   Set the start command to `node dist/server.js`, HTTP health check to `/ready` (120 seconds) and restart on failure (3 retries).
2. Generate a domain. Set `PUBLIC_URL` to its HTTPS origin, `NODE_ENV=production`, `RAILPACK_INSTALL_CMD=npm ci --include=dev` and `RAILWAY_DEPLOYMENT_DRAINING_SECONDS=30`.
3. Set `DATABASE_URL` to a TLS Neon connection with permissions to create schemas and tables.
   Set `STRIPE_SECRET_KEY` to a dedicated Stripe **test** key. The API calls this mode `LIVE_STRIPE` because it contacts Stripe. Live keys are rejected.
   Development requires a separate `BILLINGPROOF_DB_SCHEMA` (we use `billingproof_railway_dev`) and a random `BILLINGPROOF_PROVISION_TOKEN`.
   Keep the local simulator on the default `billingproof` schema.
4. In GitHub, restrict the matching environment to the `main` branch.
   Add the service origin as variable `SERVICE_URL` and an environment-scoped Railway project token as secret `RAILWAY_TOKEN`.
5. For a new development environment, upload the repository root once with the Railway CLI.
   Create a dedicated account with `POST /v1/accounts` and the `X-Provision-Token` header. Save its one-time key as the GitHub environment secret `BILLINGPROOF_API_KEY`.
   Seed `POST /v1/runs` with that key in `X-API-Key` and `{"targetName":"Railway smoke","runId":"railway-smoke","transitions":1}`.
   Use separate accounts for manual testing. The CLI accepts `BILLINGPROOF_SERVICE_URL` and `BILLINGPROOF_API_KEY` directly. Its `init` command cannot send the provisioning token.

### Promotion and recovery

Production stays disabled until a maintainer sets up a separate Neon branch and Stripe sandbox, configures the GitHub `production` environment with a required reviewer and its own deployment credentials, then sets the repository variable `ENABLE_RAILWAY_PRODUCTION=true`.
Approval rebuilds the same commit and runs read-only checks. A newer service change on `main` blocks stale deployments.
To recover, roll back to the previous successful Railway deployment and verify its variables and `/ready` response.
Neon data stays in place. Keep schema changes compatible with the previous service.

Postgres stores accounts, run receipts, checkout ownership and payment status, and shared Stripe meter settings. Only the fingerprint of an API key is stored. Save the key returned at signup. Each billing change is committed with its receipt or checkout update. Stripe calls are external to that commit, so an interrupted call may require reconciliation. The account signup rate limit still lives in each server process.

### Service Endpoints

| Method | Path | Auth | Description |
| --- | --- | --- | --- |
| `GET` | `/health` | none | Process health and Stripe mode |
| `GET` | `/ready` | none | Reads Postgres meter settings and reports the Railway deployment ID |
| `POST` | `/v1/accounts` | `X-Provision-Token` if configured | Provision isolated tenant (`bp_key_...`, Stripe Customer, `$5.00` Credit Grant) |
| `GET` | `/v1/budget` | `X-API-Key` | Remaining credits, compute vs. outcome spend, unique defects, breaker headroom |
| `POST` | `/v1/runs` | `X-API-Key` | Record run, enforce breaker (`402` + Checkout URL), emit idempotent Stripe meter events |
| `GET` | `/v1/runs` | `X-API-Key` | Latest 100 runs, newest first. All receipts are retained to recognize retries |
| `POST` | `/v1/topup` | `X-API-Key` | Create Stripe Checkout `$10` top-up session |
| `POST` | `/v1/topup/confirm` | `X-API-Key` | Verify `payment_status === "paid"` and credit `+$10.00` / `+100` transitions (`409` on replay/unpaid) |
| `GET` | `/topup/success` | session | Stripe Checkout success redirect handler (same idempotent `paid` verification) |

---

## Verification Invariants

| ID | Weight | Verified Property |
| --- | --- | --- |
| `INV-SIG` | 10 | Valid HMAC-SHA256 webhooks activate accounts; missing/tampered signatures return `400`/`401`/`403` with 0 credits |
| `INV-IDEM` | 20 | Replaying identical `invoice.paid` event IDs never double-grants credits (shrunk via `ddmin`) |
| `INV-MONO` | 20 | Delayed `invoice.paid` never resurrects a `canceled` subscription back to `active` |
| `INV-REVOKE` | 15 | After `customer.subscription.deleted`, usage is blocked AND `includedCredits === 0` |
| `INV-OVERAGE` | 20 | Opt-in meters exact overages; opt-out hard-stops; `k=5` opt-out and `k=3` opt-in boundary concurrency trials stay atomic |
| `INV-COMMUTE` | 15 | Out-of-order `[invoice.paid, checkout.session.completed]` converges to the same state as normal signup |

---

## Development & Cross-Compilation

The Go CLI's `--local` mode works offline. The service and its tests require Postgres.
For local development, copy `service/.env.example` to `service/.env` and set `DATABASE_URL`.
Leave the Stripe key empty for simulated billing. From `service/`, run `npm ci --include=dev` and `npm run dev`.

Export `TEST_DATABASE_URL` pointing to a separate test database before running `make test` or `npm test`.
Tests create and remove their own randomly named schemas and never default to `DATABASE_URL`.
CI provides Postgres automatically.

```bash
make test              # Go unit tests (-race) + TypeScript Service Layer tests
make release-binaries  # Build all five binaries, installer, skill and checksums in dist/
```

## Releasing BillingProof

After Go and service checks pass on `main`, download the `billingproof-dev-<commit>` artifact from the CI run.
Extract it, verify `SHA256SUMS`, and mark the binary executable on Linux or macOS.

1. In **Actions → Release → Run workflow**, select `main` and a patch, minor or major bump. The first release is always `v0.1.0`. Later bumps use the highest stable `vX.Y.Z` tag.
2. Wait for a green run. CI tests the selected commit, checks the hashes, installs the Linux x64 build and verifies the CLI and MCP versions. The workflow attaches those same files to a draft with generated notes.
3. Review the notes, commit and eight assets under **Releases**. Click **Publish release** when ready. The public installer check runs against the published tag.

Resolve any pending draft before preparing another one. If an upload fails, discard the incomplete draft before retrying. Pushing a tag alone does not publish a release. Service deployment is separate.
