import { useState } from "react";
import { ArrowRight, FlaskConical, LayoutDashboard } from "lucide-react";
import {
  INVARIANTS,
  LAUNCHCARD_DRIVER_JSON,
  SUBPROCESS_PROTOCOL_EXAMPLE,
  VIBESYNTH_DRIVER_JSON,
} from "../lib/invariants";
import type { InvariantId, ViewRoute } from "../lib/types";
import { CodeBlock, CopyButton } from "../components/Primitives";

const INSTALL_CMD =
  "curl -fsSL https://github.com/nacusiancii/billingproof/releases/latest/download/install.sh | sh";

export function QuickStartView({
  serviceUrl,
  onNavigate,
}: {
  serviceUrl: string;
  onNavigate: (route: ViewRoute) => void;
}) {
  const [installTab, setInstallTab] = useState<"unix" | "source" | "windows">("unix");
  const [runTab, setRunTab] = useState<"local" | "hosted">("local");
  const [step3Tab, setStep3Tab] = useState<"agent" | "manual">("agent");
  const [driverTab, setDriverTab] = useState<"simple" | "tiered" | "subprocess">("simple");
  const [targetUrl, setTargetUrl] = useState("http://127.0.0.1:4200");
  const [selectedInv, setSelectedInv] = useState<InvariantId | null>(null);

  const installSnippet =
    installTab === "unix"
      ? INSTALL_CMD
      : installTab === "source"
        ? "git clone https://github.com/nacusiancii/billingproof.git && cd billingproof && make build"
        : ".\\billingproof-windows-amd64.exe version";

  const runSnippet =
    runTab === "local"
      ? `STRIPE_API_BASE=http://127.0.0.1:4299 STRIPE_SECRET_KEY=sk_test_local npm run dev\nbillingproof verify --local --driver billingproof.driver.json --target-url ${targetUrl} --proxy-port 4299`
      : `export BILLINGPROOF_SERVICE_URL="${serviceUrl}"\nexport BILLINGPROOF_API_KEY="bp_key_..."\nbillingproof verify --driver billingproof.driver.json --target-url ${targetUrl} --proxy-port 4299`;

  const mcpSnippet = `{\n  "mcpServers": {\n    "billingproof": { "command": "billingproof", "args": ["mcp"] }\n  }\n}`;

  const agentPromptSnippet = `Verify my Stripe billing at ${targetUrl} using BillingProof.\nCreate billingproof.driver.json if missing, fix failing invariants, and stop only at 100/100 with held_out_passed: true.`;

  const driverSnippet =
    driverTab === "simple"
      ? VIBESYNTH_DRIVER_JSON.replace("http://127.0.0.1:4200", targetUrl)
      : driverTab === "tiered"
        ? LAUNCHCARD_DRIVER_JSON.replace("http://127.0.0.1:4500", targetUrl)
        : SUBPROCESS_PROTOCOL_EXAMPLE.replace("http://127.0.0.1:3000", targetUrl);

  const activeInv = INVARIANTS.find((i) => i.id === selectedInv) ?? null;

  return (
    <div
      style={{
        maxWidth: 760,
        margin: "0 auto",
        display: "flex",
        flexDirection: "column",
        gap: 32,
        paddingTop: 12,
      }}
    >
      {/* Codex / Claude Code style centered Hero + Install Box */}
      <section style={{ display: "flex", flexDirection: "column", gap: 16 }}>
        <div style={{ textAlign: "center" }}>
          <h1
            style={{
              margin: 0,
              fontSize: 36,
              fontWeight: 700,
              letterSpacing: "-0.035em",
              lineHeight: 1.12,
              color: "var(--text-primary)",
            }}
          >
            Prove your Stripe billing.
          </h1>
          <p
            style={{
              margin: "10px auto 0",
              fontSize: 15,
              color: "var(--text-secondary)",
            }}
          >
            Deterministic Stripe chaos verifier. One binary — CLI + MCP.
          </p>
        </div>

        {/* Hero Install Terminal Card */}
        <div className="code-block" style={{ boxShadow: "var(--shadow-sm)" }}>
          <div className="code-block-header" style={{ padding: "8px 12px" }}>
            <div style={{ display: "inline-flex", gap: 4 }} role="group" aria-label="Install method">
              {(
                [
                  ["unix", "macOS / Linux"],
                  ["source", "Source"],
                  ["windows", "Windows"],
                ] as const
              ).map(([key, label]) => (
                <button
                  key={key}
                  type="button"
                  aria-pressed={installTab === key}
                  onClick={() => setInstallTab(key)}
                  style={{
                    border: 0,
                    borderRadius: 5,
                    padding: "4px 9px",
                    fontSize: 11.5,
                    fontFamily: "var(--font-sans)",
                    fontWeight: 500,
                    background: installTab === key ? "rgba(255,255,255,0.12)" : "transparent",
                    color: installTab === key ? "#ffffff" : "var(--text-code-muted)",
                  }}
                >
                  {label}
                </button>
              ))}
            </div>
            <CopyButton text={installSnippet} label="Copy" />
          </div>
          <pre style={{ padding: "18px 18px", fontSize: 13 }}>
            <code>
              <span style={{ color: "var(--text-code-muted)", userSelect: "none" }}>$ </span>
              {installSnippet}
            </code>
          </pre>
        </div>

        <div style={{ display: "flex", justifyContent: "center", flexWrap: "wrap", gap: 10 }}>
          <button type="button" className="btn btn-primary" onClick={() => onNavigate("lab")}>
            <FlaskConical size={14} />
            Try Browser Chaos Lab
            <ArrowRight size={14} />
          </button>
          <button type="button" className="btn" onClick={() => onNavigate("dashboard")}>
            <LayoutDashboard size={14} />
            Developer Dashboard
          </button>
        </div>
      </section>

      {/* Step 1: Verify */}
      <section style={{ display: "flex", flexDirection: "column", gap: 10 }}>
        <div
          style={{
            display: "flex",
            flexWrap: "wrap",
            alignItems: "center",
            justifyContent: "space-between",
            gap: 10,
          }}
        >
          <div style={{ display: "flex", alignItems: "center", gap: 10 }}>
            <span className="step-num" style={{ width: 24, height: 24, fontSize: 12 }}>
              1
            </span>
            <h2 className="card-title" style={{ fontSize: 15 }}>
              Verify
            </h2>
          </div>

          <div style={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: 8 }}>
            <input
              aria-label="Target URL"
              className="input"
              style={{ width: 210, height: 30, fontSize: 12 }}
              value={targetUrl}
              onChange={(e) => setTargetUrl(e.target.value)}
            />
            <div className="segmented" role="group" aria-label="Run mode">
              {(
                [
                  ["local", "--local"],
                  ["hosted", "Hosted"],
                ] as const
              ).map(([key, label]) => (
                <button
                  key={key}
                  type="button"
                  aria-pressed={runTab === key}
                  className={`segmented-btn ${runTab === key ? "active" : ""}`}
                  onClick={() => setRunTab(key)}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>
        </div>
        <CodeBlock code={runSnippet} label="bash" />
      </section>

      {/* Step 2: MCP */}
      <section style={{ display: "flex", flexDirection: "column", gap: 10 }}>
        <div style={{ display: "flex", alignItems: "center", gap: 10 }}>
          <span className="step-num" style={{ width: 24, height: 24, fontSize: 12 }}>
            2
          </span>
          <h2 className="card-title" style={{ fontSize: 15 }}>
            Add MCP
          </h2>
        </div>
        <CodeBlock code={mcpSnippet} label="mcp.json" />
      </section>

      {/* Step 3: Ask your agent to verify (+ optional manual driver) */}
      <section style={{ display: "flex", flexDirection: "column", gap: 10 }}>
        <div
          style={{
            display: "flex",
            flexWrap: "wrap",
            alignItems: "center",
            justifyContent: "space-between",
            gap: 10,
          }}
        >
          <div style={{ display: "flex", alignItems: "center", gap: 10 }}>
            <span className="step-num" style={{ width: 24, height: 24, fontSize: 12 }}>
              3
            </span>
            <h2 className="card-title" style={{ fontSize: 15 }}>
              Ask your agent to verify
            </h2>
          </div>
          <div className="segmented" role="group" aria-label="Verification workflow">
            {(
              [
                ["agent", "Agent Prompt"],
                ["manual", "Manual Setup"],
              ] as const
            ).map(([key, label]) => (
              <button
                key={key}
                type="button"
                aria-pressed={step3Tab === key}
                className={`segmented-btn ${step3Tab === key ? "active" : ""}`}
                onClick={() => setStep3Tab(key)}
              >
                {label}
              </button>
            ))}
          </div>
        </div>

        {step3Tab === "agent" ? (
          <CodeBlock code={agentPromptSnippet} label="prompt" />
        ) : (
          <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
            <div style={{ display: "flex", justifyContent: "flex-end" }}>
              <div className="segmented" role="group" aria-label="Driver format">
                {(
                  [
                    ["simple", "JSON"],
                    ["tiered", "Tiered"],
                    ["subprocess", "--driver-cmd"],
                  ] as const
                ).map(([key, label]) => (
                  <button
                    key={key}
                    type="button"
                    aria-pressed={driverTab === key}
                    className={`segmented-btn ${driverTab === key ? "active" : ""}`}
                    onClick={() => setDriverTab(key)}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>
            <CodeBlock
              code={driverSnippet}
              label={driverTab === "subprocess" ? "stdin / stdout" : "billingproof.driver.json"}
            />
          </div>
        )}
      </section>

      {/* Compact Invariant Pills */}
      <section style={{ display: "flex", flexDirection: "column", gap: 10 }}>
        <div
          style={{
            display: "flex",
            alignItems: "center",
            justifyContent: "space-between",
          }}
        >
          <h2 className="card-title" style={{ fontSize: 15 }}>
            6 Invariants · 100 pts
          </h2>
          <button type="button" className="btn btn-sm btn-ghost" onClick={() => onNavigate("lab")}>
            Interactive lab <ArrowRight size={12} />
          </button>
        </div>

        <div style={{ display: "flex", flexWrap: "wrap", gap: 8 }}>
          {INVARIANTS.map((inv) => {
            const active = selectedInv === inv.id;
            return (
              <button
                key={inv.id}
                type="button"
                className="btn btn-sm"
                onClick={() => setSelectedInv(active ? null : inv.id)}
                style={
                  active
                    ? {
                        background: "var(--accent-indigo-soft)",
                        borderColor: "var(--accent-indigo-border)",
                        color: "var(--accent-indigo)",
                      }
                    : undefined
                }
              >
                <span className="mono">{inv.id}</span>
                <span className="tabular" style={{ color: "var(--text-muted)", fontSize: 11 }}>
                  {inv.weight}
                </span>
              </button>
            );
          })}
        </div>

        {activeInv && (
          <CodeBlock code={activeInv.fixedSnippet} label={`${activeInv.id} · ${activeInv.title}`} />
        )}
      </section>
    </div>
  );
}
