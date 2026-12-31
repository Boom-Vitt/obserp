import { QueryClient } from "@tanstack/react-query";
import { act, useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import AiChat from "../components/ai/AiChat";
import { UNAUTHORIZED_EVENT } from "../lib/api";
import { pickVoiceMime, preferAppleMp4Voice } from "../lib/kbAssistant";
import { mountBotUi } from "./botChatFixture";
import { byTestId, fire, settle, type FakeElement, type FakeNode } from "./fakeDom";
import { json } from "./mountAiPage";

vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: unknown }) => <a>{children as never}</a>,
  useNavigate: () => async () => {},
  useSearch: () => ({}),
}));

// G19-W2: a chat keeps its words through a page switch, the app cache outlives a query client, and iOS voice works.

const KB_KEY = "obserp.kb.conversation_id";
const ERP_KEY = "obserp.ai.erp_conversation_id";

// A request whose gate is held waits for release(name).
const held = new Set<string>();
const waiting = new Map<string, Array<() => void>>();
const gate = (name: string) =>
  held.has(name) ? new Promise<void>((r) => waiting.set(name, [...(waiting.get(name) ?? []), r])) : Promise.resolve();
const release = async (name: string) => {
  held.delete(name);
  await act(async () => waiting.get(name)?.splice(0).forEach((r) => r()));
  await settle();
};
afterEach(() => {
  held.clear();
  waiting.clear();
});

// The chat sits in a page that can be left and re-entered while the app (its query client) stays.
let setShown: (v: boolean) => void = () => {};
function Page() {
  const [shown, set] = useState(true);
  setShown = set;
  return shown ? <AiChat /> : null;
}
const leave = () => act(async () => setShown(false));
// No settle: what shows on return must come from memory, not the network.
const enter = () => act(async () => setShown(true));

const ndjson = (events: unknown[]) => new Response(events.map((e) => `${JSON.stringify(e)}\n`).join(""));
const value = (el: FakeElement) =>
  (el as unknown as Record<string, { value?: string }>)[Object.keys(el).find((k) => k.startsWith("__reactProps$"))!].value;

async function mount(
  api: (url: string, method: string, body: string) => Response | Promise<Response | undefined> | undefined,
  setup?: () => void,
) {
  const ui = await mountBotUi(
    <Page />,
    (url, init) => {
      const method = (init.method ?? "GET").toUpperCase();
      const body = typeof init.body === "string" ? init.body : "";
      const fallback = () => json(url.includes("kb/") ? [] : { items: [] });
      return (async () => (await api(url, method, body)) ?? fallback())() as unknown as Response;
    },
    setup,
  );
  const submit = async () => {
    let n: FakeNode | null = ui.get("kb-input");
    while (n && n.nodeName !== "FORM") n = n.parentNode;
    await fire(n as FakeElement, "onSubmit", { preventDefault() {} });
  };
  const text = () => ui.find("kb-messages")?.textContent ?? "";
  return { ...ui, submit, text };
}

describe("chats survive leaving the page", () => {
  it("a new KB chat left during routing and again during the answer shows its words on return", async () => {
    held.add("route").add("ask");
    const ui = await mount(async (url, method) => {
      if (url.endsWith("/route")) return gate("route").then(() => json({ route: "kb" }));
      if (url.includes("kb/ask") && method === "POST")
        return gate("ask").then(() => json({ answer: "ANS-NEW", message_id: "m1", conversation_id: "kb-new", saved: true, citations: [] }));
      if (url.includes("kb/conversations/")) return gate("thread").then(() => json({ items: [] }));
    });
    await ui.change("kb-input", "QNEW");
    await ui.submit();
    expect(ui.text()).toContain("QNEW");

    await leave();
    await enter();
    expect(ui.text()).toContain("QNEW");

    await leave();
    await release("route");
    held.add("thread");
    await release("ask");
    expect(localStorage.getItem(KB_KEY)).toBe("kb-new");
    await enter();
    expect(ui.text()).toContain("QNEW");
    expect(ui.text()).toContain("ANS-NEW");
  });

  it("an existing KB chat whose answer finishes while the page is away shows the whole reply on return", async () => {
    let thread = [
      { role: "user", content: "Q1", message_id: "m1-q" },
      { role: "assistant", content: "A1", message_id: "m1" },
    ];
    held.add("ask");
    const ui = await mount(
      async (url, method) => {
        if (url.endsWith("/route")) return json({ route: "kb" });
        if (url.includes("kb/ask") && method === "POST")
          return gate("ask").then(() => {
            thread = [...thread, { role: "user", content: "Q2", message_id: "m2-q" }, { role: "assistant", content: "A2-FULL", message_id: "m2" }];
            return json({ answer: "A2-FULL", message_id: "m2", conversation_id: "kb-old", saved: true, citations: [] });
          });
        if (url.endsWith("kb/conversations/kb-old")) return gate("thread").then(() => json({ items: thread }));
      },
      () => localStorage.setItem(KB_KEY, "kb-old"),
    );
    expect(ui.text()).toContain("A1");
    await ui.change("kb-input", "Q2");
    await ui.submit();
    await leave();
    await release("ask");
    held.add("thread");
    await enter();
    expect(ui.text()).toContain("A1");
    expect(ui.text()).toContain("Q2");
    expect(ui.text()).toContain("A2-FULL");
  });

  it("a new chat auto-routed to ERP while the page is away comes back as that ERP chat", async () => {
    held.add("route");
    const ui = await mount(async (url, method) => {
      if (url.endsWith("/route")) return gate("route").then(() => json({ route: "erp" }));
      if (url === "/api/v2/ai/conversations" && method === "POST") return json({ item: { id: "erp-x", title: "", messages: [] } });
      if (url === "/api/v2/ai/chat" && method === "POST")
        return ndjson([{ type: "token", delta: "ERP-ANS" }, { type: "done", conversation_id: "erp-x", saved: true }]);
      if (url.startsWith("/api/v2/ai/conversations?id=")) return gate("thread").then(() => json({ item: { id: "erp-x", title: "", messages: [] } }));
    });
    await ui.change("kb-input", "QERP");
    await ui.submit();
    await leave();
    held.add("thread");
    await release("route");
    expect(localStorage.getItem(ERP_KEY)).toBe("erp-x");
    expect(localStorage.getItem(KB_KEY)).toBeNull();
    await enter();
    expect(ui.text()).toContain("QERP");
    expect(ui.text()).toContain("ERP-ANS");
  });

  it("a detached run never takes over the new chat the user opened", async () => {
    held.add("ask");
    const ui = await mount(async (url, method) => {
      if (url.endsWith("/route")) return json({ route: "kb" });
      if (url.includes("kb/ask") && method === "POST")
        return gate("ask").then(() => json({ answer: "OLD-ANS", message_id: "m1", conversation_id: "kb-a", saved: true, citations: [] }));
    });
    await ui.change("kb-input", "QA");
    await ui.submit();
    await ui.click("kb-new-chat");
    await settle();
    await release("ask");
    expect(localStorage.getItem(KB_KEY)).toBeNull();
    expect(ui.text()).not.toContain("OLD-ANS");
    await leave();
    await enter();
    expect(ui.text()).not.toContain("QA");
  });

  it("keeps the composer draft through a page switch and clears it on send and on New Chat", async () => {
    const ui = await mount(async (url, method) => {
      if (url.endsWith("/route")) return json({ route: "kb" });
      if (url.includes("kb/ask") && method === "POST")
        return json({ answer: "ok", message_id: "m1", conversation_id: "kb-d", saved: true, citations: [] });
    });
    await ui.change("kb-input", "ร่างคำถาม");
    await leave();
    await enter();
    expect(value(ui.get("kb-input"))).toBe("ร่างคำถาม");
    await ui.submit();
    await settle();
    expect(value(ui.get("kb-input"))).toBe("");
    await leave();
    await enter();
    expect(value(ui.get("kb-input"))).toBe("");

    await ui.change("kb-input", "อีกร่าง");
    await ui.click("kb-new-chat");
    await settle();
    expect(value(ui.get("kb-input"))).toBe("");
    await leave();
    await enter();
    expect(value(ui.get("kb-input"))).toBe("");
  });

  it("a greeting answers without asking the router", async () => {
    const ui = await mount(async (url, method) => {
      if (url.includes("kb/ask") && method === "POST")
        return json({ answer: "hi there", message_id: "m1", conversation_id: "kb-g", saved: true, citations: [] });
    });
    for (const q of ["ทดสอบ", "hello"]) {
      await ui.click("kb-new-chat");
      await ui.change("kb-input", q);
      await ui.submit();
      await settle();
    }
    expect(ui.fetcher.mock.calls.some(([url]) => String(url).endsWith("/route"))).toBe(false);
  });
});

// --- iOS voice
function microphone() {
  Object.assign(navigator, { mediaDevices: { getUserMedia: async () => ({ getTracks: () => [{ stop() {} }] }) } });
  vi.stubGlobal(
    "MediaRecorder",
    class {
      static isTypeSupported() {
        return true;
      }
      state = "inactive";
      mimeType: string;
      stream: { getTracks(): Array<{ stop(): void }> };
      onstop: (() => void) | null = null;
      ondataavailable = (_e: { data: Blob }) => {};
      constructor(stream: { getTracks(): Array<{ stop(): void }> }, opts: { mimeType: string }) {
        this.stream = stream;
        this.mimeType = opts.mimeType;
      }
      start() {
        this.state = "recording";
        this.ondataavailable({ data: new Blob(["a".repeat(4096)]) });
      }
      stop() {
        this.state = "inactive";
        this.onstop?.();
      }
    },
  );
}

describe("voice", () => {
  it.each([404, 503])("keeps the draft and allows a manual mic retry after HTTP %i", async status => {
    let calls = 0;
    const ui = await mount(async url => {
      if (url.includes("voice/transcribe")) return ++calls === 1 ? json({ error: "asr_unavailable" }, status) : json({ text: "สวัสดี" });
    }, microphone);
    let now = 100;
    vi.spyOn(performance, "now").mockImplementation(() => now);
    await ui.change("kb-input", "draft");
    const speak = async () => {
      await ui.click("composer-mic");
      now += 1500;
      await ui.click("composer-mic");
      await settle();
    };
    await speak();
    expect(value(ui.get("kb-input"))).toBe("draft");
    expect(ui.get("composer-mic").hasAttribute("disabled")).toBe(false);
    await speak();
    expect(value(ui.get("kb-input"))).toBe("draft");
    expect(ui.text()).toContain("สวัสดี");
    expect(calls).toBe(2);
  });

  it("releases the stream and permits retry if the recorder fails to start", async () => {
    const stop = vi.fn();
    const ui = await mount(() => undefined, () => {
      microphone();
      Object.assign(navigator.mediaDevices, { getUserMedia: async () => ({ getTracks: () => [{ stop }] }) });
      vi.spyOn(MediaRecorder.prototype, "start").mockImplementationOnce(() => { throw new Error("failed"); });
    });
    await ui.click("composer-mic");
    expect(stop).toHaveBeenCalledOnce();
    expect(ui.get("kb-voice-note").textContent).toBeTruthy();
    await ui.click("composer-mic");
    expect(ui.get("composer-mic").getAttribute("aria-pressed")).toBe("true");
  });

  it.each(["NotAllowedError", "NotFoundError"])("keeps mic retry available after %s", async name => {
    const ui = await mount(() => undefined, () => {
      microphone();
      navigator.mediaDevices.getUserMedia = async () => { throw new DOMException("", name); };
    });
    await ui.change("kb-input", "draft");
    await ui.click("composer-mic");
    expect(value(ui.get("kb-input"))).toBe("draft");
    expect(ui.get("kb-voice-note").textContent).toBeTruthy();
    expect(ui.get("composer-mic").hasAttribute("disabled")).toBe(false);
  });

  it("picks MP4 first for Apple WebKit and keeps the default order otherwise", () => {
    expect(pickVoiceMime(() => true, true)).toBe("audio/mp4");
    expect(pickVoiceMime((t) => t.startsWith("audio/webm"), true)).toBe("audio/webm;codecs=opus");
    expect(pickVoiceMime(() => true)).toBe("audio/webm;codecs=opus");
    const safari = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1";
    const chrome = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36";
    vi.stubGlobal("navigator", { userAgent: safari });
    expect(preferAppleMp4Voice()).toBe(true);
    vi.stubGlobal("navigator", { userAgent: chrome });
    expect(preferAppleMp4Voice()).toBe(false);
    vi.unstubAllGlobals();
  });

  it("shows the timer and discards a late transcript after the page is left", async () => {
    held.add("transcribe");
    const ui = await mount(async (url) => {
      if (url.includes("voice/transcribe")) return gate("transcribe").then(() => json({ text: "พูดไว้", model: "whisper-th" }));
    }, microphone);
    let now = 100;
    vi.spyOn(performance, "now").mockImplementation(() => now);
    await ui.change("kb-input", "typed text");
    await ui.click("composer-mic");
    expect(ui.get("composer-rec-timer").textContent).toContain("00:00");
    now += 1500;
    await ui.click("composer-mic");
    await leave();
    await release("transcribe");
    await enter();
    expect(value(ui.get("kb-input"))).toBe("typed text");
    expect(ui.fetcher.mock.calls.some(([, init]) => String(init?.body).includes("พูดไว้"))).toBe(false);
  });

  it("sends dictation without leaving the speech model name above the composer", async () => {
    const ui = await mount(async (url) => {
      if (url.includes("voice/transcribe")) return json({ transcript: "สวัสดี", model: "nectec/Pathumma-stt-th-fastconformer-rnnt-large" });
    }, microphone);
    let now = 100;
    vi.spyOn(performance, "now").mockImplementation(() => now);
    await ui.click("composer-mic");
    now += 1500;
    await ui.click("composer-mic");
    await settle();
    expect(value(ui.get("kb-input"))).toBe("");
    expect(ui.text()).toContain("สวัสดี");
    expect(byTestId(ui.container, "composer-voice-model")?.textContent).toBeUndefined();
    expect(ui.text()).not.toContain("Pathumma");
  });

  it("live voice resumes one AudioContext on each tap and plays the reply through it", async () => {
    const resumed = vi.fn();
    const started = vi.fn();
    const made = vi.fn();
    const htmlAudio = vi.fn();
    class FakeContext {
      state = "suspended";
      destination = {};
      constructor() {
        made();
      }
      resume() {
        resumed();
        this.state = "running";
        return Promise.resolve();
      }
      decodeAudioData = vi.fn(async () => ({ duration: 1 }));
      createBufferSource() {
        const source = {
          buffer: null as unknown,
          onended: null as null | (() => void),
          connect() {},
          disconnect() {},
          start: () => {
            started();
            setTimeout(() => source.onended?.(), 0);
          },
          stop() {},
        };
        return source;
      }
      createAnalyser() {
        return { fftSize: 0, frequencyBinCount: 4, getByteFrequencyData() {}, connect() {}, disconnect() {} };
      }
      createMediaStreamSource() {
        return { connect() {}, disconnect() {} };
      }
      close() {
        return Promise.resolve();
      }
    }
    const ui = await mount(
      async (url) => {
        if (url.endsWith("?mode=dictate")) return json({ transcript: "first" });
        if (url.endsWith("/route")) return json({ route: "kb" });
        if (url.includes("kb/ask")) return json({ answer: "reply", message_id: "answer", conversation_id: "thread", saved: true, citations: [] });
        if (url.endsWith("/voice/speak")) return new Response("wav", { headers: { "Content-Type": "audio/wav" } });
      },
      () => {
        microphone();
        vi.stubGlobal("AudioContext", FakeContext);
        Object.assign(window, { AudioContext: FakeContext });
        vi.stubGlobal(
          "Audio",
          class {
            constructor() {
              htmlAudio();
            }
            async play() {}
            pause() {}
          },
        );
      },
    );
    await ui.click("composer-live-voice");
    await vi.waitFor(() => expect(ui.find("live-record")).toBeTruthy());
    let now = Date.now();
    vi.spyOn(Date, "now").mockImplementation(() => now);
    expect(ui.get("live-record").getAttribute("aria-pressed")).toBe("true");
    expect(resumed).toHaveBeenCalledTimes(1);
    now += 900;
    await ui.click("live-record");
    expect(resumed).toHaveBeenCalledTimes(2);
    await settle();
    await vi.waitFor(() => expect(started).toHaveBeenCalledOnce());
    expect(made).toHaveBeenCalledOnce();
    expect(htmlAudio).not.toHaveBeenCalled();
  });
});

// --- app cache
describe("appCache", () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.resetModules();
  });

  // A small IndexedDB: enough of open, put, delete, clear and getAll to survive a module reload.
  function fakeIndexedDb() {
    const rows = new Map<string, unknown>();
    const later = <T,>(req: { result?: T; onsuccess?: (() => void) | null }, result: T) => {
      setTimeout(() => {
        req.result = result;
        req.onsuccess?.();
      }, 0);
      return req;
    };
    const store = () => ({
      put: (v: { id: string }) => later({}, void rows.set(v.id, structuredClone(v))),
      delete: (k: string) => later({}, void rows.delete(k)),
      clear: () => later({}, void rows.clear()),
      getAll: () => later({}, [...rows.values()].map((v) => structuredClone(v))),
    });
    const db = {
      objectStoreNames: { contains: () => true },
      createObjectStore: () => store(),
      transaction: () => {
        const tx = { objectStore: store, oncomplete: null as null | (() => void), onerror: null };
        setTimeout(() => tx.oncomplete?.(), 5);
        return tx;
      },
      close() {},
    };
    return {
      rows,
      api: {
        open: () => {
          const req = { result: db, onsuccess: null as null | (() => void), onupgradeneeded: null as null | (() => void), onerror: null };
          setTimeout(() => {
            req.onupgradeneeded?.();
            req.onsuccess?.();
          }, 0);
          return req;
        },
      },
    };
  }

  async function load(idb?: ReturnType<typeof fakeIndexedDb>) {
    vi.stubGlobal("window", new EventTarget());
    if (idb) vi.stubGlobal("indexedDB", idb.api);
    return import("../lib/appCache");
  }
  const SNAP = ["ai-chat", "snapshot", "default"];
  const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

  it("carries allowed keys to a new query client, skips the rest, and stays inside its scope", async () => {
    const cache = await load();
    await cache.setAppCacheScope('["org-1","user-1","main"]');
    const first = new QueryClient();
    cache.persistAppCache(first);
    first.setQueryData(SNAP, { kb: "kb-1", erp: null, order: "k", messages: [{ role: "user", content: "สวัสดี" }] });
    first.setQueryData(["ai", "bots"], { items: [{ id: "b1", api_token: "secret" }] });
    first.setQueryData(["private", "thing"], { a: 1 });
    await wait(400);

    const second = new QueryClient();
    cache.persistAppCache(second);
    expect(second.getQueryData(SNAP)).toEqual({ kb: "kb-1", erp: null, order: "k", messages: [{ role: "user", content: "สวัสดี" }] });
    expect(second.getQueryData(["ai", "bots"])).toBeUndefined();
    expect(second.getQueryData(["private", "thing"])).toBeUndefined();

    await cache.setAppCacheScope('["org-2","user-9","main"]');
    const other = new QueryClient();
    cache.persistAppCache(other);
    expect(other.getQueryData(SNAP)).toBeUndefined();
    await cache.setAppCacheScope('["org-1","user-1","main"]');
    const back = new QueryClient();
    cache.persistAppCache(back);
    expect(back.getQueryData(SNAP)).toBeUndefined();
  });

  it("removes file history from older IndexedDB rows and never persists it again", async () => {
    const idb = fakeIndexedDb();
    const key = ["ai-chat", "thread", "kb", "id", "default"];
    const messages = [{ attachments: [{ id: "file" }] }, { content: "private reply" }];
    idb.rows.set("legacy", { id: "legacy", scope: "s", key, json: JSON.stringify(messages), at: Date.now() });
    const cache = await load(idb);
    await cache.setAppCacheScope("s");
    const client = new QueryClient();
    cache.persistAppCache(client);
    expect(client.getQueryData(key)).toBeUndefined();
    client.setQueryData(SNAP, { messages: [{ ocr_context_id: "scan" }] });
    client.setQueryData(key, messages);
    client.setQueryData(["ai-chat", "history-list", true], [{ title: "private title", erpMessages: messages }]);
    await wait(400);
    expect(idb.rows.size).toBe(0);
  });

  it("wipes memory and IndexedDB on 401 and on clearAppCache", async () => {
    const idb = fakeIndexedDb();
    let cache = await load(idb);
    await cache.setAppCacheScope("s1");
    const a = new QueryClient();
    cache.persistAppCache(a);
    a.setQueryData(SNAP, { kb: "k", erp: null, order: "k", messages: [] });
    await wait(400);
    expect(idb.rows.size).toBe(1);

    // A reload: a fresh module reads the entry back from IndexedDB.
    vi.resetModules();
    cache = await load(idb);
    await cache.setAppCacheScope("s1");
    const b = new QueryClient();
    cache.persistAppCache(b);
    expect(b.getQueryData(SNAP)).toEqual({ kb: "k", erp: null, order: "k", messages: [] });

    window.dispatchEvent(new Event(UNAUTHORIZED_EVENT));
    await wait(20);
    expect(idb.rows.size).toBe(0);
    const c = new QueryClient();
    cache.persistAppCache(c);
    expect(c.getQueryData(SNAP)).toBeUndefined();

    c.setQueryData(SNAP, { kb: "z", erp: null, order: "k", messages: [] });
    await wait(400);
    expect(idb.rows.size).toBe(1);
    cache.clearAppCache();
    await wait(20);
    expect(idb.rows.size).toBe(0);
  });
});
