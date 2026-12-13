import assert from "node:assert/strict";
import type { AddressInfo } from "node:net";
import test from "node:test";
import { testDatabase } from "./database.js";
import { createApp } from "../src/app.js";
import {
  assertSafeStripeKey,
  BillingProofService,
  type StripeAdapter,
} from "../src/stripeService.js";

function createMockStripe(delayMs = 0) {
  const customers: string[] = [];
  const meters: Array<{ id: string; event_name: string }> = [];
  const meterEvents: Array<{ event_name: string; identifier: string; customer: string; value: string }> = [];
  const creditGrants: Array<{ id: string; customer: string; value: number; category: string; idempotencyKey?: string }> = [];
  const sessions = new Map<string, { id: string; payment_status: string; customer: string; amount_total: number; url: string }>();

  const sleep = () => (delayMs > 0 ? new Promise((r) => setTimeout(r, delayMs)) : Promise.resolve());

  let seq = 1;
  const adapter: StripeAdapter = {
    customers: {
      async create() {
        await sleep();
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
          await sleep();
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
        async create(params, options) {
          await sleep();
          const id = `credgr_mock_${seq++}`;
          creditGrants.push({
            id,
            customer: String(params.customer),
            value: Number(params.amount.monetary?.value ?? 0),
            category: String(params.category ?? ""),
            idempotencyKey: options?.idempotencyKey,
          });
          return { id };
        },
      },
    },
    checkout: {
      sessions: {
        async create(params) {
          await sleep();
          const id = `cs_test_mock_${seq++}`;
          const url = `https://checkout.stripe.test/pay/${id}`;
          sessions.set(id, {
            id,
            payment_status: "unpaid",
            customer: String(params.customer ?? ""),
            amount_total: 1000,
            url,
          });
          return { id, url };
        },
        async retrieve(id) {
          await sleep();
          const s = sessions.get(id);
          return {
            id,
            payment_status: s?.payment_status ?? "unpaid",
            customer: s?.customer ?? null,
            amount_total: s?.amount_total ?? null,
          };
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
    seedForeignPaidSession(sessionId: string, customer: string) {
      sessions.set(sessionId, {
        id: sessionId,
        payment_status: "paid",
        customer,
        amount_total: 1000,
        url: `https://checkout.stripe.test/pay/${sessionId}`,
      });
    },
  };
}

test("1. Refuses sk_live_ and rk_live_ keys unconditionally", () => {
  assert.throws(() => assertSafeStripeKey("sk_live_1234567890"), /Refusing live-mode Stripe key/);
  assert.throws(() => assertSafeStripeKey("rk_live_1234567890"), /Refusing live-mode Stripe key/);
  assert.throws(
    () => new BillingProofService({ stripeSecretKey: "sk_live_secret", databaseUrl: "" }),
    /Refusing live-mode Stripe key/
  );
  assert.equal(assertSafeStripeKey("sk_test_ok"), "sk_test_ok");
});

test("readiness requires the billing schema while health only checks the process", async (t) => {
  const service = new BillingProofService(await testDatabase(t));
  const server = createApp(service).listen(0, "127.0.0.1");
  await new Promise<void>((resolve) => server.once("listening", resolve));
  t.after(async () => {
    server.close();
    await service.close();
  });
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  assert.equal((await fetch(`${base}/health`)).status, 200);
  assert.equal((await fetch(`${base}/ready`)).status, 503);
  await service.init();
  assert.equal((await fetch(`${base}/ready`)).status, 200);
});

test("2. Multi-tenant isolation, shared meters, idempotent outcome metering, breaker 402, and 409 on unpaid/duplicate top-up", async (t) => {
  const mock = createMockStripe();
  const service = new BillingProofService({
    stripeSecretKey: "sk_test_mock_key",
    publicUrl: "https://billingproof.test",
    ...await testDatabase(t),
    stripeClient: mock.adapter,
  });

  await service.init();
  const app = createApp(service, { accountRateLimitPerHour: 0 });
  const server = await new Promise<import("node:http").Server>((resolve) => {
    const s = app.listen(0, "127.0.0.1", () => resolve(s));
  });
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;

  try {
    const healthRes = await fetch(`${base}/health`);
    assert.equal(healthRes.status, 200);

    // Prototype pollution / __proto__ auth bypass MUST return 401
    for (const badKey of ["__proto__", "constructor", "prototype", "toString"]) {
      const r = await fetch(`${base}/v1/budget`, { headers: { "X-API-Key": badKey } });
      assert.equal(r.status, 401, `Expected 401 for key=${badKey}`);
    }
    assert.equal(({} as Record<string, unknown>).lastCheckoutUrl, undefined);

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

    // Tenant A re-runs on same target with SAME 2 defects -> 0 new outcome fees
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

    // Tenant B is isolated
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
    assert.equal(runB1.receipt.defectsMetered, 1);
    assert.equal(runB1.receipt.breakerTripped, true);

    // Next run hits circuit breaker -> HTTP 402 + Checkout URL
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

    // Foreign unmapped paid session MUST be rejected (404), and cross-tenant session MUST be rejected (403)
    mock.seedForeignPaidSession("cs_test_foreign_paid", "cus_someone_else");
    const foreignRes = await fetch(`${base}/v1/topup/confirm`, {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-API-Key": acctB.apiKey },
      body: JSON.stringify({ sessionId: "cs_test_foreign_paid" }),
    });
    assert.equal(foreignRes.status, 404);

    const crossTenantRes = await fetch(`${base}/v1/topup/confirm`, {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-API-Key": acctA.apiKey },
      body: JSON.stringify({ sessionId: blockedBody.sessionId }),
    });
    assert.equal(crossTenantRes.status, 403);

    // Unpaid session -> 409
    const unpaidRes = await fetch(`${base}/v1/topup/confirm`, {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-API-Key": acctB.apiKey },
      body: JSON.stringify({ sessionId: blockedBody.sessionId }),
    });
    assert.equal(unpaidRes.status, 409);

    // Mark paid and confirm -> 200
    mock.markPaid(blockedBody.sessionId);
    const paidRes = await fetch(`${base}/topup/success?session_id=${encodeURIComponent(blockedBody.sessionId)}`);
    assert.equal(paidRes.status, 200);
    const paidBody = (await paidRes.json()) as { ok: boolean; budget: { breakerLimit: number; breakerTripped: boolean } };
    assert.equal(paidBody.ok, true);
    assert.equal(paidBody.budget.breakerLimit, 300);
    assert.equal(paidBody.budget.breakerTripped, false);

    // Replay -> 409
    const replayRes = await fetch(`${base}/v1/topup/confirm`, {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-API-Key": acctB.apiKey },
      body: JSON.stringify({ sessionId: blockedBody.sessionId }),
    });
    assert.equal(replayRes.status, 409);

    // Run history isolation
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
    await service.close();
  }
});

test("3. Concurrency safety: parallel confirmTopUp never double-credits, parallel duplicate runId is idempotent, breaker cannot be overrun, and account rate limit works", async (t) => {
  const mock = createMockStripe(15); // 15ms async Stripe latency to expose any TOCTOU race
  const service = new BillingProofService({
    stripeSecretKey: "sk_test_mock_key",
    publicUrl: "https://billingproof.test",
    ...await testDatabase(t),
    stripeClient: mock.adapter,
  });

  await service.init();
  const app = createApp(service, { accountRateLimitPerHour: 2 });
  const server = await new Promise<import("node:http").Server>((resolve) => {
    const s = app.listen(0, "127.0.0.1", () => resolve(s));
  });
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;

  try {
    // Rate limiter allows 2 accounts/hour, blocks 3rd with 429
    const r1 = await fetch(`${base}/v1/accounts`, { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" });
    assert.equal(r1.status, 201);
    const acct = (await r1.json()) as { apiKey: string };
    const r2 = await fetch(`${base}/v1/accounts`, { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" });
    assert.equal(r2.status, 201);
    const r3 = await fetch(`${base}/v1/accounts`, { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" });
    assert.equal(r3.status, 429);

    // 1. 5 parallel confirmTopUp calls on ONE paid session -> exactly ONE 200 and FOUR 409s
    const topup = (await (
      await fetch(`${base}/v1/topup`, { method: "POST", headers: { "X-API-Key": acct.apiKey } })
    ).json()) as { sessionId: string };
    mock.markPaid(topup.sessionId);

    const grantsBefore = mock.creditGrants.length;
    const confirmResponses = await Promise.all(
      Array.from({ length: 5 }, () =>
        fetch(`${base}/topup/success?session_id=${encodeURIComponent(topup.sessionId)}`)
      )
    );
    const statuses = confirmResponses.map((r) => r.status).sort();
    assert.deepEqual(statuses, [200, 409, 409, 409, 409], `Expected single 200 + four 409s, got ${statuses}`);
    assert.equal(mock.creditGrants.length - grantsBefore, 1, "Must create exactly ONE paid Credit Grant");
    assert.equal(mock.creditGrants[mock.creditGrants.length - 1].idempotencyKey, `topup_grant_${topup.sessionId}`);

    const budgetAfterTopup = (await (
      await fetch(`${base}/v1/budget`, { headers: { "X-API-Key": acct.apiKey } })
    ).json()) as { topUpCreditsCents: number; breakerLimit: number };
    assert.equal(budgetAfterTopup.topUpCreditsCents, 1000);
    assert.equal(budgetAfterTopup.breakerLimit, 300);

    // 2. 5 parallel POST /v1/runs with SAME runId -> metered ONCE (12 transitions, not 60)
    const dupResponses = await Promise.all(
      Array.from({ length: 5 }, () =>
        fetch(`${base}/v1/runs`, {
          method: "POST",
          headers: { "Content-Type": "application/json", "X-API-Key": acct.apiKey },
          body: JSON.stringify({
            runId: "run_race_same",
            targetName: "RaceApp",
            transitions: 12,
            failingInvariantIds: ["INV-IDEM"],
          }),
        }).then((r) => r.json() as Promise<{ idempotentReplay: boolean; receipt: { breakerUsed: number } }>)
      )
    );
    const nonReplays = dupResponses.filter((d) => !d.idempotentReplay);
    assert.equal(nonReplays.length, 1, "Exactly one call should execute; 4 should be idempotent replays");
    const budgetAfterDup = (await (
      await fetch(`${base}/v1/budget`, { headers: { "X-API-Key": acct.apiKey } })
    ).json()) as { breakerUsed: number };
    assert.equal(budgetAfterDup.breakerUsed, 12);

    // 3. 30 parallel unique runs of 12 transitions each against remaining 288 (limit 300) -> 24 succeed (12 + 24*12 = 300), 6 get 402!
    const burstStatuses = await Promise.all(
      Array.from({ length: 30 }, (_, idx) =>
        fetch(`${base}/v1/runs`, {
          method: "POST",
          headers: { "Content-Type": "application/json", "X-API-Key": acct.apiKey },
          body: JSON.stringify({
            runId: `run_burst_${idx}`,
            targetName: "RaceApp",
            transitions: 12,
            failingInvariantIds: [],
          }),
        }).then((r) => r.status)
      )
    );
    const okCount = burstStatuses.filter((s) => s === 200).length;
    const blockedCount = burstStatuses.filter((s) => s === 402).length;
    assert.equal(okCount, 24, `Expected 24 allowed runs to hit 300/300 exactly, got ${okCount}`);
    assert.equal(blockedCount, 6, `Expected 6 runs blocked with 402, got ${blockedCount}`);
  } finally {
    await new Promise<void>((resolve) => server.close(() => resolve()));
    await service.close();
  }
});

test("a failed account update rolls back its receipt and leaves the run retryable", async (t) => {
  const db = await testDatabase(t);
  const service = new BillingProofService(db);
  const { Client } = await import("pg");
  const admin = new Client({ connectionString: db.databaseUrl, enableChannelBinding: true });
  await admin.connect();
  try {
    await service.init();
    const { tenantId } = await service.createAccount();
    const run = { runId: "retry", targetName: "test", transitions: 2 };
    await admin.query(`ALTER TABLE ${db.schema}.accounts ADD CONSTRAINT fail_update CHECK ("transitionsUsed" = 0)`);
    await assert.rejects(service.recordRun(tenantId, run), { code: "23514" });
    assert.deepEqual(await service.listRuns(tenantId), []);
    assert.equal((await service.getBudget(tenantId)).totalSpentCents, 0);
    await admin.query(`ALTER TABLE ${db.schema}.accounts DROP CONSTRAINT fail_update`);
    assert.equal((await service.recordRun(tenantId, run)).ok, true);
    assert.equal((await service.getBudget(tenantId)).totalSpentCents, 2);
  } finally {
    await admin.end();
    await service.close();
  }
});
