export type BillingMode = "LIVE_STRIPE" | "UNCLAIMED_SANDBOX" | "LOCAL_SIM";

export interface SharedMetersState {
  transitionMeterId: string | null;
  transitionMeterEventName: string;
  defectMeterId: string | null;
  defectMeterEventName: string;
}

export interface MeterEventRecord {
  id: string;
  eventName: string;
  value: number;
  costCents: number;
  timestamp: string;
  liveSubmitted: boolean;
  note: string;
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

export interface TenantRecord {
  tenantId: string;
  name: string;
  email: string;
  createdAt: string;
  customerId: string;
  creditGrantId: string | null;
  starterCreditsCents: number;
  topUpCreditsCents: number;
  computeSpentCents: number;
  outcomeSpentCents: number;
  uniqueDefectsCaught: string[];
  transitionsUsed: number;
  breakerLimit: number;
  lastCheckoutUrl: string | null;
  lastCheckoutSessionId: string | null;
  recentMeterEvents: MeterEventRecord[];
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

export interface RecordRunInput {
  runId?: string;
  targetName: string;
  transitions: number;
  rawTransitions?: number;
  failingInvariantIds?: string[];
  score?: number;
  maxScore?: number;
  seed?: number;
  heldOutPassed?: boolean | null;
  summaryLine?: string;
  durationMs?: number;
}
