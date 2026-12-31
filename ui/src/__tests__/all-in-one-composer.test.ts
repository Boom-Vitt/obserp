import { afterEach, describe, expect, it, vi } from "vitest";
import { composerEnterSends, isMobileOrTouchInput } from "../components/ai/AiChat";
import { composerIntentRoute, formatTimer, objectRows, ocrRows } from "../components/ai/AllInOneResultCards";
import type { OCRScanResult } from "../components/ai/streamClient";
import type { VisionIdentifyResponse } from "../lib/visionClient";

describe("all-in-one composer helpers", () => {
  it("routes an attached image by the picked intent and anything else to the chat", () => {
    expect(composerIntentRoute("ocr", true)).toBe("ocr");
    expect(composerIntentRoute("object", true)).toBe("object");
    expect(composerIntentRoute("ask", true)).toBe("ask");
    expect(composerIntentRoute("ocr", false)).toBe("ask");
    expect(composerIntentRoute("object", false)).toBe("ask");
  });

  it("formats the dictation timer as mm:ss", () => {
    expect(formatTimer(0)).toBe("00:00");
    expect(formatTimer(7.9)).toBe("00:07");
    expect(formatTimer(65)).toBe("01:05");
    expect(formatTimer(3600)).toBe("60:00");
    expect(formatTimer(-3)).toBe("00:00");
  });

  it("normalises object rows: label or category, count at least 1, confidence as a clamped percent", () => {
    const objects = [
      { label: "Chair", category: "furniture", count: 3, confidence: 0.914, notes: "" },
      { label: "", category: "box", count: 0, confidence: 1.4, notes: "" },
      { label: "Pen", category: "office", count: Number.NaN, confidence: Number.NaN, notes: "" },
    ] as VisionIdentifyResponse["objects"];
    expect(objectRows({ objects }).map(({ item, count, pct }) => [item, count, pct])).toEqual([
      ["Chair", 3, 91],
      ["box", 1, 100],
      ["Pen", 1, 0],
    ]);
    expect(objectRows({ objects: [] })).toEqual([]);
  });

  it("lists only the scanned fields that were read, with money in baht", () => {
    const fields = { vendor: "ร้านดี", date: "2026-12-01", documentNumber: "", taxId: null, totalSatang: 123456 } as unknown as OCRScanResult["fields"];
    expect(ocrRows({ fields }, true)).toEqual([
      ["ผู้ขาย / ร้านค้า", "ร้านดี"],
      ["วันที่", "2026-12-01"],
      ["ยอดรวม", "฿1,234.56"],
    ]);
    expect(ocrRows({ fields }, false).map(([label]) => label)).toEqual(["Vendor", "Date", "Total"]);
  });

  describe("composer Enter key handling (desktop vs mobile/touch)", () => {
    afterEach(() => {
      vi.unstubAllGlobals();
    });

    it("sends on plain Enter for desktop fine pointer, and inserts newline on Shift+Enter or IME composing", () => {
      expect(composerEnterSends({ key: "Enter", shiftKey: false, nativeEvent: { isComposing: false } }, false)).toBe(true);
      expect(composerEnterSends({ key: "Enter", shiftKey: true, nativeEvent: { isComposing: false } }, false)).toBe(false);
      expect(composerEnterSends({ key: "Enter", shiftKey: false, nativeEvent: { isComposing: true } }, false)).toBe(false);
      expect(composerEnterSends({ key: "a", shiftKey: false, nativeEvent: { isComposing: false } }, false)).toBe(false);
    });

    it("never sends on Enter for mobile/touch so soft-keyboard Enter inserts a newline", () => {
      expect(composerEnterSends({ key: "Enter", shiftKey: false, nativeEvent: { isComposing: false } }, true)).toBe(false);
    });

    it("detects mobile viewport (<=768px) or coarse pointer as mobile/touch input", () => {
      vi.stubGlobal("window", { matchMedia: (q: string) => ({ matches: q.includes("max-width: 768px") }) });
      expect(isMobileOrTouchInput()).toBe(true);

      vi.stubGlobal("window", { matchMedia: (q: string) => ({ matches: q.includes("pointer: coarse") }) });
      expect(isMobileOrTouchInput()).toBe(true);

      vi.stubGlobal("window", { matchMedia: () => ({ matches: false }) });
      expect(isMobileOrTouchInput()).toBe(false);
    });
  });
});
