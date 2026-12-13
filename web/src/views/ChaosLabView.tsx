import { useEffect, useRef, useState } from "react";
import {
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  CreditCard,
  Play,
  RotateCcw,
  ShieldCheck,
  Wrench,
  XCircle,
} from "lucide-react";
import { INVARIANTS } from "../lib/invariants";
import type { DemoState, SimulatedRunInput } from "../lib/demoStore";
import type { InvariantId, ViewRoute } from "../lib/types";
import { Badge, BreakerGauge, CodeBlock, formatCents } from "../components/Primitives";

const INITIAL_BUGS: InvariantId[] = ["INV-SIG", "INV-IDEM", "INV-MONO", "INV-OVERAGE"];
const LAB_TARGET_URL = "http://127.0.0.1:4200";
const LAB_DRIVER = "examples/vibesynth.driver.json";
// Raw chaos transitions per run; the engine meters ceil(raw / 5), clamped to [1, 12].
const FULL_SWEEP_RAW = 36;
const FAST_CHECK_RAW = 8;

interface TerminalLine {
  id: number;
  text: string;
  tone?: "pass" | "fail" | "warn" | "muted";
}

export function ChaosLabView({
  demoState,
  onRecordLabRun,
  onDemoTopUp,
  onNavigate,
}: {
  demoState: DemoState;
  onRecordLabRun: (
    input: SimulatedRunInput
  ) =>
    | {
        ok: true;
        costCents: number;
        computeCostCents: number;
        meteredTransitions: number;
        newDefects: number;
      }
    | { ok: false; error: string };
  onDemoTopUp: () => void;
  onNavigate: (route: ViewRoute) => void;
}) {
  const [activeBugs, setActiveBugs] = useState<InvariantId[]>(INITIAL_BUGS);
  const [selectedInv, setSelectedInv] = useState<InvariantId>("INV-IDEM");
  const [running, setRunning] = useState(false);
  const [lastScore, setLastScore] = useState<number | null>(null);
  const [heldOutPassed, setHeldOutPassed] = useState<boolean>(false);
  const [breakerAlert, setBreakerAlert] = useState<string | null>(null);
  const nextLogId = useRef(3);
  const timerRef = useRef<number | null>(null);
  const terminalRef = useRef<HTMLDivElement | null>(null);
  const [logs, setLogs] = useState<TerminalLine[]>([
    {
      id: 1,
      text: `$ billingproof verify --driver ${LAB_DRIVER} --target-url ${LAB_TARGET_URL} --proxy-port 4299`,
      tone: "muted",
    },
    {
      id: 2,
      text: "Ready (simulated browser target). Click 'Run Full Chaos Sweep' to verify VibeSynth AI against all 6 Stripe invariants.",
      tone: "muted",
    },
  ]);

  const appendLogs = (entries: Array<{ text: string; tone?: TerminalLine["tone"] }>) => {
    setLogs((prev) => {
      const added = entries.map((e) => ({ id: nextLogId.current++, ...e }));
      return [...prev, ...added].slice(-24);
    });
  };

  // Keep the newest terminal output in view.
  useEffect(() => {
    const el = terminalRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [logs]);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
      }
    };
  }, []);

  const computeScore = (bugs: InvariantId[]) =>
    INVARIANTS.reduce((sum, inv) => (bugs.includes(inv.id) ? sum : sum + inv.weight), 0);

  const runVerification = (opts?: { only?: InvariantId; customBugs?: InvariantId[] }) => {
    setBreakerAlert(null);
    setRunning(true);

    const bugsNow = opts?.customBugs ?? activeBugs;
    const onlyId = opts?.only;
    const rawTransitions = onlyId ? FAST_CHECK_RAW : FULL_SWEEP_RAW;
    const seed = 918273;

    const checkedInvs = onlyId ? INVARIANTS.filter((i) => i.id === onlyId) : INVARIANTS;
    const failingChecked = checkedInvs.filter((i) => bugsNow.includes(i.id)).map((i) => i.id);
    const score = computeScore(bugsNow);
    const allClear = !onlyId && bugsNow.length === 0;

    const cmd = onlyId
      ? `$ billingproof verify --driver ${LAB_DRIVER} --target-url ${LAB_TARGET_URL} --proxy-port 4299 --only ${onlyId}`
      : `$ billingproof verify --driver ${LAB_DRIVER} --target-url ${LAB_TARGET_URL} --proxy-port 4299`;

    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
    }

    timerRef.current = window.setTimeout(() => {
      timerRef.current = null;
      const outcome = onRecordLabRun({
        targetName: "VibeSynth AI (Lab)",
        rawTransitions,
        failingInvariantIds: failingChecked,
        score,
        heldOutPassed: allClear ? true : null,
        summaryLine: onlyId
          ? `Fast-check --only ${onlyId}: ${failingChecked.length === 0 ? "PASS" : "FAIL"}`
          : allClear
            ? "6/6 invariants PASS + held-out random seed verified"
            : `Full chaos sweep: ${6 - bugsNow.length}/6 passed (${bugsNow.join(", ")} failing)`,
        seed,
      });

      if (!outcome.ok) {
        setBreakerAlert(outcome.error);
        appendLogs([
          { text: cmd, tone: "muted" },
          { text: `✗ ${outcome.error}`, tone: "fail" },
        ]);
        setRunning(false);
        return;
      }

      const newLines: Array<{ text: string; tone?: TerminalLine["tone"] }> = [
        { text: cmd, tone: "muted" },
      ];
      for (const inv of checkedInvs) {
        const failed = bugsNow.includes(inv.id);
        if (failed) {
          newLines.push({
            text: `  ✗ ${inv.id} (${inv.weight}pts) FAIL — ddmin shrunk ${inv.ddminRawCount} events -> ${inv.ddminShrunkTrace.length} minimal steps`,
            tone: "fail",
          });
        } else {
          newLines.push({
            text: `  ✓ ${inv.id} (${inv.weight}pts) PASS — liveness + invariant verified`,
            tone: "pass",
          });
        }
      }

      if (allClear) {
        newLines.push({
          text: `  ✓ HELD-OUT SEED (seed=${seed + 17}) PASS — zero oracle gaming detected`,
          tone: "pass",
        });
      }

      newLines.push({
        text: `  → Score: ${score}/100 | Simulated metering: ${rawTransitions} raw → ${outcome.meteredTransitions} metered transitions (${formatCents(outcome.computeCostCents)}) + ${outcome.newDefects} new unique defect(s) = ${formatCents(outcome.costCents)}`,
        tone: allClear ? "pass" : "warn",
      });

      appendLogs(newLines);
      setLastScore(score);
      setHeldOutPassed(allClear);
      if (failingChecked.length > 0) {
        setSelectedInv(failingChecked[0]);
      }
      setRunning(false);
    }, 380);
  };

  const handleApplyFixAndFastCheck = (invId: InvariantId) => {
    const nextBugs = activeBugs.filter((b) => b !== invId);
    setActiveBugs(nextBugs);
    runVerification({ only: invId, customBugs: nextBugs });
  };

  const handleSimulateBreakerTrip = () => {
    const remaining = Math.max(1, demoState.budget.breakerLimit - demoState.budget.breakerUsed);
    if (demoState.budget.breakerUsed < demoState.budget.breakerLimit) {
      onRecordLabRun({
        targetName: "VibeSynth AI (Lab)",
        rawTransitions: remaining * 5,
        meteredOverride: remaining,
        failingInvariantIds: activeBugs,
        score: computeScore(activeBugs),
        heldOutPassed: null,
        summaryLine: `Stress burst reached ${demoState.budget.breakerLimit}/${demoState.budget.breakerLimit} circuit breaker limit`,
        seed: 918299,
      });
    }
    setBreakerAlert(
      `HTTP 402 CIRCUIT_BREAKER_TRIPPED at ${demoState.budget.breakerLimit}/${demoState.budget.breakerLimit} transitions. Simulate a $10.00 top-up below (or connect a live bp_key_ in Dashboard for real Stripe Checkout).`
    );
    appendLogs([
      {
        text: `$ billingproof verify --driver ${LAB_DRIVER} --target-url ${LAB_TARGET_URL} --proxy-port 4299`,
        tone: "muted",
      },
      {
        text: `✗ HTTP 402 CIRCUIT_BREAKER_TRIPPED (${demoState.budget.breakerLimit}/${demoState.budget.breakerLimit} transitions). Runaway loop halted.`,
        tone: "fail",
      },
      {
        text: "  Simulated Checkout prompt ready (+$10.00 credit grant / +100 transitions).",
        tone: "warn",
      },
    ]);
  };

  const handleResetLab = () => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
      setRunning(false);
    }
    setActiveBugs(INITIAL_BUGS);
    setLastScore(null);
    setHeldOutPassed(false);
    setBreakerAlert(null);
    setSelectedInv("INV-IDEM");
    setLogs([
      {
        id: nextLogId.current++,
        text: "Reset VibeSynth AI (Lab) to initial 4-bug baseline (30/100).",
        tone: "muted",
      },
    ]);
  };

  const spec = INVARIANTS.find((i) => i.id === selectedInv) ?? INVARIANTS[0];
  const isSelectedBuggy = activeBugs.includes(spec.id);
  const liveScore = lastScore ?? computeScore(activeBugs);

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 18 }}>
      {/* Header + Controls */}
      <section className="card card-padded">
        <div
          style={{
            display: "flex",
            flexWrap: "wrap",
            alignItems: "center",
            justifyContent: "space-between",
            gap: 14,
          }}
        >
          <div>
            <p className="section-kicker">Interactive Chaos Lab</p>
            <h1 className="section-title">Experience the 100/100 hill-climbing loop in your browser</h1>
            <p style={{ margin: "4px 0 0", fontSize: 13.5, color: "var(--text-secondary)" }}>
              Run chaos sweeps against a simulated buggy Stripe app, inspect <code>ddmin</code> minimal traces, apply canonical fixes, and watch Stripe Billing meter every run into the Dashboard.
            </p>
          </div>
          <div style={{ display: "flex", flexWrap: "wrap", gap: 8 }}>
            <button
              type="button"
              className="btn btn-primary"
              onClick={() => runVerification()}
              disabled={running}
            >
              <Play size={14} />
              {running ? "Running Chaos..." : "Run Full Chaos Sweep"}
            </button>
            <button
              type="button"
              className="btn btn-danger"
              onClick={handleSimulateBreakerTrip}
              disabled={running}
            >
              <AlertTriangle size={14} />
              Trigger 402 Breaker
            </button>
            <button type="button" className="btn" onClick={handleResetLab}>
              <RotateCcw size={14} />
              Reset Bugs
            </button>
          </div>
        </div>

        {/* Live Telemetry Strip synced with Dashboard */}
        <div className="lab-telemetry-strip">
          <div>
            <div style={{ fontSize: 11.5, color: "var(--text-muted)" }}>Current Score</div>
            <div style={{ display: "flex", alignItems: "center", gap: 8, marginTop: 2 }}>
              <span className="tabular" style={{ fontSize: 22, fontWeight: 700 }}>
                {liveScore}/100
              </span>
              {heldOutPassed && (
                <Badge tone="pass" dot>
                  Held-Out PASS
                </Badge>
              )}
            </div>
          </div>
          <div>
            <div style={{ fontSize: 11.5, color: "var(--text-muted)" }}>Credit Balance</div>
            <div className="tabular" style={{ fontSize: 22, fontWeight: 700, marginTop: 2 }}>
              {formatCents(demoState.budget.remainingCreditsCents)}
            </div>
          </div>
          <div>
            <BreakerGauge
              used={demoState.budget.breakerUsed}
              limit={demoState.budget.breakerLimit}
              tripped={demoState.budget.breakerTripped}
            />
          </div>
          <button type="button" className="btn btn-sm" onClick={() => onNavigate("dashboard")}>
            Inspect Ledger <ArrowRight size={13} />
          </button>
        </div>
      </section>

      {breakerAlert && (
        <div className="banner banner-fail">
          <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
            <AlertTriangle size={16} />
            <span>{breakerAlert}</span>
          </div>
          <button
            type="button"
            className="btn btn-primary btn-sm"
            onClick={() => {
              onDemoTopUp();
              setBreakerAlert(null);
              appendLogs([
                {
                  text: "✓ Simulated top-up applied in Chaos Lab: +$10.00 credit & +100 transitions unlocked.",
                  tone: "pass",
                },
              ]);
            }}
          >
            <CreditCard size={13} />
            Simulate $10 Top-Up (+100 Transitions)
          </button>
        </div>
      )}

      {activeBugs.length === 0 && !heldOutPassed && !breakerAlert && (
        <div className="banner banner-pass">
          <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
            <ShieldCheck size={16} />
            <span>
              All 6 invariants fixed. Run the final full sweep to score 100/100 and verify the held-out seed.
            </span>
          </div>
          <button
            type="button"
            className="btn btn-primary btn-sm"
            onClick={() => runVerification()}
            disabled={running}
          >
            <Play size={13} />
            {running ? "Running…" : "Run Final Held-Out Sweep"}
          </button>
        </div>
      )}

      {/* Main Split: 6 Invariants Matrix + Inspector */}
      <div className="grid-2" style={{ alignItems: "start" }}>
        {/* Left: Invariant Cards + Terminal */}
        <div style={{ display: "flex", flexDirection: "column", gap: 14 }}>
          <div className="card">
            <div className="card-header">
              <h2 className="card-title">Target: VibeSynth AI — 6 Invariants</h2>
              <span className="mono" style={{ fontSize: 11.5, color: "var(--text-muted)" }}>
                {6 - activeBugs.length}/6 fixed
              </span>
            </div>
            <div style={{ display: "flex", flexDirection: "column" }}>
              {INVARIANTS.map((inv) => {
                const failing = activeBugs.includes(inv.id);
                const selected = selectedInv === inv.id;
                return (
                  <button
                    key={inv.id}
                    type="button"
                    onClick={() => setSelectedInv(inv.id)}
                    style={{
                      display: "flex",
                      alignItems: "center",
                      justifyContent: "space-between",
                      gap: 10,
                      padding: "11px 16px",
                      border: 0,
                      borderBottom: "1px solid var(--border-hairline)",
                      background: selected ? "var(--accent-indigo-soft)" : "transparent",
                      textAlign: "left",
                      width: "100%",
                    }}
                  >
                    <div style={{ display: "flex", alignItems: "center", gap: 10 }}>
                      {failing ? (
                        <XCircle size={16} color="var(--status-fail)" />
                      ) : (
                        <CheckCircle2 size={16} color="var(--status-pass)" />
                      )}
                      <div>
                        <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                          <span className="mono" style={{ fontWeight: 600, fontSize: 12.5 }}>
                            {inv.id}
                          </span>
                          <span style={{ fontSize: 13, fontWeight: 500, color: "var(--text-primary)" }}>
                            {inv.title}
                          </span>
                        </div>
                      </div>
                    </div>
                    <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                      <span className="tabular" style={{ fontSize: 12, color: "var(--text-muted)" }}>
                        {inv.weight}pts
                      </span>
                      <Badge tone={failing ? "fail" : "pass"}>{failing ? "FAIL" : "PASS"}</Badge>
                    </div>
                  </button>
                );
              })}
            </div>
          </div>

          <div className="terminal" aria-live="polite" ref={terminalRef}>
            {logs.map((line) => (
              <div
                key={line.id}
                className={`terminal-line ${line.tone ? `terminal-${line.tone}` : ""}`}
              >
                {line.text}
              </div>
            ))}
          </div>
        </div>

        {/* Right: ddmin Shrunk Trace & Canonical Fix */}
        <div className="card card-padded" style={{ display: "flex", flexDirection: "column", gap: 14 }}>
          <div
            style={{
              display: "flex",
              flexWrap: "wrap",
              alignItems: "center",
              justifyContent: "space-between",
              gap: 8,
            }}
          >
            <div style={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: 8 }}>
              <Badge tone={isSelectedBuggy ? "fail" : "pass"} dot>
                {spec.id} · {isSelectedBuggy ? "FAILING" : "PASSING"}
              </Badge>
              <span className="tabular" style={{ fontSize: 12, color: "var(--text-muted)" }}>
                Weight: {spec.weight} pts
              </span>
            </div>
            {isSelectedBuggy ? (
              <button
                type="button"
                className="btn btn-primary btn-sm"
                onClick={() => handleApplyFixAndFastCheck(spec.id)}
                disabled={running}
              >
                <Wrench size={13} />
                Apply Fix &amp; Fast-Check (--only {spec.id})
              </button>
            ) : (
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => {
                  setActiveBugs((prev) => (prev.includes(spec.id) ? prev : [...prev, spec.id]));
                  setLastScore(null);
                  setHeldOutPassed(false);
                }}
              >
                Re-inject Bug
              </button>
            )}
          </div>

          <div>
            <h3 className="card-title" style={{ marginBottom: 4 }}>
              {spec.title}
            </h3>
            <p style={{ margin: 0, fontSize: 13, color: "var(--text-secondary)" }}>{spec.property}</p>
          </div>

          <div
            style={{
              padding: "12px 14px",
              borderRadius: "var(--radius-md)",
              background: isSelectedBuggy ? "var(--status-fail-soft)" : "var(--status-pass-soft)",
              border: `1px solid ${isSelectedBuggy ? "var(--status-fail-border)" : "var(--status-pass-border)"}`,
            }}
          >
            <div
              className="mono"
              style={{
                fontSize: 11,
                fontWeight: 600,
                textTransform: "uppercase",
                letterSpacing: "0.05em",
                color: isSelectedBuggy ? "var(--status-fail)" : "var(--status-pass)",
                marginBottom: 6,
              }}
            >
              {isSelectedBuggy
                ? `Zeller ddmin Minimal Trace (${spec.ddminRawCount} noisy events -> ${spec.ddminShrunkTrace.length} minimal)`
                : "Invariant Verified — Zero Counterexamples"}
            </div>
            <div
              className="mono"
              style={{
                fontSize: 12,
                display: "flex",
                flexDirection: "column",
                gap: 4,
                overflowWrap: "anywhere",
              }}
            >
              {isSelectedBuggy ? (
                spec.ddminShrunkTrace.map((step, idx) => (
                  <div key={idx}>
                    {idx + 1}. {step}
                  </div>
                ))
              ) : (
                <div>✓ Passed: {spec.attackVector}</div>
              )}
            </div>
          </div>

          <div>
            <div className="label">Buggy Handler (Before)</div>
            <CodeBlock code={spec.buggySnippet} label="before.ts" />
          </div>

          <div>
            <div className="label">Canonical Fix Pattern (After)</div>
            <CodeBlock code={spec.fixedSnippet} label="after.ts" />
          </div>
        </div>
      </div>
    </div>
  );
}
