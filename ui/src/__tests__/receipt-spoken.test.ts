import { expect, it } from "vitest";
import { receiptAmount, receiptCorrection, receiptDate, receiptFields } from "../components/ai/ChatReceiptFields";

it.each([
  ["7,173 บาท 30 สตางค์", "7173.30", 717330],
  ["7173บาท30สตางค์", "7173.30", 717330],
  ["7173 จุดสามศูนย์บาท", "7173.30", 717330],
  ["๑๖๘จุด๒๕บาท", "168.25", 16825],
  ["40 จุด ศูนย์ ห้า บาท", "40.05", 4005],
  ["40บาทห้าสตางค์", "40.05", 4005],
  ["๔๐ บาท ๕ สตางค์.", "40.05", 4005],
  ["0 บาท 01 สตางค์", "0.01", 1],
] as const)("fills a draft from the complete amount %s", (spoken, total, satang) => {
  const draft = receiptCorrection("แก้ยอดเป็น " + spoken);
  expect(draft).toEqual({ total });
  expect(receiptAmount(draft!.total!)).toBe(satang);
  expect(receiptAmount(spoken)).toBeNull();
});

it("leaves incomplete, mixed, out-of-range or ambiguous amounts for manual correction", () => {
  for (const raw of [
    "7,17 บาท 30 สตางค์", "7 173 บาท 30 สตางค์", "7173.00บาท30สตางค์", "1บาท100สตางค์",
    "1บาท005สตางค์", "1บาท30", "1บาทสามศูนย์สตางค์", "1บาท30สตางค์แล้วส่ง", "1บาท30สตางค์ 2บาท",
    "1จุดห้าบาท", "1จุดสาม0บาท", "1จุดสามสิบบาท", "1จุดสามศูนย์ห้าบาท", "1จุด120บาท",
    "1จุดศูนย์ศูนย์", "1จุด 3 0 บาท", "-1บาท30สตางค์", "1USD 30สตางค์", "1เจล13บาท30สตางค์",
    "90071992547409บาท92สตางค์", "1" + " ".repeat(40) + "บาท20สตางค์",
  ]) {
    const draft = receiptCorrection("แก้ยอดเป็น " + raw);
    expect(draft).toEqual({ total: raw });
    expect(receiptAmount(draft!.total!)).toBeNull();
  }
});

it.each([
  ["17 กันยายน 2569", "2026-09-17"],
  ["๓๑ธันวาคม๒๕๖๙", "2026-12-31"],
  ["29 กุมภาพันธ์2567", "2024-02-29"],
  ["2 มกราคม 2026", "2026-01-02"],
])("requires a full unambiguous Thai month when correcting a draft date %s", (spoken, date) => {
  expect(receiptCorrection("แก้วันที่เป็น " + spoken)).toEqual({ date });
  expect(receiptDate(spoken)).toBe("");
});

it("keeps invalid dates and unsupported words out of normalized fields", () => {
  for (const date of ["31 กันยายน 2569", "29 กุมภาพันธ์ 2569", "1 ก.ย. 2569", "1 กันยายน", "1 กันยายน 69",
    "สาม 11 ธันวาคม 2569", "1 ธันวาคม 2569 ส่งเลย", "1 กันยน 2569", "01/12/2026"]) {
    expect(receiptCorrection("แก้วันที่เป็น " + date)).toEqual({ date });
    expect(receiptDate(date)).toBe("");
  }
});

it("only converts an explicit correction of the matching field", () => {
  expect(receiptCorrection("7173บาท30สตางค์")).toBeUndefined();
  expect(receiptCorrection("วันที่ 17 กันยายน 2569")).toBeUndefined();
  expect(receiptCorrection("แก้ชื่อร้านเป็น 7173บาท30สตางค์")).toEqual({ vendor: "7173บาท30สตางค์" });
  expect(receiptCorrection("แก้รายละเอียดเป็น 17 กันยายน 2569")).toEqual({ category: "17 กันยายน 2569" });
  expect(receiptFields({
    id: "scan", mode: "accounting", raw_text: "", fields: {}, warnings: [], model: "", engine: "",
    filename: "receipt.png", width: 1, height: 1, mime: "image/png", raster_sha256: "", text_sha256: "",
    created_at: "2026-09-17", duration_ms: 1,
    extracted_fields: [
      { key: "total", label: "ยอด", value: "7173บาท30สตางค์" },
      { key: "date", label: "วันที่", value: "17 กันยายน 2569" },
    ],
  })).toMatchObject({ total: "7173บาท30สตางค์", date: "17 กันยายน 2569" });
});
