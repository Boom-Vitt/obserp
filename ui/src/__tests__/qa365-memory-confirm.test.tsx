import { act, useState, type ReactNode } from "react";
import { expect, it, vi } from "vitest";
import { AppShell } from "../components/AppShell";
import BotInspectorDrawer from "../components/ai/BotInspectorDrawer";
import type { BotMemory, BotMemoryScope } from "../lib/aiBotsApi";
import { fire, settle, type FakeElement, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));
vi.mock("../components/three/webgl", () => ({ supportsWebGL2: () => false }));
vi.mock("../components/DisplayModeProvider", () => ({ useDisplayMode: () => ({ preferred: "2d", status: "ready" }) }));
vi.mock("../components/ai/AiChat", () => ({ default: () => <textarea data-testid="chat-draft" /> }));
let pathname = "/ai";
vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
  useRouterState: () => pathname,
  useNavigate: () => vi.fn(),
}));

const privateRow: BotMemory = {
  id: "p/1", bot_id: "b", scope: "user_private", content: "Synthetic private fact", kind: "fact", source: "manual", revision: 3,
};
const otherRow = { ...privateRow, id: "p2", content: "Another synthetic fact" };
const sharedRow: BotMemory = { ...privateRow, scope: "bot_shared", id: "s1", content: "Synthetic shared fact" };
const button = (parent: FakeNode, text: string) =>
  elements(parent).find(el => el.tagName === "BUTTON" && el.textContent === text)!;
const sharedKey = ["ai-bots", "memories", "b", "bot_shared"];
const alerts = (node: FakeNode) => elements(node).filter(el => el.getAttribute("role") === "alert").map(el => el.textContent);
const labelled = (node: FakeNode, title: string) => elements(node).find(el => el.getAttribute("aria-label") === title)!;

async function mount(locale = "en", curate = true, shell = false) {
  const close = vi.fn();
  const lists = {
    user_private: { items: [privateRow, otherRow], can_manage: false, can_curate_shared: false },
    bot_shared: { items: [sharedRow], can_manage: !curate, can_curate_shared: curate },
  };
  const remove = vi.fn<() => Response | Promise<Response>>(() => json({ ok: true }));
  const refresh = vi.fn((scope: BotMemoryScope): Response | Promise<Response> => json(lists[scope]));
  function Inspector() {
    const [id, setId] = useState("b");
    return <>
      <button onClick={() => setId(id === "b" ? "c" : "b")}>Switch bot</button>
      <BotInspectorDrawer botId={id} onClose={close} />
    </>;
  }
  const capture = new EventTarget();
  const ui = await mountAiPage(shell ? <AppShell>home</AppShell> : <Inspector />, (url, init) => {
    if (init?.method === "DELETE") return remove();
    if (url.includes("/memories?scope=")) {
      const scope = url.endsWith("bot_shared") ? "bot_shared" : "user_private";
      if (url.includes("/c/memories")) return json({ ...lists[scope], items: lists[scope].items.map(m => ({ ...m, bot_id: "c" })) });
      return refresh(scope);
    }
    if (url.endsWith("/catalog")) return json({ tools: [], models: [] });
    if (url.endsWith("/models")) return json({ installed: [] });
    if (url.endsWith("/ai/bots")) return json({ items: [{ id: "b", name: "Test" }], can_create: true });
    if (shell && !url.endsWith("/b")) return json({ items: [], permissions: [] });
    const id = url.endsWith("/c") ? "c" : "b";
    return json({ item: { id, name: "Test", description: "", can_manage: true, tools: [], soul_md: "", rag_scope: {}, revision: 1 } });
  }, () => {
    localStorage.setItem("obserp:locale", locale);
    if (shell) {
      pathname = "/ai";
      Object.assign(window, { innerWidth: 1440 });
    }
    // Node's EventTarget uses registration order. Keep window capture and bubble separate.
    const win: EventTarget = window;
    const add = win.addEventListener.bind(win);
    const removeListener = win.removeEventListener.bind(win);
    const isCapture = (type: string, opts?: boolean | EventListenerOptions) =>
      type === "keydown" && (typeof opts === "boolean" ? opts : opts?.capture);
    win.addEventListener = (type, listener, opts) => isCapture(type, opts)
      ? capture.addEventListener(type, listener) : add(type, listener, opts);
    win.removeEventListener = (type, listener, opts) => isCapture(type, opts)
      ? capture.removeEventListener(type, listener) : removeListener(type, listener, opts);
  });
  if (shell) {
    await ui.click("bot-inspector-toggle");
    await vi.dynamicImportSettled();
    await settle();
  }
  await ui.click("bot-tab-memory");
  const row = (mem = privateRow) => elements(ui.container).find(
    el => el.getAttribute("data-testid") === "bot-memory-item" && el.textContent.includes(mem.content),
  )!;
  const escape = async () => {
    const event = Object.assign(new Event("keydown", { cancelable: true }), { key: "Escape" });
    const stopped = vi.spyOn(event, "stopImmediatePropagation");
    await act(async () => {
      capture.dispatchEvent(event);
      if (!stopped.mock.calls.length) ui.win.dispatchEvent(event);
    });
    return event;
  };
  return { ...ui, close, remove, refresh, lists, row, escape };
}

it("closes search, then the decision, before the earlier shell listener can close chat", async () => {
  const ui = await mount("en", true, true);
  // The shell can keep the inspector open while navigating off the chat page.
  pathname = "/dashboard";
  await act(async () => { ui.win.dispatchEvent(new Event("obserp:ask-ai")); });
  await vi.dynamicImportSettled();
  await settle();
  const chat = ui.get("chat-draft");
  Object.assign(chat, { value: "chat draft" });
  const add = labelled(ui.container, "Add to My private memory");
  await fire(add, "onChange", { target: { value: "memory draft" } });
  await ui.click(button(ui.row(), "Forget"));
  const calls = ui.fetcher.mock.calls.length;
  await act(async () => { ui.win.dispatchEvent(Object.assign(new Event("keydown"), { key: "k", ctrlKey: true })); });
  expect(ui.get("search-results")).toBeDefined();
  expect((await ui.escape()).defaultPrevented).toBe(true);
  expect(!!ui.find("search-results")).toBe(false);
  expect(button(ui.row(), "Yes, forget it")).toBeDefined();
  expect(ui.get("chat-draft")).toBe(chat);
  expect((await ui.escape()).defaultPrevented).toBe(true);
  expect(button(ui.row(), "Yes, forget it")).toBeUndefined();
  expect(ui.get("bot-inspector")).toBeDefined();
  expect(ui.get("chat-draft")).toBe(chat);
  expect(chat).toHaveProperty("value", "chat draft");
  expect(add).toHaveProperty("value", "memory draft");
  expect(ui.fetcher.mock.calls).toHaveLength(calls);
  expect((await ui.escape()).defaultPrevented).toBe(false);
  expect(ui.find("bot-inspector")).toBeNull();
  expect(ui.find("ai-panel")).toBeNull();
});

it("leaves focus in shell search when the underlying decision is invalidated", async () => {
  const ui = await mount("en", true, true);
  await ui.click(button(ui.row(sharedRow), "Forget"));
  await act(async () => { ui.win.dispatchEvent(Object.assign(new Event("keydown"), { key: "k", metaKey: true })); });
  const search = ui.win.document.activeElement;
  expect(search).toHaveProperty("type", "search");
  await act(async () => { ui.client.setQueryData(sharedKey, { ...ui.lists.bot_shared, can_curate_shared: false }); });
  await settle();
  expect(button(ui.row(sharedRow), "Yes, forget it")).toBeUndefined();
  expect(ui.win.document.activeElement).toBe(search);
  expect(ui.remove).not.toHaveBeenCalled();
});

it.each(["en", "th"])("previews one private item, focuses Cancel and consumes the first Escape in %s", async locale => {
  const ui = await mount(locale);
  const th = locale === "th";
  const forget = th ? "ลืม" : "Forget";
  const cancel = th ? "ยกเลิก" : "Cancel";
  const confirm = th ? "ยืนยันให้ลืม" : "Yes, forget it";
  const calls = ui.fetcher.mock.calls.length;
  const trigger = button(ui.row(), forget);
  await ui.click(trigger);
  expect(ui.remove).not.toHaveBeenCalled();
  const group = elements(ui.row()).find(el => el.getAttribute("role") === "group")!;
  expect(group.textContent).toContain(th ? "ความจำส่วนตัว" : "private memory");
  expect(group.textContent).not.toContain(privateRow.content);
  expect(group.textContent).not.toMatch(/chat|backup|ประวัติ|สำรอง/i);
  expect(button(group, confirm)).toBeDefined();
  expect(ui.container.ownerDocument!.activeElement).toBe(button(group, cancel));
  await ui.click(button(group, cancel));
  expect(button(ui.container, confirm)).toBeUndefined();
  expect(ui.container.ownerDocument!.activeElement).toBe(button(ui.row(), forget));
  await ui.click(button(ui.row(), forget));
  const shell = vi.fn();
  ui.win.addEventListener("keydown", shell);
  expect((await ui.escape()).defaultPrevented).toBe(true);
  expect(shell).not.toHaveBeenCalled();
  expect(ui.close).not.toHaveBeenCalled();
  expect(button(ui.container, confirm)).toBeUndefined();
  expect(ui.container.ownerDocument!.activeElement).toBe(button(ui.row(), forget));
  expect(ui.fetcher.mock.calls).toHaveLength(calls);
  await ui.escape();
  expect(ui.close).toHaveBeenCalledOnce();
});


// The fake DOM cannot queue two activations in one render or replay a stale event.
function clickHandler(el: FakeElement) {
  const key = Object.keys(el).find(k => k.startsWith("__reactProps$"))!;
  return (el as unknown as Record<string, { onClick: () => void }>)[key].onClick;
}

it.each(["en", "th"])("keeps one decision across rows and scopes and refreshes only shared memory in %s", async locale => {
  const ui = await mount(locale);
  const th = locale === "th";
  const forget = th ? "ลืม" : "Forget";
  const confirm = th ? "ยืนยันให้ลืม" : "Yes, forget it";
  const calls = ui.fetcher.mock.calls.length;
  await ui.click(button(ui.row(), forget));
  await ui.click(button(ui.row(otherRow), forget));
  expect(button(ui.row(), confirm)).toBeUndefined();
  expect(button(ui.row(otherRow), confirm)).toBeDefined();
  await ui.click(button(ui.row(sharedRow), forget));
  expect(button(ui.row(otherRow), confirm)).toBeUndefined();
  const group = elements(ui.row(sharedRow)).find(el => el.getAttribute("role") === "group")!;
  expect(elements(group).find(el => el.getAttribute("id") === group.getAttribute("aria-labelledby"))?.textContent)
    .toContain(th ? "ความจำร่วม" : "shared bot memory");
  expect(group.textContent).not.toContain(sharedRow.content);
  expect(ui.fetcher.mock.calls).toHaveLength(calls);
  ui.lists.bot_shared.items = [];
  await ui.click(button(group, confirm));
  expect(ui.remove).toHaveBeenCalledOnce();
  expect(ui.fetcher.mock.calls.slice(calls).map(([url, init]) => [url, init?.method ?? "GET", init?.body])).toEqual([
    ["/api/v2/ai/bots/b/memories?id=s1", "DELETE", undefined],
    ["/api/v2/ai/bots/b/memories?scope=bot_shared", "GET", undefined],
  ]);
  expect(ui.row(sharedRow)).toBeUndefined();
  expect(ui.row()).toBeDefined();
  expect([...ui.memory.values()].join("")).not.toContain(sharedRow.content);
});

it("keeps private controls but no shared controls for a non-curator", async () => {
  const ui = await mount("en", false);
  expect(elements(ui.row(sharedRow)).some(el => el.tagName === "BUTTON")).toBe(false);
  expect(ui.container.textContent).toContain("only bot curators can edit");
  await ui.click(button(ui.row(), "Forget"));
  expect(button(ui.row(), "Yes, forget it")).toBeDefined();
  expect(ui.remove).not.toHaveBeenCalled();
});

it("sends the encoded private ID once, even across rapid clicks and a pending tab switch", async () => {
  const ui = await mount();
  let resolve!: (response: Response) => void;
  ui.remove.mockReturnValueOnce(new Promise<Response>(done => { resolve = done; }));
  await ui.click(button(ui.row(), "Forget"));
  const confirm = clickHandler(button(ui.row(), "Yes, forget it"));
  await act(async () => { confirm(); confirm(); });
  await settle();
  expect(ui.remove).toHaveBeenCalledOnce();
  expect(button(ui.row(), "Removing…").hasAttribute("disabled")).toBe(true);
  expect(button(ui.row(), "Cancel")).toBeUndefined();
  expect(button(ui.row(), "Yes, forget it")).toBeUndefined();
  await ui.click("bot-tab-tools");
  await ui.click("bot-tab-memory");
  expect(button(ui.row(), "Removing…").hasAttribute("disabled")).toBe(true);
  ui.lists.user_private.items = [otherRow];
  await act(async () => resolve(json({ ok: true })));
  await settle();
  expect(ui.fetcher.mock.calls.filter(([, init]) => init?.method === "DELETE")).toEqual([
    ["/api/v2/ai/bots/b/memories?id=p%2F1", expect.objectContaining({ body: undefined })],
  ]);
  expect(ui.refresh).toHaveBeenLastCalledWith("user_private");
  expect(ui.row()).toBeUndefined();
  expect(button(ui.row(otherRow), "Forget").hasAttribute("disabled")).toBe(false);
});

it.each(["en", "th"])("keeps a lost-response notice after leaving and returning while pending in %s", async locale => {
  const ui = await mount(locale);
  const th = locale === "th";
  let reject!: (error: Error) => void;
  ui.remove.mockReturnValueOnce(new Promise<Response>((_, fail) => { reject = fail; }));
  await ui.click(button(ui.row(), th ? "ลืม" : "Forget"));
  await ui.click(button(ui.row(), th ? "ยืนยันให้ลืม" : "Yes, forget it"));
  await ui.click("bot-tab-tools");
  await ui.click("bot-tab-memory");
  const calls = ui.fetcher.mock.calls.length;
  const otherKey = ["ai-bots", "memories", "b", "user_private", "other"];
  ui.client.setQueryData(otherKey, []);
  await act(async () => reject(new Error(privateRow.content)));
  await settle();
  const alert = elements(ui.container).find(el => el.getAttribute("role") === "alert");
  expect(alert?.textContent).toContain(th ? "ยืนยันผลการลืมไม่ได้" : "Couldn’t confirm removal");
  expect(alert?.textContent).not.toContain(privateRow.content);
  expect(alerts(ui.row())).toEqual([alert?.textContent]);
  expect(ui.client.getQueryState(otherKey)?.isInvalidated).toBe(false);
  expect(ui.fetcher.mock.calls.slice(calls).map(([url]) => url)).toEqual(["/api/v2/ai/bots/b/memories?scope=user_private"]);
  expect(ui.remove).toHaveBeenCalledOnce();
});

it.each(["en", "th"])("requires a fresh confirmation for a retry without echoing failure details in %s", async locale => {
  const ui = await mount(locale);
  const forget = locale === "th" ? "ลืม" : "Forget";
  const confirm = locale === "th" ? "ยืนยันให้ลืม" : "Yes, forget it";
  ui.remove.mockReturnValueOnce(json({ error: "unknown", message: privateRow.content }, 500));
  await ui.click(button(ui.row(), forget));
  await ui.click(button(ui.row(), confirm));
  const alert = () => elements(ui.container).find(el => el.getAttribute("role") === "alert");
  expect(alert()?.textContent).toContain(locale === "th" ? "ลองใหม่" : "try again");
  expect(alert()?.textContent).not.toContain(privateRow.content);
  expect(button(ui.row(), confirm)).toBeUndefined();
  // A failed response can hide a committed change, so recheck just the affected list.
  expect(ui.refresh.mock.calls).toEqual([["user_private"], ["bot_shared"], ["user_private"]]);
  await ui.click(button(ui.row(), forget));
  expect(ui.remove).toHaveBeenCalledOnce();
  expect(alert()).toBeUndefined();
  ui.lists.user_private.items = [];
  await ui.click(button(ui.row(), confirm));
  expect(ui.remove).toHaveBeenCalledTimes(2);
  expect(ui.row()).toBeUndefined();
});

it.each(["en", "th"])("rechecks a declined shared attempt while away and keeps the notice in its read-only scope in %s", async locale => {
  const ui = await mount(locale);
  const th = locale === "th";
  let finish!: (response: Response) => void;
  ui.remove.mockReturnValueOnce(new Promise<Response>(resolve => { finish = resolve; }));
  await ui.click(button(ui.row(sharedRow), th ? "ลืม" : "Forget"));
  await ui.click(button(ui.row(sharedRow), th ? "ยืนยันให้ลืม" : "Yes, forget it"));
  await ui.click("bot-tab-tools");
  ui.get("bot-tab-tools").focus();
  ui.lists.bot_shared.can_curate_shared = false;
  const calls = ui.fetcher.mock.calls.length;
  await act(async () => finish(json({ message: sharedRow.content }, 403)));
  await settle();
  expect(ui.fetcher.mock.calls.slice(calls).map(([url]) => url)).toEqual(["/api/v2/ai/bots/b/memories?scope=bot_shared"]);
  expect(ui.win.document.activeElement).toBe(ui.get("bot-tab-tools"));
  await ui.click("bot-tab-memory");
  const shared = labelled(ui.container, th ? "ความจำร่วมของบอท" : "Shared bot memory");
  expect(alerts(shared)).toEqual([th ? "คุณไม่มีสิทธิ์ทำรายการนี้" : "You do not have permission."]);
  expect(alerts(ui.container)).toEqual(alerts(shared));
  expect(elements(ui.row(sharedRow)).some(el => el.tagName === "BUTTON")).toBe(false);
  expect(ui.remove).toHaveBeenCalledOnce();
});

it("waits for an eligible list after a lost response and a failed recheck, even across a remount", async () => {
  const ui = await mount();
  let finish!: (response: Response) => void;
  ui.refresh.mockReturnValueOnce(new Promise<Response>(resolve => { finish = resolve; }));
  ui.remove.mockRejectedValueOnce(new Error("raw failure"));
  await ui.click(button(ui.row(), "Forget"));
  await ui.click(button(ui.row(), "Yes, forget it"));
  expect(button(ui.row(otherRow), "Forget").hasAttribute("disabled")).toBe(true);
  expect(alerts(ui.container).join(" ")).not.toMatch(/try again|raw failure/);
  await act(async () => finish(json({ message: "raw failure" }, 500)));
  await settle();
  expect(button(ui.row(), "Forget").hasAttribute("disabled")).toBe(true);
  expect(alerts(ui.container).join(" ")).toContain("Couldn’t confirm removal");
  expect(alerts(ui.container).join(" ")).not.toMatch(/raw failure|try again/);
  ui.lists.user_private.items = [otherRow];
  await ui.click("bot-tab-soul");
  await ui.click("bot-tab-memory");
  expect(ui.row()).toBeUndefined();
  expect(alerts(ui.container).join(" ")).toContain("Couldn’t confirm removal");
  expect(alerts(ui.container).join(" ")).not.toMatch(/try again|raw failure/);
  expect(button(ui.row(otherRow), "Forget").hasAttribute("disabled")).toBe(false);
  expect(ui.remove).toHaveBeenCalledOnce();
});

it("isolates a late failure by bot and scope without moving a newer decision", async () => {
  const ui = await mount();
  let reject!: (error: Error) => void;
  ui.remove.mockReturnValueOnce(new Promise<Response>((_, fail) => { reject = fail; }));
  await ui.click(button(ui.row(), "Forget"));
  await ui.click(button(ui.row(), "Yes, forget it"));
  await ui.click(button(ui.container, "Switch bot"));
  await ui.click(button(ui.row(), "Forget"));
  const cancel = button(ui.row(), "Cancel");
  const calls = ui.fetcher.mock.calls.length;
  await act(async () => reject(new Error("raw failure")));
  await settle();
  expect(alerts(ui.container)).toEqual([]);
  expect(ui.win.document.activeElement).toBe(cancel);
  expect(button(ui.row(), "Cancel")).toBe(cancel);
  expect(ui.fetcher.mock.calls.slice(calls).map(([url]) => url)).toEqual(["/api/v2/ai/bots/b/memories?scope=user_private"]);
  await ui.click(button(ui.container, "Switch bot"));
  expect(alerts(ui.row())[0]).toContain("Couldn’t confirm removal");
  expect(alerts(ui.row(sharedRow))).toEqual([]);
  expect(ui.remove).toHaveBeenCalledOnce();
});

it.each(["confirm", "removed", "permission", "revision", "refetch"])("keeps focus in the shared section after %s", async reason => {
  const ui = await mount();
  await ui.click(button(ui.row(sharedRow), "Forget"));
  const confirm = button(ui.row(sharedRow), "Yes, forget it");
  confirm.focus();
  if (reason === "confirm") {
    ui.lists.bot_shared.items = [];
    await ui.click(confirm);
  } else if (reason === "refetch") {
    ui.refresh.mockReturnValueOnce(json({}, 500));
    await act(async () => ui.client.invalidateQueries({ queryKey: sharedKey }));
  } else {
    const update = reason === "permission" ? { can_curate_shared: false }
      : { items: reason === "removed" ? [] : [{ ...sharedRow, revision: 4 }] };
    await act(async () => { ui.client.setQueryData(sharedKey, { ...ui.lists.bot_shared, ...update }); });
  }
  await settle();
  const active = ui.win.document.activeElement;
  expect(labelled(ui.container, "Shared bot memory").contains(active)).toBe(true);
  expect(active?.tagName).toBe("H3");
  expect(active?.getAttribute("tabindex")).toBe("-1");
  expect(ui.remove).toHaveBeenCalledTimes(reason === "confirm" ? 1 : 0);
});

it("does not steal focus from a competing decision or an unrelated input on invalidation", async () => {
  const ui = await mount();
  await ui.click(button(ui.row(sharedRow), "Forget"));
  await ui.click(button(ui.row(), "Forget"));
  expect(ui.win.document.activeElement).toBe(button(ui.row(), "Cancel"));
  await ui.click(button(ui.row(sharedRow), "Forget"));
  const input = labelled(ui.container, "Add to My private memory");
  input.focus();
  await act(async () => { ui.client.setQueryData(sharedKey, { ...ui.lists.bot_shared, items: [] }); });
  await settle();
  expect(ui.win.document.activeElement).toBe(input);
  expect(ui.remove).not.toHaveBeenCalled();
});

it("does not revive the previous choice when the shared curator flag returns", async () => {
  const ui = await mount();
  await ui.click(button(ui.row(sharedRow), "Forget"));
  for (const can_curate_shared of [false, true]) {
    await act(async () => { ui.client.setQueryData(sharedKey, { ...ui.lists.bot_shared, can_curate_shared }); });
    await settle();
    expect(!!button(ui.row(sharedRow), "Forget")).toBe(can_curate_shared);
    expect(button(ui.container, "Yes, forget it")).toBeUndefined();
  }
  expect(ui.remove).not.toHaveBeenCalled();
});

it.each([
  { items: [] },
  { items: [{ ...sharedRow, revision: 4 }] },
  { items: [{ ...sharedRow, content: "Replacement" }] },
  { items: [{ ...sharedRow, scope: "user_private" }] },
  { items: [{ ...sharedRow, bot_id: "c" }] },
  { can_curate_shared: false },
])("drops changed or inaccessible choices, including before React renders update %#", async change => {
  const ui = await mount();
  await ui.click(button(ui.row(sharedRow), "Forget"));
  const stale = clickHandler(button(ui.row(sharedRow), "Yes, forget it"));
  await act(async () => {
    ui.client.setQueryData(sharedKey, { ...ui.lists.bot_shared, ...change });
    stale();
  });
  await settle();
  expect(button(ui.container, "Yes, forget it")).toBeUndefined();
  expect(ui.remove).not.toHaveBeenCalled();
  if ("can_curate_shared" in change) expect(button(ui.row(sharedRow), "Forget")).toBeUndefined();
  await act(async () => { ui.client.setQueryData(sharedKey, ui.lists.bot_shared); });
  await settle();
  expect(button(ui.container, "Yes, forget it")).toBeUndefined();
});

it("discards a prompt on a failed refresh even with stale data, and does not revive it on recovery", async () => {
  const ui = await mount();
  await ui.click(button(ui.row(sharedRow), "Forget"));
  ui.refresh.mockReturnValueOnce(json({ error: "unavailable" }, 500));
  const refetch = async () => {
    await act(async () => ui.client.invalidateQueries({ queryKey: sharedKey }));
    await settle();
  };
  await refetch();
  expect(button(ui.container, "Yes, forget it")).toBeUndefined();
  expect(button(ui.row(sharedRow), "Forget").hasAttribute("disabled")).toBe(true);
  expect(elements(ui.container).some(el => el.getAttribute("role") === "alert")).toBe(true);
  await refetch();
  expect(button(ui.container, "Yes, forget it")).toBeUndefined();
  expect(button(ui.row(sharedRow), "Forget").hasAttribute("disabled")).toBe(false);
  expect(ui.remove).not.toHaveBeenCalled();
});

it.each(["Cancel", "Edit", "Switch bot", "another scope", "another tab"])("invalidates the old decision after %s", async action => {
  const ui = await mount();
  await ui.click(button(ui.row(), "Forget"));
  const stale = clickHandler(button(ui.row(), "Yes, forget it"));
  if (action === "another scope") await ui.click(button(ui.row(sharedRow), "Forget"));
  else if (action === "another tab") await ui.click("bot-tab-rag");
  else await ui.click(button(action === "Switch bot" ? ui.container : ui.row(), action));
  expect(button(ui.row() ?? ui.container, "Yes, forget it")).toBeUndefined();
  await act(async () => stale());
  await settle();
  expect(ui.remove).not.toHaveBeenCalled();
  if (action === "another scope") expect(button(ui.row(sharedRow), "Yes, forget it")).toBeDefined();
});

it("preserves add, edit and SOUL drafts on Escape and keeps POST and revisioned PATCH intact", async () => {
  const ui = await mount();
  await ui.click("bot-tab-soul");
  await fire(ui.get("bot-model"), "onChange", { target: { value: "custom-model" } });
  await ui.click("bot-tab-memory");
  const input = (name: string) => elements(ui.container).find(el => el.getAttribute("aria-label") === name)!;
  const add = input("Add to My private memory");
  await fire(add, "onChange", { target: { value: "  New draft  " } });
  await ui.click(button(ui.row(otherRow), "Edit"));
  const edit = input("Edit memory");
  await fire(edit, "onChange", { target: { value: "  Edited draft  " } });
  await ui.click(button(ui.row(), "Forget"));
  await ui.escape();
  expect(add).toHaveProperty("value", "  New draft  ");
  expect(edit).toHaveProperty("value", "  Edited draft  ");
  expect(ui.close).not.toHaveBeenCalled();
  await ui.click(button(edit.parentNode!, "Save"));
  await ui.click(button(add.parentNode!, "Add memory"));
  await ui.click("bot-tab-soul");
  expect(ui.get("bot-model").textContent).toContain("custom-model (Unavailable)");
  expect(ui.fetcher.mock.calls.filter(([, init]) => init?.method && init.method !== "GET")
    .map(([url, init]) => [url, init?.method, JSON.parse(String(init?.body))])).toEqual([
    ["/api/v2/ai/bots/b/memories?id=p2", "PATCH", { id: "p2", content: "Edited draft", kind: "fact", revision: 3 }],
    ["/api/v2/ai/bots/b/memories", "POST", { content: "New draft", scope: "user_private", source: "manual", kind: "fact" }],
  ]);
});
