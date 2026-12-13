import { useEffect, useRef, useState } from "react";

const INVS = ["SIG", "IDEM", "MONO", "REVOKE", "OVERAGE", "COMMUTE"] as const;
// Score after each agent iteration, and which invariants pass at that point.
const STEPS: Array<{ score: number; pass: number }> = [
  { score: 0, pass: 0 },
  { score: 30, pass: 2 },
  { score: 50, pass: 3 },
  { score: 65, pass: 4 },
  { score: 85, pass: 5 },
  { score: 100, pass: 6 },
];
const W = 520;
const H = 220;
const PAD = 18;

function pointsFor(): Array<[number, number]> {
  return STEPS.map((s, i) => [
    PAD + (i * (W - PAD * 2)) / (STEPS.length - 1),
    H - PAD - (s.score / 100) * (H - PAD * 2),
  ]);
}

function smoothPath(pts: Array<[number, number]>): string {
  let d = `M ${pts[0][0]} ${pts[0][1]}`;
  for (let i = 1; i < pts.length; i++) {
    const [x0, y0] = pts[i - 1];
    const [x1, y1] = pts[i];
    const cx = (x0 + x1) / 2;
    d += ` C ${cx} ${y0}, ${cx} ${y1}, ${x1} ${y1}`;
  }
  return d;
}

const PTS = pointsFor();
const LINE = smoothPath(PTS);
const AREA = `${LINE} L ${PTS[PTS.length - 1][0]} ${H} L ${PTS[0][0]} ${H} Z`;

const SAMPLES = 160;

/** An agent's score climbing from 0 to 100, one verify run at a time. Loops while visible. */
export function HillClimb({ duration = 6400, compact = false }: { duration?: number; compact?: boolean }) {
  const rootRef = useRef<HTMLDivElement>(null);
  const pathRef = useRef<SVGPathElement>(null);
  const clipRef = useRef<SVGRectElement>(null);
  const dotRef = useRef<SVGGElement>(null);
  const scoreRef = useRef<HTMLSpanElement>(null);
  // React only re-renders on the 6 milestones, not every frame.
  const [idx, setIdx] = useState(0);
  const [done, setDone] = useState(false);

  useEffect(() => {
    const path = pathRef.current;
    const root = rootRef.current;
    if (!path || !root) return;
    const len = path.getTotalLength();
    path.style.strokeDasharray = `${len}`;
    const lut = Array.from({ length: SAMPLES + 1 }, (_, k) => path.getPointAtLength((len * k) / SAMPLES));

    const draw = (t: number) => {
      const f = t * SAMPLES;
      const i0 = Math.min(SAMPLES, Math.floor(f));
      const i1 = Math.min(SAMPLES, i0 + 1);
      const fr = f - i0;
      const x = lut[i0].x + (lut[i1].x - lut[i0].x) * fr;
      const y = lut[i0].y + (lut[i1].y - lut[i0].y) * fr;
      path.style.strokeDashoffset = `${len * (1 - t)}`;
      clipRef.current?.setAttribute("width", `${x}`);
      if (dotRef.current) dotRef.current.setAttribute("transform", `translate(${x} ${y})`);
      const seg = t * (STEPS.length - 1);
      const k = Math.min(STEPS.length - 1, Math.floor(seg + 0.0001));
      const next = STEPS[Math.min(k + 1, STEPS.length - 1)].score;
      const score = String(Math.round(STEPS[k].score + (next - STEPS[k].score) * (seg - k)));
      if (scoreRef.current && scoreRef.current.textContent !== score) scoreRef.current.textContent = score;
      setIdx(k);
      setDone(t >= 0.999);
    };

    if (window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) {
      draw(1);
      return;
    }

    let raf = 0;
    let visible = true;
    let elapsed = 0;
    let last = performance.now();
    const total = duration + 1600;
    const tick = (now: number) => {
      elapsed = (elapsed + Math.max(0, now - last)) % total;
      last = now;
      const p = Math.min(1, elapsed / duration);
      draw(1 - Math.pow(1 - p, 2.2));
      raf = requestAnimationFrame(tick);
    };
    const start = () => {
      if (raf || !visible || document.hidden) return;
      last = performance.now();
      raf = requestAnimationFrame(tick);
    };
    const stop = () => {
      cancelAnimationFrame(raf);
      raf = 0;
    };
    const io = new IntersectionObserver(([e]) => {
      visible = e.isIntersecting;
      if (visible) start();
      else stop();
    });
    io.observe(root);
    const onVis = () => (document.hidden ? stop() : start());
    document.addEventListener("visibilitychange", onVis);
    start();
    return () => {
      stop();
      io.disconnect();
      document.removeEventListener("visibilitychange", onVis);
    };
  }, [duration]);

  const passing = STEPS[idx].pass;

  return (
    <div ref={rootRef} className={`hill ${compact ? "hill--compact" : ""}`} aria-label="Verification score climbing to 100">
      <div className="hill-head">
        <span className="hill-cmd mono">
          <span className="hill-prompt">$</span> billingproof verify
        </span>
        <span className={`hill-score mono ${done ? "is-done" : ""}`}>
          <span ref={scoreRef} className="hill-score-num">
            0
          </span>
          <span>/100</span>
        </span>
      </div>
      <svg viewBox={`0 0 ${W} ${H}`} className="hill-svg" role="img" aria-hidden="true">
        <defs>
          <linearGradient id="hillStroke" x1="0" x2="1" y1="0" y2="0">
            <stop offset="0%" stopColor="#f43f5e" />
            <stop offset="45%" stopColor="#8b5cf6" />
            <stop offset="100%" stopColor="#10b981" />
          </linearGradient>
          <linearGradient id="hillFill" x1="0" x2="0" y1="0" y2="1">
            <stop offset="0%" stopColor="#8b5cf6" stopOpacity="0.35" />
            <stop offset="100%" stopColor="#8b5cf6" stopOpacity="0" />
          </linearGradient>
          <clipPath id="hillClip">
            <rect ref={clipRef} x="0" y="0" width={PTS[0][0]} height={H} />
          </clipPath>
        </defs>
        {[0.25, 0.5, 0.75].map((g) => (
          <line key={g} x1={PAD} x2={W - PAD} y1={PAD + g * (H - PAD * 2)} y2={PAD + g * (H - PAD * 2)} className="hill-grid" />
        ))}
        <line x1={PAD} x2={W - PAD} y1={PAD} y2={PAD} className="hill-goal" />
        <text x={W - PAD} y={PAD - 5} textAnchor="end" className="hill-goal-label">
          100 · held-out seed
        </text>
        <path d={AREA} fill="url(#hillFill)" clipPath="url(#hillClip)" />
        <path ref={pathRef} d={LINE} fill="none" stroke="url(#hillStroke)" strokeWidth="3.5" strokeLinecap="round" />
        {PTS.map(([x, y], i) => (
          <circle key={i} cx={x} cy={y} r="3" className="hill-node" style={{ opacity: i <= idx ? 1 : 0 }} />
        ))}
        <g ref={dotRef} transform={`translate(${PTS[0][0]} ${PTS[0][1]})`}>
          <circle r="14" className="hill-halo" />
          <circle r="6" className="hill-dot" />
        </g>
      </svg>
      <div className="hill-invs">
        {INVS.map((id, i) => (
          <span key={id} className={`hill-inv mono ${i < passing ? "pass" : "fail"}`}>
            {id}
          </span>
        ))}
      </div>
    </div>
  );
}
