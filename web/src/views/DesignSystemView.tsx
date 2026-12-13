import { useState } from "react";
import { Check } from "lucide-react";
import { Badge, BreakerGauge, CodeBlock, IdChip } from "../components/Primitives";

const SWATCHES = [
  { token: "--bg-canvas", hex: "#F8FAFC", role: "App viewport background" },
  { token: "--bg-surface", hex: "#FFFFFF", role: "Card & table surface" },
  { token: "--bg-subtle", hex: "#F1F5F9", role: "Recessed controls & table headers" },
  { token: "--border-hairline", hex: "#E2E8F0", role: "1px hairline dividers" },
  { token: "--text-primary", hex: "#0F172A", role: "Primary headings & telemetry" },
  { token: "--text-secondary", hex: "#475569", role: "Body copy & descriptions" },
  { token: "--accent-indigo", hex: "#5B52F5", role: "Stripe-native primary CTA & focus" },
  { token: "--status-pass", hex: "#047857", role: "Passing invariant, 100/100, LIVE_STRIPE" },
  { token: "--status-warn", hex: "#B45309", role: "Approaching breaker limit, LOCAL_SIM" },
  { token: "--status-fail", hex: "#BE123C", role: "Failing invariant, HTTP 402 tripped" },
];

export function DesignSystemView() {
  const [copiedToken, setCopiedToken] = useState<string | null>(null);

  const copyToken = async (token: string) => {
    try {
      await navigator.clipboard.writeText(`var(${token})`);
    } catch {
      // ignore
    }
    setCopiedToken(token);
    window.setTimeout(() => setCopiedToken(null), 1400);
  };

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 20 }}>
      <section className="card card-padded">
        <p className="section-kicker">Design System Specimen · DESIGN_SYSTEM.md</p>
        <h1 className="section-title">Precision Instrument</h1>
        <p className="section-desc">
          Light-first, hairline-bordered, tabular-numeral design language built for developer productivity.
          Zero decorative gradients, zero AI-slop filler copy, restrained motion (Reverb Rule).
        </p>

        <div className="grid-3" style={{ marginTop: 18 }}>
          <div style={{ padding: 14, borderRadius: 8, background: "var(--bg-canvas)", border: "1px solid var(--border-hairline)" }}>
            <div className="mono" style={{ fontSize: 11.5, fontWeight: 600, color: "var(--accent-indigo)" }}>
              01 · OUTCOME FIRST
            </div>
            <p style={{ margin: "6px 0 0", fontSize: 13, color: "var(--text-secondary)" }}>
              Show the verification score, Stripe meter receipt, and exact copyable command before explaining architecture.
            </p>
          </div>
          <div style={{ padding: 14, borderRadius: 8, background: "var(--bg-canvas)", border: "1px solid var(--border-hairline)" }}>
            <div className="mono" style={{ fontSize: 11.5, fontWeight: 600, color: "var(--accent-indigo)" }}>
              02 · TABULAR PRECISION
            </div>
            <p style={{ margin: "6px 0 0", fontSize: 13, color: "var(--text-secondary)" }}>
              Every currency figure, seed, transition count, and Stripe object ID renders in <code>JetBrains Mono</code> with <code>tabular-nums</code>.
            </p>
          </div>
          <div style={{ padding: 14, borderRadius: 8, background: "var(--bg-canvas)", border: "1px solid var(--border-hairline)" }}>
            <div className="mono" style={{ fontSize: 11.5, fontWeight: 600, color: "var(--accent-indigo)" }}>
              03 · KEYBOARD &amp; CLIPBOARD
            </div>
            <p style={{ margin: "6px 0 0", fontSize: 13, color: "var(--text-secondary)" }}>
              Keys <span className="kbd">1</span>–<span className="kbd">4</span> jump across views instantly. Every CLI snippet and Stripe ID copies in one click.
            </p>
          </div>
        </div>
      </section>

      {/* Color Tokens */}
      <section className="card card-padded">
        <h2 className="card-title" style={{ marginBottom: 4 }}>
          Semantic Color Tokens
        </h2>
        <p style={{ margin: "0 0 14px", fontSize: 12.5, color: "var(--text-secondary)" }}>
          Defined in <code>web/src/styles/tokens.css</code>. Click any swatch to copy <code>var(--token)</code>.
        </p>
        <div
          style={{
            display: "grid",
            gridTemplateColumns: "repeat(auto-fill, minmax(200px, 1fr))",
            gap: 12,
          }}
        >
          {SWATCHES.map((s) => (
            <button
              key={s.token}
              type="button"
              onClick={() => void copyToken(s.token)}
              style={{
                display: "flex",
                flexDirection: "column",
                textAlign: "left",
                padding: 10,
                borderRadius: 8,
                border: "1px solid var(--border-hairline)",
                background: "var(--bg-surface)",
              }}
            >
              <div
                style={{
                  height: 36,
                  borderRadius: 6,
                  background: s.hex,
                  border: "1px solid rgba(15, 23, 42, 0.08)",
                  marginBottom: 8,
                }}
              />
              <div
                className="mono"
                style={{
                  fontSize: 11.5,
                  fontWeight: 600,
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "space-between",
                }}
              >
                <span>{s.token}</span>
                {copiedToken === s.token && <Check size={12} color="var(--status-pass)" />}
              </div>
              <div className="mono" style={{ fontSize: 11, color: "var(--text-muted)", marginTop: 2 }}>
                {s.hex}
              </div>
              <div style={{ fontSize: 11.5, color: "var(--text-secondary)", marginTop: 4 }}>
                {s.role}
              </div>
            </button>
          ))}
        </div>
      </section>

      {/* Component Specimens */}
      <div className="grid-2">
        <section className="card card-padded" style={{ display: "flex", flexDirection: "column", gap: 16 }}>
          <h2 className="card-title">Status Badges, Buttons &amp; ID Chips</h2>
          <div style={{ display: "flex", flexWrap: "wrap", gap: 8 }}>
            <Badge tone="pass" dot>
              100/100 PASS
            </Badge>
            <Badge tone="fail" dot>
              INV-IDEM FAIL
            </Badge>
            <Badge tone="warn" dot>
              LOCAL_SIM
            </Badge>
            <Badge tone="indigo">LIVE_STRIPE</Badge>
            <Badge tone="neutral">seed: 424201</Badge>
          </div>

          <div style={{ display: "flex", flexWrap: "wrap", gap: 8 }}>
            <button type="button" className="btn btn-primary">
              Primary Action
            </button>
            <button type="button" className="btn">
              Secondary
            </button>
            <button type="button" className="btn btn-danger">
              Breaker Action
            </button>
            <button type="button" className="btn btn-sm">
              Compact
            </button>
          </div>

          <div style={{ display: "flex", flexWrap: "wrap", gap: 8 }}>
            <IdChip label="customer" value="cus_S9pSandboxDemo" />
            <IdChip label="meter" value="mtr_test_bp_defect_caught" />
            <IdChip label="grant" value="cg_test_starter_500usd" />
          </div>
        </section>

        <section className="card card-padded" style={{ display: "flex", flexDirection: "column", gap: 16 }}>
          <h2 className="card-title">Circuit Breaker Gauge States</h2>
          <BreakerGauge used={84} limit={200} tripped={false} />
          <BreakerGauge used={168} limit={200} tripped={false} />
          <BreakerGauge used={200} limit={200} tripped={true} />
        </section>
      </div>

      <section className="card card-padded">
        <h2 className="card-title" style={{ marginBottom: 10 }}>
          Code Block &amp; Typography Scale
        </h2>
        <CodeBlock
          code={`/* tokens.css — imported before app.css */\n--font-sans: "Inter", -apple-system, BlinkMacSystemFont, sans-serif;\n--font-mono: "JetBrains Mono", ui-monospace, Menlo, monospace;\n--accent-indigo: #5b52f5;\n--border-hairline: #e2e8f0;`}
          label="tokens.css"
        />
      </section>
    </div>
  );
}
