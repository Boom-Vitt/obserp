import { useVirtualizer } from "@tanstack/react-virtual";
import { useMemo, useRef, useState } from "react";
import { bahtText, type LedgerEntry } from "../lib/api";
import { useI18n, type Locale } from "../lib/i18n";
import { columnLabel, journalMemo } from "../lib/labels";

/** A search matches what the row shows (Thai memo) as well as the stored text; there is no document number column. */
export function ledgerRowMatches(row: LedgerEntry, q: string, locale: Locale): boolean {
  return [row.account_code, row.description, journalMemo(row.description, locale)]
    .some((text) => text.toLowerCase().includes(q));
}

/** A search covers only the loaded rows, so it counts against them, not the server total. */
export function ledgerCountText(shown: number, loaded: number, total: number | null | undefined, searching: boolean, locale: Locale): string {
  const n = (v: number) => v.toLocaleString("en-US");
  if (typeof total !== "number" || total <= loaded) return `${n(shown)} ${locale === "th" ? "แถว" : "rows"}`;
  if (searching) return locale === "th" ? `พบ ${n(shown)} จาก ${n(loaded)} แถวที่โหลด` : `${n(shown)} of ${n(loaded)} loaded rows`;
  return locale === "th" ? `แสดง ${n(shown)} จาก ${n(total)} แถว` : `Showing ${n(shown)} of ${n(total)} rows`;
}

interface VirtualLedgerTableProps {
  entries: LedgerEntry[];
  total?: number | null;
}

export function VirtualLedgerTable({ entries, total }: VirtualLedgerTableProps) {
  const { locale, t } = useI18n();
  const [query, setQuery] = useState("");
  const scrollRef = useRef<HTMLDivElement | null>(null);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return entries;
    return entries.filter((row) => ledgerRowMatches(row, q, locale));
  }, [entries, query, locale]);

  const virtualizer = useVirtualizer({
    count: filtered.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => 40,
    overscan: 8,
  });

  const virtualItems = virtualizer.getVirtualItems();

  return (
    <section className="cl-card" aria-label={t("ledgerRowsLabel")}>
      <div className="cl-page-head" style={{ marginBottom: 12 }}>
        <div>
          <strong>{t("ledgerRowsLabel")}</strong>
          <div className="cl-page-sub">{t("serverTaxNote")}</div>
        </div>
        <div className="cl-row">
          <input
            type="search"
            className="cl-input"
            aria-label={t("ledgerSearchPlaceholder")}
            placeholder={t("ledgerSearchPlaceholder")}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <span className="cl-badge tabular-nums" data-testid="virtual-ledger-count">
            {ledgerCountText(filtered.length, entries.length, total, query.trim() !== "", locale)}
          </span>
        </div>
      </div>

      <div className="cl-virtual-frame">
        {/* No document number column: a journal entry has none of its own (on PostgreSQL its id), and the
            source document's number is already in the description. */}
        <div className="cl-virtual-head">
          <span>{columnLabel("Account", locale)}</span>
          <span>{columnLabel("Description", locale)}</span>
          <span>{columnLabel("Subtotal", locale)}</span>
          <span>{columnLabel("VAT", locale)}</span>
          <span>{columnLabel("Net", locale)}</span>
        </div>
        <div
          ref={scrollRef}
          className="cl-virtual-scroll"
          data-testid="virtual-ledger-scroll"
          data-total-rows={filtered.length}
        >
          <div
            className="cl-virtual-inner"
            style={{ height: `${Math.max(virtualizer.getTotalSize(), 48)}px` }}
          >
            {filtered.length === 0 ? (
              <div className="cl-page-sub" style={{ padding: "14px 16px" }}>
                {t("noRecordsYet")}
              </div>
            ) : (
              virtualItems.map((item) => {
                const row = filtered[item.index];
                if (!row) return null;
                return (
                  <div
                    key={row.id}
                    // A long account name or memo wraps, so each row is measured instead of a fixed 40 px.
                    ref={virtualizer.measureElement}
                    data-testid="virtual-ledger-row"
                    data-index={item.index}
                    className="cl-virtual-row"
                    style={{ transform: `translateY(${item.start}px)` }}
                  >
                    <span className="tabular-nums">{row.account_code}</span>
                    <span>{journalMemo(row.description, locale)}</span>
                    <span className="tabular-nums">{bahtText(row.subtotal_baht)}</span>
                    <span className="tabular-nums">{bahtText(row.vat_baht)}</span>
                    <span className="tabular-nums">{bahtText(row.net_baht)}</span>
                  </div>
                );
              })
            )}
          </div>
        </div>
      </div>
    </section>
  );
}
