import { fitFigure } from "../../lib/fitFigure";
import { AccessLink } from "../AccessLink";
import { Can, useAccess, useAuthSession } from "../AuthGate";
import { useLayoutEffect, useRef, useState, type ComponentProps, type FormEvent } from "react";
import { Calculator, CalendarCheck2, FileCheck2, ShieldAlert } from "lucide-react";
import {
  ErpAuthError,
  ErpLeaveRefusal,
  formatBaht,
  parseBahtToSatang,
  validateLpaLeaveLocal,
  type ErpCredentialAlert,
  type ErpDmsSop,
  type ErpLeaveRecord,
  type ErpLeaveInput,
  type ErpLeaveValidationResult,
  type ErpOverviewData,
  type ErpPayroll2026Result,
  type ErpShiftRosterEntry,
  type ErpSubscriptionRecord,
  type LpaLeaveType,
} from "../../lib/erpSuiteApi";
import { ResponsiveDataList, StatusPill, useErpTx } from "./ui";
import { PayrollSaveForm, useEmployeeChoice } from "./ErpWriteForms";

function HrList<T>({ empty, ...props }: ComponentProps<typeof ResponsiveDataList<T>> & { empty: string }) {
  const { tx } = useErpTx();
  const available = Array.isArray(props.rows);
  return available && props.rows.length ? <ResponsiveDataList {...props} /> : (
    <p className="ex-sub" data-testid={props.testId} role="status">
      {available ? <>{empty} {tx("หากคาดว่ามีข้อมูล โปรดรีเฟรช", "If you expected results, refresh the overview.")}</>
        : tx("รายการยังไม่พร้อม โปรดรีเฟรชข้อมูล", "List unavailable. Please refresh the overview.")}
    </p>
  );
}

interface HrProps {
  data: ErpOverviewData["hr_dms"];
  asOf: string;
  onCalculatePayroll: (grossSatang: number, employeeName?: string) => Promise<ErpPayroll2026Result>;
  onSubmitLeave?: (input: ErpLeaveInput) => Promise<ErpLeaveValidationResult>;
  leaveRefreshDone?: (receipt: ErpLeaveValidationResult) => boolean;
  isBusy?: boolean;
}

export function HrDmsTab(props: HrProps) {
  const { session, ready } = useAuthSession();
  const access = useAccess();
  if (!ready || !session?.authenticated) return null;
  const submit = access.can("hr", "create") ? props.onSubmitLeave : undefined;
  const scope = JSON.stringify([session.org_id, session.user_id ?? session.email, session.session_id, session.operating_site,
    session.role, session.roles, session.permissions, session.allowed_sites, session.allowed_departments,
    session.effective_tabs, session.surface_mode, !!submit]);
  return <HrPanel key={scope} {...props} onSubmitLeave={submit} />;
}

function HrPanel({ data, asOf, onCalculatePayroll, onSubmitLeave, leaveRefreshDone, isBusy }: HrProps) {
  const { th, tx } = useErpTx();

  // Interactive 2026 Payroll Calculator
  const [grossInput, setGrossInput] = useState("");
  const parsedGrossSatang = parseBahtToSatang(grossInput) ?? 0;
  const [payrollResult, setPayrollResult] = useState<ErpPayroll2026Result>();
  const [calculating, setCalculating] = useState(false);
  const roster = !!data.employees?.length;

  // Interactive LPA No. 9 Leave Validator
  const { employee, prerequisite, selectionHint, selectProps, options } = useEmployeeChoice(data.employees);
  const hint = prerequisite || selectionHint;
  const hintId = hint ? "leave-employee-hint" : undefined;
  const submitting = useRef(false);
  const [pending, setPending] = useState(false);
  const initialLeave = {
    employee, start: asOf, birth: "", type: "MATERNITY" as LpaLeaveType, days: "120",
    outcome: null as ErpLeaveValidationResult | null,
    refreshing: false,
    error: null as ErpLeaveRefusal["reason"] | "unknown" | null,
    prior: null as "pending" | "recorded" | "rejected" | "unknown" | null,
  };
  const [leave, setLeave] = useState(initialLeave);
  // Only a generic status survives a detached draft, within this keyed workspace.
  const prior = leave.prior ?? (pending ? "pending" : leave.refreshing ? "recorded" : null);
  if (leave.employee !== employee) setLeave({ ...initialLeave, prior });
  // The refreshed roster can withdraw the choice during render. Retire the receipt only after commit.
  useLayoutEffect(() => {
    if (leave.refreshing && leave.outcome && leaveRefreshDone?.(leave.outcome)) setLeave({ ...leave, refreshing: false });
  }, [leave, leaveRefreshDone]);
  const editLeave = (patch: Partial<typeof leave>) => setLeave({ ...leave, ...patch, outcome: null, refreshing: false, error: null, prior });
  const { outcome: leaveOutcome, error: leaveError } = leave;
  const leaveBusy = isBusy || pending || leave.refreshing;

  const [payrollError, setPayrollError] = useState("");

  const handleCalcPayroll = async (e: FormEvent) => {
    e.preventDefault();
    if (calculating || isBusy || parsedGrossSatang <= 0) return;
    setPayrollError("");
    setPayrollResult(undefined);
    setCalculating(true);
    try {
      setPayrollResult(await onCalculatePayroll(parsedGrossSatang));
    } catch {
      setPayrollError(tx("คำนวณไม่สำเร็จ โปรดตรวจสอบยอด สิทธิ์ และการเชื่อมต่อ", "Calculation failed. Check the amount, permissions and connection."));
    } finally {
      setCalculating(false);
    }
  };

  const handleSubmitLeave = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!employee || !onSubmitLeave || leaveBusy || submitting.current) return;
    if (new FormData(e.currentTarget).get("employee") !== employee.id) return;
    const days = Math.max(0, Math.trunc(Number(leave.days) || 0));
    const localPreview = validateLpaLeaveLocal(leave.type, days);
    if (!localPreview.allowed) {
      setLeave({ ...leave, outcome: localPreview, error: null, prior: null });
      return;
    }
    submitting.current = true;
    setPending(true);
    const submitted = { ...leave, outcome: null, error: null, prior: null };
    setLeave(submitted);
    try {
      const outcome = await onSubmitLeave({
        employee_id: employee.id, employee_name: employee.name, leave_type: leave.type, days,
        start_date: leave.start, child_birth_date: leave.birth,
      });
      setLeave(current => {
        if (current !== submitted) return { ...current, prior: outcome.allowed ? "recorded" : "rejected" };
        return outcome.allowed ? { ...current, outcome, refreshing: !!leaveRefreshDone } : { ...current, error: "rejected" };
      });
    } catch (err) {
      const error = err instanceof ErpLeaveRefusal ? err.reason : err instanceof ErpAuthError ? "rejected" : "unknown";
      setLeave(current => current === submitted ? { ...current, error }
        : { ...current, prior: error === "unknown" ? "unknown" : "rejected" });
    } finally {
      submitting.current = false;
      setPending(false);
    }
  };

  const credentialStatus = (c: ErpCredentialAlert) => c.status
    ? <StatusPill tone={c.status === "EXPIRING_SOON" ? "crit" : c.status === "RENEWAL_DUE" ? "warn" : "ok"}>{c.status}</StatusPill>
    : <StatusPill tone="neutral">{tx("ไม่ทราบสถานะ", "Unknown status")}</StatusPill>;

  return (
    <div className="ex-stack" data-testid="erp-tab-hr-dms">
      <Can module="payroll"><PayrollSaveForm data={data} period={asOf.slice(0, 7)} /></Can>
      <div className="ex-grid-2">
        {/* Thai 2026 Payroll Calculator */}
        <Can module="payroll"><section className="ex-section" aria-labelledby="payroll-2026-h">
          <div className="ex-section-head">
            <div>
              <h2 id="payroll-2026-h" className="ex-h2">
                {tx("เครื่องคำนวณเงินเดือนไทย 2569 (เพดานประกันสังคม 17,500 บาท / 875 บาท)", "Thai 2026 Payroll Calculator (17,500 THB / 875 THB SSO Cap)")}
              </h2>
              <p className="ex-sub">
                {tx("ม.33 ประกันสังคม 5% เพดานฐานค่าจ้าง 17,500 บาท (หักสูงสุด 875.00 บาท/ฝ่าย) + ภ.ง.ด.1", "SSO Sec. 33 5% on 17,500 THB ceiling (max 875.00 THB/party) + progressive PND1 WHT.")}
              </p>
            </div>
          </div>

          <p className="ex-sub">
            {tx("คำนวณประมาณการจากยอดที่กรอกเท่านั้น ไม่มีการบันทึกลงงวดเงินเดือน", "Estimate only. This calculation does not create or update a payroll run.")}
          </p>
          <AccessLink className="cl-btn" to="/payroll">{tx("ดูงวดเงินเดือน", "View payroll runs")}</AccessLink>
          <form onSubmit={(e) => void handleCalcPayroll(e)} className="ex-form-grid">
            <label className="ex-field">
              {tx("เงินเดือน (บาท)", "Monthly Gross Salary (THB)")}
              <input
                className="tabular-nums"
                inputMode="decimal"
                value={grossInput}
                disabled={calculating}
                onChange={(e) => {
                  setGrossInput(e.target.value);
                  setPayrollResult(undefined);
                  setPayrollError("");
                }}
                data-testid="payroll-gross-input"
              />
            </label>
            <button type="submit" className="cl-btn cl-btn-primary" disabled={calculating || isBusy || parsedGrossSatang <= 0} data-testid="payroll-calc-btn">
              <Calculator size={14} aria-hidden />
              {tx("คำนวณเงินเดือน 2569", "Calculate 2026 Pay")}
            </button>
          </form>

          {payrollError ? <p className="ex-banner-crit" role="alert">{payrollError}</p> : null}
          {calculating && <p role="status">{tx("กำลังคำนวณ…", "Calculating…")}</p>}
          {payrollResult && <div role="status">
          <div className="ex-kpis">
            <div className="ex-kpi">
              <span className="ex-kpi-label">{tx("ฐานค่าจ้าง SSO", "SSO Wage Base")}</span>
              <span ref={fitFigure} className="ex-kpi-val tabular-nums" data-testid="payroll-sso-base">
                {formatBaht(payrollResult.sso_wage_base_satang)}
              </span>
            </div>
            <div className="ex-kpi">
              <span className="ex-kpi-label">{tx("ประกันสังคมลูกจ้าง (5%)", "Employee SSO (5%)")}</span>
              <span ref={fitFigure} className="ex-kpi-val tabular-nums" data-testid="payroll-sso-emp">
                {formatBaht(payrollResult.sso_employee_satang)}
              </span>
            </div>
            <div className="ex-kpi">
              <span className="ex-kpi-label">{tx("ภาษี ภ.ง.ด.1/เดือน", "Monthly PND1 WHT")}</span>
              <span ref={fitFigure} className="ex-kpi-val tabular-nums">{formatBaht(payrollResult.pnd1_wht_satang)}</span>
            </div>
            <div className="ex-kpi">
              <span className="ex-kpi-label">{tx("รับสุทธิ (Net Pay)", "Net Pay")}</span>
              <span ref={fitFigure} className="ex-kpi-val tabular-nums" data-testid="payroll-net-pay">
                {formatBaht(payrollResult.net_pay_satang)}
              </span>
            </div>
          </div>

          <div className={payrollResult.sso_capped ? "ex-banner-ok" : "ex-sub"} data-testid="payroll-cap-note">
            {payrollResult.sso_capped
              ? tx("เข้าเกณฑ์เพดานประกันสังคม 2569: ฐาน 17,500.00 บาท → หักสูงสุด 875.00 บาท/ฝ่าย", "2026 SSO Ceiling Applied: capped at 17,500.00 THB wage base → 875.00 THB max per party.")
              : tx("ต่ำกว่าเพดาน 17,500.00 บาท คำนวณ SSO 5% ตามฐานเงินเดือนจริง", "Below 17,500.00 THB ceiling: 5% SSO computed on actual monthly salary.")}
          </div>

          </div>}

          <HrList<ErpPayroll2026Result>
            empty={tx("ไม่มีรายการเงินเดือนในมุมมองนี้", "No payroll rows in this view.")}
            testId="erp-payroll-samples"
            rows={data.payroll_samples}
            rowKey={(p, idx) => `${p.employee_name ?? "emp"}-${idx}`}
            mobileTitle={(p) => p.employee_name ?? "Employee"}
            mobileBadge={(p) => <span className="cl-badge tabular-nums">SSO {formatBaht(p.sso_employee_satang)}</span>}
            columns={[
              { key: "emp", label: tx("ตำแหน่ง", "Role"), render: (p) => p.employee_name ?? "Staff" },
              { key: "gross", label: tx("เงินเดือน", "Gross"), align: "right", render: (p) => <span className="tabular-nums">{formatBaht(p.gross_monthly_satang)}</span> },
              { key: "sso", label: tx("ประกันสังคม (5%)", "SSO (5%)"), align: "right", render: (p) => <strong className="tabular-nums">{formatBaht(p.sso_employee_satang)}</strong> },
              { key: "net", label: tx("สุทธิ", "Net"), align: "right", render: (p) => <span className="tabular-nums">{formatBaht(p.net_pay_satang)}</span> },
            ]}
          />
        </section></Can>

        {/* LPA No. 9 Leave Tracker */}
        <Can module="hr"><section className="ex-section" aria-labelledby="lpa9-h">
          <div className="ex-section-head">
            <div>
              <h2 id="lpa9-h" className="ex-h2">
                {tx("วันลา พ.ร.บ. คุ้มครองแรงงาน ฉบับที่ 9 (2568)", "LPA No. 9 (B.E. 2568) Leave Tracker")}
              </h2>
              <p className="ex-sub">
                {tx("ลาคลอด 120 วัน (นายจ้างจ่าย 60 วัน) · ลาช่วยเลี้ยงบุตร 15 วัน · ลาดูแลบุตรป่วย 15 วัน (50%) · OT 1.5x/2x/3x", "120d maternity (60d employer), 15d paid paternity, 15d newborn care (50%), and 1.5x/2x/3x OT.")}
              </p>
            </div>
          </div>

          {leave.prior && <p className="ex-sub" role="status" data-testid="leave-prior-request">
            {leave.prior === "recorded" ? tx("คำขอลาก่อนหน้าบันทึกแล้ว", "The previous leave request was recorded.")
              : leave.prior === "pending" ? tx("คำขอลาก่อนหน้ายังรอผล", "The previous leave request is pending.")
              : leave.prior === "rejected" ? tx("คำขอลาก่อนหน้าถูกปฏิเสธ", "The previous leave request was rejected.")
              : tx("ยังยืนยันผลคำขอลาก่อนหน้าไม่ได้", "The previous leave request could not be confirmed.")}
            {" "}{tx("โปรดรีเฟรชและตรวจสอบรายการลาก่อนยื่นซ้ำ", "Please refresh and check the leave records before resubmitting.")}
          </p>}
          {!roster ? <div className="ex-stack">
            <p className="ex-sub">{tx("ไม่มีรายชื่อสำหรับยื่นลาในหน้านี้ ทะเบียนพนักงานแยกจากรายชื่อของ ERP Suite", "No roster is available for leave here. The employee directory is separate from the ERP Suite roster.")}</p>
            <div className="ex-row">
              <AccessLink className="cl-btn" to="/hr">{tx("ดูทะเบียนพนักงาน", "Employee directory")}</AccessLink>
              <AccessLink className="cl-btn" to="/self-service">{tx("บริการตนเอง", "Self-service")}</AccessLink>
            </div>
          </div> : <>
          {hint && <p id={hintId} className="ex-sub" role="status">{hint}</p>}
          <form onSubmit={(e) => void handleSubmitLeave(e)} className="ex-form-grid">
            <label className="ex-field">
              {tx("พนักงาน", "Employee")}
              <select {...selectProps} aria-describedby={hintId} data-testid="leave-employee-select">{options}</select>
            </label>
            <label className="ex-field">
              {tx("ประเภทวันลา", "Leave Type")}
              <select
                value={leave.type}
                disabled={!employee}
                onChange={(e) => {
                  const next = e.target.value as LpaLeaveType;
                  editLeave({ type: next, days: next === "MATERNITY" ? "120" : "15" });
                }}
                data-testid="leave-type-select"
              >
                <option value="MATERNITY">{tx("ลาคลอด (สูงสุด 120 วัน)", "Maternity (120d)")}</option>
                <option value="PATERNITY">{tx("ลาช่วยเลี้ยงบุตร (สูงสุด 15 วัน)", "Paternity (15d)")}</option>
                <option value="NEWBORN_CARE">{tx("ลาดูแลทารก 50% (สูงสุด 15 วัน)", "Newborn Care 50% (15d)")}</option>
              </select>
            </label>
            <label className="ex-field">
              {tx("จำนวนวัน", "Days")}
              <input type="number" min={1} value={leave.days} disabled={!employee} onChange={(e) => editLeave({ days: e.target.value })} data-testid="leave-days-input" />
            </label>
            <label className="ex-field">{tx("วันเริ่มลา", "Leave start date")}
              <input type="date" required value={leave.start} disabled={!employee} onChange={(e) => editLeave({ start: e.target.value })} data-testid="leave-start" />
            </label>
            <label className="ex-field">{tx("วันเกิดบุตร", "Child birth date")}
              <input type="date" required value={leave.birth} disabled={!employee} onChange={(e) => editLeave({ birth: e.target.value })} data-testid="leave-birth" />
            </label>
            {onSubmitLeave ? (
              <button type="submit" className="cl-btn cl-btn-primary" disabled={leaveBusy || !employee} aria-describedby={hintId} data-testid="leave-submit-btn">
                <CalendarCheck2 size={14} aria-hidden />
                {tx("ตรวจสอบและยื่นลา", "Validate & Submit")}
              </button>
            ) : null}
          </form>
          </>}
          {leaveError && <p className="ex-banner-crit" role="alert">
            {leaveError === "cap"
              ? tx("คำขอลาถูกปฏิเสธ จำนวนวันลารวมของประเภทนี้เกินสิทธิต่อการเกิดหนึ่งครั้ง โปรดตรวจสอบรายการลาเดิม",
                "Leave request rejected. The total for this leave type exceeds the limit for the same birth. Check earlier leave records.")
              : leaveError === "rejected"
              ? tx("คำขอลาถูกปฏิเสธ โปรดตรวจสอบข้อมูลกับฝ่ายบุคคลก่อนยื่นใหม่",
                "Leave request rejected. Check the details with HR before submitting again.")
              : leaveError === "offline"
              ? tx("ออฟไลน์ ยังไม่ได้ส่งคำขอลา โปรดเชื่อมต่อแล้วตรวจสอบข้อมูลอีกครั้ง",
                "Offline. Leave request not sent. Reconnect and review the details.")
              : tx("ยังยืนยันผลการยื่นลาไม่ได้ โปรดรีเฟรชและตรวจสอบรายการลาก่อนลองอีกครั้ง",
                "Leave submission could not be confirmed. Please refresh and check the leave records before retrying.")}
          </p>}

          {leaveOutcome ? (
            <div className={leaveOutcome.allowed ? "ex-banner-ok" : "ex-banner-crit"} role="status" data-testid="leave-validation-result">
              {leaveOutcome.allowed
                ? tx(`บันทึกคำขอลาแล้ว ${leaveOutcome.requested_days} วัน (นายจ้าง ${leaveOutcome.employer_paid_days} วัน + ประกันสังคม ${leaveOutcome.sso_paid_days} วัน · ${leaveOutcome.pay_rate_bps / 100}%)`,
                    `Leave recorded. ${leaveOutcome.leave_type}: ${leaveOutcome.requested_days}d OK (Employer ${leaveOutcome.employer_paid_days}d + SSO ${leaveOutcome.sso_paid_days}d · ${leaveOutcome.pay_rate_bps / 100}% pay)`)
                : tx(
                    `เกินสิทธิกฎหมาย: ${leaveOutcome.leave_type} ขอ ${leaveOutcome.requested_days} วัน (สูงสุด ${leaveOutcome.statutory_cap_days} วัน)`,
                    `REJECTED: ${leaveOutcome.leave_type} ${leaveOutcome.requested_days}d exceeds LPA No. 9 cap of ${leaveOutcome.statutory_cap_days}d`,
                  )}
            </div>
          ) : null}

          <HrList<ErpLeaveRecord>
            empty={tx("ไม่มีรายการลาในมุมมองนี้", "No leave records in this view.")}
            testId="erp-leave-list"
            rows={data.leave_records}
            rowKey={(l) => l.id}
            mobileTitle={(l) => `${l.employee_name} · ${l.leave_type}`}
            mobileBadge={(l) => <StatusPill tone={l.status === "APPROVED" ? "ok" : "warn"}>{l.days}d</StatusPill>}
            columns={[
              { key: "emp", label: tx("พนักงาน", "Employee"), render: (l) => l.employee_name },
              { key: "type", label: tx("ประเภท", "Type"), render: (l) => l.leave_type },
              { key: "days", label: tx("วัน", "Days"), align: "right", render: (l) => <strong className="tabular-nums">{l.days}d</strong> },
              { key: "split", label: tx("สิทธิจ่าย", "Pay Split"), render: (l) => l.note },
            ]}
          />
        </section></Can>
      </div>

      {/* 24/7 Shifts & JCI SQE License Alerts */}
      <div className="ex-grid-2">
        <Can module="rosters"><section className="ex-section" aria-labelledby="shifts-h">
          <div className="ex-section-head">
            <h2 id="shifts-h" className="ex-h2">{tx("ตารางกะ 24/7 (เช้า / บ่าย / ดึก)", "24/7 Shift Roster (Morning / Afternoon / Night)")}</h2>
            {Array.isArray(data.shifts) && <span className="cl-badge tabular-nums">{data.shifts.length}</span>}
          </div>
          <HrList<ErpShiftRosterEntry>
            empty={tx("ไม่มีรายการกะในมุมมองนี้", "No shifts in this view.")}
            testId="erp-shifts-list"
            rows={data.shifts}
            rowKey={(s) => s.shift_id}
            mobileTitle={(s) => `${s.staff_name} · ${s.role}`}
            mobileBadge={(s) => <span className="cl-badge">{s.shift_window}</span>}
            columns={[
              { key: "staff", label: tx("บุคลากร", "Staff"), render: (s) => `${s.staff_name} (${s.role})` },
              { key: "unit", label: tx("หน่วยงาน", "Unit"), render: (s) => s.unit },
              { key: "win", label: tx("กะ", "Shift"), render: (s) => <span className="cl-badge">{s.shift_window}</span> },
              { key: "date", label: tx("วันที่", "Date"), render: (s) => <span className="tabular-nums">{s.shift_date}</span> },
            ]}
          />
        </section></Can>

        <Can module="credentialing"><section className="ex-section" aria-labelledby="sqe-h">
          <div className="ex-section-head">
            <h2 id="sqe-h" className="ex-h2">
              <ShieldAlert size={15} className="mr-1.5 inline" aria-hidden />
              {tx("แจ้งเตือนใบประกอบวิชาชีพ (JCI SQE)", "JCI SQE Credential & License Alerts")}
            </h2>
          </div>
          <HrList<ErpCredentialAlert>
            empty={tx("ไม่มีรายการแจ้งเตือนใบประกอบวิชาชีพในมุมมองนี้", "No credential alerts in this view.")}
            testId="erp-sqe-list"
            rows={data.credentials}
            rowKey={(c) => c.license_no}
            mobileTitle={(c) => `${c.staff_name} · ${c.license_no}`}
            mobileBadge={credentialStatus}
            columns={[
              { key: "staff", label: tx("บุคลากร", "Practitioner"), render: (c) => `${c.staff_name} (${c.profession})` },
              { key: "lic", label: tx("เลขที่ใบอนุญาต", "License #"), render: (c) => <span className="tabular-nums">{c.license_no}</span> },
              { key: "exp", label: tx("วันหมดอายุ", "Expires"), render: (c) => <span className="tabular-nums">{c.expires_at || "—"}{c.days_left != null && ` (${c.days_left}d)`}</span> },
              { key: "status", label: tx("สถานะ", "Alert"), render: credentialStatus },
            ]}
          />
        </section></Can>
      </div>

      {/* Longstay Subscriptions & Controlled DMS */}
      <div className="ex-grid-2">
        <Can module="subscriptions"><section className="ex-section" aria-labelledby="subs-h">
          <div className="ex-section-head">
            <h2 id="subs-h" className="ex-h2">{tx("สัญญารายเดือน (Subscriptions / MRR)", "Subscriptions & Recurring Billing")}</h2>
            {data.mrr_satang != null && <span className="cl-badge tabular-nums" data-testid="erp-subs-mrr">
              MRR {formatBaht(data.mrr_satang)}
            </span>}
          </div>
          <HrList<ErpSubscriptionRecord>
            empty={tx("ไม่มีสัญญารายเดือนในมุมมองนี้", "No subscriptions in this view.")}
            testId="erp-subs-list"
            rows={data.subscriptions}
            rowKey={(s) => s.sub_no}
            mobileTitle={(s) => `${s.sub_no} · ${s.plan_name}`}
            mobileBadge={(s) => <StatusPill tone={s.status === "ACTIVE" ? "ok" : "warn"}>{s.status}</StatusPill>}
            columns={[
              { key: "plan", label: tx("แพ็กเกจ", "Plan"), render: (s) => `${s.sub_no} · ${s.plan_name}` },
              { key: "mrr", label: tx("รายได้ต่อเดือน", "MRR"), align: "right", render: (s) => <strong className="tabular-nums">{formatBaht(s.mrr_satang)}</strong> },
              { key: "arr", label: tx("รายได้ต่อปี", "ARR"), align: "right", render: (s) => <span className="tabular-nums">{formatBaht(s.arr_satang)}</span> },
              { key: "next", label: tx("รอบถัดไป", "Next Bill"), render: (s) => <span className="tabular-nums">{s.next_billing_date}</span> },
            ]}
          />
        </section></Can>

        <Can module="dms"><section className="ex-section" aria-labelledby="dms-h">
          <div className="ex-section-head">
            <h2 id="dms-h" className="ex-h2">
              <FileCheck2 size={15} className="mr-1.5 inline" aria-hidden />
              {tx("เอกสารควบคุมเวอร์ชัน (Controlled DMS SOPs)", "Controlled DMS SOP Versions")}
            </h2>
          </div>
          <HrList<ErpDmsSop>
            empty={tx("ไม่มีเอกสารควบคุมในมุมมองนี้", "No controlled documents in this view.")}
            testId="erp-dms-list"
            rows={data.dms_sops}
            rowKey={(d) => d.doc_id}
            mobileTitle={(d) => `${d.doc_id} ${d.version}`}
            mobileBadge={(d) => <StatusPill tone={d.status === "ACTIVE" ? "ok" : d.status === "APPROVED" ? "neutral" : "warn"}>{d.status}</StatusPill>}
            columns={[
              { key: "doc", label: tx("เอกสาร", "Document"), render: (d) => `${d.doc_id} (${d.version}) · ${th ? d.title_th : d.title_en}` },
              { key: "owner", label: tx("ผู้รับผิดชอบ", "Owner"), render: (d) => d.owner },
              { key: "due", label: tx("ทบทวนถัดไป", "Review Due"), render: (d) => <span className="tabular-nums">{d.review_due_date}</span> },
              { key: "status", label: tx("สถานะ", "Status"), render: (d) => <StatusPill tone={d.status === "ACTIVE" ? "ok" : d.status === "APPROVED" ? "neutral" : "warn"}>{d.status}</StatusPill> },
            ]}
          />
        </section></Can>
      </div>
    </div>
  );
}
