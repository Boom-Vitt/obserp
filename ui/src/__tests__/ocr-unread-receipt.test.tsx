import { act, useState } from "react";
import { expect, it, vi } from "vitest";
import { AuthContext, useAuthSession } from "../components/AuthGate";
import OcrWorkbenchPanel, { plainScanText } from "../components/ai/OcrWorkbenchPanel";
import { fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async (original) => ({ ...(await original<typeof import("@tanstack/react-router")>()), useSearch: () => ({}) }));
vi.mock("../components/ai/attachments", async (original) => ({
  ...(await original<typeof import("../components/ai/attachments")>()),
  prepareAttachment: async (file: File) => ({ kind: "image", name: file.name, dataUrl: "data:image/png;base64,AA==" }),
}));

const today = new Date(Date.now() + 7 * 3_600_000).toISOString().slice(0, 10);

async function scan(fields: object) {
  let show = (_: boolean) => {};
  const Page = () => {
    const [open, setOpen] = useState(true);
    show = setOpen;
    return <AuthContext.Provider value={{ ...useAuthSession(), session: { authenticated: true, role: "owner", session_id: "s1", permissions: [] } as never }}>
      {open && <OcrWorkbenchPanel />}</AuthContext.Provider>;
  };
  const posts: Record<string, unknown>[] = [];
  const result = { id: "S1", mode: "accounting", scan_status: "sanitized", raw_text: "100\n200", fields, warnings: [], duration_ms: 1, raster_sha256: "ab" };
  const ui = await mountAiPage(<Page />, (url, init) => {
    if (url.endsWith("/ocr/scan")) return json(result);
    if (url.endsWith("/ocr/history?id=S1")) return json({ items: [{ id: result.id, result }] });
    if (url.endsWith("/expenses/seen")) return json({ seen: false, same_picture: false, numbers: [] });
    if (url.endsWith("/expenses") && init?.method === "POST") { posts.push(JSON.parse(String(init.body))); return json({ item: { id: "C1", claim_no: "EXP-1", receipt_replayed: false } }, 201); }
    return json({ items: [] });
  }, () => localStorage.setItem("obserp:locale", "en"));
  await fire(ui.get("workbench-scan-file"), "onChange", { target: { files: [new File(["x"], "r.png")], value: "" } });
  await settle();
  const input = (id: string) => elements(ui.container).find((e) => e.getAttribute("id") === id) as FakeElement;
  const type = (id: string, value: string) => fire(input(id), "onChange", { target: { value } });
  const value = (id: string) => (input(id) as unknown as { value: string }).value;
  return { ...ui, posts, type, value, text: () => ui.container.textContent, toggle: async (open: boolean) => { await act(async () => show(open)); await settle(); } };
}

it("shows a scanned table as rows, not LaTeX, and leaves other text alone", () => {
  expect(plainScanText(String.raw`Shop
\begin{tabular}{ccc}
Item & Qty & Baht\\
Rice \& egg & 1 & 60.00\\ \hline
Total & \multicolumn{2}{c}{150.00}\\
\end{tabular}
Thanks & bye`)).toBe("Shop\nItem  Qty  Baht\nRice & egg  1  60.00\nTotal  150.00\nThanks & bye");
  expect(plainScanText("a \\\\ b & c\n\n$5")).toBe("a \\\\ b & c\n\n$5");
});

it("never calls a receipt without a believable total or date a success, and offers a new photo first", async () => {
  const ui = await scan({ vendor: "100" });
  expect(ui.text()).not.toContain("Scan complete");
  expect(ui.get("ocr-problem").textContent).toContain("Could not read the total and the date");
  expect(ui.get("ocr-retake").textContent).toBe("Take a new photo");
  await ui.type("ocr-document-date", today);
  const camera = ui.get("workbench-camera");
  const click = vi.fn();
  Object.assign(camera, { click });
  Object.assign(ui.get("workbench-scan-file"), { click: vi.fn() });
  await ui.click("ocr-retake");
  expect(click).toHaveBeenCalledOnce();
  await fire(camera, "onChange", { target: { files: [] } });
  expect(ui.value("ocr-document-date")).toBe(today);
  expect(ui.get("ocr-problem").textContent).toContain("Could not read the total.");
  await ui.type("ocr-total", "150");
  expect(ui.find("ocr-problem")).toBeNull();
});

it("reopens edits to the transcription alone after the expense was saved", async () => {
  const ui = await scan({ vendor: "Mali", date: today, totalSatang: 15_000 });
  await ui.type("ocr-category", "food");
  await fire(ui.get("ocr-confirm-checkbox"), "onChange", { target: { checked: true } });
  await ui.click("ocr-save-expense");
  await ui.type("ocr-raw-text", "Mali 150 THB");
  await ui.toggle(false);
  await ui.toggle(true);
  const raw = elements(ui.container).find(el => el.getAttribute("id") === "ocr-raw-text");
  expect((raw as unknown as HTMLTextAreaElement).defaultValue).toBe("Mali 150 THB");
  expect(ui.get("ocr-save-expense").hasAttribute("disabled")).toBe(true);
  expect(ui.posts).toHaveLength(1);
});

it("keeps the picture with the claim and what was typed when the page is left and opened again", async () => {
  const ui = await scan({ vendor: "Mali", date: today, totalSatang: 15_000 });
  expect(ui.text()).toContain("Scan complete");
  expect(ui.find("ocr-problem")).toBeNull();
  await ui.type("ocr-category", "food");
  await ui.toggle(false);
  expect(ui.find("ocr-category")).toBeNull();
  await ui.toggle(true);
  expect(ui.value("ocr-category")).toBe("food");
  await fire(ui.get("ocr-confirm-checkbox"), "onChange", { target: { checked: true } });
  await settle();
  await ui.click("ocr-save-expense");
  expect(ui.posts[0]).toMatchObject({ vendor: "Mali", category: "food", reviewed_receipt: { scan_id: "S1", picture: "data:image/png;base64,AA==" } });
  await ui.toggle(false);
  await ui.toggle(true);
  expect(ui.find("ocr-result-view")).toBeNull();
});
