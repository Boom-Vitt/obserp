import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { CrmPage } from "../routes/commercial";
import { byTestId, FakeDocument, FakeElement, type FakeNode, fire, settle } from "./fakeDom";

vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
  useRouter: () => null,
}));

const base = "/api/v2/commercial/";
const inbox = base + "inbox/";
const a = { id: "a", title: "Alpha", platform: "line", identity_id: "line-a", status: "open", unread: true, last_message: "Winter" };
const b = { ...a, id: "b", title: "Beta", identity_id: "line-b", status: "pending", last_message: "Summer" };
const detail = (thread: typeof a) => ({
  thread,
  identities: [{ id: thread.identity_id, platform: thread.platform, user_id: "contact-" + thread.id }],
  messages: [{ id: "msg", body: "History " + thread.title, happened_at: "2026-12-01", direction: "in" }], notes: [],
});
const denied = () => Response.json({ message: "private-error" }, { status: 403 });
const unavailable = () => Response.json({ message: "private-error" }, { status: 500 });
function deferred() {
  let resolve!: (response: Response) => void;
  const promise = new Promise<Response>(done => { resolve = done; });
  return { promise, async finish(response: Response) {
    await act(async () => { resolve(response); });
    await settle();
  } };
}
const elements = (node: FakeNode): FakeElement[] =>
  node.childNodes.flatMap(c => c instanceof FakeElement ? [c, ...elements(c)] : []);
const props = (node: FakeElement) =>
  (node as unknown as Record<string, Record<string, string>>)[Object.keys(node).find(k => k.startsWith("__reactProps$"))!];
const change = (el: FakeElement, value: string) => fire(el, "onChange", { target: { value } });
const write = ["crm_inbox:access", "crm_inbox:create"];
let cleanup: () => void;
afterEach(async () => {
  await act(async () => cleanup());
  vi.unstubAllGlobals();
});

async function mount(locale = "en", options: {
  session?: Partial<SessionInfo>;
  overview?: () => Response | Promise<Response> | undefined;
  read?: (id: string) => Response | Promise<Response>;
  segments?: () => Response | Promise<Response>;
  post?: () => Response | Promise<Response>;
} = {}) {
  const doc = new FakeDocument();
  const win = Object.assign(new EventTarget(), {
    document: doc, HTMLIFrameElement: class {}, setTimeout, clearTimeout, innerWidth: 1024,
    location: { search: options.segments ? "?tab=rfm" : "", origin: "https://synthetic.invalid" },
    localStorage: { getItem: (key: string) => key === "obserp:locale" ? locale : null },
  });
  doc.defaultView = win;
  const requests: string[] = [];
  const writes: unknown[] = [];
  const unexpected: string[] = [];
  const overview = { org_id: "org", threads: [a, b] as (typeof a & { assigned_to?: string })[], callback_urls: {},
    meta: { enabled: false, status: "not_configured" }, quick_replies: [{ id: "q", title: "Quick", body: "Hello" }] };
  const fetch = async (url: string, init?: RequestInit) => {
    const method = init?.method ?? "GET";
    requests.push(method + " " + url);
    if (method === "GET") {
      if (url === base + "crm") return options.segments?.() ?? Response.json({ data: { segments: [] } });
      if (url === inbox + "overview") return options.overview?.() ?? Response.json(overview);
      for (const row of [a, b]) {
        if (url === inbox + "thread?thread_id=" + row.id) return options.read?.(row.id) ?? Response.json(detail(row));
      }
    }
    if (method === "POST" && [inbox + "send", inbox + "command"].includes(url)) {
      writes.push(JSON.parse(String(init?.body)));
      return options.post?.() ?? Response.json({});
    }
    unexpected.push(method + " " + url);
    throw new Error("Unexpected request");
  };
  for (const [k, v] of Object.entries({ window: win, document: doc, fetch, IS_REACT_ACT_ENVIRONMENT: true,
    HTMLElement: FakeElement, Element: FakeElement, ShadowRoot: class {} })) vi.stubGlobal(k, v);
  const { createRoot } = await import("react-dom/client");
  const node = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(node as unknown as Element);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  cleanup = () => { root.unmount(); client.clear(); expect(unexpected).toEqual([]); };
  const session: SessionInfo = { authenticated: true, role: "member", org_id: "org", user_id: "agent",
    inbox_access: true, permissions: write, allowed_sites: ["east", "west"], operating_site: "east", ...options.session };
  async function render(changes: Partial<SessionInfo> = {}, ready = true) {
    Object.assign(session, changes);
    await act(async () => root.render(<QueryClientProvider client={client}>
      <AuthContext.Provider value={{ ready, status: "authenticated", landing: false, clearLanding: vi.fn(), signOut: vi.fn(), session: { ...session } }}>
        <I18nProvider><CrmPage /></I18nProvider>
      </AuthContext.Provider>
    </QueryClientProvider>));
    await settle();
  }
  await render();
  const tags = (tag: string) => elements(node).filter(e => e.tagName === tag);
  const button = (label: RegExp) => tags("BUTTON").find(el => label.test(el.textContent))!;
  const click = (label: RegExp) => fire(button(label), "onClick");
  const field = (label: RegExp) => tags("INPUT").find(el => label.test(props(el).placeholder))!;
  const reply = () => field(/LINE/);
  const note = () => field(/Internal|โน้ตภายใน/);
  const search = () => field(/Search chats|ค้นหาชื่อ/);
  const status = () => byTestId(node, "crm-status-filter")!;
  const role = (name: string) => elements(node).find(el => el.getAttribute("role") === name);
  const send = () => fire(reply().parentNode as FakeElement, "onSubmit", { preventDefault() {} });
  async function refresh(key = "overview") {
    await act(async () => { await client.invalidateQueries({ queryKey: ["commercial", "inbox", key] }); });
    await settle();
  }
  return { node, requests, writes, overview, render, tags, button, click, reply, note, search, status, role, send, refresh };
}

for (const locale of ["th", "en"]) {
  const th = locale === "th";
  it(`78: overview retry restores the selected recipient and both drafts without implicit actions (${locale})`, async () => {
    const retry = deferred();
    let response: Response | Promise<Response> | undefined;
    const ui = await mount(locale, { overview: () => response });
    await ui.click(/Beta/);
    await change(ui.reply(), "reply B");
    await change(ui.note(), "note B");
    await ui.click(/Alpha/);
    await change(ui.reply(), "reply A");
    await change(ui.note(), "note A");
    response = unavailable();
    await ui.refresh();
    expect(ui.role("alert")).toBeDefined();
    expect(ui.node.textContent).not.toMatch(/Alpha|Beta|History|contact-|private-error/);
    expect(ui.reply()).toBeUndefined();
    expect(ui.note()).toBeUndefined();
    expect(ui.tags("SELECT")).toHaveLength(0);
    response = retry.promise;
    await ui.click(th ? /^ลองอีกครั้ง$/ : /^Retry$/);
    expect(ui.node.textContent).not.toMatch(/History|contact-/);
    await retry.finish(Response.json({ ...ui.overview, threads: [b, { ...a, last_message: "Updated" }] }));
    expect(ui.node.textContent).toContain("History Alpha");
    expect(props(ui.reply()).value).toBe("reply A");
    expect(props(ui.note()).value).toBe("note A");
    await ui.click(/Beta/);
    expect(props(ui.reply()).value).toBe("reply B");
    expect(props(ui.note()).value).toBe("note B");
    expect(ui.requests).toEqual(["overview", "thread?thread_id=a", "thread?thread_id=b", "overview", "overview"]
      .map(path => "GET " + inbox + path));
    expect(ui.writes).toEqual([]);
  });

  for (const first of ["overview", "detail"]) {
    it(`78: ${th ? "assignment" : "status"} refresh stays neutral and inert until both results agree (${first} first, ${locale})`, async () => {
      const overview = deferred();
      const thread = deferred();
      let updating = false;
      const ui = await mount(locale, {
        overview: () => updating ? overview.promise : undefined,
        read: () => updating ? thread.promise : Response.json(detail(a)),
        post: () => { updating = true; return Response.json({}); },
      });
      await change(ui.reply(), "unsent");
      await change(ui.note(), "internal");
      const changes = th ? { assigned_to: "agent" } : { status: "pending" };
      if (th) await ui.click(/^รับแชทนี้$/);
      else await change(ui.tags("SELECT").find(s => s.getAttribute("aria-label") === "Thread status")!, "pending");
      const updated = { ...a, ...changes };
      const finishOverview = () => overview.finish(Response.json({ ...ui.overview, threads: [updated, b] }));
      const finishThread = () => thread.finish(Response.json(detail(updated)));
      const expectUpdating = () => {
        expect(ui.role("alert")).toBeUndefined();
        expect(ui.role("status")?.textContent).toMatch(th ? /กำลังอัปเดตแชท/ : /Updating conversation/);
        expect(ui.node.textContent).not.toMatch(/History|contact-|Mark as read|อ่านแล้ว/);
        expect(ui.reply()).toBeUndefined();
        expect(ui.note()).toBeUndefined();
        expect(ui.tags("SELECT")).toEqual([ui.status()]);
      };
      expectUpdating();
      await (first === "overview" ? finishOverview() : finishThread());
      expectUpdating();
      await (first === "overview" ? finishThread() : finishOverview());
      expect(ui.node.textContent).toContain("History Alpha");
      expect(props(ui.reply()).value).toBe("unsent");
      expect(props(ui.note()).value).toBe("internal");
      expect(ui.writes).toEqual([{ command: "update", thread_id: "a", status: "open", ...changes }]);
    });
  }

  it(`78: background segment refresh keeps only valid same-scope results (${locale})`, async () => {
    const pending = deferred();
    const nextSite = deferred();
    let response = () => Promise.resolve(Response.json({ org_id: "org", data: { segments: [{ name: "East", matched: 6 }] } }));
    const ui = await mount(locale, { segments: () => response() });
    const refresh = th ? /^อัปเดตกลุ่มลูกค้า$/ : /^Refresh Segments$/;
    response = () => pending.promise;
    await ui.click(refresh);
    expect(ui.node.textContent).toContain(th ? "East6 ราย" : "East6 customers");
    expect(ui.button(refresh).hasAttribute("disabled")).toBe(true);
    response = () => nextSite.promise;
    await ui.render({ operating_site: "west" });
    expect(ui.node.textContent).not.toContain("East");
    await pending.finish(Response.json({ org_id: "org", data: { segments: [{ name: "Late", matched: 3 }] } }));
    expect(ui.node.textContent).not.toMatch(/East|Late/);
    await nextSite.finish(Response.json({ org_id: "other", data: { segments: [{ name: "Private", matched: 1 }] } }));
    expect(ui.role("alert")).toBeDefined();
    expect(ui.node.textContent).not.toMatch(/Private|East|Late/);
    expect(ui.requests).toEqual(Array(3).fill("GET " + base + "crm"));
  });

  it(`78: filters never open or act on a different conversation, clear restores exact drafts (${locale})`, async () => {
    const ui = await mount(locale, { session: { permissions: [...write, "crm_inbox:approve"] } });
    const clear = th ? /^ล้างตัวกรอง$/ : /^Clear filters$/;
    await change(ui.reply(), "reply A");
    await change(ui.note(), "note A");
    for (const [control, value, other] of [[ui.status, "closed", false], [ui.status, "pending", true],
      [ui.search, "missing", false], [ui.search, " sUmMeR ", true]] as const) {
      await change(control(), value);
      expect(Boolean(ui.button(/Beta/))).toBe(other);
      expect(ui.node.textContent).not.toMatch(/History|contact-|Mark as read|อ่านแล้ว|Assign|มอบหมาย|Save Note|บันทึกโน้ต/);
      expect(ui.reply()).toBeUndefined();
      expect(ui.note()).toBeUndefined();
      expect(ui.tags("SELECT")).toEqual([ui.status()]);
      expect(ui.role("status")?.textContent).toMatch(th ? /แชทที่เลือก.*ตัวกรอง/ : /selected conversation.*filters/i);
      await ui.click(clear);
      expect(props(ui.status()).value).toBe("all");
      expect(props(ui.search()).value).toBe("");
      expect(props(ui.reply()).value).toBe("reply A");
      expect(props(ui.note()).value).toBe("note A");
    }
    expect(ui.requests).toEqual(["GET " + inbox + "overview", "GET " + inbox + "thread?thread_id=a"]);
  });

  it(`78: segments separate loading, failed refresh, empty and private populated states (${locale})`, async () => {
    const pending = deferred();
    let response = () => pending.promise;
    const ui = await mount(locale, { segments: () => response(), session: { inbox_access: false } });
    const refresh = th ? /^อัปเดตกลุ่มลูกค้า$/ : /^Refresh Segments$/;
    expect(ui.role("status")?.textContent).toMatch(th ? /กำลังโหลดกลุ่มลูกค้า/ : /Loading customer segments/);
    expect(ui.button(refresh).hasAttribute("disabled")).toBe(true);
    await pending.finish(denied());
    expect(ui.role("alert")?.textContent).toMatch(th ? /โหลดกลุ่มลูกค้าไม่ได้/ : /Could not load customer segments/);
    expect(ui.node.textContent).not.toMatch(/private-error|Inbox|กล่องแชทลูกค้า/);
    response = async () => Response.json({ data: { segments: [] } });
    await ui.click(refresh);
    expect(ui.role("status")?.textContent).toMatch(th ? /ยังไม่มีกลุ่มลูกค้า.*อัปเดตกลุ่มลูกค้า/ : /No customer segments.*Refresh Segments/);
    expect(byTestId(ui.node, "empty-action-card")).toBeNull();
    response = async () => Response.json({ data: { segments: [
      { id: "private-id", criteria: "private-rule", name: "Sample", matched: 7 }, { name: "None", matched: 0 },
    ] } });
    await ui.click(refresh);
    expect(ui.node.textContent).toContain(th ? "Sample7 ราย" : "Sample7 customers");
    expect(ui.node.textContent).toContain(th ? "None0 ราย" : "None0 customers");
    expect(ui.node.textContent).not.toMatch(/private-|create|สร้าง/i);
    response = async () => denied();
    await ui.click(refresh);
    expect(ui.role("alert")).toBeDefined();
    expect(ui.node.textContent).not.toMatch(/Sample|private-/);
    expect(ui.requests).toEqual(Array(4).fill("GET " + base + "crm"));
  });
}

for (const reason of [401, 403, "org mismatch", "removed", "identity", "grant", "unready", "session", "site", "org", "signed out"]) {
  it(`cannot revive selection or drafts after overview recovery crosses ${reason}`, async () => {
    let response: Response | undefined;
    const ui = await mount("en", { overview: () => response });
    await change(ui.reply(), "private-reply");
    await change(ui.note(), "private-note");
    response = unavailable();
    await ui.refresh();
    if (typeof reason === "number") response = new Response(null, { status: reason });
    else if (reason === "org mismatch") response = Response.json({ ...ui.overview, org_id: "other" });
    else if (reason === "removed") response = Response.json({ ...ui.overview, threads: [b] });
    else if (reason === "identity") response = Response.json({ ...ui.overview, threads: [{ ...a, identity_id: "new" }, b] });
    else {
      response = undefined;
      if (reason === "grant") await ui.render({ permissions: ["crm_inbox:access"] });
      if (reason === "unready") await ui.render({}, false);
      if (reason === "session") await ui.render({ session_id: "new" });
      if (reason === "site") await ui.render({ operating_site: "west" });
      if (reason === "org") await ui.render({ org_id: "other" });
      if (reason === "signed out") await ui.render({ authenticated: false });
    }
    if (response) await ui.click(/^Retry$/);
    expect(ui.node.textContent).not.toMatch(/History|contact-|private-/);
    response = undefined;
    await ui.render({ permissions: write, session_id: undefined, operating_site: "east", org_id: "org", authenticated: true });
    await ui.refresh();
    expect(ui.node.textContent).not.toMatch(/History|contact-/);
    await ui.click(/Alpha/);
    expect(props(ui.reply()).value).toBe("");
    expect(props(ui.note()).value).toBe("");
    expect(ui.writes).toEqual([]);
  });
}

it("a late unrelated write can invalidate both queries without discarding the new thread's drafts", async () => {
  const posted = deferred();
  let fail = false;
  const ui = await mount("en", { post: () => posted.promise, overview: () => fail ? unavailable() : undefined });
  await change(ui.note(), "A note");
  await ui.click(/^Save Note$/);
  await ui.click(/Beta/);
  await change(ui.reply(), "reply B");
  await change(ui.note(), "note B");
  fail = true;
  await posted.finish(Response.json({}));
  expect(ui.reply()).toBeUndefined();
  fail = false;
  await ui.click(/^Retry$/);
  expect(ui.node.textContent).toContain("History Beta");
  expect(props(ui.reply()).value).toBe("reply B");
  expect(props(ui.note()).value).toBe("note B");
  await ui.click(/Alpha/);
  expect(props(ui.note()).value).toBe("");
  expect(ui.writes).toEqual([{ command: "note", thread_id: "a", body: "A note" }]);
});

for (const status of [500, 403]) {
  it(`a late detail HTTP ${status} during overview failure respects the last known authority`, async () => {
    const late = deferred();
    let failing = false;
    const ui = await mount("en", {
      overview: () => failing ? unavailable() : undefined,
      read: () => failing ? late.promise : Response.json(detail(a)),
      post: () => { failing = true; return Response.json({}); },
    });
    await change(ui.reply(), "reply A");
    await change(ui.note(), "note A");
    await ui.click(/^Claim thread$/);
    expect(ui.role("alert")).toBeDefined();
    await late.finish(new Response(null, { status }));
    expect(ui.node.textContent).not.toMatch(/History|contact-/);
    failing = false;
    await ui.click(/^Retry$/);
    expect(props(ui.reply()).value).toBe(status === 500 ? "reply A" : "");
    expect(props(ui.note()).value).toBe(status === 500 ? "note A" : "");
    expect(ui.writes).toEqual([{ command: "update", thread_id: "a", status: "open", assigned_to: "agent" }]);
  });
}

it("hides cached segments during loss of scope and after a refused refresh, including retry", async () => {
  const pending = deferred();
  let response = () => Promise.resolve(Response.json({ org_id: "org", data: { segments: [{ name: "Scoped", matched: 9 }] } }));
  const ui = await mount("en", { segments: () => response() });
  expect(ui.node.textContent).toContain("Scoped9 customers");
  await ui.render({}, false);
  expect(ui.node.textContent).not.toContain("Scoped");
  await ui.render({ org_id: undefined });
  expect(ui.node.textContent).not.toContain("Scoped");
  expect(ui.button(/^Refresh Segments$/).hasAttribute("disabled")).toBe(true);
  await ui.render({ org_id: "org" });
  response = async () => denied();
  await ui.click(/^Refresh Segments$/);
  expect(ui.role("alert")).toBeDefined();
  response = () => pending.promise;
  await ui.click(/^Refresh Segments$/);
  expect(ui.node.textContent).not.toContain("Scoped");
  await pending.finish(Response.json({ org_id: "org", data: { segments: [] } }));
  expect(ui.role("status")?.textContent).toMatch(/No customer segments/);
  expect(ui.requests).toEqual(Array(3).fill("GET " + base + "crm"));
});

it("rejects malformed segment data without inventing a zero or exposing raw values", async () => {
  const invalid = [undefined, {}, [null], [{ name: "private-name" }], [{ name: {}, matched: 8 }],
    [{ name: "private-name", matched: -1 }], [{ name: "private-name", matched: "private-count" }]];
  const ui = await mount("en", { segments: () => Response.json({ data: { segments: invalid.shift() } }) });
  for (;;) {
    expect(ui.role("alert")).toBeDefined();
    expect(ui.node.textContent).not.toMatch(/private-|0 customers|No customer segments/);
    if (!invalid.length) break;
    await ui.click(/^Refresh Segments$/);
  }
});

it("late detail cannot expose a filtered or previously selected chat", async () => {
  const wait = deferred();
  const ui = await mount("en", { read: id => id === "a" ? wait.promise : Response.json(detail(b)) });
  await change(ui.search(), "Beta");
  expect(ui.reply()).toBeUndefined();
  await ui.click(/Beta/);
  await change(ui.reply(), "B only");
  await wait.finish(Response.json(detail(a)));
  expect(ui.node.textContent).not.toContain("History Alpha");
  expect(props(ui.reply()).value).toBe("B only");
  await change(ui.search(), "");
  await ui.click(/Alpha/);
  expect(props(ui.reply()).value).toBe("");
  await ui.click(/Beta/);
  expect(props(ui.reply()).value).toBe("B only");
  expect(ui.writes).toEqual([]);
});

for (const reason of ["removed", "assigned", "detail denied", "detail reassigned", "wrong thread", "wrong identity", "wrong platform", "unready", "site", "user", "write grant"]) {
  it(`drops stale actions and drafts on ${reason}, never retargets Beta`, async () => {
    let response = () => Response.json(detail(a));
    const ui = await mount("en", { read: () => response() });
    await change(ui.reply(), "private-reply");
    await change(ui.note(), "private-note");
    if (reason === "removed" || reason === "assigned") {
      ui.overview.threads = reason === "removed" ? [b] : [{ ...a, assigned_to: "other" }, b];
      await ui.refresh();
    } else if (reason === "unready") await ui.render({}, false);
    else if (reason === "site") await ui.render({ operating_site: "west" });
    else if (reason === "user") await ui.render({ user_id: "new-user" });
    else if (reason === "write grant") await ui.render({ permissions: ["crm_inbox:access"] });
    else {
      const reassigned = { ...a, assigned_to: "other" };
      response = () => reason === "detail denied" ? denied() : Response.json(detail(reason === "wrong thread" ? b :
        reason === "wrong identity" ? { ...a, identity_id: "other" } :
        reason === "wrong platform" ? { ...a, platform: "fb" } : reassigned));
      await ui.refresh("thread");
    }
    expect(ui.reply()).toBeUndefined();
    expect(ui.note()).toBeUndefined();
    expect(ui.node.textContent).not.toMatch(/History Beta|private-|Claim thread/);
    expect(ui.requests).not.toContain("GET " + inbox + "thread?thread_id=b");
    response = () => Response.json(detail(a));
    ui.overview.threads = [a, b];
    await ui.render({ permissions: write, user_id: "agent", operating_site: "east" });
    await ui.refresh();
    await ui.refresh("thread");
    await ui.click(/Alpha/);
    expect(props(ui.reply()).value).toBe("");
    expect(props(ui.note()).value).toBe("");
    expect(ui.writes).toEqual([]);
  });
}

it("suspends actions during a status mismatch without losing authorized drafts when the overview catches up", async () => {
  let thread = a;
  const ui = await mount("en", { read: () => Response.json(detail(thread)) });
  await change(ui.reply(), "reply A");
  await change(ui.note(), "note A");
  thread = { ...a, status: "closed" };
  await ui.refresh("thread");
  expect(ui.role("alert")).toBeDefined();
  expect(ui.reply()).toBeUndefined();
  expect(ui.note()).toBeUndefined();
  expect(ui.node.textContent).not.toMatch(/History|Claim thread|Mark as read/);
  ui.overview.threads = [b, thread];
  await ui.refresh();
  expect(props(ui.reply()).value).toBe("reply A");
  expect(props(ui.note()).value).toBe("note A");
  expect(ui.writes).toEqual([]);
});

it("keeps a late arriving detail hidden until the user clears both filters", async () => {
  const pending = deferred();
  const ui = await mount("en", { read: () => pending.promise });
  await change(ui.search(), "Beta");
  await change(ui.status(), "closed");
  await pending.finish(Response.json(detail(a)));
  expect(ui.node.textContent).not.toMatch(/History|contact-|Claim thread|Mark as read/);
  expect(ui.reply()).toBeUndefined();
  await ui.click(/^Clear filters$/);
  expect(ui.node.textContent).toContain("History Alpha");
  expect(ui.requests).toEqual(["GET " + inbox + "overview", "GET " + inbox + "thread?thread_id=a"]);
});

it("late reply and note successes only clear the submitted drafts", async () => {
  const pending = deferred();
  const ui = await mount("en", { post: () => pending.promise.then(r => r.clone()) });
  await change(ui.reply(), " A reply ");
  await change(ui.note(), " A note ");
  await ui.send();
  await ui.click(/^Save Note$/);
  expect(ui.button(/^Send$/).hasAttribute("disabled")).toBe(true);
  expect(ui.button(/^Save Note$/).hasAttribute("disabled")).toBe(true);
  await ui.click(/Beta/);
  expect(props(ui.reply()).value).toBe("");
  expect(props(ui.note()).value).toBe("");
  expect(ui.reply().hasAttribute("disabled")).toBe(false);
  await change(ui.reply(), "B reply");
  await change(ui.note(), "B note");
  await pending.finish(Response.json({}));
  expect(props(ui.reply()).value).toBe("B reply");
  expect(props(ui.note()).value).toBe("B note");
  await ui.click(/Alpha/);
  expect(props(ui.reply()).value).toBe("");
  expect(props(ui.note()).value).toBe("");
  expect(ui.writes).toEqual([
    { thread_id: "a", identity_id: "line-a", body: "A reply", request_id: expect.any(String) },
    { command: "note", thread_id: "a", body: "A note" },
  ]);
});

it("keeps failed drafts, permits explicit read, claim, status and quick reply for the chosen target", async () => {
  const ui = await mount("en", { post: denied });
  await change(ui.status(), "pending");
  await ui.click(/Beta/);
  await change(ui.tags("SELECT").find(s => s.getAttribute("aria-label") === "Use quick reply")!, "Hello");
  await change(ui.note(), "note B");
  await ui.send();
  await ui.click(/^Save Note$/);
  await ui.click(/^Mark as read$/);
  await ui.click(/^Claim thread$/);
  await change(ui.tags("SELECT").find(s => s.getAttribute("aria-label") === "Thread status")!, "closed");
  expect(props(ui.reply()).value).toBe("Hello");
  expect(props(ui.note()).value).toBe("note B");
  expect(ui.writes).toEqual([
    { thread_id: "b", identity_id: "line-b", body: "Hello", request_id: expect.any(String) },
    { command: "note", thread_id: "b", body: "note B" }, { command: "read", thread_id: "b" },
    { command: "update", thread_id: "b", status: "pending", assigned_to: "agent" },
    { command: "update", thread_id: "b", status: "closed" },
  ]);
});

it("losing inbox access unmounts drafts and hides inbox controls", async () => {
  const ui = await mount();
  await change(ui.reply(), "private-reply");
  await change(ui.note(), "private-note");
  await ui.render({ inbox_access: false });
  expect(ui.node.textContent).not.toMatch(/History|Mark as read|Alpha|Beta|Inbox/);
  expect(ui.reply()).toBeUndefined();
  await ui.render({ inbox_access: true });
  expect(props(ui.reply()).value).toBe("");
  expect(props(ui.note()).value).toBe("");
  expect(ui.writes).toEqual([]);
});

it("read-only staff retain explicit read without composer or assignment controls", async () => {
  const ui = await mount("en", { session: { permissions: ["crm_inbox:access"] } });
  expect(ui.reply()).toBeUndefined();
  expect(ui.note()).toBeUndefined();
  expect(ui.button(/Assign|Claim thread/)).toBeUndefined();
  await ui.click(/^Mark as read$/);
  expect(ui.writes).toEqual([{ command: "read", thread_id: "a" }]);
});

it("team assignment requires an explicit submit and a late note success preserves later typing", async () => {
  const pending = deferred();
  let save = false;
  const ui = await mount("en", { session: { permissions: [...write, "crm_inbox:approve"] },
    post: () => save ? pending.promise : Response.json({}) });
  await change(ui.search(), "Beta");
  await ui.click(/Beta/);
  expect(ui.writes).toEqual([]);
  vi.stubGlobal("FormData", class { get(key: string) { return key === "assignee" ? "other" : ""; } });
  await fire(ui.button(/^Assign$/).parentNode as FakeElement, "onSubmit", { preventDefault() {} });
  save = true;
  await change(ui.note(), "saved");
  await ui.click(/^Save Note$/);
  await change(ui.note(), "next");
  await pending.finish(Response.json({}));
  expect(props(ui.note()).value).toBe("next");
  expect(ui.writes).toEqual([
    { command: "update", thread_id: "b", status: "pending", assigned_to: "other" },
    { command: "note", thread_id: "b", body: "saved" },
  ]);
});
