/**
 * Synthetic data for isolated hospital tests.
 * Uses the real JSON payload captured from `obserpd -memory-fixture` (demo-overview.json).
 * No patient data: opaque encounter refs, physician and insurer codes only.
 */
import type { EntitySummary, HospitalOverview } from "../../lib/hospitalApi";
import rawOverview from "./demo-overview.json";
import type { BiomedAsset } from "./engine";
import type { Bilingual } from "./ui";

export type ScopeId = "group" | "longstay" | "new_hospital";
export const SCOPE_IDS: readonly ScopeId[] = ["group", "longstay", "new_hospital"];

export function demoOverview(): HospitalOverview {
  return structuredClone(rawOverview) as HospitalOverview;
}

export function scopeEntity(ov: HospitalOverview, id: ScopeId): EntitySummary {
  if (id === "longstay") return ov.entities.find((e) => e.id === "LONGSTAY") ?? ov.consolidated;
  if (id === "new_hospital") return ov.entities.find((e) => e.id === "DGH-NEW") ?? ov.consolidated;
  return ov.consolidated;
}

export interface SampleMessage {
  id: "charge" | "credit" | "void";
  label: Bilingual;
  hl7: string;
}

/** Sample HL7 v2 DFT^P03 messages matching Go's demo_seed.go and server-capture.json. */
export function sampleMessages(sampleHl7: string | undefined, asOf: string): SampleMessage[] {
  const mshStamp = sampleHl7?.split(/\r\n|\r|\n/)[0]?.split("|")[6]?.slice(0, 8);
  const d = mshStamp && /^\d{8}$/.test(mshStamp) ? mshStamp : asOf.replace(/-/g, "");
  const charge =
    sampleHl7 ||
    [
      `MSH|^~\\&|HIS|DGH-NEW|OBSERP|ERP|${d}093000||DFT^P03|DEMO-${d}-0001|P|2.5`,
      `EVN|P03|${d}093000`,
      "PID|1||HN-DEMO-0001||DEMO^PATIENT",
      "PV1|1|I|WARD-5A||||||||||||||||AN-DEMO-0077",
      `FT1|1|TX-DEMO-${d}-1||${d}|${d}|CG|ROOM-DLX^Deluxe room^L|||1|12500.00&THB||WARD-5A|INSURER_GOP|10000.00&THB`,
      `FT1|2|TX-DEMO-${d}-2||${d}|${d}|CG|999900000000000000000004^Insulin^TMT|||2|1990.00&THB||PHARMACY-IPD|SSO`,
      `FT1|3|TX-DEMO-${d}-3||${d}|${d}|CG|SKIN-SET^Skin care set^L|||1|1070.00&THB||RETAIL-OTC`,
    ].join("\r");
  const credit = [
    `MSH|^~\\&|HIS|DGH-NEW|OBSERP|ERP|${d}093000||DFT^P03|DEMO-${d}-0002|P|2.5`,
    `EVN|P03|${d}093000`,
    "PID|1||HN-DEMO-0001||DEMO^PATIENT",
    "PV1|1|I|WARD-5A||||||||||||||||AN-DEMO-0077",
    `FT1|1|TX-DEMO-${d}-1||${d}|${d}|CD|ROOM-DLX^Deluxe room^L|||1|12500.00&THB||WARD-5A|INSURER_GOP|10000.00&THB`,
  ].join("\r");
  const voidMsg = [
    `MSH|^~\\&|HIS|DGH-NEW|OBSERP|ERP|${d}093000||DFT^P03|DEMO-${d}-0003|P|2.5`,
    `EVN|P03|${d}093000`,
    "PID|1||HN-DEMO-0001||DEMO^PATIENT",
    "PV1|1|I|WARD-5A||||||||||||||||AN-DEMO-0077",
    `FT1|1|TX-DEMO-${d}-3||${d}|${d}|CD`,
  ].join("\r");

  return [
    { id: "charge", label: { th: "ค่ารักษาแยกผู้ชำระ พร้อม VAT", en: "Charges split by payer, with VAT" }, hl7: charge },
    { id: "credit", label: { th: "ลดหนี้ค่าห้อง", en: "Room credit note" }, hl7: credit },
    { id: "void", label: { th: "ยกเลิกทั้งรายการ", en: "Cancel the whole line" }, hl7: voidMsg },
  ];
}

function addDays(iso: string, delta: number): string {
  const d = new Date(`${iso}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() + delta);
  return d.toISOString().slice(0, 10);
}

/** Illustrative biomed CMMS schedule (non-clinical asset upkeep only). */
export function demoBiomedAssets(asOf: string): BiomedAsset[] {
  return [
    { entity_id: "DGH9", asset_tag: "BME-9-0377", device: { th: "เครื่องช่วยหายใจ ICU-07", en: "Ventilator ICU-07" }, cost_center: "ICU", status: "DOWN", pm_due_date: addDays(asOf, 36), calibration_due_date: addDays(asOf, 57), open_work_orders: 2, book_value_satang: 115_000_000 },
    { entity_id: "DGH9", asset_tag: "BME-9-0142", device: { th: "เครื่อง CT 128 สไลซ์", en: "CT scanner, 128-slice" }, cost_center: "RAD", status: "IN_SERVICE", pm_due_date: addDays(asOf, -6), calibration_due_date: addDays(asOf, 130), open_work_orders: 1, book_value_satang: 3_840_000_000 },
    { entity_id: "DGH9", asset_tag: "BME-9-0410", device: { th: "หัววัดอุณหภูมิห้องเย็นยา PF-01", en: "Pharmacy cold room probe PF-01" }, cost_center: "PHARM", status: "IN_SERVICE", pm_due_date: addDays(asOf, 70), calibration_due_date: addDays(asOf, -10), open_work_orders: 1, book_value_satang: 42_000_000 },
    { entity_id: "DGH1", asset_tag: "BME-1-0058", device: { th: "เครื่องให้สารละลาย (42 เครื่อง)", en: "Infusion pumps (42 units)" }, cost_center: "WARD", status: "IN_SERVICE", pm_due_date: addDays(asOf, 52), calibration_due_date: addDays(asOf, 12), open_work_orders: 0, book_value_satang: 294_000_000 },
    { entity_id: "DGH3", asset_tag: "BME-3-0021", device: { th: "เครื่องนึ่งฆ่าเชื้อ CSSD-2", en: "Autoclave CSSD-2" }, cost_center: "CSSD", status: "IN_SERVICE", pm_due_date: addDays(asOf, 9), calibration_due_date: addDays(asOf, 190), open_work_orders: 0, book_value_satang: 320_000_000 },
    { entity_id: "PARKSIDE", asset_tag: "BME-P-0096", device: { th: "เครื่องกระตุกหัวใจ ER-03", en: "Defibrillator ER-03" }, cost_center: "ER", status: "IN_SERVICE", pm_due_date: addDays(asOf, 119), calibration_due_date: addDays(asOf, 151), open_work_orders: 0, book_value_satang: 38_000_000 },
    { entity_id: "LONGSTAY", asset_tag: "BME-L-0007", device: { th: "ปั๊มสระธาราบำบัด", en: "Hydrotherapy pool pump" }, cost_center: "WELLNESS", status: "IN_SERVICE", pm_due_date: addDays(asOf, 7), calibration_due_date: addDays(asOf, 230), open_work_orders: 0, book_value_satang: 26_000_000 },
    { entity_id: "DGH-NEW", asset_tag: "BME-N-0001", device: { th: "เครื่อง MRI 3 เทสลา", en: "MRI 3 Tesla" }, cost_center: "RAD", status: "COMMISSIONING", pm_due_date: "2027-07-01", calibration_due_date: "2027-07-01", open_work_orders: 3, book_value_satang: 8_600_000_000 },
    { entity_id: "DGH-NEW", asset_tag: "BME-N-0002", device: { th: "ระบบท่อก๊าซทางการแพทย์", en: "Medical gas pipeline" }, cost_center: "FACILITY", status: "COMMISSIONING", pm_due_date: "2027-07-01", calibration_due_date: "2027-07-01", open_work_orders: 1, book_value_satang: 1_250_000_000 },
  ];
}
