import { AccessLink } from "../components/AccessLink";
import { ClaimReference, MatchingClaim } from "../components/ClaimReference";
import { CancelRequest, LeaveDecisions, type WaitingRequest } from "../components/LeaveDecisions";
import { SetApproverLink } from "../components/SetApproverLink";
import { useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { useAccess, useAuthSession } from "../components/AuthGate";
import { ExpenseApprover } from "../components/ExpenseApprover";
import { HttpError, parseNonNegativeSatangInput } from "../lib/api";
import { formatBaht } from "../lib/erpSuiteApi";
import { expenseStatusLabel, knownExpenseError } from "../lib/expenseClaim";
import { useI18n } from "../lib/i18n";
import { formatDateValue, valueLabel } from "../lib/labels";
import { formatSatangTHB, parseBahtInput } from "../lib/money";
import { checkedExpenseReview, expenseDetails, expenseMatches, fetchStatement, recheckNotice, refusedForSure, retryExpenseConfirmation, requestFilter, requestMutation, useExpenseLock, type ExpenseSummary, type RequestResult } from "../lib/essExpense";

type Kind = "leave" | "ot" | "expense";
type ChatTask = Kind | "requests";
interface EmployeeSummary extends ExpenseSummary {
  /** Net pay is gross minus every deduction listed (erp_ess_me sums the payslip's deduction lines by code). */
  payslips?: { period: string; gross_satang: number; net_pay_satang: number; deductions: { code: string; amount_satang: number }[] }[];
  leave_balances?: { year: number; leave_type: string; remaining_days: number; entitled_days?: number; annual?: boolean }[];
  requests: (RequestResult & { kind: Kind; date: string; days?: number; minutes?: number; amount_satang?: number; note?: string; leave_type?: string })[];
  /** Leave and overtime that wait for this person's decision. */
  decisions?: WaitingRequest[];
  /** Kinds of leave besides annual leave; those without days of their own use the annual days. */
  leave_types?: { id: string; name: string; own_days: boolean }[];
}

function formatRequestQuantity(row: EmployeeSummary["requests"][number], th: boolean) {
  const { kind, days, minutes, amount_satang } = row;
  if (kind === "leave" && typeof days === "number" && days >= 0 && Number.isSafeInteger(days * 2)) {
    return `${days} ${th ? "วัน" : days === 1 ? "day" : "days"}`;
  }
  if (kind === "ot" && minutes != null && minutes >= 0 && Number.isSafeInteger(minutes)) {
    return `${minutes} ${th ? "นาที" : minutes === 1 ? "minute" : "minutes"}`;
  }
  if (kind === "expense" && amount_satang != null && amount_satang >= 0 && Number.isSafeInteger(amount_satang)) {
    return formatSatangTHB(amount_satang);
  }
  return "—";
}

// Payroll allows these three deduction codes (payroll.sql).
const DEDUCTION: Record<string, [string, string]> = {
  social_security: ["ประกันสังคม", "Social security"],
  withholding_tax: ["ภาษีหัก", "Withheld"],
  other: ["หักอื่น ๆ", "Other deductions"],
};

// ESS also sends request_rejected without a reason. Only translate known business messages.
const leaveReasons = new Map([
  ["ยังยื่นลาไม่ได้ ประเภทการลานี้ยังไม่เปิดใช้งาน กรุณาติดต่อฝ่ายบุคคล", "This leave type is unavailable. Contact HR."],
  ["ยังยื่นลาไม่ได้ เพราะยังไม่ได้ตั้งวันลาและผู้อนุมัติของคุณสำหรับปีนี้ กรุณาติดต่อฝ่ายบุคคล", "Leave allowance and approver are not set for this year. Contact HR."],
  ["ยังยื่นลาไม่ได้ ระบบปฏิเสธคำขอลานี้ กรุณาตรวจสอบข้อมูลหรือติดต่อฝ่ายบุคคล", "Leave request rejected. Check your details or contact HR."],
  ["ยังยื่นลาไม่ได้ วันลาคงเหลือไม่เพียงพอ", "You have insufficient leave remaining."],
  ["ยังยื่นลาไม่ได้ ช่วงวันที่เลือกไม่มีวันทำงาน กรุณาเลือกวันทำงานอย่างน้อย 1 วัน", "Include at least one working day in your leave dates."],
  ["ยังยื่นลาไม่ได้ วันที่ขอลาอยู่นอกช่วงเวลาการทำงานของคุณ", "The leave dates fall outside your employment period."],
  ["ยังยื่นลาไม่ได้ ข้อมูลคำขอลาไม่ถูกต้อง กรุณาตรวจสอบวันที่และจำนวนวันลา (ห้ามยื่นลาข้ามปีปฏิทิน)", "Check the date and number of days. Leave cannot span calendar years."],
  ["ยังยื่นลาไม่ได้ คำขอลานี้ซ้ำกับคำขอเดิมที่ส่งไปแล้ว กรุณารีเฟรชแล้วลองใหม่", "This leave request was already submitted. Refresh and check My requests."],
]);

/** The server refused and saved nothing, which is certain; any other failure of the server or the network is not. */
function refusal(error: Error, kind: Kind, th: boolean, hasReceipt = false) {
  if (error instanceof HttpError && (error.code === "not_saved" || error.code === "choose_operating_site")) return { message: knownExpenseError(error, th)! };
  if (!(error instanceof HttpError) || error.status >= 500) {
    return { message: th ? "ยังยืนยันผลการส่งไม่ได้ กรุณาตรวจสอบคำขอของฉันก่อนส่งอีกครั้ง" : "Submission unconfirmed. Check My requests before trying again." };
  }
  if (error.status === 401) return { message: th ? "กรุณาเข้าสู่ระบบอีกครั้ง" : "Please sign in again." };
  if (error.status === 404) return { message: th ? "ไม่พบข้อมูลหรือบริการที่ขอ กรุณาลองใหม่ภายหลัง" : "The requested resource is unavailable. Try again later." };
  if (error.status === 429) return { message: th ? "ส่งคำขอบ่อยเกินไป กรุณารอสักครู่แล้วลองใหม่" : "Too many requests. Wait a moment before trying again." };
  if (error.status === 408 || error.status === 409) return { message: th ? "กรุณารีเฟรชและตรวจสอบคำขอของฉันก่อนส่งอีกครั้ง" : "Refresh and check My requests before trying again." };
  if (error.status === 422 && error.code === "approver_not_assigned") {
    return { message: th ? "ยังไม่มีผู้อนุมัติของคุณ กรุณาติดต่อฝ่ายบุคคลให้ตั้งผู้อนุมัติ" : "No approver is assigned to you. Ask HR to set one." };
  }
  if (error.status === 422 && kind === "leave") {
    if (error.code === "employee_record_not_linked") return { message: th ? "ยังไม่ได้ผูกบัญชีกับข้อมูลพนักงาน กรุณาติดต่อฝ่ายบุคคล" : "Your employee record is not linked. Contact HR." };
    if (error.code === "leave_allowance_not_set") return { message: th ? "ยังไม่ได้ตั้งวันลาและผู้อนุมัติสำหรับปีนี้ กรุณาติดต่อฝ่ายบุคคล" : "Leave allowance and approver are not set for this year. Contact HR." };
    if (error.code === "request_rejected") {
      const reason = error.message.replace(/ \(HTTP 422\)$/, "");
      if (reason === "ยังยื่นลาไม่ได้ วันที่ที่เลือกซ้ำซ้อนกับคำขอลาที่มีอยู่แล้ว") {
        return { date: th ? "วันที่ลาซ้ำกับคำขอเดิม กรุณาตรวจสอบคำขอของฉันหรือเลือกวันที่อื่น" : "These dates overlap an existing leave request. Check My requests or choose other dates." };
      }
      const translation = leaveReasons.get(reason);
      if (translation) return { message: th ? reason : translation };
      const balance = /^ยังยื่นลาไม่ได้ (ลาพักร้อน|ลาป่วย|ลากิจ|ลาคลอดบุตร|ลาอุปสมบท) คงเหลือ (\d+(?:\.\d+)?) วัน ไม่พอสำหรับจำนวนวันที่ขอ$/.exec(reason);
      if (balance) return { message: th ? reason : `Insufficient leave. ${valueLabel(balance[1], "en")} remaining: ${balance[2]} days.` };
    }
  }
  if (error.status === 422 && kind === "expense") {
    if (error.code === "expense_receipt_exists") return { message: knownExpenseError(error, th)! };
    if (error.code === "expense_review_required") return { message: th ? "รายการเดิมเปลี่ยนแล้ว ตรวจคำขอของฉันก่อนส่งอีกครั้ง" : "The list changed. Check My requests before sending again." };
    if (error.code === "patient_data_blocked") return { message: th ? "กรอกเฉพาะข้อมูลใบเสร็จ ห้ามใส่ข้อมูลผู้ป่วย" : "Only enter receipt details. Remove patient information." };
    if (hasReceipt) return { message: th
      ? "ส่งคำขอเบิกไม่ได้ กรุณาตรวจสอบวันที่ จำนวนเงิน รหัสเอกสารใบเสร็จ OCR และสถานะคำขอ"
      : "Expense request rejected. Check the date, amount, OCR receipt ID and claim status." };
  }
  const message = {
    leave: th ? "ยื่นลาไม่ได้ กรุณาตรวจสอบวันที่และจำนวนวันลา" : "Leave request rejected. Check the date and number of days.",
    ot: th ? "ส่งคำขอล่วงเวลาไม่ได้ ตรวจวันที่และจำนวนนาทีว่าอยู่ในช่วงที่ฝ่ายบุคคลเปิดรับและไม่เกินเพดานที่กำหนด" : "Overtime request rejected. Check that HR has opened this date for overtime and that the minutes are within the limit.",
    expense: th ? "ส่งคำขอเบิกไม่ได้ กรุณาตรวจสอบวันที่และจำนวนเงิน" : "Expense request rejected. Check the date and amount.",
  };
  return { message: message[kind] };
}

function requestQuantity(kind: Kind, raw: string) {
  if (kind !== "expense") return parseNonNegativeSatangInput(raw);
  // Check grouping before parseBahtInput strips separators, so "1,2" cannot become 12 baht.
  const amount = raw.trim().replace(/^฿\s*|\s*฿$/, "");
  return /^(?:\d+|\d{1,3}(?:,\d{3})+)(?:\.\d{1,2})?$/.test(amount) ? parseBahtInput(amount) : null;
}

export default function SelfServicePage({ chatTask }: { chatTask?: ChatTask } = {}) {
  const access = useAccess();
  const { ready, session } = useAuthSession();
  // An auditor files only their own leave and expense (the server checks the same).
  const kinds: Kind[] = access.auditor ? ["leave", "expense"]
    : (["leave", "ot", "expense"] as const).filter((k) => access.can(k === "expense" ? "expenses" : "leave", "create"));
  if (chatTask === undefined) return <SelfService key={JSON.stringify([session?.org_id, session?.user_id, session?.session_id, session?.operating_site])} kinds={kinds} />;
  if (!ready || !session?.authenticated || !session.org_id?.trim() || !session.user_id?.trim() || !session.session_id?.trim()
    || !access.canPath("/self-service") || (chatTask !== "requests" && !kinds.includes(chatTask))) return null;
  const scope = JSON.stringify([chatTask, session.org_id, session.user_id, session.session_id, session.operating_site]);
  return <SelfService key={scope} scope={scope} chatTask={chatTask} kinds={chatTask === "requests" ? [] : [chatTask]} />;
}

function SelfService({ kinds, chatTask, scope }: { kinds: Kind[]; chatTask?: ChatTask; scope?: string }) {
  const { locale, routeTitle, t } = useI18n();
  const th = locale === "th";
  const access = useAccess();
  const cache = useQueryClient();
  const [kind, setKind] = useState<Kind>(kinds[0] ?? "leave");
  const idPrefix = chatTask ? "ess-chat-" : "ess-";
  const labels = { leave: th ? "ลา" : "Leave", ot: th ? "ล่วงเวลา" : "Overtime", expense: th ? "เบิกค่าใช้จ่าย" : "Expense" };
  const meKey = scope ? ["ess", "me", "chat", scope] : ["ess", "me"];
  const me = useQuery<EmployeeSummary | null>({ queryKey: meKey, queryFn: async ({ signal }) => {
    const data = await fetchStatement<EmployeeSummary>(cache, signal);
    if (!Array.isArray(data?.requests) || data.requests.some(r => !r || !["leave", "ot", "expense"].includes(r.kind)) ||
      (data.expense_reviews != null && (!Array.isArray(data.expense_reviews) || data.expense_reviews.some(r => !r))))
      throw Error(th ? "ข้อมูลคำขอไม่ครบ ลองตรวจอีกครั้ง" : "Incomplete requests. Check again.");
    if (!chatTask) return data;
    // Filter at the query boundary. Payroll and other employees' requests must never reach a chat cache.
    if (chatTask === "requests") return { requests: data.requests };
    const requests = data.requests.filter(r => r.kind === chatTask);
    if (chatTask === "expense") return { requests, expense_reviews: data.expense_reviews };
    if (chatTask === "leave") return { requests, leave_types: data.leave_types, leave_balances: data.leave_balances, approver: data.approver };
    return { requests };
  },
    staleTime: 0, gcTime: 0, refetchOnMount: "always", refetchOnWindowFocus: "always" });
  const blankBill = { vendor: "", document_no: "", category: "" };
  const [draft, setDraft] = useState({ date: "", raw: "", receipt: "", type: "", half: false, ...blankBill });
  const [previousBill, setPreviousBill] = useState<{ date: string; amount: number }>();
  const [newBill, setNewBill] = useState(false);
  const [acknowledged, setReviewed] = useState("");
  const [recheck, setRecheck] = useState<"failed" | "checked">();
  const checkId = useRef(0);
  const [checked, setChecked] = useState(false);
  const dateInput = useRef<HTMLInputElement>(null);
  const quantityInput = useRef<HTMLInputElement>(null);
  const { date, raw } = draft;
  const half = kind === "leave" && draft.half;
  const parsed = new Date(date + "T00:00:00Z");
  const validDate = /^\d{4}-\d\d-\d\d$/.test(date) && !date.startsWith("0000") && parsed.toJSON()?.slice(0, 10) === date;
  const max = kind === "leave" ? 366 : 1440;
  const quantity = half ? 1 : requestQuantity(kind, raw);
  const validQuantity = quantity !== null && quantity > 0 && (kind === "expense" || quantity <= max);
  const field = { leave: "days", ot: "minutes", expense: "amount_satang" }[kind];
  const receipt = kind === "expense" && draft.receipt.trim();
  const manual = kind === "expense" && !receipt;
  const lock = useExpenseLock(date, kind === "expense" ? quantity : null);
  const staleExpenses = kind === "expense" && (!me.isSuccess || me.fetchStatus !== "idle");
  const { matches, token, needsToken } = expenseMatches(kind === "expense" && validDate && validQuantity ? me.data ?? undefined : undefined, date, quantity, lock.review);
  const changedBill = kind === "expense" && previousBill && (date !== previousBill.date || quantity !== previousBill.amount);
  // A timed-out submission can commit after the last empty statement was read.
  const compareBill = matches.length > 0 || lock.review;
  const comparison = compareBill && (!needsToken || token) ? JSON.stringify([token, matches]) : "";
  const reviewNeeded = compareBill && (!comparison || comparison !== acknowledged);
  const reviewed = !reviewNeeded && matches.length ? token : undefined;
  const leaveTypes = me.data?.leave_types ?? [];
  const leaveType = kind === "leave" ? leaveTypes.find((x) => x.id === draft.type) : undefined;
  const request = { kind, date, [field]: quantity, ...(receipt && { receipt_ref: receipt }), ...(leaveType && { leave_type_id: leaveType.id }), ...(half && { half_day: true }) };
  // A manager can return both bills. A changing review token never changes the draft we sent.
  const draftKey = JSON.stringify({ ...request, ...expenseDetails(manual ? draft : undefined, "") });
  const matching = requestFilter(draftKey);
  const pending = useIsMutating(matching) > 0 || lock.pending;
  // Unconfirmed expenses follow the employee across forms. Other outcomes stay with this form.
  const [outcomes, setOutcomes] = useState<Record<string, RequestResult | { message: string }>>({});
  const outcome = lock.unknown ? { message: th ? "ยังยืนยันผลการส่งไม่ได้ อย่าส่งซ้ำ กรุณาตรวจสอบคำขอของฉันก่อน" : "Submission unconfirmed. Do not resend. Check My requests." } : outcomes[draftKey];
  const sent = outcome && "status" in outcome
    ? me.data?.requests?.find(r => r.id === outcome.id && r.kind === kind) ?? outcome : undefined;
  const statusLabel = (type: Kind, status: string) => type === "expense" ? expenseStatusLabel(status, locale) : valueLabel(status, locale);
  const submit = useMutation({
    ...requestMutation,
    networkMode: chatTask || kind === "expense" ? "always" : "online",
    onSuccess: ({ status, id, claim_no }, { key: submitted, finish }) => {
      setOutcomes(prev => ({ ...prev, [submitted]: { status, id, claim_no } }));
      if (!finish) return cache.invalidateQueries({ queryKey: ["ess", "me"] });
    },
    onError: (error, { key: submitted, finish }) => {
      if (error instanceof HttpError && error.code === "expense_review_required") {
        setReviewed("");
        return cache.invalidateQueries({ queryKey: ["ess", "me"] });
      }
      if (finish || refusedForSure(error)) return;
      const { message } = refusal(error, kind, th);
      if (message) setOutcomes(prev => ({ ...prev, [submitted]: { message } }));
    },
  });
  async function recheckExpense() {
    if (!lock.unknown || !quantity || me.isFetching) return;
    submit.reset();
    setReviewed("");
    setRecheck(undefined);
    const id = ++checkId.current;
    const fresh = await me.refetch();
    if (checkId.current !== id || !dateInput.current) return;
    const latest = fresh.isSuccess && fresh.data && fresh.fetchStatus === "idle" && checkedExpenseReview(fresh.data, date, quantity, true);
    if (!latest) {
      setRecheck("failed");
      return;
    }
    if (!lock.finishCheck()) return;
    setRecheck("checked");
    // An open chat form and the full page share the lock but read different subsets.
    const current = cache.getQueryCache().find({ queryKey: meKey });
    void cache.invalidateQueries({ queryKey: ["ess", "me"], predicate: query => query !== current });
  }
  const change = (next: Partial<typeof draft>) => {
    // Field refusals apply only to the uninterrupted draft.
    submit.reset();
    setReviewed("");
    checkId.current++;
    setRecheck(undefined);
    const changed = (next.date !== undefined && next.date !== date) ||
      (next.raw !== undefined && requestQuantity(kind, next.raw) !== quantity);
    if (changed && kind === "expense" && quantity && (pending || lock.unknown)) setPreviousBill({ date, amount: quantity });
    setNewBill(false);
    setDraft(prev => ({ ...prev, receipt: changed && (pending || outcome) ? "" : prev.receipt, ...next }));
  };
  const startNew = () => {
    setOutcomes(prev => {
      const remaining = { ...prev };
      delete remaining[draftKey];
      return remaining;
    });
    setChecked(false);
    change({ date: "", raw: "", receipt: "", type: "", half: false, ...blankBill });
    setPreviousBill(undefined);
    dateInput.current?.focus();
  };
  const problem = submit.error && (kind !== "expense" || refusedForSure(submit.error)) ? refusal(submit.error, kind, th, !!receipt) : undefined;
  const message = outcome && "message" in outcome ? outcome.message : problem?.message;
  const submissionAlert = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    if (submit.isError && message) submissionAlert.current?.scrollIntoView?.({ block: "center" });
  }, [submit.isError, message]);
  const dateError = checked && !validDate ? (th ? "กรุณาระบุวันที่ที่ถูกต้อง" : "Enter a valid date.") : problem?.date;
  const quantityError = checked && !validQuantity && {
    expense: th ? "กรุณาระบุจำนวนเงินมากกว่า 0 บาท ทศนิยมไม่เกิน 2 ตำแหน่ง เช่น 1,250.50" : "Enter a positive baht amount with up to two decimals, e.g. 1,250.50.",
    leave: th ? `กรุณาระบุจำนวนวันลาเป็นจำนวนเต็ม 1 ถึง ${max} วัน` : `Enter a whole number of days from 1 to ${max}.`,
    ot: th ? `กรุณาระบุจำนวนนาทีล่วงเวลาเป็นจำนวนเต็ม 1 ถึง ${max} นาที` : `Enter a whole number of minutes from 1 to ${max}.`,
  }[kind];
  const send = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!kinds.includes(kind) || outcome || pending || cache.isMutating(matching) || reviewNeeded || (changedBill && !newBill)) return;
    if (kind === "expense") {
      // The query may have started a refresh before React repainted the button.
      const live = cache.getQueryState(meKey);
      if (staleExpenses || live?.status !== "success" || live.fetchStatus !== "idle" || live.isInvalidated || live.data !== me.data) return;
    }
    setChecked(true);
    if (!validDate || !validQuantity) {
      (validDate ? quantityInput : dateInput).current?.focus();
      return;
    }
    const body = reviewed ? JSON.stringify({ ...request, ...expenseDetails(manual ? draft : undefined, reviewed) }) : draftKey;
    const finish = kind === "expense" ? lock.reserve() : undefined;
    if (kind === "expense" && !finish) return;
    setRecheck(undefined);
    submit.mutate({ key: draftKey, kind, body, finish }, {
      onError: error => { if (refusal(error, kind, th).date) dateInput.current?.focus(); },
    });
  };
  const yearName = (year: number) => th ? `ปี ${year + 543}` : String(year);
  const thisYear = new Date(Date.now() + 7 * 3600000).getUTCFullYear(); // Bangkok
  const every = me.data?.leave_balances ?? [];
  const balances = every.filter((b) => b.year >= Math.min(thisYear, ...every.map((x) => x.year).sort((x, y) => y - x).slice(0, 1)));
  const ownTypes = leaveTypes.filter((x) => x.own_days);
  const approver = me.data?.approver; // not sent by a fixture server, which then claims nothing is missing
  const noDays = (year: number) => !!approver && !every.some((b) => b.annual && b.year === year);
  const leaveName = (b: typeof every[number]) => valueLabel(b.annual && b.leave_type === "annual" ? "ลาพักร้อน" : b.leave_type, locale);
  const nameOf = (r: EmployeeSummary["requests"][number]) => r.kind === "leave" && (approver || r.leave_type) ? valueLabel(r.leave_type ?? "ลาพักร้อน", locale) : labels[r.kind];
  const missing = !approver || (approver.assigned && !noDays(thisYear)) ? ""
    : approver.assigned ? (th ? `ยังไม่ได้ตั้งวันลาพักร้อน${yearName(thisYear)} ของคุณ` : `Your ${thisYear} annual leave days are not set.`)
    : noDays(thisYear) ? (th ? `ยังไม่ได้ตั้งผู้อนุมัติและวันลาพักร้อน${yearName(thisYear)} ของคุณ` : `Your approver and ${thisYear} annual leave days are not set.`)
    : (th ? "ยังไม่ได้ตั้งผู้อนุมัติของคุณ" : "Your approver is not set.");
  // What this request would use, and who decides it, before it is sent.
  const askYear = validDate ? parsed.getUTCFullYear() : thisYear;
  const pool = every.find((b) => b.year === askYear && (leaveType?.own_days ? b.leave_type === leaveType.name : b.annual));
  const before = kind !== "leave" || !approver ? "" : [
    validDate && validQuantity && !half && quantity > 1 && (th ? `ลาถึง ${formatDateValue(new Date(parsed.getTime() + (quantity - 1) * 86400000).toISOString().slice(0, 10), locale)}`
      : `Until ${formatDateValue(new Date(parsed.getTime() + (quantity - 1) * 86400000).toISOString().slice(0, 10), locale)}`),
    pool ? (th ? `${leaveName(pool)}${yearName(askYear)} เหลือ ${pool.remaining_days} วัน` : `${pool.remaining_days} days of ${askYear} ${leaveName(pool).toLowerCase()} left`)
      : !leaveType?.own_days && (th ? `ยังไม่ได้ตั้งวันลาพักร้อน${yearName(askYear)} แจ้งฝ่ายบุคคลก่อนส่ง` : `No ${askYear} annual leave days are set. Tell HR before you send.`),
    approver.assigned && (approver.name ? (th ? `${approver.name} เป็นผู้อนุมัติ` : `${approver.name} decides`) : (th ? "หัวหน้าของคุณเป็นผู้อนุมัติ" : "Your manager decides")),
  ].filter(Boolean).join(" · ");
  return <section className="min-w-0 space-y-3 [overflow-wrap:anywhere]" data-testid={chatTask && "ess-chat-" + chatTask}>
    {!chatTask && <h1 className="cl-page-title" data-testid="page-title">{routeTitle("self-service")}</h1>}
    {me.data === null ? <p role="alert">{t("readRestricted")}</p> : me.isError && <p role="alert">{chatTask ? t("loadFailed") : me.error.message}</p>}
    {(me.isError || me.data === null) && !me.data && <button type="button" className="cl-btn min-h-11" disabled={me.isFetching} onClick={() => void me.refetch()}>
      {th ? "ลองอีกครั้ง" : "Try again"}</button>}
    {me.isPending && <p role="status">{t("loadingWorkspace")}</p>}
    {me.data && <>
      {!chatTask && <>
      <LeaveDecisions items={me.data.decisions ?? []} />
      <section className="cl-card"><h2>{th ? "วันลาคงเหลือ" : "My leave balances"}</h2>
        {!balances.length && !missing && <p>{t("noRecordsYet")}</p>}
        {balances.map((b) => <p key={b.year + b.leave_type}>{yearName(b.year)} · {leaveName(b)} · {b.remaining_days} {th ? "วัน" : "days"}
          {b.entitled_days !== undefined && <span className="text-[var(--muted-ink)]">{" "}({th ? `ใช้ไป ${b.entitled_days - b.remaining_days} จาก ${b.entitled_days}` : `${b.entitled_days - b.remaining_days} of ${b.entitled_days} used`})</span>}</p>)}
        {balances.some((b) => b.entitled_days !== undefined) && <p className="cl-page-sub">{th ? "วันที่ใช้ไปนับรวมคำขอที่รออนุมัติ" : "Used days include requests still waiting."}</p>}
        {missing && <div className="grid gap-2">
          <p className="m-0"><strong>{missing}</strong>{" "}{th ? "แจ้งฝ่ายบุคคลให้ตั้งให้ ถ้าสาขาไม่มีฝ่ายบุคคล แจ้งเจ้าของหรือผู้ดูแลระบบ" : "Ask HR to set this. If your branch has no HR, ask the owner or an admin."}
            {!!approver?.assigned && ownTypes.length > 0 && (th ? ` ระหว่างนี้ขอ${ownTypes.map((x) => x.name).join(" ")} ได้` : ` You can still ask for ${ownTypes.map((x) => valueLabel(x.name, locale).toLowerCase()).join(" or ")}.`)}</p>
          {access.can("hr", "edit") && <AccessLink to="/hr" hash={approver?.assigned ? "leave-quotas" : "approvers"} className="cl-btn">{th ? "ไปหน้าตั้งค่า" : "Open the setting"}</AccessLink>}
        </div>}
      </section>
      </>}
      {kinds.length > 0 && <form className="cl-card cl-row flex-wrap [&>label]:min-w-0 [&>label]:max-w-full" noValidate onSubmit={send}>
        {chatTask ? <h2 className="basis-full">{labels[kind]}</h2> :
        <label>{th ? "ประเภทคำขอ" : "Request type"} <select className="cl-input min-h-11 min-w-0 max-w-full text-base" value={kind} onChange={(e) => {
          setKind(e.target.value as Kind);
          setChecked(false);
          change({ raw: "", receipt: "", ...blankBill });
          setPreviousBill(undefined);
        }}>
          {kinds.map((k) => <option key={k} value={k}>{labels[k]}</option>)}</select></label>}
        {chatTask === "leave" && missing && <p role="status">{missing} {th ? "กรุณาแจ้งฝ่ายบุคคล" : "Ask HR to set this."}</p>}
        {kind === "leave" && leaveTypes.length > 0 && <label>{th ? "ประเภทการลา" : "Kind of leave"} <select className="cl-input min-h-11 min-w-0 max-w-full text-base" name="leave_type"
          value={leaveType?.id ?? ""} onChange={e => change({ type: e.target.value })}>
          <option value="">{valueLabel("ลาพักร้อน", locale)}</option>
          {leaveTypes.map((x) => <option key={x.id} value={x.id}>{valueLabel(x.name, locale)}{!x.own_days && (th ? " (หักจากวันลาพักร้อน)" : " (uses annual days)")}</option>)}</select></label>}
        <label>{th ? "วันที่" : "Date"} <input className="cl-input min-h-11 min-w-0 max-w-full text-base" type="date" name="date" required
          ref={dateInput} value={date} onChange={e => change({ date: e.target.value })}
          aria-invalid={dateError ? true : undefined} aria-describedby={dateError ? idPrefix + "date-error" : undefined} /></label>
        {!half && <label>{kind === "leave" ? (th ? "จำนวนวัน" : "Days") : kind === "ot" ? (th ? "นาที" : "Minutes") : (th ? "จำนวนเงิน (บาท)" : "Amount (baht)")}{" "}
          <input key={kind} className="cl-input min-h-11 min-w-0 max-w-full text-base" name="quantity" required
            {...(kind === "expense" ? { inputMode: "decimal" } as const : { type: "number", min: 1, max, step: 1 })}
            ref={quantityInput} value={raw} onChange={e => change({ raw: e.target.value })}
            aria-invalid={quantityError ? true : undefined} aria-describedby={quantityError ? idPrefix + "quantity-error" : undefined} /></label>}
        {kind === "leave" && <label className="flex min-h-[44px] items-center gap-2"><input type="checkbox" className="size-5 shrink-0" name="half_day" checked={half} onChange={e => change({ half: e.target.checked })} />{th ? "ลาครึ่งวัน" : "Half a day"}</label>}
        {manual && !access.auditor && <div className="grid min-w-0 basis-full gap-2 sm:grid-cols-3">
          {([
            ["vendor", th ? "ผู้ขาย" : "Seller", 200],
            ["document_no", th ? "เลขที่ใบเสร็จ" : "Receipt number", 64],
            ["category", th ? "รายละเอียดค่าใช้จ่าย" : "Expense description", 120],
          ] as const).map(([name, label, maxLength]) => <label key={name} className="grid min-w-0 gap-1">{label}
            <input className="cl-input min-h-11 min-w-0 max-w-full text-base" name={name} maxLength={maxLength}
              value={draft[name]} onChange={e => change({[name]: e.target.value})} /></label>)}
          <p className="m-0 text-sm sm:col-span-3">{th ? "กรอกตามใบเสร็จถ้ามี ห้ามใส่ข้อมูลผู้ป่วย" : "Fill in receipt details if available. Do not enter patient information."}</p>
        </div>}
        {!outcome && compareBill && <section className="cl-card min-w-0 basis-full">
          {matches.length > 0 ? <>
            <strong>{th ? "พบใบเบิกที่วันและยอดเงินตรงกัน" : "Claims with the same date and amount"}</strong>
            {matches.map(m => <MatchingClaim key={m.id} claim={m} />)}
            <p className="m-0">{th ? "เทียบผู้ขายและเลขที่ใบเสร็จกับต้นฉบับก่อนส่ง ระวังเลขที่เหมือนหรือใกล้เคียงกัน" : "Check the seller and receipt number against the originals, especially if the numbers look alike."}</p>
          </> : <strong>{th ? "ยังไม่พบใบเดิม ระบบอาจกำลังบันทึกอยู่ ตรวจคำขอของฉันก่อนส่งอีกครั้ง"
            : "The earlier claim is not listed yet and may still be saving. Check My requests before sending again."}</strong>}
          {comparison ? <label className="flex min-h-11 items-center gap-2">
            <input type="checkbox" name="separate_bill" className="size-5 shrink-0" checked={!reviewNeeded} disabled={staleExpenses}
              onChange={e => { submit.reset(); setReviewed(e.target.checked ? comparison : ""); }} />
            {!matches.length && !receipt
              ? retryExpenseConfirmation(th)
              : receipt && lock.review
              ? th ? "ตรวจฉบับร่างที่ผูกไว้แล้ว ไม่ซ้ำกับใบที่รออนุมัติ อนุมัติแล้ว หรือจ่ายแล้ว" : "I checked that the linked draft differs from any pending, approved or paid claim."
              : th ? "ตรวจแล้วว่าเป็นคนละใบเสร็จ" : "I checked that this is a different receipt"}
          </label> : <>
            <p role="alert">{th ? "อัปเดตคำขอก่อนส่งอีกครั้ง" : "Refresh requests before sending again."}</p>
            {chatTask && !staleExpenses && <button type="button" className="cl-btn min-h-11" disabled={me.isFetching}
              onClick={() => void me.refetch()}>{th ? "อัปเดตคำขอ" : "Refresh requests"}</button>}
          </>}
        </section>}
        {kind === "expense" && <div className="min-w-0 basis-full space-y-1">
          <label>{th ? "รหัสเอกสารใบเสร็จ OCR" : "OCR receipt ID"} <input className="cl-input min-h-11 min-w-0 max-w-full text-base" name="receipt_ref"
            aria-describedby={idPrefix + "receipt-help"} value={draft.receipt} onChange={e => change({ receipt: e.target.value })} /></label>
          <p id={idPrefix + "receipt-help"} className="max-w-prose text-sm leading-relaxed text-[var(--muted-ink)]">{th
            ? "ไม่จำเป็นต้องกรอก เว้นว่างเพื่อสร้างคำขอเบิกใหม่ หากคำขอเดิมรอดำเนินการ ให้ดูที่คำขอของฉัน อย่าส่งซ้ำหรือสร้างคำขอใหม่ ใช้ช่องนี้เพื่อส่งเฉพาะฉบับร่างของคุณ กรอกรหัสเอกสาร OCR ของใบเสร็จที่คุณยืนยันและผูกกับฉบับร่าง วันที่และยอดเงินต้องตรงกัน หากไม่พบรหัส ให้ถามฝ่ายการเงินก่อนส่งเพื่อป้องกันการเบิกซ้ำ"
            : "Optional. Leaving this blank creates a new claim. If your existing claim is pending, check My requests. Don’t resubmit or create another claim. Use this field only to submit your own draft. Enter the linked OCR document ID for the receipt you confirmed. Date and amount must match. Missing ID? Ask Finance before submitting to avoid a duplicate."}</p>
        </div>}
        {kind === "expense" && !outcome && <ExpenseApprover />}
        {before && !outcome && <p className="m-0 basis-full" data-testid="leave-before">{before}</p>}
        {changedBill && !pending && !outcome && <label className="flex min-h-11 basis-full items-center gap-2">
          <input type="checkbox" name="new_bill" className="size-5 shrink-0" checked={newBill} onChange={e => setNewBill(e.target.checked)} />
          {th ? `ยังไม่ทราบผลตอนแก้ใบเดิม ${formatSatangTHB(previousBill.amount)} วันที่ ${previousBill.date} ตรวจคำขอเดิมก่อน ติ๊กเพื่อยืนยันว่านี่เป็นคนละใบ`
            : `The result was unknown when you edited the claim for ${formatSatangTHB(previousBill.amount)} on ${previousBill.date}. Check My requests first. I confirm this is a different receipt.`}
        </label>}
        <button className="cl-btn cl-btn-primary" disabled={pending || !!outcome || reviewNeeded || staleExpenses || (changedBill && !newBill)}>{pending ? (th ? "กำลังส่งคำขอ" : "Sending request") : (th ? "ส่งคำขอ" : "Submit request")}</button>
        {staleExpenses && !outcome && <p role="status">{me.isFetching
          ? th ? "กำลังตรวจรายการล่าสุด รอก่อนส่ง" : "Checking the latest requests. Wait before sending."
          : th ? "อัปเดตคำขอก่อนส่งใบเบิก" : "Refresh requests before sending your claim."}
          {chatTask && !me.isFetching && <button type="button" className="cl-btn min-h-11"
            onClick={() => void me.refetch()}>{th ? "อัปเดตคำขอ" : "Refresh requests"}</button>}
        </p>}
        {dateError && <p role="alert" id={idPrefix + "date-error"}>{dateError}</p>}
        {quantityError && <p role="alert" id={idPrefix + "quantity-error"}>{quantityError}</p>}
        {message && <p ref={submissionAlert} role="alert">{submit.error instanceof HttpError && submit.error.status === 403 ? t("saveRestricted") : message}</p>}
        {lock.unknown && <>
          <button type="button" className="cl-btn min-h-11" data-testid="ess-expense-recheck" disabled={me.isFetching}
            onClick={() => void recheckExpense()}>{th ? "ตรวจคำขออีกครั้ง" : "Recheck requests"}</button>
          {recheck === "failed" && <p role="alert">{th ? "ยังตรวจรายการไม่ได้ ลองตรวจอีกครั้ง" : "Could not verify requests. Check again."}</p>}
        </>}
        {recheck === "checked" && !outcome && <p role="status">{recheckNotice(matches.length > 0, th)}</p>}
        {!chatTask && <SetApproverLink error={submit.error} />}
        {sent && <p role="status"><strong>{th ? "ส่งคำขอแล้ว" : "Request sent"}</strong> · {statusLabel(kind, sent.status)}
          {kind === "expense" && <> · <ClaimReference id={sent.id} claim_no={sent.claim_no} link={!chatTask} /></>}
        </p>}
        {outcome && !pending && <button type="button" className="cl-btn" onClick={startNew}>{th ? "เริ่มคำขอใหม่" : "Start a new request"}</button>}
      </form>}
      {(!chatTask || chatTask === "requests") && <section className="cl-card"><div className="cl-row flex-wrap justify-between"><h2>{th ? "คำขอของฉัน" : "My requests"}</h2>
        <button type="button" className="cl-btn min-h-11" disabled={me.isFetching} onClick={() => void me.refetch()}>{th ? "อัปเดตคำขอ" : "Refresh requests"}</button></div>
        {!me.data.requests?.length && <p>{t("noRecordsYet")}</p>}
        {me.data.requests?.map((r) => <p key={r.kind + r.id}>{nameOf(r)} · {formatDateValue(r.date, locale)} · {statusLabel(r.kind, r.status)}
          {" · "}<span className="inline-block whitespace-nowrap tabular-nums">{formatRequestQuantity(r, th)}</span>
          {r.kind === "expense" && <> · <ClaimReference id={r.id} claim_no={r.claim_no} link={!chatTask} /></>}
          {r.note && <><br />{th ? "เหตุผล: " : "Reason: "}{r.note}</>}
          {!chatTask && r.kind !== "expense" && r.status === "PENDING" && !access.auditor && <><br /><CancelRequest kind={r.kind} id={r.id} label={`${nameOf(r)} ${formatDateValue(r.date, locale)}`} /></>}
        </p>)}
      </section>}
      {!chatTask && <section className="cl-card"><h2>{th ? "สลิปเงินเดือนของฉัน" : "My payslips"}</h2>
        {!me.data.payslips?.length && <p>{t("noRecordsYet")}</p>}
        {me.data.payslips?.map((p) => <article key={p.period} className="grid gap-3 border-t border-[var(--border)] py-4 tabular-nums lg:grid-cols-[7rem_minmax(0,1fr)]">
          <h3 className="font-semibold"><time dateTime={p.period}>{formatDateValue(p.period, locale, true)}</time></h3>
          <dl className="grid min-w-0 gap-3 lg:grid-cols-[1fr_2fr_1fr] lg:gap-6">
            <div className="flex min-w-0 flex-wrap justify-between gap-x-2 lg:block lg:text-right">
              <dt>{th ? "รายได้" : "Gross"}</dt> <dd className="ml-auto min-w-0 text-right">{formatBaht(p.gross_satang)}</dd>
            </div>
            <div className="min-w-0">
              <dt>{th ? "รายการหัก" : "Deductions"}</dt>
              <dd>{p.deductions.length ? <ul className="space-y-1">
                {p.deductions.map((d) => <li key={d.code} className="flex flex-wrap justify-between gap-x-2">
                  <span className="min-w-0">{DEDUCTION[d.code]?.[th ? 0 : 1] ?? valueLabel(d.code, locale)}</span> <span className="ml-auto min-w-0 text-right">{formatBaht(d.amount_satang)}</span>
                </li>)}
              </ul> : <span className="block text-right">—</span>}</dd>
            </div>
            <div className="flex min-w-0 flex-wrap justify-between gap-x-2 font-semibold lg:block lg:text-right">
              <dt>{th ? "สุทธิ" : "Net pay"}</dt> <dd className="ml-auto min-w-0 text-right">{formatBaht(p.net_pay_satang)}</dd>
            </div>
          </dl>
        </article>)}
      </section>}
    </>}
  </section>;
}
