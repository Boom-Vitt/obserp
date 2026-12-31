import type { ReactNode } from "react";
import { expect, it, vi } from "vitest";
import { AppShell } from "../components/AppShell";
import { AuthContext } from "../components/AuthGate";
import type { WorkItem } from "../lib/workflow";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));
vi.mock("../components/three/webgl", () => ({ supportsWebGL2: () => false }));
vi.mock("../components/DisplayModeProvider", () => ({ useDisplayMode: () => ({ preferred: "2d", status: "ready" }) }));
vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children, to, "aria-label": label }: { children: ReactNode; to: string; "aria-label"?: string }) => <a href={to} aria-label={label}>{children}</a>,
  useRouterState: () => "/my-work",
  useNavigate: () => async () => {},
}));

const item = (id: string, patch: Partial<WorkItem>): WorkItem => ({
  id, case_id: "c", reference: "AN68-1", workflow_key: "discharge", workflow_th: "ก", workflow_en: "D", step_key: "s", step_th: "ก", step_en: "S", role_key: "ward_nurse",
  role_th: "ก", role_en: "N", site_code: null, site_name: null, status: "queued", round: 1, attempt: 0, mine: false, assignee_name: null, created_at: "2026-12-20T03:00:00Z", taken_at: null, due_at: null, late: false,
  triage: false, problem_reason: null, place: "obserp", recheck: false, outcomes: [], link: null, can_take: false, can_finish: false, can_pass: false, ...patch,
});

const shell = async (width: number, items: WorkItem[], permissions = ["work:access", "notifications:access"]) => {
  const value = { status: "authenticated" as const, ready: true, signOut: async () => {}, landing: false, clearLanding: () => {},
    session: { authenticated: true, email: "n@example.com", user_id: "u", org_id: "o", role: "member", roles: ["ward_nurse"], permissions, default_home: "/my-work" } };
  const asked: string[] = [];
  const ui = await mountAiPage(<AuthContext.Provider value={value}><AppShell>home</AppShell></AuthContext.Provider>, (url) => {
    if (!url.includes("/workflow/")) return json({ items: [], permissions: [] });
    asked.push(url);
    return json({ items, as_of: "2026-12-20T04:00:00Z" });
  }, () => { Object.assign(window, { innerWidth: width }); localStorage.setItem("obserp:locale", "en"); });
  const link = elements(ui.container).find((e) => e.getAttribute("href") === "/my-work" && e.getAttribute("aria-label")?.startsWith("My work"));
  return { ...ui, asked, label: link?.getAttribute("aria-label") };
};

const MINE = [item("a", { can_take: true }), item("b", { mine: true, can_finish: true, status: "taken" }), item("c", { mine: true, link: "/expenses/1" }), item("late", { late: true })];

it.each([["rail", 1440], ["tab", 375]] as const)("counts the work this person can act on, on the %s entry", async (place, width) => {
  const ui = await shell(width, MINE);
  expect(ui.asked).toEqual(["/api/v2/workflow/my-work?team=1"]);
  expect(ui.get(`${place}-work-count`).textContent).toBe("3"); // the late item is only there to follow up
  expect(ui.label).toBe("My work, 3 you can act on");
});

it("shows no number when nothing waits, and asks nothing without work access", async () => {
  const idle = await shell(1440, [item("late", { late: true })]);
  expect(idle.find("rail-work-count")).toBeNull();
  expect(idle.label).toBe("My work");
  expect((await shell(1440, MINE, ["dashboard:access"])).asked).toEqual([]);
});
