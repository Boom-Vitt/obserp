import {
  FolderKanban,
  Package,
  Settings,
  ShoppingCart,
  Sparkles,
  UserRound,
  Users,
  Wallet,
  type LucideIcon,
} from "lucide-react";
import { FileText } from "lucide-react";
import type { ComponentType } from "react";
import capabilities from "../../../obserp/internal/erpwire/capabilities.json";
import { matchesBotAlias, matchesWorkflowAlias, NAV_SECTIONS, ROUTE_ICONS } from "../components/AppShell";
import { ERP_HUB_GROUPS, type Access } from "./access";
import { fetchJSON } from "./api";
import { ROUTES_DICTIONARY, type RouteKey } from "./i18n";

export type MenuCategoryKey = "sales" | "finance" | "supply" | "people" | "work" | "team" | "ai" | "settings";
// The ERP hub page is not an entry: the menu lists its pages instead.
type MenuKey = Exclude<RouteKey, "erp">;

export const MENU_CATEGORIES: ReadonlyArray<{ key: MenuCategoryKey; th: string; en: string; icon: LucideIcon }> = [
  { key: "ai", th: "AI และโรงงานข้อมูล", en: "AI & Data Factory", icon: Sparkles },
  { key: "sales", th: "ขาย", en: "Sales", icon: ShoppingCart },
  { key: "finance", th: "บัญชีและการเงิน", en: "Accounting & finance", icon: Wallet },
  { key: "supply", th: "จัดซื้อและคลัง", en: "Purchasing & stock", icon: Package },
  { key: "people", th: "บุคคล", en: "People", icon: UserRound },
  { key: "work", th: "โปรเจกต์และงาน", en: "Projects & work", icon: FolderKanban },
  { key: "team", th: "ทีมงาน", en: "Team", icon: Users },
  // shortcut: no branch switcher on this branch yet; add "เปลี่ยนสาขา" here when W10's branch chip lands.
  { key: "settings", th: "ตั้งค่า · ภาษา", en: "Settings · language", icon: Settings },
];

// The Record type makes the compiler reject a new sidebar route that has no phone category.
const CATEGORY_OF: Record<MenuKey, MenuCategoryKey> = {
  clients: "sales", deals: "sales", crm: "sales", telesale: "sales", pos: "sales",
  appointments: "sales", clinic: "sales", quotes: "sales", hospital: "sales",
  finance: "finance", expenses: "finance", reports: "finance", "erp-suite": "finance",
  purchases: "supply", vendors: "supply", requisitions: "supply", inventory: "supply", products: "supply", warehouse: "supply",
  hr: "people", payroll: "people", "org-chart": "people",
  today: "work", dashboard: "work", "my-work": "work", notes: "work", reminders: "work", drive: "work", learn: "work",
  chat: "team", meetings: "team", remote: "team", acl: "team",
  ai: "ai", "data-factory": "ai", "kb/manage": "ai", ocr: "ai",
  settings: "settings", workflows: "settings",
  planner: "supply", "clinic-charts": "sales", studio: "settings", "self-service": "people", withholding: "finance", close: "finance",
};

type Capability = keyof typeof capabilities;

// ERP suite access follows canPath and its per-tab modules, including tickets.
const ROUTE_CAPABILITY: Partial<Record<MenuKey, Capability>> = {
  acl: "team:manage",
  hospital: "profit:view",
  "kb/manage": "team:manage",
};

export interface MenuEntry {
  key: MenuKey;
  to: string;
  icon: ComponentType<{ size?: number; "aria-hidden"?: boolean }>;
  th: string;
  en: string;
  category: MenuCategoryKey;
}

// Every sidebar page in sidebar order (one-page sections are their own entry); the sidebar's one ERP entry
// stands for the hub, so the hub's pages take its place and the phone menu still lists every module.
const HUB_KEYS = ERP_HUB_GROUPS.flatMap((group) => group.paths.map((path) => path.slice(1) as MenuKey));
const MENU_KEYS = NAV_SECTIONS.flatMap((section): MenuKey[] =>
  section.link === "erp" ? HUB_KEYS : section.link ? [section.link] : (section.items as MenuKey[]),
);
// Finance and team shortcuts also appear in the ERP directory. Each pin needs a single destination.
const ALL_ENTRIES: MenuEntry[] = [...new Set(MENU_KEYS)].map((key) => ({
  key,
  to: `/${key}`,
  icon: ROUTE_ICONS[key] ?? FileText,
  ...ROUTES_DICTIONARY[key],
  th: key === "data-factory" ? "โรงงานข้อมูล" : ROUTES_DICTIONARY[key].th,
  category: CATEGORY_OF[key],
}));

// Role-only results stay conservative until a session confirms IT access.
const ADMIN_OR_PLATFORM_KEYS = new Set<MenuKey>(["remote", "data-factory", "studio", "settings", "acl"]);

/** The desktop sidebar's entries this role may open; an unknown role sees no gated entry. */
export function menuEntries(role: string | undefined, access?: Pick<Access, "canPath">): MenuEntry[] {
  return ALL_ENTRIES.filter((entry) => {
    if (access && !access.canPath(entry.to)) return false;
    if (ADMIN_OR_PLATFORM_KEYS.has(entry.key)) {
      const isAdmin = role === "owner" || role === "admin";
      const isPlatform = entry.key !== "remote" && (entry.key !== "data-factory" || !!access) && role === "technology_ops";
      if (!isAdmin && !isPlatform) return false;
    }
    const capability = ROUTE_CAPABILITY[entry.key];
    return !capability || (role !== undefined && (capabilities[capability] as readonly string[]).includes(role));
  });
}

export function searchMenu(entries: MenuEntry[], query: string): MenuEntry[] {
  const q = query.trim().toLowerCase();
  if (!q) return [];
  return entries.filter((e) =>
    matchesBotAlias(e.key, q) || matchesWorkflowAlias(e.key, q) || e.key.includes(q) || e.th.toLowerCase().includes(q) || e.en.toLowerCase().includes(q),
  );
}

/** Pinned entries in sidebar order; a pin the role may no longer open is not shown. */
export function pinnedEntries(entries: MenuEntry[], pins: readonly string[]): MenuEntry[] {
  return entries.filter((e) => pins.includes(e.key));
}

const PINS_URL = "/api/v2/workspace/menu-pins";

export async function fetchMenuPins(): Promise<string[]> {
  return (await fetchJSON<{ keys: string[] }>(PINS_URL)).keys;
}

export async function saveMenuPins(keys: string[]): Promise<string[]> {
  return (await fetchJSON<{ keys: string[] }>(PINS_URL, { method: "PUT", body: JSON.stringify({ keys }) })).keys;
}
