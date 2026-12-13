export type BillingMode = "LIVE_STRIPE" | "UNCLAIMED_SANDBOX" | "LOCAL_SIM" | "SANDBOX_DEMO";

export interface HealthResponse {
  ok: boolean;
  service: string;
  mode: BillingMode;
  uptimeSeconds: number;
}

export interface RunReceipt {
  mode: BillingMode;
  transitionsMetered: number;
  computeCostCents: number;
  defectsMetered: number;
  outcomeCostCents: number;
  costCents: number;
  meterEventId: string;
  defectMeterEventIds: string[];
  liveSubmitted: boolean;
  remainingCreditsCents: number;
  breakerUsed: number;
  breakerLimit: number;
  breakerTripped: boolean;
}

export interface StoredRun {
  runId: string;
  timestamp: string;
  targetName: string;
  transitions: number;
  rawTransitions?: number;
  failingInvariantIds: string[];
  score: number;
  maxScore: number;
  seed: number;
  heldOutPassed?: boolean | null;
  summaryLine?: string;
  durationMs?: number;
  receipt: RunReceipt;
}

export interface BudgetView {
  mode: BillingMode;
  tenantId: string;
  customerId: string;
  starterCreditsCents: number;
  topUpCreditsCents: number;
  computeSpentCents: number;
  outcomeSpentCents: number;
  totalSpentCents: number;
  remainingCreditsCents: number;
  uniqueDefectsCaught: string[];
  breakerUsed: number;
  breakerLimit: number;
  breakerTripped: boolean;
  transitionMeterId: string | null;
  defectMeterId: string | null;
  creditGrantId: string | null;
  lastCheckoutUrl: string | null;
}

export interface MeterEventRow {
  id: string;
  eventName: "bp_chaos_transition" | "bp_defect_caught";
  value: number;
  costCents: number;
  timestamp: string;
  liveSubmitted: boolean;
  note: string;
}

export interface CreateAccountResponse {
  apiKey: string;
  tenantId: string;
  customerId: string;
  starterCreditsCents: number;
  breakerLimit: number;
  mode: BillingMode;
  creditGrantId: string | null;
  transitionMeterId: string | null;
  defectMeterId: string | null;
}

export interface TopUpResponse {
  checkoutUrl: string;
  sessionId: string;
  liveStripe: boolean;
}

export type InvariantId =
  | "INV-SIG"
  | "INV-IDEM"
  | "INV-MONO"
  | "INV-REVOKE"
  | "INV-OVERAGE"
  | "INV-COMMUTE";

export interface InvariantSpec {
  id: InvariantId;
  weight: number;
  title: string;
  property: string;
  attackVector: string;
  canonicalFix: string;
  ddminRawCount: number;
  ddminShrunkTrace: string[];
  buggySnippet: string;
  fixedSnippet: string;
}

export type ViewRoute = "home" | "try" | "how" | "quickstart" | "dashboard" | "lab" | "design-system";
