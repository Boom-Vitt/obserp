import { createBrowserHistory, createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from "@tanstack/react-router";
import { act } from "react";
import { expect, it, vi } from "vitest";
import KbManagePage from "../routes/kb-manage";
import { type FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../components/ai/VoiceToKbButton", async (original) => ({
  ...await original<typeof import("../components/ai/VoiceToKbButton")>(),
  VoiceToKbButton: ({ onTranscript }: { onTranscript: (s: string) => void }) =>
    <button type="button" data-testid="dictate" onClick={() => onTranscript("ข้อความจากเสียง")}>พูด</button>,
}));

const api = "/api/v2/kb/manage/articles";
const articles = ["first", "second"].map(id => ({
  id, title: "คู่มือ " + id, body: "ต้นฉบับ", status: "draft", version: 1,
  category: "ops", tags: ["one", "two"], department_id: "ops", confidentiality: "general",
  audience_everyone: true, audience_roles: [], audience_department_ids: [], audience_branch_codes: [],
}));
const context = {
  permissions: ["kb:author", "kb:publish"], departments: [{ id: "ops", name: "Ops" }],
  audience: { roles: ["member", "admin"] },
};
function props(el: FakeElement) {
  return (el as unknown as Record<string, Record<string, any>>)[Object.keys(el).find(k => k.startsWith("__reactProps$"))!];
}

function routes(history: ReturnType<typeof createMemoryHistory>) {
  const root = createRootRoute({ component: Outlet });
  return createRouter({
    history,
    routeTree: root.addChildren([
      createRoute({ getParentRoute: () => root, path: "/kb/manage", component: KbManagePage }),
      createRoute({ getParentRoute: () => root, path: "/learn", component: () => <p data-testid="learning">ศูนย์เรียนรู้</p> }),
    ]),
  });
}

async function mount(options: {
  history?: ReturnType<typeof createMemoryHistory>;
  permissions?: string[];
  readContext?: () => Response;
  write?: () => Response | Promise<Response>;
  readFirst?: () => Promise<Response>;
} = {}) {
  let router: ReturnType<typeof routes>;
  const Routed = () => <RouterProvider router={router} />;
  const write = vi.fn((_url: string, _init: RequestInit) => options.write?.() ?? json({ id: "saved" }));
  const list = vi.fn(() => json({ articles }));
  const ui = await mountAiPage(options.history ? <Routed /> : <KbManagePage />, (url, init) => {
    if (init?.method && init.method !== "GET") return write(url, init);
    if (url.endsWith("/context")) return options.readContext?.() ?? json({ ...context, permissions: options.permissions ?? context.permissions });
    if (url === api) return list();
    if (url.endsWith("/history")) return json([]);
    if (url === api + "/first" && options.readFirst) return options.readFirst();
    return json(articles.find(a => url === api + "/" + a.id));
  }, () => {
    if (!options.history) return;
    vi.stubGlobal("self", window);
    vi.stubGlobal("scrollTo", vi.fn());
    router = routes(options.history);
  });
  const select = (index = 0) => ui.click(elements(ui.container).filter(el => el.getAttribute("class") === "kb-item-title")[index]);
  const change = (id: string, value: string) => fire(ui.get(id), "onChange", { target: { value } });
  const edit = async (index = 0) => {
    await select(index);
    await ui.click("kb-edit");
  };
  const navigate = async () => {
    await act(async () => { void router.navigate({ to: "/learn" }); });
    await settle();
  };
  const cancel = () => elements(ui.get("kb-editor")).find(el => el.nodeName === "BUTTON" && el.textContent === "ยกเลิก")!;
  return { ...ui, write, list, select, edit, change, navigate, cancel };
}
const memory = () => createMemoryHistory({ initialEntries: ["/kb/manage"] });

it("keeps the edited article on Stay, then allows one explicit discard to Learning", async () => {
  const history = memory();
  const ui = await mount({ history });
  await ui.edit();
  await ui.change("kb-body", "ต้นฉบับ\nunsaved marker");
  await ui.navigate();
  expect(history.location.pathname).toBe("/kb/manage");
  expect(ui.get("kb-confirm").textContent).toContain("ยังไม่ได้บันทึก");
  expect(document.activeElement).toBe(ui.get("kb-stay"));
  await ui.click("kb-stay");
  expect(props(ui.get("kb-body")).value).toBe("ต้นฉบับ\nunsaved marker");
  expect(JSON.stringify(ui.client.getQueryCache().getAll().map(q => q.state.data))).not.toContain("unsaved marker");
  expect([...ui.memory.values()].join("")).not.toContain("unsaved marker");
  await ui.navigate();
  await ui.click("kb-proceed");
  expect(history.location.href).toBe("/learn");
  expect(ui.get("learning")).toBeTruthy();
  expect(ui.find("kb-editor")).toBeNull();
  expect(ui.write).not.toHaveBeenCalled();
});

it("guards Back via TanStack popstate and unload only while dirty", async () => {
  // MemoryHistory only consults blockers for PUSH/REPLACE. Drive the real pop handler with an in-memory window.
  const win = Object.assign(new EventTarget(), {
    location: { pathname: "/kb/manage", search: "", hash: "" },
    history: { state: { __TSR_key: "kb", __TSR_index: 1 }, pushState() {}, replaceState() {}, go: vi.fn() },
  });
  const history = createBrowserHistory({ window: win });
  const ui = await mount({ history });
  const unload = () => win.dispatchEvent(new Event("beforeunload", { cancelable: true }));
  const pop = async (index: number) => {
    win.location.pathname = index ? "/kb/manage" : "/learn";
    win.history.state = { __TSR_key: index ? "kb" : "learn", __TSR_index: index };
    await act(async () => { win.dispatchEvent(new Event("popstate")); });
    await settle();
  };
  await ui.click("kb-new");
  expect(unload()).toBe(true);
  await ui.change("kb-title", "แก้ไข");
  expect(unload()).toBe(false);
  expect(ui.find("kb-confirm")).toBeNull();
  await pop(0);
  await ui.click("kb-stay");
  expect(win.history.go).toHaveBeenCalledWith(1);
  await pop(1);
  expect(props(ui.get("kb-title")).value).toBe("แก้ไข");
  await pop(0);
  await ui.click("kb-proceed");
  expect(ui.get("learning")).toBeTruthy();
  expect(unload()).toBe(true);
  history.destroy();
});

it("Cancels clean editors without asking and protects voice edits even without a router", async () => {
  const ui = await mount();
  await ui.edit();
  await ui.click(ui.cancel());
  await ui.click("kb-new-voice");
  await ui.click("dictate");
  await ui.click(ui.cancel());
  expect(ui.get("kb-confirm").textContent).toContain("ยังไม่ได้บันทึก");
  await act(async () => props(ui.get("kb-confirm")).onCancel({ preventDefault() {} }));
  expect(props(ui.get("kb-body")).value).toContain("ข้อความจากเสียง");
  expect(document.activeElement).toBe(ui.cancel());
  await ui.click(ui.cancel());
  await ui.click("kb-proceed");
  expect(ui.find("kb-editor")).toBeNull();
  await ui.edit(1);
  expect(props(ui.get("kb-title")).value).toBe("คู่มือ second");
  expect(ui.write).not.toHaveBeenCalled();
});

it("tracks metadata and audience changes and leaves directly when reverted", async () => {
  const ui = await mount({ history: memory() });
  await ui.click("kb-new");
  await ui.change("kb-tags", "one");
  await ui.navigate();
  await ui.click("kb-stay");
  await ui.change("kb-tags", "");
  await fire(ui.get("kb-everyone"), "onChange", { target: { checked: false } });
  await ui.click(ui.cancel());
  await ui.click("kb-stay");
  await fire(ui.get("kb-everyone"), "onChange", { target: { checked: true } });
  await ui.navigate();
  expect(ui.get("learning")).toBeTruthy();
  expect(ui.write).not.toHaveBeenCalled();
});

it("does not turn Cancel into a route change if navigation overlaps the prompt", async () => {
  const ui = await mount({ history: memory() });
  await ui.click("kb-new");
  await ui.change("kb-category", "ops");
  await ui.click(ui.cancel());
  await ui.navigate();
  await ui.click("kb-proceed");
  expect(ui.get("kb-list")).toBeTruthy();
  expect(ui.write).not.toHaveBeenCalled();
});

it("treats restored audience membership as clean regardless of checkbox order", async () => {
  const ui = await mount({
    history: memory(),
    readFirst: async () => json({ ...articles[0], audience_everyone: false, audience_roles: ["admin", "member"] }),
  });
  await ui.edit();
  await fire(ui.get("kb-aud-role-admin"), "onChange", { target: { checked: false } });
  await ui.navigate();
  await ui.click("kb-stay");
  await fire(ui.get("kb-aud-role-admin"), "onChange", { target: { checked: true } });
  await ui.navigate();
  expect(ui.get("learning")).toBeTruthy();
  expect(ui.write).not.toHaveBeenCalled();
});

it("retains a failed PUT and blocks navigation until successful retry with the original payload", async () => {
  let fail = true;
  const ui = await mount({ history: memory(), write: () => fail ? json({}, 500) : json(articles[0]) });
  await ui.edit();
  await ui.change("kb-body", "แก้ไข");
  await ui.click("kb-save");
  expect(ui.get("kb-error").textContent).toContain("500");
  await ui.navigate();
  await ui.click("kb-stay");
  expect(props(ui.get("kb-body")).value).toBe("แก้ไข");
  fail = false;
  await ui.click("kb-save");
  expect(ui.write).toHaveBeenCalledTimes(2);
  expect(ui.write).toHaveBeenLastCalledWith(api + "/first", expect.objectContaining({ method: "PUT" }));
  expect(JSON.parse(String(ui.write.mock.calls[1][1].body))).toEqual({
    title: "คู่มือ first", body: "แก้ไข", category: "ops", tags: ["one", "two"],
    department_id: "ops", confidentiality: "general", audience_everyone: true,
    audience_roles: [], audience_department_ids: [], audience_branch_codes: [],
  });
  expect(ui.find("kb-editor")).toBeNull();
  expect(ui.list).toHaveBeenCalledTimes(2);
  await ui.navigate();
  expect(ui.get("learning")).toBeTruthy();
});

it("holds a pending create and keeps later edits for a PUT to the created article", async () => {
  let resolve!: (response: Response) => void;
  const pending = new Promise<Response>(done => { resolve = done; });
  const ui = await mount({ history: memory(), write: () => pending.then(response => response.clone()) });
  await ui.click("kb-new");
  await ui.change("kb-title", "หัวข้อ");
  await ui.change("kb-body", "ก่อน");
  await act(async () => { void props(ui.get("kb-editor")).onSubmit({ preventDefault() {} }); });
  expect(ui.cancel().hasAttribute("disabled")).toBe(true);
  await ui.navigate();
  expect(ui.get("kb-editor")).toBeTruthy();
  await ui.click("dictate");
  await act(async () => resolve(json({ id: "saved" })));
  await settle();
  expect(props(ui.get("kb-body")).value).toContain("ข้อความจากเสียง");
  await ui.navigate();
  await ui.click("kb-stay");
  await ui.click("kb-save");
  expect(ui.write.mock.calls.map(([url, init]) => [url, init.method])).toEqual([[api, "POST"], [api + "/saved", "PUT"]]);
  expect(ui.find("kb-editor")).toBeNull();
});

it("ignores a stale edit response after switching to another article", async () => {
  let finish!: (response: Response) => void;
  const ui = await mount({ readFirst: () => new Promise<Response>(done => { finish = done; }) });
  await ui.select();
  await act(async () => { void props(ui.get("kb-edit")).onClick(); });
  await ui.edit(1);
  await ui.change("kb-body", "แก้ฉบับที่สอง");
  await act(async () => finish(json(articles[0])));
  expect(props(ui.get("kb-title")).value).toBe("คู่มือ second");
  expect(props(ui.get("kb-body")).value).toBe("แก้ฉบับที่สอง");
  await ui.click("kb-save");
  expect(ui.write.mock.calls[0][0]).toBe(api + "/second");
});

it("removes the blocker when the author permission is lost, including while a prompt is open", async () => {
  const ui = await mount({ history: memory() });
  await ui.edit();
  await ui.change("kb-title", "แก้ไข");
  await ui.navigate();
  expect(ui.get("kb-confirm")).toBeTruthy();
  await act(async () => { ui.client.setQueryData(["kb", "manage", "context"], { permissions: ["kb:publish"] }); });
  await settle();
  expect(ui.find("kb-editor")).toBeNull();
  expect(ui.find("kb-confirm")).toBeNull();
  await ui.navigate();
  expect(ui.get("learning")).toBeTruthy();
  expect(ui.write).not.toHaveBeenCalled();
});

it("does not let a late save close a different editor after permission changes", async () => {
  let finish!: (response: Response) => void;
  const ui = await mount({ write: () => new Promise<Response>(done => { finish = done; }) });
  await ui.edit();
  await ui.change("kb-body", "แก้ไข");
  await act(async () => { void props(ui.get("kb-editor")).onSubmit({ preventDefault() {} }); });
  for (const permissions of [["kb:publish"], context.permissions]) {
    await act(async () => { ui.client.setQueryData(["kb", "manage", "context"], { ...context, permissions }); });
    await settle();
  }
  await ui.edit(1);
  await ui.change("kb-title", "แก้ไขฉบับใหม่");
  await act(async () => finish(json(articles[0])));
  await settle();
  expect(props(ui.get("kb-title")).value).toBe("แก้ไขฉบับใหม่");
});

it("releases the dirty guard on a context 403 even with an earlier successful query", async () => {
  let denied = false;
  const ui = await mount({ history: memory(), readContext: () => denied ? json({}, 403) : json(context) });
  await ui.edit();
  await ui.change("kb-body", "แก้ไข");
  denied = true;
  await act(async () => ui.client.refetchQueries({ queryKey: ["kb", "manage", "context"] }));
  await settle();
  expect(ui.get("kb-manage-forbidden")).toBeTruthy();
  await ui.navigate();
  expect(ui.get("learning")).toBeTruthy();
  expect(ui.write).not.toHaveBeenCalled();
});

it("names the article, returns focus on dismiss and never archives on Escape, cancel or switch", async () => {
  const ui = await mount();
  await ui.select();
  await ui.click("kb-archive");
  expect(ui.write).not.toHaveBeenCalled();
  expect(ui.get("kb-confirm").textContent).toContain("คู่มือ first");
  expect(document.activeElement).toBe(ui.get("kb-stay"));
  await ui.click("kb-stay");
  expect(document.activeElement).toBe(ui.get("kb-archive"));
  await ui.click("kb-archive");
  await act(async () => props(ui.get("kb-confirm")).onCancel({ preventDefault() {} }));
  expect(ui.find("kb-confirm")).toBeNull();
  await ui.click("kb-archive");
  const stale = props(ui.get("kb-proceed")).onClick;
  await ui.select(1);
  await act(async () => stale());
  expect(ui.find("kb-confirm")).toBeNull();
  await ui.click("kb-archive");
  expect(ui.get("kb-confirm").textContent).toContain("คู่มือ second");
  expect(ui.write).not.toHaveBeenCalled();
});

it("archives once per explicit confirmation, handles error and refreshes after retry", async () => {
  let fail = true;
  const ui = await mount({ write: () => fail ? json({}, 503) : json({}) });
  await ui.select(1);
  await ui.click("kb-archive");
  const confirm = props(ui.get("kb-proceed")).onClick;
  await act(async () => { confirm(); confirm(); });
  await settle();
  expect(ui.write).toHaveBeenCalledTimes(1);
  expect(ui.write).toHaveBeenCalledWith(api + "/second/archive", expect.objectContaining({ method: "POST", body: "{}" }));
  expect(ui.get("kb-error").textContent).toContain("503");
  expect(document.activeElement).toBe(ui.get("kb-error"));
  expect(ui.list).toHaveBeenCalledTimes(1);
  fail = false;
  await ui.click("kb-archive");
  await ui.click("kb-proceed");
  expect(ui.write).toHaveBeenCalledTimes(2);
  expect(ui.list).toHaveBeenCalledTimes(2);
  expect(ui.find("kb-error")).toBeNull();
  expect(ui.find("kb-archive")).toBeNull();
  expect(document.activeElement).toBe(ui.get("kb-tab-mine"));
});

it("does not offer Archive to an author without publish access", async () => {
  const ui = await mount({ permissions: ["kb:author"] });
  await ui.select();
  expect(ui.find("kb-archive")).toBeNull();
});
