import { describe, expect, it } from "vitest";
import { ocrExpenseBody, unreadParts } from "../lib/expenseClaim";

describe("OCR receipt → expense draft", () => {
  it("sends the picked category as the category, the vendor and picture only when there are any", () => {
    const body = ocrExpenseBody({
      claimNo: "RC-0012",
      category: "  ค่าวัสดุสำนักงาน ",
      scanId: "0b4c7a7e-2d1f-4c55-9a51-5d7b0f3c9e11",
      spentOn: "2026-12-04",
      totalSatang: 12_550,
    });
    expect(body).toEqual({
      claim_no: "RC-0012",
      category: "ค่าวัสดุสำนักงาน",
      reviewed_receipt: { scan_id: "0b4c7a7e-2d1f-4c55-9a51-5d7b0f3c9e11", spent_on: "2026-12-04", total_satang: 12_550 },
    });
    const full = ocrExpenseBody({ claimNo: "", category: "อาหาร", vendor: " ร้านมะลิ ", scanId: "s", spentOn: "2026-12-04", totalSatang: 1, picture: "data:image/png;base64,AA==" });
    expect(full).toMatchObject({ category: "อาหาร", vendor: "ร้านมะลิ", reviewed_receipt: { picture: "data:image/png;base64,AA==" } });
  });

  it("names what a blurred receipt does not say believably", () => {
    const now = new Date("2026-12-19T18:00:00Z"); // 20 December in Bangkok
    const parts = (date: string | undefined, totalSatang: number | null) => unreadParts({ date, totalSatang }, now);
    expect(parts("2026-12-20", 15_000)).toEqual([]);
    expect(parts("2026-12-21", 15_000)).toEqual(["date"]);
    expect(parts("2024-12-20", 15_000)).toEqual([]);
    expect(parts("2024-12-19", 15_000)).toEqual(["date"]);
    expect(parts("", 15_000)).toEqual(["date"]);
    expect(parts("2026-12-01", null)).toEqual(["total"]);
    expect(parts("2026-12-01", 50)).toEqual(["total"]);
    expect(parts(undefined, 10_000_000_000)).toEqual(["total", "date"]);
    expect(unreadParts(undefined)).toEqual(["total", "date"]);
  });

  it("sends reviewed amounts and confirmed flags so the server can re-check them; an empty tax ID is left out", () => {
    const base = { claimNo: "RC-0013", category: "ค่าวัสดุ", scanId: "s1", spentOn: "2026-12-04", totalSatang: 107_000 };
    expect(ocrExpenseBody({ ...base, taxId: " ", subtotalSatang: 100_000, vatSatang: 7_000, confirmedFlags: ["date"] }).reviewed_receipt).toEqual({
      scan_id: "s1",
      spent_on: "2026-12-04",
      total_satang: 107_000,
      subtotal_satang: 100_000,
      vat_satang: 7_000,
      confirmed_flags: { date: "2026-12-04" },
    });
    // Each confirmation names the value sent: amounts in satang, "" for a field left out or with no input.
    expect(
      ocrExpenseBody({ ...base, taxId: "", vatSatang: 7_000, confirmedFlags: ["vatSatang", "totalSatang", "taxId", "subtotalSatang", "hn"] }).reviewed_receipt
        .confirmed_flags,
    ).toEqual({ vatSatang: "7000", totalSatang: "107000", taxId: "", subtotalSatang: "", hn: "" });
    expect(ocrExpenseBody({ ...base, vatSatang: 0, subtotalSatang: null, confirmedFlags: [] }).reviewed_receipt).toEqual({
      scan_id: "s1",
      spent_on: "2026-12-04",
      total_satang: 107_000,
      vat_satang: 0,
    });
  });
});

// AU3 OCR audit: a network drop or an unknown error showed "Load failed" / "OCR failed" in English on the Thai page.
import { scanErrorText } from "../components/ai/OcrWorkbenchPanel";
import { KernelRefusal } from "../components/ai/streamClient";
describe("scan error text", () => {
  it("is a Thai sentence with a next step for any error the server did not explain", () => {
    for (const e of [new TypeError("Load failed"), new Error("boom"), "x"]) {
      expect(scanErrorText(e, true, "scan")).toMatch(/^[^A-Za-z]*ลองใหม่/);
      expect(scanErrorText(e, true, "file")).toMatch(/^[^A-Za-z]*ไฟล์/);
    }
    expect(scanErrorText(new KernelRefusal("รูปนี้อ่านไม่ได้"), true, "scan")).toBe("รูปนี้อ่านไม่ได้");
    expect(scanErrorText(new TypeError("Load failed"), false, "scan")).toMatch(/^Scan failed/);
  });
});

import { afterEach, vi } from "vitest";
import { scanOCR, SCAN_FAILED_TH } from "../components/ai/streamClient";
describe("scanOCR failure text", () => {
  afterEach(() => vi.unstubAllGlobals());
  const fail = (status: number, body: object) =>
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })));
  it("keeps the server's Thai low-memory advice and hides English or empty reasons", async () => {
    fail(503, { error: "insufficient_memory", message: "หน่วยความจำไม่พอสำหรับผู้ช่วย AI ตอนนี้ กรุณาปิดโปรแกรม AI อื่นก่อนแล้วลองใหม่" });
    await expect(scanOCR({ image_base64: "x", filename: "a.png" })).rejects.toThrow("ปิดโปรแกรม AI อื่น");
    fail(503, { error: "model_loaded_elsewhere", message: "model held by another process" });
    await expect(scanOCR({ image_base64: "x", filename: "a.png" })).rejects.toThrow(SCAN_FAILED_TH);
    fail(400, { error: "invalid_ocr_payload" });
    await expect(scanOCR({ image_base64: "x", filename: "a.png" })).rejects.toThrow(SCAN_FAILED_TH);
  });

  // Codex review: a code-only 403 said "try again"; it must say the account has no right.
  it("a 403 says the account has no right, not try again", async () => {
    fail(403, { error: "forbidden" });
    const err = (await scanOCR({ image_base64: "x", filename: "a.png" }).catch((e: unknown) => e)) as Error;
    expect(err.message).toContain("ไม่มีสิทธิ์");
    expect(err.message).not.toContain("ลองใหม่");
  });
});
