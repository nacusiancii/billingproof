import { Fragment, useCallback, useEffect, useRef, useState } from "react";
import {
  AlertTriangle,
  ChevronDown,
  ChevronRight,
  CreditCard,
  ExternalLink,
  Eye,
  EyeOff,
  FlaskConical,
  KeyRound,
  RefreshCw,
  ShieldCheck,
  Sparkles,
} from "lucide-react";
import {
  confirmTopUp,
  createAccount,
  createTopUp,
  fetchBudget,
  fetchRuns,
} from "../lib/api";
import { deriveMeterEventsFromRuns, type DemoState } from "../lib/demoStore";
import { saveSession, type Session } from "../lib/session";
import { NameGate } from "../components/NameGate";
import type { BudgetView, MeterEventRow, StoredRun, ViewRoute } from "../lib/types";
import {
  Badge,
  BreakerGauge,
  CopyButton,
  IdChip,
  formatCents,
  formatModeLabel,
  formatRelativeTime,
  isSafeHttpUrl,
} from "../components/Primitives";

type DisplayCurrency = "USD" | "EUR" | "GBP" | "INR";

// Approximate display-only FX rates. All metering and Credit Grants settle in USD.
const DISPLAY_FX: Record<DisplayCurrency, number> = {
  USD: 1,
  EUR: 0.92,
  GBP: 0.79,
  INR: 84,
};

export function DashboardView({
  session,
  onSession,
  serviceUrl,
  onServiceUrlChange,
  demoState,
  onDemoTopUp,
  onNavigate,
}: {
  session: Session;
  onSession: (s: Session) => void;
  serviceUrl: string;
  onServiceUrlChange: (url: string) => void;
  demoState: DemoState;
  onDemoTopUp: () => void;
  onNavigate: (route: ViewRoute) => void;
}) {
  const [apiKey, setApiKeyState] = useState<string>(session.apiKey);
  const setApiKey = (k: string) => {
    setApiKeyState(k);
    onSession(saveSession({ apiKey: k }));
  };
  const [mode, setMode] = useState<"demo" | "live">(session.apiKey ? "live" : "demo");
  const [gateOpen, setGateOpen] = useState(!session.apiKey);

  const [showConnect, setShowConnect] = useState(false);
  const [showKey, setShowKey] = useState(false);
  const [keyDraft, setKeyDraft] = useState(apiKey);
  const [urlDraft, setUrlDraft] = useState(serviceUrl);
  const [teamName, setTeamName] = useState("");
  const [teamEmail, setTeamEmail] = useState("");
  const [provisionToken, setProvisionToken] = useState("");
  const [showProvisionToken, setShowProvisionToken] = useState(false);
  const [currency, setCurrency] = useState<DisplayCurrency>("USD");

  const [liveBudget, setLiveBudget] = useState<BudgetView | null>(null);
  const [liveRuns, setLiveRuns] = useState<StoredRun[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const [topUpBusy, setTopUpBusy] = useState(false);
  const [pendingCheckout, setPendingCheckout] = useState<{
    sessionId: string;
    checkoutUrl: string;
  } | null>(null);
  const [confirmBusy, setConfirmBusy] = useState(false);

  const [expandedRunId, setExpandedRunId] = useState<string | null>(null);
  const [filterMode, setFilterMode] = useState<"all" | "failing" | "passing">("all");
  const [activeLedgerTab, setActiveLedgerTab] = useState<"runs" | "meters">("runs");
  const [connectNonce, setConnectNonce] = useState(0);
  const requestSeqRef = useRef(0);

  const loadLiveData = useCallback(async (url: string, key: string) => {
    const seq = ++requestSeqRef.current;
    setLoading(true);
    setError(null);
    try {
      const [b, r] = await Promise.all([fetchBudget(url, key), fetchRuns(url, key)]);
      if (seq !== requestSeqRef.current) return;
      setLiveBudget(b);
      setLiveRuns(r);
    } catch (err) {
      if (seq !== requestSeqRef.current) return;
      setLiveBudget(null);
      setLiveRuns([]);
      setError(err instanceof Error ? err.message : "Failed to connect to BillingProof service.");
    } finally {
      if (seq === requestSeqRef.current) {
        setLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    if (mode === "live" && apiKey) {
      void loadLiveData(serviceUrl, apiKey);
    }
  }, [mode, apiKey, serviceUrl, connectNonce, loadLiveData]);

  const budget: BudgetView | null = mode === "live" ? liveBudget : demoState.budget;
  const overageCents = budget
    ? Math.max(0, budget.totalSpentCents - budget.starterCreditsCents - budget.topUpCreditsCents)
    : 0;
  const runs: StoredRun[] = mode === "live" ? liveRuns : demoState.runs;
  const meterEvents: MeterEventRow[] =
    mode === "live" ? deriveMeterEventsFromRuns(liveRuns) : demoState.meterEvents;

  const filteredRuns = runs.filter((r) => {
    if (filterMode === "failing") return r.failingInvariantIds.length > 0;
    if (filterMode === "passing") return r.score === r.maxScore && r.heldOutPassed === true;
    return true;
  });

  const money = (cents: number): string => {
    if (currency === "USD") return formatCents(cents);
    return new Intl.NumberFormat("en", {
      style: "currency",
      currency,
      maximumFractionDigits: currency === "INR" ? 0 : 2,
    }).format((cents / 100) * DISPLAY_FX[currency]);
  };

  const switchToDemo = () => {
    requestSeqRef.current++;
    setMode("demo");
    setLoading(false);
    setError(null);
    setNotice(null);
    setPendingCheckout(null);
  };

  const handleConnectExisting = (e: React.FormEvent) => {
    e.preventDefault();
    const cleanedKey = keyDraft.trim();
    const cleanedUrl = urlDraft.trim().replace(/\/+$/, "");
    if (!cleanedKey) {
      setError("Paste a bp_key_... API key or create a new sandbox account.");
      return;
    }
    setLiveBudget(null);
    setLiveRuns([]);
    setPendingCheckout(null);
    onServiceUrlChange(cleanedUrl);
    setApiKey(cleanedKey);
    setMode("live");
    setConnectNonce((n) => n + 1);
    setShowConnect(false);
    setNotice("Connecting to live BillingProof service…");
  };

  const handleProvisionAccount = async () => {
    setLoading(true);
    setError(null);
    setNotice(null);
    const cleanedUrl = urlDraft.trim().replace(/\/+$/, "");
    try {
      const created = await createAccount(cleanedUrl, {
        name: teamName,
        email: teamEmail,
        provisionToken,
      });
      setLiveBudget(null);
      setLiveRuns([]);
      setPendingCheckout(null);
      onServiceUrlChange(cleanedUrl);
      if (teamName.trim()) onSession(saveSession({ name: teamName }));
      setApiKey(created.apiKey);
      setKeyDraft(created.apiKey);
      setMode("live");
      setShowConnect(false);
      setNotice(
        `Provisioned ${created.tenantId} (${created.customerId}) with $5.00 Starter Credit Grant. Copy your key from the Connect panel — it is stored only for this browser session.`
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : "Account provisioning failed.");
      setLoading(false);
    }
  };

  const handleTopUp = async () => {
    setError(null);
    setNotice(null);
    if (mode === "demo") {
      onDemoTopUp();
      setNotice(
        "Simulated $10.00 top-up applied in Sandbox Demo (+100 transitions, +$10.00 credit). Connect a live bp_key_ for real Stripe Checkout."
      );
      return;
    }
    if (!apiKey) return;
    setTopUpBusy(true);
    try {
      const res = await createTopUp(serviceUrl, apiKey);
      if (!isSafeHttpUrl(res.checkoutUrl)) {
        throw new Error("Service returned an invalid Checkout URL.");
      }
      setPendingCheckout({ sessionId: res.sessionId, checkoutUrl: res.checkoutUrl });
      window.open(res.checkoutUrl, "_blank", "noopener,noreferrer");
      setNotice(
        `Opened Stripe Checkout session ${res.sessionId}. After completing payment, click "Sync Top-Up Balance".`
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to create Stripe Checkout session.");
    } finally {
      setTopUpBusy(false);
    }
  };

  const handleConfirmPendingCheckout = async () => {
    if (!pendingCheckout || !apiKey) return;
    setConfirmBusy(true);
    setError(null);
    try {
      const out = await confirmTopUp(serviceUrl, apiKey, pendingCheckout.sessionId);
      setLiveBudget(out.budget);
      setPendingCheckout(null);
      setNotice(
        `Verified payment_status="paid" idempotently: +${formatCents(out.creditedCents)} Credit Grant and +${out.transitionsAdded} transitions unlocked.`
      );
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Top-up confirmation rejected.";
      // Stripe's /topup/success redirect already applies the credit idempotently,
      // so a subsequent /v1/topup/confirm returns 409 "already credited" — treat as synced and refresh!
      if (/already credited/i.test(msg)) {
        setPendingCheckout(null);
        await loadLiveData(serviceUrl, apiKey);
        setNotice(
          "Top-up already verified and credited via Stripe Checkout redirect. Budget refreshed."
        );
      } else {
        setError(msg);
      }
    } finally {
      setConfirmBusy(false);
    }
  };

  if (gateOpen && !apiKey) {
    return (
      <NameGate
        initialName={session.name}
        serviceUrl={serviceUrl}
        onCreated={(name, key) => {
          onSession(saveSession({ name, apiKey: key }));
          setApiKeyState(key);
          setKeyDraft(key);
          setMode("live");
          setGateOpen(false);
        }}
        onDemo={() => setGateOpen(false)}
        onHaveKey={() => {
          setGateOpen(false);
          setShowConnect(true);
        }}
      />
    );
  }

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 18 }}>
      {session.name && (
        <h1 className="dash-hello">
          Hi, {session.name.split(" ")[0]}.
        </h1>
      )}
      {/* Top Mode & Zero-Login Banner */}
      <div className="banner banner-indigo">
        <div style={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: 10 }}>
          {mode === "demo" ? (
            <>
              <Badge tone="warn" dot>
                DEMO DATA
              </Badge>
              <span style={{ fontSize: 13 }}>
                Simulated tenant, no login. Runs you trigger in <strong>Chaos Lab</strong> update this ledger.
              </span>
            </>
          ) : (
            <>
              <Badge tone="pass" dot>
                Connected Live Tenant
              </Badge>
              <span className="mono" style={{ fontSize: 12, color: "var(--text-secondary)" }}>
                {serviceUrl}
              </span>
            </>
          )}
        </div>

        <div style={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: 8 }}>
          <label
            style={{ display: "inline-flex", alignItems: "center", gap: 6, fontSize: 12, color: "var(--text-secondary)" }}
          >
            <span>Display</span>
            <select
              className="input"
              aria-label="Display currency"
              value={currency}
              onChange={(e) => setCurrency(e.target.value as DisplayCurrency)}
              style={{ width: "auto", height: 30, padding: "0 6px", fontSize: 12 }}
            >
              {(Object.keys(DISPLAY_FX) as DisplayCurrency[]).map((c) => (
                <option key={c} value={c}>
                  {c}
                </option>
              ))}
            </select>
          </label>
          {mode === "live" && (
            <>
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => void loadLiveData(serviceUrl, apiKey)}
                disabled={loading}
              >
                <RefreshCw size={13} />
                Refresh
              </button>
              <button type="button" className="btn btn-sm" onClick={switchToDemo}>
                Switch to Demo
              </button>
            </>
          )}
          <button
            type="button"
            className="btn btn-sm btn-primary"
            onClick={() => setShowConnect((v) => !v)}
          >
            <KeyRound size={13} />
            {mode === "live" ? "Change API Key" : "Connect Live bp_key_"}
          </button>
        </div>
      </div>

      {/* Expandable Live API Key / Provisioning Panel */}
      {showConnect && (
        <section className="card card-padded">
          <div className="grid-2">
            <form onSubmit={handleConnectExisting} style={{ display: "flex", flexDirection: "column", gap: 10 }}>
              <h3 className="card-title">Connect existing tenant key</h3>
              <div>
                <label className="label" htmlFor="bp-service-url">
                  Service URL (Railway or localhost)
                </label>
                <input
                  id="bp-service-url"
                  className="input"
                  value={urlDraft}
                  onChange={(e) => setUrlDraft(e.target.value)}
                />
              </div>
              <div>
                <label className="label" htmlFor="bp-api-key">
                  X-API-Key (<code>bp_key_...</code>, session-only)
                </label>
                <div style={{ display: "flex", gap: 6 }}>
                  <input
                    id="bp-api-key"
                    type={showKey ? "text" : "password"}
                    className="input"
                    value={keyDraft}
                    onChange={(e) => setKeyDraft(e.target.value)}
                    placeholder="bp_key_..."
                  />
                  <button
                    type="button"
                    className="btn btn-sm"
                    style={{ height: 36 }}
                    onClick={() => setShowKey((v) => !v)}
                    aria-label={showKey ? "Hide API key" : "Show API key"}
                  >
                    {showKey ? <EyeOff size={14} /> : <Eye size={14} />}
                  </button>
                </div>
              </div>
              <div style={{ display: "flex", gap: 8 }}>
                <button type="submit" className="btn btn-primary btn-sm" disabled={loading}>
                  Connect &amp; Load Live Ledger
                </button>
                {apiKey && (
                  <button
                    type="button"
                    className="btn btn-sm"
                    onClick={() => {
                      setApiKey("");
                      setKeyDraft("");
                      setLiveBudget(null);
                      setLiveRuns([]);
                      setMode("demo");
                    }}
                  >
                    Clear Session Key
                  </button>
                )}
              </div>
            </form>

            <div className="connect-divider">
              <h3 className="card-title">Mint new Stripe Sandbox tenant</h3>
              <div className="grid-2" style={{ gap: 10 }}>
                <div>
                  <label className="label" htmlFor="bp-team-name">
                    App / Team Name
                  </label>
                  <input
                    id="bp-team-name"
                    className="input"
                    value={teamName}
                    onChange={(e) => setTeamName(e.target.value)}
                    placeholder="Acme Billing"
                  />
                </div>
                <div>
                  <label className="label" htmlFor="bp-team-email">
                    Email (optional)
                  </label>
                  <input
                    id="bp-team-email"
                    className="input"
                    value={teamEmail}
                    onChange={(e) => setTeamEmail(e.target.value)}
                    placeholder="dev@acme.io"
                  />
                </div>
              </div>
              <div>
                <button
                  type="button"
                  className="btn btn-sm btn-ghost"
                  style={{ padding: "0 4px", height: 24 }}
                  aria-expanded={showProvisionToken}
                  aria-controls="bp-prov-token-field"
                  onClick={() => setShowProvisionToken((v) => !v)}
                >
                  {showProvisionToken ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
                  Dev provision token (optional)
                </button>
                {showProvisionToken && (
                  <div id="bp-prov-token-field" style={{ marginTop: 6 }}>
                    <label className="label" htmlFor="bp-prov-token">
                      <code>X-Provision-Token</code>, only if the hosted dev instance gates sign-up
                    </label>
                    <input
                      id="bp-prov-token"
                      type="password"
                      className="input"
                      value={provisionToken}
                      onChange={(e) => setProvisionToken(e.target.value)}
                      placeholder="Provision token"
                    />
                  </div>
                )}
              </div>
              <div>
                <button
                  type="button"
                  className="btn btn-sm"
                  onClick={() => void handleProvisionAccount()}
                  disabled={loading}
                >
                  <Sparkles size={13} />
                  POST /v1/accounts (+$5.00 Stripe Credit Grant)
                </button>
              </div>
            </div>
          </div>
        </section>
      )}

      {error && (
        <div className="banner banner-fail" role="alert">
          <span style={{ display: "inline-flex", alignItems: "center", gap: 8 }}>
            <AlertTriangle size={15} />
            {error}
          </span>
          <button type="button" className="btn btn-sm" onClick={() => setError(null)}>
            Dismiss
          </button>
        </div>
      )}

      {notice && (
        <div className="banner banner-pass" role="status">
          <span style={{ display: "inline-flex", alignItems: "center", gap: 8 }}>
            <ShieldCheck size={15} />
            {notice}
          </span>
          <button type="button" className="btn btn-sm" onClick={() => setNotice(null)}>
            Dismiss
          </button>
        </div>
      )}

      {/* Live Loading / Disconnected Guard (never leak demo numbers in live mode) */}
      {!budget ? (
        <section className="card card-padded" style={{ textAlign: "center", padding: "36px 24px" }}>
          <h2 className="card-title">
            {loading ? "Loading live tenant ledger…" : "Could not load live tenant"}
          </h2>
          <p style={{ margin: "6px auto 16px", maxWidth: 480, fontSize: 13.5, color: "var(--text-secondary)" }}>
            {loading
              ? `Fetching /v1/budget and /v1/runs from ${serviceUrl}.`
              : "Check your X-API-Key and service URL, or switch back to the zero-login Sandbox Demo."}
          </p>
          <div style={{ display: "inline-flex", gap: 8 }}>
            {!loading && (
              <button
                type="button"
                className="btn btn-primary btn-sm"
                onClick={() => void loadLiveData(serviceUrl, apiKey)}
              >
                <RefreshCw size={13} />
                Retry Connection
              </button>
            )}
            <button type="button" className="btn btn-sm" onClick={switchToDemo}>
              Switch to Sandbox Demo
            </button>
          </div>
        </section>
      ) : (
        <>
      {/* Circuit Breaker Tripped Alert */}
      {budget.breakerTripped && (
        <div className="banner banner-fail">
          <div style={{ display: "flex", alignItems: "center", gap: 10 }}>
            <AlertTriangle size={16} />
            <div>
              <strong>HTTP 402 CIRCUIT_BREAKER_TRIPPED</strong> — Execution paused at{" "}
              <span className="tabular">
                {budget.breakerUsed}/{budget.breakerLimit}
              </span>{" "}
              transitions to protect your Stripe meter spend.
            </div>
          </div>
          <button type="button" className="btn btn-primary btn-sm" onClick={() => void handleTopUp()}>
            <CreditCard size={13} />
            {mode === "demo"
              ? "Simulate +100 Transitions ($10)"
              : "Unlock +100 Transitions ($10 Stripe Checkout)"}
          </button>
        </div>
      )}

      {/* Pending Live Stripe Checkout Confirmation Bar */}
      {pendingCheckout && isSafeHttpUrl(pendingCheckout.checkoutUrl) && (
        <div className="banner banner-indigo">
          <div>
            <strong>Pending Stripe Checkout:</strong>{" "}
            <code style={{ fontSize: 12 }}>{pendingCheckout.sessionId}</code>
          </div>
          <div style={{ display: "flex", gap: 8 }}>
            <a
              className="btn btn-sm"
              href={pendingCheckout.checkoutUrl}
              target="_blank"
              rel="noreferrer"
            >
              Open Checkout <ExternalLink size={12} />
            </a>
            <button
              type="button"
              className="btn btn-primary btn-sm"
              onClick={() => void handleConfirmPendingCheckout()}
              disabled={confirmBusy}
            >
              {confirmBusy ? "Syncing…" : "Sync Top-Up Balance"}
            </button>
          </div>
        </div>
      )}

      {/* Top 4 KPI Cards */}
      <section className="grid-4">
        <div className="card card-padded">
          <div className="kpi-label">
            <span>Remaining Credits</span>
            <Badge tone={budget.remainingCreditsCents > 100 ? "pass" : "warn"}>
              {formatModeLabel(budget.mode)}
            </Badge>
          </div>
          <div className="kpi-value">{money(budget.remainingCreditsCents)}</div>
          <div className="kpi-sub">
            Starter <span className="tabular">{money(budget.starterCreditsCents)}</span> + Top-ups{" "}
            <span className="tabular">{money(budget.topUpCreditsCents)}</span>
          </div>
          {overageCents > 0 && (
            <div className="kpi-sub" style={{ color: "var(--status-fail)", fontWeight: 600 }}>
              Overage: <span className="tabular">{money(overageCents)}</span>
            </div>
          )}
          {currency !== "USD" && (
            <div className="kpi-sub" style={{ fontSize: 11.5, color: "var(--text-muted)" }}>
              Display preview in {currency} (approx.). Billed in USD.
            </div>
          )}
        </div>

        <div className="card card-padded">
          <div className="kpi-label">
            <span>Total Metered Spend</span>
            <span className="mono" style={{ fontSize: 11 }}>
              Compute + Outcome
            </span>
          </div>
          <div className="kpi-value">{money(budget.totalSpentCents)}</div>
          <div className="kpi-sub">
            Compute <span className="tabular">{money(budget.computeSpentCents)}</span> · Outcome{" "}
            <span className="tabular">{money(budget.outcomeSpentCents)}</span>
          </div>
        </div>

        <div className="card card-padded">
          <div className="kpi-label">
            <span>Circuit Breaker</span>
            <Badge tone={budget.breakerTripped ? "fail" : "indigo"} dot>
              {budget.breakerTripped ? "TRIPPED (402)" : "ARMED"}
            </Badge>
          </div>
          <div style={{ marginTop: 12 }}>
            <BreakerGauge
              used={budget.breakerUsed}
              limit={budget.breakerLimit}
              tripped={budget.breakerTripped}
            />
          </div>
          <div className="kpi-sub">
            {Math.max(0, budget.breakerLimit - budget.breakerUsed)} transitions headroom before pause
          </div>
        </div>

        <div className="card card-padded">
          <div className="kpi-label">
            <span>Unique Defects Caught</span>
            <span className="mono" style={{ fontSize: 11 }}>
              {money(50)} once
            </span>
          </div>
          <div className="kpi-value">{budget.uniqueDefectsCaught.length}</div>
          <div className="kpi-sub">Idempotent per tenant : target : invariant</div>
        </div>
      </section>

      {/* Stripe Billing Integration Strip */}
      <section className="card card-padded">
        <div
          style={{
            display: "flex",
            flexWrap: "wrap",
            alignItems: "center",
            justifyContent: "space-between",
            gap: 12,
            marginBottom: 12,
          }}
        >
          <div>
            <h2 className="card-title">Stripe Billing Primitives Active on This Tenant</h2>
            <p style={{ margin: "2px 0 0", fontSize: 12.5, color: "var(--text-secondary)" }}>
              Click any Stripe ID to copy. BillingProof enforces test/sandbox keys only (<code>sk_live_</code> rejected unconditionally).
            </p>
          </div>
          <div style={{ display: "flex", flexWrap: "wrap", gap: 8 }}>
            <button type="button" className="btn btn-sm" onClick={() => onNavigate("lab")}>
              <FlaskConical size={13} />
              Run Chaos in Lab
            </button>
            <button
              type="button"
              className="btn btn-primary btn-sm"
              onClick={() => void handleTopUp()}
              disabled={topUpBusy}
            >
              <CreditCard size={13} />
              {topUpBusy ? "Creating Checkout..." : "Top Up +$10.00 (+100 transitions)"}
            </button>
          </div>
        </div>

        <div style={{ display: "flex", flexWrap: "wrap", gap: 8 }}>
          <IdChip label="tenant" value={budget.tenantId} />
          <IdChip label="customer" value={budget.customerId} />
          {budget.creditGrantId && <IdChip label="credit_grant" value={budget.creditGrantId} />}
          {budget.transitionMeterId && (
            <IdChip label="bp_chaos_transition" value={budget.transitionMeterId} />
          )}
          {budget.defectMeterId && (
            <IdChip label="bp_defect_caught" value={budget.defectMeterId} />
          )}
        </div>
      </section>

      {/* Runs & Stripe Meter Event Ledger */}
      <section className="card">
        <div className="card-header">
          <div style={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: 12, minWidth: 0 }}>
            <div className="segmented" role="group" aria-label="Ledger view">
              <button
                type="button"
                aria-pressed={activeLedgerTab === "runs"}
                className={`segmented-btn ${activeLedgerTab === "runs" ? "active" : ""}`}
                onClick={() => setActiveLedgerTab("runs")}
              >
                Verification Runs ({runs.length})
              </button>
              <button
                type="button"
                aria-pressed={activeLedgerTab === "meters"}
                className={`segmented-btn ${activeLedgerTab === "meters" ? "active" : ""}`}
                onClick={() => setActiveLedgerTab("meters")}
              >
                Stripe Meter Events ({meterEvents.length})
                {mode === "live" && (
                  <span style={{ marginLeft: 4, color: "var(--text-muted)", fontWeight: 400 }}>
                    (derived from run receipts)
                  </span>
                )}
              </button>
            </div>
          </div>

          {activeLedgerTab === "runs" && (
            <div className="segmented" role="group" aria-label="Filter runs">
              {(
                [
                  ["all", "All"],
                  ["failing", "Failing"],
                  ["passing", "100/100"],
                ] as const
              ).map(([key, label]) => (
                <button
                  key={key}
                  type="button"
                  aria-pressed={filterMode === key}
                  className={`segmented-btn ${filterMode === key ? "active" : ""}`}
                  onClick={() => setFilterMode(key)}
                >
                  {label}
                </button>
              ))}
            </div>
          )}
        </div>

        {activeLedgerTab === "runs" ? (
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th style={{ width: 28 }} />
                  <th>Run</th>
                  <th>Target</th>
                  <th>Score</th>
                  <th>Held-Out</th>
                  <th>Transitions</th>
                  <th>Failing Invariants</th>
                  <th>Receipt Cost</th>
                  <th>When</th>
                </tr>
              </thead>
              <tbody>
                {filteredRuns.length === 0 ? (
                  <tr>
                    <td colSpan={9} style={{ textAlign: "center", padding: 28, color: "var(--text-muted)" }}>
                      No matching runs yet. Run a sweep in Chaos Lab or via <code>billingproof verify</code>.
                    </td>
                  </tr>
                ) : (
                  filteredRuns.map((run) => {
                    const open = expandedRunId === run.runId;
                    const perfect = run.score === run.maxScore && run.failingInvariantIds.length === 0;
                    return (
                      <Fragment key={run.runId}>
                        <tr
                          className="clickable"
                          onClick={() => setExpandedRunId(open ? null : run.runId)}
                        >
                          <td>
                            {open ? (
                              <ChevronDown size={14} color="var(--text-muted)" />
                            ) : (
                              <ChevronRight size={14} color="var(--text-muted)" />
                            )}
                          </td>
                          <td className="mono" style={{ fontSize: 12 }}>
                            {run.runId}
                          </td>
                          <td style={{ fontWeight: 500 }}>{run.targetName}</td>
                          <td>
                            <Badge tone={perfect ? "pass" : run.score >= 70 ? "warn" : "fail"}>
                              {run.score}/{run.maxScore}
                            </Badge>
                          </td>
                          <td>
                            {run.heldOutPassed === true ? (
                              <Badge tone="pass" dot>
                                PASS
                              </Badge>
                            ) : run.heldOutPassed === false ? (
                              <Badge tone="fail" dot>
                                FAIL
                              </Badge>
                            ) : (
                              <span style={{ color: "var(--text-muted)" }}>—</span>
                            )}
                          </td>
                          <td className="tabular" style={{ whiteSpace: "nowrap" }}>
                            {run.transitions}
                            {run.rawTransitions != null && (
                              <span style={{ marginLeft: 6, fontSize: 11, color: "var(--text-muted)" }}>
                                {run.rawTransitions} raw
                              </span>
                            )}
                          </td>
                          <td>
                            <div style={{ display: "flex", flexWrap: "wrap", gap: 4 }}>
                              {run.failingInvariantIds.length === 0 ? (
                                <span style={{ color: "var(--status-pass)", fontSize: 12, whiteSpace: "nowrap" }}>
                                  {perfect && run.heldOutPassed === true
                                    ? "All 6 passed"
                                    : "Targeted check passed"}
                                </span>
                              ) : (
                                run.failingInvariantIds.map((id) => (
                                  <Badge key={id} tone="fail">
                                    {id}
                                  </Badge>
                                ))
                              )}
                            </div>
                          </td>
                          <td className="tabular" style={{ fontWeight: 600 }}>
                            {money(run.receipt.costCents)}
                          </td>
                          <td style={{ fontSize: 12, color: "var(--text-muted)", whiteSpace: "nowrap" }}>
                            {formatRelativeTime(run.timestamp)}
                          </td>
                        </tr>
                        {open && (
                          <tr className="expanded-row">
                            <td colSpan={9}>
                              <div className="grid-2">
                                <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
                                  <div className="section-kicker" style={{ margin: 0 }}>
                                    Run Telemetry
                                  </div>
                                  <div style={{ fontSize: 13 }}>{run.summaryLine || "Deterministic verification run"}</div>
                                  <div style={{ display: "flex", flexWrap: "wrap", gap: 8 }}>
                                    <Badge tone="neutral">seed: {run.seed}</Badge>
                                    {run.durationMs && (
                                      <Badge tone="neutral">{run.durationMs}ms</Badge>
                                    )}
                                    <Badge tone={run.receipt.liveSubmitted ? "pass" : "warn"} dot>
                                      {run.receipt.liveSubmitted ? "Stripe Meter Submitted" : "Simulated (Demo)"}
                                    </Badge>
                                  </div>
                                </div>
                                <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
                                  <div className="section-kicker" style={{ margin: 0 }}>
                                    Stripe Meter Receipt Proof
                                  </div>
                                  <div style={{ fontSize: 12.5, color: "var(--text-secondary)" }}>
                                    Compute: <span className="tabular">{run.receipt.transitionsMetered} metered transitions = {money(run.receipt.computeCostCents)}</span>
                                    {" · "}
                                    Outcome: <span className="tabular">{run.receipt.defectsMetered} new defect(s) = {money(run.receipt.outcomeCostCents)}</span>
                                  </div>
                                  <div style={{ display: "flex", flexWrap: "wrap", gap: 6 }}>
                                    <IdChip label="meter_event" value={run.receipt.meterEventId} />
                                    {run.receipt.defectMeterEventIds.map((id) => (
                                      <IdChip key={id} label="defect_event" value={id} />
                                    ))}
                                    <CopyButton
                                      text={JSON.stringify(run, null, 2)}
                                      label="Copy JSON Receipt"
                                      variant="button"
                                    />
                                  </div>
                                </div>
                              </div>
                            </td>
                          </tr>
                        )}
                      </Fragment>
                    );
                  })
                )}
              </tbody>
            </table>
          </div>
        ) : (
          <div className="table-wrap">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Meter Event</th>
                  <th>Idempotency Identifier</th>
                  <th>Value</th>
                  <th>Cost</th>
                  <th>Note</th>
                  <th>When</th>
                </tr>
              </thead>
              <tbody>
                {meterEvents.length === 0 && (
                  <tr>
                    <td colSpan={6} style={{ textAlign: "center", padding: 28, color: "var(--text-muted)" }}>
                      No Stripe meter events yet. Each verification run emits one{" "}
                      <code>bp_chaos_transition</code> event, plus <code>bp_defect_caught</code> per new unique defect.
                    </td>
                  </tr>
                )}
                {meterEvents.map((ev) => (
                  <tr key={ev.id}>
                    <td>
                      <Badge tone={ev.eventName === "bp_defect_caught" ? "indigo" : "neutral"}>
                        {ev.eventName}
                      </Badge>
                    </td>
                    <td>
                      <IdChip value={ev.id} />
                    </td>
                    <td className="tabular">{ev.value}</td>
                    <td className="tabular" style={{ fontWeight: 600 }}>
                      {money(ev.costCents)}
                    </td>
                    <td style={{ fontSize: 12.5, color: "var(--text-secondary)" }}>{ev.note}</td>
                    <td style={{ fontSize: 12, color: "var(--text-muted)", whiteSpace: "nowrap" }}>
                      {formatRelativeTime(ev.timestamp)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
        </>
      )}
    </div>
  );
}
