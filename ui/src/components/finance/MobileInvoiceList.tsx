import { fitFigure } from "../../lib/fitFigure";
import { Search } from "lucide-react";
import { useMemo, useState } from "react";
import { bangkokToday, initials, INVOICE_TABS, invoiceState, matchesInvoice, onTab, tabCounts, type InvoiceState, type InvoiceTab } from "../../lib/invoiceStatus";
import { useI18n } from "../../lib/i18n";
import { docNumber } from "../../lib/labels";
import { maskedBaht, REVEAL_AMOUNTS, useSessionFlag } from "../../lib/mobileHome";
import { useAuthSession } from "../AuthGate";
import type { BranchNode } from "../OrganizationBranches";
import "./mobile-finance.css";

type Row = Record<string, unknown>;

const TAB_LABEL: Record<InvoiceTab, string> = { all: "ทั้งหมด", open: "ค้างรับ", overdue: "เกินกำหนด", draft: "ร่าง", paid: "ชำระแล้ว" };
const STATE_LABEL: Record<InvoiceState, string> = { open: "ค้างรับ", overdue: "เกินกำหนด", draft: "ร่าง", paid: "ชำระแล้ว", void: "ยกเลิก" };

function branchNames(nodes: BranchNode[], out = new Map<string, string>()) {
  for (const n of nodes) {
    out.set(n.id, n.name);
    branchNames(n.children, out);
  }
  return out;
}

export function MobileInvoiceList({ invoices, onOpen, identities }: {
  invoices: Row[]; onOpen: (row: Row) => void; identities?: { key: string; selectable: boolean }[];
}) {
  const { branches } = useAuthSession();
  const { locale } = useI18n();
  const [revealed] = useSessionFlag(REVEAL_AMOUNTS);
  const [tab, setTab] = useState<InvoiceTab>("all");
  const [query, setQuery] = useState("");
  const overview = !branches?.selectedId;
  const names = useMemo(() => branchNames(branches?.roots ?? []), [branches?.roots]);
  const rows = useMemo(() => {
    const today = bangkokToday();
    return invoices.map((row, index) => ({ row, index, state: invoiceState(row, today) }));
  }, [invoices]);
  const searched = rows.filter(({ row }) => matchesInvoice(row, query));
  const counts = tabCounts(searched.map((r) => r.state));
  const shown = searched.filter(({ state }) => onTab(tab, state));

  return (
    <div className="cl-minv" data-testid="mobile-invoices">
      <label className="cl-minv-search">
        <Search size={16} aria-hidden="true" />
        <input
          type="search"
          className="cl-input"
          placeholder="ค้นหาเลขที่ ลูกค้า หรือยอดเงิน"
          aria-label="ค้นหาใบแจ้งหนี้"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
      </label>
      <div className="cl-minv-tabs" role="tablist" aria-label="สถานะใบแจ้งหนี้">
        {INVOICE_TABS.map((key) => (
          <button
            key={key}
            type="button"
            role="tab"
            aria-selected={tab === key}
            data-testid={`invoice-tab-${key}`}
            className="cl-minv-tab"
            onClick={() => setTab(key)}
          >
            {TAB_LABEL[key]} <span className="cl-minv-count" data-testid={`invoice-count-${key}`}>{counts[key]}</span>
          </button>
        ))}
      </div>
      {shown.length === 0 ? <p className="cl-page-sub" role="status">{locale === "th" ? "ไม่พบใบแจ้งหนี้" : "No invoices found."}</p> : null}
      <ul className="cl-minv-list">
        {shown.map(({ row, index, state }) => {
          const { key, selectable } = identities?.[index] ?? { key: String(row.id), selectable: true };
          const site = String(row.operating_site_code ?? row.branch_code ?? "");
          const customer = String(row.client_name ?? "");
          const rawSatang = Number(row.net_satang ?? row.total_satang ?? row.outstanding_satang ?? 0);
          const satang = Number.isFinite(rawSatang) ? Math.round(rawSatang) : 0;
          return (
            <li key={key}>
              <button type="button" className="cl-minv-row" data-testid="invoice-row" data-state={state}
                disabled={!selectable} onClick={selectable ? () => onOpen(row) : undefined}>
                <span className="cl-minv-avatar" aria-hidden="true">{initials(customer)}</span>
                <span className="cl-minv-main">
                  <span className="cl-minv-no tabular-nums">
                    {/* The whole number shows; it wraps after a hyphen, and inside a part only if that part alone is wider than the line. */}
                    {docNumber(row.doc_no, locale).split("-").flatMap((part, i, all) => (i < all.length - 1 ? [`${part}-`, <wbr key={i} />] : [part]))}
                  </span>
                  <span className="cl-minv-sub">
                    {customer}
                    {overview && site ? <span data-testid="invoice-branch"> · {names.get(site) ?? site}</span> : null}
                  </span>
                </span>
                <span className="cl-minv-end">
                  <span ref={fitFigure} className="cl-minv-amount" aria-label={revealed ? undefined : "ยอดเงินถูกซ่อน"}>{maskedBaht(satang, revealed)}</span>
                  <span className={`cl-minv-pill is-${state}`}>{STATE_LABEL[state]}</span>
                </span>
              </button>
            </li>
          );
        })}
      </ul>
    </div>
  );
}
