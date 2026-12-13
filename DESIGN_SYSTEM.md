# BillingProof Design System — Precision Instrument

BillingProof is a deterministic verification oracle for Stripe billing systems. Its interface is designed like a **precision test instrument**, not a marketing site.

## Principles

1. **Outcome before architecture.** Lead with what a developer verifies and proves, never with internal component diagrams.
2. **Delete every possible word.** Copy follows Google Developer Documentation style: short imperative headings, scannable tables, copyable commands, zero generic startup adjectives.
3. **Reverb Rule (restraint).** One crisp signal beats five animated widgets. Motion is limited to fast state transitions (`120–180ms`) and live run progress—never decorative gradients or ambient glow.
4. **Tabular precision.** Every currency amount, credit count, score, seed, transition count, and Stripe object ID uses monospace (`JetBrains Mono`) with `font-variant-numeric: tabular-nums`.
5. **Zero-friction developer productivity.** One-click copy on every command and Stripe ID, keyboard navigation (`1`–`4` across views), and zero login walls for inspecting live sandbox telemetry.

## Token Reference (`web/src/styles/tokens.css`)

### Surfaces & Borders
| Token | Value | Usage |
| --- | --- | --- |
| `--bg-canvas` | `#F8FAFC` | Application viewport background |
| `--bg-surface` | `#FFFFFF` | Primary cards, tables, top navigation |
| `--bg-subtle` | `#F1F5F9` | Recessed panels, table headers, secondary controls |
| `--bg-code` | `#0F172A` | Copyable CLI/JSON code blocks |
| `--border-hairline` | `#E2E8F0` | 1px structural dividers & card borders |
| `--border-strong` | `#CBD5E1` | Hover borders and interactive input focus ring edge |

### Text Hierarchy
| Token | Value | Usage |
| --- | --- | --- |
| `--text-primary` | `#0F172A` | Headings, primary metrics, active labels |
| `--text-secondary` | `#475569` | Body copy, descriptions, table cells |
| `--text-muted` | `#64748B` | Captions, timestamps, metadata keys |
| `--text-code` | `#E2E8F0` | Code block foreground on `--bg-code` |

### Brand & Semantic Signals
| Token | Value | Soft Background | Usage |
| --- | --- | --- | --- |
| `--accent-indigo` | `#5B52F5` | `#EEF2FF` | Primary CTA, active nav indicator, Stripe-native focus |
| `--accent-indigo-hover` | `#4A41E0` | — | Primary button hover |
| `--status-pass` | `#047857` | `#ECFDF5` | Passing invariants, `100/100`, `LIVE_STRIPE`, paid top-ups |
| `--status-fail` | `#BE123C` | `#FFF1F2` | Failing invariants, `HTTP 402` circuit breaker tripped |
| `--status-warn` | `#B45309` | `#FFFBEB` | Breaker approaching limit (`>=75%`), `LOCAL_SIM` / demo mode |

### Typography
- **UI Sans:** `'Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif`
- **Telemetry / Code Mono:** `'JetBrains Mono', ui-monospace, SFMono-Regular, Menlo, monospace`
- **Scale:** `11px` micro-label (uppercase tracked `0.06em`), `12px` mono ID/caption, `13px` dense table/control, `14px` body, `16px` section title, `20px` view title, `28px` hero/KPI figure.

### Spacing, Radii & Elevation
- **Spacing scale:** `4px`, `8px`, `12px`, `16px`, `20px`, `24px`, `32px`, `48px`
- **Radii:** `--radius-sm: 6px` (pills, code tags), `--radius-md: 8px` (buttons, inputs), `--radius-lg: 10px` (cards, panels)
- **Elevation:** Flat hairline borders by default; `--shadow-xs: 0 1px 2px rgba(15, 23, 42, 0.04)` on cards, `--shadow-focus: 0 0 0 3px rgba(91, 82, 245, 0.16)` on focus.

## Core Primitives
- **`Badge`**: Semantic status pill (`pass`, `fail`, `warn`, `indigo`, `neutral`) with optional status dot.
- **`CopyButton` & `CodeBlock`**: Monospace command/JSON display with language label and instant clipboard feedback.
- **`KpiCard`**: Single metric, tabular figure, crisp subline, optional Stripe ID copy chip.
- **`BreakerGauge`**: Segmented linear headroom bar transitioning `indigo` → `warn` (`>=75%`) → `fail` (`100%` tripped).
- **`InvariantChip`**: Compact clickable tag (`INV-SIG`, `INV-IDEM`, `INV-MONO`, `INV-REVOKE`, `INV-OVERAGE`, `INV-COMMUTE`) colored by pass/fail state.
