import { fitFigure } from "../../lib/fitFigure";
import { AlertOctagon, BarChart3, Clock, TrendingUp, type LucideIcon } from "lucide-react";
import { AccessLink } from "../AccessLink";

export type MetricTone = "positive" | "warning" | "danger" | "info";

export interface MetricItem {
  key: string;
  label: string;
  value: string | number;
  subtitle?: string;
  badge?: string;
  tone: MetricTone;
  to?: string;
  testId?: string;
}

const TONE_ICON: Record<MetricTone, LucideIcon> = {
  positive: TrendingUp,
  warning: Clock,
  danger: AlertOctagon,
  info: BarChart3,
};

/** Balance rows of up to five so every additional row has at least three metrics. */
export function MetricStrip({
  items,
  compact = false,
  testId,
  ariaLabel,
}: {
  items: readonly MetricItem[];
  compact?: boolean;
  testId?: string;
  ariaLabel?: string;
}) {
  if (items.length === 0) return null;
  const rows = [];
  for (let start = 0; start < items.length;) {
    const remaining = items.length - start;
    const size = Math.ceil(remaining / Math.ceil(remaining / 5));
    rows.push(items.slice(start, start + size));
    start += size;
  }
  return (
    <div
      className={`cl-metric-strip${compact ? " is-compact" : ""}`}
      data-testid={testId}
      role={ariaLabel ? "region" : undefined}
      aria-label={ariaLabel}
    >
      {rows.map((row) => (
        <div className="cl-metric-row" key={row[0].key}>
          {row.map((item) => {
            const Icon = TONE_ICON[item.tone];
            const cls = `cl-metric-card is-tone-${item.tone}${compact ? " is-compact" : ""}`;
            const tid = item.testId ?? `metric-${item.key}`;
            const body = (
              <>
                <div className="cl-metric-head">
                  <span className="cl-metric-label">{item.label}</span>
                  <span className="cl-metric-icon" aria-hidden="true">
                    <Icon size={compact ? 13 : 15} />
                  </span>
                </div>
                <div ref={fitFigure} className="cl-metric-value tabular-nums">{item.value}</div>
                {item.badge || item.subtitle ? (
                  <div className="cl-metric-foot">
                    {item.badge ? <span className="cl-metric-badge">{item.badge}</span> : null}
                    {item.subtitle ? <span className="cl-metric-sub">{item.subtitle}</span> : null}
                  </div>
                ) : null}
              </>
            );
            return item.to ? (
              <AccessLink key={item.key} to={item.to as never} className={cls} data-tone={item.tone} data-testid={tid}>
                {body}
              </AccessLink>
            ) : (
              <article key={item.key} className={cls} data-tone={item.tone} data-testid={tid}>
                {body}
              </article>
            );
          })}
        </div>
      ))}
    </div>
  );
}
