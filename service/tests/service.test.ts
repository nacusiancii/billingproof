import assert from "node:assert/strict";
import type { AddressInfo } from "node:net";
import test from "node:test";
import { createApp } from "../src/app.js";
import {
  assertSafeStripeKey,
  BillingProofService,
  type StripeAdapter,
} from "../src/stripeService.js";

function createMockStripe() {
  const customers: string[] = [];
  const meters: Array<{ id: string; event_name: string }> = [];
  const meterEvents: Array<{ event_name: string; identifier: string; customer: string; value: string }> = [];
  const creditGrants: Array<{ id: string; customer: string; value: number; category: string }> = [];
  const sessions = new Map<string, { id: string; payment_status: string; url: string }>();

  let seq = 1;
  const adapter: StripeAdapter = {
    customers: {
      async create() {
        const id = `cus_mock_${seq++}`;
        customers.push(id);
        return { id };
      },
    },
    billing: {
      meters: {
        async list() {
          return { data: [...meters] };
        },
        async create(params) {
          const m = { id: `mtr_mock_${seq++}`, event_name: params.event_name };
          meters.push(m);
          return m;
        },
      },
      meterEvents: {
        async create(params) {
          meterEvents.push({
            event_name: params.event_name,
            identifier: params.identifier ?? "",
            customer: String(params.payload.stripe_customer_id ?? ""),
            value: String(params.payload.value ?? ""),
          });
          return { ok: true };
        },
      },
      creditGrants: {
        async create(params) {
          const id = `credgr_mock_${seq++}`;
          creditGrants.push({
            id,
            customer: String(params.customer),
            value: Number(params.amount.monetary?.value ?? 0),
            category: String(params.category ?? ""),
          });
          return { id };
        },
      },
    },
    checkout: {
      sessions: {
        async create(params) {
          const id = `cs_test_mock_${seq++}`;
          const url = `https://checkout.stripe.test/pay/${id}`;
          sessions.set(id, { id, payment_status: "unpaid", url });
          void params;
          return { id, url };
        },
        async retrieve(id) {
          const s = sessions.get(id);
          return { id, payment_status: s?.payment_status ?? "unpaid" };
        },
      },
    },
  };

  return {
    adapter,
    customers,
    meters,
    meterEvents,
    creditGrants,
    markPaid(sessionId: string) {
      const s = sessions.get(sessionId);
      if (s) s.payment_status = "paid";
    },
  };
}

test("1. Refuses sk_live_ and rk_live_ keys unconditionally", () => {
  assert.throws(() => assertSafeStripeKey("sk_live_1234567890"), /Refusing live-mode Stripe key/);
  assert.throws(() => assertSafeStripeKey("rk_live_1234567890"), /Refusing live-mode Stripe key/);
  assert.throws(
    () => new BillingProofService({ stripeSecretKey: "sk_live_secret", dataFile: ":memory:" }),
    /Refusing live-mode Stripe key/
  );
  assert.equal(assertSafeStripeKey("sk_test_ok"), "sk_test_ok");
});

test("2. Multi-tenant isolation, shared meters, idempotent outcome metering, breaker 402, and 409 on unpaid/duplicate top-up", async () => {
  const mock = createMockStripe();
  const service = new BillingProofService({
    stripeSecretKey: "sk_test_mock_key",
    publicUrl: "https://billingproof.test",
    dataFile: ":memory:",
    stripeClient: mock.adapter,
  });

  const app = createApp(service);
  const server = await new Promise<import("node:http").Server>((resolve) => {
    const s = app.listen(0, "127.0.0.1", () => resolve(s));
  });
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;

  try {
    // Health endpoint
    const healthRes = await fetch(`${base}/health`);
    assert.equal(healthRes.status, 200);

    // Create Tenant A and Tenant B
    const acctA = (await (
      await fetch(`${base}/v1/accounts`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name: "Tenant A" }),
      })
    ).json()) as { apiKey: string; customerId: string; starterCreditsCents: number; breakerLimit: number };

    const acctB = (await (
      await fetch(`${base}/v1/accounts`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name: "Tenant B" }),
      })
    ).json()) as { apiKey: string; customerId: string };

    assert.ok(acctA.apiKey.startsWith("bp_key_"));
    assert.ok(acctB.apiKey.startsWith("bp_key_"));
    assert.notEqual(acctA.apiKey, acctB.apiKey);
    assert.notEqual(acctA.customerId, acctB.customerId);
    assert.equal(acctA.starterCreditsCents, 500);
    assert.equal(acctA.breakerLimit, 200);

    // Shared meters created ONCE across both tenants
    assert.equal(mock.meters.length, 2);
    assert.deepEqual(
      mock.meters.map((m) => m.event_name),
      ["bp_chaos_transition", "bp_defect_caught"]
    );
    // Both tenants received isolated $5 starter Credit Grants
    assert.equal(mock.creditGrants.length, 2);

    // Tenant A records a run with 10 transitions + 2 failing invariants -> $0.10 + $1.00 = $1.10
    const runA1 = (await (
      await fetch(`${base}/v1/runs`, {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-API-Key": acctA.apiKey },
        body: JSON.stringify({
          runId: "run_a1",
          targetName: "VibeSynth AI",
          transitions: 10,
          failingInvariantIds: ["INV-IDEM", "INV-MONO"],
          score: 60,
          maxScore: 100,
          seed: 42,
        }),
      })
    ).json()) as { receipt: { computeCostCents: number; outcomeCostCents: number; defectsMetered: number; remainingCreditsCents: number } };

    assert.equal(runA1.receipt.computeCostCents, 10);
    assert.equal(runA1.receipt.outcomeCostCents, 100);
    assert.equal(runA1.receipt.defectsMetered, 2);
    assert.equal(runA1.receipt.remainingCreditsCents, 390);

    // Tenant A re-runs on same target with SAME 2 defects -> 0 new outcome fees!
    const runA2 = (await (
      await fetch(`${base}/v1/runs`, {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-API-Key": acctA.apiKey },
        body: JSON.stringify({
          runId: "run_a2",
          targetName: "VibeSynth AI",
          transitions: 5,
          failingInvariantIds: ["INV-IDEM", "INV-MONO"],
          score: 60,
          maxScore: 100,
          seed: 43,
        }),
      })
    ).json()) as { receipt: { computeCostCents: number; outcomeCostCents: number; defectsMetered: number } };

    assert.equal(runA2.receipt.computeCostCents, 5);
    assert.equal(runA2.receipt.defectsMetered, 0);
    assert.equal(runA2.receipt.outcomeCostCents, 0);

    // Tenant B is completely isolated: still has full $5.00 budget, 0 runs, AND gets charged for ITS OWN defects on VibeSynth AI
    const budgetB0 = (await (
      await fetch(`${base}/v1/budget`, { headers: { "X-API-Key": acctB.apiKey } })
    ).json()) as { remainingCreditsCents: number; breakerUsed: number; uniqueDefectsCaught: string[] };
    assert.equal(budgetB0.remainingCreditsCents, 500);
    assert.equal(budgetB0.breakerUsed, 0);
    assert.equal(budgetB0.uniqueDefectsCaught.length, 0);

    const runB1 = (await (
      await fetch(`${base}/v1/runs`, {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-API-Key": acctB.apiKey },
        body: JSON.stringify({
          runId: "run_b1",
          targetName: "VibeSynth AI",
          transitions: 200,
          failingInvariantIds: ["INV-IDEM"],
          score: 80,
          maxScore: 100,
          seed: 99,
        }),
      })
    ).json()) as { receipt: { defectsMetered: number; breakerTripped: boolean } };
    assert.equal(runB1.receipt.defectsMetered, 1, "Tenant B defect tracking must be isolated from Tenant A");
    assert.equal(runB1.receipt.breakerTripped, true);

    // Tenant B's next run hits circuit breaker -> HTTP 402 + Checkout URL!
    const blockedRes = await fetch(`${base}/v1/runs`, {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-API-Key": acctB.apiKey },
      body: JSON.stringify({
        runId: "run_b2",
        targetName: "VibeSynth AI",
        transitions: 5,
        failingInvariantIds: [],
      }),
    });
    assert.equal(blockedRes.status, 402);
    const blockedBody = (await blockedRes.json()) as { error: string; checkoutUrl: string; sessionId: string };
    assert.equal(blockedBody.error, "CIRCUIT_BREAKER_TRIPPED");
    assert.ok(blockedBody.checkoutUrl.startsWith("https://checkout.stripe.test/"));

    // Confirming an UNPAID Checkout session MUST return 409!
    const unpaidRes = await fetch(`${base}/v1/topup/confirm`, {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-API-Key": acctB.apiKey },
      body: JSON.stringify({ sessionId: blockedBody.sessionId }),
    });
    assert.equal(unpaidRes.status, 409);

    // Once Stripe marks the session paid, GET /topup/success credits +$10.00 / +100 transitions
    mock.markPaid(blockedBody.sessionId);
    const paidRes = await fetch(`${base}/topup/success?session_id=${encodeURIComponent(blockedBody.sessionId)}`);
    assert.equal(paidRes.status, 200);
    const paidBody = (await paidRes.json()) as { ok: boolean; budget: { breakerLimit: number; breakerTripped: boolean } };
    assert.equal(paidBody.ok, true);
    assert.equal(paidBody.budget.breakerLimit, 300);
    assert.equal(paidBody.budget.breakerTripped, false);

    // Replaying the SAME paid Checkout session MUST return 409!
    const replayRes = await fetch(`${base}/v1/topup/confirm`, {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-API-Key": acctB.apiKey },
      body: JSON.stringify({ sessionId: blockedBody.sessionId }),
    });
    assert.equal(replayRes.status, 409);

    // Run history per tenant is isolated
    const runsA = (await (
      await fetch(`${base}/v1/runs`, { headers: { "X-API-Key": acctA.apiKey } })
    ).json()) as { runs: Array<{ runId: string }> };
    const runsB = (await (
      await fetch(`${base}/v1/runs`, { headers: { "X-API-Key": acctB.apiKey } })
    ).json()) as { runs: Array<{ runId: string }> };
    assert.equal(runsA.runs.length, 2);
    assert.equal(runsB.runs.length, 1);
  } finally {
    await new Promise<void>((resolve) => server.close(() => resolve()));
  }
});
