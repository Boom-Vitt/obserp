import { describe, expect, it, vi } from "vitest";
import { scanOCR } from "../components/ai/streamClient";
import { scanPdf } from "../components/ai/attachments";

vi.mock("../components/ai/streamClient", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../components/ai/streamClient")>()),
  scanOCR: vi.fn(async (p: { text?: string }) => ({ id: "scan-1", raw_text: p.text ?? "", fields: {}, warnings: [] })),
}));

// D3 (F16): a page with no text in a mixed PDF was dropped from the joined scan without a word.
describe("scanPdf", () => {
  it("keeps typed lines and adds the image text once, preserving page boundaries", async () => {
    const typed = "ใบสั่งซื้อ ABCD\nยอดรวม 1,250.00 บาท";
    const scan = vi.mocked(scanOCR).mockClear();
    scan.mockResolvedValueOnce({ raw_text: "  ยอดรวม 1250.00 บาท\nภาพระบุรหัส XYZ-5" } as Awaited<ReturnType<typeof scanOCR>>);
    await scanPdf({ kind: "pdf", name: "mixed.pdf", pages: [{ text: typed, scan: "verified" }, { text: typed }] }, "accounting");
    expect(scan.mock.calls.map(([request]) => request)).toEqual([
      { filename: "mixed.pdf", image_base64: "verified", mode: "general", save_history: false },
      { filename: "mixed.pdf", text: "--- หน้า 1 ---\n" + typed + "\nภาพระบุรหัส XYZ-5\n\n--- หน้า 2 ---\n" + typed, mode: "accounting", save_history: true },
    ]);
  });

  it("keeps a mixed page's text when the image is a logo and rejects an invalid page response", async () => {
    const pdf = { kind: "pdf" as const, name: "invoice.pdf", pages: [{ text: "Printed total 91.25", scan: "logo" }] };
    const scan = vi.mocked(scanOCR).mockClear();
    await scanPdf(pdf, "general");
    expect(scan.mock.calls.map(([r]) => [r.text, r.save_history])).toEqual([[undefined, false], ["Printed total 91.25", true]]);
    scan.mockClear().mockResolvedValueOnce({} as Awaited<ReturnType<typeof scanOCR>>);
    await expect(scanPdf(pdf, "general")).rejects.toMatchObject({ reason: "unreadable" });
    expect(scan.mock.calls.map(([r]) => r.save_history)).toEqual([false]);
  });

  it("does not save partial text after a later refusal or chat switch", async () => {
    const pdf = { kind: "pdf" as const, name: "mixed.pdf", pages: [{ text: "one", scan: "a" }, { text: "two", scan: "b" }] };
    const scan = vi.mocked(scanOCR).mockClear();
    scan.mockResolvedValueOnce({ raw_text: "first" } as Awaited<ReturnType<typeof scanOCR>>).mockRejectedValueOnce(new Error("held"));
    await expect(scanPdf(pdf, "general")).rejects.toThrow("held");
    expect(scan.mock.calls.map(([r]) => r.save_history)).toEqual([false, false]);
    scan.mockClear();
    await expect(scanPdf(pdf, "general", () => !scan.mock.calls.length)).rejects.toMatchObject({ name: "AbortError" });
    expect(scan.mock.calls.map(([r]) => r.save_history)).toEqual([false]);
  });

  it("enforces the combined text budget before saving, including page markers", async () => {
    const scan = vi.mocked(scanOCR).mockClear();
    const pdf = { kind: "pdf" as const, name: "mixed.pdf", pages: [{ text: "ก".repeat(29_999), scan: "image" }, { text: "ข" }] };
    await expect(scanPdf(pdf, "general")).rejects.toMatchObject({ reason: "text_too_long" });
    expect(scan.mock.calls.some(([r]) => r.save_history)).toBe(false);
  });

  it("reads the verified page and keeps contrast changes in the preview", async () => {
    const page = { image: "contrast", original: "checked" };
    for (const pages of [[page], [page, { text: "memo" }]]) {
      vi.mocked(scanOCR).mockClear();
      await scanPdf({ kind: "pdf", name: "scan.pdf", pages }, "general");
      expect(scanOCR).toHaveBeenNthCalledWith(1, expect.objectContaining({ image_base64: "checked" }));
    }
  });

  it("names the pages that had no readable text", async () => {
    const res = await scanPdf({ kind: "pdf", name: "m.pdf", pages: [{ text: "หน้าแรก" }, { text: "  " }, { text: "หน้าสาม" }, { text: "" }] }, "accounting");
    expect(res.id).toBe("scan-1");
    expect(res.blank_pages).toEqual([2, 4]);
  });

  it("adds nothing when every page has text", async () => {
    const res = await scanPdf({ kind: "pdf", name: "m.pdf", pages: [{ text: "หนึ่ง" }, { text: "สอง" }] }, "accounting");
    expect(res.blank_pages).toBeUndefined();
  });
});
