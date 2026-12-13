import { useEffect, useRef, useState } from "react";
import { BookOpen, ExternalLink, FlaskConical, LayoutDashboard, Palette } from "lucide-react";
import { DEFAULT_SERVICE_URL, fetchHealth } from "./lib/api";
import {
  applySimulatedRun,
  applySimulatedTopUp,
  createInitialDemoState,
  type DemoState,
} from "./lib/demoStore";
import type { HealthResponse, InvariantId, ViewRoute } from "./lib/types";
import { Badge } from "./components/Primitives";
import { QuickStartView } from "./views/QuickStartView";
import { DashboardView } from "./views/DashboardView";
import { ChaosLabView } from "./views/ChaosLabView";
import { DesignSystemView } from "./views/DesignSystemView";

function readHashRoute(): ViewRoute {
  const hash = window.location.hash.replace(/^#\/?/, "").split("?")[0];
  if (hash === "dashboard") return "dashboard";
  if (hash === "lab") return "lab";
  if (hash === "design-system") return "design-system";
  return "quickstart";
}

const NAV_ITEMS: Array<{
  route: ViewRoute;
  label: string;
  keyHint: string;
  icon: typeof BookOpen;
}> = [
  { route: "quickstart", label: "Quick Start", keyHint: "1", icon: BookOpen },
  { route: "dashboard", label: "Dashboard", keyHint: "2", icon: LayoutDashboard },
  { route: "lab", label: "Chaos Lab", keyHint: "3", icon: FlaskConical },
  { route: "design-system", label: "Design System", keyHint: "4", icon: Palette },
];

export function App() {
  const [route, setRoute] = useState<ViewRoute>(readHashRoute);
  const [serviceUrl, setServiceUrl] = useState<string>(
    () => localStorage.getItem("bp_service_url") || DEFAULT_SERVICE_URL
  );
  const [health, setHealth] = useState<HealthResponse | null>(null);
  const [healthOffline, setHealthOffline] = useState(false);
  const [demoState, setDemoState] = useState<DemoState>(createInitialDemoState);
  const demoStateRef = useRef(demoState);
  demoStateRef.current = demoState;

  const navigate = (next: ViewRoute) => {
    setRoute(next);
    window.location.hash = next === "quickstart" ? "#/" : `#/${next}`;
    window.scrollTo({ top: 0, behavior: "instant" as ScrollBehavior });
  };

  useEffect(() => {
    const onHash = () => setRoute(readHashRoute());
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);

  // Keyboard shortcuts: 1-4 switch views when not typing in an input
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.isContentEditable)
      ) {
        return;
      }
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      if (e.key === "1") navigate("quickstart");
      else if (e.key === "2") navigate("dashboard");
      else if (e.key === "3") navigate("lab");
      else if (e.key === "4") navigate("design-system");
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  useEffect(() => {
    let active = true;
    setHealthOffline(false);
    fetchHealth(serviceUrl)
      .then((res) => {
        if (active) setHealth(res);
      })
      .catch(() => {
        if (active) {
          setHealth(null);
          setHealthOffline(true);
        }
      });
    return () => {
      active = false;
    };
  }, [serviceUrl]);

  const handleServiceUrlChange = (url: string) => {
    const cleaned = url.trim().replace(/\/+$/, "") || DEFAULT_SERVICE_URL;
    localStorage.setItem("bp_service_url", cleaned);
    setServiceUrl(cleaned);
  };

  const handleRecordLabRun = (input: {
    targetName: string;
    transitions: number;
    failingInvariantIds: InvariantId[];
    score: number;
    heldOutPassed: boolean;
    summaryLine: string;
    seed: number;
  }) => {
    const res = applySimulatedRun(demoStateRef.current, input);
    if (!res.ok) return res;
    demoStateRef.current = res.next;
    setDemoState(res.next);
    return {
      ok: true as const,
      costCents: res.run.receipt.costCents,
      newDefects: res.run.receipt.defectsMetered,
    };
  };

  const handleDemoTopUp = () => {
    const next = applySimulatedTopUp(demoStateRef.current);
    demoStateRef.current = next;
    setDemoState(next);
  };

  return (
    <div className="app-shell">
      <header className="topbar">
        <div className="topbar-inner">
          <button type="button" className="brand" onClick={() => navigate("quickstart")}>
            <span className="brand-mark" aria-hidden="true">
              <svg width="16" height="16" viewBox="0 0 32 32">
                <path
                  d="M7 8h10a4.5 4.5 0 0 1 0 9H7V8zm0 9h11a4.5 4.5 0 0 1 0 9H7v-9z"
                  fill="none"
                  stroke="#818CF8"
                  strokeWidth="3"
                />
                <circle cx="24" cy="9" r="3" fill="#10B981" />
              </svg>
            </span>
            <span>BillingProof</span>
            <span className="mono" style={{ fontSize: 11, color: "var(--text-muted)" }}>
              v0.1
            </span>
          </button>

          <nav className="nav-tabs" aria-label="Primary">
            {NAV_ITEMS.map(({ route: itemRoute, label, keyHint, icon: Icon }) => (
              <button
                key={itemRoute}
                type="button"
                className={`nav-tab ${route === itemRoute ? "active" : ""}`}
                onClick={() => navigate(itemRoute)}
              >
                <Icon size={14} />
                <span>{label}</span>
                <span className="kbd">{keyHint}</span>
              </button>
            ))}
          </nav>

          <div className="topbar-right">
            {health ? (
              <Badge tone="pass" dot>
                API · {health.mode === "LIVE_STRIPE" ? "STRIPE_SANDBOX" : health.mode}
              </Badge>
            ) : healthOffline ? (
              <Badge tone="warn" dot>
                API Unreachable
              </Badge>
            ) : (
              <Badge tone="neutral">Checking API…</Badge>
            )}
            <a
              className="btn btn-sm btn-ghost"
              href="https://github.com/nacusiancii/billingproof"
              target="_blank"
              rel="noreferrer"
            >
              GitHub <ExternalLink size={12} />
            </a>
          </div>
        </div>
      </header>

      <main className="main-container">
        {route === "quickstart" && (
          <QuickStartView serviceUrl={serviceUrl} onNavigate={navigate} />
        )}
        {route === "dashboard" && (
          <DashboardView
            serviceUrl={serviceUrl}
            onServiceUrlChange={handleServiceUrlChange}
            demoState={demoState}
            onDemoTopUp={handleDemoTopUp}
            onNavigate={navigate}
          />
        )}
        {route === "lab" && (
          <ChaosLabView
            demoState={demoState}
            onRecordLabRun={handleRecordLabRun}
            onDemoTopUp={handleDemoTopUp}
            onNavigate={navigate}
          />
        )}
        {route === "design-system" && <DesignSystemView />}
      </main>

      <footer className="footer">
        <div className="footer-inner">
          <div>
            <strong>BillingProof</strong> · Deterministic Stripe Billing Chaos Verifier (CLI · MCP · Service Layer)
          </div>
          <div style={{ display: "flex", alignItems: "center", gap: 14 }}>
            <span>
              Press <span className="kbd">1</span>–<span className="kbd">4</span> to switch views
            </span>
            <a href="https://github.com/nacusiancii/billingproof/blob/main/SKILL.md" target="_blank" rel="noreferrer">
              SKILL.md
            </a>
            <a href="https://github.com/nacusiancii/billingproof/releases" target="_blank" rel="noreferrer">
              Releases
            </a>
          </div>
        </div>
      </footer>
    </div>
  );
}
