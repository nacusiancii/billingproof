import { useEffect, useState } from "react";
import { ArrowRight, ChevronLeft, ChevronRight, Pause, Play } from "lucide-react";
import { HillClimb } from "../components/HillClimb";
import type { ViewRoute } from "../lib/types";

const SCENE_MS = 6000;

function CodeScene() {
  return (
    <pre className="how-code mono">
      <span className="c-dim">// webhook.ts — written by your agent</span>
      {"\n"}if (event.type === <span className="c-str">"invoice.paid"</span>) {"{"}
      {"\n"}
      <span className="c-bug">{"  account.credits += 1000;"}</span>
      <span className="c-flag">  ← double-grants on retry</span>
      {"\n"}
      {"}"}
    </pre>
  );
}

const CHAOS = [
  ["invoice.paid", "evt_9f2a", "ok"],
  ["invoice.paid", "evt_9f2a", "dup"],
  ["subscription.deleted", "sub_41", "ok"],
  ["invoice.paid", "late", "late"],
  ["webhook", "forged sig", "bad"],
  ["meter_event", "x2 overage", "ok"],
] as const;

function ChaosScene() {
  return (
    <div className="how-stream mono">
      {CHAOS.map(([t, id, k], i) => (
        <div key={i} className={`how-ev how-ev-${k}`} style={{ animationDelay: `${i * 380}ms` }}>
          <span className="how-ev-type">{t}</span>
          <span className="how-ev-id">{id}</span>
          <span className="how-ev-tag">{k === "ok" ? "" : k}</span>
        </div>
      ))}
    </div>
  );
}

function ScoreScene() {
  return (
    <div className="how-score">
      <div className="how-big mono">
        80<span>/100</span>
      </div>
      <div className="how-fail mono">
        <span className="pill pill-fail">INV-IDEM failed</span>
      </div>
      <div className="how-shrink mono">
        <div className="how-shrink-row">
          <span>14 events</span>
          <ArrowRight size={14} />
          <b>2 events</b>
        </div>
        <ol>
          <li>invoice.paid evt_9f2a → credits 1000</li>
          <li>invoice.paid evt_9f2a → credits 2000 ✗</li>
        </ol>
      </div>
    </div>
  );
}

function BillScene() {
  const rows: Array<[string, string, string]> = [
    ["Unique defects", "2 × $0.50", "$1.00"],
    ["Chaos transitions", "140 × $0.01", "$1.40"],
    ["Starter credit", "", "−$2.40"],
  ];
  return (
    <div className="how-bill mono">
      {rows.map(([a, b, c], i) => (
        <div key={a} className="how-bill-row" style={{ animationDelay: `${i * 300}ms` }}>
          <span>{a}</span>
          <span className="c-dim">{b}</span>
          <span>{c}</span>
        </div>
      ))}
      <div className="how-bill-total" style={{ animationDelay: "1000ms" }}>
        <span>You pay</span>
        <span>$0.00</span>
      </div>
      <p className="c-dim">$2.60 left of your $5 starter credit.</p>
    </div>
  );
}

function ProviderScene() {
  return (
    <div className="how-prov">
      <div className="how-prov-card live">
        <b>Stripe</b>
        <span className="pill pill-live">Live</span>
      </div>
      <div className="how-prov-card">
        <b>Paddle</b>
        <span className="pill">Planned</span>
      </div>
      <div className="how-prov-card">
        <b>HubSpot</b>
        <span className="pill">Planned</span>
      </div>
    </div>
  );
}

const SCENES: Array<{ k: string; title: string; sub: string; view: () => JSX.Element }> = [
  { k: "code", title: "Your agent writes billing code.", sub: "Clean code. Retried webhooks still double-grant credits.", view: CodeScene },
  { k: "chaos", title: "We attack it.", sub: "Duplicate webhooks, late events, forged signatures, overage. 6 invariants.", view: ChaosScene },
  { k: "score", title: "One score, 0 to 100.", sub: "Each failure shrinks to its minimal repro trace.", view: ScoreScene },
  { k: "climb", title: "Your agent climbs to 100.", sub: "Fix, rerun via MCP. 100 only counts if a held-out random seed passes.", view: () => <HillClimb duration={4600} compact /> },
  { k: "bill", title: "Outcome-based billing.", sub: "$0.50 per unique defect. $0.01 per chaos transition. $5 free.", view: BillScene },
  { k: "prov", title: "Stripe live today.", sub: "Paddle and HubSpot next.", view: ProviderScene },
];

export function HowView({ onNavigate }: { onNavigate: (r: ViewRoute) => void }) {
  const [i, setI] = useState(0);
  const [playing, setPlaying] = useState(true);
  const last = SCENES.length - 1;

  useEffect(() => {
    if (!playing || i === last) return;
    const id = window.setTimeout(() => setI((n) => Math.min(last, n + 1)), SCENE_MS);
    return () => window.clearTimeout(id);
  }, [i, playing, last]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "ArrowRight") setI((n) => Math.min(last, n + 1));
      else if (e.key === "ArrowLeft") setI((n) => Math.max(0, n - 1));
      else if (e.key === " ") {
        e.preventDefault();
        setPlaying((p) => !p);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [last]);

  const S = SCENES[i];
  const View = S.view;

  return (
    <div className="how">
      <div className="how-progress" role="tablist" aria-label="Walkthrough steps">
        {SCENES.map((s, n) => (
          <button
            key={s.k}
            role="tab"
            aria-selected={n === i}
            aria-label={`Step ${n + 1}: ${s.title}`}
            className={`how-seg ${n < i ? "done" : ""} ${n === i ? "now" : ""} ${n === i && playing ? "playing" : ""}`}
            style={{ ["--dur" as string]: `${SCENE_MS}ms` }}
            onClick={() => setI(n)}
          >
            <span />
          </button>
        ))}
      </div>

      <div className="how-stage" key={S.k}>
        <div className="how-text">
          <span className="how-step mono">
            {String(i + 1).padStart(2, "0")} / {String(SCENES.length).padStart(2, "0")}
          </span>
          <h1 className="how-title">{S.title}</h1>
          <p className="how-sub">{S.sub}</p>
          {i === last && (
            <a
              href="#/try"
              className="cta cta-primary"
              onClick={(e) => {
                e.preventDefault();
                onNavigate("try");
              }}
            >
              Try it now <ArrowRight size={16} />
            </a>
          )}
        </div>
        <div className="how-visual">
          <View />
        </div>
      </div>

      <div className="how-controls">
        <button className="how-btn" aria-label="Previous" onClick={() => setI((n) => Math.max(0, n - 1))} disabled={i === 0}>
          <ChevronLeft size={18} />
        </button>
        <button className="how-btn" aria-label={playing ? "Pause" : "Play"} onClick={() => setPlaying((p) => !p)}>
          {playing ? <Pause size={16} /> : <Play size={16} />}
        </button>
        <button className="how-btn" aria-label="Next" onClick={() => setI((n) => Math.min(last, n + 1))} disabled={i === last}>
          <ChevronRight size={18} />
        </button>
        <span className="how-keys mono">← → space</span>
      </div>
    </div>
  );
}
