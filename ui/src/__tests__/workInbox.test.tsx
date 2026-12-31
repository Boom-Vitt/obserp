import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from "@tanstack/react-router";
import { act, useState } from "react";
import { expect, it, vi } from "vitest";
import { AppShell } from "../components/AppShell";
import { AuthContext } from "../components/AuthGate";
import type { WorkItem } from "../lib/workflow";
import MyWorkPage from "../routes/workflow/MyWork";
import { FakeDocument, FakeElement, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));
vi.mock("../components/DisplayModeProvider", () => ({ useDisplayMode: () => ({ preferred: "2d", status: "ready" }) }));

const now = "2026-12-21T02:00:00Z";
const work = (id: string, patch: Partial<WorkItem> = {}): WorkItem => ({
  id, case_id: "case-" + id, reference: "private-" + id, workflow_key: "flow", workflow_th: "ขั้นตอน", workflow_en: "Workflow",
  step_key: "check", step_th: "ตรวจเอกสาร", step_en: "Check papers", role_key: "team", role_th: "ทีม", role_en: "Team",
  site_code: "A", site_name: "Branch A", status: "queued", round: 1, attempt: 0, mine: false, assignee_name: null,
  created_at: now, taken_at: null, due_at: null, late: false, triage: false, problem_reason: null, place: "obserp", recheck: false,
  outcomes: [{ key: "done", name_th: "เสร็จแล้ว", name_en: "Done" }], link: null, can_take: true, can_finish: false, can_pass: false, ...patch,
});

async function shell(permissions = ["work:access"], locale = "en", native?: {pushEnvironment: string; paused?:boolean; postMessage: (msg: Record<string, unknown>) => void}) {
  const state = { rows: [work("first")], status: 200, aiStatus: 200 };
  function Workspace() {
    const [site, setSite] = useState("A");
    const session = { authenticated: true, org_id: "org", session_id: "login", user_id: "user", role: "member", permissions, operating_site: site };
    return <AuthContext.Provider value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
      <button data-testid="switch" onClick={() => setSite("B")}>Switch</button>
      <AppShell><Outlet /></AppShell>
    </AuthContext.Provider>;
  }
  vi.stubGlobal("window", new EventTarget());
  vi.stubGlobal("document", new FakeDocument());
  vi.stubGlobal("self", window);
  vi.stubGlobal("scrollTo", vi.fn());
  vi.stubGlobal("WebSocket", undefined);
  const root = createRootRoute({ component: Workspace });
  const routes = ["/menu", "/my-work"].map(path => createRoute({ path, getParentRoute: () => root,
    component: path === "/my-work" ? MyWorkPage : () => <div>Menu</div> }));
  const router = createRouter({ routeTree: root.addChildren(routes), history: createMemoryHistory({ initialEntries: ["/menu"] }) });
  await router.load();
  const ui = await mountAiPage(<RouterProvider router={router}/>, (url,init) => {
    if (url.endsWith("/workflow/push")) return json({configured:!native?.paused, registered:!!native?.paused && init?.method !== "DELETE", environment:native?.paused?"":"production"});
    if (url.includes("/workflow/my-work")) return json({ items: state.rows, as_of: now }, state.status);
    if (url.endsWith("/start-options")) return json({ workflows: [], sites: [], paused: [], leads: false, many_cases: false });
    if (url.endsWith("/ai/inbox")) return json({ items: [] }, state.aiStatus);
    return json({ items: [], conversations: [], org_id: "org", org_name: "Demo", has_logo: false });
  }, () => {
    localStorage.setItem("obserp:locale", locale);
    Object.assign(FakeElement.prototype, { showModal() {}, close() {} });
    if (native) Object.assign(window, { webkit: {messageHandlers:{obserpInbox:native}} });
    Object.assign(window, { innerWidth: 390, matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
    vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
  });
  const body = ui.container.ownerDocument!.body;
  const button = (name: string) => elements(body).find(e => e.tagName === "BUTTON" && e.textContent.includes(name));
  const trigger = () => elements(body).find(e => e.getAttribute("class")?.includes("cl-personal-trigger"));
  const refresh = async () => {
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "my-work"] }); });
    await settle();
  };
  return { ...ui, body, state, button, trigger, refresh, router };
}

it("registers iPhone work alerts only by consent, and rechecks the current queue on a tap", async () => {
  const msgs: Record<string, unknown>[] = [];
  const ui = await shell(["work:access"], "en", {pushEnvironment:"production", postMessage:m=>{msgs.push(m);}});
  await settle();
  expect(msgs.some(m=>m.action === "workEnable")).toBe(false);
  await ui.click(ui.trigger()!);
  await ui.click(ui.button("Enable lock screen alerts")!);
  const enabled = msgs.find(m=>m.action === "workEnable");
  expect(enabled).toMatchObject({environment:"production",prompt:true,org:"org",site:"A",session:"login"});
  const notify = async (status:string, scope=enabled?.scope) => {
    await act(async () => {ui.win.dispatchEvent(new CustomEvent("obserp:work-push",{detail:{status,scope}}));});
    await settle();
  };
  await notify("on","stale");
  expect(ui.button("Disable lock screen alerts")).toBeFalsy();
  await notify("on");
  expect(ui.button("Disable lock screen alerts")).toBeTruthy();
  ui.state.rows = [work("after-push")];
  await notify("tap");
  await settle();
  expect(ui.router.state.location.pathname).toBe("/my-work");
  expect(ui.body.textContent).not.toContain("private-first");
  expect(JSON.stringify(msgs)).not.toContain("private-");
  expect(ui.fetcher.mock.calls.some(([,o])=>String(o?.body).includes("device_token"))).toBe(false);
});

it("can remove an existing registration while the push provider is offline", async ()=>{
  const postMessage = vi.fn();
  const ui = await shell(["work:access"], "en", {pushEnvironment:"production", paused:true, postMessage});
  await ui.click(ui.trigger()!);
  await ui.click(ui.button("Disable lock screen alerts")!);
  await settle();
  expect(ui.fetcher.mock.calls.filter(([url,init]) => url.endsWith("workflow/push") && init?.method === "DELETE")).toHaveLength(1);
  expect(ui.button("Enable lock screen alerts")).toBeFalsy();
  expect(ui.body.textContent).toContain("Lock screen alerts are not configured");
  expect(postMessage.mock.calls.some(([msg])=>msg.action === "workEnable")).toBe(false);
});

it("does not describe a failed work queue as empty", async()=>{
  const ui=await shell(["assistant:access","notifications:access","work:access"]);
  ui.state.status=503;
  await ui.refresh();
  await ui.click(ui.trigger()!);
  await settle();
  expect(ui.body.textContent).not.toContain("Your inbox is empty.");
  expect(ui.body.textContent).toContain("Could not load your work");
});

it("alerts work-only staff about new assignments, and opens the exact current item without writing or sending a reference", async () => {
  const ui = await shell();
  expect(ui.trigger()?.textContent).toBe("1");
  expect(ui.body.textContent).not.toContain("New work");
  ui.state.rows.push(work("other-site", { site_code: "B" }), work("watch", { can_take: false }), work("second"));
  await ui.refresh();
  expect(ui.trigger()?.textContent).toBe("2");
  expect(ui.body.textContent).not.toContain("private-");
  await ui.click(ui.button("New work")!);
  await settle();
  expect(ui.router.state.location.href).toBe("/my-work");
  expect(ui.get("work-second").textContent).toContain("Opened from inbox");
  expect(ui.get("work-first").textContent).not.toContain("Opened from inbox");
  expect(ui.fetcher.mock.calls.some(([url, init]) => url.includes("/ai/inbox") || init?.method === "POST")).toBe(false);
});

it("rechecks the attempt on open and never substitutes another task when a handoff changes", async () => {
  const ui = await shell();
  ui.state.rows = [work("first", { status: "taken", can_take: false, can_finish: true, mine: true, attempt: 1 })];
  await ui.refresh();
  expect(ui.button("New work")).toBeTruthy();
  await ui.click(ui.trigger()!);
  expect(ui.body.textContent).not.toContain("Routines");
  const target = ui.button("private-first")!;
  ui.state.rows = [work("first", { attempt: 2 })];
  await ui.click(target);
  await settle();
  expect(ui.body.textContent).toContain("This task has changed");
  expect(ui.body.textContent).not.toContain("Opened from inbox");
});

it("rebases on a branch change, removes alerts on denial, and keeps work independent from AI inbox permission", async () => {
  const ui = await shell(["assistant:access", "notifications:access", "work:access"], "th");
  ui.state.aiStatus = 403;
  await act(async () => { await ui.client.refetchQueries({ queryKey: ["personal-inbox"] }); });
  await settle();
  ui.state.rows = [work("next")];
  await ui.refresh();
  expect(ui.button("มีงานใหม่")).toBeTruthy();
  ui.state.rows = [work("branch", { site_code: "B" })];
  await ui.click("switch");
  expect(ui.button("มีงานใหม่")).toBeUndefined();
  expect(ui.trigger()?.textContent).toBe("1");
  ui.state.status = 403;
  await ui.refresh();
  expect(ui.trigger()).toBeUndefined();
  expect(ui.body.textContent).not.toContain("private-");
});

it("does not fetch work or expose the inbox without access", async () => {
  const ui = await shell(["dashboard:access"]);
  expect(ui.trigger()).toBeUndefined();
  expect(ui.fetcher.mock.calls.some(([url]) => url.includes("/workflow/my-work") || url.endsWith("/ai/inbox"))).toBe(false);
});
