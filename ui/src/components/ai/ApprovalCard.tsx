import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Check, History, X } from "lucide-react";
import { useEffect, useState } from "react";
import { buildAccess, type Access, type AccessSession } from "../../lib/access";
import { decideAiApproval, ErpAuthError, ErpNotFoundError, fetchAiApprovals, type AiApprovalItem } from "../../lib/erpSuiteApi";
import { useI18n, type Locale } from "../../lib/i18n";
import { formatDateValue, valueLabel } from "../../lib/labels";
import { formatSatangTHB } from "../../lib/money";
import { reminderKeys } from "../../lib/reminders";
import { useAccess, useAuthSession, type SessionInfo } from "../AuthGate";
import { useToast } from "../ToastProvider";

const NON_EXPENSE_APPROVAL_ACTIONS = new Set([
  "draft_journal_entry",
  "create_cmms_work_order",
  "create_helpdesk_ticket",
  "flag_lot_recall",
]);

const UUID_RX = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const SPACE_STAMP_RX = /^(\d{4}-\d{2}-\d{2}) (\d{2}:\d{2})$/;
const TECH_RATIONALE_RX = /\s*(?:ต้องผ่าน\s*Maker-Checker|CaMeL[^.;]*|;\s*CaMeL.*$|\(propose_erp_action\))/gi;
const THAI_CHAR_RX = /[\u0E00-\u0E7F]/;

/** Mirrors obserpd decideApprovalHTTP + decideApproval (cmd/obserpd/ai_tools.go). */
export function canDecideApproval(
  apr: Pick<AiApprovalItem, "status" | "action_type" | "proposed_by">,
  session: Partial<SessionInfo> | null | undefined,
  access: Pick<Access, "can"> = buildAccess(session),
): boolean {
  if (
    apr.status !== "PENDING_APPROVAL" ||
    !session ||
    session.authenticated === false ||
    session.needs_mfa ||
    !session.user_id ||
    session.role === "internal_audit" ||
    session.roles?.includes("internal_audit")
  ) {
    return false;
  }
  if (apr.action_type === "create_expense_claim") {
    return apr.proposed_by === session.user_id && access.can("expenses", "create");
  }
  if (apr.action_type === "create_reminder") {
    return apr.proposed_by === session.user_id;
  }
  if (!NON_EXPENSE_APPROVAL_ACTIONS.has(apr.action_type)) {
    return false;
  }
  return session.role
    ? session.role === "owner" || session.role === "admin"
    : Boolean(session.roles?.some((r) => r === "owner" || r === "admin"));
}

/** Uses the app's existing Access contract to gate technical CaMeL/tool details to admin or technology_ops. */
export function canSeeTechnicalApprovalDetails(
  access: Pick<Access, "full" | "legacy" | "can">,
  session?: AccessSession | null,
): boolean {
  return (
    access.full ||
    (!access.legacy
      ? access.can("@platform")
      : Boolean(session?.role === "technology_ops" || session?.roles?.includes("technology_ops")))
  );
}

function formatStamp(raw: string, locale: Locale): string {
  const trimmed = raw.trim();
  if (!trimmed) return "";
  const iso = SPACE_STAMP_RX.test(trimmed) ? trimmed.replace(" ", "T") + ":00+07:00" : trimmed;
  return formatDateValue(iso, locale);
}

function cleanRationale(raw: string): string {
  return raw.replace(TECH_RATIONALE_RX, "").trim();
}

function requesterPhrase(
  apr: Pick<AiApprovalItem, "proposed_by" | "proposed_by_label">,
  viewerUserId?: string,
): { own: boolean; th: string; en: string } {
  if (viewerUserId && apr.proposed_by === viewerUserId) {
    return { own: true, th: "ของคุณ", en: "for you" };
  }
  const label = apr.proposed_by_label?.trim();
  if (label && !UUID_RX.test(label)) {
    return { own: false, th: `ตามคำขอของ ${label}`, en: `for ${label}` };
  }
  return { own: false, th: "ตามคำขอของพนักงาน", en: "for staff" };
}

function journalAmountSatang(payload: Record<string, unknown>): number {
  if (Array.isArray(payload.lines)) {
    let total = 0;
    for (const line of payload.lines) {
      if (line && typeof line === "object" && typeof (line as Record<string, unknown>).debit_satang === "number") {
        total += (line as Record<string, unknown>).debit_satang as number;
      }
    }
    if (total > 0) return total;
  }
  return typeof payload.amount_satang === "number" ? payload.amount_satang : 0;
}

/** Formats a plain ward-clerk-readable sentence describing what will be done, for whom, and the amount or subject. */
export function formatApprovalSentence(
  apr: Pick<AiApprovalItem, "action_type" | "proposed_by" | "proposed_by_label" | "rationale" | "payload">,
  locale: Locale,
  viewerUserId?: string,
): string {
  const th = locale === "th";
  const p = apr.payload ?? {};
  const who = requesterPhrase(apr, viewerUserId);
  const rationale = cleanRationale(apr.rationale);

  switch (apr.action_type) {
    case "create_expense_claim": {
      const category = String(p.category ?? "").trim() || (th ? "ค่าใช้จ่ายทั่วไป" : "general expense");
      const amount = typeof p.amount_satang === "number" && p.amount_satang > 0 ? formatSatangTHB(p.amount_satang) : "";
      const date = p.date ? formatStamp(String(p.date), locale) : "";
      return th
        ? `ขอเบิกค่าใช้จ่าย${who.th} หมวด${category}${amount ? ` จำนวน ${amount}` : ""}${date ? ` (วันที่ ${date})` : ""}`
        : `Expense claim ${who.en}: ${category}${amount ? ` for ${amount}` : ""}${date ? ` (${date})` : ""}`;
    }
    case "create_helpdesk_ticket": {
      const subject = String(p.summary ?? "").trim() || rationale || (th ? "แจ้งปัญหาทั่วไป" : "general issue");
      const location = String(p.location ?? "").trim();
      return th
        ? `เปิดใบแจ้งปัญหา${who.th} เรื่อง “${subject}”${location ? ` (${location})` : ""}`
        : `Open helpdesk ticket ${who.en}: “${subject}”${location ? ` (${location})` : ""}`;
    }
    case "create_cmms_work_order": {
      const equip = String(p.equipment_code ?? p.asset_tag ?? "").trim();
      const subject = String(p.summary ?? "").trim() || equip || rationale || (th ? "งานซ่อมบำรุง" : "maintenance");
      return th
        ? `เปิดใบงานซ่อมบำรุง${who.th} เรื่อง “${subject}”${equip && subject !== equip ? ` (${equip})` : ""}`
        : `Open maintenance work order ${who.en}: “${subject}”${equip && subject !== equip ? ` (${equip})` : ""}`;
    }
    case "draft_journal_entry": {
      const memo = String(p.memo ?? "").trim() || rationale || (th ? "รายการบัญชีทั่วไป" : "journal entry");
      const satang = journalAmountSatang(p);
      const amount = satang > 0 ? formatSatangTHB(satang) : "";
      const dateRaw = p.date ?? p.posting_date;
      const date = dateRaw ? formatStamp(String(dateRaw), locale) : "";
      return th
        ? `บันทึกร่างรายการบัญชี${who.th} เรื่อง “${memo}”${amount ? ` จำนวน ${amount}` : ""}${date ? ` (วันที่ ${date})` : ""}`
        : `Draft journal entry ${who.en}: “${memo}”${amount ? ` for ${amount}` : ""}${date ? ` (${date})` : ""}`;
    }
    case "flag_lot_recall": {
      const lot = String(p.lot_no ?? "").trim() || (th ? "ล็อตที่ระบุ" : "specified lot");
      const qty = typeof p.quarantine_qty === "number" && p.quarantine_qty > 0 ? p.quarantine_qty : null;
      return th
        ? `กักกันและตรวจสอบสินค้า${who.th} ล็อต ${lot}${qty ? ` จำนวน ${qty} หน่วย` : ""}`
        : `Quarantine stock ${who.en}: lot ${lot}${qty ? ` (${qty} units)` : ""}`;
    }
    case "create_reminder": {
      const text = String(p.text ?? "").trim() || rationale;
      const when = p.remind_at ? formatStamp(String(p.remind_at), locale) : "";
      return th
        ? `ตั้งเตือนความจำ${who.own ? "ให้คุณ" : who.th}${when ? ` เวลา ${when}` : ""} เรื่อง “${text}”`
        : `Set reminder ${who.en}${when ? ` at ${when}` : ""}: “${text}”`;
    }
    default:
      return th
        ? `คำขอดำเนินการ${who.th}: ${rationale}`
        : `Requested action ${who.en}: ${rationale}`;
  }
}

export interface ApprovalCardProps {
  id: string;
  /** Plain confirmation sentence; computed from `item` when omitted. */
  summary?: string;
  status?: AiApprovalItem["status"];
  createdAt?: string;
  decidedAt?: string;
  decisionNote?: string;
  recordRef?: string;
  item?: AiApprovalItem;
  viewerUserId?: string;
  canDecide?: boolean;
  /** The viewer drafted this journal, so someone else must approve it (authorizeJournalApproval). They may still reject it. */
  needsOtherApprover?: boolean;
  busy?: boolean;
  approveLabel?: string;
  rejectLabel?: string;
  showTechnical?: boolean;
  onApprove?: () => void;
  onReject?: () => void;
}

export function ApprovalCard({
  id,
  summary,
  status,
  createdAt,
  decidedAt,
  decisionNote,
  recordRef,
  item,
  viewerUserId,
  canDecide = false,
  needsOtherApprover = false,
  busy = false,
  approveLabel,
  rejectLabel,
  showTechnical = false,
  onApprove,
  onReject,
}: ApprovalCardProps) {
  const { locale } = useI18n();
  const th = locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);

  const effectiveStatus = status ?? item?.status ?? "PENDING_APPROVAL";
  const effectiveCreatedAt = createdAt ?? item?.created_at ?? "";
  const effectiveDecidedAt = decidedAt ?? item?.decided_at;
  const effectiveNote = (decisionNote ?? item?.decision_reason ?? "").trim();
  const effectiveRecordRef = (recordRef ?? item?.executed_record_ref ?? "").trim();
  const sentence = item?.source_unavailable
    ? tx("เปิดหลักฐานไม่ได้ในสาขาหรือแชทนี้", "The receipt is unavailable in this branch or chat.")
    : summary ?? (item ? formatApprovalSentence(item, locale, viewerUserId) : "");
  const showNote = Boolean(effectiveNote && (showTechnical || !th || THAI_CHAR_RX.test(effectiveNote)));

  return (
    <article
      className="min-w-0 [overflow-wrap:anywhere] rounded-lg border border-[var(--border)] bg-[var(--stage)] p-3 text-xs space-y-2"
      data-testid={`approval-card-${id}`}
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="cl-badge" data-testid={`approval-status-${id}`}>
          {valueLabel(effectiveStatus, locale)}
        </span>
        {effectiveCreatedAt ? (
          <span className="tabular-nums text-[var(--muted-ink)]">{formatStamp(effectiveCreatedAt, locale)}</span>
        ) : null}
      </div>

      <p className="m-0 text-sm">{sentence}</p>
      {item?.write_off_satang ? (
        <p className="m-0 text-sm font-semibold">
          {tx(`ตัดลูกหนี้ค่ารักษา ${formatSatangTHB(item.write_off_satang)} โดยไม่มีเงินเข้า`, `Writes off ${formatSatangTHB(item.write_off_satang)} of patient receivables with no money received`)}
        </p>
      ) : null}

      {effectiveStatus === "PENDING_APPROVAL" && canDecide && onApprove && onReject ? (
        <div className="cl-row flex-wrap">
          {item?.source_unavailable ? null : needsOtherApprover ? (
            <span className="text-[var(--muted-ink)]">
              {tx("คุณเป็นผู้ร่างรายการนี้ ต้องให้เจ้าของหรือผู้ดูแลคนอื่นอนุมัติ", "You drafted this entry, so another owner or admin must approve it")}
            </span>
          ) : (
            <button
              type="button"
              className="cl-btn min-h-11 cl-btn-primary text-xs"
              disabled={busy}
              data-testid={`approve-action-${id}`}
              onClick={onApprove}
            >
              <Check size={13} aria-hidden />
              {approveLabel ?? tx("อนุมัติ", "Approve")}
            </button>
          )}
          <button
            type="button"
            className="cl-btn min-h-11 text-xs"
            disabled={busy}
            data-testid={`reject-action-${id}`}
            onClick={onReject}
          >
            <X size={13} aria-hidden />
            {rejectLabel ?? tx("ปฏิเสธ", "Reject")}
          </button>
        </div>
      ) : effectiveStatus === "PENDING_APPROVAL" ? (
        <div className="text-[var(--muted-ink)]">
          {tx("รอผู้ดูแลตรวจสอบและอนุมัติ", "Waiting for administrator approval")}
        </div>
      ) : (
        <div className="text-[var(--muted-ink)] space-y-0.5">
          <div>
            {valueLabel(effectiveStatus, locale)}
            {effectiveDecidedAt ? ` · ${formatStamp(effectiveDecidedAt, locale)}` : ""}
            {showNote ? ` · ${effectiveNote}` : ""}
          </div>
          {effectiveRecordRef ? (
            <p className="m-0">
              {tx("เลขที่รายการ", "Saved record")} {effectiveRecordRef}
            </p>
          ) : null}
        </div>
      )}

      {showTechnical && item ? (
        <details className="text-xs text-[var(--muted-ink)] space-y-1.5" data-testid={`approval-tech-${id}`}>
          <summary className="cursor-pointer">{tx("รายละเอียดทางเทคนิค", "Technical details")}</summary>
          <div className="mt-1.5 space-y-1.5">
            <div className="flex flex-wrap items-center gap-1.5">
              <strong className="font-mono">{item.action_type}</strong>
              {item.camel_tainted ? (
                <span className="cl-badge" style={{ borderColor: "var(--warn)" }}>
                  <AlertTriangle size={11} aria-hidden /> CaMeL Taint ({item.taint_source ?? "external"})
                </span>
              ) : (
                <span className="cl-badge">CaMeL Clean</span>
              )}
            </div>
            <div className="rounded border border-[var(--border)] bg-[var(--card)] p-2 font-mono text-xs break-all">
              {JSON.stringify(item.payload)}
            </div>
          </div>
        </details>
      ) : null}
    </article>
  );
}

/** Shows waiting AI proposals immediately; decided proposals sit behind a single History toggle. */
export function AiApprovalQueue({ card = false, onlyId, onDecided }: { card?: boolean; onlyId?: string; onDecided?: () => void }) {
  const { locale } = useI18n();
  const tx = (thai: string, english: string) => (locale === "th" ? thai : english);
  const { ready, session } = useAuthSession();
  const access = useAccess();
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const [historyOpen, setHistoryOpen] = useState(false);

  const approvalsQuery = useQuery({
    queryKey: ["ai-harness", "approvals"],
    queryFn: fetchAiApprovals,
    enabled: ready,
    staleTime: 10_000,
    retry: false,
  });

  useEffect(() => {
    if (approvalsQuery.error) console.warn("[ai-approvals]", approvalsQuery.error);
  }, [approvalsQuery.error]);

  const decideMutation = useMutation({
    mutationFn: ({ id, decision }: { id: string; decision: "approve" | "reject" }) => decideAiApproval(id, decision),
    // The session can change while the decision is in flight.
    onMutate: () => ({ maker: session?.user_id, keys: reminderKeys(session) }),
    onError: (err) => {
      if (err instanceof ErpAuthError || err instanceof ErpNotFoundError) {
        void queryClient.resetQueries({queryKey: ["ai-harness", "approvals"], exact: true});
      }
      if (err instanceof ErpNotFoundError) {
        pushToast(tx("เปิดข้อมูลต้นทางไม่ได้ กรุณาตรวจสอบรายการอีกครั้ง", "Source unavailable. Check the list again."), "error");
        return;
      }
      pushToast(err instanceof ErpAuthError
        ? tx("คุณไม่มีสิทธิ์อนุมัติรายการนี้ หรือยอดเกินวงเงินอนุมัติของคุณ ต้องให้เจ้าของหรือผู้ดูแลที่มีวงเงินพออนุมัติ", "You may not decide this entry, or it is over your approval limit. Ask an owner, or an admin whose limit covers it.")
        : tx("บันทึกการอนุมัติไม่สำเร็จ ลองกดอีกครั้ง ถ้ายังไม่ได้ให้แจ้งผู้ดูแลระบบ", "Could not record the decision. Try again; if it keeps failing, tell your administrator."), "error");
    },
    onSuccess: (res, { id, decision }, { maker, keys }) => {
      pushToast(
        res.data.status === "APPROVED" ? tx("อนุมัติรายการแล้ว", "Approved") : tx("ไม่อนุมัติรายการ", "Rejected"),
        "success",
      );
      onDecided?.();
      void queryClient.invalidateQueries({ queryKey: ["ai-harness", "approvals"] });
      void queryClient.invalidateQueries({ queryKey: ["ai-harness", "status"] });
      if (
        decision === "approve" && res.data.status === "APPROVED" && res.data.action_type === "create_reminder" &&
        res.data.id === id && res.data.proposed_by === maker
      ) {
        void queryClient.invalidateQueries({ queryKey: keys.list, exact: true });
        void queryClient.invalidateQueries({ queryKey: keys.hub, exact: true });
      }
    },
  });

  const approvals = (approvalsQuery.isSuccess ? approvalsQuery.data.data.items : []).filter(a => !onlyId || a.id === onlyId);
  const waiting = approvals.filter((a) => a.status === "PENDING_APPROVAL");
  const history = approvals.filter((a) => a.status !== "PENDING_APPROVAL");
  const showTechnical = canSeeTechnicalApprovalDetails(access, session);

  return (
    <div className={card ? "cl-card p-3 space-y-2" : "space-y-2"} data-testid="harness-pane-approvals">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <strong className="text-xs text-[var(--muted-ink)]">
          {tx("ร่างจาก AI รออนุมัติ", "AI drafts waiting for approval")}
        </strong>
        {history.length > 0 ? (
          <button
            type="button"
            className="cl-btn min-h-11 text-xs"
            aria-expanded={historyOpen}
            data-testid="approval-history-toggle"
            onClick={() => setHistoryOpen((open) => !open)}
          >
            <History size={12} aria-hidden />
            {historyOpen ? tx("ซ่อนประวัติ", "Hide history") : tx(`ประวัติ (${history.length})`, `History (${history.length})`)}
          </button>
        ) : null}
      </div>

      {approvalsQuery.isError ? (
        <div className="flex flex-wrap items-center gap-2">
          <p className="m-0 text-xs" role="alert" data-testid="approval-queue-error">
            {tx("โหลดรายการรออนุมัติไม่ได้ กดลองใหม่ ถ้ายังไม่ได้ให้แจ้งผู้ดูแลระบบ", "Could not load the approval queue. Try again; if it keeps failing, tell your administrator.")}
          </p>
          <button
            type="button"
            className="cl-btn min-h-11 text-xs"
            disabled={approvalsQuery.isFetching}
            onClick={() => void approvalsQuery.refetch()}
            data-testid="approval-queue-retry"
          >
            {tx("ลองใหม่", "Try again")}
          </button>
        </div>
      ) : approvalsQuery.isPending ? (
        <p className="m-0 text-xs text-[var(--muted-ink)]">{tx("กำลังโหลด…", "Loading…")}</p>
      ) : waiting.length === 0 ? (
        <p className="m-0 text-xs text-[var(--muted-ink)]" data-testid="approval-empty-waiting">
          {tx("ไม่มีรายการรออนุมัติในขณะนี้", "Nothing waiting for approval")}
        </p>
      ) : (
        <div className="space-y-2">
          {waiting.map((apr) => (
            <ApprovalCard
              key={apr.id}
              id={apr.id}
              item={apr}
              viewerUserId={session?.user_id}
              canDecide={canDecideApproval(apr, session, access)}
              needsOtherApprover={apr.action_type === "draft_journal_entry" && apr.proposed_by === session?.user_id}
              busy={decideMutation.isPending}
              approveLabel={apr.action_type === "create_reminder" ? tx("ยืนยัน", "Confirm") : undefined}
              rejectLabel={apr.action_type === "create_reminder" ? tx("ไม่ตั้ง", "Don't set") : undefined}
              showTechnical={showTechnical}
              onApprove={() => decideMutation.mutate({ id: apr.id, decision: "approve" })}
              onReject={() => decideMutation.mutate({ id: apr.id, decision: "reject" })}
            />
          ))}
        </div>
      )}

      {historyOpen && history.length > 0 ? (
        <div className="space-y-2 border-t border-[var(--border)] pt-2" data-testid="approval-history-list">
          {history.map((apr) => (
            <ApprovalCard
              key={apr.id}
              id={apr.id}
              item={apr}
              viewerUserId={session?.user_id}
              showTechnical={showTechnical}
            />
          ))}
        </div>
      ) : null}
    </div>
  );
}
