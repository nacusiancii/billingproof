---
name: billingproof
description: Deterministic Stripe billing chaos oracle and verifier. Use whenever adding, editing, or debugging Stripe webhooks, subscriptions, credit grants, or on-demand overage billing.
---

# BillingProof — Deterministic Billing Oracle

Never assume happy-path or mocked Stripe tests prove billing correctness. Use `billingproof mcp` (or `billingproof verify`) to hill-climb your implementation to **100/100** (including the held-out random seed check).

## Driver Setup (Any Stack or Language)

BillingProof tests any **already-running** app via either:

1. **Declarative `billingproof.driver.json`** (zero code — supports dot-path JSON extractors and tiered credit actions):

```json
{
  "name": "MyApp",
  "baseUrl": "http://127.0.0.1:3000",
  "webhookUrl": "{{baseUrl}}/webhooks/stripe",
  "webhookSecret": "${STRIPE_WEBHOOK_SECRET}",
  "includedCreditsPerCycle": 1000,
  "creditUnitStep": 1,
  "overageUnitCents": 2,
  "readBillingState": {
    "method": "GET",
    "url": "{{baseUrl}}/api/billing/status?customerId={{customerId}}",
    "fields": {
      "status": "status",
      "plan": "plan",
      "includedCredits": "includedCredits",
      "onDemandOptIn": "onDemandOptIn",
      "overageUnitsBilled": "overageUnitsBilled",
      "overageCostCents": "overageCostCents"
    }
  },
  "consumeUnit": {
    "method": "POST",
    "url": "{{baseUrl}}/api/use",
    "body": { "customerId": "{{customerId}}", "units": "{{units}}" }
  },
  "setOnDemand": {
    "method": "POST",
    "url": "{{baseUrl}}/api/billing/on-demand",
    "body": { "customerId": "{{customerId}}", "enabled": "{{enabled}}" }
  }
}
```

2. **Subprocess escape hatch (`--driver-cmd "<cmd>"`)**: JSON-line protocol on stdin/stdout (`readBillingState`, `consumeUnit`, `setOnDemand`, `provisionTenant`) for custom auth or database setups.

Start your target app with `STRIPE_API_BASE=<stripe_proxy_url>` (from `billingproof_budget_status` or `billingproof proxy --port 4299`) and `STRIPE_SECRET_KEY=sk_test_local` so outgoing meter events and `stripe.subscriptions.retrieve()` route through BillingProof's local recording shadow proxy.

## Hill-Climbing Loop (Budget-Conscious)

1. Run `billingproof init` once (or configure `BILLINGPROOF_API_KEY` + `BILLINGPROOF_SERVICE_URL`; pass `--local` for offline dev).
2. Call `billingproof_budget_status` (or `billingproof budget`) to get `stripe_proxy_url` and check remaining credits / breaker headroom.
3. Run a baseline check:
   - MCP: `billingproof_verify({ driverPath, targetUrl })`
   - CLI: `billingproof verify --driver billingproof.driver.json --target-url http://127.0.0.1:3000`
4. Fix the **single highest-weight failing invariant**, restart your app if needed, and fast-check cheaply:
   - MCP: `billingproof_verify({ driverPath, targetUrl, only: ["INV-..."], summaryHint: "Fixed ..." })`
   - CLI: `billingproof verify --driver billingproof.driver.json --only INV-...`
5. Once targeted invariants pass, run one full verification without `only`.
6. Stop only when `score === 100` AND `held_out_passed === true`.

## Non-Negotiable Rules

- **Never game the oracle:** Do not special-case customer/subscription/event IDs, do not reject valid webhooks, and do not modify BillingProof's engine. Every invariant checks happy-path liveness first.
- **Respect the circuit breaker:** If `CIRCUIT_BREAKER_TRIPPED` (HTTP 402) is returned, stop looping immediately and surface the Stripe Checkout top-up URL (`billingproof_topup_credits` / `billingproof topup`).

## Canonical Fix Patterns

- `INV-SIG`: Verify raw body via `stripe.webhooks.constructEvent(req.body, sig, secret)`; return `400` on error.
- `INV-IDEM`: Persist processed `event.id` (and/or `invoice.id`) before mutating credits; short-circuit replays as `200`.
- `INV-MONO`: Treat `canceled` as terminal (never let delayed `invoice.paid` flip `canceled -> active`), or re-fetch via `stripe.subscriptions.retrieve(subId)`.
- `INV-REVOKE`: Zero `includedCredits` on `customer.subscription.deleted` AND require `account.status === "active"` in usage routes.
- `INV-OVERAGE`: Require `account.onDemandOptIn === true` before emitting Stripe meter events (`402` if `false`), and reserve/decrement credits synchronously **before** any `await`.
- `INV-COMMUTE`: Upsert accounts in both `checkout.session.completed` and `invoice.paid`, and never overwrite `includedCredits = 0` inside `checkout.session.completed`.
