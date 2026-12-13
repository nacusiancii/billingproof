import { useState } from "react";
import { ArrowRight, FlaskConical, LayoutDashboard } from "lucide-react";
import {
  INVARIANTS,
  LAUNCHCARD_DRIVER_JSON,
  SUBPROCESS_PROTOCOL_EXAMPLE,
  VIBESYNTH_DRIVER_JSON,
} from "../lib/invariants";
import { INTEGRATIONS, type IntegrationSpec } from "../lib/providers";
import type { InvariantId, ViewRoute } from "../lib/types";
import { Badge, CodeBlock, CopyButton } from "../components/Primitives";
import { INSTALL_URL } from "../lib/session";

const REPO = "https://github.com/nacusiancii/billingproof";
const PROXY_PORT = 4299;

const INSTALL_SNIPPETS = {
  unix: `curl -fsSL ${INSTALL_URL} | sh`,
  source: `git clone ${REPO}.git && cd billingproof && \\\n  make build && install -m 755 bin/billingproof ~/.local/bin/billingproof`,
  windows: `# Download billingproof-windows-amd64.exe from Releases:\n# ${REPO}/releases/latest\n.\\billingproof-windows-amd64.exe version`,
} as const;

const PRIMITIVES = [
  "Billing Meters",
  "Credit Grants",
  "Checkout",
  "Webhooks",
  "CLI + MCP",
  "Any Stripe Currency",
];

const START_APP_CMD = `STRIPE_API_BASE=http://127.0.0.1:${PROXY_PORT} STRIPE_SECRET_KEY=sk_test_local npm run dev`;

type Workflow = "agent" | "manual";

function Segmented<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: T;
  options: ReadonlyArray<readonly [T, string]>;
  onChange: (v: T) => void;
}) {
  return (
    <div className="segmented" role="group" aria-label={label}>
      {options.map(([key, text]) => (
        <button
          key={key}
          type="button"
          aria-pressed={value === key}
          className={`segmented-btn ${value === key ? "active" : ""}`}
          onClick={() => onChange(key)}
        >
          {text}
        </button>
      ))}
    </div>
  );
}

function Step({
  n,
  title,
  right,
  children,
}: {
  n: number;
  title: string;
  right?: React.ReactNode;
  children: React.ReactNode;
}) {
  return (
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
            {n}
          </span>
          <h2 className="card-title" style={{ fontSize: 15 }}>
            {title}
          </h2>
        </div>
        {right}
      </div>
      {children}
    </section>
  );
}

const mutedNote: React.CSSProperties = {
  margin: 0,
  fontSize: 12.5,
  color: "var(--text-muted)",
};

export function QuickStartView({
  serviceUrl,
  onNavigate,
}: {
  serviceUrl: string;
  onNavigate: (route: ViewRoute) => void;
}) {
  const [installTab, setInstallTab] = useState<keyof typeof INSTALL_SNIPPETS>("unix");
  const [workflow, setWorkflow] = useState<Workflow>("agent");
  const [mcpTab, setMcpTab] = useState<"claude" | "json">("claude");
  const [runTab, setRunTab] = useState<"local" | "hosted">("local");
  const [driverTab, setDriverTab] = useState<"simple" | "tiered" | "subprocess">("simple");
  const [targetUrl, setTargetUrl] = useState("http://127.0.0.1:4200");
  const [selectedInv, setSelectedInv] = useState<InvariantId | null>(null);
  const [selectedIntegration, setSelectedIntegration] = useState<IntegrationSpec["id"] | null>(null);

  const installSnippet = INSTALL_SNIPPETS[installTab];

  const mcpSnippet =
    mcpTab === "claude"
      ? `claude mcp add billingproof -- billingproof mcp --proxy-port ${PROXY_PORT}`
      : `{\n  "mcpServers": {\n    "billingproof": {\n      "command": "billingproof",\n      "args": ["mcp", "--proxy-port", "${PROXY_PORT}"]\n    }\n  }\n}`;

  const agentPrompt = [
    `Verify my Stripe billing at ${targetUrl} with the BillingProof MCP tools.`,
    `1. Call billingproof_budget_status first.`,
    `2. Create billingproof.driver.json if it is missing.`,
    `3. Run billingproof_verify. Fix each failing invariant, then re-check just that one with \`only\`.`,
    `4. Stop only at 100/100 with heldOutPassed: true.`,
  ].join("\n");

  const driverSnippet =
    driverTab === "simple"
      ? VIBESYNTH_DRIVER_JSON.replace("http://127.0.0.1:4200", targetUrl)
      : driverTab === "tiered"
        ? LAUNCHCARD_DRIVER_JSON.replace("http://127.0.0.1:4500", targetUrl)
        : SUBPROCESS_PROTOCOL_EXAMPLE.replace("http://127.0.0.1:3000", targetUrl);

  const verifyFlags = `  --driver billingproof.driver.json \\\n  --target-url ${targetUrl} \\\n  --proxy-port ${PROXY_PORT}`;

  const runSnippet =
    runTab === "local"
      ? [
          `billingproof verify --local \\\n${verifyFlags}`,
          ``,
          `# Fast-check one invariant after a fix`,
          `billingproof verify --local --only INV-IDEM \\\n${verifyFlags}`,
          ``,
          `# Replay a real incident and shrink it with ddmin`,
          `billingproof replay --events incident.json \\\n  --condition double_credit \\\n  --driver billingproof.driver.json \\\n  --target-url ${targetUrl}`,
        ].join("\n")
      : [
          `export BILLINGPROOF_SERVICE_URL=${serviceUrl}`,
          ``,
          `# Mint a bp_key_ with a $5.00 Stripe Credit Grant`,
          `billingproof init --name "My App"`,
          ``,
          `# Credits, circuit breaker, meter IDs`,
          `billingproof budget`,
          ``,
          `billingproof verify \\\n${verifyFlags}`,
          ``,
          `# Stripe Checkout: +$10.00 credit, +100 transitions`,
          `billingproof topup`,
        ].join("\n");

  const activeInv = INVARIANTS.find((i) => i.id === selectedInv) ?? null;
  const activeIntegration = INTEGRATIONS.find((p) => p.id === selectedIntegration) ?? null;

  return (
    <div
      style={{
        maxWidth: 840,
        margin: "0 auto",
        display: "flex",
        flexDirection: "column",
        gap: 32,
        paddingTop: 12,
      }}
    >
      {/* Centered hero + install box */}
      <section style={{ display: "flex", flexDirection: "column", gap: 16 }}>
        <div style={{ textAlign: "center", display: "flex", flexDirection: "column", gap: 10 }}>
          <p className="section-kicker" style={{ margin: 0 }}>
            Verification as a Service
          </p>
          <h1 className="hero-title" style={{ maxWidth: 660, margin: "0 auto" }}>
            Verify your payment integrations before incidents hit production.
          </h1>
          <p style={{ margin: 0, fontSize: 15, color: "var(--text-secondary)" }}>
            Catches webhook replays, zombie subs, and overage races against your local dev server — zero live
            charges.
          </p>
          <div className="chip-strip" aria-label="Supported primitives">
            {PRIMITIVES.map((p) => (
              <span key={p} className="chip">
                {p}
              </span>
            ))}
          </div>
        </div>

        <div className="code-block" style={{ boxShadow: "var(--shadow-sm)" }}>
          <div className="code-block-header" style={{ padding: "8px 12px" }}>
            <div style={{ display: "inline-flex", flexWrap: "wrap", gap: 4 }} role="group" aria-label="Install method">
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
            <CopyButton text={installSnippet} label="Copy" ariaLabel="Copy install command" />
          </div>
          <pre className="wrap-sm" style={{ padding: "18px 18px", fontSize: "12.5px" }}>
            <code>
              {installSnippet.split("\n").map((line, i) => (
                <span key={i}>
                  {i > 0 && "\n"}
                  {line.startsWith("#") ? (
                    <span style={{ color: "var(--text-code-muted)" }}>{line}</span>
                  ) : (
                    <>
                      {!line.startsWith(" ") && (
                        <span style={{ color: "var(--text-code-muted)", userSelect: "none" }}>$ </span>
                      )}
                      {line}
                    </>
                  )}
                </span>
              ))}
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

      {/* Supported & Planned Verification Targets */}
      <section style={{ display: "flex", flexDirection: "column", gap: 10 }}>
        <div
          style={{
            display: "flex",
            flexWrap: "wrap",
            alignItems: "center",
            justifyContent: "space-between",
            gap: 8,
          }}
        >
          <h2 className="card-title" style={{ fontSize: 15 }}>
            Verification Targets
          </h2>
          <span style={{ fontSize: 12, color: "var(--text-muted)" }}>
            Click a target to inspect its shadow-proxy &amp; driver contract
          </span>
        </div>

        <div className="grid-3">
          {INTEGRATIONS.map((item) => {
            const active = selectedIntegration === item.id;
            return (
              <button
                key={item.id}
                type="button"
                aria-expanded={active}
                className={`integration-card ${active ? "active" : ""}`}
                onClick={() => setSelectedIntegration(active ? null : item.id)}
              >
                <div
                  style={{
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "space-between",
                    gap: 6,
                    width: "100%",
                  }}
                >
                  <span style={{ fontWeight: 600, fontSize: 13.5, color: "var(--text-primary)" }}>
                    {item.shortName}
                  </span>
                  <Badge tone={item.status === "live" ? "pass" : "indigo"} dot={item.status === "live"}>
                    {item.shortStatus}
                  </Badge>
                </div>
                <div style={{ fontSize: 12, color: "var(--text-secondary)" }}>{item.role}</div>
                <div className="mono" style={{ fontSize: 11, color: "var(--text-muted)" }}>
                  {item.coverage}
                </div>
              </button>
            );
          })}
        </div>

        {activeIntegration && (
          <div className="integration-detail">
            <div
              style={{
                display: "flex",
                flexWrap: "wrap",
                alignItems: "center",
                justifyContent: "space-between",
                gap: 8,
              }}
            >
              <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                <strong style={{ fontSize: 14, color: "var(--text-primary)" }}>
                  {activeIntegration.name}
                </strong>
                <Badge
                  tone={activeIntegration.status === "live" ? "pass" : "indigo"}
                  dot={activeIntegration.status === "live"}
                >
                  {activeIntegration.statusLabel}
                </Badge>
              </div>
              <span className="mono" style={{ fontSize: 11.5, color: "var(--text-muted)" }}>
                {activeIntegration.coverage}
              </span>
            </div>

            <p style={{ margin: 0, fontSize: 13, color: "var(--text-secondary)" }}>
              {activeIntegration.summary}
            </p>

            <div className="integration-meta-grid">
              <div className="integration-meta-box">
                <span style={{ fontSize: 11, fontWeight: 600, color: "var(--text-muted)" }}>
                  SHADOW PROXY
                </span>
                <code style={{ fontSize: 11.5, color: "var(--text-primary)" }}>
                  {activeIntegration.proxyEnv}
                </code>
              </div>
              <div className="integration-meta-box">
                <span style={{ fontSize: 11, fontWeight: 600, color: "var(--text-muted)" }}>
                  SIGNATURE / PROTOCOL
                </span>
                <code style={{ fontSize: 11.5, color: "var(--text-primary)" }}>
                  {activeIntegration.signatureOrProtocol}
                </code>
              </div>
            </div>

            <div style={{ display: "flex", flexWrap: "wrap", gap: 6 }}>
              {activeIntegration.events.map((ev) => (
                <Badge key={ev} tone="neutral">
                  {ev}
                </Badge>
              ))}
            </div>

            <CodeBlock
              code={activeIntegration.driverSnippet}
              label={
                activeIntegration.status === "live"
                  ? "billingproof.driver.json"
                  : "planned driver contract"
              }
              wrap="narrow"
            />
          </div>
        )}
      </section>

      {/* Workflow toolbar */}
      <div
        style={{
          display: "flex",
          flexWrap: "wrap",
          alignItems: "center",
          justifyContent: "space-between",
          gap: 10,
          paddingTop: 16,
          borderTop: "1px solid var(--border-hairline)",
        }}
      >
        <Segmented
          label="Workflow"
          value={workflow}
          onChange={setWorkflow}
          options={[
            ["agent", "AI Agent (MCP)"],
            ["manual", "Manual CLI"],
          ]}
        />
        <label style={{ display: "inline-flex", alignItems: "center", gap: 8, minWidth: 0 }}>
          <span style={{ fontSize: 12.5, fontWeight: 500, color: "var(--text-secondary)", whiteSpace: "nowrap" }}>
            Target URL
          </span>
          <input
            className="input"
            style={{ width: 210, maxWidth: "100%", height: 30, fontSize: 12 }}
            value={targetUrl}
            onChange={(e) => setTargetUrl(e.target.value)}
            spellCheck={false}
          />
        </label>
      </div>

      {workflow === "agent" ? (
        <>
          <Step
            n={1}
            title="Add MCP"
            right={
              <Segmented
                label="MCP client"
                value={mcpTab}
                onChange={setMcpTab}
                options={[
                  ["claude", "Claude Code"],
                  ["json", "mcp.json"],
                ]}
              />
            }
          >
            <CodeBlock code={mcpSnippet} label={mcpTab === "claude" ? "bash" : "mcp.json"} wrap="narrow" />
          </Step>

          <Step n={2} title="Start app with local mock proxy">
            <CodeBlock code={START_APP_CMD} label="bash" wrap="narrow" />
            <p style={mutedNote}>
              Point your Stripe SDK <code>host</code>/<code>port</code> at <code>STRIPE_API_BASE</code> so every
              Stripe call hits the local proxy.
            </p>
          </Step>

          <Step n={3} title="Ask your agent to verify">
            <CodeBlock code={agentPrompt} label="prompt" wrap />
            <p style={mutedNote}>
              Agent playbook:{" "}
              <a href={`${REPO}/blob/main/SKILL.md`} target="_blank" rel="noreferrer">
                SKILL.md
              </a>
            </p>
          </Step>
        </>
      ) : (
        <>
          <Step
            n={1}
            title="Create driver"
            right={
              <Segmented
                label="Driver format"
                value={driverTab}
                onChange={setDriverTab}
                options={[
                  ["simple", "JSON"],
                  ["tiered", "Tiered"],
                  ["subprocess", "--driver-cmd"],
                ]}
              />
            }
          >
            <CodeBlock
              code={driverSnippet}
              label={driverTab === "subprocess" ? "stdin / stdout" : "billingproof.driver.json"}
              wrap={driverTab === "subprocess"}
            />
          </Step>

          <Step n={2} title="Start app with local mock proxy">
            <CodeBlock code={START_APP_CMD} label="terminal 1" wrap="narrow" />
          </Step>

          <Step
            n={3}
            title="Verify & replay"
            right={
              <Segmented
                label="Run mode"
                value={runTab}
                onChange={setRunTab}
                options={[
                  ["local", "--local"],
                  ["hosted", "Hosted"],
                ]}
              />
            }
          >
            <CodeBlock code={runSnippet} label="terminal 2" wrap="narrow" />
            {runTab === "hosted" && (
              <p style={mutedNote}>
                If the hosted dev instance gates sign-up with <code>X-Provision-Token</code>, mint a key in
                Dashboard → Connect → <em>Dev provision token</em>, then{" "}
                <code>export BILLINGPROOF_API_KEY=bp_key_...</code>.
              </p>
            )}
          </Step>
        </>
      )}

      {/* Invariant pills */}
      <section style={{ display: "flex", flexDirection: "column", gap: 10 }}>
        <div
          style={{
            display: "flex",
            flexWrap: "wrap",
            alignItems: "center",
            justifyContent: "space-between",
            gap: 8,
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
                aria-pressed={active}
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
          <>
            <p style={{ margin: 0, fontSize: 13, color: "var(--text-secondary)" }}>{activeInv.property}</p>
            <CodeBlock code={activeInv.fixedSnippet} label={`${activeInv.id} · canonical fix`} />
          </>
        )}
      </section>
    </div>
  );
}
