import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { BookOpen, ExternalLink, FlaskConical, LayoutDashboard, Play } from "lucide-react";
import { DEFAULT_SERVICE_URL, fetchHealth } from "./lib/api";
import {
  applySimulatedRun,
  applySimulatedTopUp,
  createInitialDemoState,
  type DemoState,
  type SimulatedRunInput,
} from "./lib/demoStore";
import type { HealthResponse, ViewRoute } from "./lib/types";
import { Badge, formatModeLabel, formatServiceHost } from "./components/Primitives";
import { LandingView } from "./views/LandingView";

// Only the landing page ships in the first chunk.
const QuickStartView = lazy(() => import("./views/QuickStartView").then((m) => ({ default: m.QuickStartView })));
const DashboardView = lazy(() => import("./views/DashboardView").then((m) => ({ default: m.DashboardView })));
const ChaosLabView = lazy(() => import("./views/ChaosLabView").then((m) => ({ default: m.ChaosLabView })));
const DesignSystemView = lazy(() => import("./views/DesignSystemView").then((m) => ({ default: m.DesignSystemView })));
const TryView = lazy(() => import("./views/TryView").then((m) => ({ default: m.TryView })));
const HowView = lazy(() => import("./views/HowView").then((m) => ({ default: m.HowView })));
import { loadSession, type Session } from "./lib/session";

const ROUTE_HASH: Record<ViewRoute, string> = {
  home: "#/",
  try: "#/try",
  how: "#/how",
  quickstart: "#/start",
  dashboard: "#/dashboard",
  lab: "#/lab",
  "design-system": "#/design-system",
};
const IMMERSIVE: ViewRoute[] = ["home", "try", "how"];

function readHashRoute(): ViewRoute {
  const hash = window.location.hash.replace(/^#\/?/, "").split("?")[0];
  if (hash === "dashboard") return "dashboard";
  if (hash === "lab") return "lab";
  if (hash === "design-system") return "design-system";
  if (hash === "start" || hash === "quickstart") return "quickstart";
  if (hash === "try") return "try";
  if (hash === "how") return "how";
  return "home";
}

const NAV_ITEMS: Array<{
  route: ViewRoute;
  label: string;
  keyHint: string;
  icon: typeof BookOpen;
}> = [
  { route: "how", label: "How it works", keyHint: "1", icon: Play },
  { route: "quickstart", label: "Docs", keyHint: "2", icon: BookOpen },
  { route: "lab", label: "Chaos Lab", keyHint: "3", icon: FlaskConical },
  { route: "dashboard", label: "Dashboard", keyHint: "4", icon: LayoutDashboard },
];

export function App() {
  const [route, setRoute] = useState<ViewRoute>(readHashRoute);
  const [serviceUrl, setServiceUrl] = useState<string>(
    () => localStorage.getItem("bp_service_url") || DEFAULT_SERVICE_URL
  );
  const [health, setHealth] = useState<HealthResponse | null>(null);
  const [healthOffline, setHealthOffline] = useState(false);
  const [demoState, setDemoState] = useState<DemoState>(createInitialDemoState);
  const [session, setSession] = useState<Session>(loadSession);
  const immersive = IMMERSIVE.includes(route);

  useEffect(() => {
    const sync = () => setSession(loadSession());
    window.addEventListener("bp-session", sync);
    window.addEventListener("storage", sync);
    return () => {
      window.removeEventListener("bp-session", sync);
      window.removeEventListener("storage", sync);
    };
  }, []);
  const demoStateRef = useRef(demoState);
  demoStateRef.current = demoState;

  const navigate = (next: ViewRoute) => {
    setRoute(next);
    window.location.hash = ROUTE_HASH[next];
    window.scrollTo({ top: 0, behavior: "instant" as ScrollBehavior });
  };

  useEffect(() => {
    const onHash = () => setRoute(readHashRoute());
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);

  // Keyboard shortcuts: 1-3 switch views when not typing in a form control
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.tagName === "SELECT" ||
          target.isContentEditable)
      ) {
        return;
      }
      if (e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
      if (readHashRoute() === "how" || readHashRoute() === "try") return;
      if (e.key === "1") navigate("how");
      else if (e.key === "2") navigate("quickstart");
      else if (e.key === "3") navigate("lab");
      else if (e.key === "4") navigate("dashboard");
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  useEffect(() => {
    if (immersive) return;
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
  }, [serviceUrl, immersive]);

  const handleServiceUrlChange = (url: string) => {
    const cleaned = url.trim().replace(/\/+$/, "") || DEFAULT_SERVICE_URL;
    localStorage.setItem("bp_service_url", cleaned);
    setServiceUrl(cleaned);
  };

  const handleRecordLabRun = (input: SimulatedRunInput) => {
    const res = applySimulatedRun(demoStateRef.current, input);
    if (!res.ok) return res;
    demoStateRef.current = res.next;
    setDemoState(res.next);
    return {
      ok: true as const,
      costCents: res.run.receipt.costCents,
      computeCostCents: res.run.receipt.computeCostCents,
      meteredTransitions: res.run.receipt.transitionsMetered,
      newDefects: res.run.receipt.defectsMetered,
    };
  };

  const handleDemoTopUp = () => {
    const next = applySimulatedTopUp(demoStateRef.current);
    demoStateRef.current = next;
    setDemoState(next);
  };

  return (
    <div className={`app-shell ${immersive ? "is-immersive" : ""}`}>
      <header className="topbar">
        <div className="topbar-inner">
          <button type="button" className="brand" onClick={() => navigate("home")}>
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
            <span className="mono hide-sm" style={{ fontSize: 11, color: "var(--text-muted)" }}>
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
            <span className="api-pill" title={`BillingProof API: ${serviceUrl}`}>
              {health ? (
                <Badge tone={health.mode === "LOCAL_SIM" ? "warn" : "pass"} dot>
                  <span className="truncate">
                    {formatServiceHost(serviceUrl)} · {formatModeLabel(health.mode)}
                  </span>
                </Badge>
              ) : healthOffline ? (
                <Badge tone="warn" dot>
                  <span className="truncate">{formatServiceHost(serviceUrl)} · unreachable</span>
                </Badge>
              ) : (
                <Badge tone="neutral">
                  <span className="truncate">{formatServiceHost(serviceUrl)} · checking…</span>
                </Badge>
              )}
            </span>
            <a
              className="btn btn-sm btn-ghost"
              href="https://github.com/nacusiancii/billingproof"
              target="_blank"
              rel="noreferrer"
              aria-label="BillingProof on GitHub"
            >
              <span className="hide-sm">GitHub</span> <ExternalLink size={12} />
            </a>
          </div>
        </div>
      </header>

      {route === "home" && <LandingView session={session} onNavigate={navigate} />}
      <Suspense fallback={<div className="route-loading" />}>
      {route === "try" && <TryView session={session} onSession={setSession} onNavigate={navigate} />}
      {route === "how" && <HowView onNavigate={navigate} />}

      <main className="main-container" hidden={immersive}>
        {route === "quickstart" && (
          <QuickStartView serviceUrl={serviceUrl} onNavigate={navigate} />
        )}
        {route === "dashboard" && (
          <DashboardView
            key={session.apiKey || "anon"}
            session={session}
            onSession={setSession}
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

      </Suspense>

      <footer className="footer" hidden={immersive}>
        <div className="footer-inner">
          <div>
            <strong>BillingProof</strong> · Verification as a Service — Verify your payment integrations before incidents hit production
          </div>
          <div style={{ display: "flex", alignItems: "center", gap: 14 }}>
            <span className="hide-sm">
              Press <span className="kbd">1</span>–<span className="kbd">4</span> to switch views
            </span>
            <a
              href="#/design-system"
              onClick={(e) => {
                e.preventDefault();
                navigate("design-system");
              }}
            >
              Design System
            </a>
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
