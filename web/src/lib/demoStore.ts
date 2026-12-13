import type { BudgetView, InvariantId, MeterEventRow, StoredRun } from "./types";

export const TRANSITION_COST_CENTS = 1;
export const DEFECT_OUTCOME_CENTS = 50;
export const TOPUP_AMOUNT_CENTS = 1000;
export const TOPUP_BREAKER_BONUS = 100;

export interface DemoState {
  budget: BudgetView;
  runs: StoredRun[];
  meterEvents: MeterEventRow[];
}

export function createInitialDemoState(): DemoState {
  const now = Date.now();
  const min = 60_000;

  const runs: StoredRun[] = [
    {
      runId: "run_9a4c1e82",
      timestamp: new Date(now - 4 * min).toISOString(),
      targetName: "LaunchCard",
      transitions: 38,
      rawTransitions: 44,
      failingInvariantIds: [],
      score: 100,
      maxScore: 100,
      seed: 424201,
      heldOutPassed: true,
      summaryLine: "6/6 invariants passed + held-out seed verified",
      durationMs: 1840,
      receipt: {
        mode: "SANDBOX_DEMO",
        transitionsMetered: 38,
        computeCostCents: 38,
        defectsMetered: 0,
        outcomeCostCents: 0,
        costCents: 38,
        meterEventId: "ten_demo7f2a_run_9a4c1e82_tr_38",
        defectMeterEventIds: [],
        liveSubmitted: false,
        remainingCreditsCents: 214,
        breakerUsed: 136,
        breakerLimit: 200,
        breakerTripped: false,
      },
    },
    {
      runId: "run_7c18b304",
      timestamp: new Date(now - 11 * min).toISOString(),
      targetName: "LaunchCard",
      transitions: 26,
      rawTransitions: 34,
      failingInvariantIds: ["INV-OVERAGE"],
      score: 80,
      maxScore: 100,
      seed: 424201,
      heldOutPassed: false,
      summaryLine: "Targeted --only INV-OVERAGE caught k=5 opt-out race",
      durationMs: 1120,
      receipt: {
        mode: "SANDBOX_DEMO",
        transitionsMetered: 26,
        computeCostCents: 26,
        defectsMetered: 1,
        outcomeCostCents: 50,
        costCents: 76,
        meterEventId: "ten_demo7f2a_run_7c18b304_tr_26",
        defectMeterEventIds: ["defect_ten_demo7f2a_launchcard_INV-OVERAGE"],
        liveSubmitted: false,
        remainingCreditsCents: 252,
        breakerUsed: 98,
        breakerLimit: 200,
        breakerTripped: false,
      },
    },
    {
      runId: "run_4f02d91a",
      timestamp: new Date(now - 24 * min).toISOString(),
      targetName: "VibeSynth AI",
      transitions: 34,
      rawTransitions: 41,
      failingInvariantIds: ["INV-IDEM"],
      score: 80,
      maxScore: 100,
      seed: 133709,
      heldOutPassed: false,
      summaryLine: "Re-ran after INV-MONO fix; INV-IDEM already metered ($0.00 outcome)",
      durationMs: 1490,
      receipt: {
        mode: "SANDBOX_DEMO",
        transitionsMetered: 34,
        computeCostCents: 34,
        defectsMetered: 0,
        outcomeCostCents: 0,
        costCents: 34,
        meterEventId: "ten_demo7f2a_run_4f02d91a_tr_34",
        defectMeterEventIds: [],
        liveSubmitted: false,
        remainingCreditsCents: 328,
        breakerUsed: 72,
        breakerLimit: 200,
        breakerTripped: false,
      },
    },
    {
      runId: "run_1b8e60c5",
      timestamp: new Date(now - 39 * min).toISOString(),
      targetName: "VibeSynth AI",
      transitions: 38,
      rawTransitions: 52,
      failingInvariantIds: ["INV-IDEM", "INV-MONO"],
      score: 60,
      maxScore: 100,
      seed: 133709,
      heldOutPassed: false,
      summaryLine: "Baseline chaos sweep — 2 unique billing defects caught",
      durationMs: 2110,
      receipt: {
        mode: "SANDBOX_DEMO",
        transitionsMetered: 38,
        computeCostCents: 38,
        defectsMetered: 2,
        outcomeCostCents: 100,
        costCents: 138,
        meterEventId: "ten_demo7f2a_run_1b8e60c5_tr_38",
        defectMeterEventIds: [
          "defect_ten_demo7f2a_vibesynth_ai_INV-IDEM",
          "defect_ten_demo7f2a_vibesynth_ai_INV-MONO",
        ],
        liveSubmitted: false,
        remainingCreditsCents: 362,
        breakerUsed: 38,
        breakerLimit: 200,
        breakerTripped: false,
      },
    },
  ];

  const meterEvents: MeterEventRow[] = [
    {
      id: "ten_demo7f2a_run_9a4c1e82_tr_38",
      eventName: "bp_chaos_transition",
      value: 38,
      costCents: 38,
      timestamp: runs[0].timestamp,
      liveSubmitted: false,
      note: "LaunchCard — 100/100 + held-out PASS (simulated)",
    },
    {
      id: "defect_ten_demo7f2a_launchcard_INV-OVERAGE",
      eventName: "bp_defect_caught",
      value: 1,
      costCents: 50,
      timestamp: runs[1].timestamp,
      liveSubmitted: false,
      note: "Unique defect caught: INV-OVERAGE (LaunchCard)",
    },
    {
      id: "ten_demo7f2a_run_7c18b304_tr_26",
      eventName: "bp_chaos_transition",
      value: 26,
      costCents: 26,
      timestamp: runs[1].timestamp,
      liveSubmitted: false,
      note: "LaunchCard — targeted overage sweep",
    },
    {
      id: "ten_demo7f2a_run_4f02d91a_tr_34",
      eventName: "bp_chaos_transition",
      value: 34,
      costCents: 34,
      timestamp: runs[2].timestamp,
      liveSubmitted: false,
      note: "VibeSynth AI — INV-IDEM deduped (0 outcome charge)",
    },
    {
      id: "defect_ten_demo7f2a_vibesynth_ai_INV-MONO",
      eventName: "bp_defect_caught",
      value: 1,
      costCents: 50,
      timestamp: runs[3].timestamp,
      liveSubmitted: false,
      note: "Unique defect caught: INV-MONO (VibeSynth AI)",
    },
    {
      id: "defect_ten_demo7f2a_vibesynth_ai_INV-IDEM",
      eventName: "bp_defect_caught",
      value: 1,
      costCents: 50,
      timestamp: runs[3].timestamp,
      liveSubmitted: false,
      note: "Unique defect caught: INV-IDEM (VibeSynth AI)",
    },
    {
      id: "ten_demo7f2a_run_1b8e60c5_tr_38",
      eventName: "bp_chaos_transition",
      value: 38,
      costCents: 38,
      timestamp: runs[3].timestamp,
      liveSubmitted: false,
      note: "VibeSynth AI — baseline chaos sweep",
    },
  ];

  const budget: BudgetView = {
    mode: "SANDBOX_DEMO",
    tenantId: "ten_demo7f2a",
    customerId: "cus_S9pSandboxDemo",
    starterCreditsCents: 500,
    topUpCreditsCents: 0,
    computeSpentCents: 136,
    outcomeSpentCents: 150,
    totalSpentCents: 286,
    remainingCreditsCents: 214,
    uniqueDefectsCaught: [
      "ten_demo7f2a:vibesynth_ai:INV-IDEM",
      "ten_demo7f2a:vibesynth_ai:INV-MONO",
      "ten_demo7f2a:launchcard:INV-OVERAGE",
    ],
    breakerUsed: 136,
    breakerLimit: 200,
    breakerTripped: false,
    transitionMeterId: "mtr_test_bp_chaos_transition",
    defectMeterId: "mtr_test_bp_defect_caught",
    creditGrantId: "cg_test_starter_500usd",
    lastCheckoutUrl: null,
  };

  return { budget, runs, meterEvents };
}

export function deriveMeterEventsFromRuns(runs: StoredRun[]): MeterEventRow[] {
  const out: MeterEventRow[] = [];
  for (const run of runs) {
    for (const defId of run.receipt.defectMeterEventIds ?? []) {
      out.push({
        id: defId,
        eventName: "bp_defect_caught",
        value: 1,
        costCents: DEFECT_OUTCOME_CENTS,
        timestamp: run.timestamp,
        liveSubmitted: run.receipt.liveSubmitted,
        note: `Unique defect caught (${run.targetName})`,
      });
    }
    out.push({
      id: run.receipt.meterEventId,
      eventName: "bp_chaos_transition",
      value: run.receipt.transitionsMetered,
      costCents: run.receipt.computeCostCents,
      timestamp: run.timestamp,
      liveSubmitted: run.receipt.liveSubmitted,
      note: run.summaryLine || `Verified ${run.targetName}`,
    });
  }
  return out;
}

export function applySimulatedRun(
  prev: DemoState,
  input: {
    targetName: string;
    transitions: number;
    failingInvariantIds: InvariantId[];
    score: number;
    heldOutPassed: boolean;
    summaryLine: string;
    seed: number;
  }
): { ok: true; next: DemoState; run: StoredRun } | { ok: false; error: string } {
  if (prev.budget.breakerUsed >= prev.budget.breakerLimit) {
    return {
      ok: false,
      error: `HTTP 402 CIRCUIT_BREAKER_TRIPPED at ${prev.budget.breakerUsed}/${prev.budget.breakerLimit} transitions. Top up +$10.00 via Stripe Checkout to unlock +100 transitions.`,
    };
  }

  const runId = `run_${Math.random().toString(16).slice(2, 10)}`;
  const targetSlug = input.targetName
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "_")
    .replace(/^_|_$/g, "");
  const timestamp = new Date().toISOString();

  const uniqueDefects = [...prev.budget.uniqueDefectsCaught];
  const newDefectIds: string[] = [];
  const newEvents: MeterEventRow[] = [];

  for (const inv of input.failingInvariantIds) {
    const key = `${prev.budget.tenantId}:${targetSlug}:${inv}`;
    if (uniqueDefects.includes(key)) continue;
    uniqueDefects.push(key);
    const eventId = `defect_${prev.budget.tenantId}_${targetSlug}_${inv}`;
    newDefectIds.push(eventId);
    newEvents.push({
      id: eventId,
      eventName: "bp_defect_caught",
      value: 1,
      costCents: DEFECT_OUTCOME_CENTS,
      timestamp,
      liveSubmitted: false,
      note: `Unique defect caught: ${inv} (${input.targetName})`,
    });
  }

  const computeCostCents = input.transitions * TRANSITION_COST_CENTS;
  const outcomeCostCents = newDefectIds.length * DEFECT_OUTCOME_CENTS;
  const costCents = computeCostCents + outcomeCostCents;

  const nextCompute = prev.budget.computeSpentCents + computeCostCents;
  const nextOutcome = prev.budget.outcomeSpentCents + outcomeCostCents;
  const nextBreakerUsed = prev.budget.breakerUsed + input.transitions;
  const nextRemaining = Math.max(
    0,
    prev.budget.starterCreditsCents + prev.budget.topUpCreditsCents - nextCompute - nextOutcome
  );

  const meterEventId = `${prev.budget.tenantId}_${runId}_tr_${input.transitions}`;
  newEvents.unshift({
    id: meterEventId,
    eventName: "bp_chaos_transition",
    value: input.transitions,
    costCents: computeCostCents,
    timestamp,
    liveSubmitted: false,
    note: input.summaryLine,
  });

  const run: StoredRun = {
    runId,
    timestamp,
    targetName: input.targetName,
    transitions: input.transitions,
    rawTransitions: input.transitions + 6,
    failingInvariantIds: input.failingInvariantIds,
    score: input.score,
    maxScore: 100,
    seed: input.seed,
    heldOutPassed: input.heldOutPassed,
    summaryLine: input.summaryLine,
    durationMs: 680 + input.transitions * 18,
    receipt: {
      mode: "SANDBOX_DEMO",
      transitionsMetered: input.transitions,
      computeCostCents,
      defectsMetered: newDefectIds.length,
      outcomeCostCents,
      costCents,
      meterEventId,
      defectMeterEventIds: newDefectIds,
      liveSubmitted: false,
      remainingCreditsCents: nextRemaining,
      breakerUsed: nextBreakerUsed,
      breakerLimit: prev.budget.breakerLimit,
      breakerTripped: nextBreakerUsed >= prev.budget.breakerLimit,
    },
  };

  const nextBudget: BudgetView = {
    ...prev.budget,
    computeSpentCents: nextCompute,
    outcomeSpentCents: nextOutcome,
    totalSpentCents: nextCompute + nextOutcome,
    remainingCreditsCents: nextRemaining,
    uniqueDefectsCaught: uniqueDefects,
    breakerUsed: nextBreakerUsed,
    breakerTripped: nextBreakerUsed >= prev.budget.breakerLimit,
  };

  return {
    ok: true,
    run,
    next: {
      budget: nextBudget,
      runs: [run, ...prev.runs],
      meterEvents: [...newEvents, ...prev.meterEvents].slice(0, 60),
    },
  };
}

export function applySimulatedTopUp(prev: DemoState): DemoState {
  const nextTopUp = prev.budget.topUpCreditsCents + TOPUP_AMOUNT_CENTS;
  const nextLimit = prev.budget.breakerLimit + TOPUP_BREAKER_BONUS;
  const nextRemaining = Math.max(
    0,
    prev.budget.starterCreditsCents + nextTopUp - prev.budget.totalSpentCents
  );
  const grantSuffix = Math.random().toString(16).slice(2, 8);
  return {
    ...prev,
    budget: {
      ...prev.budget,
      topUpCreditsCents: nextTopUp,
      remainingCreditsCents: nextRemaining,
      breakerLimit: nextLimit,
      breakerTripped: prev.budget.breakerUsed >= nextLimit,
      creditGrantId: `cg_test_topup_${grantSuffix}`,
    },
  };
}
