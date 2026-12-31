import { expect, it, vi } from "vitest";
import AttachmentPreviewModal from "../components/ai/AttachmentPreviewModal";
import { elements, mountAiPage } from "./mountAiPage";

const pdf = {
  id: "sample", filename: "ใบเสร็จ.pdf", content_type: "application/pdf", size_bytes: 20, scan_status: "clean",
  sha256: "0".repeat(64), preview_url: "/api/v2/storage/files/sample/preview", download_url: "/api/v2/storage/files/sample",
};

it.each(["web", "ios", "android"])("keeps PDF download available with an allowed viewer in %s", async platform => {
  const ui = await mountAiPage(<AttachmentPreviewModal file={pdf} onClose={vi.fn()} />,
    () => new Response("%PDF-1.7", { headers: { "Content-Type": "application/pdf" } }), () => {
      if (platform === "ios") Object.assign(window, { webkit: { messageHandlers: { obserpNative: {} } } });
      if (platform === "android") Object.assign(window, { obserpNativeAndroid: {} });
    });
  const dialog = ui.get("attachment-preview");
  await vi.waitFor(() => expect(elements(dialog).some(el => el.tagName === "IFRAME")).toBe(true));
  expect(ui.get("attachment-download").getAttribute("href")).toBe(pdf.download_url);
  expect(elements(dialog).some(el => el.getAttribute("target") === "_blank")).toBe(platform === "web");
});
