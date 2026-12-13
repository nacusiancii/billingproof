# Multi-Provider & HubSpot Verification Roadmap

BillingProof is **Verification as a Service**: *verify your payment integrations before incidents hit production.*

## Core Design Principle

- **User Layer expands verification targets:** New payment providers and CRM connectors live in the Go CLI/MCP verifier (`internal/provider/`, `internal/proxy/`, `internal/driver/`). Customers run deterministic chaos checks locally with zero live provider keys.
- **Service Layer stays Stripe-only:** BillingProof's own hosted metering, credit grants, and circuit-breaker top-ups (`service/`) stay on Stripe so adding a verification target never complicates BillingProof's own billing ledger.

---

## Integration Matrix

| Integration | Role | Status | Verification Scope |
| --- | --- | --- | --- |
| **Stripe** | Payment Provider | **Live** | `subscription-metered`: 6 invariants (`INV-SIG`, `INV-IDEM`, `INV-MONO`, `INV-REVOKE`, `INV-OVERAGE`, `INV-COMMUTE`); `one-time-checkout`: 4 invariants (`INV-PRICE`, `INV-PAY-SIG`, `INV-FULFILL`, `INV-PAY-IDEM`); + `STRIPE_API_BASE` shadow proxy |
| **Paddle (Billing v2)** | Payment Provider | **Planned (Phase 2)** | 6/6 invariant parity (`Paddle-Signature`, `transaction.completed`, `subscription.activated`/`updated`/`canceled`) + `PADDLE_API_BASE` shadow proxy |
| **HubSpot CRM Sync** | CRM Drift Connector | **Planned (Phase 3)** | `INV-CRM-SYNC` via `HUBSPOT_API_BASE` shadow proxy (`/crm/v3/objects/{contacts,deals,subscriptions}`) — catches duplicate deals, zombie active lifecycle stages, and dropped churn syncs |

---

## Clean Adapter Boundary

### 1. User Layer (`internal/provider/` — Phase 1 Complete)

The 6 chaos scenarios in `internal/engine/chaos.go` operate on **canonical billing events** (`EventCheckoutCompleted`, `EventInvoicePaid`, `EventPaymentFailed`, `EventSubUpdated`, `EventSubCanceled`) instead of raw Stripe event names.

```go
type Provider interface {
    Name() string
    DisplayName() string
    ProxyEnvVar() string
    ProxyExampleEnv(proxyURL string) string
    SignatureHeader() string

    NewTenant(randFloat func() float64) *TenantIDs
    EventName(ev CanonicalEvent) string
    ParseEvent(wireName string) (CanonicalEvent, bool)
    ReplayEventNames() []string

    BuildWebhook(req WebhookRequest, tenant *TenantIDs, secret string, defaultCredits int, randFloat func() float64) (*BuiltWebhook, error)
    ProxyHandler() proxy.RouteHandler

    FixHint(invariantID string) string
    DirectSmokeJS(credits int, secretEnvVar string) string
}
```

### 2. Driver Contract (`internal/driver/` — Phase 1)

`billingproof.driver.json` gains a single optional `"provider"` field defaulting to `"stripe"`, preserving 100% backwards compatibility with existing driver files. Phase 3 adds an optional `"connectors"` block for HubSpot CRM assertions.

### 3. Shadow Proxy (`internal/proxy/` — Phases 1–3)

`proxy.Backend` (`URL`, `SetCanonicalSubscription`, `GetTotalMeteredUnits`) is already provider-agnostic. Refactor `ShadowProxy` into:
- `Store`: in-memory canonical subscription + metered-usage state.
- Provider-mounted HTTP routes (Stripe `/v1/...`, Paddle `/subscriptions/{id}`, etc.).
- Optional HubSpot CRM v3 shadow routes (Phase 3) recording contact/deal/subscription writes so `INV-CRM-SYNC` asserts zero drift without live HubSpot credentials.

### 4. Service Layer (`service/src/`)

No billing-rail abstraction required while BillingProof meters itself on Stripe. Only add an optional `provider?: string` tag to `StoredRun` when Phase 2 ships so Dashboard runs can display which integration was verified.

---

## Phased Rollout

- **Phase 0 (Complete):** Align positioning copy (*Verification as a Service*), add the Supported & Planned Integrations indicator to `web/`, and document the adapter boundary here. Zero Go/Service runtime changes.
- **Phase 1 (Complete):** Extracted `internal/provider` with Stripe as the first implementation, split `internal/proxy` into canonical `Store` + pluggable `RouteHandler`, added optional `"provider"` to the driver contract, and verified 100% Stripe parity plus custom-provider engine tests.
- **Phase 2 (Paddle Billing v2):** Implement the Paddle provider adapter, shadow proxy routes, MCP replay enum support, and sample driver.
- **Phase 3 (HubSpot CRM Sync):** Add the `HUBSPOT_API_BASE` shadow proxy routes and optional `INV-CRM-SYNC` invariant, then flip the UI badges from Planned to Live.
