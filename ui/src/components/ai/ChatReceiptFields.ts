import { formatSatangTHB, parseSalesBahtInput } from "../../lib/money";
import type { OCRScanResult } from "./streamClient";

export type Bill = { vendor: string; document_no: string; date: string; total: string; category: string };

const digits = (s: string) => s.trim().replace(/[๐-๙]/g, d => String(d.charCodeAt(0) - 0x0e50));

export function receiptAmount(value: string) {
  if (value.length > 40) return null;
  const amount = digits(value).replace(/^(?:฿|THB)\s*|\s*(?:฿|บาท|THB)$/gi, "").replace(/\.-$/, "");
  return amount.includes("฿") ? null : parseSalesBahtInput(amount);
}

export function receiptDate(value: string) {
  const raw = digits(value);
  const iso = /^(\d{4})-(\d{2})-(\d{2})$/.exec(raw);
  const local = /^(\d{1,2})([./-])(\d{1,2})\2(\d{4})$/.exec(raw);
  if (!iso && !local) return "";
  const year = Number(iso?.[1] ?? local?.[4]);
  const month = Number(iso?.[2] ?? local?.[3]);
  const day = Number(iso?.[3] ?? local?.[1]);
  // Buddhist years establish Thai day-first order. Do not guess Gregorian month vs day.
  const buddhist = year >= 2443 && year <= 2743;
  if ((!buddhist && (year < 1900 || year > 2200)) || (local && !buddhist && day <= 12 && day !== month)) return "";
  const date = [buddhist ? year - 543 : year, String(month).padStart(2, "0"), String(day).padStart(2, "0")].join("-");
  return new Date(date + "T00:00:00Z").toJSON()?.slice(0, 10) === date ? date : "";
}

export function receiptFields(scan: OCRScanResult): Bill {
  const f = scan.fields ?? {};
  const printed = (key: string) => scan.extracted_fields?.find(field => field.key === key)?.value?.trim() ?? "";
  const date = f.date || printed("date");
  return {
    date: receiptDate(date) || date,
    total: Number.isSafeInteger(f.totalSatang) ? formatSatangTHB(f.totalSatang!).replace(/[฿,]/g, "") : printed("total"),
    vendor: f.vendor || printed("vendor"), document_no: f.documentNumber || printed("invoice_no"), category: f.description ?? "",
  };
}

const fields: [keyof Bill, RegExp][] = [
  ["total", /^(?:ยอด(?:เงิน|รวม)?|จำนวนเงิน|ราคา|amount|total)$/i],
  ["date", /^(?:วันที่|date)$/i],
  ["vendor", /^(?:ผู้ขาย|(?:ชื่อ)?ร้าน(?:ค้า)?|vendor|seller)$/i],
  ["document_no", /^(?:เลข(?:ที่)?(?:ใบเสร็จ|เอกสาร)?|receipt number)$/i],
  ["category", /^(?:รายละเอียด|รายการ|description)$/i],
];

// Go converts the baht words. A lone satang digit or two digits after จุด can still be spoken.
const digitWords = ["ศูนย์", "หนึ่ง", "สอง", "สาม", "สี่", "ห้า", "หก", "เจ็ด", "แปด", "เก้า"];
const digitWord = `(?:${digitWords.join("|")})`;
const withSatang = new RegExp(`^([0-9,]+) *บาท *([0-9]{1,2}|${digitWord}) *สตางค์[.!。]?$`);
const withPoint = new RegExp(`^([0-9,]+) *จุด *([0-9]{2}|${digitWord} *${digitWord}) *บาท[.!。]?$`);

function correctedTotal(raw: string) {
  const text = digits(raw);
  const match = raw.length <= 40 && (withSatang.exec(text) ?? withPoint.exec(text));
  if (!match) return raw.replace(/(บาท|THB)[.。!]$/i, "$1");
  const fraction = match[2].replace(new RegExp(digitWord, "g"), word => String(digitWords.indexOf(word))).replaceAll(" ", "");
  const value = `${match[1]}.${fraction.padStart(2, "0")}`;
  return receiptAmount(value) === null ? raw : value.replaceAll(",", "");
}

const months = ["มกราคม", "กุมภาพันธ์", "มีนาคม", "เมษายน", "พฤษภาคม", "มิถุนายน",
  "กรกฎาคม", "สิงหาคม", "กันยายน", "ตุลาคม", "พฤศจิกายน", "ธันวาคม"];

function correctedDate(raw: string) {
  const match = /^(\d{1,2}) *([ก-๙]+) *(\d{4})[.!。]?$/.exec(digits(raw));
  if (!match) return receiptDate(raw) || raw;
  const month = months.indexOf(match[2]) + 1;
  if (!month) return raw;
  return receiptDate(`${match[3]}-${String(month).padStart(2, "0")}-${match[1].padStart(2, "0")}`) || raw;
}

export function receiptCorrection(text: string): Partial<Bill> | undefined {
  if (text.length > 256) return;
  const change = /^(?:แก้(?:ไข)?|เปลี่ยน)\s*(.{1,32}?)\s*(?:เป็น|[:=])\s*(.+)$/.exec(text)
    ?? /^(?:change|set|fix) (?:the )?(.{1,32}?) (?:to|=) (.+)$/i.exec(text);
  if (!change) return;
  const field = fields.find(([, test]) => test.test(change[1]))?.[0];
  const raw = change[2].trim();
  if (!field || !raw) return;
  if (field === "total") return { total: correctedTotal(raw) };
  if (field === "date") return { date: correctedDate(raw) };
  return { [field]: raw };
}
