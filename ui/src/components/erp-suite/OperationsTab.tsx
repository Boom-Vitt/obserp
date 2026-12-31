import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Can, useAccess } from "../AuthGate";
import { fetchJSON, HttpError } from "../../lib/api";
import { KB_MANAGE_API, useKbManageContext, type KbManageContext } from "../../lib/kbManage";
import { refreshAfterChange } from "../../lib/refreshAfterChange";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { Plus, Wrench, X } from "lucide-react";
import {
  formatBaht,
  type ErpCmmsAsset,
  type ErpCmmsWorkOrder,
  type ErpFleetVehicle,
  type ErpHelpdeskTicket,
  type ErpMrpOrder,
  type ErpOverviewData,
  type ErpProjectTimesheet,
} from "../../lib/erpSuiteApi";
import { formatDateValue } from "../../lib/labels";
import { ResponsiveDataList, StatusPill, useErpTx } from "./ui";

const ticketsApi = "/api/v2/erp/ops/helpdesk/tickets";
// Helpdesk priority codes in words; the server sends CRITICAL, HIGH and NORMAL (and lower-case on new tickets).
const PRIORITY: Record<string, [string, string]> = {
  critical: ["วิกฤต", "Critical"],
  high: ["สูง", "High"],
  normal: ["ปกติ", "Normal"],
  medium: ["ปกติ", "Normal"],
  low: ["ต่ำ", "Low"],
};

function TicketDialog({ ticket, departments, onClose, onSaved }: {
  ticket: ErpHelpdeskTicket;
  departments: KbManageContext["departments"];
  onClose: () => void;
  onSaved: () => void;
}) {
  const { tx } = useErpTx();
  const dialog = useRef<HTMLDialogElement>(null);
  const cleanupClose = useRef(false);
  useEffect(() => {
    const el = dialog.current;
    cleanupClose.current = false;
    if (el && !el.open) el.showModal?.();
    return () => {
      if (el?.open) {
        cleanupClose.current = true;
        el.close?.();
      }
    };
  }, []);
  const no = ticket.ticket_no;
  const resolved = ticket.status === "RESOLVED";
  const [resolution, setResolution] = useState("");
  const [department, setDepartment] = useState(departments[0]?.id ?? "");
  const detail = useQuery({
    queryKey: ["erp-suite", "ticket", no],
    queryFn: () => fetchJSON<{ resolution?: string }>(`${ticketsApi}/detail?no=${encodeURIComponent(no)}`),
    enabled: resolved,
    retry: false,
    gcTime: 0,
  });
  const save = useMutation({
    mutationFn: () => fetchJSON(resolved ? `${KB_MANAGE_API}/from-ticket` : `${ticketsApi}/resolve`, {
      method: "POST",
      body: JSON.stringify(resolved ? { ticket_no: no, department_id: department } : { no, resolution: resolution.trim() }),
    }),
    onSuccess: onSaved,
  });
  const canSubmit = resolved ? detail.data?.resolution && department : resolution.trim();
  const dismiss = () => {
    if (save.isPending) return;
    if (dialog.current?.close) dialog.current.close();
    else onClose();
  };
  return (
    <dialog
      ref={dialog}
      className="cl-card cl-record"
      aria-labelledby="ticket-heading"
      onClose={(e) => {
        if (!cleanupClose.current && !e.currentTarget.open) onClose();
      }}
      onCancel={(e) => { if (save.isPending) e.preventDefault(); }}
      onClick={(e) => { if (e.target === e.currentTarget) dismiss(); }}
    >
      <form className="ex-stack" onSubmit={(e) => { e.preventDefault(); if (canSubmit && !save.isPending) save.mutate(); }}>
        <div className="sticky top-0 z-10 flex items-start justify-between gap-2 bg-[var(--card)] pb-1">
          <h3 className="ex-h2" id="ticket-heading">{no} · {ticket.subject}</h3>
          <button
            type="button"
            className="cl-btn shrink-0 justify-center p-0"
            style={{ minWidth: 44, minHeight: 44 }}
            aria-label={tx("ปิด", "Close")}
            disabled={save.isPending}
            onClick={dismiss}
          >
            <X size={18} aria-hidden />
          </button>
        </div>
        {resolved ? <>
          <dl>
            <dt>{tx("วิธีแก้ไข", "Resolution")}</dt>
            <dd>{detail.isPending ? tx("กำลังโหลด…", "Loading…") : detail.data?.resolution || tx("ไม่พบวิธีแก้ไข", "Resolution unavailable")}</dd>
          </dl>
          <label className="ex-field">
            {tx("หน่วยงานเจ้าของบทความ", "Authoring department")}
            <select value={department} onChange={(e) => setDepartment(e.target.value)}>
              {departments.map((d) => <option key={d.id} value={d.id}>{d.name}</option>)}
            </select>
          </label>
          <p className="ex-sub">{tx("เมื่อผู้ตรวจอนุมัติ ทุกคนในองค์กรจะถาม AI เกี่ยวกับวิธีแก้ไขนี้ได้", "After approval, everyone in your organization can ask AI about this solution.")}</p>
        </> : (
          <label className="ex-field">
            {tx("วิธีแก้ไข", "Resolution")}
            <input required autoFocus maxLength={2000} value={resolution} onChange={(e) => setResolution(e.target.value)}
              placeholder={tx("ระบุวิธีแก้ไขโดยไม่ใส่ข้อมูลส่วนบุคคล", "Describe the fix without personal details")} />
          </label>
        )}
        {save.isError && <p role="alert">{save.error instanceof HttpError && save.error.code === "sensitive_data"
          ? tx("พบข้อมูลอ่อนไหว จึงไม่ส่งเข้าคลังความรู้", "Sensitive information detected. Nothing was sent to the KB.")
          : tx("บันทึกไม่สำเร็จ กรุณาตรวจสอบสิทธิ์และสถานะรายการ", "Could not save. Check your permissions and ticket status.")}</p>}
        <div className="ex-row">
          <button type="submit" className="cl-btn cl-btn-primary" disabled={!canSubmit || save.isPending}>
            {resolved ? tx("ส่งให้ผู้ตรวจอนุมัติ", "Submit for review") : tx("บันทึกและปิดงาน", "Resolve ticket")}
          </button>
          <button type="button" className="cl-btn" disabled={save.isPending} onClick={onClose}>{tx("ยกเลิก", "Cancel")}</button>
        </div>
      </form>
    </dialog>
  );
}

export function OperationsTab({
  data,
  onCreateWorkOrder,
  onCreateTicket,
  isBusy,
  initialTicketSubject = "",
}: {
  data: ErpOverviewData["operations"];
  onCreateWorkOrder?: (input: {
    asset_tag: string;
    wo_type: "PM" | "CALIBRATION" | "CORRECTIVE";
    priority: "HIGH" | "NORMAL";
    summary: string;
  }) => Promise<void>;
  onCreateTicket?: (input: { subject: string; department: string; priority: "CRITICAL" | "HIGH" | "NORMAL" }) => Promise<void>;
  isBusy?: boolean;
  /** Prefilled from /erp-suite?tab=ops&ticket=... (the knowledge assistant's "open a ticket" button). */
  initialTicketSubject?: string;
}) {
  const { th, tx, locale } = useErpTx();
  // Priority in words, with the escalation said in the same language.
  const priorityText = (t: ErpHelpdeskTicket) => {
    const word = PRIORITY[String(t.priority).toLowerCase()];
    const name = word ? tx(word[0], word[1]) : String(t.priority);
    return t.escalated ? `${name} · ${tx("ส่งต่อแล้ว", "Escalated")}` : name;
  };
  const assets = data.cmms_assets.filter(a => /^[A-Za-z0-9][A-Za-z0-9._/-]{0,39}$/.test(a.asset_tag));
  const [woAsset, setWoAsset] = useState(assets[0]?.asset_tag ?? "");
  const [woType, setWoType] = useState<ErpCmmsWorkOrder["wo_type"]>("PM");
  const workTypeText = (type: string) => {
    switch (type) {
      case "PM": return tx("บำรุงรักษาเชิงป้องกัน (PM)", "Preventive maintenance (PM)");
      case "CALIBRATION": return tx("สอบเทียบ", "Calibration");
      case "CORRECTIVE": return tx("ซ่อมแก้ไข", "Corrective maintenance");
      default: return type;
    }
  };
  const [woSummary, setWoSummary] = useState("");
  const [woAttempted, setWoAttempted] = useState(false);
  const [woFailed, setWoFailed] = useState(false);
  const [woPending, setWoPending] = useState(false);
  const woSubmitting = useRef(false);
  const woBusy = isBusy || woPending;
  const assetError = !assets.length ? tx("ไม่มีเครื่องมือให้เลือก ต้องมีเครื่องมือที่ลงทะเบียนก่อนเปิดใบงาน", "No equipment available. A registered asset is required.")
    : !assets.some(a => a.asset_tag === woAsset) ? tx("กรุณาเลือกเครื่องมือจากรายการปัจจุบัน", "Select equipment from the current list.") : "";
  if (assetError && (woAsset || woFailed)) {
    setWoAsset("");
    setWoFailed(false);
  }
  const summary = woSummary.trim();
  const summaryError = !summary ? tx("กรุณาระบุรายละเอียดงาน", "Enter a work summary.")
    : [...summary].length > 200 ? tx("รายละเอียดงานต้องไม่เกิน 200 ตัวอักษร", "Keep the summary to 200 characters or fewer.")
    : /\p{Cc}/u.test(summary) ? tx("นำอักขระควบคุมออกจากรายละเอียดงาน", "Remove control characters from the summary.") : "";

  const [ticketSubj, setTicketSubj] = useState(initialTicketSubject);
  const [ticketDept, setTicketDept] = useState("");
  const [category, setCategory] = useState("general");
  const [selected, setSelected] = useState<ErpHelpdeskTicket>();
  const [submitted, setSubmitted] = useState<string[]>([]);
  const access = useAccess();
  const qc = useQueryClient();
  const kb = useKbManageContext(access.can("tickets") && data.helpdesk_tickets.some((t) => t.status === "RESOLVED"));
  const departments = kb.data?.permissions.includes("kb:author") ? kb.data.departments : [];
  const refreshTickets = () => refreshAfterChange(qc, ["erp-suite", "overview"]);
  const [ticketPriority, setTicketPriority] = useState<"CRITICAL" | "HIGH" | "NORMAL">("HIGH");

  const handleCreateWo = async (e: FormEvent) => {
    e.preventDefault();
    if (!onCreateWorkOrder || woBusy || woSubmitting.current) return;
    setWoAttempted(true);
    setWoFailed(false);
    if (assetError || summaryError) return;
    if (new FormData(e.currentTarget as HTMLFormElement).get("asset") !== woAsset) return setWoAsset("");
    woSubmitting.current = true;
    setWoPending(true);
    try {
      await onCreateWorkOrder({
        asset_tag: woAsset,
        wo_type: woType,
        priority: woType === "CORRECTIVE" ? "HIGH" : "NORMAL",
        summary,
      });
      setWoSummary("");
      setWoAttempted(false);
    } catch {
      setWoFailed(true);
    } finally {
      woSubmitting.current = false;
      setWoPending(false);
    }
  };

  const createTicket = useMutation({
    // The suite's original creation callback always sends the facility category.
    mutationFn: () => fetchJSON<{ no: string }>(ticketsApi, {
      method: "POST",
      body: JSON.stringify({
        summary: ticketSubj.trim(), category, location: ticketDept.trim() || tx("ทั่วไป", "General"),
        priority: ticketPriority === "NORMAL" ? "medium" : ticketPriority.toLowerCase(),
      }),
    }),
    onSuccess: () => {
      setTicketSubj("");
      return refreshTickets();
    },
  });

  const ticketAction = (ticket: ErpHelpdeskTicket) => {
    const resolved = ticket.status === "RESOLVED";
    if (submitted.includes(ticket.ticket_no)) return <StatusPill tone="ok">{tx("ส่งตรวจแล้ว", "Submitted")}</StatusPill>;
    if (resolved ? !departments.length : !access.can("tickets", "edit")) return null;
    return (
      <button type="button" className="cl-btn" onClick={() => setSelected(ticket)}
        data-testid={`helpdesk-${resolved ? "kb" : "resolve"}-${ticket.ticket_no}`}>
        {resolved ? tx("บันทึกเป็นความรู้องค์กร", "Save to KB") : tx("ปิดงาน", "Resolve")}
      </button>
    );
  };

  return (
    <div className="ex-stack" data-testid="erp-tab-operations">
      <div className="ex-grid-2">
        {/* Equipment maintenance */}
        <Can module="cmms"><section className="ex-section" aria-labelledby="cmms-h">
          <div className="ex-section-head">
            <div>
              <h2 id="cmms-h" className="ex-h2">{tx("บำรุงรักษาอุปกรณ์ (CMMS)", "Equipment CMMS & Calibration")}</h2>
              <p className="ex-sub">{tx("ตาราง PM, วันหมดอายุใบรับรอง ISO และเปิดใบสั่งซ่อม", "PM schedule, ISO calibration alerts, and work orders.")}</p>
            </div>
          </div>

          <form onSubmit={(e) => void handleCreateWo(e)} className="ex-form-grid" noValidate>
            <label className="ex-field">
              {tx("รหัสเครื่องมือ", "Asset Tag")}
              <select name="asset" value={assetError ? "" : woAsset} required disabled={woBusy || !assets.length}
                aria-invalid={!!assetError} aria-describedby={assetError ? "cmms-asset-error" : undefined}
                onChange={(e) => { setWoAsset(e.target.value); setWoFailed(false); }}>
                {assetError && <option value="">{tx("เลือกเครื่องมือ", "Select equipment")}</option>}
                {assets.map((a) => (
                  <option key={a.asset_tag} value={a.asset_tag}>
                    {a.asset_tag} · {th ? a.name_th : a.name_en}
                  </option>
                ))}
              </select>
              {assetError && <span id="cmms-asset-error" role="status">{assetError}</span>}
            </label>
            <label className="ex-field">
              {tx("ประเภทงาน", "Type")}
              <select value={woType} disabled={woBusy} onChange={(e) => { setWoType(e.target.value as typeof woType); setWoFailed(false); }}>
                <option value="PM">{workTypeText("PM")}</option>
                <option value="CALIBRATION">{workTypeText("CALIBRATION")}</option>
                <option value="CORRECTIVE">{workTypeText("CORRECTIVE")}</option>
              </select>
            </label>
            <label className="ex-field">
              {tx("รายละเอียดงาน", "Summary")}
              <input
                type="text"
                value={woSummary}
                required disabled={woBusy}
                aria-invalid={woAttempted && !!summaryError}
                aria-describedby={woAttempted && summaryError ? "cmms-summary-error" : undefined}
                onChange={(e) => { setWoSummary(e.target.value); setWoFailed(false); }}
                placeholder={tx("เช่น สอบเทียบตามรอบ ISO", "e.g. Run ISO calibration test")}
              />
              {woAttempted && summaryError && <span id="cmms-summary-error" role="alert">{summaryError}</span>}
            </label>
            {onCreateWorkOrder ? (
              <button type="submit" className="cl-btn cl-btn-primary" disabled={woBusy || !!assetError} data-testid="cmms-wo-submit">
                <Wrench size={14} aria-hidden />
                {tx("เปิดใบงาน CMMS", "Create Work Order")}
              </button>
            ) : null}
            {woFailed && <p role="alert" className="ex-banner-crit">{tx("เปิดใบงานไม่สำเร็จ กรุณาลองอีกครั้ง", "Could not create the work order. Please try again.")}</p>}
          </form>

          {data.cmms_assets.length === 0 ? (
            <p className="ex-sub">{tx("ไม่มีเครื่องมือแสดงในหน้านี้", "No equipment shown in this view.")}</p>
          ) : <ResponsiveDataList<ErpCmmsAsset>
            testId="erp-cmms-assets"
            rows={data.cmms_assets}
            rowKey={(a) => a.asset_tag}
            mobileTitle={(a) => `${a.asset_tag} · ${th ? a.name_th : a.name_en}`}
            mobileBadge={(a) => (
              <StatusPill tone={a.status === "OPERATIONAL" ? "ok" : a.status === "DOWN" ? "crit" : "warn"}>
                {a.status}
              </StatusPill>
            )}
            columns={[
              { key: "asset", label: tx("เครื่องมือ", "Asset"), render: (a) => `${a.asset_tag} · ${th ? a.name_th : a.name_en}` },
              { key: "dept", label: tx("แผนก", "Dept"), render: (a) => a.department },
              { key: "cal", label: tx("หมดอายุสอบเทียบ", "Cal. Expiry"), render: (a) => <span className="tabular-nums">{a.calibration_expiry}</span> },
              {
                key: "status",
                label: tx("สถานะ", "Status"),
                render: (a) => <StatusPill tone={a.status === "OPERATIONAL" ? "ok" : a.status === "DOWN" ? "crit" : "warn"}>{a.status}</StatusPill>,
              },
            ]}
          />}

          {data.cmms_work_orders.length === 0 ? (
            <p className="ex-sub">
              {tx("ไม่มีใบงานแสดงในหน้านี้", "No work orders shown in this view.")}
              {onCreateWorkOrder && access.can("cmms", "create") && !assetError && !woBusy &&
                tx(" ระบุรายละเอียดงานในแบบฟอร์มด้านบนเพื่อเปิดใบงาน", " Enter a summary in the form above to create a work order.")}
            </p>
          ) : <ResponsiveDataList<ErpCmmsWorkOrder>
            testId="erp-cmms-wos"
            rows={data.cmms_work_orders}
            rowKey={(w) => w.wo_no}
            mobileTitle={(w) => `${w.wo_no} · ${w.asset_tag}`}
            mobileBadge={(w) => <span className="cl-badge">{workTypeText(w.wo_type)}</span>}
            columns={[
              { key: "wo", label: tx("ใบสั่งงาน", "WO #"), render: (w) => <strong className="tabular-nums">{w.wo_no}</strong> },
              { key: "asset", label: tx("เครื่อง", "Asset"), render: (w) => `${w.asset_tag} (${workTypeText(w.wo_type)})` },
              { key: "summary", label: tx("งาน", "Summary"), render: (w) => w.summary },
              { key: "status", label: tx("สถานะ", "Status"), render: (w) => <StatusPill tone={w.status === "COMPLETED" ? "ok" : "warn"}>{w.status}</StatusPill> },
            ]}
          />}
        </section></Can>

        {/* Helpdesk SLA Queue */}
        <Can module="tickets"><section className="ex-section" aria-labelledby="helpdesk-h">
          <div className="ex-section-head">
            <div>
              <h2 id="helpdesk-h" className="ex-h2">{tx("ศูนย์ช่วยเหลือ (Helpdesk)", "Helpdesk")}</h2>
              <p className="ex-sub">{tx("ติดตามคำขอและบันทึกวิธีแก้ไขเพื่อแบ่งปันกับทีม", "Track requests and share solutions with your team.")}</p>
            </div>
          </div>

          {onCreateTicket && access.can("tickets", "create") && <form className="ex-form-grid"
            onSubmit={(e) => { e.preventDefault(); if (ticketSubj.trim() && !createTicket.isPending) createTicket.mutate(); }}>
            <label className="ex-field">
              {tx("หัวข้อแจ้งปัญหา", "Ticket Subject")}
              <input
                type="text"
                value={ticketSubj}
                onChange={(e) => setTicketSubj(e.target.value)}
                maxLength={200}
                placeholder={tx("เช่น เชื่อมต่อเครื่องพิมพ์ไม่ได้", "e.g. Cannot connect to the printer")}
                data-testid="helpdesk-subject-input"
                autoFocus={initialTicketSubject !== ""}
              />
            </label>
            <label className="ex-field">
              {tx("หมวดหมู่", "Category")}
              <select value={category} onChange={(e) => setCategory(e.target.value)} data-testid="helpdesk-category">
                <option value="general">{tx("ทั่วไป", "General")}</option>
                <option value="it">{tx("ไอที", "IT")}</option>
                <option value="hr">{tx("บุคคล", "HR")}</option>
                <option value="finance">{tx("การเงิน", "Finance")}</option>
                <option value="facility">{tx("อาคารสถานที่", "Facilities")}</option>
                <option value="housekeeping">{tx("ทำความสะอาด", "Housekeeping")}</option>
              </select>
            </label>
            <label className="ex-field">
              {tx("หน่วยงานหรือสถานที่", "Team or location")}
              <input type="text" maxLength={80} value={ticketDept} onChange={(e) => setTicketDept(e.target.value)}
                placeholder={tx("เช่น สำนักงานใหญ่", "e.g. Head office")} />
            </label>
            <label className="ex-field">
              {tx("ความเร่งด่วน", "Priority")}
              <select value={ticketPriority} onChange={(e) => setTicketPriority(e.target.value as "CRITICAL" | "HIGH" | "NORMAL")}>
                <option value="CRITICAL">{tx(...PRIORITY.critical)}</option>
                <option value="HIGH">{tx(...PRIORITY.high)}</option>
                <option value="NORMAL">{tx(...PRIORITY.normal)}</option>
              </select>
            </label>
            <button type="submit" className="cl-btn cl-btn-primary" disabled={isBusy || createTicket.isPending || !ticketSubj.trim() || ticketSubj.length > 200} data-testid="helpdesk-submit">
              <Plus size={14} aria-hidden />
              {tx("เปิด Ticket", "New Ticket")}
            </button>
            {createTicket.isError && <p className="col-span-full" style={{ gridColumn: "1 / -1" }} role="alert">{tx("เปิดคำขอไม่สำเร็จ กรุณาลองอีกครั้ง", "Could not open the ticket. Please try again.")}</p>}
            {createTicket.isSuccess && <p className="col-span-full" style={{ gridColumn: "1 / -1" }} role="status">{tx("เปิดคำขอแล้ว", "Ticket opened")} · {createTicket.data.no}</p>}
          </form>}
          {selected && <TicketDialog ticket={selected} departments={departments} onClose={() => setSelected(undefined)}
            onSaved={() => {
              if (selected.status === "RESOLVED") {
                setSubmitted((prior) => [...prior, selected.ticket_no]);
                void refreshAfterChange(qc, ["kb", "manage", "articles"]);
              } else {
                void refreshTickets();
              }
              setSelected(undefined);
            }} />}

          {data.helpdesk_tickets.length === 0 ? (
            <p className="ex-sub">
              {tx("ไม่มีคำขอแสดงในหน้านี้", "No tickets shown in this view.")}
              {onCreateTicket && access.can("tickets", "create") && !isBusy && !createTicket.isPending &&
                tx(" ระบุหัวข้อในแบบฟอร์มด้านบนเพื่อเปิดคำขอ", " Enter a subject in the form above to open a ticket.")}
            </p>
          ) : <ResponsiveDataList<ErpHelpdeskTicket>
            testId="erp-helpdesk-list"
            rows={data.helpdesk_tickets}
            rowKey={(t) => t.ticket_no}
            mobileTitle={(t) => `${t.ticket_no} · ${t.subject}`}
            mobileBadge={(t) => <StatusPill tone={t.priority === "CRITICAL" ? "crit" : t.priority === "HIGH" ? "warn" : "ok"}>{priorityText(t)}</StatusPill>}
            columns={[
              { key: "no", label: tx("เลขที่แจ้งงาน", "Ticket"), render: (t) => <strong className="tabular-nums">{t.ticket_no}</strong> },
              { key: "subj", label: tx("เรื่อง", "Subject"), render: (t) => `${t.subject} (${t.department})` },
              { key: "status", label: tx("สถานะ", "Status"), render: (t) => <StatusPill tone={t.status === "RESOLVED" ? "ok" : "neutral"}>{t.status}</StatusPill> },
              { key: "action", label: tx("ดำเนินการ", "Action"), render: ticketAction },
              { key: "sla", label: tx("กำหนดเสร็จ", "SLA due"), render: (t) => <span className="tabular-nums">{formatDateValue(t.sla_due, locale)}</span> },
              { key: "prio", label: tx("ระดับ", "Priority"), render: (t) => <StatusPill tone={t.priority === "CRITICAL" ? "crit" : t.priority === "HIGH" ? "warn" : "ok"}>{priorityText(t)}</StatusPill> },
            ]}
          />}
        </section></Can>
      </div>

      {/* Projects, MRP, Fleet */}
      <div className="ex-grid-2">
        <Can module="projects"><section className="ex-section" aria-labelledby="projects-h">
          <div className="ex-section-head">
            <h2 id="projects-h" className="ex-h2">{tx("โครงการและบันทึกชั่วโมงทำงาน (Projects)", "Projects & Billable Timesheets")}</h2>
            <span className="cl-badge tabular-nums">{data.projects.length}</span>
          </div>
          <ResponsiveDataList<ErpProjectTimesheet>
            testId="erp-projects-list"
            rows={data.projects}
            rowKey={(p) => p.project_code}
            mobileTitle={(p) => `${p.project_code} · ${p.project_name}`}
            mobileBadge={(p) => <span className="cl-badge">{p.status}</span>}
            columns={[
              { key: "name", label: tx("โครงการ", "Project"), render: (p) => `${p.project_code} · ${p.project_name}` },
              { key: "hrs", label: tx("ชั่วโมง", "Hours"), align: "right", render: (p) => <span className="tabular-nums">{p.hours_logged}h</span> },
              { key: "total", label: tx("มูลค่าเรียกเก็บ", "Billable"), align: "right", render: (p) => <strong className="tabular-nums">{formatBaht(p.billable_total_satang)}</strong> },
              { key: "status", label: tx("สถานะ", "Status"), render: (p) => <StatusPill tone="ok">{p.status}</StatusPill> },
            ]}
          />
        </section></Can>

        <Can module="manufacturing"><section className="ex-section" aria-labelledby="mrp-h">
          <div className="ex-section-head">
            <h2 id="mrp-h" className="ex-h2">{tx("การผลิต (MRP BOM & Manufacturing Orders)", "Manufacturing BOM & Work Orders")}</h2>
            <span className="cl-badge tabular-nums">{data.mrp_orders.length}</span>
          </div>
          <ResponsiveDataList<ErpMrpOrder>
            testId="erp-mrp-list"
            rows={data.mrp_orders}
            rowKey={(m) => m.mo_no}
            mobileTitle={(m) => `${m.mo_no} · ${m.product_name}`}
            mobileBadge={(m) => <StatusPill tone={m.components_reserved ? "ok" : "warn"}>{m.status}</StatusPill>}
            columns={[
              { key: "mo", label: tx("ใบสั่งผลิต / สูตรการผลิต", "MO / BOM"), render: (m) => `${m.mo_no} (${m.bom_code})` },
              { key: "prod", label: tx("สินค้า", "Product"), render: (m) => m.product_name },
              { key: "qty", label: tx("จำนวน", "Target"), align: "right", render: (m) => <span className="tabular-nums">{m.qty_target}</span> },
              { key: "res", label: tx("จองวัตถุดิบ", "Reserved"), render: (m) => <StatusPill tone={m.components_reserved ? "ok" : "warn"}>{m.components_reserved ? "RESERVED" : "PENDING"}</StatusPill> },
            ]}
          />
        </section></Can>
      </div>

      <Can module="fleet"><section className="ex-section" aria-labelledby="fleet-h">
        <div className="ex-section-head">
          <h2 id="fleet-h" className="ex-h2">{tx("ยานพาหนะ (Fleet Tracker)", "Fleet Registry")}</h2>
          <span className="cl-badge tabular-nums">{data.fleet.length}</span>
        </div>
        <ResponsiveDataList<ErpFleetVehicle>
          testId="erp-fleet-list"
          rows={data.fleet}
          rowKey={(v) => v.plate_no}
          mobileTitle={(v) => `${v.plate_no} · ${v.vehicle_type}`}
          mobileBadge={(v) => <StatusPill tone={v.status === "READY" ? "ok" : v.status === "MAINTENANCE_DUE" ? "warn" : "neutral"}>{v.status}</StatusPill>}
          columns={[
            { key: "plate", label: tx("ทะเบียน", "Plate"), render: (v) => <strong>{v.plate_no}</strong> },
            { key: "type", label: tx("ประเภท", "Vehicle"), render: (v) => `${v.vehicle_type} (${v.station})` },
            { key: "ins", label: tx("ประกันหมดอายุ", "Insurance"), render: (v) => <span className="tabular-nums">{v.insurance_expiry}</span> },
            { key: "odo", label: tx("เลขไมล์", "Odometer"), align: "right", render: (v) => <span className="tabular-nums">{v.odometer_km.toLocaleString()} km</span> },
            { key: "status", label: tx("สถานะ", "Status"), render: (v) => <StatusPill tone={v.status === "READY" ? "ok" : v.status === "MAINTENANCE_DUE" ? "warn" : "neutral"}>{v.status}</StatusPill> },
          ]}
        />
      </section></Can>
    </div>
  );
}
