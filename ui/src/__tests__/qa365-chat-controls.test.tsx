import { act, type ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import AiChat, { KbMessageBubble } from "../components/ai/AiChat";
import { chatSnapshotKey } from "../components/ai/chatHistory";
import { MicroCsatBar } from "../components/feedback/MicroCsatBar";
import { getActiveBotId, setActiveBotId } from "../lib/aiBotsApi";
import { AI_ERP_CONVERSATION_KEY, type AiMode } from "../lib/aiChat";
import { KB_CONVERSATION_KEY } from "../lib/kbAssistant";
import { FakeElement, fire } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const navigate = vi.fn();
vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
  useNavigate: () => navigate,
  useSearch: () => ({}),
}));

afterEach(async () => {
  await act(async () => setActiveBotId(null));
  navigate.mockClear();
});

const bots = [
  { id: "policy", name: "Policy", effective_tools: ["search_knowledge_rag"], rag_scope: { include_kb: true, include_erp: false } },
  { id: "general", name: "General", effective_tools: [], rag_scope: { include_kb: true, include_erp: true } },
];

function chat({ session, en, mode, messages, thread }: {
  session?: Partial<SessionInfo>; en?: boolean; mode?: AiMode; messages?: object[]; thread?: "erp" | "kb";
} = {}) {
  return mountAiPage(
    <AuthContext.Provider value={{
      ready: true, status: "authenticated", session: { authenticated: true, permissions: ["assistant:access", "assistant:create"], ...session },
      signOut: async () => {}, clearLanding() {}, landing: false,
    }}>
      <AiChat seedPrompt={mode && "Draft"} seedMode={mode} />
    </AuthContext.Provider>,
    url => {
      if (url.endsWith("/ai/bots")) return json({ items: bots });
      if (url.endsWith("/storage/files")) return json({
        id: "photo", filename: "image.jpg", content_type: "image/jpeg", size_bytes: 5, sha256: "a".repeat(64), scan_status: "sanitized",
      }, 201);
      return json({ items: [] });
    },
    client => {
      Object.assign(FakeElement.prototype, { scrollTo() {} });
      if (en) localStorage.setItem("obserp:locale", "en");
      if (thread) {
        localStorage.setItem(thread === "erp" ? AI_ERP_CONVERSATION_KEY : KB_CONVERSATION_KEY, "thread");
        client.setQueryData(chatSnapshotKey(), { kb: null, erp: null, [thread]: "thread", order: "", messages: [] });
      }
      if (messages) {
        // Reader controls belong to the in-memory reply. Server history carries no search targets.
        localStorage.setItem(AI_ERP_CONVERSATION_KEY, "thread");
        client.setQueryData(chatSnapshotKey(), { kb: null, erp: "thread", order: "",
          messages: messages.map((m, i) => ({ ...m, id: "thread-" + i, source: "erp", saved: true })) });
      }
    },
  );
}

describe("117 · composer choices", () => {
  it.each([
    [["kb:ask"], false, false],
    [["assistant:access"], false, false],
    [["assistant:create"], false, false],
    [["kb:ask", "documents:access"], false, true],
    [["kb:ask", "ocr:access"], false, true],
    [["kb:ask", "expenses:access", "expenses:create"], false, false],
    [["assistant:access", "assistant:create"], true, true],
  ] as const)("checks attach and scan separately for %j", async (permissions, attach, scan) => {
    const ui = await chat({ session: { permissions: [...permissions] } });
    await ui.click("composer-plus");
    expect(!!ui.find("composer-action-image")).toBe(attach);
    expect(!!ui.find("ai-image-input")).toBe(attach);
    expect(!!ui.find("composer-action-camera")).toBe(attach);
    expect(!!ui.find("ai-camera-input")).toBe(attach);
    expect(!!ui.find("composer-action-ocr")).toBe(scan);
    expect(!!ui.find("composer-camera-input")).toBe(scan);
    expect(!!ui.find("composer-flow-input")).toBe(scan);
  });

  it.each(["owner", "admin", "member"])("respects an explicit read-only snapshot on a %s", async role => {
    const ui = await chat({ session: { role, permissions: ["assistant:access"] } });
    await ui.click("composer-plus");
    expect(ui.find("composer-action-image")).toBeNull();
    expect(ui.find("composer-action-camera")).toBeNull();
    expect(ui.find("composer-action-ocr")).toBeNull();
  });

  it.each(["owner", "member"])("keeps legacy owner controls without assuming member grants (%s)", async role => {
    const ui = await chat({ session: { role, permissions: undefined } });
    await ui.click("composer-plus");
    expect(!!ui.find("composer-action-image")).toBe(role === "owner");
    expect(!!ui.find("composer-action-camera")).toBe(role === "owner");
    expect(!!ui.find("composer-action-ocr")).toBe(role === "owner");
  });

  it("refuses file drops and pastes for KB-only access without uploading or changing the draft", async () => {
    const ui = await chat({ session: { permissions: ["kb:ask"] }, en: true });
    const input = ui.get("kb-input");
    await fire(input, "onChange", { target: { value: "my draft" } });
    const form = elements(ui.container).find(n => n.tagName === "FORM" && n.contains(input))!;
    const files = [new File(["demo"], "demo.txt")];
    const props = (form as unknown as Record<string, Record<string, (e: object) => void>>)[Object.keys(form).find(k => k.startsWith("__reactProps$"))!];
    const preventDefault = vi.fn();
    await act(async () => {
      props.onDrop({ preventDefault, dataTransfer: { files } });
      props.onPaste({ preventDefault, clipboardData: { files } });
    });
    expect(preventDefault).toHaveBeenCalledTimes(2);
    expect(ui.fetcher.mock.calls.filter(([url]) => url.includes("/storage/files"))).toEqual([]);
    expect(ui.container.textContent).toContain("cannot attach");
    expect((input as unknown as HTMLTextAreaElement).value).toBe("my draft");
  });

  it.each([false, true])("keeps agent tools out of the attachment menu and leaves the draft intact (en=%s)", async en => {
    const ui = await chat({ en });
    const picker = vi.fn();
    Object.assign(ui.get("ai-image-input"), { click: picker });
    await fire(ui.get("kb-input"), "onChange", { target: { value: "my draft" } });
    await ui.click("composer-plus");
    expect(ui.get("composer-action-image").textContent).toContain(en ? "Attach files" : "แนบไฟล์");
    expect(ui.get("composer-plus-menu").textContent).not.toMatch(/Insert prompt|แทรกข้อความ/);
    expect(ui.find("composer-tool-search_knowledge_rag")).toBeNull();
    expect(ui.get("composer-bot-general").textContent).toContain(en ? "Open bot" : "เปิดแชท");
    expect(ui.get("composer-action-voice").hasAttribute("disabled")).toBe(true);
    expect(picker).not.toHaveBeenCalled();
    await ui.click("composer-action-image");
    expect(picker).toHaveBeenCalledOnce();
    expect(ui.find("composer-plus-menu")).toBeNull();
    expect((ui.get("kb-input") as unknown as HTMLTextAreaElement).value).toBe("my draft");
    expect(getActiveBotId()).toBeNull();
    expect(ui.fetcher.mock.calls.some(([url]) => /\/(ask|chat)(\?|$)/.test(url))).toBe(false);
  });

  it.each(["erp", "kb"] as const)("attaches a camera photo once to the %s draft without OCR or sending", async thread => {
    const en = thread === "kb";
    const ui = await chat({ en, thread });
    const camera = ui.get("ai-camera-input");
    expect(camera.getAttribute("accept")).toBe("image/*");
    expect(camera.getAttribute("capture")).toBe("environment");
    expect((camera as unknown as HTMLInputElement).multiple).toBeFalsy();
    const capture = vi.fn(), picker = vi.fn();
    Object.assign(camera, { click: capture });
    Object.assign(ui.get("ai-image-input"), { click: picker });
    Object.assign(ui.get("composer-camera-input"), { click: picker });
    await ui.click("composer-plus");
    expect(ui.get("composer-action-camera").textContent).toBe(en ? "Take photo" : "ถ่ายรูป");
    await ui.click("composer-action-camera");
    expect(ui.find("composer-plus-menu")).toBeNull();
    expect(capture).toHaveBeenCalledOnce();
    expect(picker).not.toHaveBeenCalled();
    const file = new File(["photo"], "image.jpg", { type: "image/jpeg" });
    const target = { files: [file], value: file.name };
    await fire(camera, "onChange", { target: { files: [], value: "" } });
    await fire(camera, "onChange", { target });
    expect(target.value).toBe("");
    const uploads = ui.fetcher.mock.calls.filter(([url]) => url.endsWith("/storage/files"));
    expect(uploads).toHaveLength(1);
    const body = uploads[0][1]?.body as FormData;
    expect(body.get("scope")).toBe(thread === "erp" ? "chat" : "kb");
    expect(body.get("conversation_id")).toBe("thread");
    expect((body.get("file") as File).name).toBe(file.name);
    expect(ui.get("attachment-photo").textContent).toContain(file.name);
    expect(ui.fetcher.mock.calls.some(([url]) => /\/(ask|chat|ocr\/scan)(\?|$)/.test(url))).toBe(false);
  });

  it("retains bot-only visibility, skips disabled choices and returns focus on Escape", async () => {
    const ui = await chat({ session: { bot_only_mode: true } });
    await ui.click("composer-plus");
    expect(ui.find("composer-action-ocr")).toBeNull();
    const menu = ui.get("composer-plus-menu");
    Object.assign(menu, { querySelectorAll: (selector: string) => elements(menu).filter(e =>
      e.getAttribute("role") === "menuitem" && !(selector.includes(":not(:disabled)") && e.hasAttribute("disabled"))) });
    const key = (key: string) => act(async () => { ui.win.dispatchEvent(Object.assign(new Event("keydown"), { key })); });
    ui.get("composer-action-image").focus();
    await key("ArrowDown");
    expect(ui.win.document.activeElement === ui.get("composer-bot-policy")).toBe(true);
    await key("Escape");
    expect(ui.find("composer-plus-menu")).toBeNull();
    expect(ui.win.document.activeElement === ui.get("composer-plus")).toBe(true);
  });
});

describe("119 · empty chat", () => {
  it("follows the selected bot and describes search settings without granting access", async () => {
    setActiveBotId("policy");
    const ui = await chat();
    expect(ui.get("kb-empty").textContent).toContain("Policy");
    expect(ui.get("kb-empty").textContent).not.toContain("ERP");
    await ui.click("composer-plus");
    await ui.click("composer-bot-general");
    expect(getActiveBotId()).toBe("general");
    const intro = ui.get("kb-empty").textContent;
    expect(intro).toContain("General");
    expect(intro).toContain("คลังความรู้");
    expect(intro).toContain("ERP");
    expect(intro).toContain("สิทธิ์");
    expect(intro).not.toMatch(/เท่านั้น|Policy/);
  });

  it.each(["auto", "erp", "kb"] as const)("reflects %s routing without borrowing the first listed bot", async mode => {
    const ui = await chat({ en: true, mode });
    const intro = ui.get("kb-empty").textContent;
    expect(intro).not.toContain("Policy");
    if (mode === "kb") expect(intro).not.toContain("ERP");
    else expect(intro).toContain("ERP");
    if (mode !== "erp") expect(intro).toContain("knowledge base");
  });

  it.each([{ permissions: ["kb:ask"] }, { surface_mode: "harness" as const }])("avoids ERP promises on restricted surfaces", async session => {
    setActiveBotId("general");
    const ui = await chat({ session, en: true });
    expect(ui.get("kb-empty").textContent).not.toContain("ERP");
  });

  it("stays neutral when the selected bot is absent from the list", async () => {
    setActiveBotId("unavailable");
    const ui = await chat({ en: true });
    expect(ui.get("kb-empty").textContent).not.toMatch(/ERP|Policy|General|knowledge base/);
  });
});

describe("89–90 · names, articles, search results and graph", () => {
  const title = "Manual.docx";
  const id = "12345678-1234-4123-8123-123456789012";
  const article = { id: "hit", title, source_kind: "kb_article", source_id: id, href: "/kb/articles/" + id };
  const note = { ...article, source_kind: "note", href: "/notes/" + id };
  const answer = { role: "assistant", content: "Source: " + title };

  it("identifies the KB reader action separately from a plain filename", async () => {
    const open = vi.fn();
    const ui = await mountAiPage(<KbMessageBubble msg={{ ...answer, role: "assistant", id: "a",
      citations: [{ article_id: id, title, url: "https://invalid.example/" }] }}
      tx={th => th} onOpenArticle={open} onFeedback={vi.fn()} />, () => json({}));
    expect(ui.get("kb-citation").getAttribute("aria-label")).toContain("เปิดบทความ");
    expect(elements(ui.container).some(e => e.tagName === "A")).toBe(false);
    await ui.click("kb-citation");
    expect(open.mock.calls).toEqual([[id]]);
  });

  it("opens only matched article and note targets via registered readers on request", async () => {
    const ui = await chat({ en: true, session: { permissions: ["assistant:access", "notes:access"] },
      messages: [{ ...answer, rag_hits: [article, article, note] }] });
    const results = ui.get("erp-search-results");
    expect(results.textContent).toContain("Search results");
    expect(elements(results).filter(el => el.tagName === "BUTTON")).toHaveLength(2);
    expect(results.textContent).not.toContain(id);
    expect(navigate).not.toHaveBeenCalled();
    await ui.click("erp-open-article");
    expect(navigate).toHaveBeenCalledWith(expect.objectContaining({ to: "/ai", search: { article: id } }));
    await ui.click("erp-open-note");
    expect(navigate).toHaveBeenLastCalledWith({ to: "/notes/$noteId", params: { noteId: id } });
  });

  it("keeps plain text, hidden notes, mismatches and unsupported targets inert and names the graph", async () => {
    const ui = await chat({ messages: [answer, { ...answer,
      graph_vector_hits: [{ id, kind: "file", label: title, path: "/private/example" }],
      rag_hits: [note, { ...article, href: "" }, { ...article, href: "//other.invalid" },
        { ...article, href: "https://other.invalid" }, { ...article, source_kind: "file" },
        { ...article, source_id: "other" }, { ...article, source_id: "..", href: "/kb/articles/.." },
        { ...article, title: "private/Manual.docx" }, { ...article, title: "https://example.invalid" },
        { ...article, title: id }, { ...article, title: article.href }],
    }] });
    expect(ui.find("erp-search-results")?.textContent).toBeUndefined();
    expect(ui.get("erp-msg-answer").textContent).toContain(title);
    expect(ui.get("erp-show-why").textContent).toContain("กราฟ");
    expect(ui.container.textContent).not.toContain("/private/example");
    expect(navigate).not.toHaveBeenCalled();
  });
});

it.each([false, true])("201 · keeps long optional feedback in a full-width multiline draft until submit (en=%s)", async en => {
  const ui = await mountAiPage(<MicroCsatBar messageId="mock" isMobile />, () => json({}), () => {
    if (en) localStorage.setItem("obserp:locale", "en");
    Object.assign(window, { innerWidth: 320 });
  });
  await ui.click("csat-down");
  const input = ui.get("csat-correction");
  expect(input.tagName).toBe("TEXTAREA");
  expect(Number(input.getAttribute("rows"))).toBeGreaterThanOrEqual(3);
  expect(input.getAttribute("maxLength")).toBe("500");
  expect(input.getAttribute("aria-label")).toContain(en ? "optional" : "ไม่บังคับ");
  expect(input.getAttribute("class")).toContain("w-full");
  expect((input.parentNode as FakeElement).getAttribute("class")).toContain("flex-col");
  const draft = "คำตอบที่ถูกต้อง\n" + "a".repeat(470);
  await fire(input, "onChange", { target: { value: draft } });
  expect(ui.fetcher).toHaveBeenCalledOnce();
  expect(String(ui.fetcher.mock.calls[0][1]?.body)).not.toContain("correction_note");
  await ui.click("csat-submit");
  expect(ui.fetcher).toHaveBeenCalledTimes(2);
  expect(JSON.parse(String(ui.fetcher.mock.calls[1][1]?.body))).toEqual({
    message_id: "mock", route: "/ai", device: "mobile", helpful: false, correction_note: draft,
  });
});
