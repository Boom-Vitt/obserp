import { act } from "react";
import { expect, it, vi } from "vitest";
import { mountBotUi } from "./botChatFixture";
import AiChat from "../components/ai/AiChat";
import { AttachmentStrip } from "../components/ai/ChatAttachments";
import { AI_ERP_CONVERSATION_KEY } from "../lib/aiChat";
import { KB_CONVERSATION_KEY } from "../lib/kbAssistant";
import { byTestId, fire } from "./fakeDom";
import { elements, json } from "./mountAiPage";

const name = "งบประมาณ  " + "รายละเอียด".repeat(16) + "-最終版.xlsx";
const file = {
  id: "book", filename: name, content_type: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  size_bytes: 1800, scan_status: "clean", sha256: "cafebabe".repeat(8),
  preview_url: "https://untrusted.invalid/preview", download_url: "https://untrusted.invalid/download",
};
const second = { ...file, id: "other", filename: "notes.txt", content_type: "text/plain", scan_status: "sanitized" };
const blocked = { ...file, id: "blocked", filename: "excluded.pdf", scan_status: "blocked" };
const storage = "/api/v2/storage/files";

it.each([
  ["erp", "th", 503, "attachment_review_unavailable", "ยังตรวจไฟล์ไม่ได้"],
  ["kb", "en", 503, "attachment_review_unavailable", "File review is unavailable"],
  ["erp", "en", 422, "attachment_unreadable", "No readable text"],
  ["kb", "th", 422, "patient_data_blocked", "ยังไม่อนุญาตให้เก็บหรือส่งต่อ"],
] as const)("shows the %s file refusal once in %s without retrying (%s %s)", async (thread, locale, status, error, expected) => {
  const kb = thread === "kb";
  const ui = await mountBotUi(<AiChat />, url => {
    if (url.endsWith("/conversations?id=active")) return json({ item: { id: "active", messages: [] } });
    if (url === storage) return json(second);
    if (url.includes("/kb/ask") || url.endsWith("/ai/chat")) return json({ error, message: "ข้อมูลลับ private-detail" }, status);
  }, () => {
    localStorage.setItem("obserp:locale", locale);
    localStorage.setItem(kb ? KB_CONVERSATION_KEY : AI_ERP_CONVERSATION_KEY, "active");
  });
  await fire(ui.get("ai-image-input"), "onChange", { target: { files: [new File(["test"], second.filename)] } });
  await ui.change("kb-input", "Read this file");
  await ui.click("kb-send");
  expect(ui.container.textContent).toContain(expected);
  expect(ui.container.textContent).not.toMatch(/ข้อมูลลับ|private-detail|attachment_review_unavailable|patient_data_blocked/);
  expect(ui.find("kb-ai-needs-mac")).toBeNull();
  const sends = ui.fetcher.mock.calls.filter(([url]) => url.includes("/kb/ask") || url.endsWith("/ai/chat"));
  expect(sends.map(([url]) => url.includes("/kb/ask") ? "kb" : "erp")).toEqual([thread]);
  expect(ui.fetcher.mock.calls.filter(([url]) => url === storage)).toHaveLength(1);
});

it("never binds a new camera upload to a redacted chat from a different branch", async () => {
  const ui = await mountBotUi(<AiChat />, url => {
    if (url.endsWith("/conversations?id=wrong")) return json({ item: { id: "wrong", other_site: true, messages: [] } });
    if (url === storage) return json(second);
  }, () => localStorage.setItem(AI_ERP_CONVERSATION_KEY, "wrong"));
  await fire(ui.get("ai-camera-input"), "onChange", { target: { files: [new File(["test"], "IMG.jpg")] } });
  const uploads = ui.fetcher.mock.calls.filter(([url]) => url === storage);
  expect(uploads).toHaveLength(1);
  expect((uploads[0][1]!.body as FormData).has("conversation_id")).toBe(false);
});

it("limits the status to a file scan and explains when to reattach", async () => {
  const ui = await mountBotUi(<AttachmentStrip files={[file]} />, undefined, () => localStorage.setItem("obserp:locale", "en"));
  expect(ui.get("attachment-book").textContent).toContain("2 KB · Scanned");
  expect(ui.container.textContent).toContain("New questions don’t include these files automatically.");
  expect(ui.tags("BUTTON")).toHaveLength(1);
  expect(ui.fetcher).not.toHaveBeenCalled();
});

it.each([true, false])("discloses permitted names locally even when preview fails (en=%s)", async en => {
  const ui = await mountBotUi(<AttachmentStrip files={[file, blocked, second]} />,
    () => json({}, 404), () => { if (en) localStorage.setItem("obserp:locale", "en"); });
  const details = ui.get("attachment-names");
  expect(details.tagName).toBe("DETAILS");
  expect(details.hasAttribute("open")).toBe(false);
  const summary = ui.tags("SUMMARY")[0];
  expect(summary.parentNode === details).toBe(true);
  expect(summary.textContent).toContain(en ? "Full file names for this message" : "ชื่อไฟล์เต็มที่แนบกับข้อความนี้");
  expect(ui.tags("LI").map(el => el.textContent)).toEqual([name, second.filename]);
  expect(ui.tags("UL")[0].getAttribute("class")).toContain("wrap-anywhere");
  expect(ui.container.textContent).not.toMatch(/excluded|cafebabe|untrusted|Verified/);
  expect(ui.container.textContent).toContain(en ? "A scan doesn’t confirm that AI read the file" : "การสแกนไม่ได้ยืนยันว่า AI อ่านไฟล์แล้ว");
  expect(ui.container.textContent).toContain(en ? "Reattach any missing files you need" : "หากขาดไฟล์ที่ต้องใช้ ให้แนบอีกครั้ง");
  expect(elements(ui.container).some(el => el.getAttribute("role") === "alert")).toBe(false);
  expect(ui.fetcher).not.toHaveBeenCalled();

  await ui.click("attachment-book");
  await vi.waitFor(() => expect(ui.get("attachment-preview").textContent).toContain(en ? "Preview unavailable" : "ไม่มีตัวอย่าง"));
  expect(ui.get("attachment-preview").textContent).toContain(name);
  expect(ui.get("attachment-preview").textContent).not.toContain("Verified");
  expect(ui.get("attachment-download").getAttribute("href")).toBe(storage + "/book");
  await ui.click("attachment-close");
  expect(ui.fetcher.mock.calls.map(([url]) => url)).toEqual([storage + "/book/preview"]);
});

it.each(["kb", "erp"] as const)("keeps file names and references on their own %s turns, including retry and edit", async route => {
  const sends: { attachment_ids?: string[] }[] = [];
  const ui = await mountBotUi(<AiChat />, (url, init) => {
    if (url === storage) return json(((init.body as FormData).get("file") as File).name === name ? file : second);
    if (url.endsWith("/route")) return json({ route });
    if (url.endsWith("/ai/conversations") && init.method === "POST") return json({ item: { id: "thread" } });
    if (url.includes("/kb/ask") || url.endsWith("/ai/chat")) {
      sends.push(JSON.parse(String(init.body)));
      const receipt = { saved: true, message_id: "answer-" + sends.length, conversation_id: "thread" };
      if (url.includes("/kb/ask")) return json({ ...receipt, answer: "Reply", citations: [] });
      return new Response('{"type":"token","delta":"Reply"}\n' + JSON.stringify({ ...receipt, type: "done" }) + "\n");
    }
  });
  const attach = (...names: string[]) => fire(ui.get("ai-image-input"), "onChange", {
    target: { files: names.map(n => new File(["test"], n)) },
  });
  const send = async (text: string) => {
    await ui.change("kb-input", text);
    await ui.click("kb-send");
  };
  expect(ui.find("attachment-names")).toBeNull();
  await attach(name, second.filename);
  await ui.click("remove-other");
  expect(ui.get("attachment-names").textContent).toContain(name);
  expect(ui.get("attachment-names").textContent).not.toContain(second.filename);
  expect(ui.container.textContent).not.toContain("แนบอีกครั้ง");
  await send("First");
  await send("Next");
  await attach(name);
  await send("Again");
  await ui.click("chat-regenerate");
  expect(sends.map(body => body.attachment_ids)).toEqual([["book"], undefined, ["book"], ["book"]]);
  expect(JSON.stringify(sends)).not.toMatch(/cafebabe|untrusted|最終版|notes\.txt/);
  const turns = elements(ui.container).filter(el => el.getAttribute("data-testid") === route + "-msg-user");
  expect(turns.map(turn => byTestId(turn, "attachment-names")?.textContent.includes(name))).toEqual([true, undefined, true]);
  expect(turns[1].textContent).toBe("Next");
  expect(ui.container.textContent).not.toContain(second.filename);
  await ui.click(byTestId(turns[2].parentNode!, "msg-actions-trigger")!);
  await ui.click("chat-edit");
  expect(ui.get("remove-book").getAttribute("aria-label")).toContain(name);
  expect(ui.container.textContent).toContain("ชื่อไฟล์เต็มในฉบับร่าง");
  await ui.click("remove-book");
  expect(ui.container.textContent).not.toContain("ชื่อไฟล์เต็มในฉบับร่าง");
  expect(ui.fetcher.mock.calls.filter(([url]) => url.startsWith(storage))).toHaveLength(3);
  await ui.click("kb-new-chat");
  expect(ui.find("attachment-names")).toBeNull();
  expect(ui.container.textContent).not.toContain(name);
});

it.each(["kb", "erp"] as const)("sends and retries files in the restored %s upload conversation despite a conflicting prompt", async thread => {
  const kb = thread === "kb";
  const photo = { ...second, id: "photo", filename: "photo.jpg", content_type: "image/jpeg" };
  const files = kb ? [photo] : [file, second];
  const ui = await mountBotUi(<AiChat />, (url, init) => {
    if (url.endsWith("/conversations?id=active")) return json({ item: { id: "active", messages: [] } });
    if (url === storage) return json(files.find(f => f.filename === ((init.body as FormData).get("file") as File).name));
    if (url.endsWith("/route")) return json({ route: kb ? "erp" : "kb" });
    const receipt = { saved: true, message_id: "reply", conversation_id: "active" };
    if (url.includes("/kb/ask")) return json({ ...receipt, answer: "Reply", citations: [] });
    if (url.endsWith("/ai/chat")) return new Response(JSON.stringify({ ...receipt, type: "done" }) + "\n");
  }, () => localStorage.setItem(kb ? KB_CONVERSATION_KEY : AI_ERP_CONVERSATION_KEY, "active"));
  await fire(ui.get(kb ? "ai-camera-input" : "ai-image-input"), "onChange", {
    target: { files: files.map(f => new File(["test"], f.filename, { type: f.content_type })) },
  });
  const uploads = ui.fetcher.mock.calls.filter(([url]) => url === storage);
  expect(uploads.map(([, init]) => (init!.body as FormData).get("conversation_id"))).toEqual(files.map(() => "active"));
  await ui.change("kb-input", kb ? "ยอดขาย" : "นโยบาย");
  await ui.click("kb-send");
  const sends = () => ui.fetcher.mock.calls.filter(([url]) => url.includes("/kb/ask") || url.endsWith("/ai/chat"))
    .map(([url, init]) => [url.includes("/kb/ask") ? "kb" : "erp", JSON.parse(String(init!.body))]);
  const expected = [thread, expect.objectContaining({ conversation_id: "active", attachment_ids: files.map(f => f.id) })];
  expect(sends()).toEqual([expected]);
  await ui.click("chat-regenerate");
  expect(sends()).toEqual([expected, expected]);
  expect(ui.fetcher.mock.calls.some(([url]) => url.endsWith("/photo/preview") || url.endsWith("/route"))).toBe(false);
});

it("keeps edited KB files and additional uploads together when both conversations exist", async () => {
  const ui = await mountBotUi(<AiChat />, url => {
    if (url.endsWith("/conversations?id=erp")) return json({ item: { id: "erp", messages: [] } });
    if (url.endsWith("/kb/conversations/kb")) return json({ items: [
      { role: "user", content: "Policy", voice: false, attachments: [file] }, { role: "assistant", content: "Reply" },
    ] });
    if (url === storage) return json(second);
    if (url.includes("/kb/ask")) return json({ conversation_id: "kb", message_id: "reply", answer: "Reply", saved: true });
  }, () => {
    localStorage.setItem(KB_CONVERSATION_KEY, "kb");
    localStorage.setItem(AI_ERP_CONVERSATION_KEY, "erp");
  });
  await ui.click("msg-actions-trigger");
  await ui.click("chat-edit");
  await fire(ui.get("ai-image-input"), "onChange", { target: { files: [new File(["test"], second.filename)] } });
  const upload = ui.fetcher.mock.calls.find(([url]) => url === storage)![1]!.body as FormData;
  expect(upload.get("conversation_id")).toBe("kb");
  await ui.change("kb-input", "ยอดขาย");
  await ui.click("kb-send");
  const send = ui.fetcher.mock.calls.find(([url]) => url.includes("/kb/ask"));
  expect(JSON.parse(String(send?.[1]?.body))).toMatchObject({ conversation_id: "kb", attachment_ids: ["book", "other"] });
});

it("keeps an unbound file routable after stopping before the first route is chosen", async () => {
  const ui = await mountBotUi(<AiChat />, (url, init) => {
    if (url === storage) return json(file);
    if (url.endsWith("/ai/conversations") && init.method === "POST") return json({ item: { id: "new" } });
    if (url.endsWith("/ai/chat")) return new Response('{"type":"done","conversation_id":"new","saved":true}\n');
  });
  await fire(ui.get("ai-image-input"), "onChange", { target: { files: [new File(["test"], name)] } });
  await ui.change("kb-input", "First");
  ui.fetcher.mockImplementationOnce((_, init) => new Promise((_, reject) =>
    init?.signal?.addEventListener("abort", () => reject(init.signal?.reason))));
  await ui.click("kb-send");
  await ui.click("ai-stop");
  await ui.change("kb-input", "ยอดขาย");
  await ui.click("kb-send");
  const sends = ui.fetcher.mock.calls.filter(([url]) => url.endsWith("/ai/chat"));
  expect(sends.map(([, init]) => JSON.parse(String(init?.body)).attachment_ids)).toEqual([["book"]]);
});

it("filters restored history before describing files and shows nothing on a rejected-only turn", async () => {
  const ui = await mountBotUi(<AiChat />, url => {
    if (url.endsWith("/conversations?id=active")) return json({ item: { id: "active", messages: [
      { role: "user", content: "Old", attachments: [blocked, second] },
      { role: "assistant", content: "Reply", attachments: [file] },
      { role: "user", content: "New", attachments: [blocked] },
    ] } });
  }, () => localStorage.setItem(AI_ERP_CONVERSATION_KEY, "active"));
  expect(ui.get("attachment-names").textContent).toContain(second.filename);
  expect(ui.container.textContent).not.toMatch(/excluded|最終版|cafebabe|untrusted/);
  expect(elements(ui.container).filter(el => el.getAttribute("data-testid") === "erp-msg-user").at(-1)?.textContent).toBe("New");
  expect(ui.fetcher.mock.calls.some(([url]) => url.startsWith(storage))).toBe(false);
});

it.each([true, false])("keeps a legacy edited attachment visible without promising an AI read (pdf=%s)", async pdf => {
  const doc = "รายงาน".repeat(20) + ".pdf";
  const ui = await mountBotUi(<AiChat />, url => {
    if (url.endsWith("/conversations?id=active")) return json({ item: { id: "active", messages: [
      { role: "user", content: "First" },
      { role: "assistant", content: "Reply", ...(pdf ? { ocr_id: "scan", doc } : { image: "data:image/png;base64,YQ==" }) },
    ] } });
  }, () => localStorage.setItem(AI_ERP_CONVERSATION_KEY, "active"));
  await ui.click("msg-actions-trigger");
  await ui.click("chat-edit");
  const row = ui.get("ai-image-attached");
  expect(row.textContent).toContain(pdf ? doc : "ตรวจสอบก่อนบันทึก");
  expect(row.textContent).not.toContain("AI จะอ่าน");
  expect(elements(row).find(el => el.tagName === "SPAN")?.getAttribute("class")).toContain("wrap-anywhere");
  expect(ui.find("attachment-names")).toBeNull();
});

it("keeps pending file removal and errors separate from scan results", async () => {
  const ui = await mountBotUi(<AiChat />, () => undefined, () => localStorage.setItem("obserp:locale", "en"));
  let finish!: (response: Response) => void;
  ui.fetcher.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  const add = () => fire(ui.get("ai-image-input"), "onChange", { target: { files: [new File(["test"], name)] } });
  await add();
  expect(ui.container.textContent).toContain("Scanning…");
  expect(ui.get("attachment-names").textContent).toContain(name);
  expect(ui.container.textContent).not.toMatch(/A scan doesn’t|reattach/);
  expect(ui.get("kb-send").hasAttribute("disabled")).toBe(true);
  await ui.click("remove-0");
  await act(async () => finish(json(file)));
  expect(ui.find("attachment-names")).toBeNull();
  ui.fetcher.mockResolvedValueOnce(json({ reason: "rejected" }, 422));
  await add();
  expect(ui.get("attachment-error").getAttribute("role")).toBe("alert");
  const error = ui.get("attachment-error").textContent;
  await fire(ui.get("ai-image-input"), "onChange", { target: { files: [] } });
  expect(ui.find("attachment-error")?.textContent).toBe(error);
  expect(ui.find("attachment-names")).toBeNull();
  expect(ui.container.textContent).not.toContain(name);
});
