import { fitFigure } from "../lib/fitFigure";
import { useQuery } from "@tanstack/react-query";
import { Building2, ChevronDown, Eye, EyeOff, MapPin, X } from "lucide-react";
import { useState } from "react";
import { fetchJSON } from "../lib/api";
import { useI18n } from "../lib/i18n";
import { maskedBaht, pickedBranchKey, REVEAL_AMOUNTS, setSessionFlag, useSessionFlag } from "../lib/mobileHome";
import type { BranchView } from "./OrganizationBranches";
import { ShellPortal } from "./Portal";

interface BranchReceivables {
  site_code: string;
  open_count: number;
  open_satang: number;
  overdue_count: number;
  overdue_satang: number;
}

/** Eye toggle shows or hides every amount on the phone screens for this app session. */
export function AmountEyeToggle() {
  const th = useI18n().locale === "th";
  const [revealed, setRevealed] = useSessionFlag(REVEAL_AMOUNTS);
  return (
    <button
      type="button"
      className="cl-exec-icon-btn"
      aria-pressed={revealed}
      aria-label={revealed ? (th ? "ซ่อนยอดเงิน" : "Hide amounts") : (th ? "แสดงยอดเงิน" : "Show amounts")}
      data-testid="amount-eye-toggle"
      onClick={() => setRevealed(!revealed)}
    >
      {revealed ? <EyeOff size={18} aria-hidden /> : <Eye size={18} aria-hidden />}
    </button>
  );
}

export function branchLabel(view: BranchView, fallback = "ภาพรวมทุกสาขา"): string {
  return view.sites?.find((s) => s.selectable && s.code === view.selectedId)?.name ?? fallback;
}

export function BranchChip({ view, onOpen }: { view: BranchView; onOpen?: () => void }) {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const label = branchLabel(view, t("allGrantedBranches"));
  const action = th ? "เลือกสาขา" : "Switch branch";
  const content = (
    <>
      <MapPin size={14} aria-hidden />
      <span className="cl-branch-chip-label">
        <small>{onOpen ? action : (th ? "สาขา" : "Branch")}</small>
        <span>{label}</span>
      </span>
    </>
  );
  if (!onOpen) return <span className="cl-branch-chip" data-testid="branch-chip" title={label}>{content}</span>;
  return (
    <button type="button" className="cl-branch-chip" data-testid="branch-chip" aria-haspopup="dialog"
      aria-label={`${action} · ${label}`} title={`${action} · ${label}`} disabled={view.switching} onClick={onOpen}>
      {content}
      <ChevronDown size={14} aria-hidden />
    </button>
  );
}

/**
 * Screen 1. Forced after sign-in until the member picks (or remembers) a branch;
 * otherwise a dismissible sheet from the chip. The server decides what each choice shows.
 */
export function MobileBranchPicker({
  view,
  orgName,
  sessionId,
  canSeeAll,
  canSeeFinance,
  forced,
  onClose,
}: {
  view: BranchView;
  orgName: string;
  sessionId: string;
  canSeeAll: boolean;
  canSeeFinance: boolean;
  forced: boolean;
  onClose: () => void;
}) {
  const th = useI18n().locale === "th";
  const [revealed] = useSessionFlag(REVEAL_AMOUNTS);
  const [remember, setRemember] = useState(view.remembered === true);
  const sites = (view.sites ?? []).filter((s) => s.selectable);

  // Opening this picker on another device must not clear the current site.
  const summary = useQuery({
    queryKey: ["finance", "receivables", "branches", sessionId, view.selectedId],
    queryFn: () => fetchJSON<{ branches: BranchReceivables[] }>("/api/v2/finance/receivables/branches"),
    enabled: canSeeFinance,
    retry: false,
  });
  const rows = summary.isSuccess && !summary.isFetching && !view.switching ? summary.data.branches ?? [] : [];
  const byCode = new Map(rows.map(b => [b.site_code, b]));
  const unique = byCode.size === rows.length;
  // The server scopes results to the selected site. Unassigned balances count in the overview too.
  const overview = !view.selectedId && unique && sites.length > 0 && sites.every(s => byCode.has(s.code)) ? rows : [];

  const pick = (code: string | null) => {
    setSessionFlag(pickedBranchKey(sessionId), true);
    if (code !== view.selectedId || remember !== (view.remembered === true)) view.select(code, remember);
    onClose();
  };

  const figures = (rows: (BranchReceivables | undefined)[]) => {
    if (!canSeeFinance || !unique || !rows.length || !rows.every((r): r is BranchReceivables => !!r)) return null;
    const open = rows.reduce((n, r) => n + r.open_count, 0);
    const overdue = rows.reduce((n, r) => n + r.overdue_count, 0);
    const satang = rows.reduce((n, r) => n + r.open_satang, 0);
    if (![open, overdue, satang].every(n => Number.isSafeInteger(n) && n >= 0)) return null;
    return (
      <span className="cl-bp-figures">
        <span>
          {th ? `ค้าง ${open} ใบ` : `${open} open`}{overdue > 0 ? (th ? ` · เกินกำหนด ${overdue} ใบ` : ` · ${overdue} overdue`) : ""}
        </span>
        <strong ref={fitFigure} data-testid="branch-card-amount">{maskedBaht(satang, revealed)}</strong>
      </span>
    );
  };

  const card = (code: string | null, title: string, sub: string | undefined, address: string | undefined, rows: (BranchReceivables | undefined)[]) => (
    <li key={code ?? "all"}>
      <button
        type="button"
        className="cl-bp-card"
        disabled={view.switching}
        aria-current={code === view.selectedId || undefined}
        data-testid={`branch-card-${code ?? "all"}`}
        onClick={() => pick(code)}
      >
        <span className="cl-bp-card-head">
          {sub ? <small>{sub}</small> : null}
          <strong>{title}</strong>
          {address ? <span className="cl-bp-address">{address}</span> : null}
        </span>
        {figures(rows)}
      </button>
    </li>
  );

  return (
    <ShellPortal>
    <div className="cl-bp-backdrop" role="presentation" onClick={forced ? undefined : onClose}>
      <div
        className="cl-bp-sheet"
        role="dialog"
        aria-modal="true"
        aria-labelledby="branch-picker-title"
        data-testid="branch-picker"
        onClick={(e) => e.stopPropagation()}
      >
        <span className="cl-sheet-handle" aria-hidden="true" />
        <header className="cl-bp-head">
          <span className="cl-bp-org">
            <Building2 size={16} aria-hidden /> {orgName}
          </span>
          {canSeeFinance ? <AmountEyeToggle /> : null}
          {forced ? null : (
            <button type="button" className="cl-exec-icon-btn" aria-label={th ? "ปิด" : "Close"} onClick={onClose}>
              <X size={18} aria-hidden />
            </button>
          )}
        </header>
        <h2 id="branch-picker-title">{th ? "เลือกสาขาที่จะทำงาน" : "Choose a branch"}</h2>
        <p className="cl-page-sub">{th ? "ข้อมูลในแอปจะแสดงตามสาขาที่เลือก" : "The app shows data for the selected branch."}</p>
        <label className="cl-bp-remember">
          <input type="checkbox" checked={remember} data-testid="branch-remember" onChange={(e) => setRemember(e.target.checked)} />
          <span>{th ? "จำสาขาที่เลือก ครั้งหน้าเข้าตรงได้เลย" : "Remember this choice next time"}</span>
        </label>
        <p className="cl-bp-count">{sites.length} {th ? "สาขา" : sites.length === 1 ? "branch" : "branches"}</p>
        <ul className="cl-bp-list">
          {canSeeAll ? card(null, th ? "ภาพรวมทุกสาขา" : "All branches", undefined, undefined, overview) : null}
          {sites.map((s) => card(s.code, s.name, `${th ? "รหัสสาขา" : "Branch code"} ${s.code}`, s.address, [byCode.get(s.code)]))}
        </ul>
        {view.error ? <p role="alert">{view.error}</p> : null}
      </div>
    </div>
    </ShellPortal>
  );
}
