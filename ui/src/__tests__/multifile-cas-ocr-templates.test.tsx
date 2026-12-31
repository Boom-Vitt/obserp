import { expect, it, vi } from "vitest";
import { mountBotUi } from "./botChatFixture";
import { json } from "./mountAiPage";
import { fire } from "./fakeDom";
import AiChat from "../components/ai/AiChat";
import { AuthContext } from "../components/AuthGate";
import { OcrResultCard } from "../components/ai/AllInOneResultCards";
import { templates } from "../components/ai/OcrTemplates";
import type { OCRScanResult } from "../components/ai/streamClient";
import { parseKbHistory } from "../lib/kbAssistant";

const fileRef = (id: string, filename: string, content_type = "text/plain") => ({
  id,
  filename,
  content_type,
  size_bytes: 450,
  sha256: "abcd1234".repeat(8),
  scan_status: "clean",
  preview_url: `/api/v2/storage/files/${id}/preview`,
  download_url: `/api/v2/storage/files/${id}`,
});

it("uploads multiple files, drops malware, previews clean files and sends only kept references", async () => {
  const pdf = fileRef("a", "invoice.pdf", "application/pdf");
  const photo = fileRef("b", "page.png", "image/png");
  const writes: unknown[] = [];
  const ui = await mountBotUi(<AiChat />, (url, init) => {
    if (url === "/api/v2/storage/files" && init.method === "POST") {
      const file = (init.body as FormData).get("file") as File;
      if (file.name === "bad.pdf") return json({ error: "attachment_rejected", reason: "malware_detected" }, 422);
      return json(file.name === pdf.filename ? pdf : photo);
    }
    if (url.endsWith("/route")) return json({ route: "kb" });
    if (url.includes("kb/ask")) {
      writes.push(JSON.parse(String(init.body)));
      return json({ answer: "read", message_id: "r", conversation_id: "kb1", saved: true, citations: [] });
    }
  });
  await ui.click("composer-plus");
  expect(ui.find("composer-action-object")).toBeNull();
  expect(ui.get("composer-plus-menu").textContent).toContain("แนบไฟล์หรือรูปภาพ");
  // A later duplicate must not hide the refusal from the same batch.
  const files = [pdf.filename, photo.filename, "bad.pdf", pdf.filename].map((name) => new File(["data"], name));
  await fire(ui.get("ai-image-input"), "onChange", { target: { files } });
  expect(ui.get("attachment-error").textContent).toContain("ตรวจสอบ");
  expect(ui.get("attachment-error").textContent).not.toContain("malware_detected");
  expect(ui.doc.body.textContent).not.toContain("bad.pdf");
  expect(ui.get("attachment-a").textContent).toContain(pdf.filename);
  expect(ui.tags("IMG").some((el) => el.getAttribute("src") === photo.preview_url)).toBe(true);
  await ui.click("attachment-a");
  await vi.waitFor(() => expect(ui.find("attachment-preview")).toBeTruthy());
  expect(ui.get("attachment-preview").textContent).toContain("abcd1234");
  expect(ui.get("attachment-download").getAttribute("href")).toBe(pdf.download_url);
  await ui.click("attachment-close");
  await ui.click("remove-b");
  await ui.change("kb-input", "summary");
  await ui.click("kb-send");
  expect(writes).toEqual([expect.objectContaining({ attachment_ids: ["a"] })]);
  expect(ui.get("kb-messages").textContent).toContain(pdf.filename);
  expect(parseKbHistory({ items: [{ question: "summary", answer: "read", attachments: [pdf] }] })[0].attachments).toEqual([pdf]);
});

it("keeps one verified copy per draft but allows different files with the same name and reselection after removal", async () => {
  const name = "ใบเสร็จ.txt";
  const first = fileRef("first", name);
  const second = { ...fileRef("second", name), sha256: "e".repeat(64) };
  const responses = [first, { ...first, id: "copy" }, second, { ...first, id: "again" }];
  const ui = await mountBotUi(<AiChat />, url => {
    if (url === "/api/v2/storage/files") return json(responses.shift());
  });
  const pick = (data: string) => fire(ui.get("ai-image-input"), "onChange", { target: { files: [new File([data], name)] } });
  await pick("245");
  await pick("245");
  expect(ui.find("attachment-copy") === null).toBe(true);
  expect(ui.get("attachment-error").textContent).toContain("แนบไฟล์นี้แล้ว");
  await pick("246");
  expect(ui.get("attachment-second").textContent).toContain(name);
  await ui.click("remove-first");
  await pick("245");
  expect(ui.get("attachment-again").textContent).toContain(name);
});

it("caps uploads at ten and never trusts unsafe history URLs or non-clean statuses", async () => {
  const ui = await mountBotUi(<AiChat />, (url, init) => {
    if (url === "/api/v2/storage/files") {
      const file = (init.body as FormData).get("file") as File;
      return json(fileRef(file.name, file.name));
    }
  });
  const files = Array.from({ length: 11 }, (_, i) => new File(["text"], i + ".txt"));
  await fire(ui.get("ai-image-input"), "onChange", { target: { files } });
  expect(ui.fetcher.mock.calls.filter(([url]) => url === "/api/v2/storage/files")).toHaveLength(10);
  expect(ui.get("attachment-error").textContent).toContain("10");
  const file = { ...fileRef("f", "note.txt"), scan_status: "sanitized" };
  const history = parseKbHistory([
    {
      role: "user",
      content: "go",
      attachments: [
        { ...file, scan_status: "blocked" },
        { ...file, content_type: undefined, mime_type: "text/plain", download_url: "javascript:alert(1)" },
      ],
    },
  ]);
  expect(history[0].attachments).toEqual([file]);
});

vi.mock("../components/ai/attachments", async (original) => ({
  ...(await original<typeof import("../components/ai/attachments")>()),
  prepareAttachment: async (file: File) => ({ kind: "image", name: file.name, dataUrl: "data:image/png;base64,YQ==" }),
}));

it("does not create an attachment before a camera scan or retry a refused scan", async () => {
  const posts: string[] = [];
  const ui = await mountBotUi(<AiChat />, url => {
    if (url === "/api/v2/storage/files") {
      posts.push("stored");
      return json(fileRef("scan", "bill.png", "image/png"));
    }
    if (url.endsWith("/ocr/scan")) {
      posts.push("scan");
      return json({ error: "patient_data_blocked", message: "เอกสารนี้มีข้อมูลที่ต้องปกปิด" }, 422);
    }
  });
  await ui.click("composer-plus");
  await ui.click("composer-action-ocr");
  await fire(ui.get("composer-camera-input"), "onChange", { target: { files: [new File(["image"], "bill.png")] } });
  expect(ui.get("composer-flow-error").textContent).toContain("ยังไม่อนุญาตให้เก็บหรือส่งต่อ");
  expect(ui.get("composer-flow-error").textContent).not.toContain("ต้องปกปิด");
  expect(posts).toEqual(["scan"]);
  expect(ui.find("ocr-result-card")).toBeNull();
});

it.each([
  [422, "choose_operating_site", "เลือกสาขา"],
  [409, "operating_site_changed", "สาขาเปลี่ยน"],
  [409, "identity_changed", "บัญชีเปลี่ยน"],
  [422, "unsafe_or_unsupported_file", "ยังไม่อนุญาตให้เก็บหรือส่งต่อ"],
  [422, "patient_data_blocked", "ยังไม่อนุญาตให้เก็บหรือส่งต่อ"],
  [422, "attachment_unreadable", "ไม่พบข้อความที่อ่านได้"],
  [503, "attachment_review_unavailable", "ยังตรวจไฟล์ไม่ได้"],
] as const)("explains %s %s without exposing scanner details or replaying a photo", async (status, error, hint) => {
  let uploads = 0;
  const ui = await mountBotUi(<AiChat />, (url, init) => {
    if (url.endsWith("/storage/files")) {
      uploads++;
      expect(((init.body as FormData).get("file") as File).name).toBe("upload");
      return json({ error, message: "private detail" }, status);
    }
  });
  await fire(ui.get("ai-camera-input"), "onChange", { target: { files: [new File(["image"], "", { type: "image/jpeg" })] } });
  const alert = ui.get("attachment-error").textContent;
  expect(alert).toContain(hint);
  expect(alert).not.toContain("private detail");
  expect(uploads).toBe(1);
  expect(ui.find("attachment-names")).toBeNull();
});

it.each(["th", "en"])("does not present an empty camera scan as a receipt (%s)", async locale => {
  const ui = await mountBotUi(<AiChat />, url => {
    if (url.endsWith("/ocr/scan")) return json({ id: "", raw_text: "", fields: {}, mode: "accounting" });
  }, () => localStorage.setItem("obserp:locale", locale));
  await ui.click("composer-plus");
  await ui.click("composer-action-ocr");
  await fire(ui.get("composer-camera-input"), "onChange", { target: { files: [new File(["x"], "paper.png")] } });
  expect(ui.get("composer-flow-error").textContent).toContain(locale === "th" ? "ไม่พบข้อความที่อ่านได้" : "No readable text");
  expect(ui.find("ocr-result-card")).toBeNull();
  expect(ui.fetcher.mock.calls.filter(([url]) => url.endsWith("/ocr/scan"))).toHaveLength(1);
});

it("explains an Office refusal in chat and warns about embedded images in the separate OCR result", async () => {
  const ui = await mountBotUi(<AiChat />, url => {
    if (url.endsWith("/storage/files")) return json({ reason: "office_media" }, 422);
    if (url.endsWith("/ocr/scan")) return json({ filename: "test.xlsx", mode: "accounting", raw_text: "Paper", fields: {} });
  });
  const files = [new File(["sheet"], "test.xlsx")];
  await fire(ui.get("ai-image-input"), "onChange", { target: { files } });
  expect(ui.get("attachment-error").textContent).toContain("รูปแทรก");
  await ui.click("composer-plus");
  await ui.click("composer-action-ocr");
  await fire(ui.get("composer-flow-input"), "onChange", { target: { files } });
  expect(ui.get("ocr-office-notice").textContent).toContain("รูปแทรก");
});

it.each([[true, true], [true, false], [false, true], [false, false]])("keeps only unambiguous values in chat for one table record=%s structured fields=%s", async (single, structured) => {
  const vendor = single ? "ร้านสมมติ" : "";
  const total = single ? "245.00" : "";
  const rows = templates[0].fields.map(field => ({ ...field, source: "table",
    value: field.key === "vendor" ? vendor : field.key === "total" ? total : "" }));
  const result: OCRScanResult = {
    id: "demo", mode: "accounting", filename: "bill.docx", warnings: [],
    raw_text: "ใบเสร็จ\nผู้ขาย | ยอดรวม\nร้านสมมติ | 245.00" + (single ? "" : "\nร้าน ข | 400.00"),
    fields: structured ? { vendor: "ใบเสร็จ", totalSatang: 40000 } : {}, extracted_fields: rows,
    model: "", engine: "", mime: "text/plain", width: 0, height: 0,
    raster_sha256: "", text_sha256: "", created_at: "2026-12-01", duration_ms: 1,
  };
  const ui = await mountBotUi(
    <AuthContext.Provider value={{ status: "authenticated", ready: true, signOut: async () => {}, landing: false, clearLanding: () => {},
      session: { authenticated: true, user_id: "worker", org_id: "demo", session_id: "session", permissions: ["leave:access", "expenses:access", "expenses:create"] } }}>
      <OcrResultCard result={result} template={templates[0]} onChat={vi.fn()} onDismiss={vi.fn()} />
    </AuthContext.Provider>, () => json({ items: [] }),
  );
  const value = (id: string) => (ui.get(id) as unknown as HTMLInputElement).defaultValue;
  for (const prefix of ["output-", "chat-receipt-"]) {
    expect(value(prefix + "vendor")).toBe(vendor);
    expect(value(prefix + "total")).toBe(total);
  }
  expect(ui.get("chat-receipt-review").hasAttribute("disabled")).toBe(true);
});

it.each(["table", "JSON", "repaired JSON"])("reviews and confirms the original seller and amount deliberately restored from the %s", async editor => {
  const posts: unknown[] = [];
  const result: OCRScanResult = {
    id: "demo", mode: "accounting", raw_text: "Paper", filename: "bill.png", warnings: [],
    fields: { vendor: "Shop A", totalSatang: 24500, date: "2026-12-01" },
    model: "", engine: "", mime: "image/png", width: 1, height: 1,
    raster_sha256: "", text_sha256: "", created_at: "2026-12-01", duration_ms: 1,
  };
  const ui = await mountBotUi(
    <AuthContext.Provider value={{ status: "authenticated", ready: true, signOut: async () => {}, landing: false, clearLanding: () => {},
      session: { authenticated: true, user_id: "worker", org_id: "demo", session_id: "session", permissions: ["leave:access", "expenses:access", "expenses:create"] } }}>
      <OcrResultCard result={result} template={templates[0]} onChat={vi.fn()} onDismiss={vi.fn()} />
    </AuthContext.Provider>,
    (url, init) => {
      if (url.endsWith("/expenses/approver")) return json({ assigned: true, name: "Manager" });
      if (url.endsWith("/ess/me")) return json({ requests: [], expense_reviews: [] });
      if (url.endsWith("/ess/requests") && init.method === "POST") {
        posts.push(JSON.parse(String(init.body)));
        return json({ id: "new", kind: "expense", status: "PENDING", claim_no: "EXP-001" });
      }
    },
  );
  const value = (id: string) => (ui.get(id) as unknown as HTMLInputElement).defaultValue;
  await ui.change("chat-receipt-vendor", "Shop B");
  await ui.change("chat-receipt-total", "130.00");
  if (editor !== "table") {
    await ui.click("output-view");
    const current = JSON.parse(value("output-json"));
    expect(current).toMatchObject({ vendor: "Shop B", total: "130.00" });
    if (editor === "repaired JSON") {
      await ui.change("output-json", "{");
      expect(ui.get("chat-receipt-review").hasAttribute("disabled")).toBe(true);
      expect(ui.get("copy-json").hasAttribute("disabled")).toBe(true);
      await ui.change("chat-receipt-document_no", "R-17");
      await ui.change("output-json", '{"vendor": "Shop A",');
      await ui.change("output-json", JSON.stringify({ ...current, vendor: "Shop A", total: 245 }));
      expect(ui.get("chat-receipt-review").hasAttribute("disabled")).toBe(true);
      expect(ui.get("copy-json").hasAttribute("disabled")).toBe(true);
    }
    await ui.change("output-json", JSON.stringify({ ...current, vendor: "Shop A", total: "245.00" }));
    if (editor === "repaired JSON") {
      expect(value("chat-receipt-document_no")).toBe("R-17");
      expect(JSON.parse(value("output-json"))).toMatchObject({ vendor: "Shop A", total: "245.00", invoice_no: "R-17" });
    }
  } else {
    await ui.change("output-vendor", "Shop A");
    expect(value("chat-receipt-total")).toBe("130.00");
    await ui.change("output-total", "245.00");
  }
  expect(value("chat-receipt-vendor")).toBe("Shop A");
  expect(value("chat-receipt-total")).toBe("245.00");
  await ui.click("chat-receipt-review");
  expect(ui.get("chat-receipt").textContent).toContain("Shop A");
  expect(ui.get("chat-receipt").textContent).toContain("245.00");
  expect(posts).toHaveLength(0);
  await fire(ui.get("chat-receipt-confirm"), "onChange", { target: { checked: true } });
  await ui.click("chat-receipt-send");
  expect(posts).toEqual([expect.objectContaining({ amount_satang: 24500, expense: expect.objectContaining({ vendor: "Shop A" }) })]);
  if (editor === "repaired JSON") expect(posts[0]).toMatchObject({ expense: { document_no: "R-17" } });
});

it("creates a template, scans selected output, edits it, copies, sends to chat and deletes the template", async () => {
  let custom: Record<string, unknown> | null = null;
  const scans: unknown[] = [];
  const writeText = vi.fn(async (_text: string) => {});
  const ui = await mountBotUi(
    <AiChat />,
    (url, init) => {
      if (url === "/api/v2/ai/ocr/templates") {
        if (init.method === "POST") {
          custom = { ...JSON.parse(String(init.body)), id: "custom" };
          return json({ item: custom });
        }
        return json({ items: custom ? [custom] : [] });
      }
      if (url === "/api/v2/ai/ocr/templates/custom" && init.method === "DELETE") {
        custom = null;
        return new Response(null, { status: 204 });
      }
      if (url === "/api/v2/storage/files") return json(fileRef("scan", "order.png", "image/png"));
      if (url === "/api/v2/ai/ocr/scan") {
        scans.push(JSON.parse(String(init.body)));
        return json({
          id: "one",
          raw_text: "Order number: 5",
          fields: {},
          extracted_fields: [{ key: "order", label: "Order number", value: "5" }],
        });
      }
    },
    () => Object.assign(navigator, { clipboard: { writeText } }),
  );
  await ui.click("composer-plus");
  await ui.click("composer-action-ocr");
  expect(ui.get("ocr-template").textContent).toContain("นามบัตร / รายชื่อผู้ติดต่อ");
  expect(ui.get("ocr-template").textContent).toContain("สรุปเอกสารทั่วไป");
  expect(ui.get("composer-camera-input").getAttribute("capture")).toBe("environment");
  expect(ui.get("composer-flow-input").getAttribute("accept")).toContain(".heic");
  await ui.click("ocr-template-new");
  await ui.change("template-name", "Orders");
  await ui.change("template-key-0", "order");
  await ui.change("template-label-0", "Order number");
  await ui.click("template-add");
  await ui.click("template-remove-1");
  await ui.change("template-format", "markdown");
  await ui.click("template-save");
  expect(custom).toMatchObject({ format: "markdown", fields: [{ key: "order", label: "Order number" }] });
  await fire(ui.get("composer-flow-input"), "onChange", { target: { files: [new File(["x"], "order.png")] } });
  expect(scans).toEqual([expect.objectContaining({ output_template: custom })]);
  await ui.change("output-order", "42");
  await ui.click("copy-json");
  expect(JSON.parse(writeText.mock.calls.at(-1)?.[0] ?? "{}")).toEqual({ order: "42" });
  await ui.click("copy-table");
  expect(writeText).toHaveBeenLastCalledWith(expect.stringContaining("Order number\t42"));
  await ui.click("output-chat");
  expect((ui.get("kb-input") as unknown as HTMLTextAreaElement).value).toContain("42");
  await ui.click("composer-plus");
  await ui.click("composer-action-ocr");
  await ui.change("ocr-template", "custom");
  await ui.click("template-delete");
  expect(custom).toBeNull();
});

it("restores a sanitized thumbnail in an ERP thread and sends only attachment IDs for a new turn", async () => {
  const photo = { ...fileRef("old", "photo.png", "image/png"), content_type: undefined, mime_type: "image/png", scan_status: "sanitized" };
  const ui = await mountBotUi(
    <AiChat />,
    (url, init) => {
      if (url === "/api/v2/ai/conversations?id=active")
        return json({ item: { id: "active", messages: [{ role: "user", content: "stored", attachments: [photo] }] } });
      if (url === "/api/v2/storage/files") return json(fileRef("next", "next.txt"));
      if (url.endsWith("/route")) return json({ route: "erp" });
      if (url.endsWith("/chat") && init.method === "POST")
        return new Response('data: {"type":"done","saved":true,"conversation_id":"active"}\n\n');
    },
    () => localStorage.setItem("obserp.ai.erp_conversation_id", "active"),
  );
  expect(ui.get("attachment-old").textContent).toContain("photo.png");
  await fire(ui.get("ai-image-input"), "onChange", { target: { files: [new File(["data"], "next.txt")] } });
  await ui.change("kb-input", "Read this");
  await ui.click("kb-send");
  const body = JSON.parse(String(ui.fetcher.mock.calls.find(([url]) => url.endsWith("/chat"))?.[1]?.body));
  expect(body.attachment_ids).toEqual(["next"]);
  expect(body.attachments).toBeUndefined();
});

it("workbench uses built-in contact fields and keeps invalid edits out of the KB", async () => {
  const { default: Workbench } = await import("../components/ai/OcrWorkbenchPanel");
  let scan: { output_template?: { fields: { key: string }[] } } = {};
  const saved: { body: string }[] = [];
  const ui = await mountBotUi(<Workbench />, (url, init) => {
    if (url.endsWith("/ocr/scan")) {
      scan = JSON.parse(String(init.body));
      return json({
        id: "card",
        fields: {},
        raw_text: "Name",
        duration_ms: 3,
        extracted_fields: [{ key: "full_name", label: "Name", value: "Ada" }],
      });
    }
    if (url.endsWith("/manage/articles")) {
      saved.push(JSON.parse(String(init.body)));
      return json({ ok: true });
    }
  });
  expect(ui.get("workbench-camera").getAttribute("capture")).toBe("environment");
  await ui.change("ocr-template", "contact");
  await fire(ui.get("workbench-scan-file"), "onChange", { target: { files: [new File(["x"], "name.png")] } });
  expect(scan.output_template?.fields.map((f) => f.key)).toEqual(["full_name", "company", "role", "phone", "email", "address"]);
  await ui.click("output-view");
  const data = JSON.parse((ui.get("output-json") as unknown as HTMLTextAreaElement).defaultValue);
  expect(data.full_name).toBe("Ada");
  await ui.change("output-json", "{");
  expect(ui.get("output-kb").hasAttribute("disabled")).toBe(true);
  await ui.change("output-json", JSON.stringify({ ...data, full_name: "Grace" }));
  await ui.click("output-kb");
  expect(saved[0].body).toContain("Grace");
});
