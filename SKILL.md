---
name: billingproof
description: Deterministic Stripe billing chaos oracle and verifier. Use whenever adding, editing, or debugging Stripe webhooks, subscriptions, credit grants, on-demand overage billing, one-time Checkout payments, or hosted invoices.
---

# BillingProof — Deterministic Billing Oracle

Never assume happy-path or mocked Stripe tests prove billing correctness. Use `billingproof mcp` (or `billingproof verify`) to hill-climb your implementation to **100/100** (including the held-out random seed check).

## Before You Start

- **No MCP tools in this session?** Don't stop or ask for a restart. Install the binary (`go install github.com/nacusiancii/billingproof/cmd/billingproof@latest`) and use the CLI: `billingproof verify --local --json --driver billingproof.driver.json --proxy-port 4299`. It runs the same engine as the MCP server.
- **Pick the profile honestly.** Read the app's Stripe code first. Use `subscription-metered` (default) for subscriptions with credits or metered usage. Use `"profile": "one-time-checkout"` for single payments: Checkout `mode: "payment"`, hosted invoices or PaymentIntents. If neither fits (for example, Stripe Connect payouts), say BillingProof can't score that app yet. Don't force it into a profile.
- **`skipped` is not `passed`.** An invariant the driver gives no way to observe earns 0 points and is reported as skipped. Tell the user what is unverified and what the driver needs to verify it.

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

2. **One-time checkout / hosted invoice** (`"profile": "one-time-checkout"`):

```json
{
  "profile": "one-time-checkout",
  "name": "MyShop",
  "baseUrl": "http://127.0.0.1:3000",
  "createPayment": {
    "method": "POST",
    "url": "{{baseUrl}}/api/invoices",
    "body": { "orderRef": "{{orderRef}}", "email": "{{email}}", "weightKg": 1435, "seaRate": 1 },
    "fields": { "orderId": "orderId", "amountCents": "amountCents" }
  },
  "webhookUrl": "{{baseUrl}}/webhooks/stripe",
  "webhookSecret": "${STRIPE_WEBHOOK_SECRET}",
  "readOrderState": {
    "url": "{{baseUrl}}/api/orders/{{orderId}}",
    "fields": { "paid": "status", "fulfillCount": "fulfillments" }
  }
}
```

`createPayment.body` must be exactly what the real client sends. Numeric fields named like a price (price, rate, amount, cost, fee, total, discount) are tampered automatically, and `amount`, `unit_amount`, `price` and `total` are injected. List additional fields in `"priceFields"`. They add to auto-detection and never replace it. BillingProof reads the charged amount from the shadow proxy, or from `fields.amountCents` if the app doesn't route through it. `webhookUrl`, `webhookSecret` and `readOrderState` are optional, but without them INV-PAY-SIG, INV-FULFILL and INV-PAY-IDEM are skipped. INV-PAY-IDEM also needs `fields.fulfillCount`.

3. **Subprocess escape hatch (`--driver-cmd "<cmd>"`)**: JSON-line protocol on stdin/stdout (`readBillingState`, `consumeUnit`, `setOnDemand`, `provisionTenant`) for custom auth or database setups.

Start your target app with `STRIPE_API_BASE=<stripe_proxy_url>` (from `billingproof_budget_status` or `billingproof proxy --port 4299`) and `STRIPE_SECRET_KEY=sk_test_local` so outgoing meter events, `stripe.subscriptions.retrieve()`, and one-time payment calls (customers, prices, checkout sessions, payment intents, invoices, invoice items) route through BillingProof's local recording shadow proxy. Stripe SDKs don't read `STRIPE_API_BASE` themselves: pass it to the client once (stripe-node `new Stripe(key, {host, port, protocol: "http"})`, stripe-python `stripe.api_base = ...`).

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
6. Stop only when `score === 100` AND `held_out_passed === true`, or when only `skipped` invariants remain and you have told the user what the driver needs to verify them.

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
- `INV-PRICE`: Compute the price on the server from your own catalog or rate table. Ignore or reject (`400`) any client-sent price, rate, amount, total or discount. Pass only server-computed `unit_amount`/`amount` to Stripe.
- `INV-PAY-SIG`: Same as `INV-SIG`, for the payment webhook. Verify the signature before reading the event.
- `INV-FULFILL`: Mark the order paid only in the signed webhook: when `payment_status === "paid"` (Checkout), or on `invoice.paid` / `payment_intent.succeeded`. Never on order creation or the `success_url` redirect.
- `INV-PAY-IDEM`: Store the processed `event.id` (or the session or invoice id) in the same transaction that fulfills the order. Return `200` with no side effects on replay.
