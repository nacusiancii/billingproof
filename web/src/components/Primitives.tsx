import { useState } from "react";
import { Check, Copy } from "lucide-react";

export function formatCents(cents: number): string {
  return `$${(cents / 100).toFixed(2)}`;
}

export function formatRelativeTime(iso: string): string {
  const diffSec = Math.max(0, Math.floor((Date.now() - new Date(iso).getTime()) / 1000));
  if (diffSec < 10) return "just now";
  if (diffSec < 60) return `${diffSec}s ago`;
  const min = Math.floor(diffSec / 60);
  if (min < 60) return `${min}m ago`;
  const hrs = Math.floor(min / 60);
  if (hrs < 24) return `${hrs}h ago`;
  return new Date(iso).toLocaleDateString();
}

export function Badge({
  tone = "neutral",
  dot = false,
  children,
}: {
  tone?: "neutral" | "pass" | "fail" | "warn" | "indigo";
  dot?: boolean;
  children: React.ReactNode;
}) {
  const cls = tone === "neutral" ? "badge" : `badge badge-${tone}`;
  return (
    <span className={cls}>
      {dot && <span className="badge-dot" aria-hidden="true" />}
      {children}
    </span>
  );
}

export async function copyToClipboard(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    try {
      const ta = document.createElement("textarea");
      ta.value = text;
      ta.style.position = "fixed";
      ta.style.opacity = "0";
      document.body.appendChild(ta);
      ta.select();
      const ok = document.execCommand("copy");
      document.body.removeChild(ta);
      return ok;
    } catch {
      return false;
    }
  }
}

export function isSafeHttpUrl(raw: string | null | undefined): boolean {
  if (!raw) return false;
  try {
    const u = new URL(raw);
    return u.protocol === "https:" || u.protocol === "http:";
  } catch {
    return false;
  }
}

export function CopyButton({
  text,
  label = "Copy",
  variant = "inline",
}: {
  text: string;
  label?: string;
  variant?: "inline" | "button";
}) {
  const [copied, setCopied] = useState(false);

  const handleCopy = async (e: React.MouseEvent) => {
    e.stopPropagation();
    const ok = await copyToClipboard(text);
    if (ok) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
    }
  };

  if (variant === "button") {
    return (
      <button type="button" className="btn btn-sm" onClick={handleCopy}>
        {copied ? <Check size={13} /> : <Copy size={13} />}
        {copied ? "Copied" : label}
      </button>
    );
  }

  return (
    <button type="button" className="copy-inline" onClick={handleCopy} aria-label={`Copy ${label}`}>
      {copied ? <Check size={12} /> : <Copy size={12} />}
      {copied ? "Copied" : label}
    </button>
  );
}

export function CodeBlock({
  code,
  label = "bash",
}: {
  code: string;
  label?: string;
}) {
  return (
    <div className="code-block">
      <div className="code-block-header">
        <span>{label}</span>
        <CopyButton text={code} label="Copy" />
      </div>
      <pre>
        <code>{code}</code>
      </pre>
    </div>
  );
}

export function IdChip({ label, value }: { label?: string; value: string }) {
  const [copied, setCopied] = useState(false);

  const handleCopy = async () => {
    const ok = await copyToClipboard(value);
    if (ok) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1400);
    }
  };

  return (
    <button
      type="button"
      className="id-chip"
      onClick={handleCopy}
      title={`Copy ${value}`}
    >
      {label && <span style={{ color: "var(--text-muted)" }}>{label}</span>}
      <span>{value}</span>
      {copied ? <Check size={11} color="var(--status-pass)" /> : <Copy size={11} color="var(--text-muted)" />}
    </button>
  );
}

export function BreakerGauge({
  used,
  limit,
  tripped,
}: {
  used: number;
  limit: number;
  tripped: boolean;
}) {
  const pct = limit > 0 ? Math.min(100, Math.round((used / limit) * 100)) : 100;
  const tone = tripped || pct >= 100 ? "tripped" : pct >= 75 ? "warn" : "ok";

  return (
    <div>
      <div
        style={{
          display: "flex",
          justifyContent: "space-between",
          alignItems: "baseline",
          marginBottom: 6,
          fontSize: 12,
        }}
      >
        <span className="tabular" style={{ fontWeight: 600 }}>
          {used} / {limit} transitions
        </span>
        <span className="tabular" style={{ color: "var(--text-muted)" }}>
          {pct}%
        </span>
      </div>
      <div
        className="gauge-track"
        role="progressbar"
        aria-label="Circuit breaker transitions used"
        aria-valuemin={0}
        aria-valuenow={used}
        aria-valuemax={limit}
      >
        <div className={`gauge-fill ${tone}`} style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}
