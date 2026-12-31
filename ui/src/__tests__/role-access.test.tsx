import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from "@tanstack/react-router";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { AppShell, commandRoutes, NAV_SECTIONS, visibleNav } from "../components/AppShell";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import KnowledgePage from "../components/ai/KnowledgePage";
import { allowedTabs, buildAccess, ERP_TAB_MODULES, erpHubPaths, HOSPITAL_TAB_MODULES } from "../lib/access";
import { I18nProvider, ROUTES_DICTIONARY, type RouteKey } from "../lib/i18n";
import type { LibraryCategoriesResponse } from "../lib/libraryApi";
import { ClientsPage } from "../routes/commercial";
import { countInProgress } from "../routes/dashboard";
import { REGISTERED_ROUTE_PATHS } from "../router";
import { ExecutiveHome } from "../routes/dashboard";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light", toggleTheme: () => {} }) }));
const webgl = vi.hoisted(() => ({ ok: false }));
vi.mock("../components/three/webgl", () => ({ supportsWebGL2: () => webgl.ok }));
vi.mock("../components/DisplayModeProvider", () => ({
  useDisplayMode: () => ({ preferred: "2d", toggleMode: () => {} }),
}));

const grants = (spec: string) =>
  spec.split(" ").flatMap((item) => {
    const [module, codes] = item.split(":");
    const map: Record<string, string> = { R: "access", C: "create", E: "edit", A: "approve" };
    return [...codes].map((c) => `${module}:${map[c]}`);
  });

const TELESALE: SessionInfo = {
  authenticated: true,
  email: "tele@example.com",
  role: "member",
  roles: ["telesale"],
  permissions: grants("dashboard:R telesale:RCE clients:RCE deals:RCE crm_inbox:R calendar:R assistant:R quotes:RC meetings:R drive:R leave:RCA chat:R"),
  default_home: "/telesale",
  allowed_sites: ["DGH1"],
  allowed_departments: ["SALES"],
};
const CFO: SessionInfo = {
  authenticated: true,
  email: "cfo@example.com",
  roles: ["grp_cfo"],
  permissions: grants(
    "dashboard:R finance:RA hospital_finance:RA expenses:RA doctor_fees:RA mixed_vat:RA claims:RA longstay:RA payroll:RA purchases:RA reports:R audit:R",
  ),
  default_home: "/finance",
};
const OWNER: SessionInfo = { authenticated: true, email: "owner@example.com", role: "owner" };
const LEGACY_MEMBER: SessionInfo = { authenticated: true, email: "m@example.com", role: "member" };

// ถาม AI (#911) is open to every member who may ask the KB, telesales included; /ask and /assistant are now /ai.
// Self-service (item 184): a telesale login files its own leave and reads its own payslips, with or without member.
const TELESALE_PATHS = ["/dashboard", "/meetings", "/ai", "/clients", "/deals", "/crm", "/telesale", "/self-service"];
// A general employee (like the fixture's employee@creamledger.local): own work, the KB and leave.
const EMPLOYEE: SessionInfo = {
  authenticated: true,
  email: "staff@example.com",
  role: "member",
  permissions: [...grants("dashboard:R chat:R notes:RC drive:R meetings:R learn:R leave:RC"), "kb:ask"],
};
// A staff login after 20261231070400: the built-in member role without finance, reports or hr, plus the
// self-service dept_requester binding (the employee sweep's QA employee).
const STAFF: SessionInfo = {
  authenticated: true,
  email: "qa-employee@example.com",
  role: "member",
  roles: ["dept_requester"],
  user_id: "00000000-0000-4000-8000-000000000012",
  permissions: grants(
    "dashboard:R assistant:RC chat:R notes:RC drive:R clients:RCE deals:RCE quotes:RCEA expenses:RCEA purchases:RCEA requisitions:RCEA tickets:RC documents:RC leave:RC planner:R",
  ),
};
const FORBIDDEN_FOR_TELESALE = [
  "/finance", "/payroll", "/hr", "/purchases", "/warehouse", "/erp-suite", "/hospital", "/acl", "/data-factory",
];

async function renderShell(session: SessionInfo, path: string) {
  const mounted: string[] = [];
  const root = createRootRoute({
    component: () => (
      <QueryClientProvider client={new QueryClient()}>
        <I18nProvider>
          <AuthContext.Provider
            value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}
          >
            <AppShell>
              <Outlet />
            </AppShell>
          </AuthContext.Provider>
        </I18nProvider>
      </QueryClientProvider>
    ),
  });
  const children = ["/dashboard", "/payroll", "/finance", "/hospital", "/telesale", "/acl"].map((p) =>
    createRoute({
      getParentRoute: () => root,
      path: p,
      component: () => {
        mounted.push(p);
        return <div data-testid="page-body">{p}</div>;
      },
    }),
  );
  const router = createRouter({
    routeTree: root.addChildren(children),
    history: createMemoryHistory({ initialEntries: [path] }),
  });
  await router.load();
  const html = renderToStaticMarkup(<RouterProvider router={router} />);
  const sidebar = html.slice(html.indexOf('aria-label="Primary navigation"'), html.indexOf("</aside>"));
  const navPaths = [...sidebar.matchAll(/<a [^>]*data-sidebar="menu-button"[^>]*href="([^"]+)"/g)].map((m) => m[1]);
  // Top level: plain links directly under the nav plus the group headers.
  const nav = sidebar.slice(sidebar.indexOf('data-testid="sidebar-nav"'));
  const topLevel = [...nav.matchAll(/<details[^>]*data-nav-group="([^"]+)"/g)].map((m) => m[1]);
  return { html, navPaths, mounted, topLevel };
}

describe("role-aware access model", () => {
  it("keeps only the AI pages on the AI-only (harness) server, home /ai, even for the owner", () => {
    const allowed = ["/ai", "/kb/manage", "/data-factory", "/ocr", "/notes", "/drive", "/remote", "/acl", "/settings", "/menu"];
    const owner = buildAccess({ ...OWNER, surface_mode: "harness" });
    expect(owner.harness).toBe(true);
    expect(owner.home).toBe("/ai");
    expect(allowed.filter((p) => owner.canPath(p))).toEqual(allowed);
    for (const p of ["/", "/dashboard", "/erp", "/finance", "/hospital", "/crm", "/chat", "/meetings", "/learn", "/planner", "/erp-suite", "/3d"]) {
      expect(owner.canPath(p), p).toBe(false);
    }
    expect(["assistant", "notes", "drive", "documents", "ocr"].every((m) => owner.can(m))).toBe(true);
    expect(owner.can("finance")).toBe(false);
    expect(allowedTabs(HOSPITAL_TAB_MODULES, owner)).toEqual([]);
    expect(buildAccess({ ...CFO, surface_mode: "harness" }).home).toBe("/ai");
    expect(buildAccess(OWNER).harness).toBe(false);
  });

  it("offers no 3D office on the harness server, even with WebGL2", async () => {
    webgl.ok = true;
    try {
      expect((await renderShell(OWNER, "/dashboard")).html).toContain('data-testid="display-mode-toggle"');
      expect((await renderShell({ ...OWNER, surface_mode: "harness" }, "/dashboard")).html).not.toContain('data-testid="display-mode-toggle"');
    } finally {
      webgl.ok = false;
    }
  });

  it("requires the Notes grant for a note citation without granting unrelated subpaths", () => {
    const path = "/notes/457aa1e7-71a3-4077-93c9-47709040d627";
    const reader = buildAccess({ role: "member", permissions: ["notes:access"] });
    expect(reader.canPath(path)).toBe(true);
    expect(reader.canPath(path + "/edit")).toBe(false);
    expect(buildAccess({ role: "member", permissions: ["assistant:access"] }).canPath(path)).toBe(false);
  });

  it("uses scoped publication admission for Documents without granting Drive or Assistant", () => {
    const session = { role: "member", roles: ["acct_manager"], permissions: ["finance:access"] };
    const reader = buildAccess({ ...session, has_published_documents: true });
    expect(reader.canPath("/drive?publication=example")).toBe(true);
    expect(commandRoutes("Documents", reader)).toContain("drive");
    expect(reader.can("drive")).toBe(false);
    expect(reader.canPath("/assistant")).toBe(false);
    expect(buildAccess(session).canPath("/drive")).toBe(false);
    expect(buildAccess({ ...session, permissions: ["drive:access"] }).canPath("/drive")).toBe(true);
  });

  it("opens ถาม AI with kb:ask and KB management only with a KB management capability", () => {
    const employee = buildAccess({ role: "member", permissions: ["kb:ask", "kb:read"] });
    expect(employee.canPath("/ask")).toBe(true);
    expect(employee.canPath("/ai")).toBe(true);
    expect(employee.canPath("/assistant")).toBe(true); // the old route is an alias of the one AI chat
    expect(employee.can("assistant")).toBe(false); // so ERP mode stays off for this user
    expect(employee.canPath("/kb/manage")).toBe(false);
    expect(buildAccess({ role: "member", permissions: ["dashboard:access"] }).canPath("/ask")).toBe(false);
    expect(buildAccess({ role: "member", permissions: ["kb:ask", "kb:audit"] }).canPath("/kb/manage")).toBe(true);
    expect(buildAccess(OWNER).canPath("/kb/manage")).toBe(true);
  });

  it("keeps pre-RBAC behaviour when the session has no permissions yet", () => {
    const legacy = buildAccess(LEGACY_MEMBER);
    expect(legacy.legacy).toBe(true);
    expect(legacy.canPath("/payroll")).toBe(true);
    expect(legacy.canPath("/data-factory")).toBe(true);
    expect(legacy.canPath("/acl")).toBe(false);
    expect(legacy.home).toBe("/dashboard");
    expect(buildAccess(OWNER).canPath("/acl")).toBe(true);
  });

  it("lands each role on its default home, falling back when that page is forbidden", () => {
    expect(buildAccess(TELESALE).home).toBe("/telesale");
    expect(buildAccess({ ...CFO, roles: ["finance_viewer"] }).home).toBe("/finance");
    expect(buildAccess(CFO).home).toBe("/today"); // a leader's own start, lib/roleHome.ts
    expect(buildAccess({ ...TELESALE, default_home: "/payroll" }).home).toBe("/dashboard");
  });

  it("hides hospital modules, routes, search entries and desk access unless session.hospital is true", () => {
    const ownerOff = buildAccess(OWNER);
    expect(ownerOff.hospital).toBe(false);
    for (const p of ["/hospital", "/clinic", "/clinic-charts"]) {
      expect(ownerOff.canPath(p), p).toBe(false);
    }
    expect(allowedTabs(HOSPITAL_TAB_MODULES, ownerOff)).toEqual([]);
    expect(ownerOff.desk).toBe(false);
    expect(commandRoutes("Hospital", ownerOff, true)).toEqual([]);
    const ownerOn = buildAccess({ ...OWNER, hospital: true });
    expect(ownerOn.hospital).toBe(true);
    for (const p of ["/hospital", "/clinic", "/clinic-charts"]) {
      expect(ownerOn.canPath(p), p).toBe(true);
    }
    expect(allowedTabs(HOSPITAL_TAB_MODULES, ownerOn)).toEqual(["tieout", "df", "vat", "pharmacy", "longstay"]);
  });

  it("filters ERP Suite and hospital tabs by module", () => {
    expect(allowedTabs(HOSPITAL_TAB_MODULES, buildAccess(TELESALE))).toEqual([]);
    expect(buildAccess(TELESALE).canPath("/erp-suite")).toBe(false);
    expect(allowedTabs(HOSPITAL_TAB_MODULES, buildAccess(CFO))).toEqual([]);
    expect(allowedTabs(HOSPITAL_TAB_MODULES, buildAccess({ ...CFO, hospital: true }))).toEqual(["tieout", "df", "vat", "longstay"]);
    expect(allowedTabs(ERP_TAB_MODULES, buildAccess(CFO))).toEqual(["accounting", "supply", "hr"]);
    expect(allowedTabs(ERP_TAB_MODULES, buildAccess(OWNER))).toEqual(["accounting", "supply", "ops", "hr"]);
  });

  it("refuses an unregistered default home and requires module access for actions", () => {
    expect(buildAccess({ ...CFO, roles: ["finance_viewer"], default_home: "//other.example" }).home).toBe("/dashboard");
    expect(buildAccess({ ...CFO, permissions: ["finance:create"] }).can("finance", "create")).toBe(false);
  });

  it("keeps independent roles when telesale has a second assignment", () => {
    expect(buildAccess({ ...TELESALE, roles: ["telesale", "hr_manager"], permissions: [...TELESALE.permissions!, "hr:access", "hr:edit"] }).canPath("/hr")).toBe(true);
  });

  it("offers the employee directory only to callers its route answers", () => {
    // GET /api/v2/ops/hr refuses hr:access alone (accountant, credentialing), staff and a team lead with 403.
    const session = (roles: string[], spec: string): SessionInfo => ({ authenticated: true, email: "x@example.com", role: "member", roles, permissions: grants(spec) });
    for (const refused of [
      session(["accountant"], "dashboard:R finance:RCEA hr:R payroll:R"),
      session(["credentialing"], "dashboard:R credentialing:RCE hr:R"),
      session(["member"], "dashboard:R leave:RC"),
      session(["dept_manager"], "dashboard:R leave:RA"),
    ]) {
      const access = buildAccess(refused);
      expect(access.canPath("/hr")).toBe(false);
      expect(erpHubPaths(access)).not.toContain("/hr");
      expect(commandRoutes("", access)).not.toContain("hr");
    }
    for (const allowed of [session(["hr"], "hr:RCEA"), session(["hr_manager"], "hr:RCEA leave:RCEA")]) {
      expect(buildAccess(allowed).canPath("/hr")).toBe(true);
      expect(erpHubPaths(buildAccess(allowed))).toContain("/hr");
    }
    expect(buildAccess(OWNER).canPath("/hr")).toBe(true);
  });

  it("includes all permitted destinations in mobile search", () => {
    expect(commandRoutes("Telesale", buildAccess(TELESALE), true)).toContain("telesale");
    expect(commandRoutes("ERP Suite", buildAccess(CFO), true)).toContain("erp-suite");
    expect(commandRoutes("Hospital", buildAccess(CFO), true)).not.toContain("hospital");
    expect(commandRoutes("Hospital", buildAccess({ ...CFO, hospital: true }), true)).toContain("hospital");
  });

  it("opens self-service for an internal auditor without granting a write", () => {
    const auditor = buildAccess({ roles: ["internal_audit"], permissions: grants("audit:R expenses:R finance:R") });
    expect(auditor.auditor).toBe(true);
    expect(auditor.canPath("/self-service")).toBe(true);
    expect(auditor.can("expenses", "create")).toBe(false);
    expect(auditor.can("leave", "create")).toBe(false);
    expect(buildAccess(TELESALE).auditor).toBe(false);
  });

  it("checks actions, not just access", () => {
    const cfo = buildAccess(CFO);
    expect(cfo.can("finance", "approve")).toBe(true);
    expect(cfo.canPath("/requisitions")).toBe(true);
    expect(buildAccess({ permissions: [] }).canPath("/Payroll/")).toBe(false);
    expect(cfo.can("finance", "create")).toBe(false);
    expect(buildAccess(TELESALE).can("clients", "create")).toBe(true);
  });
});

describe("AppShell navigation per role", () => {
  it("opens the platform landing and ACL page without granting finance or owner access", async () => {
    const operator = { authenticated: true, role: "member", roles: ["technology_ops"], permissions: [] };
    const access = buildAccess(operator);
    expect(access.full).toBe(false);
    expect(access.can("finance")).toBe(false);
    expect(access.canPath("/remote")).toBe(false);
    for (const path of ["/dashboard", "/acl"]) {
      const { navPaths, mounted } = await renderShell(operator, path);
      expect(navPaths).toContain(path);
      expect(commandRoutes(path.slice(1), access)).toContain(path.slice(1));
      expect(mounted).toEqual([path]);
    }
  });

  it("shows a telesale only Dashboard, Telesale, Clients, Deals, CRM, Calendar, Assistant and own self-service", async () => {
    const { navPaths, html } = await renderShell(TELESALE, "/telesale");
    // Clients is also a team shortcut, so count each destination once.
    expect([...new Set([...navPaths, ...erpHubPaths(buildAccess(TELESALE))])].sort()).toEqual([...TELESALE_PATHS, "/erp"].sort());
    for (const p of FORBIDDEN_FOR_TELESALE) expect(html).not.toContain(`href="${p}"`);
  });

  it("finds nothing for Payroll in Cmd+K as telesale, but does for the owner", () => {
    expect(commandRoutes("Payroll", buildAccess(TELESALE))).toEqual([]);
    expect(commandRoutes("payroll", buildAccess(TELESALE))).toEqual([]);
    expect(commandRoutes("Payroll", buildAccess(OWNER))).toEqual(["payroll"]);
    expect(commandRoutes("", buildAccess(TELESALE))).not.toContain("finance");
  });

  it("shows a Thai no-access page for /payroll as telesale and never mounts the page", async () => {
    const { html, mounted } = await renderShell(TELESALE, "/payroll");
    expect(html).toContain('data-testid="no-access"');
    // The title once, then one Thai line that says what to do instead of repeating it in two languages.
    expect(html.split("ไม่มีสิทธิ์เข้าถึงหน้านี้")).toHaveLength(2);
    expect(html).toContain("ติดต่อผู้ดูแลระบบหากต้องใช้งาน");
    expect(html).not.toContain("You do not have access to this page");
    expect(mounted).toEqual([]);
  });

  it("shows grp_cfo finance and hospital (when enabled) but not telesale or ACL", async () => {
    const cfoHosp = { ...CFO, hospital: true };
    const { navPaths } = await renderShell(cfoHosp, "/finance");
    expect(navPaths).toContain("/erp");
    const reachable = [...navPaths, ...erpHubPaths(buildAccess(cfoHosp))];
    expect(reachable).toEqual(expect.arrayContaining(["/finance", "/hospital", "/erp-suite", "/payroll", "/purchases"]));
    expect(reachable).not.toContain("/telesale");
    expect(reachable).not.toContain("/acl");
    const page = await renderShell(cfoHosp, "/hospital");
    expect(page.mounted).toEqual(["/hospital"]);
    expect(erpHubPaths(buildAccess(CFO))).not.toContain("/hospital");
  });

  it("offers Data Factory as its own direct link precisely when the session can open it", () => {
    for (const session of [OWNER, { ...OWNER, role: "admin" }, EMPLOYEE, STAFF, TELESALE]) {
      const access = buildAccess(session);
      const sections = visibleNav(access, true);
      expect(sections.some((s) => s.id === "data-factory" && s.link === "data-factory")).toBe(access.canPath("/data-factory"));
      expect(sections.flatMap((s) => s.items)).not.toContain("data-factory");
      expect(commandRoutes("โรงงานข้อมูล", access).includes("data-factory")).toBe(access.canPath("/data-factory"));
    }
  });

  it("renders RLS Data Library without 4-card launcher, hides admin controls from employees, and hides ERP shelves in harness mode", async () => {
    const seedLibrary: LibraryCategoriesResponse = {
      categories: [
        {
          id: "sop_policies",
          title_th: "นโยบายและคู่มือปฏิบัติงาน",
          title_en: "SOP & Policies",
          description_th: "บทความ คู่มือ และระเบียบปฏิบัติขององค์กร",
          description_en: "Knowledge base articles and standard operating procedures",
          total_sources: 2,
          embedded_sources: 2,
          vector_coverage_pct: 100,
          acl_badge: "role_department",
          acl_label_th: "กรองตามบทบาทและแผนก",
          acl_label_en: "Role & department RLS",
          locked: false,
          items: [
            {
              id: "11111111-1111-4111-8111-111111111101",
              node_id: "kb_article:11111111-1111-4111-8111-111111111101",
              kind: "kb_article",
              title: "Annual Leave SOP",
              category: "sop_policies",
              subcategory: "HR",
              acl_badge: "general",
              embedded: true,
              chunk_count: 2,
              updated_at: "2026-12-10T10:00:00Z",
            },
          ],
        },
        {
          id: "erp_entities",
          title_th: "ข้อมูลเอนทิตีระบบ ERP",
          title_en: "ERP Knowledge Entities",
          description_th: "ใบแจ้งหนี้ ใบเสนอราคา ใบสั่งซื้อ และชุดนำเข้า",
          description_en: "Invoices, quotes, purchase orders, and data runs",
          total_sources: 1,
          embedded_sources: 1,
          vector_coverage_pct: 100,
          acl_badge: "module_scoped",
          acl_label_th: "ตามสิทธิ์โมดูล ERP",
          acl_label_en: "ERP module RLS",
          locked: false,
          items: [],
        },
      ],
      summary: { total_sources: 3, embedded_sources: 3, vector_coverage_pct: 100, can_edit_links: true, surface_mode: "full" },
    };
    async function renderLibrary(session: SessionInfo) {
      const qc = new QueryClient();
      qc.setQueryData(["library", "categories"], seedLibrary);
      const root = createRootRoute({
        component: () => (
          <QueryClientProvider client={qc}>
            <I18nProvider>
              <AuthContext.Provider value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}>
                <KnowledgePage />
              </AuthContext.Provider>
            </I18nProvider>
          </QueryClientProvider>
        ),
      });
      const router = createRouter({ routeTree: root, history: createMemoryHistory({ initialEntries: ["/"] }) });
      await router.load();
      const html = renderToStaticMarkup(<RouterProvider router={router} />);
      expect(html.match(/<h1 /g)).toHaveLength(1);
      expect(html).not.toContain('data-testid="factory-pipelines"');
      return html;
    }

    const ownerHtml = await renderLibrary(OWNER);
    expect(ownerHtml).not.toMatch(/hospital|โรงพยาบาล/i);
    expect(ownerHtml).toContain('data-testid="library-tab-bookshelf"');
    expect(ownerHtml).toContain('data-testid="library-tab-graph"');
    expect(ownerHtml).toContain('data-testid="library-shelf-card-sop_policies"');
    expect(ownerHtml).toContain('data-testid="library-shelf-card-erp_entities"');
    expect(ownerHtml).toContain('data-testid="library-upload-toggle"');
    expect(ownerHtml).toContain('data-testid="knowledge-advanced"');

    const harnessHtml = await renderLibrary({ ...OWNER, surface_mode: "harness" });
    expect(harnessHtml).toContain('data-testid="library-shelf-card-sop_policies"');
    expect(harnessHtml).not.toContain('data-testid="library-shelf-card-erp_entities"');

    const empHtml = await renderLibrary(EMPLOYEE);
    expect(empHtml).toContain('data-testid="library-tab-bookshelf"');
    expect(empHtml).toContain('data-testid="library-tab-graph"');
    expect(empHtml).toContain('data-testid="knowledge-search"');
    expect(empHtml).not.toContain('data-testid="library-upload-toggle"');
    expect(empHtml).not.toContain('data-testid="knowledge-drop"');
    expect(empHtml).not.toContain('data-testid="knowledge-advanced"');
  });

  it("shows the owner everything through at most 5 top-level entries", async () => {
    const ownerHosp = { ...OWNER, hospital: true };
    const { navPaths, mounted, topLevel } = await renderShell(ownerHosp, "/payroll");
    const reachable = [...navPaths, ...erpHubPaths(buildAccess(ownerHosp))];
    for (const p of [...TELESALE_PATHS, ...FORBIDDEN_FOR_TELESALE, "/studio", "/settings"]) expect(reachable).toContain(p);
    expect(erpHubPaths(buildAccess(OWNER))).not.toContain("/hospital");
    expect(mounted).toEqual(["/payroll"]);
    expect(NAV_SECTIONS.map((s) => s.id)).toEqual(["hq", "data-factory", "erp", "finance", "team"]);
    expect(topLevel).toEqual(["hq", "finance", "team"]);
    expect(navPaths).not.toContain("/ask");
    const finance = await renderShell(OWNER, "/finance");
    expect(finance.navPaths).toEqual(expect.arrayContaining(["/finance", "/expenses", "/ocr"]));
    expect(navPaths).not.toContain("/finance");
  });

  it("keeps OCR in search without giving document readers a finance module", () => {
    const reader = buildAccess({ role: "member", permissions: grants("dashboard:R documents:R") });
    expect(visibleNav(reader, false).map((s) => s.id)).not.toContain("finance");
    expect(visibleNav(reader, false).map((s) => s.id)).toEqual(["hq", "erp"]);
    expect(commandRoutes("ocr", reader)).toContain("ocr");
  });

  it("gives a general employee a short menu of only what they may open", async () => {
    const { navPaths, topLevel, html } = await renderShell(EMPLOYEE, "/dashboard");
    expect([...navPaths].sort()).toEqual(["/ai", "/chat", "/dashboard", "/drive", "/erp", "/learn", "/meetings", "/notes", "/self-service"]);
    expect(topLevel).toEqual(["hq", "team"]);
    for (const p of ["/finance", "/payroll", "/settings", "/acl", "/data-factory", "/hospital", "/remote"]) expect(html).not.toContain(`href="${p}"`);
  });

  it("closes company finance, reports and HR administration to staff with the Thai no-access page", async () => {
    const access = buildAccess(STAFF);
    for (const p of ["/finance", "/withholding", "/close", "/reports", "/hr"]) expect(access.canPath(p)).toBe(false);
    for (const p of ["/dashboard", "/expenses", "/requisitions", "/planner", "/quotes", "/self-service"]) expect(access.canPath(p)).toBe(true);
    // The quote page's "สร้างใบแจ้งหนี้" and the dashboard's finance figures follow these.
    expect(access.can("finance", "create")).toBe(false);
    const { html, mounted, navPaths } = await renderShell(STAFF, "/finance");
    expect(html).toContain('data-testid="no-access"');
    expect(html).toContain("ไม่มีสิทธิ์เข้าถึงหน้านี้");
    expect(mounted).toEqual([]);
    for (const p of ["/finance", "/withholding", "/close", "/reports", "/hr"]) expect(navPaths).not.toContain(p);
  });

  it("counts a staff member's own open requests, not the company's queue", () => {
    const me = STAFF.user_id;
    const rows = [
      { status: "draft", requested_by: me },
      { status: "submitted", requested_by: me },
      { status: "approved", requested_by: me },
      { status: "submitted", requested_by: "someone-else" },
    ];
    expect(countInProgress(rows, me)).toBe(2);
    expect(countInProgress(rows)).toBe(3);
    expect(countInProgress(undefined, me)).toBe(0);
  });

  it("drops groups with no permitted page and keeps every page reachable from the menu or Cmd+K", () => {
    const sections = visibleNav(buildAccess(TELESALE), false);
    expect(sections.map((s) => s.id)).toEqual(["hq", "erp", "team"]);
    // Base employees can open /erp for their permitted workspace tiles (/self-service, /drive, /meetings, /reminders).
    expect(visibleNav(buildAccess(EMPLOYEE), false).map((s) => s.id)).toEqual(["hq", "erp", "team"]);
    expect(buildAccess(EMPLOYEE).canPath("/erp")).toBe(true);
    // A user with zero permissions still cannot open /erp.
    expect(buildAccess({ role: "member", permissions: [] }).canPath("/erp")).toBe(false);
    const owner = buildAccess(OWNER);
    const hub = erpHubPaths(owner).map((p) => p.slice(1));
    const inMenu = new Set([...visibleNav(owner, true).flatMap((s) => (s.link ? [s.link] : s.items)), ...hub]);
    const missing = commandRoutes("", owner).filter((key) => !inMenu.has(key));
    // Every command route (including reminders and kb/manage) is now reachable from the menu or ERP hub.
    expect(missing).toEqual([]);
  });

  it("finds every page in Cmd+K by its Thai and its English name", () => {
    const owner = buildAccess({ ...OWNER, hospital: true });
    // /menu is the phone's own list of every page, the job Cmd+K does on the desktop.
    const pages = REGISTERED_ROUTE_PATHS.filter((p) => p !== "/" && p !== "/kb/manage" && p !== "/menu").map((p) => p.slice(1) as RouteKey);
    for (const key of pages) {
      expect(ROUTES_DICTIONARY[key], key).toBeDefined();
      expect(commandRoutes(ROUTES_DICTIONARY[key].th, owner), key).toContain(key);
      expect(commandRoutes(ROUTES_DICTIONARY[key].en, owner), key).toContain(key);
    }
    const ownerOff = buildAccess(OWNER);
    for (const key of ["hospital", "clinic", "clinic-charts"] as const) {
      expect(commandRoutes(ROUTES_DICTIONARY[key].th, ownerOff), key).not.toContain(key);
      expect(commandRoutes(ROUTES_DICTIONARY[key].en, ownerOff), key).not.toContain(key);
    }
  });

  it("renders ค่าใช้จ่ายรออนุมัติ on the home KPI tile from pending_expense_claims_satang matching submitted claims", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
    const submittedClaims = [
      { id: "c1", status: "submitted", net_satang: 215_000 },
      { id: "c2", status: "submitted", net_satang: 31_000 },
      { id: "c3", status: "submitted", net_satang: 105_000 },
      { id: "c4", status: "submitted", net_satang: 120_000 },
      { id: "c5", status: "submitted", net_satang: 212_000 },
    ];
    const submittedSum = submittedClaims.reduce((sum, item) => sum + item.net_satang, 0);
    qc.setQueryData(["finance", "overview"], { snapshot: { pending_expense_claims_satang: submittedSum } });
    qc.setQueryData(["module", "/api/v2/finance/expenses"], { items: submittedClaims });

    const root = createRootRoute({
      component: () => (
        <QueryClientProvider client={qc}>
          <I18nProvider>
            <AuthContext.Provider
              value={{ status: "authenticated", ready: true, session: CFO, signOut: async () => {}, landing: false, clearLanding: () => {} }}
            >
              <Outlet />
            </AuthContext.Provider>
          </I18nProvider>
        </QueryClientProvider>
      ),
    });
    const routes = [
      createRoute({ getParentRoute: () => root, path: "/dashboard", component: ExecutiveHome }),
      ...["/expenses", "/finance", "/deals", "/ai"].map((p) =>
        createRoute({ getParentRoute: () => root, path: p, component: () => <div /> }),
      ),
    ];
    const router = createRouter({
      routeTree: root.addChildren(routes),
      history: createMemoryHistory({ initialEntries: ["/dashboard"] }),
    });
    await router.load();
    const html = renderToStaticMarkup(<RouterProvider router={router} />);
    const tile = html.slice(html.indexOf('data-testid="kpi-claims"'));
    const cardHtml = tile.slice(0, tile.indexOf("</a>"));
    expect(cardHtml).toContain("ค่าใช้จ่ายรออนุมัติ");
    expect(cardHtml).toContain("฿6,830");
  });

  it("keeps ordinary staff out of CRM pages while sales roles and combined holders keep them", async () => {
    const memberOnly: SessionInfo = {
      authenticated: true,
      email: "staff@example.com",
      role: "member",
      roles: ["member"],
      permissions: [...grants("dashboard:R chat:R notes:R drive:R meetings:R expenses:RCE requisitions:RCE"), "kb:ask", "kb:read"],
    };
    const memberAccess = buildAccess(memberOnly);
    for (const crmPath of ["/clients", "/crm", "/deals", "/telesale"]) {
      expect(memberAccess.canPath(crmPath)).toBe(false);
    }
    const { html, mounted } = await renderShell(memberOnly, "/telesale");
    expect(html).toContain('data-testid="no-access"');
    expect(mounted).toEqual([]);

    const salesSession: SessionInfo = {
      authenticated: true,
      email: "sales@example.com",
      role: "member",
      roles: ["member", "sales"],
      permissions: grants("dashboard:R clients:RCE crm_inbox:RC deals:RCE quotes:RCE telesale:RC products:R"),
    };
    const salesAccess = buildAccess(salesSession);
    expect(salesAccess.canPath("/clients")).toBe(true);
    expect(salesAccess.canPath("/crm")).toBe(true);
    expect(salesAccess.canPath("/deals")).toBe(true);
    expect(salesAccess.canPath("/telesale")).toBe(true);

    const crmMgr = buildAccess({
      role: "member",
      roles: ["crm_manager"],
      permissions: grants("dashboard:R crm_inbox:RCEA clients:RCEA deals:RCEA telesale:RCEA"),
    });
    for (const crmPath of ["/clients", "/crm", "/deals", "/telesale"]) {
      expect(crmMgr.canPath(crmPath)).toBe(true);
    }
  });
});

// Owner decision 2026-12-06: customer lifetime value on /clients is for the owner and admins alone; the client
// list API leaves it out for every other role and the page hides the column.
describe("client lifetime value", () => {
  const renderClients = (session: SessionInfo) =>
    renderToStaticMarkup(
      <QueryClientProvider client={new QueryClient()}>
        <I18nProvider>
          <AuthContext.Provider
            value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} }}
          >
            <ClientsPage />
          </AuthContext.Provider>
        </I18nProvider>
      </QueryClientProvider>,
    );

  it("shows the column to the owner and admins, not to staff or sales", () => {
    const column = /Lifetime Value|ยอดซื้อสะสม/;
    expect(renderClients(OWNER)).toMatch(column);
    expect(renderClients({ ...STAFF, roles: ["dept_requester", "admin"] })).toMatch(column);
    for (const session of [STAFF, TELESALE]) {
      const html = renderClients(session);
      expect(html).toContain('id="title-clients"');
      expect(html).not.toMatch(column);
    }
  });
});

// 20261231098820 (option a): leave:approve on the base member role adds no menu, page or approval entry. Deciding happens
// only through the assigned-manager leave commands, so a member with nobody to decide for sees the same shell.
describe("member leave approval key", () => {
  const member = (extra: string): SessionInfo => ({
    authenticated: true,
    email: "staff@example.com",
    role: "member",
    roles: ["member"],
    permissions: grants(`dashboard:R calendar:R assistant:R chat:R drive:R meetings:R notes:R tickets:RC work:RC expenses:RC requisitions:RC leave:RC${extra}`),
    default_home: "/dashboard",
    allowed_sites: [],
    allowed_departments: [],
  });
  it("shows a member with no reports no new nav, command, hub or approval entry", () => {
    const without = buildAccess(member(""));
    const withApprove = buildAccess(member(" leave:A"));
    expect(withApprove.can("leave", "approve")).toBe(true);
    expect(visibleNav(withApprove, false)).toEqual(visibleNav(without, false));
    expect(commandRoutes("", withApprove)).toEqual(commandRoutes("", without));
    expect(erpHubPaths(withApprove)).toEqual(erpHubPaths(without));
    expect(withApprove.canPath("/hr")).toBe(false);
    // The dashboard approval tiles open on these approve keys only (routes/dashboard.tsx).
    expect(withApprove.canAny(["expenses", "purchases", "finance", "requisitions"], "approve")).toBe(false);
  });
});
