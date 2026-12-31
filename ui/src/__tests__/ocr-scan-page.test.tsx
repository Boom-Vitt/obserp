import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import OcrWorkbenchPanel from "../components/ai/OcrWorkbenchPanel";
import type { OCREnginesResponse, OCRHistoryItem } from "../components/ai/streamClient";
import { I18nProvider, useI18n } from "../lib/i18n";
import { formatDateValue } from "../lib/labels";
import { elements, json, mountAiPage } from "./mountAiPage";

// The panel reads ?scan=<id> (a receipt sent from ถาม AI); this render has no router.
vi.mock("@tanstack/react-router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@tanstack/react-router")>()),
  useSearch: () => ({}),
}));

const MODEL = "mlx-community/Qwen3.8-27B-4bit";
const STAMP = "2026-12-05T10:40:16.738179+00:00";

// The page title and badge from OcrPage (workspace/index.tsx), without the router it needs.
function PageHead() {
  const { routeTitle, t } = useI18n();
  return (
    <p>
      {routeTitle("ocr")} {t("localPrivacyBadge")}
    </p>
  );
}

function renderScanPage(): string {
  const qc = new QueryClient();
  const engines: OCREnginesResponse = {
    available: true,
    provider: "mlx",
    engines: [{ id: MODEL, label: MODEL, kind: "vision", recommended: true }],
    tesseract_available: false,
  };
  const row = {
    id: "0b4c7a7e-2d1f-4c55-9a51-5d7b0f3c9e11",
    created_at: STAMP,
    result: { model: MODEL, filename: "receipt.png", fields: { vendor: "ร้านมะลิ", documentNumber: "INV-0012", totalSatang: 150_000_000 } },
  } as unknown as OCRHistoryItem;
  qc.setQueryData(["ai", "ocr", "engines"], engines);
  qc.setQueryData(["ai", "ocr", "history"], { items: [row] });
  return renderToStaticMarkup(
    <QueryClientProvider client={qc}>
      <I18nProvider>
        <PageHead />
        <OcrWorkbenchPanel />
      </I18nProvider>
    </QueryClientProvider>,
  );
}

describe("scan page (/ocr)", () => {
  it("never shows the model name; an admin sees it only in settings", () => {
    const html = renderScanPage();
    expect(html).not.toContain(MODEL);
    expect(html).not.toContain("Qwen");
    expect(html).not.toContain("<select aria-label=\"OCR Vision model\"");
  });

  it("speaks Thai to the owner: no English jargon and no satang wording", () => {
    const html = renderScanPage();
    for (const english of ["Local Loopback", "Vision AI", "RAG", "PNG/JPEG/WebP", "OCR", "Raw Text", "no total"]) {
      expect(html, english).not.toContain(english);
    }
    expect(html).not.toContain("สตางค์");
    expect(html).toContain("สแกนเอกสาร");
    expect(html).toContain("ประมวลผลในเครื่องนี้");
  });

  it("shows each saved scan with a Thai date in Bangkok time and a baht total after revalidation", async () => {
    expect(renderScanPage()).not.toContain("ร้านมะลิ");
    const ui = await mountAiPage(<OcrWorkbenchPanel />, url => url.endsWith("/ocr/history")
      ? json({ items: [{ id: "receipt", created_at: STAMP, result: { fields: { vendor: "ร้านมะลิ", totalSatang: 150_000_000 } } }] })
      : json({ items: [] }));
    const html = ui.get("ocr-history-row").textContent;
    expect(html).not.toContain(STAMP);
    const when = formatDateValue(STAMP, "th");
    expect(when).toMatch(/^5 ธ\.ค\. 2569/);
    expect(when).toContain("17:40");
    expect(html).toContain(when);
    expect(html).toContain("฿1,500,000.00");
    expect(html).toContain("ร้านมะลิ");
    expect(elements(ui.container).some(el => el.getAttribute("aria-label") === "ลบ ร้านมะลิ")).toBe(true);
  });
});
