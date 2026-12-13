# BillingProof

Deterministic Stripe billing chaos verifier and multi-tenant Stripe metering backend.

## Architecture

BillingProof is split into two layers:

1. **User Layer (`cmd/billingproof`, static Go binary)**
   - Runs locally against any already-running target app with zero Stripe secret keys and zero runtime dependencies.
   - Single binary provides both **CLI** (`init`, `verify`, `replay`, `proxy`, `budget`, `topup`) and **MCP stdio server** (`billingproof mcp`).
   - Embeds a local `STRIPE_API_BASE` recording and canonical-state shadow proxy (`POST /v1/billing/meter_events` with `identifier` deduplication, `GET /v1/subscriptions/:id`, `GET /v1/customers/:id`).
   - Verifies 6 liveness-guarded invariants (`INV-SIG`, `INV-IDEM`, `INV-MONO`, `INV-REVOKE`, `INV-OVERAGE`, `INV-COMMUTE`), shrinks failing traces via Zeller's `ddmin`, and runs a held-out random seed check on `100/100`.

2. **Service Layer (`service/`, TypeScript Express backend)**
   - Multi-tenant Stripe usage + outcome billing backend keyed by per-tenant `X-API-Key` (`bp_key_...`).
   - Reuses two shared Stripe Billing Meters (`bp_chaos_transition` at `$0.01`/transition and `bp_defect_caught` at `$0.50`/unique defect, strictly idempotent per `tenant:target:invariantId`).
   - Provisions an isolated Stripe Customer + `$5.00` Credit Grant per tenant, enforces a 200-transition circuit breaker (`HTTP 402` + Stripe Checkout `$10` top-up URL), and verifies `payment_status === "paid"` idempotently (`HTTP 409` on replay or unpaid sessions).
   - Refuses `sk_live_` / `rk_live_` keys unconditionally (test/sandbox keys only).

---

## Quick Start

### 1. Build the Go Binary

```bash
make build
./bin/billingproof version
```

Or install a published release:

```bash
curl -fsSL https://raw.githubusercontent.com/nacusiancii/billingproof/main/install.sh | sh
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

## Service Layer Deployment (Render Free Web Service)

`render.yaml` configures `service/` for Render's Free Node Web Service:

- Root directory: `service`
- Build command: `npm ci --include=dev && npm run build`
- Start command: `npm start`
- Health check: `GET /health`
- Required environment variables:
  - `DATABASE_URL` (Postgres connection string, including TLS settings for Neon)
  - `STRIPE_SECRET_KEY` (must be `sk_test_...` or `rk_test_...`; live keys are rejected)
  - `PUBLIC_URL` (e.g. `https://billingproof-service.onrender.com`; falls back to `RENDER_EXTERNAL_URL`)
- Optional environment variables:
  - `ACCOUNT_RATE_LIMIT_PER_HOUR` (default `20` per IP; set `0` to disable)
  - `BILLINGPROOF_PROVISION_TOKEN` (if set, `POST /v1/accounts` requires matching `X-Provision-Token` header)

Set `DATABASE_URL` in Render **before deploying**. This release starts with an empty database and does not import the old `DATA_FILE`. If you need existing accounts, keep the old service running and arrange an export before switching.

The service initializes the `billingproof` schema on startup. The database role needs permission to create a schema and tables. Missing or unreachable Postgres stops startup. Keep Stripe environments and local simulations in separate databases or Neon branches.

Postgres stores accounts, run receipts, checkout ownership and payment status, and shared Stripe meter settings. Only the fingerprint of an API key is stored. Save the key returned at signup. Each billing change is committed with its receipt or checkout update. Stripe calls are external to that commit, so an interrupted call may require reconciliation. The account signup rate limit still lives in each server process.

### Service Endpoints

| Method | Path | Auth | Description |
| --- | --- | --- | --- |
| `GET` | `/health` | none | Health check & keep-warm endpoint |
| `POST` | `/v1/accounts` | none | Provision isolated tenant (`bp_key_...`, Stripe Customer, `$5.00` Credit Grant) |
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
make release-binaries  # Cross-compile linux/amd64, darwin/arm64, darwin/amd64, windows/amd64 + SHA256SUMS
```
