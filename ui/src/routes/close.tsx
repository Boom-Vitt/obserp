import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ChevronDown } from "lucide-react";
import { Suspense, lazy, useState } from "react";
import { useAccess, useAuthSession } from "../components/AuthGate";
import { ERP_HUB_DEEP_LINKS } from "../lib/access";
import { fetchJSON, HttpError } from "../lib/api";
import { useI18n } from "../lib/i18n";
import "../components/finance/mobile-finance.css";

interface CloseView {
  period: string;
  period_end: string;
  ended: boolean;
  lock_date: string;
  status: "open" | "in_review" | "closed";
  steps: { key: string; done: boolean; count?: number }[];
  review: { cycle: number; note?: string };
  can_submit: boolean;
  can_approve: boolean;
}

const accounting = ERP_HUB_DEEP_LINKS.find(link => link.id === "suite-accounting");
const endpoint = "/api/v2/erp/accounting/close";
const approvalRequirements = [
  "ก่อนอนุมัติ ต้องผ่านสี่ขั้นแรกครบและล็อกบัญชีถึงวันสิ้นงวดก่อนหน้าแล้ว",
  "Approval requires the first four checks to pass and the previous period to be locked.",
] as const;

function errorText(error: unknown, tx: (th: string, en: string) => string) {
  const { status, code } = error instanceof HttpError ? error : {};
  if (status === 403) return tx("ไม่มีสิทธิ์ หรือผู้ส่งตรวจอนุมัติงานของตนเองไม่ได้", "Access denied or you cannot approve your own submission.");
  if (status === 422) {
    if (code === "close_blocked") return tx(...approvalRequirements);
    if (code === "period_not_ended") return tx("งวดนี้ยังไม่สิ้นสุด โปรดรอให้สิ้นเดือนก่อน", "This period has not ended yet. Wait until month-end.");
    return tx("ดำเนินการไม่สำเร็จ โปรดตรวจสอบสถานะงวด", "Could not complete this action. Check the period status.");
  }
  if (status === 409) return tx("สถานะงวดเปลี่ยนไปแล้ว โปรดโหลดใหม่", "The period status changed. Reload the page.");
  if (status === 400) return tx("โปรดระบุเหตุผลที่ส่งกลับ (ไม่เกิน 200 ตัวอักษร)", "Give a reason for returning the review (up to 200 characters).");
  return tx("บันทึกไม่สำเร็จ", "Could not save changes.");
}

function monthName(period: string, locale: string) {
  const [y, m] = period.split("-").map(Number);
  return y && m ? new Intl.DateTimeFormat(locale, { month: "long", year: "numeric", timeZone: "UTC" }).format(Date.UTC(y, m - 1, 1)) : period;
}

const LedgerClosing = lazy(()=>import("../components/finance/LedgerClosing"));

export default function ClosePage() {
  const {ready,session}=useAuthSession();
  const access=useAccess();
  const {locale}=useI18n();
  const th=locale==="th";
  const [gl,setGL]=useState(()=>typeof window!=="undefined" && new URLSearchParams(window.location?.search).get("book")==="gl");
  const granted=ready && session?.authenticated && session.org_id && session.user_id && access.canPath("/close") && access.can("finance");
  const scope=JSON.stringify([session?.org_id,session?.user_id,session?.session_id,session?.aal,session?.role,session?.roles,
    session?.permissions,session?.operating_site,session?.allowed_sites,session?.allowed_departments]);
  if(gl && !granted)return <p role="alert">{th?"รอตรวจสอบสิทธิ์ดูงบองค์กร":"Company ledger access is required."}</p>;
  return <>
    {granted && <nav className="cl-row" aria-label={th?"เลือกสมุดบัญชี":"Choose book"}>
      <button type="button" className="cl-btn" aria-pressed={!gl} onClick={()=>setGL(false)}>{th?"รายการตรวจสมุดปฏิบัติการ":"Operational checks"}</button>
      <button type="button" className="cl-btn" aria-pressed={gl} data-testid="open-company-ledger" onClick={()=>setGL(true)}>{th?"ปิดงบบัญชีองค์กร":"Company close"}</button>
    </nav>}
    {gl && session?.org_id ? <Suspense fallback={<p role="status">…</p>}><LedgerClosing key={scope} org={session.org_id} manage={session.role==="owner"&&access.canPath("/acl")}/></Suspense> :
      <OperationalClose key={scope}/>}
  </>;
}

function OperationalClose() {
  const { locale, routeTitle, t } = useI18n();
  const tx = (th: string, en: string) => locale === "th" ? th : en;
  const { ready } = useAuthSession();
  const access = useAccess();
  const [expanded, setExpanded] = useState<string | null>(null);
  const queryClient = useQueryClient();
  const [reason, setReason] = useState("");
  const view = useQuery({ queryKey: ["close"], queryFn: () => fetchJSON<CloseView>(endpoint) });
  const act = useMutation({
    mutationFn: ({ step, note }: { step: "submit" | "return" | "approve"; note?: string }) =>
      fetchJSON(`${endpoint}/${step}`, { method: "POST", body: JSON.stringify({ period: view.data?.period, note }) }),
    onSuccess: (_, { step }) => {
      if (step === "return") setReason("");
      void queryClient.invalidateQueries({ queryKey: ["close"] });
    },
  });

  if (view.isError || !view.data) return <section className="cl-close">
    <h1 className="cl-page-title" data-testid="page-title">{routeTitle("close")}</h1>
    {view.isError
      ? <p role="alert">{view.error instanceof HttpError && view.error.status === 403 ? tx("คุณไม่มีสิทธิ์ดูการปิดงบ", "You cannot view month-end close.") : t("loadFailed")}</p>
      : <p role="status">{tx("กำลังโหลด…", "Loading…")}</p>}
  </section>;

  const v = view.data;
  const done = v.steps.filter((s) => s.done).length;
  const status = { open: tx("เปิดอยู่", "Open"), in_review: tx("รอตรวจอนุมัติ", "In review"), closed: tx("ปิดงวดแล้ว", "Closed") };
  const review = {
    open: tx("ส่งตรวจได้หลังสิ้นงวด ผู้ส่งตรวจและผู้อนุมัติต้องเป็นคนละคน", "The period can be submitted for review after the month ends. The submitter cannot approve it."),
    in_review: tx("รอผู้อนุมัติที่ไม่ใช่ผู้ส่งตรวจพิจารณาอนุมัติหรือส่งกลับแก้", "Awaiting review. An approver other than the submitter can approve or return it."),
    closed: tx("ขั้นตรวจถือว่าเสร็จเมื่อสถานะงวดเป็นปิดงวดแล้ว", "This check is complete because the period status is closed."),
  };
  const checks: Record<string, [string, string]> = {
    documents: [tx("เอกสารค้างลงบัญชี", "Pending documents"),
      tx("ผ่านเมื่อไม่มีร่างเงินเดือนของงวดนี้ที่รออนุมัติ", "No payroll drafts for this month should be awaiting approval.")],
    adjustments: [tx("รายการปรับปรุง", "Adjustments"),
      tx("ผ่านเมื่อไม่มีสินทรัพย์ที่ค้างลงค่าเสื่อมราคาถึงวันสิ้นงวด", "No assets should have unposted depreciation due through month-end.")],
    trial_balance: [tx("งบทดลอง", "Trial balance"),
      tx("เปรียบเทียบยอดเดบิตและเครดิตสะสมถึงวันสิ้นงวด ทั้งสองยอดต้องเท่ากัน", "Total debits and credits through month-end must match.")],
    statements: [tx("งบการเงิน", "Financial statements"),
      tx("งบร่างพร้อมเมื่อผ่านสามขั้นแรกครบแล้ว", "Draft statements are ready when the first three checks pass.")],
    review: [tx("ตรวจ/อนุมัติ", "Review and approval"),
      v.status === "closed" ? review.closed : `${review[v.status]} ${tx(...approvalRequirements)}`],
    close: [tx("ปิดงวด", "Period lock"),
      tx("ผ่านเมื่อวันล็อกบัญชีตรงกับหรือเลยวันสิ้นงวด", "The lock date must be on or after month-end.")],
  };
  return (
    <section className="cl-close" aria-labelledby="title-close">
      <div className="cl-close-head">
        <div>
          <h1 id="title-close" className="cl-page-title" data-testid="page-title">{routeTitle("close")}</h1>
          <p className="cl-page-sub">{tx("งวด", "Period")} {monthName(v.period, locale)}{v.review.cycle > 1 ? ` · ${tx("รอบที่", "Cycle")} ${v.review.cycle}` : ""}</p>
        </div>
        <span className="cl-badge" data-testid="close-status" data-status={v.status}>{status[v.status]}</span>
      </div>
      <div>
        <p id="close-progress" className="cl-page-sub" data-testid="close-progress">{tx(`ผ่าน ${done} จาก ${v.steps.length} ขั้น`, `${done} of ${v.steps.length} steps complete`)}</p>
        <div className="cl-close-progress" role="progressbar" aria-labelledby="close-progress" aria-valuemin={0} aria-valuemax={v.steps.length} aria-valuenow={done}>
          <span style={{ width: `${(done / v.steps.length) * 100}%` }} />
        </div>
      </div>
      <p className="cl-close-note">{tx("งบร่าง ไม่ใช่งบตามกฎหมายจนกว่านักบัญชีรับรอง", "These statements remain drafts until certified by an accountant.")}</p>
      {v.status === "open" && v.review.note ? <p className="cl-card" data-testid="close-returned">{tx("ส่งกลับแก้", "Returned for changes")}: {v.review.note}</p> : null}
      <p className="cl-page-sub">{tx("เลือกแต่ละขั้นเพื่อดูเกณฑ์การตรวจ", "Select a step to see what it checks.")}</p>
      <div className="cl-close-layout">
        <ol className="cl-close-steps min-w-0">
          {v.steps.map((s, i) => {
            const [label, detail] = checks[s.key] ?? [s.key, tx("ไม่มีรายละเอียดเพิ่มเติม", "No further details.")];
            const isOpen = expanded === s.key;
            const pending = s.count == null || (s.done && s.count === 0) ? "" : tx(`ค้าง ${s.count} รายการ`, `${s.count} pending`);
            return (
              <li key={s.key} className={`cl-close-step${s.done ? " is-done" : ""}`} data-testid={`close-step-${s.key}`} data-done={s.done}>
                <div className="w-full min-w-0">
                  <button type="button" className="flex min-h-11 w-full cursor-pointer items-center gap-2 text-start"
                    aria-expanded={isOpen} aria-controls={`close-detail-${i}`} onClick={() => setExpanded(isOpen ? null : s.key)}>
                    <span className="mark" aria-hidden="true">{s.done ? "✓" : i + 1}</span>
                    <span className="label wrap-anywhere">{label}</span>
                    <span className="state">{s.done ? tx("เสร็จ", "Done") : pending || tx("ยังไม่เสร็จ", "Pending")}</span>
                    <ChevronDown size={16} aria-hidden="true" className={isOpen ? "rotate-180" : ""} />
                  </button>
                  <p className="cl-page-sub" id={`close-detail-${i}`} hidden={!isOpen}>{detail}{s.done && pending ? ` · ${pending}` : ""}</p>
                </div>
              </li>
            );
          })}
        </ol>
        <div className="cl-close-side">
          {ready && accounting && access.canPath(accounting.to) && access.canAny(accounting.modules) ? (
            <div className="grid gap-1">
              <p className="cl-page-sub">{tx("ดูรายการบัญชีและค่าเสื่อมราคาได้ที่", "For journal entries and depreciation, open")}</p>
              <Link className="cl-btn" to={accounting.to} search={{ tab: accounting.tab } as never}>{accounting[locale]}</Link>
            </div>
          ) : null}
          {act.isError ? <p role="alert" data-testid="close-error">{errorText(act.error, tx)}</p> : null}
          <div className="cl-close-actions">
            {v.can_submit && v.status === "open" && v.ended ? (
              <button type="button" className="cl-btn cl-btn-primary" data-testid="close-submit" disabled={act.isPending}
                onClick={() => act.mutate({ step: "submit" })}>{tx("ส่งตรวจ", "Submit for review")}</button>
            ) : null}
            {v.can_approve && v.status === "in_review" ? (
              <>
                <button type="button" className="cl-btn cl-btn-primary" data-testid="close-approve" disabled={act.isPending}
                  onClick={() => act.mutate({ step: "approve" })}>{tx("อนุมัติปิดงวด", "Approve and close period")}</button>
                <label className="cl-page-sub grid gap-1">
                  {tx("เหตุผลที่ส่งกลับ", "Reason for returning")}
                  <textarea className="cl-input w-full min-w-0" data-testid="close-reason" maxLength={200} rows={2} value={reason} onChange={(e) => setReason(e.target.value)} />
                </label>
                <button type="button" className="cl-btn" data-testid="close-return" disabled={act.isPending || !reason.trim()}
                  onClick={() => act.mutate({ step: "return", note: reason.trim() })}>{tx("ส่งกลับแก้", "Return for changes")}</button>
              </>
            ) : null}
          </div>
        </div>
      </div>
    </section>
  );
}
