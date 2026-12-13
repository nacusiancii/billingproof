import type { InvariantSpec } from "./types";

export const INVARIANTS: InvariantSpec[] = [
  {
    id: "INV-SIG",
    weight: 10,
    title: "Webhook Signature Verification",
    property:
      "Valid HMAC-SHA256 webhooks activate accounts; missing or tampered signatures return 400/401/403 with 0 credits.",
    attackVector:
      "Sends unsigned payload, wrong secret HMAC, and stale timestamp alongside a valid liveness webhook.",
    canonicalFix:
      "Verify raw request bytes via stripe.webhooks.constructEvent(req.body, sig, secret); return HTTP 400 on error.",
    ddminRawCount: 6,
    ddminShrunkTrace: [
      "POST /webhooks/stripe (tampered Stripe-Signature) -> HTTP 200 (expected 400/401/403)",
      "GET /api/account -> includedCredits: 1000 (expected 0)",
    ],
    buggySnippet: `app.post("/webhooks/stripe", express.json(), (req, res) => {
  const event = req.body; // trusts unverified JSON
  handleEvent(event);
  res.json({ received: true });
});`,
    fixedSnippet: `app.post(
  "/webhooks/stripe",
  express.raw({ type: "application/json" }),
  (req, res) => {
    try {
      const event = stripe.webhooks.constructEvent(
        req.body,
        req.headers["stripe-signature"],
        secret
      );
      handleEvent(event);
      res.json({ received: true });
    } catch {
      res.status(400).send("Invalid signature");
    }
  }
);`,
  },
  {
    id: "INV-IDEM",
    weight: 20,
    title: "Webhook Replay Idempotency",
    property:
      "Replaying identical invoice.paid event IDs never double-grants credits (shrunk to minimal trace via Zeller ddmin).",
    attackVector:
      "Delivers noisy stream of 14 interleaved events containing duplicated invoice.paid event IDs.",
    canonicalFix:
      "Persist processed event.id (and invoice.id) in a unique store before mutating credits; short-circuit replays with HTTP 200.",
    ddminRawCount: 14,
    ddminShrunkTrace: [
      "POST /webhooks/stripe invoice.paid (evt_bp_9f2a, inv_01) -> includedCredits: 1000",
      "POST /webhooks/stripe invoice.paid (evt_bp_9f2a, inv_01) -> includedCredits: 2000 (expected 1000)",
    ],
    buggySnippet: `if (event.type === "invoice.paid") {
  // double-grants on Stripe retry
  account.includedCredits += 1000;
}`,
    fixedSnippet: `if (event.type === "invoice.paid") {
  if (await db.hasProcessedEvent(event.id)) {
    return res.sendStatus(200);
  }
  await db.markProcessedAndGrant(event.id, account.id, 1000);
}`,
  },
  {
    id: "INV-MONO",
    weight: 20,
    title: "Cancellation Monotonicity",
    property:
      "A delayed invoice.paid webhook never resurrects a canceled subscription back to active.",
    attackVector:
      "Cancels subscription via customer.subscription.deleted, then delivers an older delayed invoice.paid.",
    canonicalFix:
      "Treat canceled as a terminal state for that subscription ID, or re-fetch canonical state via stripe.subscriptions.retrieve(subId).",
    ddminRawCount: 9,
    ddminShrunkTrace: [
      "POST /webhooks/stripe customer.subscription.deleted (sub_bp_41) -> status: canceled",
      "POST /webhooks/stripe invoice.paid (delayed, sub_bp_41) -> status: active (expected canceled)",
    ],
    buggySnippet: `if (event.type === "invoice.paid") {
  // resurrects canceled subscription
  account.status = "active";
}`,
    fixedSnippet: `if (event.type === "invoice.paid") {
  const sub = await stripe.subscriptions.retrieve(
    invoice.subscription
  );
  if (sub.status === "canceled") return;
  if (account.status === "canceled") return;
  account.status = "active";
}`,
  },
  {
    id: "INV-REVOKE",
    weight: 15,
    title: "Immediate Entitlement Revocation",
    property:
      "After customer.subscription.deleted, usage calls are blocked AND includedCredits === 0.",
    attackVector:
      "Deletes active subscription, then immediately invokes consumeUnit and reads billing state.",
    canonicalFix:
      "Zero includedCredits on customer.subscription.deleted AND require account.status === 'active' in usage endpoints.",
    ddminRawCount: 7,
    ddminShrunkTrace: [
      "POST /webhooks/stripe customer.subscription.deleted -> status: canceled, includedCredits: 950",
      "POST /api/generate (units: 10) -> HTTP 200 allowed:true (expected 402/403)",
    ],
    buggySnippet: `if (event.type === "customer.subscription.deleted") {
  // leftover credits still spendable
  account.status = "canceled";
}`,
    fixedSnippet: `if (event.type === "customer.subscription.deleted") {
  account.status = "canceled";
  account.includedCredits = 0;
}

// In the usage route:
if (account.status !== "active") {
  return res.status(402).json({ allowed: false });
}`,
  },
  {
    id: "INV-OVERAGE",
    weight: 20,
    title: "Atomic Overage & Opt-In Guard",
    property:
      "Opt-in meters exact overages to Stripe; opt-out hard-stops at 0; k=5 opt-out & k=3 opt-in concurrent boundary bursts stay atomic.",
    attackVector:
      "Drains included credits, fires k=5 simultaneous opt-out requests and k=3 simultaneous opt-in requests, checks shadow proxy meter events.",
    canonicalFix:
      "Require onDemandOptIn === true before emitting Stripe meter events (402 if false), and reserve credits synchronously before any await.",
    ddminRawCount: 11,
    ddminShrunkTrace: [
      "POST /api/billing/on-demand { enabled: false } (remaining: 1 unit)",
      "5x concurrent POST /api/generate (units: 1) -> 3 succeeded (expected 1 ok, 4 rejected)",
    ],
    buggySnippet: `if (
  account.includedCredits < units &&
  !account.onDemandOptIn
) {
  return res.status(402).end();
}
await runGeneration(); // async gap allows parallel overspend
account.includedCredits -= units;`,
    fixedSnippet: `// Reserve synchronously before any await
// (or inside SELECT ... FOR UPDATE)
const charge = reserveCreditsAtomically(account, units);
if (!charge.allowed) {
  return res.status(402).json({ allowed: false });
}
if (charge.overage > 0) {
  await stripe.billing.meterEvents.create({ ... });
}`,
  },
  {
    id: "INV-COMMUTE",
    weight: 15,
    title: "Out-of-Order Event Commutativity",
    property:
      "Out-of-order [invoice.paid, checkout.session.completed] converges to the exact same state as normal signup.",
    attackVector:
      "Delivers invoice.paid before checkout.session.completed and diffs final plan, status, and includedCredits.",
    canonicalFix:
      "Upsert accounts in both handlers and never overwrite includedCredits = 0 inside checkout.session.completed.",
    ddminRawCount: 8,
    ddminShrunkTrace: [
      "POST /webhooks/stripe invoice.paid -> includedCredits: 1000",
      "POST /webhooks/stripe checkout.session.completed -> includedCredits reset to 0 (expected 1000)",
    ],
    buggySnippet: `if (event.type === "checkout.session.completed") {
  // clobbers credits from an early invoice.paid
  accounts.set(custId, {
    status: "active",
    includedCredits: 0,
  });
}`,
    fixedSnippet: `if (event.type === "checkout.session.completed") {
  const acct = upsertAccount(custId);
  acct.status = "active";
  // preserve credits already granted by invoice.paid
  acct.plan = "pro";
}`,
  },
];

export const VIBESYNTH_DRIVER_JSON = `{
  "name": "VibeSynth AI",
  "baseUrl": "http://127.0.0.1:4200",
  "webhookUrl": "{{baseUrl}}/webhooks/stripe",
  "webhookSecret": "\${TARGET_WEBHOOK_SECRET:-whsec_billingproof_vibesynth_secret}",
  "includedCreditsPerCycle": 1000,
  "creditUnitStep": 1,
  "overageUnitCents": 2,
  "readBillingState": {
    "method": "GET",
    "url": "{{baseUrl}}/api/account?customerId={{customerId}}",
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
    "url": "{{baseUrl}}/api/generate",
    "headers": { "Content-Type": "application/json" },
    "body": { "customerId": "{{customerId}}", "units": "{{units}}" }
  },
  "setOnDemand": {
    "method": "POST",
    "url": "{{baseUrl}}/api/billing/on-demand",
    "headers": { "Content-Type": "application/json" },
    "body": { "customerId": "{{customerId}}", "enabled": "{{enabled}}" }
  }
}`;

export const LAUNCHCARD_DRIVER_JSON = `{
  "name": "LaunchCard",
  "baseUrl": "http://127.0.0.1:4500",
  "webhookUrl": "{{baseUrl}}/webhooks/stripe",
  "webhookSecret": "\${STRIPE_WEBHOOK_SECRET:-whsec_launchcard_billingproof_secret}",
  "includedCreditsPerCycle": 1000,
  "creditUnitStep": 10,
  "overageUnitCents": 2,
  "readBillingState": {
    "method": "GET",
    "url": "{{baseUrl}}/api/billing/status?customerId={{customerId}}",
    "fields": {
      "status": "account.subscriptionStatus",
      "plan": "account.planName",
      "includedCredits": "credits.includedRemaining",
      "onDemandOptIn": "credits.onDemandEnabled",
      "overageUnitsBilled": "credits.overageCredits",
      "overageCostCents": "credits.estimatedOverageCents"
    }
  },
  "consumeUnit": {
    "tiers": [
      {
        "units": 40,
        "method": "POST",
        "url": "{{baseUrl}}/api/render?customerId={{customerId}}",
        "body": { "kind": "launch_pack", "outputFormat": "zip" }
      },
      {
        "units": 10,
        "method": "POST",
        "url": "{{baseUrl}}/api/render?customerId={{customerId}}",
        "body": { "kind": "single_card", "formats": ["og"], "outputFormat": "png" }
      }
    ]
  },
  "setOnDemand": {
    "method": "POST",
    "url": "{{baseUrl}}/api/billing/on-demand?customerId={{customerId}}",
    "body": { "enabled": "{{enabled}}" }
  }
}`;

export const SUBPROCESS_PROTOCOL_EXAMPLE = `# Run with any language/framework using stdin/stdout JSON lines:
billingproof verify --local \\
  --driver-cmd "node ./scripts/bp-driver.mjs" \\
  --target-url http://127.0.0.1:3000 \\
  --webhook-secret whsec_local

# Protocol (1 JSON line in -> 1 JSON line out):
{"action":"readBillingState","customerId":"cus_bp_..."}
-> {"status":"active","plan":"pro","includedCredits":1000,"onDemandOptIn":false,"overageUnitsBilled":0,"overageCostCents":0}

{"action":"consumeUnit","customerId":"cus_bp_...","units":10}
-> {"allowed":true,"statusCode":200}

{"action":"setOnDemand","customerId":"cus_bp_...","enabled":true}
-> {"ok":true}`;
