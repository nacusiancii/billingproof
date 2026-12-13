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

/** An agent's score climbing from 0 to 100, one verify run at a time. Loops. */
export function HillClimb({ duration = 6400, compact = false }: { duration?: number; compact?: boolean }) {
  const pathRef = useRef<SVGPathElement>(null);
  const [t, setT] = useState(0);
  const [len, setLen] = useState(1);
  const reduce =
    typeof window !== "undefined" && window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

  useEffect(() => {
    if (pathRef.current) setLen(pathRef.current.getTotalLength());
  }, []);

  useEffect(() => {
    if (reduce) {
      setT(1);
      return;
    }
    let raf = 0;
    const start = performance.now();
    const hold = 1600;
    const tick = (now: number) => {
      const e = Math.max(0, now - start) % (duration + hold);
      const p = Math.max(0, Math.min(1, e / duration));
      setT(1 - Math.pow(1 - p, 2.2));
      raf = requestAnimationFrame(tick);
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [duration, reduce]);

  const seg = t * (STEPS.length - 1);
  const idx = Math.min(STEPS.length - 1, Math.floor(seg + 0.0001));
  const score = Math.round(
    STEPS[idx].score + (STEPS[Math.min(idx + 1, STEPS.length - 1)].score - STEPS[idx].score) * (seg - idx)
  );
  const passing = STEPS[idx].pass;
  const dot = pathRef.current ? pathRef.current.getPointAtLength(len * t) : { x: PTS[0][0], y: PTS[0][1] };
  const done = t >= 0.999;

  return (
    <div className={`hill ${compact ? "hill--compact" : ""}`} aria-label={`Verification score ${score} of 100`}>
      <div className="hill-head">
        <span className="hill-cmd mono">
          <span className="hill-prompt">$</span> billingproof verify
        </span>
        <span className={`hill-score mono ${done ? "is-done" : ""}`}>
          {score}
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
            <rect x="0" y="0" width={dot.x} height={H} />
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
        <path
          ref={pathRef}
          d={LINE}
          fill="none"
          stroke="url(#hillStroke)"
          strokeWidth="3.5"
          strokeLinecap="round"
          strokeDasharray={len}
          strokeDashoffset={len * (1 - t)}
        />
        {PTS.map(([x, y], i) =>
          i / (STEPS.length - 1) <= t + 0.001 ? <circle key={i} cx={x} cy={y} r="3" className="hill-node" /> : null
        )}
        <circle cx={dot.x} cy={dot.y} r="14" className="hill-halo" />
        <circle cx={dot.x} cy={dot.y} r="6" className="hill-dot" />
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
