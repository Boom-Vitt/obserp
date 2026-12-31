import { useMutation, useMutationState, useQuery, useQueryClient, type Mutation } from "@tanstack/react-query";
import { useEffect, useLayoutEffect, useRef, useState, type DragEvent } from "react";
import { Link, useSearch } from "@tanstack/react-router";
import {
  AlertTriangle,
  Database,
  Receipt,
  ScanLine,
  Camera,
  ShieldAlert,
  Sparkles,
  Trash2,
  Upload,
} from "lucide-react";
import { Can, useAccess, useAuthSession } from "../AuthGate";
import { useToast } from "../ToastProvider";
import { fetchJSON, HttpError } from "../../lib/api";
import { refusedForSure } from "../../lib/essExpense";
import { ExpenseApprover } from "../ExpenseApprover";
import { RepeatReceipt } from "../RepeatReceipt";
import { expenseErrorText, fetchSeenBefore, knownExpenseError, ocrExpenseBody, submitExpenseClaim, unreadParts, unreadText } from "../../lib/expenseClaim";
import { SetApproverLink } from "../SetApproverLink";
import { aiQueueLine, useAiQueue } from "./aiQueue";
import { AI_HOME_QUERY_KEY, OCR_HISTORY_QUERY_KEY, refreshOcrQueue } from "../../lib/aiHome";
import { useI18n } from "../../lib/i18n";
import { formatDateValue } from "../../lib/labels";
import { formatSatangTHB } from "../../lib/money";
import { holdReload } from "../../lib/servedBuild";
import {
  deleteOCRHistory,
  fetchOCREngines,
  fetchOCRHistoryItem,
  isPersonalScanId,
  listOCRHistory,
  localRuntimeLabel,
  scanOCR,
  SCAN_FAILED_TH,
  type OCRScanResult,
} from "./streamClient";
import { OfficeScanNotice, OutputEditor, scanForReview, TemplatePicker, templates, type OutputDraft, type OutputTemplate } from "./OcrTemplates";
import { ATTACH_ACCEPT, prepareAttachment, refusalText, scanPdf, type PreparedAttachment } from "./attachments";
import { findSavedDigitalDocumentByScanId, saveOcrToDigitalDb } from "./ocrDigitalDb";
import { refreshAfterChange } from "../../lib/refreshAfterChange";

function bahtStringToSatang(raw: string): number | null {
  const clean = raw.replaceAll(",", "").replaceAll("฿", "").trim();
  if (!clean) return null;
  if (!/^\d+(?:\.\d{1,2})?$/.test(clean)) return null;
  const [whole, dec = ""] = clean.split(".");
  const satang = Number(whole) * 100 + Number(dec.padEnd(2, "0"));
  return Number.isSafeInteger(satang) && satang >= 0 ? satang : null;
}

// Template extraction preserves the printed spelling. Mirror PrintedMoneySatang only for display.
function printedDigits(raw: string) {
  return raw.trim().replace(/[๐-๙]/g, (digit) => String(digit.charCodeAt(0) - "๐".charCodeAt(0)));
}

function printedSatang(raw: string) {
  if (raw.length > 40) return null;
  const amount = printedDigits(raw).replace(/^(?:฿|THB)\s*|\s*(?:฿|บาท|THB)$/gi, "");
  if (!/^(?:\d+|[1-9]\d{0,2}(?:,\d{3})+)(?:\.\d{1,2}|\.-)?$/.test(amount)) return null;
  return bahtStringToSatang(amount.replace(/\.-$/, ""));
}

// Compare with the ISO input, never let Date.parse guess a month/day order or roll over a bad day.
function matchesPrintedDate(raw: string, iso: string) {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(iso)) return false;
  const [year, month, day] = iso.split("-").map(Number);
  const date = new Date(Date.UTC(year, month - 1, day));
  if (year < 1900 || year > 2200 || date.toISOString().slice(0, 10) !== iso) return false;
  const text = printedDigits(raw);
  if (text === iso || text === `${year + 543}${iso.slice(4)}`) return true;
  const numeric = /^(\d{1,2})([/.-])(\d{1,2})\2(\d{4})$/.exec(text);
  if (numeric) {
    // PrintedDate declines ambiguous Gregorian dates, but Buddhist years indicate Thai day-first order.
    return Number(numeric[1]) === day && Number(numeric[3]) === month &&
      (Number(numeric[4]) === year + 543 || (Number(numeric[4]) === year && (day > 12 || day === month)));
  }
  const named = /^(\d{1,2})\s+([^\s,]+),?\s+(\d{4})$/.exec(text);
  if (!named || Number(named[1]) !== day || ![year, year + 543].includes(Number(named[3]))) return false;
  const name = named[2].toLowerCase().replaceAll(".", "");
  return ["th-TH", "en-GB"].some((locale) => (["short", "long"] as const).some((length) =>
    date.toLocaleString(locale, { month: length, timeZone: "UTC" }).toLowerCase().replaceAll(".", "") === name));
}

function satangToBahtEdit(satang: number | null | undefined): string {
  if (typeof satang !== "number" || !Number.isFinite(satang)) return "";
  const abs = Math.abs(Math.trunc(satang));
  return `${Math.floor(abs / 100)}.${String(abs % 100).padStart(2, "0")}`;
}

// Only compare a simple THB sum. Leave printed adjustments, mixed bases and withholding to CheckAmounts.
function amountAdvice(scan: OCRScanResult | null, subtotalText: string, vatText: string, totalText: string, th: boolean) {
  if (!scan) return;
  const { currency, whtSatang, lineItems } = scan.fields ?? {};
  if ((currency != null && currency !== "THB") || whtSatang) return;
  const adjustments = /discount|ส่วนลด|service\s*charge|เซอร์วิสชาร์จ|ค่าบริการ\s*\(?[0-9๐-๙.]+\s*%/i;
  const otherBases = /WHT|withholding|ณ\s*ที่จ่าย|VATable|(?:มูลค่า|ยอด)ที่(?:ต้อง)?เสียภาษี/i;
  if (adjustments.test(scan.raw_text) || otherBases.test(scan.raw_text)) return;
  const subtotal = bahtStringToSatang(subtotalText);
  const vat = bahtStringToSatang(vatText);
  const total = bahtStringToSatang(totalText);
  if (subtotal == null || vat == null || total == null || !Number.isSafeInteger(subtotal + vat)) return;
  // localai/ocr_validate.go allows one satang per line, cash rounding and a VAT-inclusive subtotal.
  const cash = total % 100 === 0 ? 99 : total % 25 === 0 ? 24 : 0;
  const slack = Math.max(1, lineItems?.length ?? 0) + cash;
  if (Math.abs(subtotal - total) <= slack || Math.abs(subtotal + vat - total) <= slack) return;
  const sum = formatSatangTHB(subtotal + vat);
  const entered = formatSatangTHB(total);
  return th
    ? `ยอดก่อนภาษีบวก VAT ได้ ${sum} แต่ยอดรวมที่กรอกคือ ${entered} โปรดตรวจยอดและรายการปรับปรุงกับต้นฉบับ`
    : `Subtotal plus VAT is ${sum}. The entered total is ${entered}. Check the amounts and any adjustments against the original.`;
}

// The server's refusal text when it gave one; otherwise one line with a next step, never a raw error.
export function scanErrorText(err: unknown, th: boolean, step: "scan" | "file"): string {
  const refused = refusalText(err, th);
  if (refused) return refused;
  if (step === "file") return th ? "เปิดไฟล์นี้ไม่ได้ ลองเลือกไฟล์รูปภาพหรือ PDF อื่น" : "Could not open this file. Choose another image or PDF.";
  return th ? SCAN_FAILED_TH : "Scan failed. Try again, or tell your administrator if it keeps failing.";
}

// The first scan after an idle release reloads the models (22-34 s); past 10 s say so instead of a silent wait.
// `scan` is the running scan's number (null when none), so a newer scan restarts the 10 s.
// A scan waiting for its AI seat shows the server's queue place or busy line at once instead.
export function ScanWaitLine({ scan, th }: { scan: number | null; th: boolean }) {
  const [slow, setSlow] = useState(false);
  const queue = aiQueueLine(useAiQueue(scan !== null), th);
  useEffect(() => {
    if (scan === null) return;
    const timer = setTimeout(() => setSlow(true), 10_000);
    return () => {
      clearTimeout(timer);
      setSlow(false);
    };
  }, [scan]);
  if (!queue && !slow) return null;
  return (
    <span className="cl-page-sub text-xs" role="status">
      {queue ?? (th ? "กำลังเตรียมโมเดล อาจใช้เวลาสักครู่" : "Preparing the model; this can take a moment.")}
    </span>
  );
}

// Flags on values with no input on this form (the reason still shows; the person can only confirm them).
const OTHER_FLAG_LABELS: Record<string, [th: string, en: string]> = {
  citizenId: ["เลขประจำตัวประชาชน", "Citizen ID"],
  hn: ["HN", "HN"],
  an: ["AN", "AN"],
  whtSatang: ["ภาษีหัก ณ ที่จ่าย", "Withholding tax"],
};

// Only exact, fixed messages from localai/ocr.go, localai/ocr_fields.go and ai_ocr.go.
// Keep unfamiliar messages from stored scans verbatim.
const OCR_WARNINGS_TH = new Map([
  ["Unverified local AI transcription, not a confidence score. Compare every field with the original; unreadable or ambiguous values stay unknown. Extraction does not save, approve or post anything.",
    "ข้อความที่ AI ในเครื่องถอดได้ยังไม่ได้ตรวจสอบ ไม่ใช่คะแนนความมั่นใจ โปรดเทียบทุกช่องกับต้นฉบับ ค่าที่อ่านไม่ออกหรือกำกวมจะยังไม่ระบุ การดึงข้อมูลนี้ไม่ได้บันทึก อนุมัติ หรือลงบัญชีรายการใด"],
  ["VAT is transcribed only, not calculated or certified. Verify tax invoice eligibility, rate, discounts and totals manually.",
    "VAT เป็นเพียงค่าที่ถอดจากเอกสาร ไม่ได้คำนวณหรือรับรอง โปรดตรวจว่าใบกำกับภาษีเข้าเกณฑ์หรือไม่ รวมทั้งตรวจอัตราภาษี ส่วนลด และยอดรวมด้วยตนเอง"],
  ["VAT differs from 7% of subtotal. Review the applicable rate and original amounts.",
    "VAT ไม่ตรงกับ 7% ของยอดก่อนภาษี โปรดตรวจอัตราที่ใช้และยอดเงินในต้นฉบับ"],
  ["Subtotal plus VAT differs from total. Review discounts and other charges.",
    "ยอดก่อนภาษีบวก VAT ไม่ตรงกับยอดรวม โปรดตรวจส่วนลดและค่าใช้จ่ายอื่น"],
  ["Subtotal + VAT does not equal total exactly in satang; subtotal/VAT left unknown. Check discounts and other charges manually.",
    "ยอดก่อนภาษีบวก VAT ไม่เท่ากับยอดรวมเมื่อเทียบถึงหน่วยสตางค์ จึงไม่ระบุยอดก่อนภาษีและ VAT โปรดตรวจส่วนลดและค่าใช้จ่ายอื่นด้วยตนเอง"],
  ["VAT cannot be checked against a valid total; left unknown.",
    "ไม่สามารถตรวจ VAT เทียบกับยอดรวมที่ถูกต้องได้ จึงไม่ระบุ VAT"],
  ["Total must be above zero; left unknown.",
    "ยอดรวมต้องมากกว่า 0 จึงยังไม่ระบุยอดรวม"],
  ["Foreign or mixed currency found; monetary fields left unknown. THB conversion is never inferred.",
    "พบเงินตราต่างประเทศหรือหลายสกุลเงิน จึงไม่ระบุจำนวนเงินในช่องต่าง ๆ ระบบไม่คาดเดาการแปลงเป็นเงินบาท"],
  ["Line items do not add up to the subtotal. Check each row and any discount against the original.",
    "ผลรวมของรายการไม่ตรงกับยอดก่อนภาษี โปรดตรวจแต่ละรายการและส่วนลดที่มีกับต้นฉบับ"],
  ["Tax ID checksum failed. Compare all thirteen digits with the original.",
    "เลขประจำตัวผู้เสียภาษีไม่ผ่านการตรวจเช็กซัม โปรดเทียบทั้ง 13 หลักกับต้นฉบับ"],
  ["A citizen ID on this page fails its checksum. Compare all thirteen digits with the original.",
    "เลขประจำตัวประชาชนในหน้านี้ไม่ผ่านการตรวจเช็กซัม โปรดเทียบทั้ง 13 หลักกับต้นฉบับ"],
  ["Thai digits are printed on this page. Local OCR often misreads them or rewrites them as wrong Arabic digits; check every ID, date and amount against the original.",
    "หน้านี้มีเลขไทยพิมพ์อยู่ OCR ในเครื่องมักอ่านผิดหรือแปลงเป็นเลขอารบิกผิดตัว โปรดตรวจรหัส วันที่ และจำนวนเงินทุกรายการกับต้นฉบับ"],
  ["Date is invalid or day/month order is ambiguous; left unknown.",
    "วันที่ไม่ถูกต้องหรือลำดับวันกับเดือนไม่ชัดเจน จึงไม่ระบุวันที่"],
  ["Total repeats the printed VAT without its own label; left unknown.",
    "ยอดรวมซ้ำกับ VAT และไม่มีป้ายกำกับ จึงไม่ระบุยอดรวม"],
  ["Structured fields could not be read; use the source text and enter fields manually.",
    "อ่านข้อมูลที่แยกเป็นช่องไม่ได้ โปรดดูข้อความต้นฉบับแล้วกรอกข้อมูลด้วยตนเอง"],
  ["Structured fields did not match the review schema; enter fields manually.",
    "ข้อมูลที่แยกเป็นช่องไม่ตรงกับรูปแบบที่ใช้ตรวจทาน โปรดกรอกข้อมูลด้วยตนเอง"],
  ["No readable text was found in this image. Retake the photo with the whole document in focus and good light, or enter the values manually.",
    "ไม่พบข้อความที่อ่านได้ในภาพนี้ โปรดถ่ายภาพใหม่ให้เห็นเอกสารทั้งฉบับชัดเจนในที่ที่มีแสงเพียงพอ หรือกรอกข้อมูลด้วยตนเอง"],
  ["Prompt-injection patterns detected inside untrusted OCR text; ledger actions remain strictly locked for human review.",
    "พบรูปแบบการแทรกคำสั่งในข้อความ OCR ที่ไม่น่าเชื่อถือ การดำเนินการทางบัญชียังถูกล็อกไว้เพื่อให้คนตรวจสอบ"],
]);

function warningTH(w: string) {
  if (/^Vision model .* could not read this image;/.test(w)) return "โมเดล AI อ่านภาพนี้ไม่ได้ จึงใช้ตัวอ่านข้อความสำรอง โปรดตรวจทุกช่อง";
  const key = /^(\w+): unsupported by the extracted source; left unknown\.$/.exec(w)?.[1];
  if (key) return `ไม่พบ${FIELD_TH[key] ?? "ค่าบางช่อง"}ในข้อความที่อ่านได้ จึงไม่ระบุ`;
  return OCR_WARNINGS_TH.get(w) ?? w;
}
const FIELD_TH: Record<string, string> = {
  vendor: "ผู้ขาย", taxId: "เลขผู้เสียภาษี", date: "วันที่", documentNumber: "เลขที่เอกสาร", subtotalSatang: "ยอดก่อนภาษี", vatSatang: "VAT", totalSatang: "ยอดรวม", currency: "สกุลเงิน",
};

/** The scan model writes a table as LaTeX; a person reads its rows. Any other text stays as read. */
export function plainScanText(text: string): string {
  return text.replace(/\\begin\{tabular\}(?:\{[^}\n]*\})?([\s\S]*?)\\end\{tabular\}/g, (_, rows: string) => rows
    .replace(/\\hline/g, "").replace(/\\multicolumn\{\d+\}\{[^}]*\}\{([^}]*)\}/g, "$1")
    .split(/\\\\|\n/).map((row) => row.split(/(?<!\\)&/).map((cell) => cell.trim()).filter(Boolean).join("  ")).filter(Boolean).join("\n").replace(/\\([&%$#_])/g, "$1"));
}

function vendorMatchesBuyer(scan: OCRScanResult) {
  const names = [scan.fields?.vendor, scan.extracted_fields?.find(field => field.key === "vendor")?.value]
    .map(name => name?.trim().toLowerCase()).filter(Boolean);
  return names.length > 0 && scan.raw_text?.split(/\r?\n/).some(line => {
    const match = line.trim().match(/^(?:ชื่อ)?(?:ผู้ซื้อ|ลูกค้า|buyer|customer|client|bill to)(?:\s*[:：]\s*|\s+)(.+)$/i);
    return match && names.includes(match[1].trim().toLowerCase());
  });
}

// A delete can finish after the editor has closed and reopened in the same session.
const scanRemoved = new Set<(scope: string, id: string) => void>();

export default function OcrWorkbenchPanel({ selectedScan }: { selectedScan?: string } = {}) {
  const { ready, session } = useAuthSession();
  const { scan } = useSearch({ strict: false }) as { scan?: unknown };
  const id = selectedScan ?? (typeof scan === "string" ? scan : "");
  const scope = JSON.stringify([ready, session?.authenticated, session?.session_id, session?.org_id, session?.user_id, session?.operating_site]);
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    if (!id) return;
    const reopen = (event: Event) => {
      if ((event as CustomEvent).detail === id) setRevision(n => n + 1);
    };
    window.addEventListener("obserp:open-chat-scan", reopen);
    return () => window.removeEventListener("obserp:open-chat-scan", reopen);
  }, [id]);
  const { locale } = useI18n();
  const direct = isPersonalScanId(id);
  return <>
    {direct && !selectedScan && <Link className="cl-btn mb-2 min-h-11" to="/ocr" search={{}}>
      {locale === "th" ? "ไปหน้าสแกนเอกสาร" : "Go to document scanner"}
    </Link>}
    <OcrEditor key={JSON.stringify([scope, session?.role, session?.permissions, id, revision])} openScan={id} scope={scope} fromLookup={!!selectedScan || direct} />
  </>;
}

function OcrEditor({ openScan, scope, fromLookup }: { openScan: string; scope: string; fromLookup: boolean }) {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const { ready, session } = useAuthSession();
  const mayClaim = useAccess().can("expenses", "create");
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const fileInputRef = useRef<HTMLInputElement>(null);
  const cameraRef = useRef<HTMLInputElement>(null);

  const [template, setTemplate] = useState(templates[0]);
  const [resultTemplate, setResultTemplate] = useState(templates[0]);
  const [outputDraft, setOutputDraft] = useState<OutputDraft>();
  const modeLabels = {
    accounting: th ? "ใบเสร็จ / ใบกำกับภาษี" : "Accounting / Tax Invoice",
    payment_slip: th ? "สลิปโอนเงินธนาคาร / PromptPay" : "Payment Slip / Transfer",
    general: th ? "เอกสารทั่วไป (ข้อความอย่างเดียว)" : "General Document",
  };
  const [mode, setMode] = useState<keyof typeof modeLabels>("accounting");
  // The picked file's name, for this screen only: what is sent or saved names the shown scan by its own screened filename (D3e).
  const [filename, setFilename] = useState("");
  // Every page image as read, each with the page as attached when preparation straightened or lifted it, so the
  // reviewer can compare. A single reviewed picture can also accompany an expense.
  const [previews, setPreviews] = useState<Array<{ image: string; original?: string }>>([]);
  // The one picture a scan read, kept with the claim. A scan of several pages or of a PDF's text has none.
  const [picture, setPicture] = useState("");
  const [showOriginal, setShowOriginal] = useState(false);
  const [dragging, setDragging] = useState(false);

  const [scanResult, setScanResult] = useState<OCRScanResult | null>(null);
  const selectedId = useRef("");
  // Every opening resets the editor. Only stored scans can be revisited across openings.
  const [opening, setOpening] = useState(0);
  const scanKey = scanResult?.id || opening;
  const [scanError, setScanError] = useState<string | null>(null);
  const [humanConfirmed, setHumanConfirmed] = useState(false);

  // Editable draft fields
  const [vendor, setVendor] = useState("");
  const [category, setCategory] = useState("");
  const [taxId, setTaxId] = useState("");
  const [date, setDate] = useState("");
  const [docNo, setDocNo] = useState("");
  const [subtotalBaht, setSubtotalBaht] = useState("");
  const [vatBaht, setVatBaht] = useState("");
  const [totalBaht, setTotalBaht] = useState("");
  const [rawText, setRawText] = useState("");

  const advice = amountAdvice(scanResult, subtotalBaht, vatBaht, totalBaht, th);
  // Compare only the template keys with a known accounting equivalent. Neither editor owns the other.
  const reviewed: Record<string, string> = {
    vendor, date, tax_id: taxId, invoice_no: docNo, doc_no: docNo,
    subtotal: subtotalBaht, vat: vatBaht, total: totalBaht, grand_total: totalBaht,
  };
  function differsFromReview(key: string, value: string) {
    if (!Object.hasOwn(reviewed, key) || reviewed[key].trim() === value.trim()) return false;
    if (key === "date") return !matchesPrintedDate(value, date);
    if (!["subtotal", "vat", "total", "grand_total"].includes(key)) return true;
    const currency = scanResult?.fields?.currency;
    if (currency && currency !== "THB" && /฿|THB|บาท/i.test(value + reviewed[key])) return true;
    const satang = printedSatang(value);
    return satang == null || satang !== printedSatang(reviewed[key]);
  }

  // Rule-check flags from the scan: each is handled once confirmed, or once its value differs from the flagged one.
  // A confirmation keeps the value it was given and lapses when the field is edited afterwards.
  const receipt = {
    spentOn: date, taxId: taxId.trim(), subtotalSatang: bahtStringToSatang(subtotalBaht),
    vatSatang: bahtStringToSatang(vatBaht), totalSatang: bahtStringToSatang(totalBaht),
  };
  const [refusal, setRefusal] = useState<{ scanId?: string; receipt: typeof receipt; fields: Record<string, string> }>();
  // PendingFlags checks the amounts together. Editing a date cannot clear a VAT refusal, or vice versa.
  function appliesToReceipt(key: string, sent: typeof receipt) {
    if (key === "date") return sent.spentOn === receipt.spentOn;
    if (key === "taxId") return sent.taxId === receipt.taxId;
    if (!["subtotalSatang", "vatSatang", "totalSatang"].includes(key)) return true;
    return sent.subtotalSatang === receipt.subtotalSatang && sent.vatSatang === receipt.vatSatang && sent.totalSatang === receipt.totalSatang;
  }
  const refused = refusal?.scanId === scanKey
    ? Object.fromEntries(Object.entries(refusal.fields).filter(([key]) => appliesToReceipt(key, refusal.receipt)))
    : {};
  // Reopening still requires the scan's original checks, even if an earlier submission confirmed them.
  const flags = { ...scanResult?.field_flags, ...refused };
  const [confirmedFlags, setConfirmedFlags] = useState<Record<string, string>>({});
  const [flaggedValues, setFlaggedValues] = useState<Record<string, string>>({});
  const flagValues: Record<string, string> = { date, taxId, subtotalSatang: subtotalBaht, vatSatang: vatBaht, totalSatang: totalBaht };
  const confirmed = (key: string) => key in confirmedFlags && confirmedFlags[key] === (flagValues[key] ?? "");
  const flagHandled = (key: string) => confirmed(key) || (!refused[key] && key in flagValues && flagValues[key] !== flaggedValues[key]);
  const pendingFlags = Object.keys(flags).filter((key) => !flagHandled(key));

  const enginesQuery = useQuery({
    queryKey: ["ai", "ocr", "engines"],
    queryFn: fetchOCREngines,
    enabled: ready && !fromLookup,
    staleTime: 20_000,
    retry: false,
  });

  const historyQuery = useQuery({
    queryKey: [...OCR_HISTORY_QUERY_KEY, scope, session?.role, session?.permissions],
    queryFn: listOCRHistory,
    refetchOnMount: "always",
    enabled: ready && !fromLookup,
    staleTime: 10_000,
    retry: false,
  });

  const existingDigitalDocQuery = useQuery({
    queryKey: ["orm", "digital-document", scanResult?.id ?? ""],
    queryFn: () => findSavedDigitalDocumentByScanId(scanResult!.id),
    enabled: ready && Boolean(scanResult?.id),
    staleTime: 10_000,
    retry: false,
  });

  const applyResultToForm = (source: OCRScanResult, selected?: OutputTemplate) => {
    const res = scanForReview(source);
    setOutputDraft(undefined);
    setOpening((n) => n + 1);
    setSavedDigitalDoc(undefined);
    if (!createExpenseMutation.isPending) createExpenseMutation.reset();
    if (!saveDigitalDbMutation.isPending) saveDigitalDbMutation.reset();
    setResultTemplate(selected ?? (res.extracted_fields?.length ? {
      id: "history", name: res.template_name?.trim() || (th ? "เอกสารที่สแกน" : "Scanned document"), fields: res.extracted_fields, format: res.output_format ?? "table",
    } : templates[0]));
    selectedId.current = res.id || "";
    setScanResult(res);
    setHumanConfirmed(false);
    setRawText(plainScanText(res.raw_text || ""));
    setVendor(res.fields?.vendor || "");
    setDocNo(res.fields?.documentNumber || "");
    const scanned = {
      date: res.fields?.date || "",
      taxId: res.fields?.taxId || "",
      subtotalSatang: satangToBahtEdit(res.fields?.subtotalSatang),
      vatSatang: satangToBahtEdit(res.fields?.vatSatang),
      totalSatang: satangToBahtEdit(res.fields?.totalSatang),
    };
    setTaxId(scanned.taxId);
    setDate(scanned.date);
    setSubtotalBaht(scanned.subtotalSatang);
    setVatBaht(scanned.vatSatang);
    setTotalBaht(scanned.totalSatang);
    setConfirmedFlags({});
    setFlaggedValues(scanned);
    return res;
  };

  // The page a value was read from, for a multi-page PDF.
  const pageOf = (key: string) => {
    const n = scanResult?.field_pages?.[key];
    return n ? (
      <span className="cl-badge ml-1 tabular-nums" data-testid={`ocr-page-${key}`}>
        {th ? `หน้า ${n}` : `Page ${n}`}
      </span>
    ) : null;
  };

  // A flagged field shows its reason and a confirm box under the value.
  const flagNote = (key: string, label?: string) =>
    flags[key] ? (
      <div className="mt-1 space-y-1 text-xs" data-testid={`ocr-flag-${key}`}>
        <p id={`ocr-flag-${key}-reason`} className="font-semibold text-[var(--warn)]">
          <AlertTriangle size={14} className="inline" aria-hidden /> {label ? `${label}: ` : ""}
          {flags[key]}
        </p>
        <label className="flex items-center gap-1.5 cursor-pointer">
          <input
            type="checkbox"
            checked={confirmed(key)}
            onChange={(e) => {
              const next = { ...confirmedFlags };
              if (e.target.checked) next[key] = flagValues[key] ?? "";
              else delete next[key];
              setConfirmedFlags(next);
            }}
            data-testid={`ocr-flag-${key}-confirm`}
          />
          <span>{th ? "ตรวจกับเอกสารแล้ว ค่านี้ถูกต้อง" : "Checked against the document: this value is right"}</span>
        </label>
      </div>
    ) : null;
  const flagProps = (key: string) => {
    if (flags[key]) return { "aria-invalid": !flagHandled(key), "aria-describedby": `ocr-flag-${key}-reason` };
    return advice && key.endsWith("Satang") ? { "aria-describedby": "ocr-amount-advice" } : {};
  };

  // Numbers each scan; only the latest one may fill the form, show its error or read its next page. Leaving the page
  // (sign-out unmounts it) ends the scan, so a later page is never read or saved under the next user.
  const scanSeq = useRef(0);
  const preparation = useRef<AbortController | null>(null);
  useEffect(() => () => {
    scanSeq.current++;
    preparation.current?.abort();
  }, []);
  const scanMutation = useMutation({
    retry: false,
    mutationFn: ({ file, seq, output }: { file: PreparedAttachment; seq: number; output: OutputTemplate }) =>
      file.kind === "pdf"
        ? scanPdf(file, mode, () => seq === scanSeq.current, output)
        : scanOCR({
            output_template: output,
            image_base64: file.original ?? file.dataUrl,
            filename: file.name,
            mode,
            save_history: true,
          }),
    onSuccess: (source, { seq, output }) => {
      // Even an earlier scan that can no longer fill the form changed the shared queue.
      if (source.id) void refreshOcrQueue(queryClient);
      if (seq !== scanSeq.current) return;
      setScanError(null);
      if (source.receipt_image) setPicture(source.receipt_image);
      const res = applyResultToForm(source, output);
      // Incomplete scans show the review notice below.
      if (res.id && res.raw_text?.trim() && !res.blank_pages?.length && !(res.mode === "accounting" && unreadParts(res.fields).length)) {
        pushToast(th ? "สแกนเอกสารสำเร็จ" : "Scan complete", "success");
      }
      if (!res.id) void refreshAfterChange(queryClient, OCR_HISTORY_QUERY_KEY);
      void refreshAfterChange(queryClient, ["ai", "rag"]);
    },
    onError: (err, { seq }) => {
      if (seq !== scanSeq.current) return;
      setScanError(scanErrorText(err, th, "scan"));
    },
  });

  const [lastFile, setLastFile] = useState<File | null>(null);
  function clearReview(file: File | null = null) {
    preparation.current?.abort();
    ++scanSeq.current;
    latestDraft.current = null;
    scanMutation.reset();
    setScanError(null);
    setLastFile(file);
    setPreviews([]);
    setPicture("");
    setFilename("");
    setCategory("");
    setShowOriginal(false);
    // A refused next file must not inherit the previous text, confirmations or expense.
    applyResultToForm({ raw_text: "", fields: {} } as OCRScanResult);
    setScanResult(null);
  }

  // The list and session drafts are not proof that the file is still readable.
  async function openHistory(id: string) {
    keepDraft();
    clearReview();
    selectedId.current = id;
    const controller = new AbortController();
    preparation.current = controller;
    const seq = scanSeq.current;
    const result = await fetchOCRHistoryItem(id, controller.signal).catch(() => undefined);
    if (controller.signal.aborted || seq !== scanSeq.current) return;
    if (!result) {
      setScanError(th ? "เปิดผลสแกนเดิมไม่ได้ กรุณาตรวจสอบสิทธิ์และไฟล์แนบ" : "Cannot open this scan. Check your access and the original file.");
      void queryClient.invalidateQueries({ queryKey: [...OCR_HISTORY_QUERY_KEY, scope] });
      return;
    }
    const left = queryClient.getQueryData<typeof draft>(["ocr-draft", scope, id]);
    const sameSource = (prior: OCRScanResult) => prior.id === result.id && prior.text_sha256 === result.text_sha256
      && prior.raster_sha256 === result.raster_sha256 && prior.raw_text === result.raw_text;
    const matches = left && sameSource(left.scanResult);
    applyResultToForm(result, matches ? left.resultTemplate : undefined);
    if (matches && left.outputDraft && left.scanResult.mode === result.mode && left.scanResult.output_format === result.output_format
      && left.scanResult.template_name === result.template_name
      && JSON.stringify(left.scanResult.extracted_fields) === JSON.stringify(result.extracted_fields)) {
      setOutputDraft(left.outputDraft);
    }
    if (matches) {
      restoreFields(left);
      setPreviews(left.previews); setPicture(left.picture); setFilename(left.filename);
    }
  }

  const handleFile = async (file: File) => {
    keepDraft();
    clearReview(file);
    const seq = scanSeq.current;
    preparation.current = new AbortController();
    try {
      const prepared = await prepareAttachment(file, preparation.current.signal);
      if (seq !== scanSeq.current) return;
      setPreviews(
        prepared.kind === "image"
          ? [{ image: prepared.dataUrl, original: prepared.original }]
          : prepared.pages.flatMap((p) => ("image" in p ? [p] : [])),
      );
      setPicture(prepared.kind === "image" ? prepared.original ?? prepared.dataUrl
        : prepared.pages.length === 1 && "image" in prepared.pages[0] ? prepared.pages[0].original ?? prepared.pages[0].image : "");
      setFilename(file.name);
      scanMutation.mutate({ file: prepared, seq, output: template });
    } catch (err) {
      if (seq === scanSeq.current) setScanError(scanErrorText(err, th, "file"));
    }
  };

  const handleDrop = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDragging(false);
    const f = e.dataTransfer.files?.[0];
    if (f) void handleFile(f);
  };

  // Only an explicit refusal is safe to correct and submit again.
  const saveFailed = th
    ? "บันทึกใบเบิกไม่สำเร็จ กรุณาตรวจวันที่ ผู้ขาย หมวดหมู่ และยอดรวม แล้วลองอีกครั้ง"
    : "Could not save the expense. Check the date, vendor, category and total, then try again.";
  const saveErrorText = (err: unknown) => {
    const status = err instanceof HttpError ? err.status : 0;
    if (status === 401) return th ? "หมดเวลาเข้าสู่ระบบ กรุณาเข้าสู่ระบบอีกครั้ง" : "Your sign-in has ended. Sign in again.";
    if (status === 403) {
      return th
        ? "บัญชีนี้ไม่มีสิทธิ์บันทึกใบเบิก หากต้องการสิทธิ์ โปรดติดต่อผู้ดูแลพื้นที่ทำงาน"
        : "This account cannot save expenses. Ask a workspace admin for access.";
    }
    return knownExpenseError(err, th) ?? saveFailed;
  };
  // A failed note save or history delete: sign-in and permission first, else what failed and to try again.
  const actionErrorText = (err: unknown, failed: string) => {
    const status = err instanceof HttpError ? err.status : 0;
    if (status === 401) return th ? "หมดเวลาเข้าสู่ระบบ กรุณาเข้าสู่ระบบอีกครั้ง" : "Your sign-in has ended. Sign in again.";
    if (status === 403) return th ? "บัญชีนี้ไม่มีสิทธิ์ทำรายการนี้ โปรดติดต่อผู้ดูแลพื้นที่ทำงาน" : "This account cannot do this. Ask a workspace admin for access.";
    return failed;
  };
  // Flagged before the save: a scan without a date keeps the save button off.
  const dateMissing = !!scanResult && !date;
  // D3 (F16, F17): a scan with no text, one the server did not store, or PDF pages with no text each say so in Thai.
  const scanNotes = !scanResult
    ? []
    : [
        ...(!scanResult.raw_text?.trim()
          ? [th ? "ไม่พบข้อความในภาพ กรุณาถ่ายใหม่ให้เห็นทั้งเอกสารและมีแสงพอ หรือกรอกค่าเอง" : "No readable text. Retake the photo with the whole document in focus and good light, or type the values."]
          : []),
        ...(scanResult.raw_text?.trim() && !scanResult.id
          ? [th ? "ผลสแกนนี้ยังไม่ได้บันทึก จึงสร้างใบเบิกค่าใช้จ่ายจากสแกนนี้ไม่ได้ กรุณาสแกนใหม่" : "This scan was not stored, so it cannot become an expense. Scan again."]
          : []),
        ...(scanResult.blank_pages?.length
          ? [th ? `หน้า ${scanResult.blank_pages.join(", ")} ไม่มีข้อความที่อ่านได้ กรุณาสแกนใหม่` : `Page ${scanResult.blank_pages.join(", ")} had no readable text. Scan again.`]
          : []),
      ];

  // Capture the exact inputs at click time. Rechecking a receipt ignores category and claim number.
  const expense = {
    scanId: scanResult?.id, receipt, claimNo: docNo, category: category.trim(),
    confirmations: Object.fromEntries(Object.entries(confirmedFlags).filter(([key]) => confirmed(key))),
    humanConfirmed, vendor, picture,
  };
  const resultMode = scanResult?.mode;
  const knownMode = resultMode === "accounting" || resultMode === "payment_slip" || resultMode === "general";
  // Older scans without a recognized mode still use the picker for digital records.
  const documentType = knownMode ? resultMode : mode;
  const resultModeLabel = knownMode ? modeLabels[resultMode] : th
    ? `ไม่พบข้อมูลโหมด เอกสารดิจิทัลจะใช้โหมดที่เลือก (${modeLabels[mode]})`
    : `Mode unavailable. Digital records use the selected mode (${modeLabels[mode]}).`;
  const digital = {
    documentType, documentDate: date, referenceNo: docNo, counterparty: vendor,
    filename: scanResult?.filename || filename, rawText,
    extractedFields: { vendor, taxId, documentNumber: docNo, date, subtotalBaht, vatBaht, totalBaht, category },
    sourceOcrId: scanResult?.id, tags: [documentType, category.trim()].filter(Boolean).join(", "),
    fieldMeta: scanResult?.field_meta, verified: humanConfirmed,
  };
  const activeReview = useRef({ scanKey, digital });
  useLayoutEffect(() => { activeReview.current = { scanKey, digital }; });
  // Sending is a second step with its own retry, so a failed send never saves the receipt again.
  const submitExpenseMutation = useMutation({
    networkMode: "always",
    mutationFn: ({ id }: { id: string; scanId?: string }) => submitExpenseClaim(id),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["module", "/api/v2/finance/expenses"] }),
    onError: (err, { scanId }) => {
      if (scanId === activeReview.current.scanKey) return;
      pushToast((th ? "ใบเบิกของเอกสารก่อนหน้าเป็นฉบับร่าง ยังไม่ได้ส่ง: " : "The previous scan's expense is saved as a draft, not sent. ") + expenseErrorText(err, th), "error");
    },
  });
  // Keep the observer when switching scans. A late response belongs to its original input.
  type ClaimRef = { id: string; claim_no: string; receipt_replayed: boolean };
  const expenseKey = ["ocr-save-expense", scope];
  const saveRefused = (err: unknown) => err instanceof HttpError && err.code !== "expense_retry_unknown" && refusedForSure(err);
  function attempt(m: Mutation) {
    const { variables, status, error } = m.state;
    const id = (variables as { scanId?: string } | undefined)?.scanId;
    if (!id || status === "idle" || (status === "error" && saveRefused(error))) return;
    const item = (m.state.data as { item?: ClaimRef } | undefined)?.item;
    return { id, status, replay: item?.receipt_replayed ? item : undefined };
  }
  const submissions = useMutationState({ filters: { mutationKey: expenseKey }, select: attempt });
  const previousSave = submissions.find(m => m && m.id === scanResult?.id);
  const unknownSave = previousSave?.status === "error";
  const checkClaim = th ? "ยังยืนยันผลการบันทึกไม่ได้ กรุณาตรวจสอบใบเบิกเดิมก่อน ห้ามส่งซ้ำ" : "Save outcome unknown. Check your expenses before submitting again.";
  const createExpenseMutation = useMutation({
    mutationKey: expenseKey,
    mutationFn: async (input: typeof expense) => {
      const { scanId, receipt, claimNo, category, confirmations, humanConfirmed, vendor, picture } = input;
      const totalSatang = receipt.totalSatang;
      if (!scanId || !humanConfirmed || !totalSatang || !receipt.spentOn || !vendor.trim() || !category) {
        throw new Error(saveFailed);
      }
      // The server numbers the claim; a receipt without a document number still saves.
      const result = await fetchJSON<{ item: ClaimRef }>("/api/v2/finance/expenses", {
        method: "POST",
        headers: { "X-Obserp-Receipt-Replay": "1" },
        body: JSON.stringify(ocrExpenseBody({ ...receipt, totalSatang, claimNo, category, vendor, picture, scanId, confirmedFlags: Object.keys(confirmations) })),
      });
      // An older daemon can return the previous claim ID without saying whether it saved these edits.
      if (typeof result?.item?.receipt_replayed !== "boolean" || !result.item.id) throw new Error(checkClaim);
      return result;
    },
    onSuccess: ({ item }, input) => {
      if (item.receipt_replayed === false) submitExpenseMutation.mutate({ id: item.id, scanId: input.scanId });
      setRefusal((prior) => prior?.scanId === input.scanId ? undefined : prior);
      if (input.scanId !== activeReview.current.scanKey) {
        if (item.receipt_replayed) pushToast(th ? "เอกสารก่อนหน้ามีใบเบิกแล้ว ข้อมูลที่แก้ยังไม่ได้บันทึก" : "The previous scan has a claim. Changes were not saved.", "error");
        else pushToast(th ? "บันทึกใบเบิกของเอกสารก่อนหน้าแล้ว" : "Expense saved for the previous scan.", "success");
      }
      void refreshAfterChange(queryClient, AI_HOME_QUERY_KEY);
      void queryClient.invalidateQueries({ queryKey: ["module", "/api/v2/finance/expenses"] });
    },
    onError: (err, input) => {
      const active = input.scanId === activeReview.current.scanKey;
      if (!saveRefused(err)) {
        void queryClient.invalidateQueries({ queryKey: ["expense-seen"] });
        void queryClient.invalidateQueries({ queryKey: ["module", "/api/v2/finance/expenses"] });
        if (!active) pushToast(checkClaim, "error");
        return;
      }
      if (!active) {
        pushToast(th ? "บันทึกใบเบิกของเอกสารก่อนหน้าไม่สำเร็จ" : "Could not save the expense for the previous scan.", "error");
      }
      if (err instanceof HttpError && err.code === "review_required" && err.fields) {
        const fields = err.fields;
        setRefusal({ scanId: input.scanId, receipt: input.receipt, fields });
        // A refusal can invalidate only confirmations submitted for those values.
        if (active) setConfirmedFlags((prior) => Object.fromEntries(Object.entries(prior).filter(([key, value]) =>
          !Object.hasOwn(fields, key) || input.confirmations[key] !== value)));
      }
    },
  });
  const posted = createExpenseMutation.variables;
  const sameExpenseScan = posted?.scanId === scanKey;
  const sameReceipt = sameExpenseScan && JSON.stringify(posted.receipt) === JSON.stringify(receipt);
  const sameExpense = sameReceipt && posted.claimNo === docNo && posted.category === expense.category && posted.vendor === vendor;
  const savedExpense = mayClaim ? (sameExpenseScan ? createExpenseMutation.data?.item : previousSave?.replay) : undefined;
  const reviewError = createExpenseMutation.error instanceof HttpError && createExpenseMutation.error.code === "review_required"
    ? createExpenseMutation.error.fields : undefined;

  // Asked once the person has compared the values, so they read the warning before the button that saves and sends.
  const seenQuery = useQuery({
    queryKey: ["expense-seen", session?.org_id, session?.user_id, scanKey, vendor.trim(), docNo.trim(), date, receipt.totalSatang],
    queryFn: () => fetchSeenBefore({ vendor, claimNo: docNo, spentOn: date, totalSatang: receipt.totalSatang!, pictureSha256: scanResult?.raster_sha256 }),
    enabled: ready && mayClaim && humanConfirmed && !!scanResult?.id && !!date && !!receipt.totalSatang && !savedExpense,
    retry: false, staleTime: 0, gcTime: 0,
  });
  const repeat = savedExpense || !humanConfirmed ? undefined : seenQuery.data;

  // Leaving the page keeps the open scan and what was typed for a few minutes, in memory and for this session only.
  const draft = scanResult ? {
    scanResult, resultTemplate, outputDraft, previews, picture, filename,
    completed: sameExpense && savedExpense && !savedExpense.receipt_replayed && !outputDraft && rawText === plainScanText(scanResult.raw_text || ""),
    vendor, category, taxId, date, docNo, subtotalBaht, vatBaht, totalBaht, rawText,
  } : null;
  const latestDraft = useRef(draft);
  useLayoutEffect(() => { latestDraft.current = draft; });
  function restoreFields(left: NonNullable<typeof draft>) {
    setVendor(left.vendor); setCategory(left.category); setTaxId(left.taxId); setDate(left.date); setDocNo(left.docNo);
    setSubtotalBaht(left.subtotalBaht); setVatBaht(left.vatBaht); setTotalBaht(left.totalBaht); setRawText(left.rawText);
  }
  const sessionId = session?.session_id;
  function forgetDraft(id: string) {
    queryClient.removeQueries({ queryKey: ["ocr-draft", scope, id], exact: true });
    if (queryClient.getQueryData(["ocr-last", scope]) === id) {
      queryClient.removeQueries({ queryKey: ["ocr-last", scope], exact: true });
    }
  }
  function keepDraft() {
    const left = latestDraft.current;
    const id = left?.scanResult.id;
    if (!sessionId || !id) return;
    // Creating a claim never commits later edits to the digital record.
    queryClient.setQueryData(["ocr-draft", scope, id], left);
    if (left.completed) {
      if (queryClient.getQueryData(["ocr-last", scope]) === id) queryClient.removeQueries({ queryKey: ["ocr-last", scope], exact: true });
    } else if (id !== openScan) queryClient.setQueryData(["ocr-last", scope], id);
  }
  useEffect(() => {
    if (!ready) return;
    const id = openScan || (sessionId && queryClient.getQueryData<string>(["ocr-last", scope]));
    if (id) void openHistory(id);
    return keepDraft;
  }, [openScan, ready, scope, sessionId]);

  // What the scan could not read of a receipt, until a new photo or the person fills it in.
  const unread = scanResult && documentType === "accounting" && unreadParts(scanResult.fields).length
    ? unreadParts({ date, totalSatang: receipt.totalSatang }) : [];
  const problem = useRef<HTMLDivElement>(null);
  const hasProblem = !!scanError || unread.length > 0;
  // Below the drop area on a phone, so it would open under the bottom bar.
  useEffect(() => problem.current?.scrollIntoView?.({ block: "center" }), [scanError, opening]);

  // A later checkbox toggle sets the next save's intent. It cannot change the state already saved.
  function sameDigitalValues(a: typeof digital, b: typeof digital) {
    return a.rawText === b.rawText && a.documentType === b.documentType && a.filename === b.filename &&
      JSON.stringify(a.extractedFields) === JSON.stringify(b.extractedFields) &&
      JSON.stringify(a.fieldMeta) === JSON.stringify(b.fieldMeta);
  }
  const [savedDigitalDoc, setSavedDigitalDoc] = useState<{ id: string; studioHref: string; state?: string }>();
  const saveDigitalDbMutation = useMutation({
    mutationFn: ({ input }: { scanKey: string | number; input: typeof digital }) => saveOcrToDigitalDb(input),
    onSuccess: async ({ record, studioHref }, { scanKey, input }) => {
      const active = activeReview.current;
      if (scanKey !== active.scanKey) {
        pushToast(th ? "บันทึกเอกสารก่อนหน้าลงฐานข้อมูลดิจิทัลแล้ว" : "Previous scan saved to Digital Database.", "success");
      } else if (sameDigitalValues(input, active.digital) && input.verified === active.digital.verified) {
        setSavedDigitalDoc({ id: record.id, studioHref, state: record.state });
        pushToast(th ? "บันทึกลงฐานข้อมูลดิจิทัลแล้ว" : "Saved to Digital Database", "success");
      }
      if (input.sourceOcrId) {
        const queryKey = ["orm", "digital-document", input.sourceOcrId];
        await queryClient.cancelQueries({ queryKey, exact: true });
        queryClient.setQueryData(queryKey, record);
      }
      void queryClient.invalidateQueries({ queryKey: ["orm", "models"] });
    },
    onError: (err, source) => {
      const active = activeReview.current;
      if (source.scanKey !== active.scanKey) {
        pushToast(th ? "บันทึกเอกสารก่อนหน้าลงฐานข้อมูลดิจิทัลไม่สำเร็จ" : "Could not save the previous scan to Digital Database.", "error");
      } else if (sameDigitalValues(source.input, active.digital) && source.input.verified === active.digital.verified) {
        pushToast(actionErrorText(err, digitalFailed), "error");
      }
    },
  });
  const digitalFailed = th ? "บันทึกลงฐานข้อมูลดิจิทัลไม่สำเร็จ กรุณาลองใหม่อีกครั้ง" : "Could not save to the Digital Database. Try again.";
  const submitted = saveDigitalDbMutation.variables;
  const sameDigitalScan = submitted?.scanKey === scanKey;
  const sameDigital = sameDigitalScan && sameDigitalValues(submitted.input, digital);
  const earlierDigital = sameDigitalScan && saveDigitalDbMutation.isSuccess && (!savedDigitalDoc || !sameDigital);
  const activeDigitalDoc = earlierDigital ? undefined : savedDigitalDoc ??
    (existingDigitalDocQuery.data ? { id: existingDigitalDocQuery.data.id, studioHref: "/studio", state: existingDigitalDocQuery.data.state } : undefined);

  // A read scan not yet saved holds a reload to a new build: its draft was filled in, never typed.
  const unsavedScan = Boolean(scanResult && !(sameExpense && savedExpense && !savedExpense.receipt_replayed) && !(sameDigital && savedDigitalDoc));
  useEffect(() => (unsavedScan ? holdReload() : undefined), [unsavedScan]);

  const saveNoteMutation = useMutation({
    mutationFn: () =>
      fetchJSON<{ item: Record<string, unknown> }>("/api/v2/workspace/notes", {
        method: "POST",
        body: JSON.stringify({
          title: `OCR: ${vendor || docNo || scanResult?.filename || "Document"} (${date || "undated"})`,
          tags: rawText.slice(0, 180).replace(/\s+/g, " "),
        }),
      }),
    onSuccess: () => {
      pushToast(th ? "บันทึกผลสแกนเป็นโน้ตแล้ว" : "Saved to notes", "success");
      void queryClient.invalidateQueries({ queryKey: ["module", "/api/v2/workspace/notes"] });
    },
    onError: (err) =>
      pushToast(actionErrorText(err, th ? "บันทึกโน้ตไม่สำเร็จ ลองใหม่อีกครั้ง" : "Could not save the note. Try again."), "error"),
  });

  useLayoutEffect(() => {
    const remove = (origin: string, id: string) => {
      if (scope !== origin || selectedId.current !== id) return;
      clearReview();
    };
    scanRemoved.add(remove);
    return () => { scanRemoved.delete(remove); };
  });
  const deleteHistMutation = useMutation({
    mutationFn: (id: string) => deleteOCRHistory(id),
    onSuccess: (_, id) => {
      forgetDraft(id);
      scanRemoved.forEach(remove => remove(scope, id));
      pushToast(th ? "ลบประวัติการสแกนแล้ว" : "Removed the scan", "success");
      void refreshOcrQueue(queryClient);
    },
    onError: (err) =>
      pushToast(actionErrorText(err, th ? "ลบประวัติการสแกนไม่สำเร็จ ลองใหม่อีกครั้ง" : "Could not remove the scan. Try again."), "error"),
  });

  const noEngine = enginesQuery.isSuccess && (enginesQuery.data?.engines ?? []).length === 0;
  const runtimeLabel = localRuntimeLabel(enginesQuery.data?.provider === "mlx");
  const historyItems = historyQuery.isFetchedAfterMount && historyQuery.isSuccess ? historyQuery.data.items ?? [] : [];
  const output = scanResult && <OutputEditor key={opening} result={scanResult} template={resultTemplate}
    resultModeLabel={resultModeLabel} draft={outputDraft} onDraft={setOutputDraft}
    differsFromReview={differsFromReview}
    onChat={prompt => window.dispatchEvent(new CustomEvent("obserp:ask-ai", {detail:{prompt}}))}/>;
  const tableSource = scanResult?.extracted_fields?.some(f => "source" in f && f.source === "table");

  return (
    <div className="space-y-4" data-testid="ocr-workbench-panel">
      {fromLookup && !scanResult && !scanError && <p role="status">{th ? "กำลังเปิดใบสแกน…" : "Opening scan…"}</p>}
      <div className={fromLookup ? "empty:hidden" : "cl-card space-y-3"}>
        {!fromLookup && <>
        <div className="cl-page-head">
          <div>
            <h2 className="cl-brand-mark text-base font-bold">
              <ScanLine size={16} />
              <span>
                {th ? "สแกนเอกสารด้วย AI ขององค์กร" : "Scan documents with your organisation's AI"}
              </span>
            </h2>
            <p className="cl-page-sub text-xs">
              {th
                ? "เลือกโหมดและเทมเพลตสำหรับการสแกนครั้งถัดไป แล้วแนบเอกสารภาษาไทยหรืออังกฤษเพื่อตรวจและแก้ไขข้อมูล"
                : `Choose the mode and template for your next scan. Review Thai or English documents in your workspace (${runtimeLabel}).`}
            </p>
          </div>
          {noEngine ? (
            <p role="status" className="cl-page-sub">
              {th ? "ระบบสแกนเอกสารด้วย AI ยังไม่พร้อม ผู้ดูแลระบบเปิดใช้งานได้ในหน้าตั้งค่า" : "Document scanning AI is unavailable. An admin can configure it in Settings."}
            </p>
          ) : null}
          <details>
            <summary className="cursor-pointer text-sm" data-testid="ocr-next-scan">
              {th ? "โหมดสแกนครั้งถัดไป" : "Next scan mode"} · {modeLabels[mode]}
            </summary>
            <select
              className="cl-input"
              value={mode}
              onChange={(e) => setMode(e.target.value as keyof typeof modeLabels)}
              aria-label={th ? "ประเภทเอกสาร" : "Document type"}
            >
              {Object.entries(modeLabels).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
            </select>
          </details>
        </div>

        <TemplatePicker value={template} onChange={value => {
          setTemplate(value);
          setMode(value.id === "receipt" ? "accounting" : "general");
        }} />
        <div
          className={`cl-ocr-dropzone${dragging ? " is-active" : ""}`}
          onDragOver={(e) => {
            e.preventDefault();
            setDragging(true);
          }}
          onDragLeave={() => setDragging(false)}
          onDrop={handleDrop}
          onClick={() => fileInputRef.current?.click()}
          role="button"
          tabIndex={0}
          data-testid="ocr-dropzone"
          onKeyDown={(e) => {
            if (e.key === "Enter" || e.key === " ") {
              e.preventDefault();
              fileInputRef.current?.click();
            }
          }}
        >
          <input
            ref={fileInputRef}
            data-testid="workbench-scan-file"
            type="file"
            accept={ATTACH_ACCEPT}
            className="hidden"
            onChange={(e) => {
              const f = e.target.files?.[0];
              // Clear the pick so choosing the same file again (after a failed scan) fires onChange again.
              e.target.value = "";
              if (f) void handleFile(f);
            }}
          />
          <div className="flex flex-col items-center gap-2" data-wrap-ok>
            <Upload size={22} className="text-[var(--ring)]" />
            <strong className="text-sm">
              {scanMutation.isPending
                ? th
                  ? `กำลังสแกน ${filename}…`
                  : `Scanning ${filename}…`
                : th
                  ? `${modeLabels[mode]} · เลือกรูปถ่าย, PDF, Word, Excel หรือข้อความ หรือลากไฟล์มาวาง`
                  : `${modeLabels[mode]} · Choose or drop a photo, PDF, Word, Excel or text file`}
            </strong>
            <ScanWaitLine scan={scanMutation.isPending ? scanMutation.variables.seq : null} th={th} />
            <span className="cl-page-sub text-xs">
              {th
                ? "เมื่อใช้มือถือ ระบบจะส่งไฟล์ต้นฉบับไปยัง Mac ขององค์กรเพื่อตรวจและแปลงไฟล์ · สูงสุด 20 MB"
                : "On mobile, the app sends the original file to your organisation's Mac for checking and conversion. Up to 20 MB."}
            </span>
          </div>
        </div>

        <input ref={cameraRef} data-testid="workbench-camera" type="file" accept="image/*" capture="environment" hidden
          onChange={(e) => {
            const file = e.target.files?.[0];
            e.target.value = "";
            if (file) void handleFile(file);
          }}
        />
        <button type="button" className="cl-btn min-h-11" onClick={() => cameraRef.current?.click()}>
          <Camera size={18} aria-hidden />{th ? "ถ่ายรูปเอกสาร" : "Take a photo"}
        </button>
        </>}
        {hasProblem ? (
          <div ref={problem} className="cl-auth-alert space-y-2" role="alert" data-testid="ocr-problem">
            <p className="m-0">{scanError ?? unreadText(unread, th)}</p>
            {unread.length > 0 && !scanError && !fromLookup ? (
              <button type="button" className="cl-btn cl-btn-primary min-h-11" onClick={() => cameraRef.current?.click()} data-testid="ocr-retake">
                {th ? "ถ่ายรูปใหม่" : "Take a new photo"}
              </button>
            ) : null}
          </div>
        ) : null}
        {scanNotes.length ? (
          <div className="cl-auth-alert space-y-1 text-xs" role="alert" data-testid="ocr-scan-notice">
            {scanNotes.map((n) => (
              <p key={n}>{n}</p>
            ))}
            {lastFile ? (
              <button type="button" className="cl-btn text-xs" disabled={scanMutation.isPending} onClick={() => void handleFile(lastFile)} data-testid="ocr-rescan">
                {th ? "สแกนใหม่" : "Scan again"}
              </button>
            ) : null}
          </div>
        ) : null}
      </div>

      {scanResult && <div className="cl-card">
        <OfficeScanNotice filename={scanResult.filename} />
        {"scan_status" in scanResult && scanResult.scan_status === "sanitized" && !scanNotes.length && !unread.length && (
          <p role="status" className="text-[var(--ok)]">{th ? "สแกนสำเร็จและล้างข้อมูลที่ไม่ปลอดภัยแล้ว" : "Scan complete. File sanitized."}</p>
        )}
        {(scanResult.fields?.vendor?.trim() || scanResult.extracted_fields?.some(f => f.key === "vendor" && f.value?.trim())) && (
          <p className="text-sm" data-testid="ocr-vendor-check">
            {vendorMatchesBuyer(scanResult) && (
              <strong role="alert" className="block" data-testid="ocr-buyer-match">
                {th ? "ชื่อผู้ขายที่สแกนได้ตรงกับชื่อในบรรทัดผู้ซื้อหรือลูกค้า"
                  : "The scanned vendor name matches a buyer or customer line in the transcript."}
              </strong>
            )}
            {fromLookup ? (th ? "ตรวจชื่อผู้ขายและยอดกับต้นฉบับ" : "Check the seller and total against the original.") : th
              ? "ก่อนใช้ผลสแกน ให้ตรวจว่าเทมเพลตตรงกับเอกสารต้นฉบับ ตรวจชื่อผู้ขายอีกครั้งเพื่อป้องกันการสลับกับชื่อผู้ซื้อ"
              : "Before using these results, check that the template matches the source document. Verify the seller’s name in the Vendor field to avoid confusing it with the buyer’s."}
          </p>
        )}
        {fromLookup && documentType === "accounting" ? (
          <details data-testid="ocr-template-details" open={!!tableSource || !!outputDraft}>
            <summary className="cursor-pointer py-2 text-sm">{th ? "ตารางและ JSON จากใบสแกน" : "Scanned table and JSON"}</summary>
            {output}
          </details>
        ) : output}
      </div>}
      {scanResult || previews.length ? (
        <div className={fromLookup ? "grid min-w-0 grid-cols-1 gap-3" : "cl-ocr-grid"} data-testid="ocr-result-view">
          <div className={fromLookup ? "cl-card order-last space-y-3" : "cl-card space-y-3"}>
            <strong className="block text-sm">
              {th ? "ภาพต้นฉบับ & ข้อความที่ถอดได้" : "Source Preview & Verbatim Transcript"}
            </strong>
            {previews.map((p, i) => (
              <img
                key={i}
                src={showOriginal && p.original ? p.original : p.image}
                alt={`${filename || "Scanned document"}${previews.length > 1 ? (th ? ` หน้า ${i + 1}` : ` page ${i + 1}`) : ""}`}
                className="cl-ocr-preview-img"
              />
            ))}
            {previews.some((p) => p.original) ? (
              <button type="button" className="cl-btn text-xs" aria-pressed={showOriginal} onClick={() => setShowOriginal((v) => !v)} data-testid="ocr-show-original">
                {showOriginal
                  ? th ? "ดูภาพที่ปรับให้ตรงแล้ว (ภาพที่ AI อ่าน)" : "Show the straightened page (what the AI read)"
                  : th ? "ดูภาพต้นฉบับที่แนบมา" : "Show the page as attached"}
              </button>
            ) : null}
            <div className="space-y-1">
              <label className="cl-auth-label" htmlFor="ocr-raw-text">
                {th ? "ข้อความทั้งหมดจากภาพ" : "All text in the image"}
              </label>
              <textarea
                id="ocr-raw-text"
                rows={8}
                className="cl-input w-full text-xs tabular-nums"
                value={rawText}
                onChange={(e) => setRawText(e.target.value)}
              />
            </div>
          </div>

          <details className="cl-card space-y-3" data-testid="ocr-accounting-review" open={(fromLookup && documentType === "accounting") || resultTemplate.id === "receipt" || !!scanResult?.prompt_injection_detected || !!pendingFlags.length}>
            <summary className="cursor-pointer">
              <strong className="text-sm">
                {fromLookup ? (th ? "ตรวจและแก้ไขใบสแกน" : "Review and edit scan") : th ? "ข้อมูลบัญชีที่สกัดได้ (แก้ไขตรวจสอบก่อนบันทึก)" : "Extracted Accounting Fields (Human Review)"}
              </strong>
              {!fromLookup && scanResult ? (
                <span className="cl-badge tabular-nums">
                  {th ? `ใช้เวลา ${(scanResult.duration_ms / 1000).toFixed(1)} วินาที` : `${(scanResult.duration_ms / 1000).toFixed(1)} s`}
                </span>
              ) : null}
            </summary>

            <p className="text-xs">
              {th
                ? "แก้ข้อมูลใบเบิกที่นี่ ส่วนตารางและ JSON แก้แยกกัน"
                : "Edit the claim here. The table and JSON are edited separately."}
            </p>

            {scanResult?.prompt_injection_detected ? (
              <div className="cl-auth-alert flex items-center gap-2 text-xs" role="alert">
                <ShieldAlert size={16} />
                <span>
                  {th
                    ? "เตือนความปลอดภัย: เอกสารมีข้อความที่อาจพยายามสั่งงาน AI โปรดตรวจสอบด้วยตนเองก่อนดำเนินการ"
                    : "Security warning: the document contains text that may try to instruct the AI. Check it yourself first."}
                </span>
              </div>
            ) : null}

            <div className="grid gap-2 sm:grid-cols-2">
              <div>
                <label className="cl-auth-label" htmlFor="ocr-vendor">{th ? "ผู้ขาย / ร้านค้า" : "Vendor"}{pageOf("vendor")}</label>
                <input id="ocr-vendor" className="cl-input w-full" value={vendor} onChange={(e) => setVendor(e.target.value)} />
              </div>
              <div>
                <label className="cl-auth-label" htmlFor="ocr-total">{th ? "ยอดรวมสุทธิ (บาท)" : "Total (THB)"}{pageOf("totalSatang")}</label>
                <input id="ocr-total" className="cl-input w-full font-bold tabular-nums" value={totalBaht} onChange={(e) => setTotalBaht(e.target.value)} {...flagProps("totalSatang")} />
                {flagNote("totalSatang")}
              </div>
              <div>
                <label className="cl-auth-label">{th ? "เลขที่เอกสาร / อ้างอิง" : "Document / Ref No"}{pageOf("documentNumber")}</label>
                <input className="cl-input w-full tabular-nums" value={docNo} onChange={(e) => setDocNo(e.target.value)} />
              </div>
              <div className="min-w-0">
                <label className="cl-auth-label" htmlFor="ocr-document-date">{th ? "วันที่เอกสาร" : "Document Date"}{pageOf("date")}</label>
                <input
                  id="ocr-document-date"
                  type="date"
                  className="cl-input w-full min-w-0 appearance-none tabular-nums"
                  value={date}
                  onChange={(e) => setDate(e.target.value)}
                  {...flagProps("date")}
                  {...(dateMissing ? { "aria-invalid": true, "aria-describedby": flags.date ? "ocr-date-missing ocr-flag-date-reason" : "ocr-date-missing" } : {})}
                />
                {dateMissing ? (
                  <p id="ocr-date-missing" className="cl-auth-alert mt-1 text-xs">
                    {th ? "กรุณาใส่วันที่ในใบเสร็จก่อนบันทึกใบเบิก" : "Enter the receipt date before saving an expense."}
                  </p>
                ) : null}
                {flagNote("date")}
              </div>
              <div>
                <label className="cl-auth-label">
                  {th ? "เลขผู้เสียภาษี 13 หลัก" : "Tax ID (13 digits)"}{" "}
                  {scanResult?.field_meta?.taxId?.confidence === 0.25 ? <AlertTriangle size={14} className="inline" aria-label={th ? "ตรวจสอบ" : "Review"} /> : null}
                </label>
                <input className="cl-input w-full tabular-nums" value={taxId} onChange={(e) => setTaxId(e.target.value)} {...flagProps("taxId")} />
                {flagNote("taxId")}
              </div>
              <div>
                <label className="cl-auth-label" htmlFor="ocr-category">{th ? "หมวดหมู่ค่าใช้จ่าย" : "Expense category"}</label>
                <input
                  id="ocr-category"
                  className="cl-input w-full"
                  placeholder={t("expenseCategoryPlaceholder")}
                  value={category}
                  onChange={(e) => setCategory(e.target.value)}
                  maxLength={120}
                  data-testid="ocr-category"
                />
              </div>
              <div>
                <label className="cl-auth-label" htmlFor="ocr-subtotal">{th ? "ยอดก่อนภาษี (บาท)" : "Subtotal (THB)"}{pageOf("subtotalSatang")}</label>
                <input id="ocr-subtotal" className="cl-input w-full tabular-nums" value={subtotalBaht} onChange={(e) => setSubtotalBaht(e.target.value)} {...flagProps("subtotalSatang")} />
                {flagNote("subtotalSatang")}
              </div>
              <div>
                <label className="cl-auth-label" htmlFor="ocr-vat">{th ? "VAT (บาท)" : "VAT (THB)"}{pageOf("vatSatang")}</label>
                <input id="ocr-vat" className="cl-input w-full tabular-nums" value={vatBaht} onChange={(e) => setVatBaht(e.target.value)} {...flagProps("vatSatang")} />
                {flagNote("vatSatang")}
              </div>
            </div>

            {advice && <p id="ocr-amount-advice" role="status" className="text-xs font-semibold text-[var(--warn)]" data-testid="ocr-amount-advice">{advice}</p>}

            {Object.keys(flags)
              .filter((key) => !(key in flagValues))
              .map((key) => (
                <div key={key}>{flagNote(key, OTHER_FLAG_LABELS[key]?.[th ? 0 : 1] ?? key)}</div>
              ))}

            {scanResult?.warnings && scanResult.warnings.length > 0 ? (
              <details className="rounded-lg border border-[var(--border)] bg-[var(--stage)] p-2 text-xs">
                <summary className="cursor-pointer font-semibold flex items-center gap-1.5">
                  <AlertTriangle size={13} />
                  {th ? `ข้อสังเกตและการตรวจสอบ (${scanResult.warnings.length})` : `Audit & Validation Notes (${scanResult.warnings.length})`}
                </summary>
                <ul className="mt-2 space-y-1 pl-4">
                  {scanResult.warnings.map((w, i) => (
                    <li key={i}>{th ? warningTH(w) : w}</li>
                  ))}
                </ul>
              </details>
            ) : null}

            <label className="flex items-center gap-2 rounded-lg border border-[var(--border)] bg-[var(--stage)] p-2.5 text-xs font-semibold cursor-pointer">
              <input
                type="checkbox"
                checked={humanConfirmed}
                onChange={(e) => setHumanConfirmed(e.target.checked)}
                data-testid="ocr-confirm-checkbox"
              />
              <span>
                {th
                  ? "ยืนยันว่าได้ตรวจสอบยอดเงิน วันที่ และเลขผู้เสียภาษีเทียบกับเอกสารต้นฉบับแล้ว"
                  : "I have compared all extracted numbers, dates, and vendor fields against the original image."}
              </span>
            </label>

            <p id="ocr-digital-intent" data-testid="ocr-digital-intent" role="status" className="text-xs">
              {th
                ? `ฐานข้อมูลดิจิทัลจะเก็บข้อความและข้อมูลบัญชีเป็น${humanConfirmed ? "เอกสารที่ยืนยันแล้ว" : "ฉบับร่างที่ยังไม่ยืนยัน"}ตามช่องยืนยันด้านบน ต้องมีข้อความจากภาพ การบันทึกนี้ไม่สร้างใบเบิก`
                : `Save to Digital Database requires text. The checkbox above sets whether the transcript and accounting fields are saved as ${humanConfirmed ? "a verified record" : "an unverified draft"}. This creates no expense.`}
            </p>
            <Can module="expenses" action="create">
              <p id="ocr-expense-requirements" data-testid="ocr-expense-requirements" className="text-xs">
                {th
                  ? "การบันทึกใบเบิกต้องมีผลสแกนที่บันทึกไว้ ผู้ขาย วันที่ หมวดหมู่ และยอดรวมมากกว่าศูนย์ ติ๊กยืนยันด้านบนและแก้หรือยืนยันทุกช่องที่ติดธง ใบเบิกใช้ข้อมูลบัญชีด้านบน"
                  : "Save Expense requires a stored scan, vendor, date, category and positive total. Check the box above and correct or confirm each flagged field. The expense uses the accounting fields above."}{" "}
                {scanResult && (picture
                  ? th ? "ผู้อนุมัติจะเห็นรูปใบเสร็จนี้" : "The approver will see this photo."
                  : th ? "ไม่มีรูปแนบ เพราะเปิดจากประวัติหรือเป็น PDF หลายหน้า ถ้าต้องการรูป ให้สแกนใหม่" : "No photo goes with it: it was opened from history or is a longer PDF. Scan it again to attach one.")}
              </p>
              {/* Saving sends the claim at once. */}
              {scanResult && (!savedExpense || submitExpenseMutation.isError) && <ExpenseApprover />}
              {repeat && <div className="my-3"><RepeatReceipt seen={repeat} /></div>}
            </Can>
            <div className="cl-row">
              <Can module="expenses" action="create"><button
                type="button"
                className="cl-btn cl-btn-primary"
                disabled={!scanResult?.id || !humanConfirmed || !date || !vendor.trim() || !category.trim() || !receipt.totalSatang || pendingFlags.length > 0 || createExpenseMutation.isPending || seenQuery.isLoading || !!savedExpense || !!previousSave}
                onClick={() => {
                  if (expense.scanId && !queryClient.getMutationCache().find({ mutationKey: expenseKey, exact: true,
                    predicate: m => attempt(m)?.id === expense.scanId })) createExpenseMutation.mutate(expense);
                }}
                aria-describedby="ocr-expense-requirements"
                data-testid="ocr-save-expense"
              >
                <Receipt size={14} />
                {repeat?.seen ? (th ? "ไม่ใช่ใบเดียวกัน บันทึกและส่ง" : "Different receipt: save and send") : th ? "บันทึกใบเบิกค่าใช้จ่าย" : "Save Expense"}
              </button></Can>
              <button
                type="button"
                className="cl-btn"
                disabled={!rawText.trim() || saveDigitalDbMutation.isPending}
                onClick={() => {
                  setSavedDigitalDoc(undefined);
                  saveDigitalDbMutation.mutate({ scanKey, input: digital });
                }}
                aria-describedby="ocr-digital-intent"
                data-testid="ocr-save-digital-db"
              >
                <Database size={14} />
                {saveDigitalDbMutation.isPending
                  ? th
                    ? "กำลังบันทึกลงฐานข้อมูลดิจิทัล…"
                    : "Saving to Digital Database…"
                  : th
                    ? "บันทึกลงฐานข้อมูลดิจิทัล"
                    : "Save to Digital Database"}
              </button>
              <Can module="notes" action="create"><button
                type="button"
                className="cl-btn"
                disabled={!rawText.trim() || saveNoteMutation.isPending}
                onClick={() => saveNoteMutation.mutate()}
              >
                {th ? "บันทึกเป็นโน้ต" : "Save to notes"}
              </button></Can>
              <Can module="assistant"><button
                type="button"
                className="cl-btn"
                disabled={!rawText.trim()}
                onClick={() =>
                  window.dispatchEvent(
                    new CustomEvent("obserp:ask-ai", {
                      detail: {
                        prompt: `ช่วยตรวจสอบเอกสารที่สแกนนี้ให้หน่อย${scanResult?.filename ? ` (${scanResult.filename})` : ""}:\nผู้ขาย: ${vendor}\nเลขที่เอกสาร: ${docNo}\nยอดรวม: ฿${totalBaht}\n\n${rawText.slice(0, 600)}`,
                      },
                    }),
                  )
                }
              >
                <Sparkles size={14} />
                {th ? "ถาม AI เรื่องเอกสารนี้" : "Ask AI"}
              </button></Can>
            </div>
            {pendingFlags.length > 0 ? (
              <p role="status" className="text-xs font-semibold text-[var(--warn)]" data-testid="ocr-review-required">
                {th
                  ? "มีช่องจากเอกสารสแกนที่ไม่ผ่านการตรวจ: แก้ไขหรือยืนยันทุกช่องที่ติดธงก่อนบันทึก"
                  : "Some scanned fields failed a check: correct or confirm every flagged field before saving."}
              </p>
            ) : null}
            {unknownSave && <p role="alert" data-testid="ocr-expense-unknown">
              {!sameExpense && sameExpenseScan
                ? th ? "ยังยืนยันผลของข้อมูลก่อนหน้าไม่ได้ กรุณาตรวจสอบใบเบิกเดิมก่อน ห้ามส่งซ้ำ" : "The save outcome for the earlier values is unknown. Review your expenses before submitting again."
                : checkClaim}{" "}
              <a href="/expenses" className="underline">{th ? "ตรวจสอบใบเบิก" : "Review expenses"}</a>
            </p>}
            {previousSave && !unknownSave && !savedExpense && !createExpenseMutation.isPending && <p role="status">
              {th ? "มีการบันทึกใบเบิกจากผลสแกนนี้แล้ว โปรดตรวจรายการก่อนส่งซ้ำ" : "A claim was started from this scan. Check your requests before submitting again."}
            </p>}
            {savedExpense?.receipt_replayed && <p role="alert" data-testid="ocr-expense-replayed">
              {th ? "มีใบเบิกจากเอกสารนี้อยู่แล้ว ข้อมูลที่แก้ยังไม่ได้บันทึก กรุณาตรวจใบเดิม" : "An expense already exists for this scan. Your edits were not saved. Review the original claim."}{" "}
              <a className="underline" href={`/expenses/${encodeURIComponent(savedExpense.id)}`}>{savedExpense.claim_no || savedExpense.id}</a>
            </p>}
            {savedExpense && !savedExpense.receipt_replayed && <p role="status">
              {sameExpense
                ? th ? "บันทึกใบเบิกแล้ว" : "Saved expense"
                : th ? "บันทึกใบเบิกจากข้อมูลก่อนหน้าแล้ว ข้อมูลที่แก้ไขยังไม่ได้บันทึก" : "Earlier values were saved as an expense. Current edits are unsaved."}
              {" "}{savedExpense.claim_no || savedExpense.id}
            </p>}
            {savedExpense && !savedExpense.receipt_replayed && submitExpenseMutation.variables?.id === savedExpense.id && (
              <div className="cl-row" data-testid="ocr-expense-sent">
                <p className="m-0" role={submitExpenseMutation.isError ? "alert" : "status"}>
                  {submitExpenseMutation.isPending ? (th ? "กำลังส่งให้หัวหน้า…" : "Sending to your manager…")
                    : submitExpenseMutation.isSuccess ? (th ? "ส่งให้หัวหน้าแล้ว" : "Sent to your manager")
                    : `${th ? "บันทึกเป็นฉบับร่าง ยังไม่ได้ส่ง:" : "Saved as a draft, not sent."} ${expenseErrorText(submitExpenseMutation.error, th)}`}
                </p>
                {submitExpenseMutation.isError && (
                  <button type="button" className="cl-btn" onClick={() => submitExpenseMutation.mutate({ id: savedExpense.id, scanId: posted?.scanId })}>
                    {th ? "ส่งอีกครั้ง" : "Send again"}
                  </button>
                )}
                <SetApproverLink error={submitExpenseMutation.error} />
                {!submitExpenseMutation.isPending && (
                  <a href={`/expenses/${encodeURIComponent(savedExpense.id)}`} className="cl-btn">{th ? "เปิดใบเบิก" : "Open the claim"}</a>
                )}
              </div>
            )}
            {earlierDigital && <p role="status">
              {th ? "บันทึกข้อมูลก่อนหน้าลงฐานข้อมูลดิจิทัลแล้ว โปรดตรวจข้อมูลปัจจุบัน" : "Earlier values were saved to the Digital Database. Check the current fields."}
              {" "}{saveDigitalDbMutation.data.record.id}
            </p>}
            {activeDigitalDoc ? (
              <p role="status" className="text-xs" data-testid="ocr-digital-db-saved">
                {savedDigitalDoc
                  ? th ? "บันทึกลงฐานข้อมูลดิจิทัลแล้ว" : "Saved to Digital Database"
                  : th ? "เอกสารดิจิทัลที่เชื่อมกับผลสแกนนี้" : "Digital record linked to this scan"}{" "}
                {activeDigitalDoc.state === "draft" && (th ? "ฉบับร่างที่ยังไม่ยืนยัน " : "Unverified draft ")}
                {activeDigitalDoc.state === "verified" && (th ? "ยืนยันแล้ว " : "Verified ")}
                <strong className="tabular-nums">{activeDigitalDoc.id}</strong>{" "}
                <a href={activeDigitalDoc.studioHref} className="underline">
                  {th ? "เปิดดูในฐานข้อมูล" : "Open in Database"}
                </a>
              </p>
            ) : null}
            {saveDigitalDbMutation.isError && sameDigitalScan ? (
              <p className="cl-auth-alert text-xs" role="alert" data-testid="ocr-digital-db-error">
                {sameDigital && submitted.input.verified === digital.verified
                  ? actionErrorText(saveDigitalDbMutation.error, digitalFailed)
                  : th ? "บันทึกข้อมูลก่อนหน้าลงฐานข้อมูลดิจิทัลไม่สำเร็จ" : "Could not save the earlier values to the Digital Database."}
              </p>
            ) : null}
            {createExpenseMutation.isError && sameExpenseScan && saveRefused(createExpenseMutation.error) ? (
              <p className="cl-auth-alert text-xs" role="alert">
                {(reviewError ? sameReceipt : sameExpense)
                  ? saveErrorText(createExpenseMutation.error)
                  : th ? "บันทึกใบเบิกจากข้อมูลก่อนหน้าไม่สำเร็จ" : "Could not save the expense with the earlier values."}
                {reviewError && !sameReceipt && ` ${Object.values(reviewError).join(" ")}`}
              </p>
            ) : null}
          </details>
        </div>
      ) : null}

      {!fromLookup && <div className="cl-card space-y-2">
        <strong className="text-sm">{th ? "ประวัติการสแกน (ถาม AI ค้นได้)" : "Scan history (the AI can search it)"}</strong>
        {historyItems.length === 0 ? (
          <p className="cl-page-sub text-xs">
            {th ? "ยังไม่มีประวัติการสแกน" : "No scans saved yet."}
          </p>
        ) : (
          <ul className="space-y-2">
            {historyItems.map((entry) => {
              const res = entry.result;
              const name = res?.fields?.vendor || res?.filename || (th ? "เอกสารสแกน" : "Scanned document");
              return (
                <li
                  key={entry.id}
                  data-testid="ocr-history-row"
                  className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[var(--border)] bg-[var(--stage)] p-2.5 text-xs"
                >
                  <button
                    type="button"
                    className="flex-1 text-left cursor-pointer"
                    onClick={() => void openHistory(entry.id)}
                  >
                    <strong className="block text-sm">{name}</strong>
                    <span className="text-[var(--muted-ink)] tabular-nums">
                      {res?.fields?.documentNumber || "-"} ·{" "}
                      {res?.fields?.totalSatang != null ? formatSatangTHB(res.fields.totalSatang) : th ? "ไม่มียอดรวม" : "no total"} ·{" "}
                      {formatDateValue(entry.created_at, locale)}
                    </span>
                  </button>
                  <button
                    type="button"
                    className="cl-btn"
                    aria-label={th ? `ลบ ${name}` : `Delete ${name}`}
                    onClick={() => deleteHistMutation.mutate(entry.id)}
                  >
                    <Trash2 size={13} />
                  </button>
                </li>
              );
            })}
          </ul>
        )}
      </div>}
    </div>
  );
}
