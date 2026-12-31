import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Activity,
  BookOpen,
  Box,
  Briefcase,
  Building2,
  Calendar,
  ChevronDown,
  Factory,
  Gauge,
  FileSpreadsheet,
  FileText,
  FolderOpen,
  HardDrive,
  HeartPulse,
  Hospital,
  Layers,
  LayoutDashboard,
  LayoutGrid,
  LogOut,
  MessageSquare,
  Blocks,
  CheckSquare,
  ClipboardList,
  ChevronLeft,
  Cpu,
  Languages,
  MoreHorizontal,
  Network,
  PanelRight,
  Plus,
  SlidersHorizontal,
  Monitor,
  Moon,
  Package,
  PanelLeft,
  PhoneCall,
  Receipt,
  Search,
  Settings,
  ShieldCheck,
  ShoppingCart,
  Sparkles,
  Store,
  Sun,
  Truck,
  UserRound,
  Users,
  Wallet,
  Warehouse,
  Workflow,
} from "lucide-react";
import { Fragment, lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ComponentType, type ReactNode } from "react";
import { ROUTE_MODULES, workspacePagePath, type Access } from "../lib/access";
import type { AiMode } from "../lib/aiChat";
import { ROUTES_DICTIONARY, useI18n, type RouteKey } from "../lib/i18n";
import { canOpenKbManage, useKbManageContext } from "../lib/kbManage";
import { OFFICE_ZONES, officeZoneFor, type ViewInset } from "../lib/office-world";
import { consumePendingBotIntent, isNativeMobileShell, setPendingBotIntent } from "../lib/platform";
import { watchWrites } from "../lib/servedBuild";
import { useTheme } from "../lib/theme";
import { AccountMenu } from "./AccountMenu";
import WorldBackButton from "./WorldBackButton";
import { BotAssignmentEmpty, useAccess, useAuthSession, type SessionInfo } from "./AuthGate";
import { useToast } from "./ToastProvider";
import { useReminderAlerts } from "../lib/reminders";
import { actionable, InboxWork, useMyWork, workScope, type WorkTarget } from "../routes/workflow/useMyWork";
import { CompanyLogoBadge, ObserpBrandMark, fetchWorkspaceBrand } from "./BrandMarks";
import { useDisplayMode } from "./DisplayModeProvider";
import { OrganizationBranches } from "./OrganizationBranches";
import { BotThreadPanel, SidebarChatHistory, useAiBots } from "./SidebarChatHistory";
import PersonalInbox from "./ai/PersonalInbox";
import { MobileBotHub } from "./ai/MobileBotHub";
import { BotBadge } from "./ai/BotIcon";
import { fetchAIStatus, localModelLabel } from "./ai/streamClient";
import { ShellPortal } from "./Portal";
import { MenuButton, MenuItem } from "./Menu";
import { canManageBots, OpenBotShellContext, resolveActiveBot, setActiveBotId, useActiveBotId, type AiBot } from "../lib/aiBotsApi";
import type { ChatHistoryEntry } from "./ai/chatHistory";
import { KbManageNavLink } from "./kb/KbManageNavLink";
import { fetchJSON } from "../lib/api";
import { BranchChip, MobileBranchPicker } from "./MobileBranchPicker";
import { needsBranchPicker, pickedBranchKey, useSessionFlag } from "../lib/mobileHome";
import { HomeAskDraft, OfficeHome } from "../routes/dashboard";
import { supportsWebGL2 } from "./three/webgl";

// The bot builder and inspector are opened on demand, so they stay out of the entry chunk.
const LazyAiSettings = lazy(() => import("./ai/AiSettingsDialog"));
const LazyBotInspector = lazy(() => import("./ai/BotInspectorDrawer"));
const LazyBotCreate = lazy(() => import("./ai/BotCreateModal"));
const LazyWorld3D = lazy(() => import("./World3D"));
// Fetched on hover or focus of the AI button too, so the drawer opens without waiting for its chunk.
const loadAiChat = () => import("./ai/AiChat");
const LazyAiChat = lazy(loadAiChat);

const subscribeResize = (notify: () => void) => {
  window.addEventListener("resize", notify);
  return () => window.removeEventListener("resize", notify);
};
const viewportWidth = () => window.innerWidth;

function blurActiveElement() {
  if (typeof HTMLElement !== "undefined" && document.activeElement instanceof HTMLElement) document.activeElement.blur?.();
}

// The floating top bar's height, and the least the home overlay (AI box and figures) takes at the bottom.
const WORLD_TOPBAR = 68;
const WORLD_HOME_HUD = 170;
/** A module's panel over the 3D office: wide enough for tables, leaving a strip of office on the left. */
export const worldPanelWidth = (width: number) => Math.min(width - 32, Math.max(720, Math.min(width - 340, 1180)));
/** Exact viewport boundary shared with mobile-openbot.css and chat-first-2d.css: <=768px mobile, >=769px desktop. */
export const MOBILE_SHELL_MAX_WIDTH = 768;

/**
 * The 3D office needs WebGL2 on a non-native desktop window (> 768 px).
 * Mobile native shells stay 2D chat-first with no 3D view.
 */
export const canShow3d = (webgl2: boolean, nativeShell: boolean, width: number, _screenShortSide = 0) =>
  !nativeShell && webgl2 && width > MOBILE_SHELL_MAX_WIDTH;

type NavIcon = ComponentType<{ size?: number; "aria-hidden"?: boolean }>;

export const ROUTE_ICONS: Partial<Record<RouteKey, NavIcon>> = {
  dashboard: LayoutDashboard,
  erp: Building2,
  ai: Sparkles,
  chat: MessageSquare,
  notes: FileText,
  drive: HardDrive,
  meetings: Calendar,
  learn: FolderOpen,
  "self-service": Calendar,
  clients: Users,
  deals: Briefcase,
  crm: Activity,
  telesale: PhoneCall,
  pos: Store,
  quotes: FileSpreadsheet,
  finance: Wallet,
  withholding: Receipt,
  purchases: ShoppingCart,
  vendors: Truck,
  expenses: Receipt,
  reports: FileSpreadsheet,
  inventory: Package,
  products: Package,
  warehouse: Warehouse,
  requisitions: FolderOpen,
  "erp-suite": Layers,
  planner: Building2,
  hr: Users,
  payroll: Wallet,
  "org-chart": Building2,
  hospital: Hospital,
  clinic: HeartPulse,
  "clinic-charts": FileText,
  appointments: Calendar,
  settings: Settings,
  acl: ShieldCheck,
  close: ShieldCheck,
  remote: Monitor,
  "data-factory": Factory,
  studio: Blocks,
  ocr: BookOpen,
  reminders: CheckSquare,
  today: Gauge,
  "my-work": ClipboardList,
  workflows: Workflow,
};

export interface NavSection {
  id: string;
  th: string;
  en: string;
  icon: NavIcon;
  /** A one-page entry is a plain link; the others are groups that expand in place. */
  link?: RouteKey;
  items: RouteKey[];
  /** The KB management page (its own capability check) lives in this group. */
  kbManage?: boolean;
}

// The ERP hub retains the full business directory. Finance also has direct shortcuts here.
export const NAV_SECTIONS: NavSection[] = [
  { id: "hq", th: "ถาม AI และหน้าแรก", en: "HQ & Ask AI", icon: Sparkles, items: ["ai", "dashboard"] },
  { id: "data-factory", th: "โรงงานข้อมูล", en: "Data Factory", icon: Factory, link: "data-factory", items: [] },
  { id: "erp", th: "งานและคลัง ERP", en: "Operations & ERP", icon: Building2, link: "erp", items: [] },
  { id: "finance", th: "การเงิน", en: "Finance", icon: Wallet, items: ["finance", "expenses", "ocr"] },
  {
    id: "team", th: "ทีมและตั้งค่า", en: "Team & settings", icon: Users, kbManage: true,
    items: ["chat", "notes", "drive", "meetings", "learn", "self-service", "hr", "clients", "settings", "acl", "remote", "studio"],
  },
];

/** The sections and pages this user may open; empty groups disappear so a staff member sees a short menu. */
export function visibleNav(access: Access, kbManage: boolean) {
  return NAV_SECTIONS.map((section) => ({
    ...section,
    items: section.items.filter((key) => access.canPath(`/${key}`)),
    kbManage: Boolean(section.kbManage && kbManage && access.canPath("/kb/manage")),
  })).filter((s) => {
    if (s.link) return access.canPath(`/${s.link}`);
    // Document readers can scan via search or Create without a Finance section of their own.
    if (s.id === "finance") return s.items.some((key) => key !== "ocr");
    return s.items.length > 0 || s.kbManage;
  });
}

type RailLink = { to: string; th: string; en: string; icon: NavIcon };
const RAIL_LINKS: RailLink[] = [
  { to: "/today", th: "วันนี้", en: "Today", icon: Gauge },
  { to: "/ai", th: "แชทและบอท", en: "Chat & bots", icon: MessageSquare },
  { to: "/my-work", th: "งานของฉัน", en: "My work", icon: ClipboardList },
  { to: "/erp", th: "งาน ERP", en: "ERP work", icon: LayoutGrid },
  { to: "/data-factory", th: "คลังข้อมูลและกราฟ", en: "Data & graph", icon: Network },
  { to: "/acl", th: "บัญชีและสิทธิ์", en: "Accounts & Access", icon: ShieldCheck },
  { to: "/reminders", th: "งาน/เตือนความจำ", en: "Tasks & reminders", icon: CheckSquare },
  { to: "/workflows", th: "ตั้งค่าขั้นตอนงาน", en: "Workflow setup", icon: Workflow },
  { to: "/settings", th: "ตั้งค่า", en: "Settings", icon: Settings },
];

const SELF_SERVICE_LINK: RailLink = { to: "/self-service", th: "ของฉัน", en: "Me", icon: UserRound };

/** The phone bar's own short names. Every place here is in ROLE_HOMES, and All comes last. */
const BAR_LINKS: RailLink[] = [
  { to: "/today", th: "วันนี้", en: "Today", icon: Gauge },
  { to: "/my-work", th: "งานของฉัน", en: "My work", icon: ClipboardList },
  { to: "/ocr", th: "ใบเสร็จ", en: "Receipt", icon: Receipt },
  SELF_SERVICE_LINK,
  { to: "/ai", th: "ถาม AI", en: "Ask AI", icon: Sparkles },
  { to: "/menu", th: "ทั้งหมด", en: "All", icon: LayoutGrid },
];

export type RoleIdentityTier = "owner" | "it" | "admin" | "staff";
export interface RoleIdentity {
  key: string;
  tier: RoleIdentityTier;
  label: string;
}

const ROLE_LABELS: Record<string, [string, string]> = {
  owner: ["เจ้าของบริษัท", "Owner"],
  technology_ops: ["ฝ่าย IT", "IT Admin"],
  admin: ["ผู้ดูแล", "Admin"],
  accountant: ["บัญชี", "Accountant"],
  finance_manager: ["ผู้จัดการการเงิน", "Finance Mgr"],
  hr_manager: ["ผู้จัดการ HR", "HR Manager"],
  hr_staff: ["ฝ่ายบุคคล", "HR Staff"],
  internal_audit: ["ตรวจสอบภายใน", "Auditor"],
  pos_clinic_desk: ["เคาน์เตอร์คลินิก", "Front Desk"],
  telesale: ["ฝ่ายขาย", "Sales"],
  dept_requester: ["ผู้เบิกแผนก", "Requester"],
  pharmacy_staff: ["ฝ่ายเภสัชกรรม", "Pharmacy"],
  ward_nurse: ["พยาบาลวอร์ด", "Ward nurse"],
  ward_head: ["หัวหน้าวอร์ด", "Ward head"],
  pharmacist: ["เภสัชกร", "Pharmacist"],
  pharmacy_head: ["หัวหน้าเภสัชกรรม", "Pharmacy head"],
  ipd_billing: ["การเงินผู้ป่วยใน", "Inpatient billing"],
  cashier: ["แคชเชียร์", "Cashier"],
  warehouse_staff: ["ฝ่ายคลังสินค้า", "Warehouse"],
  member: ["พนักงาน", "Staff"],
  staff: ["พนักงาน", "Staff"],
  employee: ["พนักงาน", "Staff"],
  crm_manager: ["ผู้จัดการฝ่ายขายและ CRM", "CRM manager"],
  contact_center: ["เจ้าหน้าที่ลูกค้าสัมพันธ์", "Contact center"],
  longstay_crm: ["ที่ปรึกษาลองสเตย์", "Longstay advisor"],
  marketing: ["การตลาด", "Marketing"],
  grp_cfo: ["ประธานเจ้าหน้าที่ฝ่ายการเงิน", "Group CFO"],
  acct_manager: ["ผู้จัดการฝ่ายบัญชี", "Accounting manager"],
  ar_claims_acct: ["บัญชีลูกหนี้และเคลม", "Accounts receivable and claims"],
  ap_accountant: ["บัญชีเจ้าหนี้", "Accounts payable"],
  df_specialist: ["เจ้าหน้าที่ค่าแพทย์", "Doctor fee specialist"],
  tax_accountant: ["นักบัญชีภาษี", "Tax accountant"],
  treasury_asset: ["การเงินและทรัพย์สิน", "Treasury and assets"],
  procurement_mgr: ["ผู้จัดการจัดซื้อ", "Procurement manager"],
  buyer: ["เจ้าหน้าที่จัดซื้อ", "Buyer"],
  drug_store: ["เจ้าหน้าที่คลังยา", "Pharmacy stores"],
  production_planner: ["เจ้าหน้าที่วางแผนผลิต", "Production planner"],
  dept_manager: ["หัวหน้าแผนก", "Department manager"],
  cmms_engineer: ["วิศวกรซ่อมบำรุง", "Maintenance engineer"],
  project_manager: ["ผู้จัดการโครงการ", "Project manager"],
  fleet_helpdesk: ["หัวหน้ายานพาหนะและบริการ", "Fleet and helpdesk"],
  payroll_specialist: ["เจ้าหน้าที่เงินเดือน", "Payroll specialist"],
  credentialing: ["เจ้าหน้าที่ใบประกอบวิชาชีพ", "Credentialing officer"],
  quality_dms: ["เจ้าหน้าที่ควบคุมเอกสารคุณภาพ", "Quality document control"],
  dpo: ["เจ้าหน้าที่คุ้มครองข้อมูลส่วนบุคคล", "Data protection officer"],
  grp_exec: ["ผู้บริหารเครือ", "Group executive"],
  site_exec: ["ผู้บริหารสาขา", "Site executive"],
  sales: ["ฝ่ายขาย", "Sales"],
  warehouse: ["คลังสินค้า", "Warehouse"],
  hr: ["ฝ่ายบุคคล", "HR"],
  clinic_staff: ["เจ้าหน้าที่คลินิก", "Clinic staff"],
  practitioner: ["ผู้ให้การรักษา", "Practitioner"],
  knowledge_author: ["ผู้เขียนคลังความรู้", "Knowledge author"],
  knowledge_approver: ["ผู้อนุมัติคลังความรู้", "Knowledge approver"],
  kb_auditor: ["ผู้ตรวจสอบคลังความรู้", "Knowledge auditor"],
};

/** Highest role pill label & semantic tier for the persistent shell identity badge. */
export function resolveRoleIdentity(
  session: Pick<SessionInfo, "role" | "roles" | "custom_role_label" | "custom_roles"> | null | undefined,
  fallbackRole: string | undefined,
  th: boolean,
): RoleIdentity | null {
  const raw = [...(session?.roles ?? []), ...(session?.role ? [session.role] : []), ...(fallbackRole ? [fallbackRole] : [])]
    .map((r) => r.trim().toLowerCase())
    .filter(Boolean);
  const firstCustom = session?.custom_roles?.[0];
  const localizedCustom = typeof firstCustom === "object" && firstCustom
    ? firstCustom[th ? "name_th" : "name_en"]?.trim()
    : undefined;
  const custom = localizedCustom || session?.custom_role_label?.trim();
  if (!raw.length && !custom) return null;
  const primary = ["owner", "technology_ops", "admin"].find(r => raw.includes(r))
    ?? raw.find(r => r !== "member" && r !== "staff") ?? raw[0] ?? "staff";
  const tier = primary === "technology_ops" ? "it" : primary === "owner" || primary === "admin" ? primary : "staff";
  const mapped = ROLE_LABELS[primary];
  const label = custom || (mapped ? (th ? mapped[0] : mapped[1]) : primary.replace(/_/g, " "));
  return { key: primary, tier, label };
}

/** The rail (desktop) or workspace drawer (mobile) destinations this user may open; mobile has no reminders or workflow setup entry. */
export function railLinks(access: Access, mobile: boolean): RailLink[] {
  if (access.customTabs) {
    const keys = new Set(["ai", ...access.customTabs]);
    return Array.from(keys).filter(key => Object.hasOwn(ROUTES_DICTIONARY, key) && access.canPath(`/${key}`))
      .map(key => ({ to: `/${key}`, ...ROUTES_DICTIONARY[key as RouteKey], icon: ROUTE_ICONS[key as RouteKey] ?? FileText }));
  }
  // Keep the compact mobile tab set. IT reaches Data Factory through the menu.
  const links = RAIL_LINKS.filter(({ to }) => access.canPath(to) &&
    !(mobile && (to === "/reminders" || to === "/workflows" || (to === "/data-factory" && access.full === false && !access.legacy))));
  if (mobile && !access.canPath("/ai") && access.canPath("/dashboard")) {
    links.unshift({ to: "/dashboard", th: "หน้าหลัก", en: "Home", icon: LayoutDashboard });
  }
  return links;
}

export function matchesBotAlias(key: RouteKey, term: string): boolean {
  return key === "ai" && ["บอท", "bot", "เอเจนต์", "agent"].includes(term.trim().toLowerCase());
}

/** "Workflow" as it is written in Thai letters; the menu itself says งานของฉัน and ตั้งค่าขั้นตอนงาน. */
export const matchesWorkflowAlias = (key: RouteKey, term: string) =>
  (key === "workflows" || key === "my-work") && /^(workflow|เวิร์[กค]โฟล)/.test(term.trim().toLowerCase());

/** Cmd+K results: routes the user may open that match the search term. */
export function commandRoutes(term: string, access: Access, _mobile = false): RouteKey[] {
  const q = term.trim().toLowerCase();
  return (Object.keys(ROUTES_DICTIONARY) as RouteKey[]).filter((key) => {
    if (!access.canPath(`/${key}`)) return false;
    if (!q) return true;
    return (
      key.includes(q) ||
      matchesBotAlias(key, q) ||
      matchesWorkflowAlias(key, q) ||
      (key === "data-factory" && "โรงงานข้อมูล".includes(q)) ||
      ROUTES_DICTIONARY[key].en.toLowerCase().includes(q) ||
      ROUTES_DICTIONARY[key].th.toLowerCase().includes(q)
    );
  });
}

export function NoAccessPage() {
  const { locale } = useI18n();
  const th = locale === "th";
  return (
    <section className="cl-card" role="alert" data-testid="no-access" aria-labelledby="no-access-title">
      <h1 id="no-access-title" className="cl-page-title">
        <ShieldCheck size={18} aria-hidden /> {th ? "ไม่มีสิทธิ์เข้าถึงหน้านี้" : "You do not have access to this page"}
      </h1>
      <p className="cl-page-sub">
        {th ? "ติดต่อผู้ดูแลระบบหากต้องใช้งาน" : "Ask an administrator if you need it."}
      </p>
    </section>
  );
}

// fetch() rejects with a TypeError only when a request never reached the server ("Failed to fetch" in
// Chromium, "Load failed" in WebKit); an HTTP error status is still a reply.
const unreachable = (error: unknown) => error instanceof TypeError && /fetch|load failed|network/i.test(error.message);

/** Sync status shows only while it fails: the last data request that settled could not reach the server. */
function useSyncFailing(): boolean {
  const client = useQueryClient();
  const [failing, setFailing] = useState(false);
  useEffect(
    () =>
      client.getQueryCache().subscribe((event) => {
        if (event.type !== "updated") return;
        if (event.action.type === "error") setFailing(unreachable(event.action.error));
        // A sample-data fallback is not a reply from the server, so it must not clear the badge.
        else if (event.action.type === "success" && (event.action.data as { source?: string } | undefined)?.source !== "fixture") setFailing(false);
      }),
    [client],
  );
  return failing;
}

function HostUsage() {
  const usage = useQuery({
    queryKey: ["ai", "host-usage"],
    queryFn: ({ signal }) => fetchJSON<Partial<Record<"cpu" | "gpu" | "ram", number>>>("/api/v2/ai/status?view=usage", { signal }),
    refetchInterval: 2500,
    retry: false,
  });
  return (
    <span className="cl-rail-usage" data-testid="host-usage">
      {(["cpu", "gpu", "ram"] as const).map(key => {
        const n = usage.isSuccess ? usage.data[key] : undefined;
        return <span key={key}>{key.toUpperCase()} <b>{typeof n === "number" && n >= 0 && n <= 100 ? n + "%" : "–"}</b></span>;
      })}
    </span>
  );
}

export function AppShell({ children }: { children: ReactNode }) {
  const { locale, toggleLocale, routeTitle, t } = useI18n();
  const { status, ready, session, signOut, landing, clearLanding, branches } = useAuthSession();
  const { preferred, status: displayStatus, setMode } = useDisplayMode();
  const syncFailing = useSyncFailing();
  const queryClient = useQueryClient();
  // Uploads and saves still in flight on this workspace hold a reload to a new build.
  useEffect(() => watchWrites(queryClient), [queryClient]);
  const [collapsed, setCollapsed] = useState(false);
  const [mobileNavOpen, setMobileNavOpen] = useState(false);
  const [financeOpen, setFinanceOpen] = useState<boolean>();

  const pathname = useRouterState({ select: (s) => workspacePagePath(s.location.pathname) });
  const search = useRouterState({ select: (s) => s.location.searchStr });
  const matchedPath = useRouterState({
    select: (s) => workspacePagePath(s.matches[s.matches.length - 1]?.pathname ?? s.location.pathname),
  });
  const initialAccess = useAccess();
  const brandQuery = useQuery({
    queryKey: ["workspace", "brand"],
    queryFn: fetchWorkspaceBrand,
    enabled: ready && (initialAccess.canPath(pathname) || (initialAccess.legacy && !session?.role)),
    staleTime: 60_000,
    retry: false,
  });
  const orgName =
    brandQuery.data?.org_name?.trim() || session?.org_name?.trim() || "obserp Workspace";
  const orgLogoUrl = brandQuery.data?.has_logo ? brandQuery.data.logo_url : undefined;
  const access = useAccess(brandQuery.data?.role);
  const canAi = access.canPath("/ai");
  const isOwner = session?.role === "owner" || Boolean(session?.roles?.includes("owner")) || brandQuery.data?.role === "owner";
  // Chat itself grants the ERP hub and reminders. Neither implies a second workspace.
  const botOnly = session?.bot_only_mode === true || (!isOwner && canAi && !access.customTabs?.length && !Object.keys(ROUTE_MODULES).some(
    path => path !== "/ai" && path !== "/erp" && path !== "/reminders" && access.canPath(path),
  ));
  const canWork = ready && !!session && !botOnly && access.canPath("/my-work");
  const scope = session ? workScope(session) : "";
  const myWork = useMyWork(scope, canWork);
  const work = useMemo(() => canWork && myWork.isSuccess && myWork.isFetchedAfterMount
    ? myWork.data.items.filter(item => actionable(item, session?.operating_site)) : undefined,
    [canWork, myWork.isSuccess, myWork.isFetchedAfterMount, myWork.data, session?.operating_site]);
  const workWaiting = work?.length ?? 0;
  const [target, setTarget] = useState<(WorkTarget & { scope: string; consume: () => void }) | null>(null);
  useEffect(() => { setTarget(null); }, [scope, canWork]);
  const { resolvedTheme, toggleTheme } = useTheme();
  const [searchOpen, setSearchOpen] = useState(false);
  const [searchTerm, setSearchTerm] = useState("");
  const [aiOpen, setAiOpen] = useState(false);
  const [aiSeedPrompt, setAiSeedPrompt] = useState<string | null>(null);
  const [aiSeedMode, setAiSeedMode] = useState<AiMode | undefined>();
  const [aiSeedSend, setAiSeedSend] = useState(false);
  const [branchPickerOpen, setBranchPickerOpen] = useState(false);
  const [branchPicked] = useSessionFlag(pickedBranchKey(session?.session_id ?? ""));
  const navigate = useNavigate();
  const [homeHud, setHomeHud] = useState(WORLD_HOME_HUD);
  const [topbarH, setTopbarH] = useState(WORLD_TOPBAR);
  // In a narrow window the figures wrap onto a second row; the 3D labels keep clear of the taller overlay.
  // On the phone the overlay is measured from its top edge to the screen bottom (so the home bar counts)
  // and may be small: the landscape view keeps only the AI box. Size plus CSS offset, not position: while
  // a phone turns, WebKit reports the overlay's old place in the last resize callback.
  const measureHomeHud = useCallback((node: HTMLElement | null) => {
    if (!node) return;
    const observer = new ResizeObserver(() =>
      setHomeHud(
        isNativeMobileShell()
          ? Math.ceil(node.offsetHeight + parseFloat(getComputedStyle(node).bottom)) + 8
          : Math.max(WORLD_HOME_HUD, Math.ceil(node.offsetHeight) + 24),
      ),
    );
    observer.observe(node);
    return () => observer.disconnect();
  }, []);
  // The top bar grows by the status-bar inset on a phone; the scene and the labels start below it.
  const measureTopbar = useCallback((node: HTMLElement | null) => {
    if (!node) return;
    const observer = new ResizeObserver(() => setTopbarH(Math.max(WORLD_TOPBAR, Math.ceil(node.offsetHeight))));
    observer.observe(node);
    return () => observer.disconnect();
  }, []);
  const { pushToast } = useToast();
  useReminderAlerts(ready && !botOnly && Boolean(session?.user_id) && initialAccess.canPath("/reminders"), pushToast);
  // A module panel stands in from the right safe area on a landscape phone; the scene frames what is left of it.
  const [panelRight, setPanelRight] = useState(0);
  const measurePanel = useCallback((node: HTMLElement | null) => {
    if (!node) return;
    const observer = new ResizeObserver(() =>
      setPanelRight(Math.ceil(node.offsetWidth + parseFloat(getComputedStyle(node).right))),
    );
    observer.observe(node);
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    setMobileNavOpen(false);
    setFinanceOpen(undefined);
  }, [pathname]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!botOnly && (e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setSearchOpen((prev) => !prev);
      } else if (e.key === "Escape") {
        setBranchPickerOpen(false);
        setSearchOpen(false);
        setAiOpen(false);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [botOnly]);

  const mobileExecutive = isNativeMobileShell();
  // The desktop and the phone shell open on the 3D office; a narrow desktop window, an iPad or tablet shell and a
  // browser or WebView without WebGL2 stay 2D (FrameHealth also drops to 2D on a low-power or lost context).
  const width = useSyncExternalStore(subscribeResize, viewportWidth, () => 1440);
  const hasWebGL = useMemo(() => supportsWebGL2(), []);
  // Only a native shell reads the screen; it always has a window, while server rendering has none.
  // The AI-only (harness) server has no 3D office: no toggle, and "/" lands on /ai.
  const can3d = !access.customTabs && !botOnly && !access.harness && canShow3d(hasWebGL, mobileExecutive, width, mobileExecutive ? Math.min(window.screen.width, window.screen.height) : 0);
  const shell3d = can3d && preferred === "3d" && (displayStatus === "checking" || displayStatus === "ready");
  // A role with its own start opens there, over the 3D office too; once there, "/" is the office again.
  const person = session?.user_id ?? session?.email ?? "";
  const [arrivedAs, setArrivedAs] = useState<string>();
  const roleStart = botOnly ? undefined : access.work?.home;
  const homePath = shell3d && (arrivedAs === person || !roleStart) ? "/" : roleStart ?? (canAi && (botOnly || !aiOpen) ? "/ai" : access.home);
  const sites = branches?.sites?.filter(site => site.selectable) ?? [];
  const shellRole = brandQuery.data?.role ?? session?.role;
  const onAiPage = pathname.replace(/\/+$/, "") === "/ai";
  const canSwitchBranch = ((onAiPage || shellRole === "owner") && sites.length > 0) || sites.some(site => site.code !== branches?.selectedId);
  const branchChip = branches && sites.length ? (
    <BranchChip view={branches} onOpen={canSwitchBranch ? () => setBranchPickerOpen(true) : undefined} />
  ) : null;
  const branchPickerForced = Boolean(
    mobileExecutive && ready && branches && needsBranchPicker(branches.sites ?? [], branches.remembered === true, branchPicked),
  );
  // A ref, so typing in the home AI box does not re-render the shell and its 3D scene.
  const homeAskDraft = useRef("");

  // Land on the role's home page (the office in 3D) after sign-in, or when opening the bare root URL.
  useEffect(() => {
    if (!ready) return;
    const starting = landing || pathname === "/" || (botOnly && canAi);
    if (starting && pathname !== homePath) return void navigate({ to: homePath, replace: true });
    if (starting) clearLanding();
    setArrivedAs(person);
  }, [ready, landing, pathname, homePath, navigate, clearLanding, botOnly, canAi, person]);
  const activeRouteKey = (pathname === "/" ? "dashboard" : pathname.slice(1)) as RouteKey;
  const activeHeaderTitle = activeRouteKey === "dashboard" || !(activeRouteKey in ROUTES_DICTIONARY)
    ? orgName : routeTitle(activeRouteKey);
  const allRoutes = commandRoutes(searchTerm, access, mobileExecutive);
  const kbManageCtx = useKbManageContext(ready && !botOnly);
  const sections = visibleNav(access, canOpenKbManage(kbManageCtx.data));
  const isMobile = mobileExecutive || width <= MOBILE_SHELL_MAX_WIDTH;
  // The phone opens /ai on the bot hub; picking a bot or a thread switches to the full-screen chat.
  const [hubOpen, setHubOpen] = useState(true);
  useEffect(() => {
    if (!onAiPage) setHubOpen(true);
  }, [onAiPage]);
  const showHub = isMobile && onAiPage && hubOpen && canAi && !botOnly;
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const [createBotOpen, setCreateBotOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const returnToHub = useCallback(() => {
    blurActiveElement();
    setHubOpen(true);
  }, []);
  useEffect(() => {
    if (isMobile && mobileNavOpen) blurActiveElement();
    if (!isMobile) {
      setMobileNavOpen(false);
      setSettingsOpen(false);
    }
  }, [isMobile, mobileNavOpen]);

  useEffect(() => {
    if (!isMobile) return;
    const onBack = (event: Event) => {
      if (event.defaultPrevented) return;
      if (searchOpen) setSearchOpen(false);
      else if (settingsOpen) setSettingsOpen(false);
      else if (createBotOpen) setCreateBotOpen(false);
      else if (inspectorOpen) setInspectorOpen(false);
      else if (branchPickerOpen) setBranchPickerOpen(false);
      else if (mobileNavOpen) setMobileNavOpen(false);
      else if (onAiPage && canAi && !botOnly && !showHub && !shell3d && !branchPickerForced) returnToHub();
      else return;
      event.preventDefault();
    };
    window.addEventListener("obserp:native-back", onBack);
    return () => window.removeEventListener("obserp:native-back", onBack);
  }, [isMobile, searchOpen, settingsOpen, createBotOpen, inspectorOpen, branchPickerOpen, mobileNavOpen,
    onAiPage, canAi, botOnly, showHub, shell3d, branchPickerForced, returnToHub]);

  useEffect(() => {
    const onAskAi = (e: Event) => {
      const detail = (e as CustomEvent<{ prompt?: string; mode?: AiMode; send?: boolean }>).detail;
      if (isMobile) {
        if (!canAi) return;
        setHubOpen(false);
        setMobileNavOpen(false);
        setAiOpen(false);
        // HomeAsk clears its input synchronously. Seed the draft before the lazy page mounts.
        queueMicrotask(async () => {
          if (detail?.prompt) homeAskDraft.current = detail.prompt;
          if (!onAiPage) await navigate({ to: "/ai" });
          if (detail?.prompt) window.dispatchEvent(new CustomEvent("obserp:ai-prefill", { detail }));
        });
        return;
      }
      if (detail?.prompt) {
        setAiSeedPrompt(detail.prompt);
        setAiSeedMode(detail.mode);
        setAiSeedSend(detail.send === true);
      }
      setAiOpen(true);
    };
    window.addEventListener("obserp:ask-ai", onAskAi);
    return () => window.removeEventListener("obserp:ask-ai", onAskAi);
  }, [isMobile, canAi, onAiPage, navigate]);

  const canBots = ready && canAi && (botOnly || !!access.customTabs || access.can("assistant"));
  const bots = useAiBots(canBots);
  const activeBotId = useActiveBotId();
  const activeBot = resolveActiveBot(bots.data?.items ?? [], activeBotId);
  useEffect(() => {
    if (botOnly && canBots && bots.isSuccess) setActiveBotId(activeBot?.id ?? null);
  }, [botOnly, canBots, bots.isSuccess, activeBot?.id, activeBotId]);
  const sessionRoles = useMemo(
    () => [...(session?.roles ?? []), ...(session?.role ? [session.role] : []), ...(brandQuery.data?.role ? [brandQuery.data.role] : [])],
    [session?.roles, session?.role, brandQuery.data?.role],
  );
  const canCreateBot = !botOnly && canManageBots(bots.data, sessionRoles);
  const aiStatus = useQuery({ queryKey: ["ai", "status"], queryFn: fetchAIStatus, enabled: ready && canAi, staleTime: 60_000 });
  useEffect(() => {
    if (onAiPage) setAiOpen(false);
  }, [onAiPage]);
  const fallbackOpenTimer = useRef<number | null>(null);
  useEffect(() => () => {
    if (fallbackOpenTimer.current != null) window.clearTimeout(fallbackOpenTimer.current);
  }, []);
  const handleSidebarNewChat = useCallback(() => {
    setMobileNavOpen(false);
    setHubOpen(false);
    if (fallbackOpenTimer.current != null) {
      window.clearTimeout(fallbackOpenTimer.current);
      fallbackOpenTimer.current = null;
    }
    if (!onAiPage) void navigate({ to: "/ai" });
    const ev = new CustomEvent("obserp:ai-new-chat", { cancelable: true });
    window.dispatchEvent(ev);
    // Fallback clicks the mounted chat control until AiChat consumes obserp:ai-new-chat directly (332-B).
    if (!ev.defaultPrevented && onAiPage && typeof document !== "undefined" && typeof document.querySelector === "function") {
      document.querySelector<HTMLButtonElement>('[data-testid="ai-chat"] [data-testid="kb-new-chat"]')?.click();
    }
  }, [onAiPage, navigate]);
  const handleSidebarOpenChat = useCallback(
    (entry: ChatHistoryEntry) => {
      setMobileNavOpen(false);
      setHubOpen(false);
      if (fallbackOpenTimer.current != null) {
        window.clearTimeout(fallbackOpenTimer.current);
        fallbackOpenTimer.current = null;
      }
      if (!onAiPage) void navigate({ to: "/ai" });
      const ev = new CustomEvent("obserp:ai-open-chat", {
        detail: { id: entry.id, source: entry.source, entry },
        cancelable: true,
      });
      window.dispatchEvent(ev);
      // Fallback clicks the matching mounted history row until AiChat consumes obserp:ai-open-chat directly (332-B).
      if (ev.defaultPrevented || typeof document === "undefined" || typeof document.querySelectorAll !== "function") return;
      const title = entry.title.trim() || (locale === "th" ? "แชทไม่มีชื่อ" : "Untitled chat");
      const tryClick = (attemptsLeft: number) => {
        const rows = document.querySelectorAll<HTMLButtonElement>('[data-testid="ai-chat"] [data-testid="ai-history-list"] [data-testid="ai-history-item"]');
        for (const btn of rows) {
          if (btn.getAttribute("title") === title || btn.textContent?.trim() === title) {
            if (btn.getAttribute("aria-current") !== "true") btn.click();
            fallbackOpenTimer.current = null;
            return;
          }
        }
        if (attemptsLeft > 0) {
          fallbackOpenTimer.current = window.setTimeout(() => tryClick(attemptsLeft - 1), 50);
        }
      };
      tryClick(40);
    },
    [onAiPage, navigate, locale],
  );
  // BotChat is keyed by bot. Deliver the intent after the new instance installs its listeners.
  const deliverBotIntent = useCallback(() => {
    const intent = consumePendingBotIntent(activeBotId);
    if (intent?.entry) handleSidebarOpenChat(intent.entry);
    else if (intent?.isNew) handleSidebarNewChat();
  }, [activeBotId, handleSidebarOpenChat, handleSidebarNewChat]);
  useEffect(deliverBotIntent, [deliverBotIntent]);
  useEffect(() => () => setPendingBotIntent(null), []);
  const selectBot = (bot: AiBot) => {
    const last = isMobile && bot.last_thread;
    setPendingBotIntent(last ? {
      botId: bot.id,
      entry: { key: `erp:${last.id}`, source: "erp", id: last.id, title: last.title, updated_at: last.updated_at },
    } : { botId: bot.id, isNew: true });
    setActiveBotId(bot.id);
    setHubOpen(false);
    if (activeBotId === bot.id) queueMicrotask(deliverBotIntent);
  };
  // The top-bar AI button opens the same chat: a side panel on a wide screen, the full page on a phone.
  const openAi = () => {
    if (mobileExecutive || window.matchMedia?.(`(max-width: ${MOBILE_SHELL_MAX_WIDTH}px)`).matches) void navigate({ to: "/ai" });
    else setAiOpen(true);
  };
  const navLink = (key: RouteKey, label: string, size: number, Icon: NavIcon = ROUTE_ICONS[key] ?? FileText) => {
    const to = `/${key}` as const;
    const active = pathname === to || (key === "dashboard" && pathname === "/");
    return (
      <Link
        key={key}
        to={to}
        aria-label={label}
        data-sidebar="menu-button"
        aria-current={active ? "page" : undefined}
        className={`cl-nav-link${active ? " is-active" : ""}`}
      >
        <Icon size={size} aria-hidden />
        <span className="cl-nav-text">{label}</span>
      </Link>
    );
  };
  // A tap on the page already open changes no pathname, so the drawer closes here too.
  const sidebarNav = (size: number) => sections.length === 0 ? null : (
    <nav className="cl-nav" data-testid="sidebar-nav" onClick={(e) => { if ((e.target as Element).closest("a")) setMobileNavOpen(false); }}>
      {sections.map((section) => {
        const label = locale === "th" ? section.th : section.en;
        if (section.link) return navLink(section.link, label, size, section.icon);
        const Icon = section.icon;
        const hasActive = section.items.some((key) => pathname === `/${key}`) || (section.kbManage && pathname === "/kb/manage");
        // Finance duplicates ERP destinations. Mount these shortcuts only when requested.
        const finance = section.id === "finance";
        return (
          <details
            key={section.id}
            className="cl-nav-group"
            open={finance ? financeOpen ?? hasActive : hasActive}
            data-nav-group={section.id}
            onToggle={finance ? (e) => setFinanceOpen(e.currentTarget.open) : undefined}
          >
            <summary aria-label={label} className="cl-nav-link cl-nav-summary" onClick={() => setCollapsed(false)}>
              <Icon size={size} aria-hidden />
              <span className="cl-nav-text">{label}</span>
              <ChevronDown size={14} aria-hidden className="cl-nav-chevron" />
            </summary>
            <div className="cl-nav-sub">
              {(!finance || (financeOpen ?? hasActive)) && section.items.map((key) => navLink(key, routeTitle(key), size - 1))}
              {section.kbManage ? <KbManageNavLink size={size - 1} /> : null}
            </div>
          </details>
        );
      })}
    </nav>
  );
  // While the session loads or "/" is redirecting to homePath (including while Outlet still holds the "/" match),
  // mount nothing protected; afterwards a forbidden route gets the no-access page.
  const content =
    !ready || ((landing || pathname === "/") && pathname !== homePath) || (homePath !== "/" && matchedPath === "/")
      ? null
      : access.canPath(pathname)
        ? <InboxWork.Provider value={pathname === "/my-work" && target?.scope === scope ? target : null}>{children}</InboxWork.Provider>
        : <NoAccessPage />;
  const th = locale === "th";

  // The one 2D/3D switch. Going to 3D opens the office; going from 3D home to 2D lands on AI chat when allowed.
  const modeToggle = can3d ? (
    <button
      type="button"
      className="cl-btn cl-mode-toggle"
      data-testid="display-mode-toggle"
      aria-label={shell3d ? t("display2d") : t("display3d")}
      title={shell3d ? t("display2d") : t("display3d")}
      onClick={() => {
        if (shell3d) {
          setMode("2d");
          if (pathname === "/" && canAi) void navigate({ to: "/ai", replace: true });
          return;
        }
        setMode("3d");
        void navigate({ to: "/" });
      }}
    >
      {shell3d ? <LayoutDashboard size={15} aria-hidden /> : <Box size={15} aria-hidden />}
      <span className="cl-toolbar-label">{shell3d ? "2D" : mobileExecutive ? "3D" : t("view3d")}</span>
    </button>
  ) : null;
  const searchButton = (
    <button
      type="button"
      className="cl-btn"
      aria-label={`${t("searchButton")} (⌘K)`}
      title={`${t("searchButton")} (⌘K / Ctrl-K)`}
      data-testid="search-trigger"
      onClick={() => setSearchOpen(true)}
    >
      <Search size={15} aria-hidden />
      <span className="cl-toolbar-label">{t("searchButton")}</span>
      <kbd className="cl-kbd cl-toolbar-label">⌘K</kbd>
    </button>
  );
  const aiButton =
    access.canPath("/ai") && !onAiPage ? (
      <button
        type="button"
        className="cl-btn cl-btn-primary"
        data-testid="ask-ai-trigger"
        aria-label={t("askAiButton")}
        title={t("askAiButton")}
        onPointerEnter={() => void loadAiChat()}
        onFocus={() => void loadAiChat()}
        onClick={openAi}
      >
        <Sparkles size={15} aria-hidden />
        <span className="cl-toolbar-label">{t("askAiButton")}</span>
      </button>
    ) : null;
  const accountMenu = status === "authenticated" && session?.email ? <AccountMenu email={session.email} signOut={signOut} /> : null;
  const roleIdentity = status === "authenticated" ? resolveRoleIdentity(session, brandQuery.data?.role, th) : null;
  const roleBadge = roleIdentity ? (
    <span
      className="cl-role-badge"
      data-testid="shell-role-badge"
      data-role-tier={roleIdentity.tier}
      title={roleIdentity.label}
    >
      <ShieldCheck size={13} aria-hidden />
      <span>{roleIdentity.label}</span>
    </span>
  ) : null;
  const syncChip = syncFailing ? (
    <span className="cl-badge" role="status" data-testid="sync-failing" title={t("syncFailingHint")}>
      <span className="cl-badge-dot" aria-hidden="true" style={{ background: "var(--warn)" }} />
      {t("syncFailing")}
    </span>
  ) : null;

  // Keyed: the 3D and 2D shells are different trees under the same root <div>; the key lets React keep the open
  // AI panel (a recording, an unsent question) when the scene falls back to 2D instead of remounting it.
  const overlays = (
    <Fragment key="overlays">
      {branches && (branchPickerForced || (branchPickerOpen && canSwitchBranch)) ? (
        <MobileBranchPicker
          view={branches}
          orgName={orgName}
          sessionId={session?.session_id ?? ""}
          canSeeAll={(shellRole === "owner" || shellRole === "admin") && (!branches.selectedId || sites.length > 1)}
          canSeeFinance={!botOnly && access.canPath("/finance")}
          forced={branchPickerForced}
          onClose={() => setBranchPickerOpen(false)}
        />
      ) : null}

      {!botOnly && aiOpen && canAi && !onAiPage ? (
        <div
          className="cl-drawer-backdrop"
          role="presentation"
          onClick={(e) => {
            if (e.target === e.currentTarget) setAiOpen(false);
          }}
        >
          <div className="cl-drawer cl-ai-dock" role="dialog" aria-modal="true" aria-label={t("askAiButton")} data-testid="ai-panel">
            <Suspense fallback={<div className="cl-page-sub">{t("loadingWorkspace")}</div>}>
              <LazyAiChat
                variant="panel"
                onClose={() => setAiOpen(false)}
                contextHint={pathname}
                seedPrompt={aiSeedPrompt}
                seedMode={aiSeedMode}
                seedSend={aiSeedSend}
                onSeedConsumed={() => setAiSeedPrompt(null)}
              />
            </Suspense>
          </div>
        </div>
      ) : null}

      {searchOpen && !botOnly ? (
        <ShellPortal>
          <div
            className="cl-modal-backdrop"
            style={{ maxHeight: "var(--vvh, 100dvh)" }}
            role="presentation"
            onClick={() => setSearchOpen(false)}
          >
            <div
              className="cl-modal"
              role="dialog"
              aria-modal="true"
              aria-label={t("searchButton")}
              onClick={(e) => e.stopPropagation()}
            >
              <div className="cl-row">
                <input
                  type="search"
                  className="cl-input flex-1"
                  autoFocus
                  aria-label={t("searchButton")}
                  placeholder={t("searchButton")}
                  value={searchTerm}
                  onChange={(e) => setSearchTerm(e.target.value)}
                />
                <button type="button" className="cl-btn cl-search-close" onClick={() => setSearchOpen(false)}>
                  Esc
                </button>
              </div>
              <div className="cl-nav" data-testid="search-results" style={{ maxHeight: 320, marginTop: 12, overflowY: "auto" }}>
                {/* The phone's 3D shell has no tab bar: its full menu, with categories and pins, opens from here. */}
                {mobileExecutive && access.canPath("/menu") && !searchTerm.trim() ? (
                  <Link to="/menu" className="cl-nav-link" data-testid="search-menu-link" onClick={() => setSearchOpen(false)}>
                    <span>{th ? "เมนูทั้งหมด" : "All menus"}</span>
                    <span className="cl-page-sub">{th ? "All menus" : "เมนูทั้งหมด"}</span>
                  </Link>
                ) : null}
                {searchTerm.trim() && !allRoutes.length ? (
                  <p className="cl-page-sub" role="status">{th ? "ไม่พบเมนูที่ตรงกับคำค้น" : "No results found"}</p>
                ) : null}
                {allRoutes.map((key) => (
                  <button
                    key={key}
                    type="button"
                    className="cl-nav-link"
                    onClick={() => {
                      setSearchOpen(false);
                      void navigate({ to: `/${key}` });
                    }}
                  >
                    <span>{routeTitle(key)}</span>
                    <span className="cl-page-sub">
                      {matchesBotAlias(key, searchTerm)
                        ? (th ? "แชตและบอท" : "Chat and bots")
                        : ROUTES_DICTIONARY[key][locale === "th" ? "en" : "th"]}
                    </span>
                  </button>
                ))}
              </div>
            </div>
          </div>
        </ShellPortal>
      ) : null}
    </Fragment>
  );

  const inboxScope = JSON.stringify([session?.org_id, session?.user_id, session?.operating_site, session?.session_id,
    session?.role, session?.roles, session?.permissions, access.customTabs, botOnly, access.harness]);
  const aiInbox = canBots && !!(access.harness || access.can("notifications") || botOnly || access.customTabs);
  const personalInbox = session?.user_id && (aiInbox || canWork)
    ? <PersonalInbox key={inboxScope} th={th} harness={access.harness} aiInbox={aiInbox}
        bots={bots.isSuccess ? bots.data.items.filter(b => !b.archived_at) : []} active={activeBot?.id}
        routineSearch={onAiPage ? search : undefined}
        openAssistant={id => {
          setActiveBotId(id);
          setMobileNavOpen(false);
          setHubOpen(false);
          if (!onAiPage || search) void navigate({to: "/ai", replace: onAiPage});
        }}
        work={work}
        myWork={canWork ? item => {
          setMobileNavOpen(false);
          setTarget(item ? { id: item.id, attempt: item.attempt, scope, consume: () => setTarget(null) } : null);
          void navigate({to: "/my-work"});
        } : undefined}
        leave={!botOnly && access.canPath("/self-service") ? () => void navigate({to: "/self-service"}) : undefined}
        reminders={!botOnly && access.canPath("/reminders") ? () => void navigate({to: "/reminders"}) : undefined}/>
    : null;

  if (botOnly) {
    // Never mount a conversation under a stale selection from another session.
    const assigned = canBots && bots.isSuccess && activeBot && activeBot.id === activeBotId;
    return (
      <OpenBotShellContext.Provider value={true}>
        <div className={`cl-shell openbot-shell is-bot-only${isMobile ? " is-openbot-mobile" : " is-2d-chat-first is-sidebar-collapsed"}`}>
          <div className="cl-main-wrap">
            <header className="cl-ob-topbar cl-bot-only-header">
              {branchChip}
              {assigned && activeBot ? (
                <>
                  {bots.data.items.length > 1 ? (
                    <select aria-label={th ? "เลือกบอท" : "Choose bot"} value={activeBot.id}
                      onChange={event => setActiveBotId(event.target.value)}>
                      {bots.data.items.map(bot => <option key={bot.id} value={bot.id}>{bot.name}</option>)}
                    </select>
                  ) : <strong className="cl-exec-topbar-title">{activeBot.name}</strong>}
                  {personalInbox}
                  <button type="button" aria-label={t("recentChats")} onClick={() => window.dispatchEvent(new CustomEvent("obserp:toggle-history"))}>
                    <MessageSquare size={19} aria-hidden />
                  </button>
                  <button type="button" aria-label={t("newChat")} onClick={handleSidebarNewChat}><Plus size={20} aria-hidden /></button>
                </>
              ) : null}
              <button type="button" aria-label={t("toggleTheme")} onClick={toggleTheme}>
                {resolvedTheme === "light" ? <Moon size={18} aria-hidden /> : <Sun size={18} aria-hidden />}
              </button>
              <button type="button" aria-label={t("switchLanguage")} onClick={toggleLocale}>{locale.toUpperCase()}</button>
              <button type="button" data-testid="logout-button" aria-label={t("signOut")} onClick={() => void signOut()}>
                <LogOut size={18} aria-hidden />
              </button>
            </header>
            <main id="content" className="cl-main" tabIndex={-1}>
              {!canAi ? <NoAccessPage /> : bots.isError ? (
                <button type="button" className="cl-btn" onClick={() => void bots.refetch()}>
                  {th ? "โหลดบอทอีกครั้ง" : "Retry loading bots"}
                </button>
              ) : bots.isSuccess && !activeBot ? (
                <BotAssignmentEmpty />
              ) : assigned && onAiPage && matchedPath === "/ai" ? content : null}
            </main>
          </div>
          {overlays}
          <div id="cl-portal-root" />
        </div>
      </OpenBotShellContext.Provider>
    );
  }

  if (shell3d) {
    // The 3D office is the base screen: no sidebar; a module opens in a panel over the scene.
    const atOffice = pathname === "/";
    const panelWidth = worldPanelWidth(width);
    const top = mobileExecutive ? topbarH : WORLD_TOPBAR;
    const inset: ViewInset = atOffice
      ? { top, right: 0, bottom: homeHud }
      : { top, right: Math.max(panelWidth + 16, panelRight), bottom: 0 };
    return (
      <OpenBotShellContext.Provider value={false}>
      <HomeAskDraft.Provider value={homeAskDraft}>
      <div className={`cl-shell is-3d${mobileExecutive ? " is-native" : ""}`} data-testid="shell-3d">
        <header ref={measureTopbar} className="cl-topbar cl-world-topbar">
          <div className="cl-topbar-left">
            <ObserpBrandMark size="sm" />
            <span className="cl-world-org" data-testid="office-org-name">{orgName}</span>
            {branchChip}
            {syncChip}
            {!mobileExecutive ? roleBadge : null}
          </div>
          <div className="cl-topbar-right" data-testid="topbar-controls">
            {personalInbox}
            {searchButton}
            {aiButton}
            {modeToggle}
            {accountMenu}
          </div>
        </header>
        {/* After the top bar so Tab reaches search, AI and the account menu first, then the zones. */}
        <Suspense fallback={null}>
          <LazyWorld3D home={atOffice} zone={officeZoneFor(pathname)} inset={inset} name={orgName} />
        </Suspense>
        {atOffice ? (
          <>
          {/* The scene itself is a 3D window too: back closes it and returns to the 2D pages. */}
          <WorldBackButton floating label={th ? "ปิดมุมมอง 3 มิติ" : "Close 3D view"} onPress={() => setMode("2d")} />
          <main id="content" ref={measureHomeHud} className="cl-world-home-wrap" tabIndex={-1}>
            <OfficeHome />
          </main>
          </>
        ) : (
          // Same keys and nesting as the 2D shell's page, so a drop to 2D (frame guard, lost GPU) keeps the page's state.
          // Avoid display:contents here: mutating it to display:flex on 3D->2D triggers a WKWebView hit-test/focus bug.
          <div key="page">
            <main key="content" id="content" ref={measurePanel} className="cl-main cl-world-panel" style={{ width: panelWidth }} tabIndex={-1}>
              {/* The scene's own name, not a fixed word. */}
              <WorldBackButton
                label={th ? `กลับ${OFFICE_ZONES.overview.labelTh}` : `Back to the ${OFFICE_ZONES.overview.label.toLowerCase()}`}
                onPress={() => void navigate({ to: "/" })}
              />
              <Fragment key="page">{content}</Fragment>
            </main>
          </div>
        )}
        {overlays}
        <div id="cl-portal-root" />
      </div>
      </HomeAskDraft.Provider>
      </OpenBotShellContext.Provider>
    );
  }

  const mobileChatActions = (
    <>
      <MenuItem testId="more-history" onSelect={() => {
        setHubOpen(false);
        window.dispatchEvent(new CustomEvent("obserp:toggle-history"));
      }}>
        <MessageSquare size={16} aria-hidden />
        {th ? "ประวัติแชท" : "Chat history"}
      </MenuItem>
      {access.can("assistant") && (!access.customTabs || access.canPath("/settings")) ? (
        <MenuItem testId="more-ai-settings" onSelect={() => setSettingsOpen(true)}>
          <Settings size={16} aria-hidden />
          {th ? "ตั้งค่า AI" : "AI settings"}
        </MenuItem>
      ) : null}
    </>
  );
  const railItems = railLinks(access, isMobile);
  // Every bar says in words where it goes, unless there are more places than names fit on a phone.
  const workBar = access.work ? BAR_LINKS.filter((l) => l.to === "/menu" || access.work!.bar.includes(l.to))
    : railItems.length <= 5 ? railItems.map((l) => BAR_LINKS.find((b) => b.to === l.to) ?? l) : undefined;
  if (isMobile && !access.work && !access.customTabs && !access.legacy && workBar && workBar.length < 5 && access.canPath(SELF_SERVICE_LINK.to)) {
    workBar.push(SELF_SERVICE_LINK);
  }
  const railLink = (item: RailLink, tab = false) => {
    const Icon = item.icon;
    const waiting = item.to === "/my-work" ? workWaiting : 0;
    const name = th ? item.th : item.en;
    const label = waiting ? `${name}, ${th ? `${waiting} งานที่ทำได้` : `${waiting} you can act on`}` : name;
    const active = pathname === item.to || pathname.startsWith(`${item.to}/`);
    return (
      <Link
        key={item.to}
        to={item.to}
        aria-label={label}
        title={label}
        data-testid={`${tab ? "mobile-tab" : "rail-link"}-${item.to.slice(1)}`}
        aria-current={active ? "page" : undefined}
        className={`${tab ? "cl-mobile-tab" : isMobile ? "cl-nav-link" : "cl-rail-link"}${active ? " is-active" : ""}`}
        onClick={() => {
          setMobileNavOpen(false);
          if (isMobile && item.to === "/ai") returnToHub();
        }}
      >
        <Icon size={isMobile ? 22 : 19} aria-hidden />
        {isMobile && (!tab || workBar) ? <span className="cl-nav-text">{name}</span> : null}
        {waiting ? <span className="cl-nav-count" aria-hidden data-testid={`${tab ? "tab" : "rail"}-work-count`}>{waiting > 99 ? "99+" : waiting}</span> : null}
      </Link>
    );
  };
  const aiReady = aiStatus.data?.available === true;
  const aiStatusLabel = aiStatus.data
    ? `${aiReady ? (th ? "AI ในเครื่องพร้อม" : "Local AI ready") : th ? "AI ในเครื่องไม่พร้อม" : "Local AI offline"} · ${localModelLabel(aiStatus.data)}`
    : th ? "กำลังตรวจ AI ในเครื่อง" : "Checking local AI";
  const companyPill = (sub: string) => (
    <Link to="/settings" disabled={!access.canPath("/settings")} className="cl-company-pill" data-testid="company-brand-pill" title={orgName}>
      <CompanyLogoBadge orgName={orgName} logoUrl={orgLogoUrl} size="sm" testId="company-brand-logo" />
      <div className="cl-company-meta">
        <span className="cl-company-name" data-testid="company-brand-name">{orgName}</span>
        <span className="cl-company-sub">{sub}</span>
      </div>
    </Link>
  );
  const botName = !th && activeBot?.is_system_default && activeBot.name === "ผู้ช่วยกลาง obserp"
    ? "obserp Assistant" : activeBot?.name ?? "obserp AI";

  return (
    <OpenBotShellContext.Provider value={true}>
    <HomeAskDraft.Provider value={homeAskDraft}>
    <div
      className={`cl-shell${mobileExecutive ? " is-mobile-exec" : " is-2d-chat-first"}${onAiPage ? " openbot-shell" : ""}${isMobile ? " is-openbot-mobile" : ""}${showHub ? " is-hub-open" : ""}${!isMobile && collapsed ? " is-sidebar-collapsed" : ""}`}
    >
      {mobileNavOpen ? (
        <div
          className="cl-mobile-backdrop"
          role="presentation"
          onClick={() => setMobileNavOpen(false)}
        />
      ) : null}
      {isMobile ? null : (
        <nav className="cl-rail" data-custom-tabs={access.customTabs ? true : undefined} data-testid="app-rail" aria-label={th ? "เมนูหลัก" : "Main menu"}>
          <Link to={homePath} className="cl-rail-brand" aria-label={orgName} title={orgName}>
            <ObserpBrandMark size="sm" />
          </Link>
          {railItems.length > 0 && <div className="cl-rail-nav">{railItems.map(item => railLink(item))}</div>}
          {canAi ? (
            <span
              className={`cl-rail-status${aiStatus.data ? (aiReady ? " is-ready" : " is-off") : ""}`}
              data-testid="rail-ai-status"
              role="status"
              aria-label={aiStatusLabel}
              title={aiStatusLabel}
            >
              <Cpu size={14} aria-hidden />
              <HostUsage />
            </span>
          ) : null}
          {modeToggle}
          {accountMenu}
        </nav>
      )}
      <aside
        className={`cl-sidebar${!isMobile && collapsed ? " is-collapsed" : ""}${mobileNavOpen ? " is-mobile-open" : ""}`}
        aria-label="Primary navigation"
        inert={isMobile && !mobileNavOpen}
      >
        {isMobile ? (
          <>
            <div className="cl-drawer-head-stack">
              {companyPill(routeTitle(activeRouteKey in ROUTES_DICTIONARY ? activeRouteKey : "dashboard"))}
              {roleBadge}
            </div>
            {branches && <OrganizationBranches view={branches} />}
            {railItems.length > 0 && <nav className="cl-nav" data-testid="workspace-nav">{railItems.map(item => railLink(item))}</nav>}
            {canAi && mobileNavOpen ? (
              <SidebarChatHistory enabled={ready} canErp={access.can("assistant")}
                botId={activeBotId} onSelectEntry={handleSidebarOpenChat} />
            ) : null}
            <div className="cl-exec-drawer-footer">
              <button
                type="button"
                className="cl-btn"
                data-testid="locale-toggle"
                onClick={toggleLocale}
                aria-label={t("switchLanguage")}
                title={t("switchLanguage")}
              >
                {locale.toUpperCase()}
              </button>
              <button
                type="button"
                className="cl-btn"
                aria-label={t("toggleTheme")}
                data-testid="theme-toggle"
                onClick={toggleTheme}
              >
                {resolvedTheme === "light" ? <Moon size={15} aria-hidden /> : <Sun size={15} aria-hidden />}
              </button>
              {status === "authenticated" ? (
                <button
                  type="button"
                  className="cl-btn"
                  aria-label={t("signOut")}
                  data-testid="logout-button"
                  onClick={() => void signOut()}
                >
                  <LogOut size={15} aria-hidden />
                  <span>{t("signOut")}</span>
                </button>
              ) : null}
            </div>
            <div className="cl-drawer-dock">
              {canAi ? (
                <button type="button" className="cl-btn cl-btn-primary" data-testid="drawer-new-chat" onClick={handleSidebarNewChat}>
                  <Plus size={19} aria-hidden />{th ? "แชทใหม่" : "New"}
                </button>
              ) : null}
              <div className="cl-drawer-tools">
                <button type="button" data-testid="drawer-search" aria-label={t("searchButton")}
                  onClick={() => { setMobileNavOpen(false); setSearchOpen(true); }}>
                  <Search size={20} aria-hidden />
                </button>
                {access.canPath("/settings") ? (
                  <Link to="/settings" data-testid="drawer-settings" aria-label={routeTitle("settings")} onClick={() => setMobileNavOpen(false)}>
                    <Settings size={20} aria-hidden />
                  </Link>
                ) : null}
              </div>
            </div>
          </>
        ) : onAiPage && canAi ? (
          <BotThreadPanel
            enabled={ready && !collapsed}
            canErp={access.can("assistant")}
            activeBotId={activeBotId}
            onSelectBot={selectBot}
            onSelectEntry={handleSidebarOpenChat}
            onNewChat={handleSidebarNewChat}
            onCreateBot={canCreateBot ? () => setCreateBotOpen(true) : undefined}
          />
        ) : (
          <>
            <button
              type="button"
              className="cl-sidebar-action cl-sidebar-search"
              data-testid="sidebar-search-trigger"
              aria-label={`${t("searchButton")} (⌘K)`}
              title={`${t("searchButton")} (⌘K / Ctrl-K)`}
              onClick={() => {
                setMobileNavOpen(false);
                setSearchOpen(true);
              }}
            >
              <Search size={15} aria-hidden />
              <span className="cl-nav-text">{t("searchButton")}</span>
              <kbd className="cl-kbd cl-nav-text">⌘K</kbd>
            </button>
            {sidebarNav(15)}
            <div className="cl-sidebar-footer">{companyPill(t("brandSubtitle"))}</div>
          </>
        )}
      </aside>

      <div key="page" className="cl-main-wrap">
        {isMobile ? (
          <header className="cl-exec-topbar cl-ob-topbar">
            {onAiPage && !showHub && canAi ? (
              <>
                <button
                  type="button"
                  className="cl-exec-icon-btn"
                  data-testid="hub-back"
                  aria-label={th ? "กลับไปหน้าบอท" : "Back to bots"}
                  onClick={returnToHub}
                >
                  <ChevronLeft size={20} aria-hidden />
                </button>
                {activeBot ? <BotBadge bot={activeBot} /> : null}
                <span className="cl-exec-topbar-title" data-testid="ai-active-bot">{botName}</span>
                {branchChip}
                {personalInbox}
                <MenuButton
                  className="cl-ob-more"
                  label={th ? "ตัวเลือกแชท" : "Chat options"}
                  testId="chat-more-menu"
                  trigger={<MoreHorizontal size={20} aria-hidden />}
                >
                  <MenuItem testId="more-new-chat" onSelect={handleSidebarNewChat}>
                    <Plus size={16} aria-hidden />
                    {t("newChat")}
                  </MenuItem>
                  {activeBot && canCreateBot ? (
                    <MenuItem testId="more-bot-settings" onSelect={() => setInspectorOpen(true)}>
                      <SlidersHorizontal size={16} aria-hidden />
                      {th ? "ตั้งค่าบอท" : "Bot settings"}
                    </MenuItem>
                  ) : null}
                  {mobileChatActions}
                  <MenuItem testId="more-locale" keepOpen onSelect={toggleLocale}>
                    <Languages size={16} aria-hidden />
                    {th ? "ภาษา TH/EN" : "Language TH/EN"}
                  </MenuItem>
                  {canSwitchBranch && !branches?.switching ? (
                    <MenuItem testId="more-branch" onSelect={() => setBranchPickerOpen(true)}>
                      <Building2 size={16} aria-hidden />
                      {th ? "เปลี่ยนสาขา" : "Switch branch"}
                    </MenuItem>
                  ) : null}
                </MenuButton>
              </>
            ) : (
              <>
                <button
                  type="button"
                  className="cl-exec-icon-btn cl-mobile-menu-btn"
                  aria-label={t("toggleSidebar")}
                  data-testid="mobile-menu-toggle"
                  onClick={() => setMobileNavOpen((o) => !o)}
                >
                  <PanelLeft size={20} aria-hidden />
                </button>
                {onAiPage ? (
                  <span className="cl-ob-status-pill" data-testid="hub-ai-status" title={aiStatusLabel}>
                    <span className={`cl-ob-status-dot${aiReady ? " is-ready" : ""}`} aria-hidden />
                    <span>{aiStatus.data ? localModelLabel(aiStatus.data) : th ? "AI ในเครื่อง" : "Local AI"}</span>
                  </span>
                ) : (
                  <span className="cl-exec-topbar-title">{activeHeaderTitle}</span>
                )}
                {branchChip}
                {personalInbox}
                {onAiPage ? (
                  <MenuButton
                    className="cl-ob-more"
                    label={th ? "ตัวเลือก" : "Options"}
                    testId="hub-more-menu"
                    trigger={<MoreHorizontal size={20} aria-hidden />}
                  >
                    {canCreateBot ? (
                      <MenuItem testId="more-create-bot" onSelect={() => setCreateBotOpen(true)}>
                        <Plus size={16} aria-hidden />
                        {th ? "สร้างบอทใหม่" : "New bot"}
                      </MenuItem>
                    ) : null}
                    {canAi ? mobileChatActions : null}
                    <MenuItem testId="more-theme" keepOpen onSelect={toggleTheme}>
                      {resolvedTheme === "light" ? <Moon size={16} aria-hidden /> : <Sun size={16} aria-hidden />}
                      {th ? "ธีม" : "Theme"}
                    </MenuItem>
                    <MenuItem testId="more-locale" keepOpen onSelect={toggleLocale}>
                      <Languages size={16} aria-hidden />
                      {th ? "ภาษา TH/EN" : "Language TH/EN"}
                    </MenuItem>
                  </MenuButton>
                ) : canAi ? (
                  <Link
                    to="/ai"
                    className="cl-exec-icon-btn"
                    aria-label={t("askAiButton")}
                    title={t("askAiButton")}
                    data-testid="exec-ai-agent-link"
                  >
                    <MessageSquare size={20} aria-hidden />
                  </Link>
                ) : null}
              </>
            )}
          </header>
        ) : (
          <header className="cl-topbar cl-topbar-2d">
            <div className="cl-topbar-left">
              <button
                type="button"
                className="cl-btn cl-mobile-menu-btn"
                aria-label={t("toggleSidebar")}
                data-testid="mobile-menu-toggle"
                onClick={() => setMobileNavOpen((o) => !o)}
              >
                <PanelLeft size={16} aria-hidden />
              </button>
              <button
                type="button"
                className="cl-btn cl-sidebar-toggle"
                aria-label={t("toggleSidebar")}
                aria-pressed={!collapsed}
                data-testid="sidebar-toggle"
                onClick={() => setCollapsed((c) => !c)}
              >
                <PanelLeft size={16} aria-hidden />
              </button>
              {onAiPage ? (
                <>
                  {activeBot ? <BotBadge bot={activeBot} /> : null}
                  <span className="cl-topbar-ai-title" data-testid="ai-active-bot">{botName}</span>
                  {canAi ? (
                    <button
                      type="button"
                      className="cl-btn cl-topbar-icon"
                      data-testid="ai-new-thread"
                      aria-label={t("newChat")}
                      title={t("newChat")}
                      onClick={handleSidebarNewChat}
                    >
                      <Plus size={16} aria-hidden />
                    </button>
                  ) : null}
                  <span className="cl-topbar-privacy-pill" data-testid="ai-model-pill" title={aiStatusLabel}>
                    <ShieldCheck size={13} aria-hidden />
                    <span>{activeBot?.model_id || (aiStatus.data ? localModelLabel(aiStatus.data) : t("processedLocallyShort"))}</span>
                  </span>
                </>
              ) : (
                <span className="cl-topbar-route-title">{activeHeaderTitle}</span>
              )}
              {syncChip}
            </div>
            <div className="cl-topbar-right" data-testid="topbar-controls">
              {branchChip}
              {personalInbox}
              {roleBadge}
              {onAiPage ? (
                <>
                  {activeBot && canCreateBot ? (
                    <button
                      type="button"
                      className="cl-btn cl-topbar-icon"
                      data-testid="bot-inspector-toggle"
                      aria-label={th ? "ตั้งค่าบอท" : "Bot settings"}
                      title={th ? "ตั้งค่าบอท" : "Bot settings"}
                      aria-expanded={inspectorOpen}
                      onClick={() => setInspectorOpen((o) => !o)}
                    >
                      <PanelRight size={16} aria-hidden />
                    </button>
                  ) : null}
                </>
              ) : (
                <>
                  {searchButton}
                  {aiButton}
                </>
              )}
            </div>
          </header>
        )}

        {showHub ? (
          <MobileBotHub
            enabled={ready}
            activeBotId={activeBotId}
            onOpenBot={selectBot}
            onNewChat={() => {
              setHubOpen(false);
              handleSidebarNewChat();
            }}
            onCreateBot={canCreateBot ? () => setCreateBotOpen(true) : undefined}
          />
        ) : null}
        <main key="content" id="content" className="cl-main" tabIndex={-1}>
          <Fragment key="page">{content}</Fragment>
        </main>
      </div>
      {isMobile && ready && (access.work || railItems.some(item => item.to !== "/ai")) ? (
        <nav className={`cl-mobile-tabs${workBar ? " is-named" : ""}`} aria-label={th ? "เมนูหลัก" : "Main navigation"} data-testid="mobile-bottom-tabs">
          {(workBar ?? railItems).map(item => railLink(item, true))}
        </nav>
      ) : null}

      {inspectorOpen && activeBot ? (
        <Suspense fallback={null}>
          <LazyBotInspector
            botId={activeBot.id}
            onClose={() => setInspectorOpen(false)}
            onCloseSearch={searchOpen && !botOnly ? () => setSearchOpen(false) : undefined}
          />
        </Suspense>
      ) : null}
      {createBotOpen ? (
        <Suspense fallback={null}>
          <LazyBotCreate onClose={() => setCreateBotOpen(false)} onCreated={(bot) => { setCreateBotOpen(false); selectBot(bot); }} />
        </Suspense>
      ) : null}
      {settingsOpen && isMobile ? (
        <Suspense fallback={null}>
          <LazyAiSettings onClose={() => setSettingsOpen(false)} />
        </Suspense>
      ) : null}
      {overlays}
      <div id="cl-portal-root" />
    </div>
    </HomeAskDraft.Provider>
    </OpenBotShellContext.Provider>
  );
}
