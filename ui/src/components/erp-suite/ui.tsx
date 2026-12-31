import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useI18n } from "../../lib/i18n";
import { valueLabel } from "../../lib/labels";
import { useRecordView } from "../RecordView";

export type StatusTone = "ok" | "warn" | "crit" | "neutral";

/** Local bilingual helper so /erp-suite works independently without changing pinned lib/i18n ROUTES_DICTIONARY. */
export function useErpTx() {
  const { locale } = useI18n();
  const th = locale === "th";
  return {
    th,
    locale,
    tx: (thai: string, english: string) => (th ? thai : english),
  };
}

export function StatusPill({ tone, children }: { tone: StatusTone; children: ReactNode }) {
  const { locale } = useI18n();
  // A bare status code reads as words ("CLOSED" → "ปิดแล้ว"); composed content passes through as given.
  return <span className={`ex-status is-${tone}`}>{typeof children === "string" ? valueLabel(children, locale) : children}</span>;
}

export interface ResponsiveColumn<T> {
  key: string;
  label: string;
  align?: "left" | "right";
  render: (row: T) => ReactNode;
}

/**
 * Renders full ledger/operations tables on Desktop/iPad (>= 840px) and touch-friendly
 * stacked cards on iPhone/Android (< 840px) with zero horizontal overflow.
 */
export function ResponsiveDataList<T>({
  rows,
  rowKey,
  columns,
  mobileTitle,
  mobileBadge,
  mobileAction,
  testId,
  scrollLabelledBy,
}: {
  rows: T[];
  rowKey: (row: T, idx: number) => string;
  columns: Array<ResponsiveColumn<T>>;
  mobileTitle: (row: T) => ReactNode;
  mobileBadge?: (row: T) => ReactNode;
  mobileAction?: (row: T) => ReactNode;
  testId?: string;
  scrollLabelledBy?: string;
}) {
  // The detail is read-only: the "action" columns hold the row's own buttons and selects, which stay in the list.
  const record = useRecordView<T>((row) => columns.filter((col) => col.key !== "action").map((col) => ({ label: col.label, value: col.render(row) })));
  // A table wider than its column (a 1024 px window) shows the cards instead of scrolling sideways, so no row's
  // buttons sit out of view. The hidden table keeps its layout, so widening the window brings it back.
  const frameRef = useRef<HTMLDivElement>(null);
  const [stacked, setStacked] = useState(false);
  useLayoutEffect(() => {
    const frame = frameRef.current;
    const table = frame?.firstElementChild as HTMLElement | null | undefined;
    if (!frame || !table || typeof ResizeObserver === "undefined") return;
    const check = () => setStacked(table.offsetWidth > frame.clientWidth + 1);
    check();
    const observer = new ResizeObserver(check);
    observer.observe(frame);
    observer.observe(table);
    return () => observer.disconnect();
  }, []);
  const scrollLabel = !stacked && rows.length ? scrollLabelledBy : undefined;
  return (
    <div data-testid={testId} className={`ex-list${stacked ? " is-stacked" : ""}`}>
      {record.view}
      <div className="ex-desktop-table" ref={frameRef} aria-hidden={stacked || undefined}
        role={scrollLabel ? "region" : undefined} aria-labelledby={scrollLabel} tabIndex={scrollLabel ? 0 : undefined}>
        <table className="ex-table">
          <thead>
            <tr>
              {columns.map((col) => (
                <th key={col.key} scope="col" className={col.align === "right" ? "ex-num" : undefined}>
                  {col.label}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((row, idx) => (
              <tr key={rowKey(row, idx)} {...record.rowProps(row)}>
                {columns.map((col) => (
                  <td key={col.key} className={col.align === "right" ? "ex-num" : undefined}>
                    {col.render(row)}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      <div className="ex-mobile-cards">
        {rows.map((row, idx) => (
          <article key={rowKey(row, idx)} className="ex-mcard" {...record.rowProps(row)}>
            <div className="ex-mcard-head">
              <div className="ex-mcard-title">{mobileTitle(row)}</div>
              {mobileBadge ? <div>{mobileBadge(row)}</div> : null}
            </div>
            <dl className="ex-mcard-grid">
              {columns.map((col) => (
                <div key={col.key} className="ex-mcard-kv">
                  <dt>{col.label}</dt>
                  <dd>{col.render(row)}</dd>
                </div>
              ))}
            </dl>
            {mobileAction ? <div className="ex-row">{mobileAction(row)}</div> : null}
          </article>
        ))}
      </div>
    </div>
  );
}
