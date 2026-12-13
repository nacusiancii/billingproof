import { Fragment, useState } from "react";
import { ArrowRight, ChevronDown, ChevronRight, FlaskConical, LayoutDashboard, Terminal } from "lucide-react";
import {
  INVARIANTS,
  LAUNCHCARD_DRIVER_JSON,
  SUBPROCESS_PROTOCOL_EXAMPLE,
  VIBESYNTH_DRIVER_JSON,
} from "../lib/invariants";
import type { ViewRoute } from "../lib/types";
import { Badge, CodeBlock, CopyButton } from "../components/Primitives";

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
  const [modeTab, setModeTab] = useState<"local" | "hosted" | "mcp">("local");
  const [driverTab, setDriverTab] = useState<"simple" | "tiered" | "subprocess">("simple");
  const [targetUrl, setTargetUrl] = useState("http://127.0.0.1:4200");
  const [expandedInv, setExpandedInv] = useState<string | null>("INV-IDEM");

  const installSnippet =
    installTab === "unix"
      ? `${INSTALL_CMD}\nbillingproof version`
      : installTab === "source"
        ? `git clone https://github.com/nacusiancii/billingproof.git\ncd billingproof && make build\n./bin/billingproof version`
        : `# Download billingproof-windows-amd64.exe + SHA256SUMS from:\n# https://github.com/nacusiancii/billingproof/releases/latest\n.\\billingproof-windows-amd64.exe version`;

  const connectSnippet =
    modeTab === "local"
      ? `# Zero account, zero token, zero network — runs 100% offline against your local app\nbillingproof verify --local \\\n  --driver billingproof.driver.json \\\n  --target-url ${targetUrl} \\\n  --proxy-port 4299`
      : modeTab === "hosted"
        ? `# Option A — Local Service Layer (open signup):\nbillingproof init --service-url http://127.0.0.1:4300\nbillingproof budget\n\n# Option B — Hosted Railway dev service (${serviceUrl}):\n# Dev signup is gated by X-Provision-Token. Mint a key via the Dashboard tab\n# (POST /v1/accounts with X-Provision-Token) and export:\nexport BILLINGPROOF_SERVICE_URL="${serviceUrl}"\nexport BILLINGPROOF_API_KEY="bp_key_..."\nbillingproof budget`
        : `// Add to Claude Desktop, Cursor, or T3 Code MCP config:\n{\n  "mcpServers": {\n    "billingproof": {\n      "command": "billingproof",\n      "args": ["mcp"]\n    }\n  }\n}\n// Exposes 5 tools: billingproof_verify, billingproof_replay_incident,\n// billingproof_generate_tests, billingproof_budget_status, billingproof_topup_credits`;

  const driverSnippet =
    driverTab === "simple"
      ? VIBESYNTH_DRIVER_JSON.replace("http://127.0.0.1:4200", targetUrl)
      : driverTab === "tiered"
        ? LAUNCHCARD_DRIVER_JSON.replace("http://127.0.0.1:4500", targetUrl)
        : SUBPROCESS_PROTOCOL_EXAMPLE.replace("http://127.0.0.1:3000", targetUrl);

  const hillClimbSnippet = `# 1. Start your target app pointed at BillingProof's local shadow proxy (no real Stripe keys needed)\nSTRIPE_API_BASE=http://127.0.0.1:4299 STRIPE_SECRET_KEY=sk_test_local npm run dev\n\n# 2. Run baseline 6-invariant chaos sweep (pass --proxy-port 4299 so verify binds that port)\nbillingproof verify --driver billingproof.driver.json --target-url ${targetUrl} --proxy-port 4299\n\n# 3. Fix highest-weight failure & fast-check cheaply\nbillingproof verify --driver billingproof.driver.json --target-url ${targetUrl} --proxy-port 4299 --only INV-IDEM\n\n# 4. Shrink noisy production webhook incident traces via Zeller ddmin\nbillingproof replay --driver billingproof.driver.json --events incident.json --condition double_credit`;

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 24 }}>
      {/* Outcome-first Hero */}
      <section className="hero">
        <div style={{ display: "flex", alignItems: "center", gap: 8, marginBottom: 10 }}>
          <Badge tone="indigo">Stripe Billing Chaos Oracle</Badge>
          <Badge tone="pass" dot>
            Zero Login Required
          </Badge>
        </div>
        <h1 className="hero-title">Prove your Stripe billing before production does.</h1>
        <p className="hero-sub">
          Deterministic 6-invariant verifier for Stripe webhooks, credit grants, and metered overages.
          Runs locally as a single Go binary or MCP server with zero Stripe secrets on your target app;
          meters transitions and unique defects through Stripe Billing.
        </p>

        <div className="hero-actions">
          <button type="button" className="btn btn-primary" onClick={() => onNavigate("lab")}>
            <FlaskConical size={15} />
            Run Browser Chaos Lab
            <ArrowRight size={14} />
          </button>
          <button type="button" className="btn" onClick={() => onNavigate("dashboard")}>
            <LayoutDashboard size={15} />
            Open Developer Dashboard
          </button>
          <div className="hero-install" title={INSTALL_CMD}>
            <Terminal size={13} color="var(--text-muted)" />
            <code>{INSTALL_CMD}</code>
            <CopyButton text={INSTALL_CMD} label="Copy" variant="button" />
          </div>
        </div>

        <div className="stat-strip">
          <div>
            <div className="tabular" style={{ fontSize: 18, fontWeight: 600 }}>
              6 invariants + held-out seed
            </div>
            <div style={{ fontSize: 12.5, color: "var(--text-secondary)", marginTop: 2 }}>
              Liveness-guarded checks with Zeller <code>ddmin</code> trace shrinking
            </div>
          </div>
          <div>
            <div className="tabular" style={{ fontSize: 18, fontWeight: 600 }}>
              $0.01 / transition + $0.50 / defect
            </div>
            <div style={{ fontSize: 12.5, color: "var(--text-secondary)", marginTop: 2 }}>
              Stripe Billing Meters, $5.00 starter Credit Grant, idempotent per defect
            </div>
          </div>
          <div>
            <div className="tabular" style={{ fontSize: 18, fontWeight: 600 }}>
              200-transition circuit breaker
            </div>
            <div style={{ fontSize: 12.5, color: "var(--text-secondary)", marginTop: 2 }}>
              Pauses runaway AI agent loops with <code>HTTP 402</code> + $10 Stripe Checkout top-up
            </div>
          </div>
        </div>
      </section>

      {/* Interactive Quick Start Steps */}
      <section style={{ display: "flex", flexDirection: "column", gap: 14 }}>
        <div
          style={{
            display: "flex",
            flexWrap: "wrap",
            alignItems: "flex-end",
            justifyContent: "space-between",
            gap: 12,
          }}
        >
          <div>
            <p className="section-kicker">Quick Start Guide</p>
            <h2 className="section-title">From zero to 100/100 in four commands</h2>
          </div>
          <div style={{ display: "flex", alignItems: "center", gap: 8, minWidth: 280 }}>
            <label
              htmlFor="qs-target-url"
              style={{ fontSize: 12, fontWeight: 500, color: "var(--text-muted)", whiteSpace: "nowrap" }}
            >
              Target URL
            </label>
            <input
              id="qs-target-url"
              className="input"
              value={targetUrl}
              onChange={(e) => setTargetUrl(e.target.value)}
              placeholder="http://127.0.0.1:4200"
            />
          </div>
        </div>

        {/* Step 1 */}
        <div className="step-card">
          <div className="step-num">1</div>
          <div style={{ minWidth: 0 }}>
            <div
              style={{
                display: "flex",
                flexWrap: "wrap",
                alignItems: "center",
                justifyContent: "space-between",
                gap: 10,
                marginBottom: 10,
              }}
            >
              <div>
                <h3 className="card-title">Install the single Go binary</h3>
                <p style={{ margin: "2px 0 0", fontSize: 13, color: "var(--text-secondary)" }}>
                  Static CLI + stdio MCP server + embedded <code>STRIPE_API_BASE</code> shadow proxy. Zero runtime dependencies.
                </p>
              </div>
              <div className="segmented" role="group" aria-label="Install method">
                {(
                  [
                    ["unix", "macOS / Linux"],
                    ["source", "From Source"],
                    ["windows", "Windows x64"],
                  ] as const
                ).map(([key, label]) => (
                  <button
                    key={key}
                    type="button"
                    aria-pressed={installTab === key}
                    className={`segmented-btn ${installTab === key ? "active" : ""}`}
                    onClick={() => setInstallTab(key)}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>
            <CodeBlock code={installSnippet} label={installTab === "windows" ? "powershell" : "bash"} />
          </div>
        </div>

        {/* Step 2 */}
        <div className="step-card">
          <div className="step-num">2</div>
          <div style={{ minWidth: 0 }}>
            <div
              style={{
                display: "flex",
                flexWrap: "wrap",
                alignItems: "center",
                justifyContent: "space-between",
                gap: 10,
                marginBottom: 10,
              }}
            >
              <div>
                <h3 className="card-title">Initialize Stripe metering or attach via MCP</h3>
                <p style={{ margin: "2px 0 0", fontSize: 13, color: "var(--text-secondary)" }}>
                  Connect to the hosted Railway Service Layer, run offline, or expose 5 MCP tools to your coding agent.
                </p>
              </div>
              <div className="segmented" role="group" aria-label="Execution mode">
                {(
                  [
                    ["local", "Offline --local"],
                    ["hosted", "Hosted Service"],
                    ["mcp", "MCP Agent"],
                  ] as const
                ).map(([key, label]) => (
                  <button
                    key={key}
                    type="button"
                    aria-pressed={modeTab === key}
                    className={`segmented-btn ${modeTab === key ? "active" : ""}`}
                    onClick={() => setModeTab(key)}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>
            <CodeBlock code={connectSnippet} label={modeTab === "mcp" ? "mcp.json" : "bash"} />
          </div>
        </div>

        {/* Step 3 */}
        <div className="step-card">
          <div className="step-num">3</div>
          <div style={{ minWidth: 0 }}>
            <div
              style={{
                display: "flex",
                flexWrap: "wrap",
                alignItems: "center",
                justifyContent: "space-between",
                gap: 10,
                marginBottom: 10,
              }}
            >
              <div>
                <h3 className="card-title">Describe your target app (any stack or language)</h3>
                <p style={{ margin: "2px 0 0", fontSize: 13, color: "var(--text-secondary)" }}>
                  Drop a declarative <code>billingproof.driver.json</code> with dot-path extractors, or pass <code>--driver-cmd</code> for custom auth/DB hooks.
                </p>
              </div>
              <div className="segmented" role="group" aria-label="Driver format">
                {(
                  [
                    ["simple", "Simple JSON"],
                    ["tiered", "Tiered + Dot-Path"],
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
              label={driverTab === "subprocess" ? "stdin / stdout protocol" : "billingproof.driver.json"}
            />
          </div>
        </div>

        {/* Step 4 */}
        <div className="step-card">
          <div className="step-num">4</div>
          <div style={{ minWidth: 0 }}>
            <div style={{ marginBottom: 10 }}>
              <h3 className="card-title">Hill-climb to 100/100 and shrink incident traces</h3>
              <p style={{ margin: "2px 0 0", fontSize: 13, color: "var(--text-secondary)" }}>
                Fix the highest-weight failing invariant, verify cheaply with <code>--only</code>, then pass the held-out random seed check.
              </p>
            </div>
            <CodeBlock code={hillClimbSnippet} label="bash" />
          </div>
        </div>
      </section>

      {/* 6 Invariants Reference Table */}
      <section className="card">
        <div className="card-header">
          <div>
            <h2 className="card-title">6 Liveness-Guarded Billing Invariants (100 pts)</h2>
            <p style={{ margin: "2px 0 0", fontSize: 12.5, color: "var(--text-secondary)" }}>
              Click any invariant to inspect the chaos attack vector and canonical Stripe fix pattern.
            </p>
          </div>
          <button type="button" className="btn btn-sm" onClick={() => onNavigate("lab")}>
            Test all 6 in Chaos Lab
            <ArrowRight size={13} />
          </button>
        </div>

        <div className="table-wrap">
          <table className="data-table">
            <thead>
              <tr>
                <th style={{ width: 32 }} />
                <th>Invariant</th>
                <th>Weight</th>
                <th>Verified Property</th>
              </tr>
            </thead>
            <tbody>
              {INVARIANTS.map((inv) => {
                const open = expandedInv === inv.id;
                return (
                  <Fragment key={inv.id}>
                    <tr
                      className="clickable"
                      onClick={() => setExpandedInv(open ? null : inv.id)}
                    >
                      <td>
                        {open ? (
                          <ChevronDown size={14} color="var(--text-muted)" />
                        ) : (
                          <ChevronRight size={14} color="var(--text-muted)" />
                        )}
                      </td>
                      <td>
                        <Badge tone="indigo">{inv.id}</Badge>
                      </td>
                      <td className="tabular" style={{ fontWeight: 600 }}>
                        {inv.weight} pts
                      </td>
                      <td>
                        <div style={{ fontWeight: 500 }}>{inv.title}</div>
                        <div style={{ fontSize: 12.5, color: "var(--text-secondary)" }}>
                          {inv.property}
                        </div>
                      </td>
                    </tr>
                    {open && (
                      <tr className="expanded-row">
                        <td colSpan={4}>
                          <div className="grid-2">
                            <div>
                              <div className="section-kicker" style={{ marginBottom: 4 }}>
                                Chaos Attack Vector
                              </div>
                              <p style={{ margin: 0, fontSize: 13, color: "var(--text-primary)" }}>
                                {inv.attackVector}
                              </p>
                              <div
                                className="section-kicker"
                                style={{ marginTop: 12, marginBottom: 4, color: "var(--status-pass)" }}
                              >
                                Canonical Fix Pattern
                              </div>
                              <p style={{ margin: 0, fontSize: 13, color: "var(--text-primary)" }}>
                                {inv.canonicalFix}
                              </p>
                            </div>
                            <CodeBlock code={inv.fixedSnippet} label={`${inv.id} canonical fix`} />
                          </div>
                        </td>
                      </tr>
                    )}
                  </Fragment>
                );
              })}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  );
}
