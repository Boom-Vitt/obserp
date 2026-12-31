import { onlineManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ComponentProps, type ContextType } from "react";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import AiChat from "../components/ai/AiChat";
import { AI_OPEN_CHAT_EVENT, resetChatStreamStore } from "../components/ai/chatStreamStore";
import { chatDraftKey, chatKeys, chatSnapshotKey, chatThreadCacheKey, historyListQuery } from "../components/ai/chatHistory";
import { readDraft } from "../components/ai/pendingChat";
import { noteDraft, staffTaskFor } from "../components/ai/staffTask";
import OcrWorkbenchPanel from "../components/ai/OcrWorkbenchPanel";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { botsQueryKey, setActiveBotId } from "../lib/aiBotsApi";
import { AI_ADMIN_SETTINGS_KEY } from "../lib/aiChat";
import { fetchJSON, UNAUTHORIZED_EVENT } from "../lib/api";
import { I18nProvider } from "../lib/i18n";
import { byTestId, FakeDocument, FakeElement, fire, settle, type FakeNode } from "./fakeDom";

vi.mock("@tanstack/react-router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@tanstack/react-router")>()),
  Link: ({ children, to }: { children?: unknown; to?: string }) => <a href={to}>{children as never}</a>,
  useNavigate: () => async (target: (typeof navigated)[number]) => { navigated.push(target); },
  useSearch: () => navigated.at(-1)?.search ?? {},
}));

// Class (AU2c round 4): async work started in chat A finishes after New Chat and writes into the new chat.
// Class (round 5): the same through a close and reopen (one query client across mounts), and A's in-flight work
// blocking or dropping the home box's question. Each source of async work is a row; every row runs start in A ->
// each way to leave A (SWITCHES, online and offline) -> resolve, and the same row run without leaving A must still
// land in A. A new source is a new row; a new way to leave A is a new switch.

// --- fake server: records every request; a request matching `hold` waits for release() or its abort. It keeps real
// history, so a reopened panel restores what each chat said (an empty history hid a merge of two chats).
let calls: string[] = [];
let navigated: { to: string; search?: { scan: string } }[] = [];
let hold: RegExp | null = null;
let listedBots: typeof staffBots | undefined;
let waiting: Array<() => void> = [];
let route: "kb" | "erp" = "kb";
let down503 = false;
let busyReply: "http" | "stream" | null = null;
let voiceAnswers = true;
let transcript = "QA-voice";
let scanned: string[] = [];
const receiptFile = (name: string) => ({
  id: "ref", filename: name, content_type: name.endsWith(".png") ? "image/png" : "application/pdf",
  size_bytes: 4, sha256: "a".repeat(64), scan_status: "clean",
});
let restoredFile: { attachments: ReturnType<typeof receiptFile>[]; ocr_context_id?: string; ocr_unavailable?: boolean } | undefined;
let reuseError: number | "mismatch" | undefined;
let revokedRow = false;
let deniedThread = 0;
let refuseDelete = false;
let workbenchScan = "";
const scanRequests = (from = 0) => calls.slice(from).filter(c => c.startsWith("POST /api/v2/ai/ocr/scan ")).map(c => JSON.parse(c.slice(c.indexOf("{"))));
let rejectScan = false;
let seq = 0;
let queueNow = { place: 0, seated: false, full: false }; // what GET /api/v2/ai/queue reports
type Said = { role: "user" | "assistant"; content: string; message_id: string; voice?: boolean; refused?: boolean };
const kbChats = new Map<string, Said[]>(); // newest last
const erpChats = new Map<string, Said[]>();
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
// A new chat's id comes from its first question: QA1 -> A, QB1 -> B, QS -> S.
const chatOf = (q: string) => (/^Q([A-Z])/.exec(q)?.[1] ?? "A");
const said = (chats: Map<string, Said[]>, id: string, q: string, a: string, voice = false) => {
  const m = ++seq;
  const thread = [...(chats.get(id) ?? []), { role: "user", content: q, message_id: `m-${m}-q`, voice }, { role: "assistant", content: a, message_id: `m-${m}` }] as Said[];
  chats.delete(id);
  chats.set(id, thread);
  return `m-${m}`;
};
const kbAnswer = (q: string, conv?: string, voice?: boolean) => {
  const id = conv ?? `conv-${chatOf(q)}`;
  return { conversation_id: id, message_id: said(kbChats, id, q, `ANS-${q}`, voice), answer: `ANS-${q}`, citations: [], related: [] };
};

function reply(method: string, url: string, body: string): Response {
  if (method === "GET" && url === "/api/v2/ai/bots" && listedBots) return json(listedBots);
  if (method === "GET" && url === "/api/v2/erp/ess/me") return json({ requests: [], payslips: [{ period: "PRIVATE-PAY" }] });
  if (method === "POST" && url === "/api/v2/erp/ess/requests") return json({ id: "synthetic", status: "PENDING" });
  if (method === "GET" && url === "/api/v2/workflow/today") return json({ workflows: [], approvals_waiting: 0 });
  if (method === "GET" && url === "/api/v2/finance/expenses/approver") return json({ assigned: true, name: "Test" });
  if (method === "GET" && url === "/api/v2/workflow/my-work?team=1") return json({ items: [], as_of: "2026-12-20T07:00:00Z" });
  if (method === "GET" && url === "/api/v2/workflow/start-options") return json({ workflows: [], sites: [], paused: [], leads: false, many_cases: false });
  if (method === "GET" && url === "/api/v2/ai/queue") return json(queueNow);
  if (busyReply && method === "POST" && ["/api/v2/ai/chat", "/api/v2/ai/kb/ask", "/api/v2/ai/voice/transcribe"].includes(url.split("?")[0])) {
    if (busyReply === "stream") return new Response(JSON.stringify({ type: "error", code: "ai_busy", message: "private details" }) + "\n");
    return json({ error: "ai_busy", message: "private details" }, 503);
  }
  if (method === "POST" && url.split("?")[0] === "/api/v2/ai/kb/ask") {
    if (down503) return json({ error: "local_ai_unavailable" }, 503);
    const { question: q, conversation_id: conv, voice_input } = JSON.parse(body) as { question: string; conversation_id?: string; voice_input?: boolean };
    return q ? json(kbAnswer(q, conv, voice_input)) : json({ error: "invalid_payload" }, 400);
  }
  if (method === "POST" && url === "/api/v2/ai/route") return json({ route: body.includes("QS") ? "kb" : route }); // the home box's question is a KB one
  if (method === "POST" && url.startsWith("/api/v2/ai/voice/transcribe"))
    return json({ text: transcript, route: "kb_ask", ...(voiceAnswers ? { kb: { answer: "ANS-stale" } } : {}) });
  if (method === "GET" && url === "/api/v2/ai/kb/conversations?limit=1")
    return json({ items: [...kbChats.keys()].slice(-1).map((conversation_id) => ({ conversation_id })) });
  const kbChat = /^\/api\/v2\/ai\/kb\/conversations\/([^/?]+)$/.exec(url)?.[1];
  if (method === "GET" && deniedThread && (kbChat || url.startsWith("/api/v2/ai/conversations?id=")))
    return json({ error: "unavailable" }, deniedThread);
  if (kbChat && !kbChats.has(kbChat)) return json({ error: "not_found" }, 404);
  if (kbChat && method === "GET") return json({ items: kbChats.get(kbChat) });
  if (kbChat && method === "PATCH") {
    const { after } = JSON.parse(body) as { after: string };
    const thread = kbChats.get(kbChat)!;
    kbChats.set(kbChat, after ? thread.slice(0, thread.findIndex((m) => m.message_id === after) + 1) : []);
    return new Response(null, { status: 204 });
  }
  if (method === "POST" && url === "/api/v2/ai/conversations") {
    const id = `erp-${chatOf((JSON.parse(body) as { title: string }).title)}`;
    erpChats.set(id, []);
    return json({ item: { id, title: "", messages: [] } });
  }
  if (method === "GET" && (url === "/api/v2/ai/conversations" || url.startsWith("/api/v2/ai/conversations?"))) {
    const id = new URL(url, "http://127.0.0.1").searchParams.get("id");
    const toItem = (cid: string, messages: Said[]) => ({ id: cid, title: "", messages: messages.map(({ role, content, voice }) => ({
      role, content, voice, ...(cid === "erp-A" && role === "user" ? restoredFile : undefined),
    })) });
    if (id) return erpChats.has(id) ? json({ item: toItem(id, erpChats.get(id)!) }) : json({ error: "not_found" }, 404);
    return json({ items: [...erpChats].map(([cid, messages]) => toItem(cid, messages)) });
  }
  if (method === "PATCH" && url.startsWith("/api/v2/ai/conversations?id=")) {
    const id = decodeURIComponent(url.split("=")[1]);
    erpChats.set(id, (erpChats.get(id) ?? []).slice(0, -(JSON.parse(body) as { drop: number }).drop));
    return json({ ok: true });
  }
  if (method === "POST" && url === "/api/v2/ai/memories/forget") return json({ ok: true, deleted: 0 });
  if (method === "POST" && url === "/api/v2/ai/chat") {
    const { conversation_id: id, message, voice_input } = JSON.parse(body) as { conversation_id?: string; message: string; voice_input?: boolean };
    // A bulk forget list: the server's ask is its own words, and the event carries the memories as saved. The
    // message names the stream's flaw: a cut before done, an error instead of done, a garbled line, a bad list.
    if (message.includes("forget")) {
      const memories = [{ content: "ประชุม (team_red) ทุกจันทร์" }, { content: "ประชุม (team_blue) ทุกจันทร์" }];
      const candidates = message.includes("empty") ? [] : message.includes("nocontent") ? [memories[0], {}] : memories;
      const pending = { type: "memory_event", action: "forget_pending", confirm_token: "tok-1", candidates };
      const events: unknown[] = [
        message.includes("badline") ? "BAD:" + JSON.stringify(pending).slice(0, 60) : pending,
        ...(message.includes("garbled") ? ['BAD:{"type":"token","delta":"ลบ'] : []),
        { type: "token", delta: "พบความจำของคุณที่ตรงกัน 2 รายการ ตามรายการด้านล่าง ยังไม่ได้ลบรายการใด" },
        ...(message.includes("cut") ? [] : message.includes("error") ? [{ type: "error", code: "x" }]
          : [{ type: "done", saved: Boolean(id), reply_source: "memory_forget" }]),
      ];
      const lines = events.map((e) => `${typeof e === "string" && e.startsWith("BAD:") ? e.slice(4) : JSON.stringify(e)}\n`).join("");
      return new Response(
        new ReadableStream({
          // The lines are read first; a cut then fails the next read, as a dropped connection does.
          start(c) {
            c.enqueue(new TextEncoder().encode(lines));
            if (!message.includes("cut")) c.close();
          },
          pull(c) {
            if (c.desiredSize !== null && c.desiredSize > 0) c.error(new TypeError("network connection lost"));
          },
        }),
      );
    }
    // A staging turn: the model claims success, a proposal stages, then the server's confirm line is the answer.
    const events = message.includes("stage")
      ? [{ type: "token", delta: "PREMATURE-done" }, { type: "approval_event", action: "staged" }, { type: "token", delta: "CONFIRM-line" }]
      : [{ type: "token", delta: `ANS-${message}` }];
    const message_id = id ? said(erpChats, id, message, message.includes("stage") ? "CONFIRM-line" : `ANS-${message}`, voice_input) : undefined;
    return new Response([...events, { type: "done", saved: Boolean(id), message_id }].map((e) => `${JSON.stringify(e)}\n`).join(""));
  }
  if (method === "GET" && url === "/api/v2/ai/home") return json({ ocr_pending: scanned.length });
  if (method === "DELETE" && url.startsWith("/api/v2/ai/ocr/history?id=")) {
    if (refuseDelete) return json({ error: "forbidden" }, 403);
    const id = url.split("?id=")[1];
    if (id === "previous") revokedRow = true;
    if (id === workbenchScan) workbenchScan = "";
    scanned = scanned.filter(scan => scan !== id);
    return json({ ok: true, id });
  }
  if (method === "GET" && url.startsWith("/api/v2/ai/ocr/history")) {
    const item = (id: string, vendor: string, totalSatang: number) => ({
      id, created_at: "2026-12-12T00:00:00Z", result: { id, raw_text: vendor, duration_ms: 1, fields: { vendor, totalSatang } },
    });
    const id = new URL(url, "http://127.0.0.1").searchParams.get("id");
    if (id === "previous") return json({items: revokedRow ? [] : [item(id, "ร้านเดิม", 42)]});
    if (id && id === workbenchScan) return json({items: [item(id, "scanned", 13500)]});
    if (id) return json({ items: scanned.includes(id) ? [item(id, "ร้านมะลิ", 12850)] : [] });
    return json({ items: [...(revokedRow ? [] : [item("previous", "ร้านเดิม", 42)]), ...scanned.map(id =>
      id.startsWith("later-") ? item(id, "ร้านใหม่", 20201) : item(id, "ร้านมะลิ", 12850))].slice(-50) });
  }
  if (method === "POST" && url === "/api/v2/ai/ocr/scan") {
    if (rejectScan) return json({ error: "patient_data_blocked" }, 422);
    const request = JSON.parse(body);
    if (request.reuse_only) {
      if (typeof reuseError === "number") return json({ error: "unavailable" }, reuseError);
      if (request.attachment_id !== "ref" || request.conversation_id !== "erp-A" || !scanned.includes(request.ocr_context_id)) return json({error: "not_found"}, 404);
      return json({ id: reuseError === "mismatch" ? "other" : request.ocr_context_id, raw_text: "ร้านมะลิ", mode: "accounting", fields: { vendor: "ร้านมะลิ", totalSatang: 12850 } });
    }
    const id = `ocr-${++seq}`;
    if (request.filename === "new.png") workbenchScan = id;
    if (request.save_history) scanned.push(id);
    return json({ id, raw_text: "scanned", mode: "accounting", fields: { date: "2026-12-20", totalSatang: 13500 } });
  }
  if (url === "/api/v2/ai/kb/suggestions") return json({ items: [] });
  return json({ error: "not_found" }, 404);
}

// A picked file reads as a one-page scanned PDF (two pages for two.pdf, a photo for .jpg or .png); `holdPick` keeps it
// reading until release().
let holdPick = false;
vi.mock("../components/ai/attachments", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../components/ai/attachments")>()),
  prepareAttachment: async (file: File) => {
    if (holdPick) await new Promise<void>((r) => waiting.push(r));
    if (file.name.endsWith(".png")) return { kind: "image", name: file.name, dataUrl: "data:image/png;base64,AAAA" };
    const page = { image: "data:image/jpeg;base64,AAAA" };
    if (file.name.endsWith(".jpg")) return { kind: "image", name: file.name, dataUrl: page.image };
    return { kind: "pdf", name: file.name, pages: file.name === "two.pdf" ? [page, page] : [page] };
  },
}));

// --- fake microphone and recorder; a clip is long and large enough to send
let holdMic = false;
let micWaiting: Array<() => void> = [];
let tracks: Array<EventTarget & { stop: () => void; stopped: boolean }> = [];
let skew = 0;
let clipDuration = 1000;
class FakeRecorder {
  static last: FakeRecorder | null = null;
  static isTypeSupported = () => true;
  state = "inactive";
  mimeType: string;
  ondataavailable: ((e: { data: Blob }) => void) | null = null;
  onstop: (() => void) | null = null;
  constructor(
    public stream: { getTracks(): unknown[] },
    opts: { mimeType: string },
  ) {
    this.mimeType = opts.mimeType;
    FakeRecorder.last = this;
  }
  start() {
    this.state = "recording";
  }
  stop() {
    if (this.state === "inactive") return;
    this.state = "inactive";
    skew += clipDuration;
    this.ondataavailable?.({ data: new Blob([new Uint8Array(4096)]) });
    this.onstop?.();
  }
}

let doc: FakeDocument;
let win: EventTarget & Record<string, unknown>;
const store = new Map<string, string>();
let createRoot: typeof import("react-dom/client").createRoot;
let unmount: (() => Promise<void>) | null = null;

beforeAll(async () => {
  doc = new FakeDocument();
  const localStorage = { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => void store.set(k, String(v)), removeItem: (k: string) => void store.delete(k) };
  win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, { document: doc, HTMLIFrameElement: class {}, localStorage });
  doc.defaultView = win;
  Object.assign(FakeElement.prototype, { scrollTo() {}, focus() {} });
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("localStorage", localStorage);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("requestAnimationFrame", (cb: () => void) => setTimeout(cb, 0));
  vi.stubGlobal("cancelAnimationFrame", (id: number) => clearTimeout(id));
  vi.stubGlobal("MediaRecorder", FakeRecorder);
  vi.stubGlobal("navigator", {
    userAgent: "test",
    permissions: undefined,
    mediaDevices: {
      getUserMedia: async () => {
        if (holdMic) await new Promise<void>((r) => micWaiting.push(r));
        const track = Object.assign(new EventTarget(), { stopped: false, stop: () => void (track.stopped = true) });
        tracks.push(track);
        return { getTracks: () => [track] };
      },
    },
  });
  const now = performance.now.bind(performance);
  vi.spyOn(performance, "now").mockImplementation(() => now() + skew);
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = (init.method ?? "GET").toUpperCase();
      const body = typeof init.body === "string" ? init.body : init.body ? "<clip>" : "";
      const key = `${method} ${url} ${body}`;
      if (init.signal?.aborted) throw new DOMException("aborted", "AbortError"); // as fetch: it never reaches the server
      calls.push(key);
      if (url === "/api/v2/storage/files" && init.body instanceof FormData) {
        const file = init.body.get("file") as File;
        const content_type = file.name.endsWith(".txt") ? "text/plain" : file.name.endsWith(".png") ? "image/png" : "application/pdf";
        return json({ id: "ref", filename: file.name, content_type, size_bytes: file.size, sha256: "a".repeat(64), scan_status: "clean" });
      }
      if (hold?.test(key) && key.startsWith("GET /api/v2/ai/ocr/history?id=previous ")) {
        // The server already read A. Deliver that exact response even if the client aborts it.
        const response = reply(method, url, body);
        await new Promise<void>(resolve => waiting.push(resolve));
        return response;
      }
      if (hold?.test(key))
        await new Promise<void>((resolve, reject) => {
          waiting.push(resolve);
          init.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
        });
      return reply(method, url, body);
    }),
  );
  ({ createRoot } = await import("react-dom/client"));
});

afterEach(async () => {
  await act(async () => {
    resetChatStreamStore();
    waiting.splice(0).forEach((r) => r());
    micWaiting.splice(0).forEach((r) => r());
    onlineManager.setOnline(true);
  });
  await unmount?.();
  unmount = null;
});

afterAll(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

type Props = Partial<ComponentProps<typeof AiChat>>;
const propsOf = (el: FakeElement) => (el as unknown as Record<string, Record<string, unknown>>)[Object.keys(el).find((k) => k.startsWith("__reactProps$"))!];

function findField(root: FakeNode, id: string, attribute = "id"): FakeElement | undefined {
  if (root instanceof FakeElement && propsOf(root)?.[attribute] === id) return root;
  for (const child of root.childNodes) {
    const hit = findField(child, id, attribute);
    if (hit) return hit;
  }
}

async function mount(user: "kb" | "erp", props: Props = {}, locale = "th", session?: SessionInfo) {
  calls = [];
  navigated = [];
  hold = null;
  waiting = [];
  holdPick = false;
  store.clear();
  store.set("obserp:locale", locale);
  kbChats.clear();
  erpChats.clear();
  route = "kb";
  down503 = false;
  busyReply = null;
  voiceAnswers = true;
  transcript = "QA-voice";
  queueNow = { place: 0, seated: false, full: false };
  scanned = [];
  restoredFile = undefined;
  reuseError = undefined;
  revokedRow = false;
  deniedThread = 0;
  refuseDelete = false;
  workbenchScan = "";
  rejectScan = false;
  holdMic = false;
  clipDuration = 1000;
  micWaiting = [];
  tracks = [];
  FakeRecorder.last = null;
  const permissions = user === "erp" ? ["kb:ask", "assistant:access", "assistant:create"] : ["kb:ask"];
  const auth = { status: "authenticated", ready: true, session: session ?? { authenticated: true, role: "member", permissions }, signOut: async () => {}, landing: false, clearLanding: () => {} };
  let client = new QueryClient(); // one client across a close and reopen, as in the app
  listedBots = session ? staffBots : undefined;
  const container = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(container as unknown as HTMLElement);
  // null closes the panel: AiChat unmounts while the app (its query client provider) stays, as in AppShell.
  const render = async (p: Props | null, workbench = false) => {
    await act(async () =>
      root.render(
        <QueryClientProvider client={client}>
          <AuthContext.Provider value={{ ...auth } as unknown as ContextType<typeof AuthContext>}>
            <I18nProvider>
              {workbench ? <OcrWorkbenchPanel /> : p ? <AiChat variant="panel" {...p} /> : null}
            </I18nProvider>
          </AuthContext.Provider>
        </QueryClientProvider>,
      ),
    );
    await settle();
  };
  await render(props);
  const close = () => render(null);
  unmount = () => act(async () => root.unmount());
  const el = (id: string) => byTestId(container, id);
  const form = () => {
    let n: FakeNode | null = el("kb-input");
    while (n && n.nodeName !== "FORM") n = n.parentNode;
    return n as FakeElement;
  };
  const ui = {
    container,
    client,
    render,
    changeSession: async (session: SessionInfo, freshWorkspace = false) => {
      if (freshWorkspace) client = new QueryClient();
      auth.session = session;
      await render(props);
    },
    openWorkbench: () => render(null, true),
    changeWorkbenchSession: (session: SessionInfo) => {
      auth.session = session;
      return render(null, true);
    },
    close,
    reload: async () => {
      await close();
      resetChatStreamStore();
      client.clear();
      await render({});
    },
    // Closes the panel and opens a fresh one, as the drawer does; the old instance's async work is still out there.
    reopen: async (p: Props = {}) => {
      await close();
      await render(p);
    },
    text: () => el("kb-messages")?.textContent ?? "",
    draft: () => propsOf(el("kb-input")!).value as string,
    type: (q: string) => fire(el("kb-input")!, "onChange", { target: { value: q } }),
    send: async (q: string) => {
      await ui.type(q);
      await fire(form(), "onSubmit", { preventDefault: () => {} });
    },
    // Edit and regenerate return a promise that waits on the held cut, so the click must not await it.
    click: async (id: string) => {
      await act(async () => void (propsOf(el(id)!).onClick as (e: unknown) => unknown)({}));
      await settle();
    },
    pick: (name: string) => fire(el("ai-image-input")!, "onChange", { target: { files: [new File(["%PDF"], name)], value: "" } }),
    micPressed: () => el("composer-mic")?.getAttribute("aria-pressed") ?? "false",
    offline: () => act(async () => onlineManager.setOnline(false)),
    online: async () => {
      await act(async () => onlineManager.setOnline(true));
      await settle();
    },
    release: async () => {
      await act(async () => { waiting.splice(0).forEach((r) => r()); });
      await settle();
    },
    grantMic: async () => {
      micWaiting.splice(0).forEach((r) => r());
      await settle();
    },
    stopRecorder: async () => {
      const rec = FakeRecorder.last;
      if (rec?.state === "recording") await act(async () => rec.stop());
      await settle();
    },
  };
  return ui;
}
type Ui = Awaited<ReturnType<typeof mount>>;

interface Row {
  name: string;
  user: "kb" | "erp";
  start: (ui: Ui) => Promise<void>;
  resolve: (ui: Ui) => Promise<void>;
  /** Without New Chat the same work lands in A. */
  landed: (ui: Ui) => void;
  /** The AI host is down when the home box's question comes: it waits in the box instead of being sent. */
  hostDown?: true;
  /** Item 332 Slice B: active online chat runs detach into ChatStreamStore and finish in background without bleeding into B. */
  detachedBackground?: true;
}

const landsKb = (answer: string) => (ui: Ui) => {
  expect(ui.text()).toContain(answer);
  expect(store.get("obserp.kb.conversation_id")).toBe("conv-A");
};
const landsErp = (ui: Ui) => {
  expect(ui.text()).toContain("QA1");
  expect(store.get("obserp.ai.erp_conversation_id")).toBe("erp-A");
  expect(calls.some((c) => c.startsWith("POST /api/v2/ai/chat "))).toBe(true);
};
const twoTurns = async (ui: Ui) => {
  await ui.send("QA1");
  await ui.send("QA2");
  expect(ui.text()).toContain("ANS-QA2");
  hold = /^PATCH /;
};

const ROWS: Row[] = [
  {
    name: "typed question paused offline, then reconnect",
    user: "kb",
    start: async (ui) => {
      await ui.offline();
      await ui.send("QA1");
    },
    resolve: (ui) => ui.online(),
    landed: landsKb("ANS-QA1"),
  },
  {
    name: "voice clip stopped offline never queues for reconnect",
    user: "kb",
    start: async (ui) => {
      await ui.click("composer-mic");
      await ui.offline();
      await ui.click("composer-mic");
    },
    resolve: (ui) => ui.online(),
    landed: (ui) => {
      expect(ui.draft()).toBe("");
      expect(byTestId(ui.container, "kb-voice-note")?.textContent).toContain("ไม่ได้ส่ง");
      expect(calls.some(c => /voice\/transcribe|kb\/ask/.test(c))).toBe(false);
    },
  },
  {
    name: "online voice follows the chat route, ignoring the legacy KB routing hint",
    user: "kb",
    start: async (ui) => {
      voiceAnswers = false;
      await ui.click("composer-mic");
    },
    resolve: (ui) => ui.stopRecorder(),
    landed: landsKb("ANS-QA-voice"),
  },
  {
    name: "voice clip sent online, reply pending (F22)",
    user: "kb",
    start: async (ui) => {
      hold = /voice\/transcribe/;
      await ui.click("composer-mic");
      await ui.click("composer-mic");
    },
    resolve: (ui) => ui.release(),
    landed: landsKb("ANS-QA-voice"),
  },
  {
    name: "recording, stopped later (tap or the length limit)",
    user: "kb",
    start: (ui) => ui.click("composer-mic"),
    resolve: (ui) => ui.stopRecorder(),
    landed: landsKb("ANS-QA-voice"),
  },
  {
    name: "microphone permission pending, granted later",
    user: "kb",
    start: async (ui) => {
      holdMic = true;
      await ui.click("composer-mic");
    },
    resolve: async (ui) => {
      await ui.grantMic();
      await ui.stopRecorder();
    },
    landed: landsKb("ANS-QA-voice"),
  },
  {
    name: "auto-routing pending, routed to the knowledge base",
    user: "erp",
    detachedBackground: true,
    start: async (ui) => {
      hold = /^POST \/api\/v2\/ai\/route /;
      await ui.send("QA1");
    },
    resolve: (ui) => ui.release(),
    landed: landsKb("ANS-QA1"),
  },
  {
    name: "auto-routing pending, routed to the ERP assistant",
    user: "erp",
    detachedBackground: true,
    start: async (ui) => {
      route = "erp";
      hold = /^POST \/api\/v2\/ai\/route /;
      await ui.send("QA1");
    },
    resolve: (ui) => ui.release(),
    landed: landsErp,
  },
  {
    name: "ERP conversation being created",
    user: "erp",
    detachedBackground: true,
    start: async (ui) => {
      route = "erp";
      hold = /^POST \/api\/v2\/ai\/conversations /;
      await ui.send("QA1");
    },
    resolve: (ui) => ui.release(),
    landed: landsErp,
  },
  {
    name: "question asked online, answer pending",
    user: "kb",
    detachedBackground: true,
    start: async (ui) => {
      hold = /^POST \/api\/v2\/ai\/kb\/ask(?:\?stream=1)? /;
      await ui.send("QA1");
    },
    resolve: (ui) => ui.release(),
    landed: landsKb("ANS-QA1"),
  },
  {
    name: "ERP answer streaming",
    user: "erp",
    detachedBackground: true,
    start: async (ui) => {
      route = "erp";
      hold = /^POST \/api\/v2\/ai\/chat /;
      await ui.send("QA1");
    },
    resolve: (ui) => ui.release(),
    landed: landsErp,
  },
  {
    name: "503 left the question unanswered, then the AI host comes back",
    user: "kb",
    start: async (ui) => {
      down503 = true;
      await ui.send("QA1");
    },
    resolve: async () => {
      down503 = false;
      await act(async () => void win.dispatchEvent(new Event("online")));
      await settle();
    },
    landed: (ui) => {
      expect(ui.draft()).toBe("QA1");
      expect(ui.container.textContent).toContain("คำถามก่อนหน้ายังไม่ได้คำตอบ");
    },
    hostDown: true,
  },
  {
    name: "edit of the last question waiting on the server cut",
    user: "kb",
    start: async (ui) => {
      await twoTurns(ui);
      await ui.click("chat-edit");
    },
    resolve: (ui) => ui.release(),
    landed: (ui) => {
      expect(ui.draft()).toBe("QA2");
      expect(ui.text()).toContain("ANS-QA1");
      expect(ui.text()).not.toContain("QA2");
    },
  },
  {
    name: "regenerate waiting on the server cut",
    user: "kb",
    start: async (ui) => {
      await twoTurns(ui);
      await ui.click("chat-regenerate");
    },
    resolve: (ui) => ui.release(),
    landed: () => expect(calls.filter((c) => c.includes('"question":"QA2"'))).toHaveLength(2),
  },
];

// Ways to leave chat A. A home-box question (AppShell's seed props) starts a new chat and asks QS in it.
const HOME: Props = { seedPrompt: "QS", seedSend: true, onSeedConsumed: () => {} };
const SWITCHES: Array<{ name: string; go: (ui: Ui) => Promise<void>; home?: true }> = [
  { name: "New Chat", go: (ui) => ui.click("kb-new-chat") },
  {
    name: "close, reopen, New Chat",
    go: async (ui) => {
      await ui.reopen();
      await ui.click("kb-new-chat");
    },
  },
  { name: "a home-box question", go: (ui) => ui.render(HOME), home: true },
  { name: "close, a home-box question reopens the panel", go: (ui) => ui.reopen(HOME), home: true },
];

describe("async work from chat A never lands in the chat that replaces it, and never blocks it", () => {
  for (const row of ROWS) {
    for (const sw of SWITCHES)
      for (const net of ["online", "offline"] as const) {
        it(`${row.name}; ${sw.name} ${net}`, async () => {
          const ui = await mount(row.user);
          await row.start(ui);
          if (net === "offline") await ui.offline();
          const mark = calls.length;
          await sw.go(ui);
          await ui.online();
          if (!sw.home) {
            expect(ui.draft()).toBe(""); // nothing of A is left in the new chat's box
            await ui.type("B draft");
          }
          await row.resolve(ui);
          await ui.release(); // the home-box question's own requests, if the row holds them

          const asked = Boolean(sw.home && !row.hostDown);
          expect(ui.text()).not.toMatch(/QA|ANS-voice/);
          expect(ui.text().includes("ANS-QS")).toBe(asked);
          expect(store.get("obserp.kb.conversation_id")).toBe(asked ? "conv-S" : undefined);
          expect(store.get("obserp.ai.erp_conversation_id")).toBeUndefined();
          // A reopened panel learns the host is down only by asking, so QS may have gone out once and come back.
          if (!(sw.home && row.hostDown)) expect(store.get("obserp.ai.turn_order")).toBe(asked ? "k" : undefined);
          expect(ui.draft()).toBe(sw.home ? (row.hostDown ? "QS" : "") : "B draft");
          if (!row.detachedBackground) {
            expect(calls.slice(mark).filter((c) => /QA|voice\/transcribe|\/ai\/chat |^POST \/api\/v2\/ai\/conversations |PATCH/.test(c))).toEqual([]);
          }
          expect(ui.micPressed()).toBe("false");
          expect(tracks.filter((t) => !t.stopped)).toEqual([]);
          expect(FakeRecorder.last?.state ?? "inactive").toBe("inactive");
        });
      }
    it(`${row.name}; must still land in the same chat`, async () => {
      const ui = await mount(row.user);
      await row.start(ui);
      await ui.online();
      await row.resolve(ui);
      row.landed(ui);
    });
  }

  for (const reopen of [false, true])
    it(`a microphone granted after the panel closed${reopen ? " and reopened" : ""} never starts a recording`, async () => {
      const ui = await mount("kb");
      holdMic = true;
      await ui.click("composer-mic");
      await ui.close();
      if (reopen) await ui.reopen();
      const mark = calls.length;
      await ui.grantMic();
      await ui.stopRecorder();
      expect(FakeRecorder.last).toBeNull();
      expect(tracks.filter((t) => !t.stopped)).toEqual([]);
      expect(calls.slice(mark).filter((c) => c.includes("voice/transcribe"))).toEqual([]);
    });

  // Closing the panel and signing out end the chat session as New Chat does (owner, item 271): a reopened panel shows
  // A as the server kept it, and nothing A started (a paused question, a route, a conversation, a cut) still runs.
  const ENDS: Array<{ name: string; go: (ui: Ui) => Promise<void> }> = [
    { name: "close, reopen", go: (ui) => ui.reopen() },
    {
      name: "close, sign-out clears the cache, reopen",
      go: async (ui) => {
        await ui.close();
        ui.client.clear(); // AuthGate's resetToSignIn
        await ui.render({});
      },
    },
  ];
  for (const row of ROWS)
    for (const end of ENDS)
      for (const net of ["online", "offline"] as const)
        it(`${row.name}; ${end.name} ${net}`, async () => {
          const ui = await mount(row.user);
          await row.start(ui);
          if (net === "offline") await ui.offline();
          const mark = calls.length;
          await end.go(ui);
          await ui.online();
          await row.resolve(ui);
          await ui.release();
          if (!row.detachedBackground) {
            expect(calls.slice(mark).filter((c) => /QA|voice\/transcribe|\/ai\/chat |^POST \/api\/v2\/ai\/conversations |PATCH/.test(c))).toEqual([]);
          }
          expect(tracks.filter((t) => !t.stopped)).toEqual([]);
          expect(FakeRecorder.last?.state ?? "inactive").toBe("inactive");
        });

  it("the home box's question, paused offline with one from A, is the only one that lands after reconnect", async () => {
    const ui = await mount("kb");
    await ui.offline();
    await ui.send("QA1");
    await ui.render({ seedPrompt: "QS", seedSend: true, onSeedConsumed: () => {} });
    await ui.online();
    expect(ui.text()).toContain("ANS-QS");
    expect(ui.text()).not.toMatch(/QA/);
    expect(calls.filter((c) => /^POST \/api\/v2\/ai\/kb\/ask(?:\?stream=1)? /.test(c) && !c.endsWith('{"question":""}')).map((c) => c.replace("?stream=1", ""))).toEqual(['POST /api/v2/ai/kb/ask {"question":"QS"}']);
  });
});

// AU2 round 5 review rows (item 271): one chat session owns the conversation ids, history, attachments, scans and
// requests; New Chat, a closed panel and sign-out replace it whole.
const staff: SessionInfo = {
  authenticated: true, user_id: "staff-1", org_id: "org-1", session_id: "s1", surface_mode: "full",
  role: "ward_nurse", permissions: ["assistant:access", "assistant:create", "work:access", "leave:access", "leave:create"],
};
const staffBot = { id: "bot", org_id: staff.org_id, name: "Staff", is_system_default: true, rag_scope: { include_erp: true } };
const staffBots = { items: [staffBot], org_id: staff.org_id };
const claimant = { ...staff, permissions: [...staff.permissions!, "expenses:access", "expenses:create"] };
const taskOf = (ui: Ui) => byTestId(ui.container, "staff-task-dialog")?.getAttribute("data-task");

describe("staff commands", () => {
  it("drops a pending attachment on permission loss but keeps the text and separate OCR input", async () => {
    const ui = await mount("erp", {}, "en", staff);
    await ui.type("do not erase");
    holdPick = true;
    await ui.pick("draft.pdf");
    expect(waiting.length).toBe(1);
    await ui.changeSession({ ...staff, permissions: ["kb:ask", "documents:access"] });
    await ui.release();
    expect(ui.draft()).toBe("do not erase");
    expect(ui.container.textContent).not.toContain("draft.pdf");
    expect(ui.container.textContent).toContain("Scan document");
    expect(byTestId(ui.container, "ai-image-input")).toBeNull();
    expect(byTestId(ui.container, "composer-flow-input")?.tagName).toBe("INPUT");
    await ui.type("");
  });

  it("opens a personal scan from a citation without fetching the entire recent list", async () => {
    const ui = await mount("erp", {}, "th", { ...claimant, permissions: [...claimant.permissions!, "documents:access"] });
    workbenchScan = "11111111-2222-4333-8444-555555555555";
    navigated.push({ to: "/ocr", search: { scan: workbenchScan } });
    const mark = calls.length;
    await ui.openWorkbench();
    expect(byTestId(ui.container, "ocr-result-view")).toBeTruthy();
    expect(byTestId(ui.container, "ocr-dropzone")).toBeNull();
    expect(calls.slice(mark).filter(c => c.startsWith("GET /api/v2/ai/ocr/"))).toEqual(["GET /api/v2/ai/ocr/history?id=" + workbenchScan + " "]);
  });

  it("permits document-only scanning, discarding the result if the reader grant is removed", async () => {
    const ui = await mount("kb", {}, "en", { ...staff, permissions: ["kb:ask", "documents:access"] });
    hold = /ocr\/scan/;
    await fire(byTestId(ui.container, "composer-camera-input")!, "onChange", { target: { files: [new File(["x"], "demo.png")] } });
    expect(waiting.length).toBe(1);
    await ui.changeSession({ ...staff, permissions: ["kb:ask"] });
    await ui.release();
    expect(calls.some(c => c.includes("/storage/files"))).toBe(false);
    expect(byTestId(ui.container, "composer-camera-input")).toBeNull();
    expect(byTestId(ui.container, "ocr-result-card")).toBeNull();
  });

  it("keeps entered data while the same ERP bot is revalidated", async () => {
    const ui = await mount("erp", {}, "th", staff);
    await ui.send("ขอโอที");
    await act(async () => vi.dynamicImportSettled());
    await settle();
    const minutes = () => findField(byTestId(ui.container, "ess-chat-ot")!, "quantity", "name")!;
    await fire(minutes(), "onChange", { target: { value: "75" } });
    hold = /GET \/api\/v2\/ai\/bots/;
    const refreshing = ui.client.invalidateQueries({ queryKey: botsQueryKey });
    await settle();
    expect(waiting.length).toBe(1);
    expect(propsOf(minutes()).value).toBe("75");
    await ui.release();
    await refreshing;
    await settle();
    expect(propsOf(minutes()).value).toBe("75");
    expect(calls.filter(c => c.startsWith("POST /api/v2/erp/ess"))).toEqual([]);
    hold = null;
    listedBots = { ...staffBots, items: [] };
    await act(async () => { await ui.client.invalidateQueries({ queryKey: botsQueryKey }); });
    await settle();
    expect(taskOf(ui)).toBeUndefined();
    expect(byTestId(ui.container, "kb-voice-note")?.textContent).toContain("สิทธิ์");
  });

  it.each([
    ["ช่วยเปิดงานของฉันหน่อยครับ", "My work", "work"], ["ส่งต่องาน", "Hand over work.", "handoff"],
    ["ภาพรวมวันนี้", "Today's overview", "today"], ["ขอลา", "Please request leave", "leave"],
    ["ขอ OT", "Request overtime", "overtime"], ["ขอเบิก", "Claim an expense", "expense"],
    ["คำขอของฉัน", "Show my requests", "requests"],
    ["เริ่มเคส", "Start a case", "start"], ["บันทึกงาน", "New note", "note"],
  ])("recognizes only the whole command %s or %s", (th, en, task) => {
    expect(staffTaskFor(th)).toBe(task);
    expect(staffTaskFor(en)).toBe(task);
    expect(staffTaskFor(th + "ได้ไหม")).toBeUndefined();
    expect(staffTaskFor(en + " for someone else")).toBeUndefined();
  });

  it("stages an explicit spoken or typed note as editable text only", () => {
    expect(staffTaskFor("จดบันทึก ส่งต่องาน")).toBe("note");
    expect(noteDraft("จดบันทึก ส่งต่องาน")).toBe("ส่งต่องาน");
    expect(noteDraft("บันทึกงาน: ตรวจนับ 3 กล่อง")).toBe("ตรวจนับ 3 กล่อง");
    expect(noteDraft("add a note: Check stock")).toBe("Check stock");
    for (const q of ["ลงบันทึก", "บันทึกงานได้ไหม", "ช่วยสรุปบันทึกงาน ประจำวัน", "ส่งต่องาน ให้ทีม"]) {
      expect(noteDraft(q)).toBeUndefined();
    }
  });

  it("keeps spaced and polite expense commands exact without guessing unclear speech", () => {
    for (const phrase of ["ขอเบิกค่าใช้จ่าย", "ขอ เบิก ค่า ใช้ จ่าย ค่ะ", "ช่วยเปิด ขอ เบิก ค่าใช้จ่าย หน่อย ครับ"])
      expect(staffTaskFor(phrase)).toBe("expense");
    for (const phrase of ["ขอดื่ม", "ขอ เหิบ", "ขอลืม", "ขอ เธอ", "ขอ เหอะ", "ขอ เหอะ ค่าใช้จ่าย", "ขอเบิกค่าใช้จ่ายได้ไหม", "ขอเบิกวันที่ 12 กุมภาพันธ์"])
      expect(staffTaskFor(phrase)).toBeUndefined();
  });

  it.each([
    ["ขอลา", "leave"], ["request overtime", "ot"], ["ขอเบิก", "expense"], ["คำขอของฉัน", "requests"],
  ])("opens the real %s form without posting or exposing payroll", async (command, kind) => {
    const ui = await mount("erp", {}, "en", claimant);
    const mark = calls.length;
    await ui.send(command);
    await act(async () => vi.dynamicImportSettled());
    await settle();
    const form = byTestId(ui.container, "ess-chat-" + kind)!;
    expect(calls.slice(mark)).toContain("GET /api/v2/erp/ess/me ");
    expect(calls.slice(mark).filter(c => c.startsWith("POST"))).toEqual([]);
    expect(form.textContent).not.toMatch(/PRIVATE-PAY|payslip/i);
    if (kind === "ot") {
      const date = findField(form, "date", "name")!;
      const minutes = findField(form, "quantity", "name")!;
      await fire(date, "onChange", { target: { value: "2026-12-20" } });
      await fire(minutes, "onChange", { target: { value: "30" } });
      expect(calls.slice(mark).filter(c => c.startsWith("POST"))).toEqual([]);
      await fire(date.parentNode!.parentNode as FakeElement, "onSubmit", { preventDefault() {} });
      expect(calls.slice(mark).filter(c => c.startsWith("POST"))).toEqual([
        'POST /api/v2/erp/ess/requests {"kind":"ot","date":"2026-12-20","minutes":30}',
      ]);
      expect(form.textContent).toContain("Pending");
    }
    await ui.changeSession({ ...claimant, operating_site: "branch-2" });
    expect(taskOf(ui)).toBeUndefined();
  });

  it("gives the active receipt the expense command before opening a separate form", async () => {
    const ui = await mount("erp", {}, "th", claimant);
    await fire(byTestId(ui.container, "composer-flow-input")!, "onChange", { target: { files: [new File(["x"], "bill.png")] } });
    const mark = calls.length;
    await ui.send("ขอเบิก");
    expect(byTestId(ui.container, "chat-receipt")?.textContent).toContain("ยังไม่ได้ส่ง");
    expect(taskOf(ui)).toBeUndefined();
    expect(calls.slice(mark).filter(c => /ess|^POST/.test(c))).toEqual([]);
  });

  it("requires a leader and closes Today's figures on role loss", async () => {
    const ui = await mount("erp", {}, "th", staff);
    await ui.send("ภาพรวมวันนี้");
    expect(taskOf(ui)).toBeUndefined();
    await ui.changeSession({ ...staff, role: "site_exec" });
    await ui.send("ภาพรวมวันนี้");
    await act(async () => vi.dynamicImportSettled());
    await settle();
    expect(taskOf(ui)).toBe("today");
    expect(calls.filter(c => c.includes("/workflow/today"))).toHaveLength(1);
    await ui.changeSession(staff);
    expect(taskOf(ui)).toBeUndefined();
    await ui.type("");
  });

  it.each([
    { archived_at: "2026-12-20" }, { org_id: "other" }, { rag_scope: { include_erp: false } },
  ])("refuses a bot outside the allowed ERP context (%j)", async bot => {
    const ui = await mount("erp", {}, "en", staff);
    ui.client.setQueryData(botsQueryKey, { ...staffBots, items: [{ ...staffBot, ...bot }] });
    await settle();
    const mark = calls.length;
    await ui.send("my work");
    expect(taskOf(ui)).toBeUndefined();
    expect(calls.slice(mark).filter(c => /workflow|^POST/.test(c))).toEqual([]);
    await ui.type("");
  });

  it("never substitutes another bot, including while refreshing the bot list", async () => {
    const ui = await mount("erp", {}, "en", staff);
    const mark = calls.length;
    hold = /GET \/api\/v2\/ai\/bots/;
    const refresh = ui.client.invalidateQueries({ queryKey: botsQueryKey });
    await settle();
    expect(waiting.length).toBe(1);
    await ui.send("my work");
    expect(taskOf(ui)).toBeUndefined();
    expect(calls.slice(mark).filter(c => /workflow|^POST/.test(c))).toEqual([]);
    listedBots = { ...staffBots, items: [] };
    await ui.release();
    await refresh;
    await settle();
    await ui.send("my work");
    expect(taskOf(ui)).toBeUndefined();
    expect(calls.slice(mark).filter(c => /workflow|^POST/.test(c))).toEqual([]);
    ui.client.setQueryData(botsQueryKey, staffBots);
    await settle();
    try {
      await act(async () => setActiveBotId("revoked"));
      await settle();
      const switched = calls.length;
      await ui.send("my work");
      expect(taskOf(ui)).toBeUndefined();
      expect(calls.slice(switched).filter(c => /workflow|^POST/.test(c))).toEqual([]);
    } finally {
      await act(async () => setActiveBotId(null));
    }
  });

  it("does not open forms in a KB-only chat or an admin's general chat", async () => {
    const ui = await mount("erp", { seedPrompt: "my work", seedMode: "kb" }, "en", staff);
    await ui.send("my work");
    expect(taskOf(ui)).toBeUndefined();
    store.set(AI_ADMIN_SETTINGS_KEY, JSON.stringify({ scope: "general" }));
    await ui.changeSession({ ...staff, role: "owner", session_id: "s2" });
    await ui.render({ seedPrompt: "my work", seedMode: "erp" });
    await ui.send("my work");
    expect(taskOf(ui)).toBeUndefined();
    expect(calls.filter(c => c.includes("/workflow/"))).toEqual([]);
  });

  it.each([false, true])("clears an in-flight chat before another account signs in (branch workspace=%s)", async branch => {
    const ui = await mount("erp", {}, "th", staff);
    route = "erp";
    hold = /^POST \/api\/v2\/ai\/chat /;
    await ui.send("QA-private");
    await ui.type("old draft");
    expect(waiting.length).toBe(1);
    expect([...store.values()].join()).toContain("QA-private");
    await ui.close();
    // AuthGate clears pointers and queries before the stream's unauthorized listener.
    ui.client.clear();
    store.clear();
    await act(async () => { win.dispatchEvent(new Event(UNAUTHORIZED_EVENT)); });
    erpChats.clear();
    await ui.release();
    expect([...store.keys()]).toEqual([]);
    expect(ui.client.getQueryCache().getAll()).toHaveLength(0);
    const mark = calls.length;
    await ui.changeSession({ ...staff, session_id: "s2", user_id: "staff-2" }, branch);
    expect(ui.draft()).toBe("");
    expect(ui.container.textContent).not.toMatch(/QA-private|old draft/);
    expect(calls.slice(mark).some(c => c.includes("erp-A"))).toBe(false);
  });

  it("opens real My work without a model call or write and drops it on New Chat", async () => {
    const ui = await mount("erp", {}, "th", staff);
    const mark = calls.length;
    await ui.send("งานของฉัน");
    expect(taskOf(ui)).toBe("work");
    await act(async () => vi.dynamicImportSettled());
    await settle();
    expect(calls.some(c => c.startsWith("GET /api/v2/workflow/my-work?"))).toBe(true);
    expect(calls.slice(mark).filter(c => c.startsWith("POST"))).toEqual([]);
    expect(ui.draft()).toBe("งานของฉัน");
    await ui.click("kb-new-chat");
    expect(taskOf(ui)).toBeUndefined();
  });

  it("uses the mic once without replacing a typed draft or posting a handoff", async () => {
    const ui = await mount("erp", { variant: "page" }, "en", staff);
    await ui.type("unsent");
    await ui.pick("kept.pdf");
    transcript = "Hand over work.";
    const mark = calls.length;
    await ui.click("composer-mic");
    await ui.click("composer-mic");
    expect(taskOf(ui)).toBe("handoff");
    expect(calls.slice(mark).filter(c => c.startsWith("POST"))).toEqual([expect.stringContaining("/voice/transcribe")]);
    await ui.click("staff-task-close");
    expect(ui.draft()).toBe("unsent");
    expect(ui.container.textContent).toContain("kept.pdf");
    expect(ui.text()).not.toContain(transcript);
    await ui.type("");
  });

  it.each(["composer-mic", "composer-cancel-voice"])("cancels a pending microphone with %s even when access arrives late", async id => {
    const ui = await mount("erp", {}, "th", staff);
    await ui.type("เก็บร่างไว้");
    holdMic = true;
    const mark = calls.length;
    await ui.click("composer-mic");
    expect(ui.container.textContent).toContain("กำลังเปิดไมค์");
    await ui.click(id);
    expect(ui.container.textContent).not.toContain("กำลังเปิดไมค์");
    await ui.grantMic();
    expect(FakeRecorder.last).toBeNull();
    expect(tracks.every(t => t.stopped)).toBe(true);
    expect(ui.draft()).toBe("เก็บร่างไว้");
    expect(calls.slice(mark).filter(c => c.startsWith("POST"))).toEqual([]);
    await ui.type("");
  });

  it.each(["opening", "recording", "transcribing", "device disconnected"])("drops unfinished speech on interruption while %s", async phase => {
    const ui = await mount("erp", {}, "th", staff);
    transcript = "ส่งต่องาน";
    await ui.type("ร่างส่วนตัว");
    holdMic = phase === "opening";
    hold = /voice\/transcribe/;
    const mark = calls.length;
    await ui.click("composer-mic");
    if (phase === "transcribing") await ui.click("composer-mic");
    await act(async () => {
      if (phase === "device disconnected") tracks[0].dispatchEvent(new Event("ended"));
      else win.dispatchEvent(new Event("pagehide"));
    });
    await ui.grantMic();
    await ui.stopRecorder();
    await ui.release();
    expect(tracks.every(t => t.stopped)).toBe(true);
    expect(taskOf(ui)).toBeUndefined();
    expect(calls.slice(mark).filter(c => c.startsWith("POST"))).toEqual(
      phase === "transcribing" ? [expect.stringContaining("voice/transcribe")] : [],
    );
    expect(ui.draft()).toBe("ร่างส่วนตัว");
    await ui.type("");
  });

  it("ignores an instant stop and runs consecutive delayed speech commands once each", async () => {
    const ui = await mount("erp", {}, "th", staff);
    await ui.type("ร่างงาน");
    await ui.pick("draft.pdf");
    const mark = calls.length;
    clipDuration = 0;
    await ui.click("composer-mic");
    await ui.click("composer-mic");
    expect(ui.container.textContent).toContain("เสียงสั้นเกินไป");
    expect(tracks.every(t => t.stopped)).toBe(true);
    clipDuration = 1000;
    hold = /voice\/transcribe/;
    for (const [phrase, task] of [["งานของฉัน", "work"], ["ส่งต่องาน", "handoff"]]) {
      transcript = phrase;
      await ui.click("composer-mic");
      expect(ui.container.textContent).toContain("กำลังฟัง");
      await ui.click("composer-mic");
      expect(byTestId(ui.container, "kb-voice-pending")?.getAttribute("role")).toBe("status");
      expect(taskOf(ui)).toBeUndefined();
      expect(waiting.length).toBe(1);
      await ui.release();
      expect(taskOf(ui)).toBe(task);
      await ui.click("staff-task-close");
      expect(ui.draft()).toBe("ร่างงาน");
      expect(ui.container.textContent).toContain("draft.pdf");
      expect(tracks.every(t => t.stopped)).toBe(true);
    }
    expect(calls.slice(mark).filter(c => c.startsWith("POST"))).toEqual([
      expect.stringContaining("/voice/transcribe"), expect.stringContaining("/voice/transcribe"),
    ]);
    await ui.type("");
  });

  it.each(["room", "session", "permissions", "bot"])("drops speech that arrives after a change to %s", async change => {
    const ui = await mount("erp", {}, "th", staff);
    transcript = "งานของฉัน";
    hold = /voice\/transcribe/;
    await ui.click("composer-mic");
    await ui.click("composer-mic");
    expect(waiting.length).toBe(1);
    if (change === "room") await ui.click("kb-new-chat");
    if (change === "session") await ui.changeSession({ ...staff, session_id: "s2" });
    if (change === "permissions") await ui.changeSession({ ...staff, permissions: ["assistant:access"] });
    if (change === "bot") {
      ui.client.setQueryData(botsQueryKey, { ...staffBots, items: [] });
      await settle();
    }
    const mark = calls.length;
    await ui.release();
    expect(taskOf(ui)).toBeUndefined();
    expect(calls.slice(mark).filter(c => /workflow|^POST/.test(c))).toEqual([]);
  });

  it.each([
    { authenticated: false }, { session_id: "" }, { surface_mode: "harness" as const },
    { bot_only_mode: true }, { permissions: ["work:access"] }, { effective_tabs: ["ai"] },
  ])("keeps a denied command local (%j)", async patch => {
    const ui = await mount("erp", {}, "th", { ...staff, ...patch });
    const mark = calls.length;
    await ui.send("my work");
    expect(taskOf(ui)).toBeUndefined();
    expect(calls.slice(mark).filter(c => /workflow|^POST/.test(c))).toEqual([]);
    expect(ui.draft()).toBe("my work");
    await ui.type("");
  });
});

describe("the chat session", () => {
  it("posts the ERP done receipt's assistant message ID when rating a streamed answer", async () => {
    const ui = await mount("erp");
    route = "erp";
    await ui.send("QA1");
    await ui.click("csat-down");
    const prefix = "POST /api/v2/ai/feedback ";
    const post = calls.find(call => call.startsWith(prefix));
    expect(JSON.parse(post!.slice(prefix.length))).toMatchObject({
      message_id: erpChats.get("erp-A")![1].message_id,
      helpful: false,
    });
  });

  it("KB A -> New Chat -> ERP B -> reopen shows B alone, and B's next KB question does not join A", async () => {
    const ui = await mount("erp");
    await ui.send("QA1");
    expect(ui.text()).toContain("ANS-QA1");
    await ui.click("kb-new-chat");
    route = "erp";
    await ui.send("QB1");
    expect(ui.text()).toContain("ANS-QB1");
    await ui.reopen();
    expect(ui.text()).toContain("ANS-QB1");
    expect(ui.text()).not.toContain("QA1");
    route = "kb";
    await ui.send("QB2");
    expect(calls.filter((c) => /^POST \/api\/v2\/ai\/kb\/ask(?:\?stream=1)? /.test(c) && c.includes("QB2")).map((c) => c.replace("?stream=1", ""))).toEqual(['POST /api/v2/ai/kb/ask {"question":"QB2"}']);
  });

  // Codex round 1 (item 271): a restore read from the store before New Chat must not land after it, in any instance.
  it("A's held restore, released after New Chat -> ERP B -> reopen, leaves B on screen and in the store", async () => {
    const ui = await mount("erp");
    await ui.send("QA1");
    route = "erp";
    await ui.send("QA2");
    expect(store.get("obserp.ai.erp_conversation_id")).toBe("erp-A");
    hold = /^GET \/api\/v2\/ai\/kb\/conversations\/conv-A /;
    await ui.reopen();
    await ui.click("kb-new-chat");
    hold = null;
    await ui.send("QB1");
    expect(ui.text()).toContain("ANS-QB1");
    await ui.reopen();
    await ui.release();
    expect(ui.text()).toContain("ANS-QB1");
    expect(ui.text()).not.toContain("QA");
    expect(store.get("obserp.ai.erp_conversation_id")).toBe("erp-B");
  });

  for (const reading of [false, true])
    it(`a PDF ${reading ? "still being read" : "picked but not sent"} in A never goes to OCR with B's question`, async () => {
      const ui = await mount("erp");
      route = "erp";
      holdPick = reading;
      await ui.pick("a.pdf");
      await ui.click("kb-new-chat");
      await ui.release();
      await ui.send("QB1");
      expect(ui.text()).toContain("ANS-QB1");
      expect(ui.container.textContent).not.toContain("a.pdf");
      expect(calls.filter((c) => /ocr\/scan|ocr_context_id/.test(c))).toEqual([]);
    });

  it("a PDF picked in A goes to OCR with A's question", async () => {
    const ui = await mount("erp");
    await ui.pick("a.pdf");
    await ui.send("QA1");
    expect(scanRequests()).toEqual([{attachment_id: "ref", conversation_id: "erp-A", mode: "accounting", save_history: true}]);
    expect(calls.find((c) => c.startsWith("POST /api/v2/ai/chat "))).toMatch(/"ocr_context_id":"ocr-\d+"/);
  });

  it.each([
    ["png", "new"],
    ["pdf", "new"],
    ["pdf", "reused"],
    ["png", "refused"],
    ["pdf", "refused"],
  ])("opens the requested %s review with %s history", async (extension, kind) => {
    const ui = await mount("erp");
    const historyPath = "/api/v2/ai/ocr/history";
    const readHistory = () => ui.client.fetchQuery({
      queryKey: ["ai", "ocr", "history"], queryFn: () => fetchJSON(historyPath), staleTime: 10_000,
    });
    const historyReads = () => calls.filter((c) => c.startsWith(`GET ${historyPath} `)).length;
    const readHome = () => ui.client.fetchQuery({
      queryKey: ["ai", "home"], queryFn: () => fetchJSON("/api/v2/ai/home"), staleTime: 30_000,
    });
    expect(await readHome()).toEqual({ ocr_pending: 0 });
    expect(await readHistory()).toMatchObject({ items: [{ id: "previous" }] });
    rejectScan = kind === "refused";
    await ui.pick(`receipt.${extension}`);
    await ui.send("QA1 ใบเสร็จรับเงินจากร้านมะลิ ยอดรวม 128.50 บาท");
    expect(await readHome()).toEqual({ ocr_pending: extension === "pdf" && !rejectScan ? 1 : 0 });
    if (kind === "reused") {
      expect(await readHistory()).toMatchObject({ items: [{ id: "previous" }, { id: scanned[0] }] });
    }
    hold = kind === "new" ? /^GET \/api\/v2\/ai\/ocr\/history\?id=/ : null;
    if (extension === "png" || !rejectScan) await ui.click("erp-ocr-handoff");
    expect(scanRequests().filter(req => !req.reuse_only)).toHaveLength(1);
    expect(scanRequests().filter(req => req.reuse_only)).toHaveLength(extension === "pdf" && !rejectScan ? 1 : 0);
    expect(await readHome()).toEqual({ ocr_pending: rejectScan ? 0 : 1 });
    expect(calls.filter((c) => c.startsWith("GET /api/v2/ai/home "))).toHaveLength(rejectScan ? 1 : 2);
    if (rejectScan) {
      expect(navigated).toEqual([]);
      await ui.openWorkbench();
      expect(historyReads()).toBe(2);
      expect(calls.some(c => c.startsWith(`GET ${historyPath}?id=`))).toBe(false);
      expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
      return;
    }

    expect(navigated).toEqual([{ to: "/ocr", search: { scan: scanned[0] } }]);
    await ui.openWorkbench();
    expect(historyReads()).toBeGreaterThanOrEqual(2);
    expect(calls.some(c => c.startsWith("GET " + historyPath + "?id=" + scanned[0]))).toBe(true);
    if (kind === "new") {
      expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
      await ui.release();
    }
    expect(propsOf(findField(ui.container, "ocr-vendor")!).value).toBe("ร้านมะลิ");
    expect(ui.container.textContent).toContain("128.50");
  });

  // r1 item 271: the review-queue handoff from A, finishing after New Chat, closed B and opened A's scan.
  for (const leave of [false, true])
    it(`a receipt handoff from A ${leave ? "that finishes in B neither closes B nor opens A's scan" : "opens its scan in the review queue"}`, async () => {
      const onClose = vi.fn();
      const ui = await mount("erp", { onClose });
      route = "erp";
      await ui.pick("r.jpg");
      await ui.send("QA1 Total 128.50 THB");
      hold = /^POST \/api\/v2\/ai\/ocr\/scan /;
      await ui.click("erp-ocr-handoff");
      if (leave) await ui.click("kb-new-chat");
      hold = null;
      await ui.release();
      expect(calls.filter((c) => c.startsWith("POST /api/v2/ai/ocr/scan "))).toHaveLength(1);
      expect(navigated).toHaveLength(leave ? 0 : 1);
      expect(onClose).toHaveBeenCalledTimes(leave ? 0 : 1);
    });

  it("Stop aborts a stored PDF scan before its result can reach chat", async () => {
    const ui = await mount("erp");
    route = "erp";
    await ui.pick("two.pdf");
    hold = /^POST \/api\/v2\/ai\/ocr\/scan /;
    await ui.send("QA1");
    expect(calls.filter((c) => c.startsWith("POST /api/v2/ai/ocr/scan "))).toHaveLength(1);
    await ui.click("ai-stop");
    hold = null;
    await ui.release();
    expect(calls.filter((c) => c.startsWith("POST /api/v2/ai/ocr/scan "))).toHaveLength(1);
    expect(scanned).toEqual([]);
    expect(calls.some(c => c.startsWith("POST /api/v2/ai/chat "))).toBe(false);
  });

  it("a stored two-page PDF goes through one bound scan, without submitting page images or text", async () => {
    const ui = await mount("erp");
    await ui.pick("two.pdf");
    await ui.send("QA1");
    expect(scanRequests()).toEqual([{attachment_id: "ref", conversation_id: "erp-A", mode: "accounting", save_history: true}]);
    expect(scanned).toHaveLength(1);
  });

  it("a scan from A that finishes in B leaves B's answer alone, so Regenerate in B sends no OCR id", async () => {
    const ui = await mount("erp");
    route = "erp";
    await ui.pick("a.pdf");
    hold = /^POST \/api\/v2\/ai\/ocr\/scan /;
    await ui.send("QA1");
    await ui.click("kb-new-chat");
    await ui.send("QB1");
    expect(ui.text()).toContain("ANS-QB1");
    const mark = calls.length;
    hold = null;
    await ui.release();
    await ui.click("chat-regenerate");
    const bCalls = calls.slice(mark).filter((c) => c.startsWith("POST /api/v2/ai/chat ") && c.includes('"message":"QB1"'));
    expect(bCalls).toHaveLength(1);
    expect(bCalls[0]).not.toMatch(/ocr_context_id/);
  });

  // D1 F01: the first ERP send awaited conversation creation before it counted as busy, so a second Enter started a
  // second thread and both streams wrote into the last bubble.
  for (const held of ["conversations", "ocr/scan"])
    it(`a second question sent while A's first is still at ${held} waits in the box: one thread, one stream`, async () => {
      const ui = await mount("erp");
      route = "erp";
      if (held === "ocr/scan") await ui.pick("a.pdf");
      hold = new RegExp(`^POST /api/v2/ai/${held} `);
      await ui.send("QA1");
      await ui.send("QA2");
      hold = null;
      await ui.release();
      expect(calls.filter((c) => c.startsWith("POST /api/v2/ai/conversations "))).toHaveLength(1);
      expect(calls.filter((c) => c.startsWith("POST /api/v2/ai/chat ")).map((c) => /"message":"(QA\d)/.exec(c)?.[1])).toEqual(["QA1"]);
      expect(ui.text()).toContain("ANS-QA1");
      expect(ui.draft()).toBe("QA2");
    });

  // D1 F04 (static-s1 row 21): the model's text before a proposal staged stayed in the bubble above the confirm line,
  // while the server stores only the confirm line; the live bubble now shows what the thread will show.
  // Review 1 B1: a waiting turn's place comes from GET /api/v2/ai/queue, which the UI polls while the turn is out;
  // the server sends no queue event during a real wait.
  it("a turn waiting for its AI seat shows its queue place until it is seated, then the answer", async () => {
    const ui = await mount("erp");
    route = "erp";
    queueNow = { place: 2, seated: false, full: false };
    hold = /^POST \/api\/v2\/ai\/chat /;
    await ui.send("QA-queue");
    expect(ui.text()).toContain("คิวที่ 2 — กำลังตอบผู้ใช้ก่อนหน้า");
    queueNow = { place: 0, seated: true, full: false };
    await ui.release();
    expect(ui.text()).toContain("ANS-QA-queue");
    expect(ui.text()).not.toContain("คิวที่");
  });

  it("a KB question waiting for its AI seat shows the server's queue place, then the answer", async () => {
    const ui = await mount("kb");
    queueNow = { place: 3, seated: false, full: false };
    hold = /^POST \/api\/v2\/ai\/kb\/ask(?:\?stream=1)? /;
    await ui.send("QA-kbwait");
    expect(ui.text()).toContain("คิวที่ 3 — กำลังตอบผู้ใช้ก่อนหน้า");
    await ui.release();
    expect(ui.text()).toContain("ANS-QA-kbwait");
    expect(ui.text()).not.toContain("คิวที่");
    expect(calls.filter((c) => c.startsWith("GET /api/v2/ai/queue ")).length).toBeGreaterThan(0);
  });

  it.each([
    ["erp", "http", "th"], ["erp", "stream", "en"], ["kb", "http", "th"],
  ] as const)("keeps a busy %s %s turn recoverable without resending it (%s)", async (target, response, locale) => {
    const ui = await mount(target, {}, locale);
    route = target;
    busyReply = response;
    await ui.send("QA-busy");
    const status = byTestId(ui.container, "chat-busy-status");
    expect(status?.getAttribute("role")).toBe("status");
    expect(status?.textContent).toContain(locale === "th" ? "AI กำลังทำงานอื่นอยู่" : "AI is busy");
    expect(ui.container.textContent).not.toMatch(/เกิดข้อผิดพลาด|Error:|private details|HTTP 503|ai_busy/);
    expect(byTestId(ui.container, "kb-ai-needs-mac")).toBeNull();
    expect(byTestId(ui.container, "chat-save-status")).toBeNull();
    const requests = () => calls.filter(c => /^POST \/api\/v2\/ai\/(chat |kb\/ask)/.test(c));
    busyReply = null;
    await ui.click("chat-restore-question");
    expect(ui.draft()).toBe("QA-busy");
    expect(requests()).toHaveLength(1);
    expect(byTestId(ui.container, "chat-busy-status")).toBeNull();
    await ui.send(ui.draft());
    expect(requests()).toHaveLength(2);
    expect(ui.text()).toContain("ANS-QA-busy");
  });

  it.each(["Stop", "503"])("%s keeps both the typed question and the new draft until manual restore", async failure => {
    const ui = await mount("erp");
    for (const draft of ["text", "file", "empty"]) {
      hold = failure === "Stop" ? /ai\/route/ : null;
      down503 = failure === "503";
      await ui.send("QA-original");
      if (draft === "text") await ui.type("new draft");
      if (draft === "file") await ui.pick("later.pdf");
      if (failure === "Stop") {
        await ui.click("ai-stop");
        await ui.release();
      } else {
        down503 = false;
        await act(async () => { win.dispatchEvent(new Event("online")); });
        await settle();
      }
      const mark = calls.length;
      if (draft !== "empty") {
        expect(ui.text()).toContain("QA-original");
        const restore = failure === "Stop" ? "chat-restore-stopped" : "chat-restore-question";
        if (failure === "503") {
          await ui.click("msg-actions-trigger");
          await ui.click("chat-edit");
          expect(ui.draft()).toBe(draft === "text" ? "new draft" : "");
          expect(ui.text()).toContain("QA-original");
          if (draft === "file") expect(ui.container.textContent).toContain("later.pdf");
        }
        await ui.click(restore);
        expect(ui.draft()).toBe(draft === "text" ? "new draft" : "");
        expect(ui.text()).toContain("QA-original");
        if (draft === "file") {
          expect(ui.container.textContent).toContain("later.pdf");
          await ui.click("remove-ref");
        } else await ui.type("");
        await ui.click(restore);
        expect(ui.text()).not.toContain("QA-original");
      }
      expect(ui.draft()).toBe("QA-original");
      expect(calls.slice(mark).filter(c => /^(POST|PATCH) /.test(c))).toEqual([]);
      await ui.click("kb-new-chat");
    }
  });

  it.each(["text", "file"])("refuses to cut history for an edit over a newer %s", async draft => {
    const ui = await mount("erp", {}, "en");
    await twoTurns(ui);
    if (draft === "text") await ui.type("new draft");
    else await ui.pick("later.pdf");
    const mark = calls.length;
    await ui.click("chat-edit");
    expect(ui.container.textContent).toContain("Clear the current draft");
    expect(calls.slice(mark).filter(c => /^(POST|PATCH) /.test(c))).toEqual([]);
    expect(ui.text()).toContain("ANS-QA2");
    expect(ui.draft()).toBe(draft === "text" ? "new draft" : "");
    if (draft === "file") expect(ui.container.textContent).toContain("later.pdf");
    await ui.click("kb-new-chat");
  });

  it("keeps a draft and file added while an edit is waiting for the history cut", async () => {
    const ui = await mount("erp");
    await twoTurns(ui);
    await ui.click("chat-edit");
    expect(waiting).toHaveLength(1);
    await ui.type("new draft");
    await ui.pick("later.pdf");
    await ui.release();
    expect(ui.draft()).toBe("new draft");
    expect(ui.container.textContent).toContain("later.pdf");
    expect(ui.text()).toContain("QA2");
    expect(ui.text()).not.toContain("ANS-QA2");
    await ui.type("");
    await ui.click("remove-ref");
    await ui.click("chat-restore-stopped");
    expect(ui.draft()).toBe("QA2");
    expect(ui.text()).toContain("ANS-QA1");
    expect(ui.text()).not.toContain("QA2");
    expect(calls.filter(c => c.startsWith("PATCH "))).toHaveLength(1);
    await ui.type("");
  });

  it("never persists or sends stopped routing questions with the next message or across chats", async () => {
    const ui = await mount("erp");
    hold = /ai\/route/;
    for (const question of ["QA-first", "QA-second"]) {
      await ui.send(question);
      await ui.type("kept");
      await ui.click("ai-stop");
      await ui.release();
    }
    expect(ui.text()).toContain("QA-first");
    expect(ui.text()).toContain("QA-second");
    expect([...store.values()].join()).not.toMatch(/QA-first|QA-second/);
    const mark = calls.length;
    expect(ui.text()).toContain("กู้ได้ก่อนปิดหรือเปลี่ยนแชท");
    await ui.click("chat-discard-stopped");
    expect(ui.text()).not.toContain("QA-first");
    expect(ui.text()).toContain("QA-second");
    expect(ui.draft()).toBe("kept");
    hold = null;
    route = "erp";
    await ui.send("QA-next");
    expect(calls.slice(mark).join()).not.toMatch(/QA-first|QA-second/);
    await ui.click("kb-new-chat");
    expect(ui.container.textContent).not.toMatch(/QA-first|QA-second/);
    expect(byTestId(ui.container, "chat-restore-stopped")).toBeNull();
  });

  it.each(["automatic", "manual", "edit"])("keeps a typed paperclip line in %s recovery", async action => {
    const ui = await mount("kb");
    const q = "QA-review\n📎 ดูเงื่อนไขหน้า 2 ก่อนส่ง";
    down503 = action !== "edit";
    await ui.send(q);
    if (action === "edit") {
      await ui.click("msg-actions-trigger");
      await ui.click("chat-edit");
    } else {
      if (action === "manual") await ui.type("keep");
      down503 = false;
      await act(async () => { win.dispatchEvent(new Event("online")); });
      await settle();
      if (action === "manual") {
        expect(ui.draft()).toBe("keep");
        await ui.type("");
        await ui.click("chat-restore-question");
      }
    }
    expect(ui.draft()).toBe(q);
    await ui.type("");
  });

  it.each(["none", "notes.txt", "scan.pdf"])("ERP edit and regenerate keep typed labels with %s", async name => {
    const ui = await mount("erp");
    route = "erp";
    const q = "QA-review\n[เอกสารแนบ: ตัวอย่าง.txt] ฉบับร่าง";
    if (name !== "none") await ui.pick(name);
    await ui.send(q);
    await ui.click("chat-regenerate");
    const posts = calls.filter(c => c.startsWith("POST /api/v2/ai/chat "));
    expect(posts).toHaveLength(2);
    expect(JSON.parse(posts[1].slice("POST /api/v2/ai/chat ".length)).message).toBe(q);
    await ui.click("msg-actions-trigger");
    await ui.click("chat-edit");
    expect(ui.draft()).toBe(q);
    if (name !== "none") expect(byTestId(ui.container, "remove-ref")?.getAttribute("aria-label")).toContain(name);
    await ui.click("kb-new-chat");
  });

  it.each([
    ["503", "png"], ["503", "pdf"], ["edit", "png"], ["edit", "pdf"],
  ])("%s preserves the prepared %s and receipt handoff on resend", async (action, ext) => {
    const ui = await mount("erp");
    route = "erp";
    busyReply = action === "503" ? "http" : null;
    await ui.pick(`receipt.${ext}`);
    await ui.send("QA1 ใบเสร็จรับเงินจากร้านมะลิ ยอดรวม 128.50 บาท");
    if (busyReply) {
      busyReply = null;
      await ui.click("chat-restore-question");
    } else {
      await ui.click("msg-actions-trigger");
      await ui.click("chat-edit");
    }
    await ui.send(ui.draft());
    const prefix = "POST /api/v2/ai/chat ";
    const posts = calls.filter(c => c.startsWith(prefix)).map(c => JSON.parse(c.slice(prefix.length)));
    const expected = ext === "png" ? {} : { ocr_context_id: scanned[0] };
    expect(posts).toHaveLength(2);
    for (const post of posts) {
      expect(post).toMatchObject({ attachment_ids: ["ref"], ...expected });
      expect(post).not.toHaveProperty("image_base64");
    }
    expect(scanned).toHaveLength(ext === "pdf" ? 1 : 0);
    await ui.click("erp-ocr-handoff");
    expect(scanned).toHaveLength(1);
    expect(navigated[0]?.search?.scan).toBe(scanned[0]);
    expect(calls.filter(c => c.startsWith("POST /api/v2/storage/files"))).toHaveLength(1);
  });

  it.each([
    ["remove-ref", "png"], ["remove-ref", "pdf"], ["kb-new-chat", "pdf"], ["permission loss", "png"], ["close panel", "pdf"],
  ])("%s clears the restored %s before the next send", async (action, ext) => {
    const ui = await mount("erp", {}, "en", staff);
    route = "erp";
    busyReply = "http";
    await ui.pick(`receipt.${ext}`);
    await ui.send("QA1");
    busyReply = null;
    await ui.click("chat-restore-question");
    expect(byTestId(ui.container, "remove-ref")).toBeTruthy();
    if (action === "permission loss") await ui.changeSession({ ...staff, permissions: ["assistant:access", "kb:ask"] });
    else if (action === "close panel") await ui.reopen();
    else await ui.click(action);
    expect(byTestId(ui.container, "remove-ref")).toBeNull();
    await ui.send("QB1");
    const post = calls.find(c => c.startsWith("POST /api/v2/ai/chat ") && c.includes("QB1"));
    expect(post).toBeDefined();
    expect(post).not.toMatch(/attachment_ids|image_base64|ocr_context_id/);
  });

  const originalReceipt = "QA1 ใบเสร็จรับเงินจากร้านมะลิ ยอดรวม 128.50 บาท\n📎 ตรวจบรรทัดสุดท้าย";
  const savedReceipt = async (ui: Ui, name: string) => {
    route = "erp";
    await ui.pick(name);
    await ui.send(originalReceipt);
    if (name.endsWith(".png")) {
      expect(scanRequests()).toHaveLength(0);
      await ui.click("erp-ocr-handoff");
    }
    expect(scanned).toHaveLength(1);
    expect(scanRequests()).toEqual([{ attachment_id: "ref", conversation_id: "erp-A", mode: "accounting", save_history: true }]);
    restoredFile = { attachments: [receiptFile(name)], ocr_context_id: scanned[0] };
    return scanned[0];
  };

  for (const opening of ["switch", "reload"]) for (const action of ["edit", "regenerate"]) {
    it.each(["receipt.png", "receipt.pdf", "two.pdf"])(`history OCR after ${opening} and ${action} reuses %s without sending a scan`, async name => {
      const ui = await mount("erp");
      const id = await savedReceipt(ui, name);
      if (opening === "switch") {
        await ui.click("kb-new-chat");
        await ui.send("QB1");
        expect(ui.text()).toContain("ANS-QB1");
      }
      const mark = calls.length;
      if (opening === "reload") await ui.reload();
      else {
        await act(async () => { win.dispatchEvent(new CustomEvent(AI_OPEN_CHAT_EVENT, { detail: { source: "erp", id: "erp-A" } })); });
        await settle();
      }
      expect(calls.slice(mark).some(c => c.startsWith("GET /api/v2/ai/conversations?id=erp-A"))).toBe(true);
      expect(ui.text()).toContain(name);
      expect(ui.text()).not.toContain("QB1");
      expect(scanRequests(mark)).toHaveLength(0);
      const verify = { attachment_id: "ref", conversation_id: "erp-A", reuse_only: true, ocr_context_id: id };
      if (action === "edit") {
        await ui.click("msg-actions-trigger");
        await ui.click("chat-edit");
        expect(byTestId(ui.container, "remove-ref")?.getAttribute("aria-label")).toContain(name);
        expect(ui.draft()).toBe(originalReceipt);
        await ui.send(ui.draft() + " ทวนอีกครั้ง");
      } else {
        await ui.type("ร่างใหม่");
        await ui.click("chat-regenerate");
        expect(ui.draft()).toBe("ร่างใหม่");
      }
      const replay = calls.slice(mark);
      expect(scanRequests(mark)).toEqual([verify]);
      const check = replay.findIndex(c => c.includes('"reuse_only":true'));
      expect(replay.findIndex(c => c.startsWith("PATCH "))).toBeGreaterThan(check);
      const prefix = "POST /api/v2/ai/chat ";
      const posts = replay.filter(c => c.startsWith(prefix)).map(c => JSON.parse(c.slice(prefix.length)));
      expect(posts).toHaveLength(1);
      expect(posts[0]).toMatchObject({
        conversation_id: "erp-A", attachment_ids: ["ref"], ocr_context_id: id,
        message: action === "edit" ? originalReceipt + " ทวนอีกครั้ง" : originalReceipt,
      });
      if (action === "regenerate") expect(posts[0]).toMatchObject({ replay: true, use_memory: false });
      expect(posts[0].image_base64).toBeUndefined();
      await ui.click("erp-ocr-handoff");
      expect(scanRequests(mark)).toEqual([verify, verify]);
      expect(navigated.at(-1)).toEqual({ to: "/ocr", search: { scan: id } });
      expect(scanned).toEqual([id]);
      expect(calls.slice(mark).filter(c => /^POST .*\/(storage\/files|ess\/requests|finance\/expenses)/.test(c))).toEqual([]);
    });
  }

  it.each(["edit", "regenerate", "open"])("history OCR cancels %s if the saved result cannot be verified", async action => {
    const ui = await mount("erp");
    await savedReceipt(ui, "receipt.pdf");
    await ui.reload();
    reuseError = action === "edit" ? 404 : action === "regenerate" ? 403 : "mismatch";
    const mark = calls.length;
    if (action === "edit") await ui.click("msg-actions-trigger");
    await ui.click(action === "open" ? "erp-ocr-handoff" : "chat-" + action);
    expect(scanRequests(mark)).toMatchObject([{reuse_only: true, ocr_context_id: scanned[0]}]);
    expect(navigated).toEqual([]);
    expect(calls.slice(mark).filter(c => /^PATCH |^POST .*\/(chat|storage\/files|ess\/requests)/.test(c))).toEqual([]);
    expect(ui.text()).toContain("ANS-QA1");
    expect(ui.text()).toContain("receipt.pdf");
    expect(ui.container.textContent).not.toContain("unavailable");
  });

  it.each(["edit", "regenerate", "open"])("history OCR explains a held file on %s without retrying or losing a turn", async action => {
    const ui = await mount("erp");
    const id = await savedReceipt(ui, "receipt.pdf");
    await ui.reload();
    rejectScan = true;
    const mark = calls.length;
    if (action === "edit") await ui.click("msg-actions-trigger");
    await ui.click(action === "open" ? "erp-ocr-handoff" : "chat-" + action);
    expect(scanRequests(mark)).toEqual([{ attachment_id: "ref", conversation_id: "erp-A", reuse_only: true, ocr_context_id: id }]);
    expect(calls.slice(mark).filter(c => /^PATCH |^POST .*\/(chat|storage\/files|ess\/requests)/.test(c))).toEqual([]);
    expect(navigated).toEqual([]);
    expect(ui.text()).toContain("ANS-QA1");
    expect(ui.container.textContent).toContain("ยังไม่อนุญาตให้เก็บหรือส่งต่อ");
    expect(ui.container.textContent).not.toContain("patient_data_blocked");
  });

  it.each(["new-chat", "account", "permission"])("history OCR ignores late verification on %s", async change => {
    const ui = await mount("erp", {}, "th", staff);
    await savedReceipt(ui, "receipt.pdf");
    await ui.reload();
    const mark = calls.length;
    hold = /^POST .*ocr\/scan /;
    await ui.click(change === "account" ? "erp-ocr-handoff" : "chat-regenerate");
    expect(waiting).toHaveLength(1);
    if (change === "new-chat") await ui.click("kb-new-chat");
    if (change === "account") await ui.changeSession({ ...staff, session_id: "s2", user_id: "other" }, true);
    if (change === "permission") await ui.changeSession({ ...staff, permissions: ["kb:ask"] });
    await ui.type("ร่างต่อมา");
    hold = null;
    await ui.release();
    expect(navigated).toEqual([]);
    expect(ui.draft()).toBe("ร่างต่อมา");
    expect(calls.slice(mark).filter(c => /^PATCH |^POST .*\/chat /.test(c))).toEqual([]);
  });

  for (const source of ["erp", "kb"] as const) {
    it.each(["restore", "switch", "masked", "offline"])("file privacy for " + source + " on %s", async mode => {
      const ui = await mount("erp");
      await ui.close();
      const id = source === "erp" ? "erp-A" : "conv-A";
      const { kbKey, erpKey } = chatKeys(null);
      store.set(source === "erp" ? erpKey : kbKey, id);
      const file = receiptFile("private.pdf");
      const messages = [
        { source, id: "q", role: "user", content: "question", attachments: mode === "switch" ? [file, receiptFile("second.pdf")] : [file], saved: true,
          ...(source === "erp" && { ocr_context_id: "cached-scan" }) },
        { source, id: "a", role: "assistant", content: "PRIVATE-ANSWER" },
      ];
      const key = chatThreadCacheKey(source, id);
      ui.client.setQueryData(key, messages);
      const listKey = historyListQuery(true).queryKey;
      ui.client.setQueryData(listKey, [{ key: source + ":" + id, source, id, title: "PRIVATE-TITLE" }]);
      ui.client.setQueryData(chatSnapshotKey(), { kb: null, erp: null, [source]: id, order: "", messages });
      ui.client.setQueryData(["ai-chat", "restore", true, null], {
        kbId: null, erpId: null, [source + "Id"]: id, kb: [], erp: [], [source]: messages,
        read: { kb: null, erp: null, [source]: id },
      });
      if (mode === "switch") store.delete(source === "erp" ? erpKey : kbKey);
      if (mode === "offline") await ui.offline();
      hold = /^GET .*conversations(?:\?id=erp-A|\/conv-A)/;
      await ui.render({});
      if (mode === "switch") {
        await act(async () => { win.dispatchEvent(new CustomEvent(AI_OPEN_CHAT_EVENT, { detail: { source, id } })); });
        await settle();
      }
      expect(ui.text()).not.toMatch(/PRIVATE-ANSWER|private.pdf/);
      expect(JSON.stringify(ui.client.getQueryData(listKey))).not.toContain("PRIVATE-TITLE");
      await ui.type("separate draft");
      if (mode === "masked") {
        said(source === "erp" ? erpChats : kbChats, id, "hidden", "MASKED");
      } else deniedThread = source === "erp" ? 403 : 404;
      if (mode === "offline") await ui.online();
      await ui.release();
      expect(ui.text()).not.toMatch(/PRIVATE-ANSWER|private.pdf/);
      expect(JSON.stringify(ui.client.getQueryData(key) ?? [])).not.toContain("PRIVATE-ANSWER");
      if (mode === "masked") expect(ui.text()).toContain("MASKED");
      // A denied room can close. Keep its draft scoped to the original room, never on the next one.
      expect(readDraft(chatDraftKey("", null, `${source}:${id}`))).toBe("separate draft");
    });
  }

  it("history OCR blocks replay and edit of a previously bound but unavailable scan", async () => {
    const ui = await mount("erp");
    await savedReceipt(ui, "receipt.pdf");
    restoredFile = { attachments: [receiptFile("receipt.pdf")], ocr_unavailable: true };
    await ui.reload();
    expect(ui.text()).toContain("ผลสแกนเดิม");
    expect(byTestId(ui.container, "chat-edit")).toBeNull();
    expect(byTestId(ui.container, "chat-regenerate")).toBeNull();
    expect(byTestId(ui.container, "erp-ocr-handoff")).toBeNull();
    expect(calls.some(c => c.startsWith("PATCH "))).toBe(false);
    expect(scanned).toHaveLength(1);
  });

  it("history OCR rechecks a repeated direct link instead of reopening cached fields after revocation", async () => {
    const ui = await mount("erp");
    const id = await savedReceipt(ui, "receipt.pdf");
    await ui.click("erp-ocr-handoff");
    await ui.openWorkbench();
    expect(propsOf(findField(ui.container, "ocr-vendor")!).value).toBe("ร้านมะลิ");
    await ui.close();
    scanned = [];
    await ui.openWorkbench();
    expect(calls.filter(c => c.startsWith("GET /api/v2/ai/ocr/history?id=" + id))).toHaveLength(2);
    expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
    expect(ui.container.textContent).not.toContain("ร้านมะลิ");
  });

  it("history OCR separates a changed draft from another delayed or revoked link and rechecks the same scan on a site change", async () => {
    const ui = await mount("erp", {}, "th", staff);
    const id = await savedReceipt(ui, "receipt.pdf");
    await ui.click("erp-ocr-handoff");
    await ui.openWorkbench();
    await fire(findField(ui.container, "ocr-vendor")!, "onChange", { target: { value: "QA-edited" } });
    await fire(byTestId(ui.container, "ocr-confirm-checkbox")!, "onChange", { target: { checked: true } });
    hold = /^GET .*ocr\/history\?id=gone/;
    navigated.push({to: "/ocr", search: {scan: "gone"}});
    await ui.openWorkbench();
    expect(waiting).toHaveLength(1);
    expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
    expect(byTestId(ui.container, "ocr-save-expense")).toBeNull();
    hold = null;
    await ui.release();
    expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
    navigated.push({to: "/ocr", search: { scan: id }});
    await ui.openWorkbench();
    expect(propsOf(findField(ui.container, "ocr-vendor")!).value).toBe("QA-edited");
    expect(propsOf(byTestId(ui.container, "ocr-confirm-checkbox")!).checked).toBe(false);
    scanned = [];
    await ui.changeWorkbenchSession({ ...staff, operating_site: "other" });
    expect(calls.filter(c => c.startsWith("GET /api/v2/ai/ocr/history?id=" + id))).toHaveLength(3);
    expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
    expect(ui.container.textContent).not.toContain("QA-edited");
  });

  const clickOldRow = async (ui: Ui) => {
    const button = byTestId(ui.container, "ocr-history-row")!.firstChild as FakeElement;
    await fire(button, "onClick", {});
    await settle();
  };

  it.each([true, false])("review27 rechecks a cached row on click (deep link %s)", async link => {
    const ui = await mount("erp", {}, "th", staff);
    if (link) {
      scanned.push("scanA");
      navigated.push({to: "/ocr", search: {scan: "scanA"}});
    }
    await ui.openWorkbench();
    revokedRow = true;
    await clickOldRow(ui);
    expect(calls.filter(c => c.startsWith("GET /api/v2/ai/ocr/history?id=previous "))).toHaveLength(1);
    expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
    expect(byTestId(ui.container, "ocr-problem")?.textContent).toContain("ผลสแกน");
    expect(byTestId(ui.container, "ocr-save-expense")).toBeNull();
  });

  it.each([true, false])("review27 revalidates a draft without restoring confirmations (revoked %s)", async revoked => {
    const ui = await mount("erp", {}, "th", staff);
    await ui.openWorkbench();
    await clickOldRow(ui);
    await fire(findField(ui.container,"ocr-vendor")!, "onChange", {target:{value:"QA-local"}});
    await fire(byTestId(ui.container, "ocr-confirm-checkbox")!, "onChange", {target:{checked:true}});
    await ui.close();
    revokedRow = revoked;
    hold = /^GET .*ocr\/history\?id=previous/;
    await ui.openWorkbench();
    expect(calls.filter(c => c.startsWith("GET /api/v2/ai/ocr/history?id=previous "))).toHaveLength(2);
    expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
    hold = null;
    await ui.release();
    if (revoked) {
      expect(byTestId(ui.container,"ocr-result-view")).toBeNull();
      expect(ui.container.textContent).not.toContain("ร้านเดิม");
    } else {
      expect(propsOf(findField(ui.container,"ocr-vendor")!).value).toBe("QA-local");
      expect(propsOf(byTestId(ui.container,"ocr-confirm-checkbox")!).checked).toBe(false);
    }
  });

  it.each(["site", "file"])("review27 ignores a delayed history row after changing %s", async change => {
    const ui = await mount("erp", {}, "th", staff);
    await ui.openWorkbench();
    hold = /^GET .*ocr\/history\?id=previous/;
    await clickOldRow(ui);
    expect(waiting).toHaveLength(1);
    expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
    if (change === "site") await ui.changeWorkbenchSession({ ...staff, operating_site: "other" });
    else {
      await fire(byTestId(ui.container, "workbench-scan-file")!, "onChange", { target: { files: [new File(["new"], "new.png")] } });
      await settle();
      await fire(findField(ui.container, "ocr-vendor")!, "onChange", { target: { value: "QA-new" } });
    }
    hold = null;
    await ui.release();
    if (change === "site") expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
    else expect(propsOf(findField(ui.container, "ocr-vendor")!).value).toBe("QA-new");
    expect(byTestId(ui.container, "ocr-problem")).toBeNull();
  });

  it("review27 restores a different file from an A link only as its own verified B draft", async () => {
    const ui = await mount("erp", {}, "th", staff);
    scanned.push("scanA");
    navigated.push({to: "/ocr", search: {scan:"scanA"}});
    await ui.openWorkbench();
    await fire(findField(ui.container,"ocr-vendor")!, "onChange", {target:{value:"QA-A"}});
    await fire(byTestId(ui.container,"workbench-scan-file")!, "onChange", {target:{files:[new File(["new"],"new.png")]}});
    await settle();
    expect(workbenchScan).not.toBe("");
    await fire(findField(ui.container,"ocr-vendor")!, "onChange", {target:{value:"QA-B"}});
    await fire(byTestId(ui.container, "ocr-confirm-checkbox")!, "onChange", {target:{checked:true}});
    await ui.close();
    await ui.openWorkbench();
    expect(propsOf(findField(ui.container,"ocr-vendor")!).value).toBe("QA-A");
    navigated.length = 0;
    await ui.openWorkbench();
    expect(calls.some(c => c.startsWith("GET /api/v2/ai/ocr/history?id=" + workbenchScan))).toBe(true);
    expect(propsOf(findField(ui.container,"ocr-vendor")!).value).toBe("QA-B");
    expect(propsOf(byTestId(ui.container,"ocr-confirm-checkbox")!).checked).toBe(false);
  });

  const removeScan = async (ui: Ui, label = "ร้านเดิม") => {
    await fire(findField(ui.container, `ลบ ${label}`, "aria-label")!, "onClick");
    await settle();
  };

  it.each(["waiting", "open", "reopened"])("review28 deletes only the selected scan when %s", async state => {
    const ui = await mount("erp", {}, "th", staff);
    await ui.openWorkbench();
    if (state === "waiting") hold = /^GET .*ocr\/history\?id=previous/;
    await clickOldRow(ui);
    if (state !== "waiting") {
      await fire(findField(ui.container, "ocr-vendor")!, "onChange", { target: { value: "QA-deleted" } });
      await fire(byTestId(ui.container, "ocr-confirm-checkbox")!, "onChange", { target: { checked: true } });
      expect(propsOf(byTestId(ui.container, "ocr-confirm-checkbox")!).checked).toBe(true);
    }
    if (state === "reopened") hold = /^DELETE .*ocr\/history/;
    await removeScan(ui);
    expect(calls.filter(c => c.startsWith("DELETE /api/v2/ai/ocr/history?id=previous "))).toHaveLength(1);
    if (state === "reopened") {
      await ui.close();
      await ui.openWorkbench();
      expect(propsOf(findField(ui.container, "ocr-vendor")!).value).toBe("QA-deleted");
    }
    if (state !== "open") expect(waiting).toHaveLength(1);
    hold = null;
    await ui.release();
    expect(revokedRow).toBe(true);
    expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
    expect(byTestId(ui.container, "ocr-confirm-checkbox")).toBeNull();
    expect(byTestId(ui.container, "ocr-save-expense")).toBeNull();
    expect(ui.client.getQueriesData({ queryKey: ["ocr-draft"] })).toEqual([]);
    const count = calls.length;
    await ui.close();
    await ui.openWorkbench();
    expect(calls.slice(count).some(c => c.includes("history?id=previous"))).toBe(false);
    expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
  });

  it.each(["waiting", "draft"])("review28 keeps a different %s B when A is deleted", async state => {
    const ui = await mount("erp", {}, "th", staff);
    scanned.push("scanB");
    navigated.push({ to: "/ocr", search: { scan: "scanB" } });
    if (state === "waiting") hold = /^GET .*ocr\/history\?id=scanB/;
    await ui.openWorkbench();
    if (state === "waiting") expect(waiting).toHaveLength(1);
    else {
      await fire(findField(ui.container, "ocr-vendor")!, "onChange", { target: { value: "QA-B" } });
      await fire(byTestId(ui.container, "ocr-confirm-checkbox")!, "onChange", { target: { checked: true } });
    }
    await removeScan(ui);
    expect(revokedRow).toBe(true);
    hold = null;
    await ui.release();
    expect(propsOf(findField(ui.container, "ocr-vendor")!).value).toBe(state === "waiting" ? "ร้านมะลิ" : "QA-B");
    expect(propsOf(byTestId(ui.container, "ocr-confirm-checkbox")!).checked).toBe(state === "draft");
  });

  it.each(["closed", "new file", "new account"])("review28 a delayed delete respects the current editor when %s", async state => {
    const ui = await mount("erp", {}, "th", staff);
    await ui.openWorkbench();
    await clickOldRow(ui);
    hold = /^DELETE .*ocr\/history/;
    await removeScan(ui);
    expect(waiting).toHaveLength(1);
    if (state === "closed") await ui.close();
    else {
      if (state === "new account") {
        await ui.changeWorkbenchSession({ ...staff, user_id: "other", session_id: "s2" });
        await clickOldRow(ui);
      } else {
        await fire(byTestId(ui.container, "workbench-scan-file")!, "onChange", { target: { files: [new File(["new"], "new.png")] } });
        await settle();
      }
      await fire(findField(ui.container, "ocr-vendor")!, "onChange", { target: { value: "QA-untouched" } });
    }
    hold = null;
    await ui.release();
    expect(revokedRow).toBe(true);
    expect(ui.client.getQueriesData({ queryKey: ["ocr-draft"] })).toEqual([]);
    if (state === "closed") {
      const mark = calls.length;
      await ui.openWorkbench();
      expect(calls.slice(mark).some(c => c.includes("history?id=previous"))).toBe(false);
      expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
    } else {
      expect(propsOf(findField(ui.container, "ocr-vendor")!).value).toBe("QA-untouched");
      if (state === "new file") {
        await ui.close();
        await ui.openWorkbench();
        expect(propsOf(findField(ui.container, "ocr-vendor")!).value).toBe("QA-untouched");
      }
    }
  });

  it("review28 keeps a draft on failed delete and clears the preview only on success", async () => {
    const ui = await mount("erp", {}, "th", staff);
    await ui.openWorkbench();
    await fire(byTestId(ui.container, "workbench-scan-file")!, "onChange", { target: { files: [new File(["new"], "new.png")] } });
    await settle();
    await fire(findField(ui.container, "ocr-vendor")!, "onChange", { target: { value: "QA-preserve" } });
    refuseDelete = true;
    await removeScan(ui, "ร้านมะลิ");
    expect(propsOf(findField(ui.container, "ocr-vendor")!).value).toBe("QA-preserve");
    expect(workbenchScan).not.toBe("");
    expect(calls.filter(c => c.startsWith(`DELETE /api/v2/ai/ocr/history?id=${workbenchScan} `))).toHaveLength(1);
    refuseDelete = false;
    await removeScan(ui, "ร้านมะลิ");
    expect(workbenchScan).toBe("");
    expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
  });

  it.each(["removed", "unbound", "missing", "multiple"])("history OCR does not carry over a result for %s files", async change => {
    const ui = await mount("erp");
    await savedReceipt(ui, "receipt.pdf");
    if (change === "unbound") restoredFile = { attachments: [{ ...receiptFile("receipt.pdf"), id: "another", sha256: "b".repeat(64) }] };
    if (change === "missing") restoredFile!.attachments = [];
    if (change === "multiple") restoredFile!.attachments.push({...receiptFile("copy.pdf"), id: "other"});
    await ui.reload();
    if (change === "removed") {
      await ui.click("msg-actions-trigger");
      await ui.click("chat-edit");
      await ui.click("remove-ref");
    } else expect(byTestId(ui.container, "erp-ocr-handoff")).toBeNull();
    const mark = calls.length;
    if (change === "removed") await ui.send("QA2");
    else await ui.click("chat-regenerate");
    expect(calls.slice(mark).some(c => c.includes("ocr_context_id") || c.includes("ocr/scan"))).toBe(false);
    expect(byTestId(ui.container, "erp-ocr-handoff")).toBeNull();
    if (change === "missing") {
      expect(calls.slice(mark).some(c => /^PATCH |^POST .*\/chat /.test(c))).toBe(false);
      expect(ui.text()).toContain("ANS-QA1");
      expect(ui.container.textContent).toContain("ไฟล์");
    }
  });

  it.each(["receipt.png", "receipt.pdf"])("history OCR cannot lose the reference when reopening a persisted %s snapshot", async name => {
    const ui = await mount("erp");
    const id = await savedReceipt(ui, name);
    const snapshot = ui.client.getQueryData(chatSnapshotKey());
    expect(snapshot).toMatchObject({ erp: "erp-A" });
    await ui.close();
    resetChatStreamStore();
    ui.client.clear();
    // The app's persisted snapshot contains neither the WeakMap entry nor the photo data URL.
    ui.client.setQueryData(chatSnapshotKey(), JSON.parse(JSON.stringify(snapshot, (key, value) => key === "image" ? undefined : value)));
    const mark = calls.length;
    await ui.render({});
    expect(ui.text()).toContain(name);
    await ui.click("chat-regenerate");
    expect(scanRequests(mark)).toEqual([{ attachment_id: "ref", conversation_id: "erp-A", reuse_only: true, ocr_context_id: id }]);
    expect(calls.slice(mark).filter(c => c.startsWith("POST /api/v2/ai/chat "))).toMatchObject([expect.stringContaining(`"ocr_context_id":"${id}"`)]);
  });

  it("history OCR lets the user open the bound scan even when the reply contains no receipt terms", async () => {
    const ui = await mount("erp");
    const id = await savedReceipt(ui, "receipt.pdf");
    erpChats.get("erp-A")![1].content = "สรุปได้แล้ว";
    await ui.reload();
    expect(byTestId(ui.container,"erp-ocr-handoff")?.textContent).toContain("เปิดผลสแกนเดิม");
    await ui.click("erp-ocr-handoff");
    expect(navigated).toEqual([{ to: "/ocr", search: { scan: id } }]);
    expect(scanned).toEqual([id]);
  });

  it("history OCR does not post after access is withdrawn during the rewind", async () => {
    const ui = await mount("erp", {}, "th", staff);
    await savedReceipt(ui, "receipt.pdf");
    await ui.reload();
    const mark = calls.length;
    hold = /^PATCH /;
    await ui.click("chat-regenerate");
    expect(waiting).toHaveLength(1);
    await ui.changeSession({...staff, permissions:["kb:ask"]});
    await ui.type("เก็บร่างนี้ไว้");
    hold = null;
    await ui.release();
    expect(calls.slice(mark).some(c => c.startsWith("POST /api/v2/ai/chat "))).toBe(false);
    expect(navigated).toEqual([]);
    expect(ui.draft()).toBe("เก็บร่างนี้ไว้");
    await ui.changeSession(staff);
    await ui.type("");
    await ui.click("chat-restore-stopped");
    expect(ui.draft()).toBe(originalReceipt);
    expect(byTestId(ui.container, "remove-ref")).toBeTruthy();
    expect(calls.slice(mark).some(c => c.startsWith("POST /api/v2/ai/chat "))).toBe(false);
  });

  it("history OCR uses the active bot and checks the same photo on a second review", async () => {
    const ui = await mount("erp", {}, "th", staff);
    try {
      await act(async () => setActiveBotId(staffBot.id));
      await settle();
      route = "erp";
      await ui.pick("receipt.png");
      await ui.send(originalReceipt);
      expect(scanRequests()).toEqual([]);
      await ui.click("erp-ocr-handoff");
      await ui.click("erp-ocr-handoff");
      const link = { attachment_id: "ref", conversation_id: "erp-A", bot_id: staffBot.id };
      expect(scanRequests()).toEqual([
        { ...link, mode: "accounting", save_history: true },
        { ...link, reuse_only: true, ocr_context_id: scanned[0] },
      ]);
      expect(scanned).toHaveLength(1);
      expect(navigated.map(n => n.search?.scan)).toEqual([scanned[0], scanned[0]]);
    } finally {
      await act(async () => setActiveBotId(null));
    }
  });

  it("history OCR repeated regenerate taps must not rewind the previous turn twice", async () => {
    const ui = await mount("erp");
    await savedReceipt(ui, "receipt.pdf");
    await ui.reload();
    const mark = calls.length;
    hold = /^POST .*ocr\/scan /;
    const replay = propsOf(byTestId(ui.container, "chat-regenerate")!).onClick as () => void;
    await act(async () => { replay(); replay(); });
    await settle();
    hold = null;
    await ui.release();
    expect(calls.slice(mark).filter(c => c.startsWith("PATCH "))).toHaveLength(1);
    expect(scanRequests(mark)).toHaveLength(1);
    expect(calls.slice(mark).filter(c => c.startsWith("POST /api/v2/ai/chat "))).toHaveLength(1);
  });

  it("history OCR accepts just one rapid review tap and stops a pending scan when leaving the thread", async () => {
    const ui = await mount("erp");
    route = "erp";
    await ui.pick("receipt.png");
    await ui.send(originalReceipt);
    hold = /^POST .*ocr\/scan /;
    const open = propsOf(byTestId(ui.container, "erp-ocr-handoff")!).onClick as () => void;
    await act(async () => { open(); open(); });
    await settle();
    expect(scanRequests()).toHaveLength(1);
    expect(byTestId(ui.container, "chat-regenerate")).toBeNull();
    await ui.click("kb-new-chat");
    hold = null;
    await ui.release();
    expect(navigated).toEqual([]);
    expect(scanned).toHaveLength(0);
  });

  it.each(["available", "deleted", "replaced"])("history OCR opens only the verified result beyond 50 newer scans (%s)", async state => {
    const ui = await mount("erp");
    const id = await savedReceipt(ui, "receipt.pdf");
    for (let i = 0; i < 50; i++) scanned.push("later-" + i);
    await ui.reload();
    await ui.click("erp-ocr-handoff");
    expect(navigated).toEqual([{to: "/ocr", search: {scan: id}}]);
    if (state === "deleted") scanned.shift();
    hold = /^GET .*ocr\/history\?id=/;
    await ui.openWorkbench();
    expect(calls.filter(c => c.startsWith("GET /api/v2/ai/ocr/history?id="))).toEqual([`GET /api/v2/ai/ocr/history?id=${id} `]);
    expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
    if (state === "replaced") {
      await fire(byTestId(ui.container, "workbench-scan-file")!, "onChange", { target: { files: [new File(["new"], "new.png")] } });
    }
    hold = null;
    await ui.release();
    if (state === "deleted") {
      expect(byTestId(ui.container, "ocr-result-view")).toBeNull();
      expect(byTestId(ui.container, "ocr-problem")?.textContent).toContain("ผลสแกน");
      return;
    }
    if (state === "replaced") {
      expect(propsOf(findField(ui.container, "ocr-total")!).value).toBe("135.00");
      expect(propsOf(findField(ui.container, "ocr-vendor")!).value).not.toBe("ร้านมะลิ");
      return;
    }
    expect(propsOf(findField(ui.container, "ocr-vendor")!).value).toBe("ร้านมะลิ");
    expect(propsOf(findField(ui.container, "ocr-total")!).value).toBe("128.50");
    expect(scanned).toHaveLength(51);
  });

  it("history OCR allows a verified stored file with read access alone and no new upload", async () => {
    const ui = await mount("erp", {}, "th", staff);
    const id = await savedReceipt(ui, "receipt.pdf");
    await ui.reload();
    await ui.changeSession({ ...staff, permissions: ["assistant:access"] });
    expect(byTestId(ui.container, "ai-image-input")).toBeNull();
    const mark = calls.length;
    await ui.click("msg-actions-trigger");
    await ui.click("chat-edit");
    expect(byTestId(ui.container, "remove-ref")).toBeTruthy();
    await ui.send(ui.draft() + " ทวนอีกครั้ง");
    expect(scanRequests(mark)).toEqual([{ attachment_id: "ref", conversation_id: "erp-A", reuse_only: true, ocr_context_id: id }]);
    expect(calls.slice(mark).some(c => c.includes("storage/files"))).toBe(false);
    expect(calls.slice(mark).filter(c => c.startsWith("POST /api/v2/ai/chat "))).toMatchObject([expect.stringContaining(`"ocr_context_id":"${id}"`)]);
  });

  it("keeps the last typed line when a PDF reference fails twice", async () => {
    const ui = await mount("erp");
    const q = "ดูรายงาน\n📎 ตรวจคำอธิบายท้ายบท";
    busyReply = "http";
    await ui.pick("original.pdf");
    for (let attempt = 0; attempt < 2; attempt++) {
      await ui.send(q);
      await ui.click("chat-restore-question");
      expect(ui.draft()).toBe(q);
      expect(byTestId(ui.container, "remove-ref")?.getAttribute("aria-label")).toContain("original.pdf");
    }
    expect(calls.filter(c => c.startsWith("POST /api/v2/storage/files"))).toHaveLength(1);
    await ui.click("kb-new-chat");
  });

  it("leaves one recoverable question when the KB comes back during a new ERP turn", async () => {
    const ui = await mount("erp");
    down503 = true;
    await ui.send("QA-unanswered");
    expect(byTestId(ui.container, "kb-ai-needs-mac")).toBeTruthy();
    hold = /^POST \/api\/v2\/ai\/chat /;
    await ui.send("ยอดขายวันนี้");
    expect(waiting.length).toBe(1);
    down503 = false;
    await act(async () => { win.dispatchEvent(new Event("online")); });
    await settle();
    await ui.release();
    expect(ui.text()).toContain("ANS-ยอดขายวันนี้");
    expect(ui.draft()).toBe("");
    expect(ui.text().match(/QA-unanswered/g)).toHaveLength(1);
    await ui.click("chat-restore-question");
    expect(ui.draft()).toBe("QA-unanswered");
    expect(byTestId(ui.container, "chat-restore-question")).toBeNull();
    expect(ui.text()).toContain("ANS-ยอดขายวันนี้");
    await ui.type("");
  });

  it.each(["Stop", "503"])("keeps both files on %s with a newer draft", async failure => {
    const ui = await mount("erp");
    await ui.pick("original.txt");
    hold = failure === "Stop" ? /ai\/route/ : null;
    down503 = failure === "503";
    await ui.send("QA-original");
    await ui.type("QA-new");
    holdPick = true;
    await ui.pick("later.pdf");
    if (failure === "Stop") await ui.click("ai-stop");
    else {
      down503 = false;
      await act(async () => { win.dispatchEvent(new Event("online")); });
      await settle();
    }
    await ui.release();
    expect(ui.draft()).toBe("QA-new");
    expect(ui.text()).toContain("QA-original");
    expect(byTestId(ui.container, "remove-ref")?.getAttribute("aria-label")).toContain("later.pdf");
    await ui.click("remove-ref");
    await ui.type("");
    await ui.click(failure === "Stop" ? "chat-restore-stopped" : "chat-restore-question");
    expect(ui.draft()).toBe("QA-original");
    expect(byTestId(ui.container, "remove-ref")?.getAttribute("aria-label")).toContain("original.txt");
    expect(calls.filter(c => c.startsWith("POST /api/v2/storage/files"))).toHaveLength(2);
    await ui.click("kb-new-chat");
  });

  it.each(["empty", "text", "file"])("Stop drops the offline KB post and preserves the question (composer: %s)", async draft => {
    const ui = await mount("erp");
    await ui.pick("original.txt");
    await ui.offline();
    await ui.send("QA-offline");
    expect(ui.client.getMutationCache().getAll().filter(m => m.state.isPaused)).toHaveLength(1);
    if (draft === "text") await ui.type("next draft");
    if (draft === "file") await ui.pick("new.pdf");
    await ui.click("ai-stop");
    await ui.online();
    expect(calls.filter(c => /^POST .*\/ai\/(kb\/ask|route|chat)(?:\?| )/.test(c))).toEqual([]);
    expect(ui.client.getMutationCache().getAll().some(m => m.state.isPaused)).toBe(false);
    expect(ui.text()).not.toContain("ANS-QA-offline");
    if (draft !== "empty") {
      expect(ui.text()).toContain("QA-offline");
      await ui.click("chat-restore-stopped");
      expect(ui.draft()).toBe(draft === "text" ? "next draft" : "");
      if (draft === "file") {
        expect(byTestId(ui.container, "remove-ref")?.getAttribute("aria-label")).toContain("new.pdf");
        await ui.click("remove-ref");
      } else await ui.type("");
      await ui.click("chat-restore-stopped");
    }
    expect(ui.draft()).toBe("QA-offline");
    expect(byTestId(ui.container, "remove-ref")?.getAttribute("aria-label")).toContain("original.txt");
    expect(ui.text()).not.toContain("QA-offline");
    expect(store.get("obserp.ai.turn_order") ?? "").toBe("");
    await ui.send(ui.draft());
    const posts = calls.filter(c => /^POST .*\/kb\/ask/.test(c));
    expect(posts).toHaveLength(1);
    expect(posts[0]).toContain('"attachment_ids":["ref"]');
    expect(ui.text()).toContain("ANS-QA-offline");
  });

  it("Stop leaves previous KB history intact and only resumes the next offline question", async () => {
    const ui = await mount("kb");
    await ui.send("QA-first");
    const mark = calls.length;
    await ui.offline();
    await ui.send("QA-stopped");
    await ui.type("QA-next");
    await ui.click("ai-stop");
    expect(store.get("obserp.ai.turn_order")).toBe("k");
    expect(ui.draft()).toBe("QA-next");
    await ui.send(ui.draft());
    await ui.online();
    const posts = calls.slice(mark).filter(c => /^POST .*\/kb\/ask/.test(c));
    expect(posts).toHaveLength(1);
    expect(posts[0]).toContain('"question":"QA-next"');
    expect(store.get("obserp.ai.turn_order")).toBe("kk");
    expect(ui.text()).toContain("ANS-QA-first");
    expect(ui.text()).toContain("ANS-QA-next");
    await ui.click("chat-restore-stopped");
    expect(ui.draft()).toBe("QA-stopped");
    expect(ui.text()).not.toContain("QA-stopped");
    await ui.type("");
  });

  it.each(["close", "new chat", "stop and close"])("drops a queued offline KB question before reconnect after %s", async action => {
    const ui = await mount("kb");
    await ui.offline();
    await ui.send("QA-offline");
    if (action === "stop and close") await ui.click("ai-stop");
    if (action === "new chat") await ui.click("kb-new-chat");
    else await ui.close();
    await ui.online();
    if (action !== "new chat") await ui.render({});
    expect(calls.filter(c => /^POST .*\/kb\/ask/.test(c))).toEqual([]);
    expect(ui.text()).not.toContain("ANS-QA-offline");
    expect(ui.draft()).toBe(action === "stop and close" ? "QA-offline" : "");
    await ui.type("");
  });

  it("clears the old unsaved turn when an offline question resumes into a 503 and is restored automatically", async () => {
    const ui = await mount("kb");
    await ui.offline();
    await ui.send("QA-resumed");
    down503 = true;
    await ui.online();
    expect(byTestId(ui.container, "kb-ai-needs-mac")).toBeTruthy();
    down503 = false;
    await act(async () => { win.dispatchEvent(new Event("online")); });
    await settle();
    expect(ui.draft()).toBe("QA-resumed");
    await ui.send(ui.draft());
    expect(ui.text()).toContain("ANS-QA-resumed");
    expect(byTestId(ui.container, "chat-restore-question")).toBeNull();
    expect(byTestId(ui.container, "chat-save-status")).toBeNull();
  });

  it("offers manual recovery when an offline question resumes into a 503 with another draft", async () => {
    const ui = await mount("kb");
    await ui.offline();
    await ui.send("QA-resumed");
    await ui.type("new draft");
    down503 = true;
    await ui.online();
    expect(byTestId(ui.container, "kb-ai-needs-mac")).toBeTruthy();
    down503 = false;
    await act(async () => { win.dispatchEvent(new Event("online")); });
    await settle();
    expect(ui.text()).toContain("QA-resumed");
    expect(ui.draft()).toBe("new draft");
    expect(byTestId(ui.container, "chat-restore-question")).toBeTruthy();
    await ui.type("");
    await ui.click("chat-restore-question");
    expect(ui.draft()).toBe("QA-resumed");
    expect(ui.text()).not.toContain("QA-resumed");
    await ui.type("");
  });

  it.each(["Stop", "503"])("%s restores the original file with its question without uploading again", async failure => {
    const ui = await mount("erp");
    await ui.pick("original.txt");
    hold = failure === "Stop" ? /ai\/route/ : null;
    down503 = failure === "503";
    await ui.send("QA-original");
    if (failure === "Stop") {
      expect(waiting).toHaveLength(1);
      await ui.click("ai-stop");
      await ui.release();
    } else {
      down503 = false;
      await act(async () => { win.dispatchEvent(new Event("online")); });
      await settle();
    }
    expect(ui.draft()).toBe("QA-original");
    expect(byTestId(ui.container, "remove-ref")?.getAttribute("aria-label")).toContain("original.txt");
    expect(calls.filter(c => c.startsWith("POST /api/v2/storage/files"))).toHaveLength(1);
    await ui.click("kb-new-chat");
  });

  it.each([false, true])("drops the cancelled question on account switch (branch=%s)", async branch => {
    const ui = await mount("erp", {}, "th", staff);
    hold = /ai\/route/;
    await ui.send("QA-cancelled");
    await ui.type("later draft");
    await ui.click("ai-stop");
    await ui.release();
    expect(ui.text()).toContain("QA-cancelled");
    expect(ui.client.getQueryData(chatSnapshotKey())).toMatchObject({ messages: [] });
    await ui.changeSession({ ...staff, user_id: "staff-2", session_id: "s2" }, branch);
    expect(ui.container.textContent).not.toContain("QA-cancelled");
    expect(byTestId(ui.container, "chat-restore-stopped")).toBeNull();
    expect(ui.draft()).toBe("");
  });

  it("does not resurrect a 503 question already restored and cleared before recovery", async () => {
    const ui = await mount("kb");
    down503 = true;
    await ui.send("QA-old");
    await ui.click("chat-restore-question");
    expect(ui.draft()).toBe("QA-old");
    await ui.type("");
    down503 = false;
    await act(async () => { win.dispatchEvent(new Event("online")); });
    await settle();
    expect(ui.draft()).toBe("");
    expect(ui.text()).not.toContain("QA-old");
  });

  it("restores a busy turn with its file only after the newer draft is clear", async () => {
    const ui = await mount("erp", {}, "en");
    route = "erp";
    busyReply = "http";
    await ui.pick("first.pdf");
    await ui.send("QA-busy");
    busyReply = null;
    await ui.type("New draft");
    await ui.click("chat-restore-question");
    expect(ui.draft()).toBe("New draft");
    expect(ui.container.textContent).toContain("Clear the current draft");
    await ui.type("");
    await ui.pick("next.pdf");
    await ui.click("chat-restore-question");
    expect(ui.container.textContent).toContain("next.pdf");
    await ui.click("remove-ref");
    await ui.click("chat-restore-question");
    expect(ui.draft()).toBe("QA-busy");
    expect(ui.container.textContent).toContain("first.pdf");
    expect(ui.container.textContent).not.toContain("Clear the current draft");
    expect(calls.filter(c => c.startsWith("POST /api/v2/ai/chat "))).toHaveLength(1);
    await ui.send(ui.draft());
    expect(calls.filter(c => c.startsWith("POST /api/v2/ai/chat ")).at(-1)).toContain('"attachment_ids":["ref"]');
  });

  it("cancels a recording before transcription without touching the typed draft", async () => {
    const ui = await mount("kb");
    await ui.type("keep me");
    await ui.click("composer-mic");
    await ui.click("composer-cancel-voice");
    expect(ui.micPressed()).toBe("false");
    expect(tracks.every(t => t.stopped)).toBe(true);
    expect(calls.some(c => /voice\/transcribe|kb\/ask/.test(c))).toBe(false);
    expect(ui.draft()).toBe("keep me");
    await ui.type("");
  });

  it.each(["kb", "erp"] as const)("keeps a stopped %s voice turn out of the draft, including during routing", async user => {
    const ui = await mount(user);
    await ui.type("keep me");
    hold = user === "erp" ? /ai\/route/ : /kb\/ask/;
    await ui.click("composer-mic");
    await ui.click("composer-mic");
    expect(ui.text()).toContain("QA-voice");
    await ui.click("ai-stop");
    expect(ui.draft()).toBe("keep me");
    await ui.type("");
  });

  it.each(["cancel", "offline"])("drops a voice clip during transcription on %s without replay", async action => {
    const ui = await mount("kb");
    hold = /voice\/transcribe/;
    await ui.click("composer-mic");
    await ui.click("composer-mic");
    await ui.type("typed while transcribing");
    if (action === "cancel") await ui.click("cancel-transcription");
    else {
      await ui.offline();
      await ui.online();
    }
    await ui.release();
    expect(calls.some(c => /kb\/ask/.test(c))).toBe(false);
    expect(ui.draft()).toBe("typed while transcribing");
    await ui.type("");
  });

  it("routes speech once to ERP without changing the utterance or submitting a transaction", async () => {
    const ui = await mount("erp");
    route = "erp";
    await ui.click("composer-mic");
    await ui.click("composer-mic");
    const posts = calls.filter(c => c.startsWith("POST /api/v2/ai/chat "));
    expect(posts).toHaveLength(1);
    expect(JSON.parse(posts[0].slice("POST /api/v2/ai/chat ".length))).toMatchObject({ message: "QA-voice", voice_input: true });
    expect(calls.some(c => /kb\/ask|approvals|ess\/requests/.test(c) && c.startsWith("POST"))).toBe(false);
    expect(ui.draft()).toBe("");
    expect(ui.text()).toContain("ANS-QA-voice");
  });

  it.each(["erp", "kb"] as const)("replays typed %s history without repeating a memory or tool action", async source => {
    const ui = await mount("erp");
    route = source;
    const text = "จำไว้ว่าชอบรายงานสั้น";
    await ui.send(text);
    if (source === "kb") kbChats.get("conv-A")![1].refused = true;
    await ui.reload();
    await ui.type("still typing");
    await ui.pick("unsent.pdf");
    await ui.click(source === "kb" ? "kb-try-erp" : "chat-regenerate");
    const last = () => JSON.parse(calls.filter(c => c.startsWith("POST /api/v2/ai/chat ")).at(-1)!.slice("POST /api/v2/ai/chat ".length));
    expect(last()).toMatchObject({ message: text, use_memory: false, replay: true });
    expect(last().voice_input).toBeUndefined();
    expect(last().attachment_ids).toBeUndefined();
    expect(last().ocr_context_id).toBeUndefined();
    expect(ui.draft()).toBe("still typing");
    expect(ui.container.textContent).toContain("unsent.pdf");
    await ui.click("remove-ref");
    route = "erp";
    await ui.send(text);
    expect(last()).toMatchObject({ message: text, use_memory: true, use_tools: true });
    expect(last().replay).toBeUndefined();
    expect(last().voice_input).toBeUndefined();
  });

  it.each(["stop", "offline", "unavailable"])("preserves the new draft and file on KB regeneration followed by %s", async failure => {
    const ui = await mount("erp");
    await ui.send("QA-previous");
    await ui.type("new draft");
    await ui.pick("new.pdf");
    if (failure === "offline") await ui.offline();
    if (failure === "stop") hold = /kb\/ask/;
    if (failure === "unavailable") down503 = true;
    const mark = calls.length;
    await ui.click("chat-regenerate");
    if (failure === "stop") await ui.click("ai-stop");
    if (failure === "offline") {
      await ui.online();
      expect(calls.slice(mark).filter(c => /^(POST|PATCH) /.test(c))).toEqual([]);
    }
    if (failure === "unavailable") {
      down503 = false;
      await act(async () => { win.dispatchEvent(new Event("online")); });
      await settle();
    }
    expect(ui.draft()).toBe("new draft");
    expect(ui.container.textContent).toContain("new.pdf");
  });

  it.each(["erp", "kb"] as const)("keeps voice history on %s regeneration and allows a separate typed confirmation", async source => {
    const ui = await mount("erp");
    route = source;
    transcript = "จำไว้ว่าชอบรายงานสั้น";
    await ui.click("composer-mic");
    await ui.click("composer-mic");
    expect([...store.keys()].some(key => key.startsWith("obserp:pending-chat:"))).toBe(false);
    await ui.reload();
    const user = byTestId(ui.container, source + "-msg-user")!;
    expect(user.textContent).toContain(transcript);
    expect(byTestId(user.parentNode!, "msg-actions-trigger")).toBeNull();
    await ui.type("another draft");
    await ui.offline();
    const mark = calls.length;
    await ui.click("chat-regenerate");
    await ui.online();
    expect(calls.slice(mark).filter(c => /^(POST|PATCH) /.test(c))).toEqual([]);
    await ui.click("chat-regenerate");
    const posts = () => calls.filter(c => /^POST \/api\/v2\/ai\/(chat |kb\/ask)/.test(c));
    expect(posts()).toHaveLength(2);
    expect(posts().every(p => p.includes('"voice_input":true') && p.includes(transcript))).toBe(true);
    expect(ui.draft()).toBe("another draft");
    await ui.send(transcript);
    expect(posts().at(-1)).not.toContain('"voice_input":true');
    await ui.reload();
    await ui.click("msg-actions-trigger");
    await ui.click("chat-edit");
    expect(ui.draft()).toBe(transcript);
  });

  it.each([true, undefined])("keeps voice history restricted on KB to ERP retry (voice=%s)", async voice => {
    const ui = await mount("erp");
    transcript = "จำไว้ว่าชอบรายงานสั้น";
    await ui.click("composer-mic");
    await ui.click("composer-mic");
    const thread = kbChats.get("conv-A")!;
    thread[0].voice = voice;
    thread[1].refused = true;
    await ui.reload();
    expect(byTestId(byTestId(ui.container, "kb-msg-user")!.parentNode!, "msg-actions-trigger")).toBeNull();
    await ui.type("keep this");
    await ui.offline();
    await ui.click("kb-try-erp");
    await ui.online();
    expect(calls.some(c => c.startsWith("POST /api/v2/ai/chat "))).toBe(false);
    await ui.click("kb-try-erp");
    const posts = calls.filter(c => c.startsWith("POST /api/v2/ai/chat "));
    expect(posts).toHaveLength(1);
    expect(JSON.parse(posts[0].slice("POST /api/v2/ai/chat ".length))).toMatchObject({ message: transcript, voice_input: true });
    expect(ui.draft()).toBe("keep this");
  });

  it("replays old ERP voice history with unknown origin without making it editable", async () => {
    const ui = await mount("erp");
    route = "erp";
    await ui.send("จำไว้ว่าชอบรายงานสั้น");
    delete erpChats.get("erp-A")![0].voice;
    await ui.reload();
    const question = byTestId(ui.container, "erp-msg-user")!;
    expect(byTestId(question.parentNode!, "msg-actions-trigger")).toBeNull();
    await ui.type("still typing");
    await ui.click("chat-regenerate");
    expect(calls.filter(c => c.startsWith("POST /api/v2/ai/chat ")).at(-1)).toContain('"voice_input":true');
    expect(ui.draft()).toBe("still typing");
  });

  it.each(["offline", "new chat"])("keeps voice history restrictions on %s during a KB rewind", async action => {
    const ui = await mount("kb");
    await ui.click("composer-mic");
    await ui.click("composer-mic");
    await ui.reload();
    hold = /^PATCH /;
    await ui.click("chat-regenerate");
    expect(waiting).toHaveLength(1);
    if (action === "offline") await ui.offline();
    else await ui.click("kb-new-chat");
    await ui.type("keep this draft");
    await ui.release();
    await ui.online();
    expect(calls.filter(c => /^POST .*kb\/ask/.test(c))).toHaveLength(1);
    expect(ui.draft()).toBe("keep this draft");
  });

  it("keeps unmarked pending voice history out of the draft", async () => {
    const ui = await mount("erp");
    store.set("obserp:pending-chat:default:new", JSON.stringify({ scope: "", source: "erp", turn: "u", question: "unknown", answer: "", previous: 0, failed: true }));
    await ui.reload();
    expect(ui.text()).toContain("unknown");
    expect(byTestId(ui.container, "chat-restore-question")).toBeNull();
    expect(byTestId(ui.container, "msg-actions-trigger")).toBeNull();
    expect(ui.draft()).toBe("");
  });

  it("carries an unsent draft when a spoken KB question gives an existing ERP thread its KB id", async () => {
    const ui = await mount("erp");
    route = "erp";
    await ui.send("QA1");
    route = "kb";
    await ui.type("still editing");
    await ui.click("composer-mic");
    await ui.click("composer-mic");
    expect(ui.text()).toContain("ANS-QA-voice");
    expect(ui.draft()).toBe("still editing");
    await ui.reopen();
    expect(ui.draft()).toBe("still editing");
    await ui.type("");
  });

  it("a busy voice response leaves typing available without a system alert", async () => {
    const ui = await mount("kb");
    busyReply = "http";
    await ui.click("composer-mic");
    await ui.click("composer-mic");
    expect(byTestId(ui.container, "kb-voice-error")?.getAttribute("role")).toBe("status");
    expect(ui.container.textContent).not.toContain("private details");
    await ui.type("QA-typed");
    expect(ui.draft()).toBe("QA-typed");
  });

  it("a voice clip sent while the AI queue is full shows the busy line while it waits", async () => {
    const ui = await mount("kb");
    queueNow = { place: 0, seated: false, full: true };
    hold = /voice\/transcribe/;
    await ui.click("composer-mic");
    await ui.click("composer-mic");
    expect(ui.text()).toContain("AI กำลังทำงานอื่นอยู่");
    expect(ui.text()).not.toContain("ลองใหม่");
    queueNow = { place: 0, seated: true, full: true };
    await ui.release();
    expect(ui.text()).not.toContain("AI กำลังทำงานอื่นอยู่");
  });

  it("a turn that stages a proposal shows only the server's confirm line", async () => {
    const ui = await mount("erp");
    route = "erp";
    await ui.send("QA-stage");
    expect(ui.text()).toContain("CONFIRM-line");
    expect(ui.text()).not.toContain("PREMATURE");
  });

  // Item 271 r1: the one confirm of a bulk forget list exists only while the list is the thread's latest word.
  it("a KB question after a bulk forget list removes its button", async () => {
    const ui = await mount("erp");
    route = "erp";
    await ui.send("QA-forget");
    expect(byTestId(ui.container, "erp-forget-yes")).toBeTruthy();
    route = "kb";
    await ui.send("QA-kb");
    expect(ui.text()).toContain("ANS-QA-kb");
    expect(byTestId(ui.container, "erp-forget-yes")).toBeFalsy();
  });

  // Item 271 r2, class G: the button arms only beside the whole list it deletes, quoted from the event it redeems; a
  // list the client did not get whole, or a stream that ended without done, is voided on the server. A later
  // finding is one more row.
  it.each([
    { msg: "QA-forget", armed: true, voided: false },
    { msg: "QA-forget-garbled", armed: true, voided: false }, // a skipped line costs no quote: the card quotes the event
    { msg: "QA-forget-cut", armed: false, voided: true },
    { msg: "QA-forget-error", armed: false, voided: true },
    { msg: "QA-forget-empty", armed: false, voided: true },
    { msg: "QA-forget-nocontent", armed: false, voided: true },
    { msg: "QA-forget-badline", armed: false, voided: false }, // no token reached the client, so there is none to void
  ])("$msg: the button arms $armed, the list is voided $voided", async ({ msg, armed, voided }) => {
    const ui = await mount("erp");
    route = "erp";
    await ui.send(msg);
    const list = byTestId(ui.container, "erp-forget-list");
    if (armed) {
      expect(byTestId(ui.container, "erp-forget-yes")?.textContent).toContain("2");
      expect(list?.textContent).toContain("ประชุม (team_red) ทุกจันทร์");
      expect(list?.textContent).toContain("ประชุม (team_blue) ทุกจันทร์");
    } else {
      expect(byTestId(ui.container, "erp-forget-yes")).toBeFalsy();
      expect(list).toBeFalsy();
    }
    const sent = calls.filter((c) => c.startsWith("POST /api/v2/ai/memories/forget "));
    expect(sent).toHaveLength(voided ? 1 : 0);
    if (voided) expect(JSON.parse(sent[0].slice("POST /api/v2/ai/memories/forget ".length))).toMatchObject({ token: "tok-1", confirm: false });
  });

  // Item 330: on native iOS shell, keep mic visible even if permissions.query reports denied, invoke native
  // requestMediaPermissions before getUserMedia, and keep mic visible for retries on denial/failure.
  it("keeps mic visible on native iOS, requests native permission before getUserMedia, and allows retry after denial", async () => {
    const order: string[] = [];
    let nextNativeStatus: "denied" | "authorized" = "denied";
    const origGetUserMedia = navigator.mediaDevices.getUserMedia;
    const origPermissions = navigator.permissions;
    const postMessage = vi.fn((msg: Record<string, unknown>) => {
      order.push(`native:${String(msg.action)}:${JSON.stringify(msg.types)}:${String(msg.openSettingsIfDenied)}`);
      const reply = win.__obserpNativeReply as ((id: string, payload: unknown) => void) | undefined;
      queueMicrotask(() => reply?.(String(msg.id), { ok: true, microphone: nextNativeStatus, camera: "not_determined" }));
    });
    win.webkit = { messageHandlers: { obserpNative: { postMessage } } };
    Object.defineProperty(navigator, "permissions", {
      configurable: true,
      writable: true,
      value: { query: vi.fn().mockResolvedValue({ state: "denied" }) },
    });
    navigator.mediaDevices.getUserMedia = vi.fn(async (constraints) => {
      order.push("getUserMedia");
      return origGetUserMedia(constraints);
    });

    try {
      const ui = await mount("kb");
      // Mic button remains visible on native iOS even though permissions.query says denied.
      expect(byTestId(ui.container, "composer-mic")).toBeTruthy();

      // First tap: native bridge returns denied -> getUserMedia skipped, mic stays visible for retry.
      await ui.click("composer-mic");
      expect(order).toEqual(['native:requestMediaPermissions:["microphone"]:true']);
      expect(byTestId(ui.container, "composer-mic")).toBeTruthy();
      expect(ui.container.textContent).toContain("เปิดไมโครโฟนไม่ได้");

      // Second tap after user grants in Settings: native bridge returns authorized -> getUserMedia runs and records.
      nextNativeStatus = "authorized";
      await ui.click("composer-mic");
      expect(order).toEqual([
        'native:requestMediaPermissions:["microphone"]:true',
        'native:requestMediaPermissions:["microphone"]:true',
        "getUserMedia",
      ]);
      expect(FakeRecorder.last?.state).toBe("recording");
      await ui.stopRecorder();

      // If getUserMedia rejects on native iOS, mic button still stays visible rather than hiding permanently.
      navigator.mediaDevices.getUserMedia = vi.fn().mockRejectedValue(new Error("NotAllowedError"));
      await ui.click("composer-mic");
      expect(byTestId(ui.container, "composer-mic")).toBeTruthy();
      expect(ui.container.textContent).toContain("เปิดไมโครโฟนไม่ได้");
    } finally {
      delete win.webkit;
      delete win.__obserpNativeReply;
      navigator.mediaDevices.getUserMedia = origGetUserMedia;
      Object.defineProperty(navigator, "permissions", { configurable: true, writable: true, value: origPermissions });
    }
  });
});
