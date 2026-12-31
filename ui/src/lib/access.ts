// Role-aware UI access. The server stays authoritative; this only hides what the session says the user cannot use.

import { LEADERS, roleHome, type RoleHome } from "./roleHome";

export type AccessAction = "access" | "create" | "edit" | "approve" | "delete";

/** Session access contract fields from GET /api/auth/session (all optional until the backend sends them). */
export interface AccessSession {
  bot_only_mode?: boolean;
  effective_tabs?: string[];
  role?: string;
  roles?: string[];
  permissions?: string[];
  approval_limit_satang?: number;
  default_home?: string;
  allowed_sites?: string[];
  allowed_departments?: string[];
  has_published_documents?: boolean;
  /** "harness": the AI-only server; ERP, hospital and CRM screens are hidden (the server blocks their APIs). */
  surface_mode?: "full" | "harness";
  /** True only when the owner enabled the hospital module (`obserp-cli configure-hospital on`). */
  hospital?: boolean;
}

const ADMIN_ROLES = new Set(["owner", "admin"]);
// Pseudo-modules: owner/admin only, and system pages that technology_ops also runs.
const ADMIN_ONLY = "@admin";
const PLATFORM = "@platform";
// The AI-only (harness) server keeps these modules and pages; home is /ai.
const HARNESS_MODULES = new Set(["assistant", "notes", "drive", "documents", "ocr", ADMIN_ONLY, PLATFORM]);
const HARNESS_PATHS = new Set(["/ai", "/kb/manage", "/data-factory", "/ocr", "/notes", "/drive", "/remote", "/acl", "/settings", "/menu"]);
// Hospital-only modules and routes stay hidden until the server reports hospital: true.
const HOSPITAL_MODULES = new Set(["hospital_finance", "doctor_fees", "mixed_vat", "pharmacy_stock", "longstay", "clinic", "records"]);
export const HOSPITAL_PATHS = new Set(["/hospital", "/clinic", "/clinic-charts"]);

export const HOSPITAL_TAB_MODULES = {
  tieout: ["hospital_finance"],
  df: ["doctor_fees"],
  vat: ["mixed_vat"],
  pharmacy: ["pharmacy_stock"],
  longstay: ["longstay"],
} as const satisfies Record<string, readonly string[]>;

export const ERP_TAB_MODULES = {
  accounting: ["finance"],
  supply: ["purchases", "inventory", "finance"],
  ops: ["cmms", "fleet", "manufacturing", "projects", "tickets"],
  hr: ["hr", "payroll", "dms", "credentialing", "rosters", "subscriptions"],
} as const satisfies Record<string, readonly string[]>;

const flat = (tabs: Record<string, readonly string[]>) => Object.values(tabs).flat();

/** Route path -> module keys that open it (any one is enough). */
const KB_MANAGE_CAPABILITIES = ["kb:author", "kb:publish", "kb:admin", "kb:audit"];

export const ROUTE_MODULES: Record<string, readonly string[]> = {
  "/dashboard": ["dashboard"],
  "/chat": ["chat"],
  "/notes": ["notes"],
  "/drive": ["drive"],
  "/meetings": ["meetings", "calendar"],
  "/learn": ["learn"],
  "/reminders": ["assistant"],
  // By role, not module (canPath below), as public.workflow_today decides.
  "/today": [],
  "/my-work": ["work"],
  "/workflows": ["workflows"],
  "/ai": ["assistant"],
  "/remote": [ADMIN_ONLY],
  "/data-factory": [PLATFORM],
  "/kb/manage": [],
  "/ocr": ["documents", "ocr"],
  // The ERP hub: open when the user may open one of its pages (canPath below).
  "/erp": [],
  "/clients": ["clients"],
  "/deals": ["deals"],
  "/crm": ["crm_inbox"],
  "/telesale": ["telesale"],
  "/pos": ["pos"],
  "/appointments": ["appointments"],
  "/clinic": ["clinic"],
  "/clinic-charts": ["records"],
  "/hospital": flat(HOSPITAL_TAB_MODULES),
  "/erp-suite": flat(ERP_TAB_MODULES),
  "/studio": [PLATFORM],
  "/finance": ["finance"],
  "/quotes": ["quotes"],
  "/purchases": ["purchases"],
  "/vendors": ["vendors"],
  "/expenses": ["expenses"],
  "/withholding": ["finance", "doctor_fees"],
  "/close": ["finance"],
  "/self-service": ["leave"],
  "/reports": ["reports"],
  "/inventory": ["inventory"],
  "/products": ["products"],
  "/warehouse": ["inventory"],
  "/requisitions": ["requisitions"],
  "/hr": ["hr"],
  "/payroll": ["payroll"],
  "/org-chart": ["organization"],
  "/planner": ["planner"],
  "/acl": [ADMIN_ONLY],
  // Workspace brand and ops settings; theme, language and display mode stay in the top bar for everyone.
  "/settings": [PLATFORM],
};

export interface Access {
  /** Explicit destinations override the legacy navigation defaults. */
  customTabs?: string[];
  /** owner/admin: everything. */
  full: boolean;
  /** No permissions[] from the server yet: keep the pre-RBAC behaviour (all but admin-only pages). */
  legacy: boolean;
  can: (module: string, action?: AccessAction) => boolean;
  canAny: (modules: readonly string[], action?: AccessAction) => boolean;
  canPath: (path: string) => boolean;
  /** The session's own role grant (module:action), with no owner/admin bypass: for checks that also skip it on the server. */
  holds: (permission: string) => boolean;
  /** owner/admin, or the desk role: the only sessions the desk queue answers (others get 403 without a desk shift). */
  desk: boolean;
  /** internal_audit: no write grant, but files and reads their own leave and expense in self-service. */
  auditor: boolean;
  /** The AI-only server (session surface_mode "harness"). */
  harness: boolean;
  /** Whether the owner enabled the hospital module on this server. */
  hospital: boolean;
  home: string;
  /** The start and phone bar of a role that has its own (lib/roleHome.ts); undefined keeps the general ones. */
  work?: RoleHome;
}

/** A cited note belongs to the Notes module, and one expense claim to Expenses. */
export function workspacePagePath(pathname: string) {
  return /^(\/notes|\/expenses)\/[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}\/?$/i.exec(pathname)?.[1].toLowerCase() ?? pathname;
}

/**
 * The ERP hub (/erp) organizes all workspace and ERP routes across 5 domain groups.
 * Base staff (e.g. qa-employee, dept_requester) always see their permitted subset.
 */
export const ERP_HUB_GROUPS = [
  {
    id: "my_work",
    th: "งานของฉันและเอกสาร",
    en: "My work & workspace",
    paths: ["/today", "/dashboard", "/my-work", "/self-service", "/reminders", "/drive", "/meetings", "/chat", "/notes", "/learn", "/ai", "/ocr"],
  },
  {
    id: "commercial",
    th: "ขาย ลูกค้า และคลินิก",
    en: "Commercial & clinic",
    paths: ["/clients", "/deals", "/crm", "/telesale", "/pos", "/quotes", "/appointments", "/clinic"],
  },
  {
    id: "finance",
    th: "การเงินและบัญชี",
    en: "Finance & accounting",
    paths: ["/finance", "/withholding", "/close", "/expenses", "/reports"],
  },
  {
    id: "supply_ops",
    th: "จัดซื้อ คลัง และปฏิบัติการ",
    en: "Supply & operations",
    paths: ["/requisitions", "/purchases", "/vendors", "/inventory", "/products", "/warehouse", "/erp-suite", "/planner"],
  },
  {
    id: "hr_hospital_admin",
    th: "บุคลากร โรงพยาบาล และระบบ",
    en: "HR, hospital & admin",
    paths: ["/hr", "/payroll", "/org-chart", "/hospital", "/clinic-charts", "/workflows", "/studio", "/data-factory", "/kb/manage", "/acl", "/remote", "/settings"],
  },
] as const;

export interface ErpHubDeepLink {
  readonly id: string;
  readonly group: (typeof ERP_HUB_GROUPS)[number]["id"];
  readonly to: "/erp-suite" | "/hospital";
  readonly tab: string;
  readonly modules: readonly string[];
  readonly th: string;
  readonly en: string;
  readonly descTh: string;
  readonly descEn: string;
}

/** Explicit deep-link cards for /erp-suite and /hospital sub-modules. */
export const ERP_HUB_DEEP_LINKS: readonly ErpHubDeepLink[] = [
  { id: "suite-accounting", group: "finance", to: "/erp-suite", tab: "accounting", modules: ERP_TAB_MODULES.accounting, th: "ERP บัญชีและสินทรัพย์ถาวร", en: "ERP Accounting & Fixed Assets", descTh: "ผังบัญชี งบทดลอง กระทบยอดธนาคาร ค่าเสื่อมราคา", descEn: "Chart of accounts, trial balance, bank reconciliation & assets" },
  { id: "suite-supply", group: "supply_ops", to: "/erp-suite", tab: "supply", modules: ERP_TAB_MODULES.supply, th: "ERP ซัพพลายเชนและ FEFO", en: "ERP Supply Chain & FEFO", descTh: "เบิกจ่ายตามวันหมดอายุ ตรวจสอบล็อต และ 3-way match", descEn: "FEFO stock issue, lot recall trace & 3-way bill match" },
  { id: "suite-ops", group: "supply_ops", to: "/erp-suite", tab: "ops", modules: ERP_TAB_MODULES.ops, th: "ERP ปฏิบัติการ CMMS & Helpdesk", en: "ERP Operations, CMMS & Helpdesk", descTh: "ใบสั่งซ่อมบำรุง ทิกเก็ต SLA โปรเจกต์ และยานพาหนะ", descEn: "CMMS work orders, SLA tickets, projects & fleet" },
  { id: "suite-hr", group: "hr_hospital_admin", to: "/erp-suite", tab: "hr", modules: ERP_TAB_MODULES.hr, th: "ERP บุคคล เงินเดือน และ DMS", en: "ERP HR, Payroll 2026 & DMS", descTh: "สิทธิลา พ.ร.บ. คุ้มครองแรงงาน ปกส. 2569 ตารางเวร และ SOP", descEn: "Thai LPA leave, 2026 SSO payroll, shift rosters & DMS SOPs" },
  { id: "hosp-tieout", group: "hr_hospital_admin", to: "/hospital", tab: "tieout", modules: HOSPITAL_TAB_MODULES.tieout, th: "กระทบยอด HIS กับ GL", en: "HIS to GL Tie-Out", descTh: "เทียบยอดรายได้จากระบบ HIS กับบัญชีแยกประเภททุกสาขา", descEn: "Reconcile HIS charges against general ledger across hospitals" },
  { id: "hosp-df", group: "hr_hospital_admin", to: "/hospital", tab: "df", modules: HOSPITAL_TAB_MODULES.df, th: "ค่าแพทย์และ 50 ทวิ", en: "Doctor Fees & 50 Tawi", descTh: "คำนวณส่วนแบ่งค่าแพทย์และหนังสือรับรองหัก ณ ที่จ่าย", descEn: "Physician fee statements and withholding certificates" },
  { id: "hosp-vat", group: "hr_hospital_admin", to: "/hospital", tab: "vat", modules: HOSPITAL_TAB_MODULES.vat, th: "VAT ผสมและกฎ 90%", en: "Mixed VAT & 90% Rule", descTh: "ปันส่วนภาษีซื้อระหว่างบริการยกเว้นและบริการมี VAT", descEn: "Apportion input VAT across exempt medical and taxable revenue" },
  { id: "hosp-pharmacy", group: "hr_hospital_admin", to: "/hospital", tab: "pharmacy", modules: HOSPITAL_TAB_MODULES.pharmacy, th: "คลังยาและเครื่องมือแพทย์", en: "Pharmacy & Biomed Assets", descTh: "ติดตามยาใกล้หมดอายุ สต็อกสาขา และสถานะเครื่องมือแพทย์", descEn: "Expiring pharmacy lots, branch stock & biomedical CMMS" },
  { id: "hosp-longstay", group: "hr_hospital_admin", to: "/hospital", tab: "longstay", modules: HOSPITAL_TAB_MODULES.longstay, th: "ธุรกิจดูแลระยะยาว Longstay", en: "Long-Stay Care Pilot", descTh: "สัญญาดูแลผู้สูงอายุ อัตราครองเตียง และตัดจำหน่ายรายได้", descEn: "Long-stay contracts, bed occupancy & deferred revenue" },
];

/** The hub's pages this user may open, in hub order. */
export function erpHubPaths(access: Pick<Access, "canPath">): string[] {
  return ERP_HUB_GROUPS.flatMap((g) => g.paths.filter((p) => access.canPath(p)));
}

/**
 * Old pages that redirect: ถาม AI (/ask) and ผู้ช่วย AI (/assistant) to the one AI chat; the separate 3D
 * pages to the home screen, which is the 3D office on a desktop.
 */
export const ROUTE_ALIASES: Record<string, string> = {
  "/workspace": "/dashboard",
  "/team": "/acl",
  "/ai-knowledge": "/data-factory",
  "/ask": "/ai",
  "/assistant": "/ai",
  "/3d": "/",
  "/company-world": "/",
  "/blueprint": "/",
  "/network": "/settings",
  "/calendar": "/appointments",
};

const ERP_HUB_EXCLUDED_TABS = new Set(["/acl", "/data-factory", "/settings", "/remote", "/reminders"]);
const ERP_HUB_SUBPATHS = new Set<string>(
  ERP_HUB_GROUPS.flatMap((g) => g.paths).filter((p) => !ERP_HUB_EXCLUDED_TABS.has(p)),
);

const pathOf = (href: string, exact: boolean) => {
  const raw = (href.split(/[?#]/)[0] || "/").replace(/\/+$/, "").toLowerCase() || "/";
  const p = workspacePagePath(raw);
  if (exact) return p;
  const path = ROUTE_ALIASES[p] ?? p;
  return path === "/" ? "/dashboard" : path;
};

export function buildAccess(session: AccessSession | null | undefined): Access {
  const roles = [...(session?.roles ?? []), ...(session?.role ? [session.role] : [])];
  const full = roles.some((r) => ADMIN_ROLES.has(r));
  const isOwner = roles.includes("owner");
  const customTabs = session?.bot_only_mode
    ? []
    : Array.isArray(session?.effective_tabs) && !(isOwner && session.effective_tabs.length === 0)
      ? session.effective_tabs
      : undefined;
  const legacy = !customTabs && !full && !Array.isArray(session?.permissions);
  const perms = new Set(session?.permissions ?? []);

  // Older role seeds also grant generic workspace and HR modules to telesales.
  // Keep their dedicated navigation while preserving a second assigned role.
  const telesaleOnly = !legacy && roles.includes("telesale") && roles.every((r) => r === "member" || r === "telesale");
  const platform = roles.includes("technology_ops");
  const auditor = roles.includes("internal_audit");
  const harness = session?.surface_mode === "harness";
  const hospital = session?.hospital === true;

  const can = (module: string, action: AccessAction = "access") => {
    if (harness && !HARNESS_MODULES.has(module)) return false;
    if (!hospital && HOSPITAL_MODULES.has(module)) return false;
    if (full) return true;
    if (module === ADMIN_ONLY) return false;
    if (module === PLATFORM) return platform || legacy;
    return legacy || (perms.has(`${module}:access`) && perms.has(`${module}:${action}`));
  };
  const canAny = (modules: readonly string[], action: AccessAction = "access") => modules.some((m) => can(m, action));
  // hospital_desk_queue requires clinic:access even for an owner or admin.
  const clinicAccess = !Array.isArray(session?.permissions) || perms.has("clinic:access");
  const canBasePath = (path: string): boolean => {
    if (!hospital && HOSPITAL_PATHS.has(path)) return false;
    if (path === "/clinic" && !clinicAccess) return false;
    if (harness && !HARNESS_PATHS.has(path)) return false;
    if (path === "/drive" && session?.has_published_documents === true) return true;
    // Platform operators can open their workspace home and access page. Each
    // protected data source (including the member directory) authorizes its own read.
    if (platform && (path === "/dashboard" || path === "/acl")) return true;
    // The AI chat answers knowledge questions under kb:ask and ERP questions under the assistant module;
    // KB management is granted by kb:* capabilities. The KB and chat APIs check the same grants again.
    if (path === "/ai" && (perms.has("kb:ask") || canAny(["assistant"]))) return true;
    // The phone menu lists only the pages this member may open (menuEntries), so the menu itself is open to every member.
    if (path === "/menu") return true;
    if (path === "/self-service" && auditor) return true;
    if (path === "/today") return roles.some((r) => LEADERS.includes(r));
    if (path === "/kb/manage") return full || legacy || KB_MANAGE_CAPABILITIES.some((p) => perms.has(p));
    if (path === "/erp") return ERP_HUB_GROUPS.some((g) => g.paths.some((p) => canBasePath(p)));
    if (telesaleOnly && !["/dashboard", "/my-work", "/telesale", "/clients", "/deals", "/crm", "/meetings", "/ai", "/self-service"].includes(path)) return false;
    // The employee directory answers HR staff only (GET /api/v2/ops/hr): hr:access alone, as the accountant and
    // credentialing hold it, gets 403, so the page is not offered to them.
    if (path === "/hr") return can("hr", "edit") || can("hr", "approve");
    const modules = ROUTE_MODULES[path];
    if (path === "/remote" && legacy) return true;
    if (path === "/requisitions" && canAny(["purchases", "finance"], "approve")) return true;
    if (!modules) return false;
    return canAny(modules);
  };
  const canPath = (href: string): boolean => {
    const path = pathOf(href, Boolean(customTabs));
    if (path === "/") return true;
    if (harness && !HARNESS_PATHS.has(path)) return false;
    if (!hospital && HOSPITAL_PATHS.has(path)) return false;
    if (session?.bot_only_mode) return path === "/ai" || path === "/menu";
    if (customTabs) {
      if (path === "/ai" || path === "/menu") return true;
      if (!Object.hasOwn(ROUTE_MODULES, path)) return false;
      const inTabs = customTabs.includes(path.slice(1)) || (customTabs.includes("erp") && ERP_HUB_SUBPATHS.has(path));
      return inTabs && canBasePath(path);
    }
    return canBasePath(path);
  };

  const holds = (permission: string) => legacy || perms.has(permission);

  const requestedRaw = session?.default_home?.trim();
  const requested = requestedRaw ? (ROUTE_ALIASES[requestedRaw] ?? requestedRaw) : requestedRaw;
  // A bot-only account, a custom role with its own tabs, the AI-only server and an old server keep their start.
  const work = harness || session?.bot_only_mode || customTabs || !Array.isArray(session?.permissions) ? undefined : roleHome(roles, canPath);
  const home = harness
    ? "/ai"
    : work
    ? work.home
    : requested && Object.hasOwn(ROUTE_MODULES, requested) && canPath(requested)
      ? requested
      : canPath("/dashboard")
        ? "/dashboard"
        : (Object.keys(ROUTE_MODULES).find(canPath) ?? "/dashboard");

  const desk = hospital && clinicAccess && (full || roles.includes("pos_clinic_desk"));

  return { full, legacy, can, canAny, canPath, holds, desk, auditor, harness, hospital, home, work, customTabs };
}

/** Tabs the user may open, in their original order. */
export function allowedTabs<T extends string>(tabs: Record<T, readonly string[]>, access: Access): T[] {
  return (Object.keys(tabs) as T[]).filter((id) => access.canAny(tabs[id]));
}
