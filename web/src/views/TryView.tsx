import { useState } from "react";
import { Check, LayoutDashboard, Terminal } from "lucide-react";
import { NameForm } from "../components/NameGate";
import { clearSession, installCommand, saveSession, type Session } from "../lib/session";
import { CopyButton } from "../components/Primitives";
import type { ViewRoute } from "../lib/types";

const AGENT_PROMPT = `Verify my Stripe billing with the BillingProof MCP tools.
Run billingproof_verify, fix each failing invariant, rerun.
Stop only at 100/100 with heldOutPassed: true.`;

const MCP_ADD = "claude mcp add billingproof -- billingproof mcp";

export function TryView({
  session,
  onSession,
  onNavigate,
}: {
  session: Session;
  onSession: (s: Session) => void;
  onNavigate: (r: ViewRoute) => void;
}) {
  const [localOnly, setLocalOnly] = useState(false);
  const signedUp = Boolean(session.apiKey) || (localOnly && Boolean(session.name));
  const step = signedUp ? 2 : 1;

  const cmd = installCommand(session);
  const shown = installCommand(session, { revealKey: false });
  const first = session.name.split(" ")[0];

  return (
    <div className="try">
      <div className="try-bg" aria-hidden="true">
        <div className="orb orb-a" />
      </div>
      <ol className="try-steps">
        <li className={`try-step ${step === 1 ? "is-active" : "is-done"}`}>
          <div className="try-rail">
            <span className="try-num">{step > 1 ? <Check size={14} /> : 1}</span>
          </div>
          <div className="try-body">
            {step === 1 ? (
              <NameForm
                initialName={session.name}
                onCreated={(n, key) => onSession(saveSession({ name: n, apiKey: key }))}
                secondary={(n, focus) => (
                  <button
                    type="button"
                    className="cta cta-link"
                    onClick={() => {
                      if (!n) return focus();
                      setLocalOnly(true);
                      onSession(saveSession({ name: n }));
                    }}
                  >
                    Run locally
                  </button>
                )}
              />
            ) : (
              <div className="try-done">
                <span>
                  {session.apiKey ? "Account ready · $5 credit" : "Local mode"} · <b>{session.name}</b>
                </span>
                <button
                  type="button"
                  className="try-switch"
                  onClick={() => {
                    setLocalOnly(false);
                    onSession(clearSession());
                  }}
                >
                  Not you?
                </button>
              </div>
            )}
          </div>
        </li>

        <li className={`try-step ${step === 2 ? "is-active" : "is-todo"}`}>
          <div className="try-rail">
            <span className="try-num">2</span>
          </div>
          <div className="try-body">
            <h2 className="try-title">{step === 2 ? `Install, ${first}.` : "Install"}</h2>
            {step === 2 && (
              <div className="try-reveal">
                <div className="term" data-testid="install-cmd">
                  <div className="term-bar">
                    <span />
                    <span />
                    <span />
                    <Terminal size={12} />
                  </div>
                  <div className="term-body">
                    <code className="mono">
                      <span className="term-prompt">$</span> {shown}
                    </code>
                    <CopyButton text={cmd} label="Copy" variant="button" />
                  </div>
                </div>
                <p className="try-hint">
                  macOS &amp; Linux. {session.apiKey ? "API key included when copied." : "Runs offline with --local."}
                </p>
              </div>
            )}
          </div>
        </li>

        <li className={`try-step ${step === 2 ? "is-active" : "is-todo"}`}>
          <div className="try-rail">
            <span className="try-num">3</span>
          </div>
          <div className="try-body">
            <h2 className="try-title">Connect MCP, prompt your agent.</h2>
            {step === 2 && (
              <div className="try-reveal" style={{ animationDelay: "120ms" }}>
                <div className="term term-light">
                  <div className="term-body">
                    <code className="mono">{MCP_ADD}</code>
                    <CopyButton text={MCP_ADD} label="Copy" variant="button" />
                  </div>
                </div>
                <p className="term-label">Then paste this into your agent:</p>
                <div className="term term-light">
                  <div className="term-body term-body-col">
                    <pre className="mono">{AGENT_PROMPT}</pre>
                    <CopyButton text={AGENT_PROMPT} label="Copy prompt" variant="button" />
                  </div>
                </div>
                <div className="try-actions">
                  <a
                    href="#/dashboard"
                    className="cta cta-primary"
                    onClick={(e) => {
                      e.preventDefault();
                      onNavigate("dashboard");
                    }}
                  >
                    <LayoutDashboard size={16} /> Open dashboard
                  </a>
                  <a
                    href="#/start"
                    className="cta cta-link"
                    onClick={(e) => {
                      e.preventDefault();
                      onNavigate("quickstart");
                    }}
                  >
                    Full setup guide
                  </a>
                </div>
              </div>
            )}
          </div>
        </li>
      </ol>
    </div>
  );
}
