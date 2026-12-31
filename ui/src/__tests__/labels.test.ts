import { describe, expect, it } from "vitest";
import { bahtText, displayBaht } from "../lib/api";
import { branchCodeLabel, cellText, channelLabel, COLUMN_TH, columnLabel, docNumber, formatDateValue, journalMemo, unitLabel, valueLabel } from "../lib/labels";
import { parseBahtInput } from "../lib/money";

// Every page and component source, to find the list column names they pass to the shared template.
const SOURCES = import.meta.glob(["../routes/**/*.tsx", "../components/**/*.tsx"], {
  query: "?raw",
  import: "default",
  eager: true,
}) as Record<string, string>;

// The text of each column array (`columns={[...]}`, `columns: [...]`, `ColumnDef[] = [...]`).
function columnArrays(text: string): string[] {
  const arrays: string[] = [];
  for (const m of text.matchAll(/(?:columns\s*(?:=\s*\{|:|=)\s*|ColumnDef\[\]\s*=\s*)\[/g)) {
    const start = m.index! + m[0].length - 1;
    for (let i = start, depth = 0; i < text.length; i++) {
      if (text[i] === "[") depth++;
      else if (text[i] === "]" && --depth === 0) {
        arrays.push(text.slice(start, i + 1));
        break;
      }
    }
  }
  return arrays;
}

describe("list labels", () => {
  it("has a Thai name for every list column a page declares", () => {
    const missing = new Set<string>();
    let seen = 0;
    for (const [file, text] of Object.entries(SOURCES)) {
      for (const m of columnArrays(text).join("\n").matchAll(/\{\s*key:\s*"[^"]+",\s*label:\s*"([^"]+)"/g)) {
        seen++;
        if (!COLUMN_TH[m[1]]) missing.add(`${m[1]} (${file})`);
      }
      for (const m of text.matchAll(/columnLabel\("([^"]+)"/g)) {
        seen++;
        if (!COLUMN_TH[m[1]]) missing.add(`${m[1]} (${file})`);
      }
    }
    expect(seen).toBeGreaterThan(40);
    expect([...missing]).toEqual([]);
    expect(columnLabel("Claim No", "th")).toBe("เลขที่ใบเบิก");
    expect(columnLabel("Claim No", "en")).toBe("Claim No");
  });

  it("shows status, leave, income and chart codes as words", () => {
    expect(valueLabel("APPROVED", "th")).toBe("อนุมัติแล้ว");
    expect(valueLabel("PENDING", "th")).toBe("รอดำเนินการ");
    expect(valueLabel("annual", "th")).toBe("ลาพักร้อน");
    expect(valueLabel("rent_40_5", "th")).toBe("ค่าเช่า 40(5)");
    expect(valueLabel("professional_40_6", "en")).toBe("Liberal professions 40(6)");
    expect(valueLabel("care_team", "th")).toBe("ทีมผู้ดูแล");
    expect(valueLabel("partially_paid", "en")).toBe("Partially paid");
    // An unknown code stays as sent in Thai and reads as words in English; empty is a dash.
    expect(valueLabel("custom_flag", "th")).toBe("custom_flag");
    expect(valueLabel("custom_flag", "en")).toBe("Custom flag");
    expect(valueLabel("", "th")).toBe("—");
    expect(valueLabel("application/pdf", "en")).toBe("application/pdf");
  });

  it("shows dates in Thai with the Buddhist year", () => {
    expect(formatDateValue("2026-11", "th")).toBe("พ.ย. 2569");
    expect(formatDateValue("2026-11-30", "th")).toBe("30 พ.ย. 2569");
    expect(formatDateValue("2026-11-01", "th", true)).toBe("พ.ย. 2569");
    expect(formatDateValue("not a date", "th")).toBe("not a date");
    // A payroll period is a month; a status is a word; an empty cell is a dash.
    expect(cellText("period", "2026-07-01", "th")).toBe("ก.ค. 2569");
    expect(cellText("status", "draft", "th")).toBe("ร่าง");
    // Thai tax use: branch 00000 is the head office, any other code a numbered branch.
    expect(cellText("home_branch", "00000", "th")).toBe("สำนักงานใหญ่");
    expect(cellText("home_branch", "00001", "th")).toBe("สาขา 00001");
    expect(cellText("home_branch", "00000", "en")).toBe("Head office");
    expect(branchCodeLabel("00002", "en")).toBe("Branch 00002");
    expect(cellText("note", null, "th")).toBe("—");
    expect(cellText("tags", ["ภาษี", "ปิดงบ"], "th")).toBe("ภาษี, ปิดงบ");
  });

  it("names chat rooms, and a room stored by id is just a chat room", () => {
    expect(channelLabel("finance-close", "th")).toBe("ปิดงบการเงิน");
    expect(channelLabel(undefined, "th")).toBe("ทั่วไป");
    expect(channelLabel("6f1c2a9e-3b4d-4e5f-8a7b-1c2d3e4f5a6b", "th")).toBe("ห้องแชท");
  });
});

describe("money in baht", () => {
  it("takes baht in forms and sends exact satang", () => {
    expect(parseBahtInput("1,250.50")).toBe(125050);
    expect(parseBahtInput("100000")).toBe(10000000);
    expect(parseBahtInput(" ฿90,000 ")).toBe(9000000);
    for (const bad of ["-1", "1.234", "abc", "", "1e3"]) expect(parseBahtInput(bad), bad).toBeNull();
  });

  it("keeps a unit it does not know as stored (mL stays mL)", () => {
    expect(unitLabel("mL", "en")).toBe("mL");
    expect(unitLabel("PCS", "en")).toBe("PCS");
    expect(unitLabel("kg", "th")).toBe("kg");
    expect(unitLabel("piece", "th")).toBe("ชิ้น");
    expect(unitLabel("box", "en")).toBe("Box");
    expect(unitLabel("", "th")).toBe("—");
  });

  it("names product units in Thai", () => {
    const units = { box: "กล่อง", pack: "แพ็ก", bag: "ถุง", vial: "ขวด", ampoule: "หลอด", project: "โครงการ", day: "วัน", month: "เดือน", hour: "ชั่วโมง" };
    for (const [code, th] of Object.entries(units)) {
      expect(valueLabel(code, "th")).toBe(th);
      expect(valueLabel(code, "en")).toBe(code.charAt(0).toUpperCase() + code.slice(1));
    }
  });

  it("never shows an id as a document number: a draft reads ฉบับร่าง, a bare id a dash", () => {
    const id = "f0000000-0000-0000-0000-000000000006";
    expect(docNumber(`DRAFT-${id}`, "th")).toBe("ฉบับร่าง");
    expect(docNumber(`DRAFT-TIME-${id}`, "en")).toBe("Draft");
    expect(docNumber(id, "th")).toBe("—");
    expect(docNumber("INV-2026-000005", "th")).toBe("INV-2026-000005");
    expect(docNumber("DRAFT-QUO-2026-1A2B3C4D", "th")).toBe("DRAFT-QUO-2026-1A2B3C4D");
    expect(docNumber("", "th")).toBe("—");
  });

  it("shows a posted journal memo as a Thai entry type with its number, and never an id", () => {
    const id = "f0000000-0000-0000-0000-000000000006";
    expect(journalMemo("Expense claim EXP-00001-2026-000005", "th")).toBe("เบิกค่าใช้จ่าย EXP-00001-2026-000005");
    expect(journalMemo("Cost INV-202612-109", "th")).toBe("ค่าใช้จ่าย INV-202612-109");
    expect(journalMemo("Issued sales invoice INV-2026-000005 applying posted deposit", "th")).toBe("ใบแจ้งหนี้ INV-2026-000005 หักเงินมัดจำ");
    expect(journalMemo("Stocktake ST-0001 count variance", "th")).toBe("ผลต่างตรวจนับสินค้า ST-0001");
    expect(journalMemo("กลับรายการ / Reversal: Expense claim EXP-1", "th")).toBe("กลับรายการ เบิกค่าใช้จ่าย EXP-1");
    expect(journalMemo(`Reversal of year-end closing ${id}`, "th")).toBe("กลับรายการปิดบัญชีสิ้นปี");
    expect(journalMemo(`Reversal of year-end closing ${id}`, "en")).toBe("Reversal of year-end closing");
    expect(journalMemo("Expense claim EXP-1", "en")).toBe("Expense claim EXP-1");
    expect(journalMemo("ค่าเช่าสำนักงานเดือนธันวาคม", "th")).toBe("ค่าเช่าสำนักงานเดือนธันวาคม");
    expect(journalMemo("", "th")).toBe("—");
  });

  it("shows amounts with thousands separators", () => {
    expect(bahtText("90000.00")).toBe("฿90,000.00");
    expect(displayBaht({ net_baht: "1234567.89" }, "net_baht")).toBe("฿1,234,567.89");
  });
});
