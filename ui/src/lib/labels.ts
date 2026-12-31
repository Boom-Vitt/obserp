// Thai words for what list pages show: column headers, the status and type codes the server sends, and dates.
// Owner rule: Thai labels, no raw ids or codes. English mode shows the English header and a readable code.
import type { Locale } from "./i18n";

/** English column header → Thai. Every list column label must be here (labels.test.ts checks the pages). */
export const COLUMN_TH: Record<string, string> = {
  Account: "บัญชี",
  Amount: "จำนวนเงิน",
  Attendees: "ผู้เข้าร่วม",
  Branch: "สาขา",
  "Capacity %": "ใช้พื้นที่ (%)",
  Category: "หมวด",
  City: "เมือง",
  "Claim No": "เลขที่ใบเบิก",
  Client: "ลูกค้า",
  Code: "รหัส",
  Deal: "ดีล",
  Department: "แผนก",
  Description: "รายละเอียด",
  "Doc No": "เลขที่เอกสาร",
  "Duration (s)": "ระยะเวลา (วินาที)",
  Email: "อีเมล",
  File: "ไฟล์",
  Headcount: "จำนวนคน",
  Hired: "วันเริ่มงาน",
  Invoice: "ใบแจ้งหนี้",
  Item: "รายการ",
  Lead: "ผู้มุ่งหวัง",
  "Lifetime Value": "ยอดซื้อสะสม",
  Manager: "หัวหน้า",
  Meeting: "การประชุม",
  Method: "วิธีชำระ",
  Name: "ชื่อ",
  Net: "ยอดสุทธิ",
  "Net Payout": "ยอดจ่ายสุทธิ",
  "On Hand": "คงเหลือ",
  "Org Unit": "หน่วยงาน",
  Outcome: "ผลการโทร",
  Owner: "ผู้รับผิดชอบ",
  Patient: "ผู้ป่วย",
  Period: "งวด",
  "PO No": "เลขที่ใบสั่งซื้อ",
  Price: "ราคา",
  Product: "สินค้า",
  "Quote No": "เลขที่ใบเสนอราคา",
  Receipt: "ใบเสร็จ",
  "Room / Status": "ห้อง / สถานะ",
  "Req No": "เลขที่ใบเบิก",
  "Requested By": "ผู้ขอ",
  Scheduled: "วันนัด",
  "Size (bytes)": "ขนาด (ไบต์)",
  SKU: "รหัสสินค้า",
  Stage: "ขั้นการขาย",
  "Starts At": "เริ่ม",
  Status: "สถานะ",
  Subtotal: "ยอดก่อนภาษี",
  Tags: "แท็ก",
  "Tax ID": "เลขประจำตัวผู้เสียภาษี",
  "Terms (days)": "เครดิต (วัน)",
  Title: "ตำแหน่ง",
  Total: "ยอดรวม",
  Type: "ประเภท",
  Unit: "หน่วย",
  Updated: "แก้ไขล่าสุด",
  Value: "มูลค่า",
  Vendor: "ผู้ขาย",
  "Visit Date": "วันที่มารับบริการ",
  VAT: "ภาษีมูลค่าเพิ่ม",
  "VAT 7%": "ภาษีมูลค่าเพิ่ม 7%",
  Warehouse: "คลัง",
  WHT: "ภาษีหัก ณ ที่จ่าย",
};

export function columnLabel(en: string, locale: Locale): string {
  return locale === "th" ? (COLUMN_TH[en] ?? en) : en;
}

type Word = string | { th: string; en: string };
/** Status, stage, type and income codes → Thai (and English where the code does not read well). */
const VALUE: Record<string, Word> = {
  // Document and request states
  draft: "ร่าง",
  pending: "รอดำเนินการ",
  pending_approval: "รออนุมัติ",
  submitted: "ส่งแล้ว",
  in_review: "รอตรวจ",
  review: "รอตรวจ",
  approved: "อนุมัติแล้ว",
  rejected: "ไม่อนุมัติ",
  // Studio template workflows (obserp/internal/dynorm/templates.go)
  dept_approved: "หัวหน้าแผนกอนุมัติแล้ว",
  finance_review: "การเงินกำลังตรวจ",
  committee_approved: "คณะกรรมการอนุมัติแล้ว",
  po_issued: "ออกใบสั่งซื้อแล้ว",
  pending_doc: "รอเอกสาร",
  appealed: "อุทธรณ์แล้ว",
  calibrated: "สอบเทียบแล้ว",
  quarantined: "กักไว้",
  cancelled: "ยกเลิก",
  canceled: "ยกเลิก",
  sent: "ส่งแล้ว",
  accepted: "ตอบรับแล้ว",
  converted: "แปลงเป็นเอกสารแล้ว",
  received: "รับของแล้ว",
  posted: "ลงบัญชีแล้ว",
  paid: "ชำระแล้ว",
  unpaid: "ยังไม่ชำระ",
  partially_paid: "ชำระบางส่วน",
  overdue: "เกินกำหนด",
  settled: "ชำระครบแล้ว",
  billed: "ออกบิลแล้ว",
  final_locked: "ปิดงวดแล้ว",
  open: "เปิดอยู่",
  closed: "ปิดแล้ว",
  done: "เสร็จแล้ว",
  completed: "เสร็จแล้ว",
  in_progress: "กำลังดำเนินการ",
  queued: "อยู่ในคิว",
  ready: "พร้อมแล้ว",
  waiting: "รอ",
  scheduled: "นัดแล้ว",
  live: "กำลังประชุม",
  ended: "สิ้นสุดแล้ว",
  booked: "จองแล้ว",
  confirmed: "ยืนยันแล้ว",
  admitted: "รับเข้ารักษา",
  delivered: "ส่งมอบแล้ว",
  registered: "ลงทะเบียนแล้ว",
  verified: "ตรวจสอบแล้ว",
  resolved: "แก้ไขแล้ว",
  active: "ใช้งานอยู่",
  inactive: "ไม่ใช้งาน",
  suspended: "ระงับ",
  expired: "หมดอายุ",
  archived: "เก็บถาวร",
  published: "เผยแพร่แล้ว",
  failed: "ไม่สำเร็จ",
  error: "ผิดพลาด",
  // ERP suite states and account types (lib/erpSuiteApi.ts)
  reversed: "กลับรายการแล้ว",
  reconciled: "กระทบยอดแล้ว",
  unmatched: "ยังไม่จับคู่",
  matched: "ตรงกัน",
  held: "กักไว้ตรวจ",
  available: "พร้อมใช้",
  on_hand: "มีในคลัง",
  recalled: "ถูกเรียกคืน",
  allocated: "จัดสรรแล้ว",
  shortage: "ของไม่พอ",
  recommended: "แนะนำ",
  shortlisted: "เข้ารอบ",
  standby: "สำรอง",
  operational: "ใช้งานได้",
  pm_overdue: { th: "เลยกำหนดบำรุงรักษา", en: "Maintenance overdue" },
  cal_due_soon: { th: "ใกล้ถึงรอบสอบเทียบ", en: "Calibration due soon" },
  down: "เสีย",
  on_track: "ตามแผน",
  in_production: "กำลังผลิต",
  planned: "วางแผนแล้ว",
  dispatched: "ออกปฏิบัติงาน",
  maintenance_due: "ถึงรอบซ่อมบำรุง",
  expiring_soon: "ใกล้หมดอายุ",
  renewal_due: "ถึงรอบต่ออายุ",
  renewal: "ต่ออายุ",
  valid: "ใช้ได้",
  asset: "สินทรัพย์",
  liability: "หนี้สิน",
  equity: "ส่วนของเจ้าของ",
  revenue: "รายได้",
  expense: "ค่าใช้จ่าย",
  // Lessons
  not_started: "ยังไม่เริ่ม",
  started: "เริ่มแล้ว",
  graded: "ให้คะแนนแล้ว",
  video: "วิดีโอ",
  quiz: "แบบทดสอบ",
  interactive: "บทเรียนโต้ตอบ",
  practice: "แบบฝึกหัด",
  // Workspace roles
  owner: { th: "เจ้าของ", en: "Owner" },
  admin: { th: "ผู้ดูแลระบบ", en: "Administrator" },
  member: { th: "สมาชิก", en: "Member" },
  // Chart access
  care_team: { th: "ทีมผู้ดูแล", en: "Care team" },
  break_glass: { th: "เปิดดูฉุกเฉิน", en: "Emergency access" },
  // Deal stages
  lead: "ผู้มุ่งหวัง",
  contacted: "ติดต่อแล้ว",
  discovery: "สำรวจความต้องการ",
  qualified: "คัดกรองแล้ว",
  proposal: "เสนอราคา",
  negotiation: "ต่อรอง",
  won: "ปิดการขายได้",
  lost: "ไม่ได้งาน",
  // Product unit the server stores when none is given
  piece: "ชิ้น",
  // Call outcomes
  answered: "รับสาย",
  no_answer: "ไม่รับสาย",
  busy: "สายไม่ว่าง",
  wrong_number: "เบอร์ผิด",
  callback: "นัดโทรกลับ",
  interested: "สนใจ",
  not_interested: "ไม่สนใจ",
  sale: "ปิดการขาย",
  dnc: "ห้ามโทร",
  demo_booked: "นัดสาธิตแล้ว",
  // Client period filter
  all: "ทั้งหมด",
  this_month: "เดือนนี้",
  last_month: "เดือนที่แล้ว",
  // Payment methods
  cash: "เงินสด",
  promptpay: "พร้อมเพย์",
  card: "บัตร",
  transfer: "โอนเงิน",
  // Leave types
  annual: "ลาพักร้อน",
  sick: "ลาป่วย",
  personal: "ลากิจ",
  maternity: "ลาคลอด",
  ordination: "ลาอุปสมบท",
  "ลาพักร้อน": { th: "ลาพักร้อน", en: "Annual leave" },
  "ลาป่วย": { th: "ลาป่วย", en: "Sick leave" },
  "ลากิจ": { th: "ลากิจ", en: "Personal leave" },
  "ลาคลอด": { th: "ลาคลอด", en: "Maternity leave" },
  "ลาคลอดบุตร": { th: "ลาคลอดบุตร", en: "Maternity leave" },
  "ลาอุปสมบท": { th: "ลาอุปสมบท", en: "Ordination leave" },
  // Withholding income types (Revenue Code section 40)
  "40(1)": { th: "เงินเดือน ค่าจ้าง 40(1)", en: "Salary and wages 40(1)" },
  "40(2)": { th: "ค่าธรรมเนียม ค่านายหน้า 40(2)", en: "Fees and commissions 40(2)" },
  "40(6)": { th: "วิชาชีพอิสระ 40(6)", en: "Liberal professions 40(6)" },
  "40(8)": { th: "ธุรกิจและบริการ 40(8)", en: "Business and services 40(8)" },
  royalty_40_3: { th: "ค่าลิขสิทธิ์ 40(3)", en: "Royalties 40(3)" },
  rent_40_5: { th: "ค่าเช่า 40(5)", en: "Rent 40(5)" },
  professional_40_6: { th: "วิชาชีพอิสระ 40(6)", en: "Liberal professions 40(6)" },
  doctor_fees_40_6: { th: "ค่าแพทย์ 40(6)", en: "Doctor fees 40(6)" },
  contract_40_7: { th: "ค่ารับเหมา 40(7)", en: "Contracting 40(7)" },
  service_40_8: { th: "ค่าบริการ 40(8)", en: "Services 40(8)" },
  // Product units stored as codes (piece, the server's default, is mapped with the products list)
  box: "กล่อง",
  pack: "แพ็ก",
  bag: "ถุง",
  vial: "ขวด",
  ampoule: "หลอด",
  project: "โครงการ",
  day: "วัน",
  month: "เดือน",
  hour: "ชั่วโมง",
};

const readable = (code: string) => {
  const s = code.replace(/_/g, " ").toLowerCase();
  return s.charAt(0).toUpperCase() + s.slice(1);
};

/** A status or type code in words: "APPROVED" → "อนุมัติแล้ว". An unknown code stays as sent. */
export function valueLabel(value: unknown, locale: Locale): string {
  const raw = String(value ?? "").trim();
  if (!raw) return "—";
  const word = VALUE[raw] ?? VALUE[raw.toLowerCase()];
  // Only a snake_case code reads as words; a MIME type or a free value stays as sent.
  if (!word) return locale === "th" || !/^[A-Za-z0-9_]+$/.test(raw) ? raw : readable(raw);
  if (typeof word === "string") return locale === "th" ? word : readable(raw);
  return word[locale];
}

/** A product unit: a known unit code in words, any other unit exactly as stored (mL stays mL). */
export function unitLabel(value: unknown, locale: Locale): string {
  const raw = String(value ?? "").trim();
  return VALUE[raw.toLowerCase()] ? valueLabel(raw, locale) : raw || "—";
}

// Expense categories are the database enum cost_category; a typed category stays as typed.
const COST_CATEGORY_TH: Record<string, string> = { software: "ซอฟต์แวร์", contractor: "ผู้รับเหมา", infra: "โครงสร้างพื้นฐาน", marketing: "การตลาด", salary: "เงินเดือน", inventory: "สินค้าคงคลัง", other: "อื่น ๆ", "employee expense": "ค่าใช้จ่ายพนักงาน" };
export function costCategoryLabel(value: unknown, locale: Locale): string {
  const raw = String(value ?? "").trim();
  return (locale === "th" && COST_CATEGORY_TH[raw.toLowerCase()]) || raw || "—";
}

const CHANNEL_TH: Record<string, string> = { general: "ทั่วไป", "finance-close": "ปิดงบการเงิน", "pos-ops": "หน้าร้าน", "clinic-desk": "เคาน์เตอร์คลินิก" };
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** A chat room in words: a known room by its Thai name, a room stored by id as just "ห้องแชท". */
export function channelLabel(channel: unknown, locale: Locale): string {
  const raw = String(channel ?? "").trim() || "general";
  if (UUID.test(raw)) return locale === "th" ? "ห้องแชท" : "Chat room";
  return locale === "th" ? (CHANNEL_TH[raw] ?? raw) : raw;
}

/** A message author by name; one sent as a user id (PostgreSQL stores only the id) reads "สมาชิก". */
export function authorLabel(author: unknown, locale: Locale): string {
  const raw = String(author ?? "").trim();
  return raw && !UUID.test(raw) ? raw : locale === "th" ? "สมาชิก" : "Member";
}

/** Columns whose values are codes rather than free text. */
const isCodeColumn = (key: string) => /(^|_)(status|stage|method|outcome|type|access|leave_type|income_type|period)$/.test(key);

const DATE = /^(\d{4})-(\d{2})(?:-(\d{2}))?$/;
const STAMP = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}/;

/**
 * "2026-11-30" → "30 พ.ย. 2569", a month period ("2026-11", or "2026-11-01" as a period) → "พ.ย. 2569",
 * a timestamp → date and Bangkok time. Anything else comes back unchanged.
 */
export function formatDateValue(value: string, locale: Locale, asMonth = false): string {
  const tag = locale === "th" ? "th-TH" : "en-GB";
  const m = DATE.exec(value);
  if (m) {
    const date = new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3] ?? 1)));
    if (Number.isNaN(date.getTime())) return value;
    const month = asMonth || m[3] === undefined;
    return new Intl.DateTimeFormat(tag, { timeZone: "UTC", year: "numeric", month: "short", ...(month ? {} : { day: "numeric" }) }).format(date);
  }
  if (STAMP.test(value)) {
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return value;
    return new Intl.DateTimeFormat(tag, { timeZone: "Asia/Bangkok", day: "numeric", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit" }).format(date);
  }
  return value;
}

/** One table cell: codes in words, dates in local form, empty as a dash. */
/** A branch code for people: 00000 is the head office in Thai tax use, any other code a numbered branch. */
export function branchCodeLabel(code: string, locale: Locale): string {
  if (code === "00000") return locale === "th" ? "สำนักงานใหญ่" : "Head office";
  return locale === "th" ? `สาขา ${code}` : `Branch ${code}`;
}

/** A branch by its name; by its code only while it has none. */
export const siteLabel = (at: { site_code: string | null; site_name: string | null }, locale: Locale) =>
  at.site_name || (at.site_code ? branchCodeLabel(at.site_code, locale) : "");

export function cellText(key: string, value: unknown, locale: Locale): string {
  if (value === null || value === undefined || value === "") return "—";
  if (Array.isArray(value)) return value.map(String).join(", ") || "—";
  if (typeof value === "object") return JSON.stringify(value);
  const text = String(value);
  if (key === "period" && DATE.test(text)) return formatDateValue(text, locale, true);
  if (key === "home_branch" && /^\d{5}$/.test(text)) return branchCodeLabel(text, locale);
  if (isCodeColumn(key)) return valueLabel(text, locale);
  if (DATE.test(text) || STAMP.test(text)) return formatDateValue(text, locale);
  return text;
}

/**
 * A document number for people. A draft is stored as DRAFT-<id> until it is issued, so it reads ฉบับร่าง; any
 * other number holding an id (a journal entry has no number of its own) is a dash. Real numbers stay as sent.
 */
export function docNumber(value: unknown, locale: Locale): string {
  const raw = String(value ?? "").trim();
  if (!/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/i.test(raw)) return raw || "—";
  return raw.startsWith("DRAFT-") ? (locale === "th" ? "ฉบับร่าง" : "Draft") : "—";
}

// The posting workflows store journal memos in English ("Expense claim EXP-…"). Posted entries are never rewritten:
// a Thai reader sees the entry type in Thai, with the document number kept.
const MEMO_TH: [RegExp, string][] = [
  [/^Issued sales invoice (.+) applying posted deposit$/, "ใบแจ้งหนี้ $1 หักเงินมัดจำ"],
  [/^Issued sales invoice /, "ใบแจ้งหนี้ "],
  [/^Issued deposit invoice /, "ใบแจ้งหนี้เงินมัดจำ "],
  [/^Issued credit note /, "ใบลดหนี้ "],
  [/^Applied customer deposit to invoice /, "ใช้เงินมัดจำกับใบแจ้งหนี้ "],
  [/^Cash receipt /, "รับเงินสด "],
  [/^Bank receipt /, "รับเงินโอน "],
  [/^Cash customer deposit /, "รับมัดจำเงินสด "],
  [/^Bank customer deposit /, "รับมัดจำเงินโอน "],
  [/^Vendor bill /, "บิลผู้ขาย "],
  [/^Vendor credit /, "ลดหนี้จากผู้ขาย "],
  [/^Vendor payment run /, "จ่ายเงินผู้ขาย "],
  [/^Cost /, "ค่าใช้จ่าย "],
  [/^Expense claim /, "เบิกค่าใช้จ่าย "],
  [/^POS sales invoice$/, "ขายหน้าร้าน"],
  [/^POS cash receipt$/, "ขายหน้าร้าน รับเงินสด"],
  [/^POS promptpay receipt$/, "ขายหน้าร้าน รับพร้อมเพย์"],
  [/^POS cost of goods sold$/, "ต้นทุนขายหน้าร้าน"],
  [/^POS returned inventory$/, "รับคืนสินค้าหน้าร้าน"],
  [/^POS return credit note /, "ใบลดหนี้รับคืนหน้าร้าน "],
  [/^POS cash refund /, "คืนเงินสดหน้าร้าน "],
  [/^POS refund /, "คืนเงินหน้าร้าน "],
  [/^Stocktake (.+) count variance$/, "ผลต่างตรวจนับสินค้า $1"],
  [/^Year-end closing to retained earnings /, "ปิดบัญชีสิ้นปี "],
  [/^Reversal of year-end closing\b/, "กลับรายการปิดบัญชีสิ้นปี"],
  [/^Payroll adjustment /, "ปรับเงินเดือน "],
  [/^Payroll /, "เงินเดือน "],
];
const ANY_UUID = /\s*[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi;

/** A journal memo for people: the entry type in the reader's language, the document number kept, never an id. */
export function journalMemo(value: unknown, locale: Locale): string {
  let memo = String(value ?? "").trim();
  // An automatic reversal stores "กลับรายการ / Reversal: " before the reversed entry's memo.
  const reversal = /^กลับรายการ \/ Reversal: (.*)$/.exec(memo);
  if (reversal) return `${locale === "th" ? "กลับรายการ" : "Reversal:"} ${journalMemo(reversal[1], locale)}`;
  const thai = locale === "th" ? MEMO_TH.find(([pattern]) => pattern.test(memo)) : undefined;
  if (thai) memo = memo.replace(thai[0], thai[1]);
  return memo.replace(ANY_UUID, "").trim() || "—";
}
