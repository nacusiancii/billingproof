import crypto from "node:crypto";
import type { PoolClient } from "pg";
import Stripe from "stripe";
import { ServiceStore } from "./store.js";
import type {
  BillingMode,
  BudgetView,
  RecordRunInput,
  RunReceipt,
  SharedMetersState,
  StoredRun,
  TenantRecord,
} from "./types.js";

export const TRANSITION_COST_CENTS = 1; // $0.01 per metered transition
export const DEFECT_OUTCOME_CENTS = 50; // $0.50 per unique defect caught
export const INITIAL_STARTER_CENTS = 500; // $5.00 starter credit grant
export const INITIAL_BREAKER_LIMIT = 200; // 200 transitions default cap
export const TOPUP_AMOUNT_CENTS = 1000; // $10.00 top-up
export const TOPUP_BREAKER_BONUS = 100; // +100 transitions per top-up

export interface StripeAdapter {
  customers: {
    create(params: Stripe.CustomerCreateParams): Promise<{ id: string }>;
  };
  billing: {
    meters: {
      list(params?: Stripe.Billing.MeterListParams): Promise<{ data: Array<{ id: string; event_name: string }> }>;
      create(params: Stripe.Billing.MeterCreateParams): Promise<{ id: string; event_name: string }>;
    };
    meterEvents: {
      create(params: Stripe.Billing.MeterEventCreateParams): Promise<unknown>;
    };
    creditGrants: {
      create(
        params: Stripe.Billing.CreditGrantCreateParams,
        options?: Stripe.RequestOptions
      ): Promise<{ id: string }>;
    };
  };
  checkout: {
    sessions: {
      create(params: Stripe.Checkout.SessionCreateParams): Promise<{ id: string; url: string | null }>;
      retrieve(id: string): Promise<{
        id: string;
        payment_status: string | null;
        customer?: string | { id: string } | null;
        amount_total?: number | null;
      }>;
    };
  };
}

export interface BillingProofServiceOptions {
  stripeSecretKey?: string | null;
  publicUrl?: string;
  databaseUrl: string;
  schema?: string;
  stripeClient?: StripeAdapter | null;
}

export function assertSafeStripeKey(key: string | null | undefined): string | null {
  const trimmed = key?.trim() ?? "";
  if (!trimmed) return null;
  if (/^(sk|rk)_live_/.test(trimmed)) {
    throw new Error(
      "Refusing live-mode Stripe key (sk_live_/rk_live_). BillingProof Service Layer accepts test/sandbox keys only."
    );
  }
  return trimmed;
}

export class BillingProofService {
  readonly mode: BillingMode;
  readonly publicUrl: string;
  private readonly stripe: StripeAdapter | null;
  private readonly store: ServiceStore;

  constructor(opts: BillingProofServiceOptions) {
    const safeKey = assertSafeStripeKey(opts.stripeSecretKey);
    this.publicUrl = (opts.publicUrl ?? "http://127.0.0.1:4300").replace(/\/+$/, "");
    this.store = new ServiceStore(opts.databaseUrl, opts.schema);

    if (opts.stripeClient) {
      this.stripe = opts.stripeClient;
      this.mode = safeKey?.startsWith("rkcs_test_") ? "UNCLAIMED_SANDBOX" : "LIVE_STRIPE";
    } else if (safeKey) {
      this.stripe = new Stripe(safeKey) as unknown as StripeAdapter;
      this.mode = safeKey.startsWith("rkcs_test_") ? "UNCLAIMED_SANDBOX" : "LIVE_STRIPE";
    } else {
      this.stripe = null;
      this.mode = "LOCAL_SIM";
    }
  }

  init() {
    return this.store.init();
  }

  async checkReady(): Promise<void> {
    if (!await this.store.meters()) throw new Error("Missing shared meter settings");
  }

  close() {
    return this.store.close();
  }

  private async ensureSharedMeters(): Promise<SharedMetersState> {
    const meters = await this.store.meters();
    if (!this.stripe || this.mode !== "LIVE_STRIPE" || (meters.transitionMeterId && meters.defectMeterId)) {
      return meters;
    }
    return this.store.provisionMeters(async (shared) => {
      try {
        const listed = await this.stripe!.billing.meters.list({ status: "active", limit: 100 });
        const existingByEvent = new Map(listed.data.map((m) => [m.event_name, m]));

        if (!shared.transitionMeterId) {
          const exact = existingByEvent.get("bp_chaos_transition");
          const fallback = listed.data.find((m) => m.event_name.startsWith("bp_chaos_transition"));
          const found = exact ?? fallback;
          if (found) {
            shared.transitionMeterId = found.id;
            shared.transitionMeterEventName = found.event_name;
          } else {
            const created = await this.createMeterWithFallback(
              "BillingProof Chaos Transitions",
              "bp_chaos_transition"
            );
            shared.transitionMeterId = created.id;
            shared.transitionMeterEventName = created.event_name;
          }
        }

        if (!shared.defectMeterId) {
          const exact = existingByEvent.get("bp_defect_caught");
          const fallback = listed.data.find((m) => m.event_name.startsWith("bp_defect_caught"));
          const found = exact ?? fallback;
          if (found) {
            shared.defectMeterId = found.id;
            shared.defectMeterEventName = found.event_name;
          } else {
            const created = await this.createMeterWithFallback(
              "BillingProof Proven Defects Caught",
              "bp_defect_caught"
            );
            shared.defectMeterId = created.id;
            shared.defectMeterEventName = created.event_name;
          }
        }
      } catch (err) {
        console.error("[BillingProofService] Shared meter provisioning warning:", err);
      }
    });
  }

  private async createMeterWithFallback(
    displayName: string,
    baseEventName: string
  ): Promise<{ id: string; event_name: string }> {
    const payload = (eventName: string): Stripe.Billing.MeterCreateParams => ({
      display_name: displayName,
      event_name: eventName,
      default_aggregation: { formula: "sum" },
      customer_mapping: {
        event_payload_key: "stripe_customer_id",
        type: "by_id",
      },
      value_settings: { event_payload_key: "value" },
    });

    try {
      return await this.stripe!.billing.meters.create(payload(baseEventName));
    } catch {
      const suffix = crypto.randomBytes(2).toString("hex");
      return await this.stripe!.billing.meters.create(payload(`${baseEventName}_${suffix}`));
    }
  }

  async createAccount(input?: { name?: string; email?: string }): Promise<{
    apiKey: string;
    tenantId: string;
    customerId: string;
    starterCreditsCents: number;
    breakerLimit: number;
    mode: BillingMode;
    creditGrantId: string | null;
    transitionMeterId: string | null;
    defectMeterId: string | null;
  }> {
    const shared = await this.ensureSharedMeters();

    const tenantId = `ten_${crypto.randomBytes(6).toString("hex")}`;
    const apiKey = `bp_key_${crypto.randomBytes(18).toString("hex")}`;
    const name = input?.name?.trim() || `BillingProof Team (${tenantId})`;
    const email = input?.email?.trim() || `${tenantId}@billingproof.local`;

    let customerId = `cus_local_${crypto.randomBytes(6).toString("hex")}`;
    let creditGrantId: string | null = null;

    if (this.stripe) {
      const cust = await this.stripe.customers.create({
        name,
        email,
        metadata: { product: "billingproof", tenant_id: tenantId },
      });
      customerId = cust.id;

      if (this.mode === "LIVE_STRIPE") {
        try {
          const grant = await this.stripe.billing.creditGrants.create(
            {
              customer: customerId,
              name: "BillingProof Starter Credits ($5.00)",
              amount: {
                type: "monetary",
                monetary: { currency: "usd", value: INITIAL_STARTER_CENTS },
              },
              applicability_config: { scope: { price_type: "metered" } },
              category: "promotional",
            },
            { idempotencyKey: `starter_grant_${tenantId}` }
          );
          creditGrantId = grant.id;
        } catch (err) {
          console.error("[BillingProofService] creditGrants.create warning:", err);
        }
      }
    }

    await this.store.createAccount(apiKey, {
      tenantId, name, email, createdAt: new Date().toISOString(), customerId, creditGrantId,
      starterCreditsCents: INITIAL_STARTER_CENTS,
      breakerLimit: INITIAL_BREAKER_LIMIT,
    });

    return {
      apiKey,
      tenantId,
      customerId,
      starterCreditsCents: INITIAL_STARTER_CENTS,
      breakerLimit: INITIAL_BREAKER_LIMIT,
      mode: this.mode,
      creditGrantId,
      transitionMeterId: shared.transitionMeterId,
      defectMeterId: shared.defectMeterId,
    };
  }

  tenantId(apiKey: string) {
    return this.store.tenantId(apiKey);
  }

  async getBudget(tenantId: string): Promise<BudgetView> {
    return this.budgetView(await this.store.account(tenantId), await this.store.meters());
  }

  private budgetView(tenant: TenantRecord, shared: SharedMetersState): BudgetView {
    return {
      mode: this.mode,
      tenantId: tenant.tenantId,
      customerId: tenant.customerId,
      starterCreditsCents: tenant.starterCreditsCents,
      topUpCreditsCents: tenant.topUpCreditsCents,
      computeSpentCents: tenant.computeSpentCents,
      outcomeSpentCents: tenant.outcomeSpentCents,
      totalSpentCents: tenant.computeSpentCents + tenant.outcomeSpentCents,
      remainingCreditsCents: remainingCredits(tenant),
      uniqueDefectsCaught: [...tenant.uniqueDefectsCaught],
      breakerUsed: tenant.transitionsUsed,
      breakerLimit: tenant.breakerLimit,
      breakerTripped: tenant.transitionsUsed >= tenant.breakerLimit,
      transitionMeterId: shared.transitionMeterId,
      defectMeterId: shared.defectMeterId,
      creditGrantId: tenant.creditGrantId,
      lastCheckoutUrl: tenant.lastCheckoutUrl,
    };
  }

  listRuns(tenantId: string) {
    return this.store.listRuns(tenantId);
  }

  async recordRun(
    tenantId: string,
    input: RecordRunInput
  ): Promise<
    | { ok: true; runId: string; receipt: RunReceipt; idempotentReplay?: boolean }
    | {
        ok: false;
        statusCode: 402;
        body: Record<string, unknown>;
      }
  > {
    const shared = await this.ensureSharedMeters();
    return this.store.withAccount(tenantId, async (tenant, db) => {
      const runId = input.runId?.trim() || `run_${crypto.randomBytes(4).toString("hex")}`;

      // Idempotent run replay protection per tenant
      const existing = await this.store.findRun(db, tenantId, runId);
      if (existing) {
        return { ok: true, runId: existing.runId, receipt: existing.receipt, idempotentReplay: true };
      }

      // Enforce circuit breaker before metering
      if (tenant.transitionsUsed >= tenant.breakerLimit) {
        const topup = await this.getOrCreatePendingTopUpLocked(tenant, db);
        return {
          ok: false,
          statusCode: 402,
          body: {
            error: "CIRCUIT_BREAKER_TRIPPED",
            message: `Circuit breaker paused at ${tenant.transitionsUsed}/${tenant.breakerLimit} transitions. Top up via Stripe Checkout to unlock +${TOPUP_BREAKER_BONUS} transitions.`,
            checkoutUrl: topup.checkoutUrl,
            sessionId: topup.sessionId,
            remainingCreditsCents: remainingCredits(tenant),
            breakerUsed: tenant.transitionsUsed,
            breakerLimit: tenant.breakerLimit,
          },
        };
      }

      const transitions = Math.max(1, Math.floor(Number(input.transitions) || 1));
      const targetName = (input.targetName || "TargetApp").trim();
      const targetSlug = targetName.toLowerCase().replace(/[^a-z0-9]+/g, "_").replace(/^_|_$/g, "") || "target";
      const failingIds = Array.isArray(input.failingInvariantIds)
        ? Array.from(new Set(input.failingInvariantIds.map((x) => String(x).trim()).filter(Boolean)))
        : [];

      const computeCostCents = transitions * TRANSITION_COST_CENTS;
      const transitionIdentifier = `${tenant.tenantId}_${runId}_tr_${transitions}`;
      let liveSubmitted = false;

      // 1. Usage-based transition meter event (bp_chaos_transition)
      if (this.stripe && this.mode === "LIVE_STRIPE" && shared.transitionMeterEventName) {
        try {
          await this.stripe.billing.meterEvents.create({
            event_name: shared.transitionMeterEventName,
            identifier: transitionIdentifier,
            payload: {
              stripe_customer_id: tenant.customerId,
              value: String(transitions),
            },
          });
          liveSubmitted = true;
        } catch (err) {
          console.error("[BillingProofService] transition meterEvents.create failed:", err);
        }
      }

      // 2. Outcome-based defect meter event (bp_defect_caught) — strictly idempotent per tenant:target:invariantId
      const newDefects: string[] = [];
      const defectMeterEventIds: string[] = [];

      for (const invId of failingIds) {
        const defectKey = `${tenant.tenantId}:${targetSlug}:${invId}`;
        if (tenant.uniqueDefectsCaught.includes(defectKey)) continue;

        const defectIdentifier = `defect_${tenant.tenantId}_${targetSlug}_${invId}`;
        let defectLive = false;
        let submissionFailed = false;
        if (this.stripe && this.mode === "LIVE_STRIPE" && shared.defectMeterEventName) {
          try {
            await this.stripe.billing.meterEvents.create({
              event_name: shared.defectMeterEventName,
              identifier: defectIdentifier,
              payload: {
                stripe_customer_id: tenant.customerId,
                value: "1",
              },
            });
            defectLive = true;
          } catch (err) {
            submissionFailed = true;
            console.error("[BillingProofService] defect meterEvents.create failed:", err);
          }
        }
        // If live Stripe submission failed, leave defect uncaught so next run can submit cleanly
        if (submissionFailed) continue;

        tenant.uniqueDefectsCaught.push(defectKey);
        newDefects.push(invId);
        defectMeterEventIds.push(defectIdentifier);

        tenant.recentMeterEvents.unshift({
          id: defectIdentifier,
          eventName: shared.defectMeterEventName,
          value: 1,
          costCents: DEFECT_OUTCOME_CENTS,
          timestamp: new Date().toISOString(),
          liveSubmitted: defectLive,
          note: `Proven defect caught: ${invId} (${targetName})`,
        });
      }

      const outcomeCostCents = newDefects.length * DEFECT_OUTCOME_CENTS;
      const costCents = computeCostCents + outcomeCostCents;

      tenant.transitionsUsed += transitions;
      tenant.computeSpentCents += computeCostCents;
      tenant.outcomeSpentCents += outcomeCostCents;
      tenant.recentMeterEvents.unshift({
        id: transitionIdentifier,
        eventName: shared.transitionMeterEventName,
        value: transitions,
        costCents: computeCostCents,
        timestamp: new Date().toISOString(),
        liveSubmitted,
        note: input.summaryLine || `Verified ${targetName}`,
      });
      tenant.recentMeterEvents = tenant.recentMeterEvents.slice(0, 50);

      const receipt: RunReceipt = {
        mode: this.mode,
        transitionsMetered: transitions,
        computeCostCents,
        defectsMetered: newDefects.length,
        outcomeCostCents,
        costCents,
        meterEventId: transitionIdentifier,
        defectMeterEventIds,
        liveSubmitted,
        remainingCreditsCents: remainingCredits(tenant),
        breakerUsed: tenant.transitionsUsed,
        breakerLimit: tenant.breakerLimit,
        breakerTripped: tenant.transitionsUsed >= tenant.breakerLimit,
      };

      const storedRun: StoredRun = {
        runId,
        timestamp: new Date().toISOString(),
        targetName,
        transitions,
        rawTransitions: input.rawTransitions,
        failingInvariantIds: failingIds,
        score: Number(input.score ?? 0),
        maxScore: Number(input.maxScore ?? 100),
        seed: Number(input.seed ?? 0),
        heldOutPassed: input.heldOutPassed ?? null,
        summaryLine: input.summaryLine,
        durationMs: input.durationMs,
        receipt,
      };

      await this.store.addRun(db, tenantId, storedRun);

      return { ok: true, runId, receipt };
    });
  }

  private async getOrCreatePendingTopUpLocked(tenant: TenantRecord, db: PoolClient): Promise<{
    checkoutUrl: string;
    sessionId: string;
    liveStripe: boolean;
  }> {
    // Reuse an unapplied Checkout session if one was already generated for this breaker trip
    if (
      tenant.lastCheckoutSessionId &&
      tenant.lastCheckoutUrl &&
      await this.store.isPending(db, tenant.lastCheckoutSessionId)
    ) {
      return {
        checkoutUrl: tenant.lastCheckoutUrl,
        sessionId: tenant.lastCheckoutSessionId,
        liveStripe: Boolean(this.stripe),
      };
    }
    return this.createTopUpLocked(tenant, db);
  }

  private async createTopUpLocked(tenant: TenantRecord, db: PoolClient): Promise<{
    checkoutUrl: string;
    sessionId: string;
    liveStripe: boolean;
  }> {
    if (this.stripe) {
      const session = await this.stripe.checkout.sessions.create({
        mode: "payment",
        customer: tenant.customerId,
        line_items: [
          {
            price_data: {
              currency: "usd",
              product_data: {
                name: "BillingProof Verification Credits (+$10.00 / +100 transitions)",
              },
              unit_amount: TOPUP_AMOUNT_CENTS,
            },
            quantity: 1,
          },
        ],
        success_url: `${this.publicUrl}/topup/success?session_id={CHECKOUT_SESSION_ID}`,
        cancel_url: `${this.publicUrl}/topup/cancel`,
      });
      const checkoutUrl =
        session.url ?? `${this.publicUrl}/topup/success?session_id=${encodeURIComponent(session.id)}`;
      tenant.lastCheckoutUrl = checkoutUrl;
      tenant.lastCheckoutSessionId = session.id;
      await this.store.addCheckout(db, session.id, tenant.tenantId);
      return { checkoutUrl, sessionId: session.id, liveStripe: true };
    }

    const simId = `cs_sim_${crypto.randomBytes(6).toString("hex")}`;
    const simUrl = `${this.publicUrl}/topup/success?session_id=${encodeURIComponent(simId)}`;
    tenant.lastCheckoutUrl = simUrl;
    tenant.lastCheckoutSessionId = simId;
    await this.store.addCheckout(db, simId, tenant.tenantId);
    return { checkoutUrl: simUrl, sessionId: simId, liveStripe: false };
  }

  createTopUp(tenantId: string) {
    return this.store.withAccount(tenantId, (tenant, db) => this.createTopUpLocked(tenant, db));
  }

  async confirmTopUp(opts: {
    sessionId: string;
    tenantId?: string;
  }): Promise<{
    ok: boolean;
    statusCode: 200 | 400 | 403 | 404 | 409;
    reason?: string;
    budget?: BudgetView;
  }> {
    const sessionId = opts.sessionId?.trim();
    if (!sessionId) {
      return { ok: false, statusCode: 400, reason: "sessionId is required." };
    }

    const owner = await this.store.checkoutOwner(sessionId);
    if (!owner) {
      return { ok: false, statusCode: 404, reason: `Unknown Checkout session ${sessionId}.` };
    }
    if (opts.tenantId && owner !== opts.tenantId) {
      return { ok: false, statusCode: 403, reason: "Checkout session belongs to a different tenant." };
    }
    const shared = await this.store.meters();
    return this.store.withAccount(owner, async (tenant, db) => {
      if (!(await this.store.isPending(db, sessionId))) {
        return {
          ok: false,
          statusCode: 409,
          reason: `Checkout session ${sessionId} was already credited.`,
          budget: this.budgetView(tenant, shared),
        };
      }

      if (!this.stripe && !sessionId.startsWith("cs_sim_")) {
        return { ok: false, statusCode: 409, reason: "Stripe is required to verify this Checkout session." };
      }
      if (this.stripe) {
        const session = await this.stripe.checkout.sessions.retrieve(sessionId);
        if (session.payment_status !== "paid") {
          return {
            ok: false,
            statusCode: 409,
            reason: `Checkout session ${sessionId} has payment_status='${session.payment_status ?? "unknown"}', expected 'paid'.`,
          };
        }
        const sessionCust =
          typeof session.customer === "string"
            ? session.customer
            : session.customer && typeof session.customer === "object"
              ? session.customer.id
              : null;
        if (sessionCust && sessionCust !== tenant.customerId) {
          return {
            ok: false,
            statusCode: 403,
            reason: `Checkout session customer mismatch.`,
          };
        }
        if (typeof session.amount_total === "number" && session.amount_total < TOPUP_AMOUNT_CENTS) {
          return {
            ok: false,
            statusCode: 409,
            reason: `Checkout session amount ${session.amount_total} is below required ${TOPUP_AMOUNT_CENTS}.`,
          };
        }
      }

      if (this.stripe && this.mode === "LIVE_STRIPE") {
        try {
          const grant = await this.stripe.billing.creditGrants.create(
            {
              customer: tenant.customerId,
              name: "BillingProof Top-Up Credits ($10.00)",
              amount: {
                type: "monetary",
                monetary: { currency: "usd", value: TOPUP_AMOUNT_CENTS },
              },
              applicability_config: { scope: { price_type: "metered" } },
              category: "paid",
            },
            { idempotencyKey: `topup_grant_${sessionId}` }
          );
          tenant.creditGrantId = grant.id;
        } catch (err) {
          console.error("[BillingProofService] top-up credit grant warning:", err);
        }
      }

      await this.store.markApplied(db, sessionId);
      tenant.topUpCreditsCents += TOPUP_AMOUNT_CENTS;
      tenant.breakerLimit += TOPUP_BREAKER_BONUS;
      return {
        ok: true,
        statusCode: 200,
        budget: this.budgetView(tenant, shared),
      };
    });
  }
}

function remainingCredits(t: TenantRecord) {
  return Math.max(0, t.starterCreditsCents + t.topUpCreditsCents - t.computeSpentCents - t.outcomeSpentCents);
}
