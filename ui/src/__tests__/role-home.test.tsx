import { act, type ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { AppShell } from "../components/AppShell";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { buildAccess, erpHubPaths, ROUTE_MODULES } from "../lib/access";
import { menuEntries } from "../lib/menu";
import { elements, json, mountAiPage } from "./mountAiPage";

const nav = vi.hoisted(() => ({ path: "/", to: [] as string[], webgl: false, mode: "2d",
  go: async ({ to }: { to: string }) => { if (!nav.to.includes(to)) nav.to.push(to); } }));
vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));
vi.mock("../components/three/webgl", () => ({ supportsWebGL2: () => nav.webgl }));
vi.mock("../routes/dashboard", async original => ({ ...(await original<typeof import("../routes/dashboard")>()), OfficeHome: () => null }));
vi.mock("../components/World3D", () => ({ default: () => null }));
vi.mock("../components/DisplayModeProvider", () => ({ useDisplayMode: () => ({ preferred: nav.mode, status: "ready", setMode() {} }) }));
vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children, to, "aria-label": label, "data-testid": id, "aria-current": current }: Record<string, ReactNode>) =>
    <a href={to as string} aria-label={label as string} data-testid={id as string} aria-current={current as "page"}>{children}</a>,
  useRouterState: ({ select }: { select: (s: unknown) => unknown }) => select({ location: { pathname: nav.path, searchStr: "" }, matches: [{ pathname: nav.path }] }),
  useNavigate: () => nav.go,
}));

// What the demo hospital's server says each person may do (GET /api/auth/session), by module.
const STAFF = "dashboard:access assistant:access documents:access chat:access notes:access drive:access expenses:access leave:access leave:create meetings:access notifications:access organization:access requisitions:access work:access";
const session = (roles: string[], extra = "", patch: Partial<SessionInfo> = {}): SessionInfo => ({
  authenticated: true, email: "n@example.com", user_id: "u", org_id: "o", session_id: "s",
  role: ["owner", "admin", "accountant"].find(r => roles.includes(r)) ?? "member", roles, permissions: `${STAFF} ${extra}`.trim().split(" "), ...patch,
});

const BAR = ["/my-work", "/ocr", "/self-service", "/ai"];
const LEADS = ["/today", "/my-work", "/self-service", "/ai"];
const TABLE: [who: string, session: SessionInfo, home: string, bar: string[]][] = [
  ["ward nurse", session(["clinic_staff", "member", "ward_nurse"], "clinic:access"), "/my-work", BAR],
  ["doctor", session(["practitioner", "member"], "records:access", { default_home: "/dashboard" }), "/my-work", BAR],
  ["pharmacist", session(["member", "pharmacist"]), "/my-work", BAR],
  ["inpatient billing", session(["member", "ipd_billing"]), "/my-work", BAR],
  ["cashier", session(["member", "cashier"]), "/my-work", BAR],
  ["ward head", session(["member", "ward_head"]), "/my-work", BAR],
  ["pharmacy head", session(["member", "drug_store", "pharmacy_head"], "inventory:access pharmacy_stock:access", { default_home: "/hospital" }), "/my-work", BAR],
  ["claims officer", session(["member", "ar_claims_acct"], "finance:access claims:access", { default_home: "/finance" }), "/my-work", BAR],
  ["accountant", session(["accountant"], "finance:access", { default_home: "/erp-suite" }), "/my-work", BAR],
  ["accounting manager", session(["accountant", "acct_manager"], "finance:access payroll:access", { default_home: "/erp-suite" }), "/my-work", BAR],
  ["president", session(["member", "grp_exec"], "finance:access reports:access", { default_home: "/dashboard" }), "/today", LEADS],
  ["branch director", session(["member", "site_exec"]), "/today", LEADS],
  ["finance director", session(["accountant", "grp_cfo"], "finance:access", { default_home: "/erp-suite" }), "/today", LEADS],
  ["owner", session(["owner"], "", { default_home: "/dashboard" }), "/today", LEADS],
  ["admin", session(["admin"], "", { default_home: "/acl" }), "/today", LEADS],
  ["IT", session(["member", "technology_ops"], "", { default_home: "/acl" }), "/my-work", BAR],
  ["HR manager", session(["member", "hr_manager"], "hr:access hr:edit", { default_home: "/hr" }), "/hr", BAR],
  ["HR officer", session(["hr", "member"], "hr:access hr:edit", { default_home: "/dashboard" }), "/hr", BAR],
];

describe("where each role starts", () => {
  it.each(TABLE)("%s", (_who, s, home, bar) => {
    const access = buildAccess(s);
    expect(access.home).toBe(home);
    expect(access.work?.bar).toEqual(bar);
    // Tidying only: nothing is offered that the person may not open, and nothing they may open is out of reach.
    for (const path of [access.home, ...access.work!.bar]) expect(access.canPath(path)).toBe(true);
    const reach = [...menuEntries(s.role, access).map(e => e.to), ...erpHubPaths(access), "/erp"];
    expect(Object.keys(ROUTE_MODULES).filter(p => access.canPath(p) && !reach.includes(p))).toEqual([]);
  });

  it.each([
    ["a nurse who is also a ward head", ["ward_nurse", "ward_head"], "/my-work", true],
    ["an accounting manager who is also the president", ["acct_manager", "grp_exec"], "/today", false],
    ["an IT person who is also an admin", ["technology_ops", "admin"], "/today", false],
    ["a cashier who is also in HR", ["cashier", "hr"], "/hr", false],
  ])("gives %s the more responsible start, in any order", (_who, roles, home, lateFirst) => {
    for (const order of [roles, [...roles].reverse()]) {
      const access = buildAccess(session(order, "hr:access hr:edit"));
      expect([access.home, access.work?.lateFirst]).toEqual([home, lateFirst || undefined]);
    }
  });

  it("puts late work first for the heads and the accounting manager only", () => {
    expect(TABLE.filter(([, s]) => buildAccess(s).work?.lateFirst).map(([who]) => who)).toEqual(["ward head", "pharmacy head", "accounting manager"]);
  });

  it("leaves out what a login may not open, and never opens it", () => {
    const nurse = buildAccess({ role: "member", roles: ["ward_nurse"], permissions: ["work:access", "notifications:access"], default_home: "/my-work" });
    expect([nurse.home, nurse.work?.bar]).toEqual(["/my-work", ["/my-work"]]);
    const head = buildAccess({ role: "member", roles: ["hr"], permissions: ["leave:access", "hr:access"], default_home: "/dashboard" });
    expect([head.canPath("/hr"), head.work]).toEqual([false, undefined]);
    for (const [, s] of TABLE.filter(([, , home]) => home !== "/today")) expect(buildAccess(s).canPath("/today")).toBe(false);
  });

  it.each<[string, SessionInfo, string]>([
    ["plain staff", session(["member"], "", { default_home: "/dashboard" }), "/dashboard"],
    ["clinic staff without a work role", session(["clinic_staff", "member"], "clinic:access", { default_home: "/dashboard" }), "/dashboard"],
    ["a department manager", session(["dept_manager", "member"], "", { default_home: "/requisitions" }), "/requisitions"],
    ["a telesales agent", session(["telesale", "member"], "telesale:access", { default_home: "/telesale" }), "/telesale"],
    ["a custom role with its own tabs", session(["grp_exec"], "", { effective_tabs: ["finance", "ai"], default_home: "/dashboard" }), "/ai"],
    ["the AI-only server", session(["owner"], "", { surface_mode: "harness" }), "/ai"],
    ["a session without permissions", { authenticated: true, email: "x@example.com", role: "member", roles: ["ward_nurse"] }, "/dashboard"],
  ])("changes nothing for %s", (_who, s, home) => {
    const access = buildAccess(s);
    expect(access.work).toBeUndefined();
    expect(access.home).toBe(home);
  });

  it("changes nothing for a bot-only account", () => {
    const access = buildAccess(session(["ward_nurse"], "", { bot_only_mode: true }));
    expect(access.work).toBeUndefined();
    expect(access.canPath("/today") || access.canPath("/my-work")).toBe(false);
  });
});

const shell = async (s: SessionInfo, width: number, path = "/", landing = false) => {
  Object.assign(nav, { path, to: [] });
  const value = { status: "authenticated" as const, ready: true, signOut: async () => {}, landing, clearLanding: () => {}, session: s };
  const page = <AuthContext.Provider value={value}><AppShell>the page</AppShell></AuthContext.Provider>;
  const ui = await mountAiPage(page, url => json(url.includes("/workflow/") ? { items: [], as_of: "2026-12-20T04:00:00Z" } : { items: [], permissions: [] }),
    () => {
      vi.stubGlobal("location", { pathname: path, search: "", hash: "", hostname: "localhost" });
      vi.stubGlobal("MutationObserver", class { observe() {} disconnect() {} });
      vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
      Object.assign(window, { innerWidth: width });
      localStorage.setItem("obserp:locale", "th");
    });
  const tabs = elements(ui.container).filter(e => e.getAttribute("data-testid")?.startsWith("mobile-tab-"));
  return { ...ui, tabs: tabs.map(e => [e.getAttribute("href"), e.textContent]), text: ui.container.textContent };
};
const of = (who: string) => TABLE.find(([w]) => w === who)![1];

describe("the shell", () => {
  it("shows the phone bar with names: four places and All", async () => {
    expect((await shell(of("ward nurse"), 375, "/my-work")).tabs).toEqual([
      ["/my-work", "งานของฉัน"], ["/ocr", "ใบเสร็จ"], ["/self-service", "ของฉัน"], ["/ai", "ถาม AI"], ["/menu", "ทั้งหมด"]]);
    expect((await shell(of("president"), 375, "/today")).tabs.map(t => t[1])).toEqual(["วันนี้", "งานของฉัน", "ของฉัน", "ถาม AI", "ทั้งหมด"]);
  });

  it.each([["member"], ["fleet_helpdesk"]])("offers %s staff a direct link to their own requests when permitted", async role => {
    const staff = session(role === "member" ? [role] : ["member", role], "", { default_home: "/dashboard" });
    const places = [["/ai", "ถาม AI"], ["/my-work", "งานของฉัน"], ["/erp", "งาน ERP"]];
    expect((await shell(staff, 340, "/ai")).tabs).toEqual([...places, ["/self-service", "ของฉัน"]]);
    const restricted = { ...staff, permissions: staff.permissions!.filter(p => !p.startsWith("leave:")) };
    expect((await shell(restricted, 340, "/ai")).tabs).toEqual(places);
    await shell(staff, 375, "/");
    expect(nav.to).toEqual(["/ai"]);
  });

  it.each([["phone", 375], ["desktop", 1440]])("opens on the role's work on a %s", async (_device, width) => {
    for (const [who, home] of [["ward nurse", "/my-work"], ["president", "/today"], ["HR manager", "/hr"]] as const) {
      await shell(of(who), width);
      expect(nav.to).toEqual([home]);
      await shell(of(who), width, "/ai", true); // just signed in
      expect(nav.to).toEqual([home]);
    }
  });

  it("opens on the role's work over the 3D office too, and still lets them go to the office", async () => {
    Object.assign(nav, { webgl: true, mode: "3d" });
    try {
      await shell(of("president"), 1440);
      expect(nav.to).toEqual(["/today"]);
      const ui = await shell(of("president"), 1440, "/today");
      nav.path = "/"; // the way back to the office
      await act(async () => { Object.assign(ui.win, { innerWidth: 1441 }); ui.win.dispatchEvent(new Event("resize")); });
      expect(nav.to).toEqual([]);
      await shell(session(["member"], "", { default_home: "/dashboard" }), 1440);
      expect(nav.to).toEqual([]); // plain staff stay in the office
    } finally {
      Object.assign(nav, { webgl: false, mode: "2d" });
    }
  });

  it("opens a link to a page where it points", async () => {
    const ui = await shell(of("ward nurse"), 375, "/notes");
    expect(nav.to).toEqual([]);
    expect(ui.text).toContain("the page");
  });
});
