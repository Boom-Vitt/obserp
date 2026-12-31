import { Link } from "@tanstack/react-router";
import {
  Activity,
  BookOpen,
  Briefcase,
  Building2,
  ChevronDown,
  ChevronRight,
  FileText,
  Landmark,
  Package,
  Search,
  ShoppingBag,
  X,
  type LucideIcon,
} from "lucide-react";
import { useState } from "react";
import { ROUTE_ICONS } from "../components/AppShell";
import { useAccess, useAuthSession } from "../components/AuthGate";
import { MetricStrip, type MetricItem } from "../components/ui/MetricStrip";
import { ERP_HUB_DEEP_LINKS, ERP_HUB_GROUPS, type ErpHubDeepLink } from "../lib/access";
import { ROUTES_DICTIONARY, useI18n, type RouteKey } from "../lib/i18n";
import { HomeKpis, RoleWork, useErpHubSummary, useHomeKpis, type ErpHubSummary } from "./dashboard";

type GroupId = (typeof ERP_HUB_GROUPS)[number]["id"];

const GROUP_ICONS: Record<GroupId, LucideIcon> = {
  my_work: Briefcase,
  commercial: ShoppingBag,
  finance: Landmark,
  supply_ops: Package,
  hr_hospital_admin: Building2,
};

const ROUTE_DESCRIPTIONS: Partial<Record<RouteKey, { th: string; en: string }>> = {
  dashboard: { th: "สรุปตัวเลขและสถานะงานประจำวัน", en: "Executive overview & daily status" },
  "self-service": { th: "ลางาน สลิปเงินเดือน และเบิกค่าใช้จ่ายส่วนตัว", en: "Personal leave, payslips & expense claims" },
  today: { th: "เคสที่เปิดอยู่ รอที่ไหน และช้ากี่เคส", en: "Open cases, where they wait and how many are late" },
  "my-work": { th: "งานที่รอคุณและทีม เรียงตามเวลาที่ต้องเสร็จ", en: "Work waiting for you and your team" },
  workflows: { th: "ใครทำต่อจากใคร ภายในกี่นาที และเตือนใครเมื่อช้า", en: "Who does what next, how fast, and who is told when it is late" },
  reminders: { th: "การเตือนของคุณในพื้นที่ทำงานนี้", en: "Your reminders in this workspace" },
  drive: { th: "ไฟล์เอกสารองค์กร นโยบาย และ SOP ควบคุม", en: "Workspace files, policies & controlled SOPs" },
  meetings: { th: "ตารางนัดประชุมออนไลน์และห้องประชุม", en: "Video meetings & team schedule" },
  chat: { th: "ห้องสื่อสารภายในและประกาศทีมปฏิบัติการ", en: "Internal channels & ops messaging" },
  notes: { th: "สมุดบันทึกงานและคู่มือปฏิบัติการ", en: "Operational notes & playbooks" },
  learn: { th: "หลักสูตรอบรมและสื่อการเรียนรู้ภายใน", en: "Internal courses & training catalog" },
  ai: { th: "ผู้ช่วย AI ค้นความรู้และร่างเอกสารงาน", en: "AI coworker for knowledge & workflow drafts" },
  ocr: { th: "สแกนใบเสร็จ เอกสาร และตรวจสอบก่อนบันทึก", en: "Receipt OCR scanning & review queue" },
  clients: { th: "ทะเบียนลูกค้าองค์กรและคู่สัญญา", en: "Corporate clients & contract accounts" },
  deals: { th: "ไปป์ไลน์ดีลขายและมูลค่าที่กำลังเจรจา", en: "Sales pipeline & active opportunities" },
  crm: { th: "กล่องข้อความลูกค้าและกลุ่มเป้าหมาย", en: "Customer inbox threads & segments" },
  telesale: { th: "รายการโทรติดตามและผลปิดการขาย", en: "Outbound call log & sales outcomes" },
  pos: { th: "ดูสินค้าและสถานะเอกสารหน้าร้าน", en: "Products and POS document status" },
  quotes: { th: "จัดทำและติดตามใบเสนอราคา", en: "Create & track customer quotations" },
  appointments: { th: "ตารางนัดหมายและปฏิทิน", en: "Appointment calendar" },
  clinic: { th: "คิวประชาสัมพันธ์และห้องตรวจวันนี้", en: "Hospital front-desk queue & rooms" },
  finance: { th: "ใบแจ้งหนี้ รับชำระ และสมุดบัญชีแยกประเภท", en: "Invoices, payments & general ledger" },
  withholding: { th: "หนังสือรับรองภาษีหัก ณ ที่จ่าย (50 ทวิ)", en: "Withholding tax certificates (50 Tawi)" },
  close: { th: "ตรวจสอบและอนุมัติปิดงบประจำเดือน", en: "Month-end close checklist & lock" },
  expenses: { th: "รายการเบิกจ่ายและอนุมัติค่าใช้จ่าย", en: "Expense claims & approval queue" },
  reports: { th: "งบการเงิน กระแสเงินสด และรายงานสรุป", en: "P&L, cash flow & financial statements" },
  requisitions: { th: "สร้างและอนุมัติใบขอซื้อพัสดุ (PR)", en: "Purchase requisitions & approvals" },
  purchases: { th: "ใบสั่งซื้อ (PO) และติดตามรับสินค้า", en: "Purchase orders & supplier deliveries" },
  vendors: { th: "ทะเบียนผู้ขาย เงื่อนไขเครดิต และประวัติ", en: "Suppliers, payment terms & history" },
  inventory: { th: "ยอดคงเหลือ ล็อตวันหมดอายุ และจุดสั่งซื้อ", en: "Stock on hand, FEFO lots & reorder" },
  products: { th: "แค็ตตาล็อกสินค้าและบริการ", en: "Products & service catalog" },
  warehouse: { th: "คลังกลาง สาขา และการโอนสต็อก", en: "Central stores, branches & transfers" },
  "erp-suite": { th: "ระบบ ERP 14 โมดูล บัญชี ซัพพลาย CMMS HR", en: "14-module ERP suite: GL, FEFO, CMMS, HR" },
  planner: { th: "วางแผนงานและติดตามความคืบหน้าโครงการ", en: "Executive workflow & project planner" },
  hr: { th: "ทะเบียนพนักงานและคำขอลาพักร้อน", en: "Employee directory & leave approvals" },
  payroll: { th: "คำนวณเงินเดือน ภาษี และประกันสังคม 2569", en: "Payroll runs, tax & 2026 SSO" },
  "org-chart": { th: "โครงสร้างองค์กร แผนก และสาขา", en: "Organization hierarchy & branches" },
  hospital: { th: "HIS-GL ค่าแพทย์ VAT ผสม คลังยา Longstay", en: "HIS tie-out, doctor fees, VAT & longstay" },
  "clinic-charts": { th: "เวชระเบียนเฉพาะทีมผู้รักษา (จำกัดสิทธิ์)", en: "Care-team clinical charts (restricted)" },
  studio: { th: "ออกแบบตารางและโมเดลข้อมูล Dynamic ORM", en: "Dynamic ORM schema & record studio" },
  "data-factory": { th: "สายพานนำเข้าเอกสารและข้อมูลฝึก AI", en: "Document ingestion & AI data pipelines" },
  "kb/manage": { th: "เผยแพร่และตรวจสอบบทความคลังความรู้", en: "Publish & audit knowledge base articles" },
  acl: { th: "กำหนดบทบาท สิทธิ์สาขา และบันทึกตรวจสอบ", en: "Roles, branch bindings & audit logs" },
  remote: { th: "สถานะเซิร์ฟเวอร์และอุปกรณ์เชื่อมต่อ", en: "Server runtime & paired edge devices" },
  settings: { th: "ข้อมูลองค์กร แบรนด์ และการตั้งค่าระบบ", en: "Organization profile & system settings" },
};

interface TileBadge {
  text: string;
  alert?: boolean;
}

function tileBadge(path: string, summary: ErpHubSummary | undefined, th: boolean): TileBadge | null {
  const m = summary?.modules;
  if (!m) return null;
  switch (path) {
    case "/finance":
      if (!m.finance) return null;
      if ((m.finance.overdue ?? 0) > 0) return { text: th ? `เกินกำหนด ${m.finance.overdue}` : `${m.finance.overdue} overdue`, alert: true };
      if ((m.finance.unpaid ?? 0) > 0) return { text: th ? `ค้างชำระ ${m.finance.unpaid}` : `${m.finance.unpaid} unpaid` };
      return m.finance.invoices ? { text: `${m.finance.invoices}` } : null;
    case "/expenses":
      if (!m.expenses) return null;
      if ((m.expenses.pending ?? 0) > 0) return { text: th ? `รออนุมัติ ${m.expenses.pending}` : `${m.expenses.pending} pending`, alert: true };
      return m.expenses.total ? { text: `${m.expenses.total}` } : null;
    case "/quotes":
      if (!m.quotes) return null;
      return m.quotes.open ? { text: th ? `เปิด ${m.quotes.open}` : `${m.quotes.open} open` } : (m.quotes.total ? { text: `${m.quotes.total}` } : null);
    case "/purchases":
      if (!m.purchases) return null;
      return m.purchases.open ? { text: th ? `ค้างรับ ${m.purchases.open}` : `${m.purchases.open} open` } : (m.purchases.total ? { text: `${m.purchases.total}` } : null);
    case "/vendors":
      return m.vendors?.total ? { text: `${m.vendors.total}` } : null;
    case "/requisitions":
      if (!m.requisitions) return null;
      if ((m.requisitions.pending ?? 0) > 0) return { text: th ? `รออนุมัติ ${m.requisitions.pending}` : `${m.requisitions.pending} pending`, alert: true };
      return m.requisitions.total ? { text: `${m.requisitions.total}` } : null;
    case "/inventory":
      if (!m.inventory) return null;
      if ((m.inventory.expiring_lots ?? 0) > 0) return { text: th ? `ใกล้หมดอายุ ${m.inventory.expiring_lots}` : `${m.inventory.expiring_lots} expiring`, alert: true };
      if ((m.inventory.low_stock ?? 0) > 0) return { text: th ? `ต่ำกว่าเกณฑ์ ${m.inventory.low_stock}` : `${m.inventory.low_stock} low`, alert: true };
      return m.inventory.products ? { text: `${m.inventory.products}` } : null;
    case "/products":
      return m.products?.total ? { text: `${m.products.total}` } : null;
    case "/warehouse":
      return m.inventory?.warehouses ? { text: th ? `${m.inventory.warehouses} คลัง` : `${m.inventory.warehouses} stores` } : null;
    case "/clients":
      return m.clients?.total ? { text: `${m.clients.total}` } : null;
    case "/deals":
      if (!m.deals) return null;
      return m.deals.open ? { text: th ? `เปิด ${m.deals.open}` : `${m.deals.open} open` } : (m.deals.total ? { text: `${m.deals.total}` } : null);
    case "/crm":
      return m.crm?.open ? { text: th ? `เปิด ${m.crm.open}` : `${m.crm.open} open` } : null;
    case "/telesale":
      return m.telesale?.calls ? { text: `${m.telesale.calls}` } : null;
    case "/clinic":
    case "/appointments":
      if (!m.clinic) return null;
      return m.clinic.appointments_today ? { text: th ? `วันนี้ ${m.clinic.appointments_today}` : `${m.clinic.appointments_today} today` } : (m.clinic.rooms ? { text: th ? `${m.clinic.rooms} ห้อง` : `${m.clinic.rooms} rooms` } : null);
    case "/clinic-charts":
      return m.clinic_charts?.charts ? { text: `${m.clinic_charts.charts}` } : null;
    case "/hr":
      if (!m.hr) return null;
      if ((m.hr.leave_pending ?? 0) > 0) return { text: th ? `ลาค้าง ${m.hr.leave_pending}` : `${m.hr.leave_pending} leave`, alert: true };
      return m.hr.employees ? { text: `${m.hr.employees}` } : null;
    case "/payroll":
      return m.payroll?.runs ? { text: `${m.payroll.runs}` } : null;
    case "/close": {
      const st = m.erp_suite?.close_status?.toLowerCase();
      if (!st) return null;
      const label =
        st === "closed" || st === "approved"
          ? th ? "ปิดงวดแล้ว" : "Closed"
          : st === "submitted"
            ? th ? "รออนุมัติ" : "Submitted"
            : th ? "เปิดอยู่" : "Open";
      return { text: label, alert: st !== "closed" && st !== "approved" };
    }
    case "/erp-suite":
      if (!m.erp_suite) return null;
      if ((m.erp_suite.work_orders_open ?? 0) + (m.erp_suite.tickets_open ?? 0) > 0) {
        const open = (m.erp_suite.work_orders_open ?? 0) + (m.erp_suite.tickets_open ?? 0);
        return { text: th ? `ค้าง ${open}` : `${open} open`, alert: true };
      }
      return null;
    case "/drive":
      if (!m.drive) return null;
      return ((m.drive.files ?? 0) + (m.drive.sops ?? 0)) > 0 ? { text: `${(m.drive.files ?? 0) + (m.drive.sops ?? 0)}` } : null;
    case "/meetings":
      if (!m.meetings) return null;
      return m.meetings.today ? { text: th ? `วันนี้ ${m.meetings.today}` : `${m.meetings.today} today` } : (m.meetings.upcoming ? { text: `${m.meetings.upcoming}` } : null);
    case "/reminders":
      return m.reminders?.pending ? { text: th ? `รอเตือน ${m.reminders.pending}` : `${m.reminders.pending} pending`, alert: true } : null;
    case "/chat":
      return m.chat?.channels ? { text: `${m.chat.channels}` } : null;
    case "/notes":
      return m.notes?.total ? { text: `${m.notes.total}` } : null;
    case "/ocr":
      return m.ocr?.pending ? { text: th ? `รอตรวจ ${m.ocr.pending}` : `${m.ocr.pending} pending`, alert: true } : null;
    case "/studio":
      return m.studio?.models ? { text: th ? `${m.studio.models} โมเดล` : `${m.studio.models} models` } : null;
    default:
      return null;
  }
}

function deepLinkBadge(link: ErpHubDeepLink, summary: ErpHubSummary | undefined, th: boolean): TileBadge | null {
  const s = summary?.modules?.erp_suite;
  if (!s) return null;
  if (link.id === "suite-accounting" && (s.held_bills ?? 0) > 0) {
    return { text: th ? `พักจ่าย ${s.held_bills}` : `${s.held_bills} held`, alert: true };
  }
  if (link.id === "suite-supply" && (s.expiring_lots ?? 0) > 0) {
    return { text: th ? `ใกล้หมดอายุ ${s.expiring_lots}` : `${s.expiring_lots} expiring`, alert: true };
  }
  if (link.id === "suite-ops" && (s.work_orders_open ?? 0) + (s.tickets_open ?? 0) > 0) {
    return { text: th ? `WO/Ticket ${(s.work_orders_open ?? 0) + (s.tickets_open ?? 0)}` : `${(s.work_orders_open ?? 0) + (s.tickets_open ?? 0)} open`, alert: true };
  }
  if (link.id === "suite-hr" && (s.leave_records ?? 0) > 0) {
    return { text: `${s.leave_records}` };
  }
  return null;
}

/** Complete ERP & Workspace Hub: search, executive KPIs, actionable work queue, and 5 RBAC-scoped domain groups. */
export function ErpHubPage() {
  const { locale, routeTitle } = useI18n();
  const th = locale === "th";
  const tx = (a: string, b: string) => (th ? a : b);
  const { ready } = useAuthSession();
  const access = useAccess();
  const [query, setQuery] = useState("");
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});

  const canFinance = access.canPath("/finance");
  const { kpis } = useHomeKpis();
  const hubSummary = useErpHubSummary(ready);
  const q = query.trim().toLowerCase();

  const toggleGroup = (id: string) => setCollapsed((prev) => ({ ...prev, [id]: !prev[id] }));

  const groups = ERP_HUB_GROUPS.map((g) => {
    const paths = g.paths.filter((p) => {
      if (!access.canPath(p)) return false;
      if (!q) return true;
      const key = p.slice(1) as RouteKey;
      const dict = ROUTES_DICTIONARY[key];
      const desc = ROUTE_DESCRIPTIONS[key];
      return (
        p.toLowerCase().includes(q) ||
        (dict?.th ?? "").toLowerCase().includes(q) ||
        (dict?.en ?? "").toLowerCase().includes(q) ||
        (desc?.th ?? "").toLowerCase().includes(q) ||
        (desc?.en ?? "").toLowerCase().includes(q)
      );
    });
    const deepLinks = ERP_HUB_DEEP_LINKS.filter((dl) => {
      if (dl.group !== g.id) return false;
      if (!access.canPath(dl.to) || !access.canAny(dl.modules)) return false;
      if (!q) return true;
      return (
        dl.th.toLowerCase().includes(q) ||
        dl.en.toLowerCase().includes(q) ||
        dl.descTh.toLowerCase().includes(q) ||
        dl.descEn.toLowerCase().includes(q) ||
        dl.tab.toLowerCase().includes(q)
      );
    });
    return { ...g, paths, deepLinks };
  }).filter((g) => g.paths.length > 0 || g.deepLinks.length > 0);

  const totalPermittedModules = groups.reduce((acc, g) => acc + g.paths.length + g.deepLinks.length, 0);
  const hubMods = hubSummary.data?.modules;
  const overdueBills = hubMods?.finance?.overdue ?? 0;
  const pendingQueue =
    (hubMods?.expenses?.pending ?? 0) +
    (hubMods?.requisitions?.pending ?? 0) +
    (hubMods?.hr?.leave_pending ?? 0) +
    (hubMods?.ocr?.pending ?? 0);
  const stockAlerts = (hubMods?.inventory?.expiring_lots ?? 0) + (hubMods?.inventory?.low_stock ?? 0);
  const openOps = (hubMods?.erp_suite?.work_orders_open ?? 0) + (hubMods?.erp_suite?.tickets_open ?? 0);
  const pulseMetrics: MetricItem[] = [
    ...(overdueBills > 0
      ? [{
          key: "overdue",
          label: tx("บิลเกินกำหนด", "Overdue invoices"),
          value: overdueBills,
          subtitle: tx("ต้องติดตามรับชำระ", "Requires collection"),
          badge: tx("เกินกำหนด", "Overdue"),
          tone: "danger" as const,
          to: access.canPath("/finance") ? "/finance" : undefined,
        }]
      : []),
    ...(pendingQueue > 0
      ? [{
          key: "pending",
          label: tx("รายการรออนุมัติ / ตรวจ", "Pending approvals"),
          value: pendingQueue,
          subtitle: tx("เบิกจ่าย ขอซื้อ ลา และ OCR", "Claims, PR, leave & OCR"),
          badge: tx("รอดำเนินการ", "Pending"),
          tone: "warning" as const,
          to: access.canPath("/expenses") ? "/expenses" : undefined,
        }]
      : []),
    ...(stockAlerts > 0
      ? [{
          key: "stock",
          label: tx("แจ้งเตือนคลัง / หมดอายุ", "Stock & expiry alerts"),
          value: stockAlerts,
          subtitle: tx("ต่ำกว่าเกณฑ์หรือใกล้หมดอายุ", "Low stock or expiring lots"),
          badge: tx("เสี่ยง", "Alert"),
          tone: "danger" as const,
          to: access.canPath("/inventory") ? "/inventory" : undefined,
        }]
      : []),
    ...(openOps > 0
      ? [{
          key: "ops",
          label: tx("งานซ่อมและทิกเก็ตค้าง", "Open CMMS & tickets"),
          value: openOps,
          subtitle: tx("ใบสั่งซ่อมและคำร้อง SLA", "Work orders & SLA queue"),
          badge: tx("เปิดอยู่", "Open"),
          tone: "warning" as const,
          to: access.canPath("/erp-suite") ? "/erp-suite" : undefined,
        }]
      : []),
    {
      key: "modules",
      label: tx("โมดูลที่เข้าถึงได้", "Permitted modules"),
      value: totalPermittedModules,
      subtitle: tx(`ครอบคลุม ${groups.length} หมวดงาน`, `Across ${groups.length} domains`),
      badge: tx("พร้อมใช้", "Active"),
      tone: "info" as const,
    },
  ].slice(0, 4);

  return (
    <div className="cl-erp-hub" data-testid="erp-hub">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="cl-page-title" data-testid="page-title">
            {routeTitle("erp")}
          </h1>
          <p className="cl-page-sub">
            {tx("ศูนย์รวมโมดูลธุรกิจ งานค้าง และเอกสารทั้งหมดตามสิทธิ์ของคุณ", "All business modules, pending work, and workspace tools permitted for your role.")}
          </p>
        </div>
        <label className="cl-menu-search min-w-[220px] max-w-sm flex-1" data-testid="erp-hub-search-wrap">
          <Search size={16} aria-hidden />
          <input
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={tx("ค้นหาโมดูล...", "Filter modules...")}
            aria-label={tx("ค้นหาโมดูลในศูนย์ ERP", "Filter ERP modules")}
            data-testid="erp-hub-search"
          />
          {query ? (
            <button
              type="button"
              className="ob-menu-search-clear"
              aria-label={tx("ล้างคำค้นหา", "Clear filter")}
              onClick={() => setQuery("")}
            >
              <X size={15} aria-hidden />
            </button>
          ) : null}
        </label>
      </header>

      {canFinance && kpis.length > 0 ? (
        <div data-testid="erp-hub-kpis">
          <HomeKpis kpis={kpis} />
        </div>
      ) : null}

      <MetricStrip
        compact
        items={pulseMetrics}
        testId="erp-hub-pulse"
        ariaLabel={tx("สรุปสถานะงาน ERP", "ERP operational summary")}
      />

      <RoleWork
        hubSummary={hubSummary.data}
        title={tx("งานค้าง / รออนุมัติ", "Pending work / Approvals")}
      />

      {groups.length === 0 ? (
        <p className="cl-card cl-page-sub" role="status" data-testid="erp-hub-empty">
          {tx("ไม่พบโมดูลที่ตรงกับคำค้นหา", "No permitted module matches your filter.")}
        </p>
      ) : (
        groups.map((g) => {
          const GroupIcon = GROUP_ICONS[g.id];
          const isCollapsed = !q && Boolean(collapsed[g.id]);
          const totalTiles = g.paths.length + g.deepLinks.length;
          return (
            <section
              key={g.id}
              className="cl-card space-y-3"
              data-testid={`erp-group-${g.id}`}
              aria-labelledby={`erp-group-${g.id}-title`}
            >
              <button
                type="button"
                className="flex min-h-[44px] w-full items-center justify-between gap-2 text-left"
                style={{ minHeight: 44 }}
                aria-expanded={!isCollapsed}
                onClick={() => toggleGroup(g.id)}
                data-testid={`erp-group-toggle-${g.id}`}
              >
                <span className="flex items-center gap-2">
                  <GroupIcon size={18} aria-hidden />
                  <h2 id={`erp-group-${g.id}-title`} className="text-base font-semibold">
                    {!access.hospital && g.id === "commercial"
                      ? tx("ขายและลูกค้า", "Commercial")
                      : !access.hospital && g.id === "hr_hospital_admin"
                        ? tx("บุคลากรและระบบ", "HR & admin")
                        : th ? g.th : g.en}
                  </h2>
                  <span className="cl-badge tabular-nums">{totalTiles}</span>
                </span>
                {isCollapsed ? <ChevronRight size={16} aria-hidden /> : <ChevronDown size={16} aria-hidden />}
              </button>

              {!isCollapsed ? (
                <div className="cl-erp-hub-links">
                  {g.paths.map((path) => {
                    const key = path.slice(1) as RouteKey;
                    const Icon = key === "kb/manage" ? BookOpen : (ROUTE_ICONS[key] ?? FileText);
                    const desc = ROUTE_DESCRIPTIONS[key];
                    const badge = tileBadge(path, hubSummary.data, th);
                    return (
                      <Link
                        key={path}
                        to={path as never}
                        className="cl-erp-hub-link"
                        data-testid={`erp-tile-${key.replace("/", "-")}`}
                      >
                        <div className="flex w-full flex-wrap items-center justify-between gap-2">
                          <span className="flex min-w-0 items-center gap-2">
                            <Icon size={17} className="shrink-0" aria-hidden />
                            <span className="cl-erp-hub-title">{routeTitle(key)}</span>
                          </span>
                          {badge ? (
                            <span
                              className="cl-badge tabular-nums"
                              data-alert={badge.alert ? "true" : undefined}
                              data-testid={`erp-badge-${key.replace("/", "-")}`}
                            >
                              {badge.text}
                            </span>
                          ) : null}
                        </div>
                        {desc ? (
                          <span className="cl-erp-hub-description">
                            {th ? desc.th : desc.en}
                          </span>
                        ) : null}
                      </Link>
                    );
                  })}

                  {g.deepLinks.map((dl) => {
                    const badge = deepLinkBadge(dl, hubSummary.data, th);
                    return (
                      <Link
                        key={dl.id}
                        to={dl.to as never}
                        search={{ tab: dl.tab } as never}
                        className="cl-erp-hub-link"
                        data-testid={`erp-deeplink-${dl.id}`}
                      >
                        <div className="flex w-full flex-wrap items-center justify-between gap-2">
                          <span className="flex min-w-0 items-center gap-2">
                            <Activity size={16} className="shrink-0" aria-hidden />
                            <span className="cl-erp-hub-title">{th ? dl.th : dl.en}</span>
                          </span>
                          {badge ? (
                            <span
                              className="cl-badge tabular-nums"
                              data-alert={badge.alert ? "true" : undefined}
                            >
                              {badge.text}
                            </span>
                          ) : null}
                        </div>
                        <span className="cl-erp-hub-description">
                          {th ? dl.descTh : dl.descEn}
                        </span>
                      </Link>
                    );
                  })}
                </div>
              ) : null}
            </section>
          );
        })
      )}
    </div>
  );
}
