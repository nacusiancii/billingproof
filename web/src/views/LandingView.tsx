import { useEffect, useRef, useState } from "react";
import { ArrowRight, LayoutDashboard, Play, ShieldCheck, Mountain, Receipt, Plug } from "lucide-react";
import { HillClimb } from "../components/HillClimb";
import { CopyButton } from "../components/Primitives";
import type { ViewRoute } from "../lib/types";
import { INSTALL_URL, type Session } from "../lib/session";

const MCP_ADD = "claude mcp add billingproof -- billingproof mcp --proxy-port 4299";

/** Adds .is-in to every [data-reveal] child once it scrolls into view. */
function useReveal() {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const root = ref.current;
    if (!root) return;
    const els = Array.from(root.querySelectorAll<HTMLElement>("[data-reveal]"));
    if (!("IntersectionObserver" in window)) {
      els.forEach((el) => el.classList.add("is-in"));
      return;
    }
    const io = new IntersectionObserver(
      (entries) =>
        entries.forEach((e) => {
          if (e.isIntersecting) {
            e.target.classList.add("is-in");
            io.unobserve(e.target);
          }
        }),
      { threshold: 0.15 }
    );
    els.forEach((el) => io.observe(el));
    // Never leave content hidden for crawlers, agents or full-page screenshots.
    const t = window.setTimeout(() => els.forEach((el) => el.classList.add("is-in")), 1800);
    return () => {
      io.disconnect();
      window.clearTimeout(t);
    };
  }, []);
  return ref;
}

/** Card that tracks the pointer for a soft spotlight. */
function Spot({ className = "", children, delay = 0 }: { className?: string; children: React.ReactNode; delay?: number }) {
  const rect = useRef<DOMRect | null>(null);
  return (
    <article
      className={`spot ${className}`}
      data-reveal
      style={{ transitionDelay: `${delay}ms` }}
      onPointerEnter={(e) => (rect.current = e.currentTarget.getBoundingClientRect())}
      onPointerLeave={() => (rect.current = null)}
      onPointerMove={(e) => {
        const r = rect.current ?? e.currentTarget.getBoundingClientRect();
        e.currentTarget.style.setProperty("--mx", `${e.clientX - r.left}px`);
        e.currentTarget.style.setProperty("--my", `${e.clientY - r.top}px`);
      }}
    >
      {children}
    </article>
  );
}

const WORDS = ["agent", "billing", "webhooks", "LLM"];

function Rotator() {
  const [i, setI] = useState(0);
  useEffect(() => {
    if (window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return;
    const id = window.setInterval(() => setI((n) => (n + 1) % WORDS.length), 2400);
    return () => window.clearInterval(id);
  }, []);
  return (
    <span className="rotator" aria-live="off">
      <span key={i} className="rotator-word">
        {WORDS[i]}
      </span>
    </span>
  );
}

function ReceiptLines() {
  const lines = [
    ["INV-IDEM caught", "$0.50"],
    ["INV-MONO caught", "$0.50"],
    ["140 chaos transitions", "$1.40"],
  ];
  return (
    <div className="receipt mono">
      {lines.map(([l, r], i) => (
        <div key={l} className="receipt-line" style={{ animationDelay: `${i * 220}ms` }}>
          <span>{l}</span>
          <span>{r}</span>
        </div>
      ))}
      <div className="receipt-total">
        <span>Total</span>
        <span>$2.40</span>
      </div>
    </div>
  );
}

export function LandingView({ session, onNavigate }: { session: Session; onNavigate: (r: ViewRoute) => void }) {
  const ref = useReveal();
  const go = (r: ViewRoute) => (e: React.MouseEvent) => {
    e.preventDefault();
    onNavigate(r);
  };

  return (
    <div className="landing" ref={ref}>
      <div className="landing-bg" aria-hidden="true">
        <div className="orb orb-a" />
        <div className="orb orb-b" />
        <div className="grid-floor" />
      </div>

      <section className="lp-hero">
        <div className="lp-hero-copy">
          <span className="eyebrow">
            <span className="eyebrow-dot" /> Verification as a Service · CLI + MCP
          </span>
          <h1 className="lp-hero-title" style={{ animationDelay: "60ms" }}>
            Give your
            <Rotator />
            a hill to climb.
          </h1>
          <p className="lp-hero-sub" style={{ animationDelay: "120ms" }}>
            Attack your payment integrations against 10&nbsp;invariants. Score&nbsp;0–100.
            <br />
            $0.50 per unique bug. $0.01 per transition. $5&nbsp;free.
          </p>
          <div className="lp-hero-ctas" style={{ animationDelay: "180ms" }}>
            <a href="#/try" className="cta cta-primary" onClick={go("try")} data-testid="cta-try">
              {session.name ? `Continue, ${session.name.split(" ")[0]}` : "Try it now"} <ArrowRight size={16} />
            </a>
            <a href="#/how" className="cta cta-ghost" onClick={go("how")} data-testid="cta-how">
              <Play size={14} /> Show me how it works
            </a>
            <a href="#/dashboard" className="cta cta-link" onClick={go("dashboard")} data-testid="cta-dashboard">
              <LayoutDashboard size={14} /> Dashboard
            </a>
          </div>
        </div>
        <div className="lp-hero-visual" style={{ animationDelay: "240ms" }}>
          <HillClimb />
        </div>
      </section>

      <section className="bento" aria-label="Why BillingProof">
        <Spot className="b-vaas">
          <ShieldCheck className="b-icon" size={20} />
          <h2>10 billing invariants</h2>
          <p>Subscriptions and one-time checkout. Duplicate webhooks, late events, forged signatures, tampered prices.</p>
          <div className="chips mono">
            {["SIG", "IDEM", "MONO", "REVOKE", "OVERAGE", "COMMUTE", "PRICE", "PAY-SIG", "FULFILL", "PAY-IDEM"].map((c, i) => (
              <span key={c} style={{ animationDelay: `${i * 90}ms` }}>
                {c}
              </span>
            ))}
          </div>
        </Spot>
        <Spot className="b-hill" delay={80}>
          <Mountain className="b-icon" size={20} />
          <h2>Fix, rerun, reach 100</h2>
          <p>100 only counts if a held-out random seed passes too.</p>
          <div className="mini-steps mono">
            <span>34</span>
            <ArrowRight size={12} />
            <span>67</span>
            <ArrowRight size={12} />
            <span className="win">100</span>
          </div>
        </Spot>
        <Spot className="b-bill" delay={160}>
          <Receipt className="b-icon" size={20} />
          <h2>Outcome-based billing</h2>
          <p>
            <b className="mono">$0.50</b> per unique defect. <b className="mono">$0.01</b> per chaos transition.{" "}
            <b className="mono">$5</b> free.
          </p>
          <ReceiptLines />
          <p className="spot-note">Same defect across reruns? Charged once.</p>
        </Spot>
        <Spot className="b-prov" delay={240}>
          <Plug className="b-icon" size={20} />
          <h2>Stripe live. More next.</h2>
          <ul className="prov">
            <li>
              <span className="prov-name">Stripe</span>
              <span className="pill pill-live">Supported</span>
            </li>
            <li>
              <span className="prov-name">Paddle</span>
              <span className="pill">Planned</span>
            </li>
            <li>
              <span className="prov-name">HubSpot</span>
              <span className="pill">Planned</span>
            </li>
          </ul>
        </Spot>
      </section>

      <section className="agents" data-reveal aria-label="For agents">
        <div>
          <span className="eyebrow eyebrow-quiet">CLI + MCP</span>
          <h2>Install, then add the MCP server.</h2>
        </div>
        <div className="agent-cmds">
          <div className="agent-cmd">
            <code className="mono">curl -fsSL {INSTALL_URL} | sh</code>
            <CopyButton text={`curl -fsSL ${INSTALL_URL} | sh`} />
          </div>
          <div className="agent-cmd">
            <code className="mono">{MCP_ADD}</code>
            <CopyButton text={MCP_ADD} />
          </div>
        </div>
      </section>

      <section className="final" data-reveal>
        <h2>Ship billing you can prove.</h2>
        <a href="#/try" className="cta cta-primary cta-lg" onClick={go("try")}>
          Try it now <ArrowRight size={18} />
        </a>
      </section>
    </div>
  );
}
