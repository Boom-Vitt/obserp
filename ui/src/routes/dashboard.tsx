import { useQuery, type UseQueryResult } from "@tanstack/react-query";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { Mic, Send, ShieldCheck, Sparkles } from "lucide-react";
import { createContext, lazy, Suspense, useCallback, useContext, useEffect, useRef, useState, type FormEvent } from "react";
import { AccessLink } from "../components/AccessLink";
import { useAccess, useAuthSession } from "../components/AuthGate";
import { branchLabel } from "../components/MobileBranchPicker";
import { MetricStrip, type MetricTone } from "../components/ui/MetricStrip";
import { fetchJSON, type ModuleListResponse } from "../lib/api";
import { bahtStringToSatang, formatBahtWhole } from "../lib/money";
import { AI_HOME_QUERY_KEY, aiHomeTrust, type AIHomeStatus } from "../lib/aiHome";
import { impactAccess } from "../lib/feedbackSpeedApi";
import { PulseSurveyModal } from "../components/feedback/PulseSurveyModal";
import { fetchAiApprovals } from "../lib/erpSuiteApi";
import { useI18n } from "../lib/i18n";
import { bangkokToday, thaiDay } from "../lib/mobileHome";
import { OFFICE_ZONES } from "../lib/office-world";
import { isNativeMobileShell } from "../lib/platform";
import { reminderKeys } from "../lib/reminders";
import { holdReload } from "../lib/servedBuild";

interface FinanceOverviewResponse {
  snapshot?: {
    cash_baht?: string;
    receivable_baht?: string;
    payable_baht?: string;
    invoiced_total_satang?: number;
    pending_expense_claims_satang?: number;
    pipeline_satang?: number;
  };
}

// recharts stays out of the entry bundle: the panel loads only for Owner/IT/Exec.
const ExecutiveImpactPanel = lazy(() => import("../components/feedback/ExecutiveImpactPanel"));

const PENDING = new Set(["pending", "submitted", "pending_approval", "awaiting_approval"]);

/** Rows still waiting for someone to approve them. */
export function countPending(items: ModuleListResponse["items"] | undefined): number {
  return (items ?? []).filter((row) => PENDING.has(String(row.status ?? "").toLowerCase())).length;
}

const IN_PROGRESS = new Set(["draft", ...PENDING]);

/** Drafts and submitted rows, optionally only those one person requested: a staff member's own open requests. */
export function countInProgress(items: ModuleListResponse["items"] | undefined, requestedBy?: string): number {
  return (items ?? []).filter(
    (row) => IN_PROGRESS.has(String(row.status ?? "").toLowerCase()) && (!requestedBy || row.requested_by === requestedBy),
  ).length;
}

export function countOverdue(items: ModuleListResponse["items"] | undefined): number {
  return (items ?? []).filter((row) => String(row.status ?? "").toLowerCase() === "overdue").length;
}

export function countUnpaid(items: ModuleListResponse["items"] | undefined): number {
  return (items ?? []).filter((row) => {
    const s = String(row.status ?? "").toLowerCase();
    return s === "sent" || s === "unpaid" || s === "partial" || s === "partially_paid" || s === "overdue";
  }).length;
}

export interface ErpHubSummary {
  as_of?: string;
  modules?: {
    finance?: { invoices?: number; unpaid?: number; overdue?: number };
    expenses?: { total?: number; pending?: number };
    quotes?: { total?: number; open?: number };
    purchases?: { total?: number; open?: number };
    vendors?: { total?: number };
    requisitions?: { total?: number; pending?: number };
    inventory?: { products?: number; warehouses?: number; low_stock?: number; expiring_lots?: number };
    products?: { total?: number };
    clients?: { total?: number };
    deals?: { total?: number; open?: number };
    crm?: { open?: number };
    telesale?: { calls?: number };
    clinic?: { rooms?: number; appointments_today?: number };
    clinic_charts?: { charts?: number };
    hr?: { employees?: number; leave_pending?: number };
    payroll?: { runs?: number };
    erp_suite?: {
      work_orders_open?: number;
      tickets_open?: number;
      close_status?: string;
      expiring_lots?: number;
      held_bills?: number;
      leave_records?: number;
      projects?: number;
      vehicles?: number;
      equipment?: number;
    };
    drive?: { files?: number; sops?: number };
    meetings?: { today?: number; upcoming?: number };
    reminders?: { pending?: number };
    chat?: { channels?: number; unread?: number };
    notes?: { total?: number };
    ocr?: { pending?: number };
    studio?: { models?: number };
  };
}

export function useErpHubSummary(enabled: boolean) {
  const { session } = useAuthSession();
  return useQuery({
    queryKey: reminderKeys(session).hub,
    queryFn: ({ signal }) => fetchJSON<ErpHubSummary>("/api/v2/erp/hub-summary", { signal }),
    enabled,
    staleTime: 30_000,
    refetchOnMount: "always",
    retry: false,
  });
}

// One home for the desktop window, the phone and the iPad.
export function DashboardPage() {
  return <ExecutiveHome />;
}

type WorkPath = "/expenses" | "/requisitions" | "/ai" | "/finance" | "/ocr" | "/reminders" | "/drive" | "/erp-suite" | "/clinic" | "/hr" | "/close";
type TodoItem = [to: WorkPath, label: string, count?: number | string | null, search?: Record<string, number | string>, itemKey?: string];

/** The five money figures of the home page; each shows only when the user may open its page. */
export function useHomeKpis() {
  const th = useI18n().locale === "th";
  const tx = (a: string, b: string) => (th ? a : b);
  const { ready, session } = useAuthSession();
  const access = useAccess();
  const canFinance = access.canPath("/finance");
  const finance = useQuery({
    queryKey: ["finance", "overview"],
    queryFn: () => fetchJSON<FinanceOverviewResponse>("/api/v2/finance/overview"),
    enabled: ready && canFinance,
    staleTime: 30_000,
    retry: false,
  });
  const snap = finance.data?.snapshot;
  // A failed call shows a dash and a loading one an ellipsis, never a ฿0 that reads as a live figure.
  const waiting = finance.isError ? "—" : finance.isPending ? "…" : null;
  // A figure the snapshot does not carry is left out, never shown as 0.
  const baht = (v: string | undefined) => waiting ?? (v == null ? null : formatBahtWhole(bahtStringToSatang(v) ?? 0));
  const satang = (v: number | undefined) => waiting ?? (v == null ? null : formatBahtWhole(Number(v)));
  const cashVal = baht(snap?.cash_baht);
  const kpis = canFinance
    ? [
        {
          key: "revenue",
          label: tx("รายได้ (ออกใบแจ้งหนี้แล้ว)", "Revenue invoiced"),
          value: satang(snap?.invoiced_total_satang),
          to: "/finance" as const,
          tone: "positive" as MetricTone,
          badge: tx("รายได้", "Revenue"),
        },
        {
          key: "cash",
          label: tx("เงินสดคงเหลือ", "Cash"),
          value: cashVal,
          to: "/finance" as const,
          tone: (cashVal && cashVal.startsWith("-") ? "danger" : "positive") as MetricTone,
          badge: tx("สภาพคล่อง", "Liquidity"),
        },
        {
          key: "receivable",
          label: tx("ลูกหนี้ค้างรับ", "Receivables"),
          value: baht(snap?.receivable_baht),
          to: "/finance" as const,
          tone: "warning" as MetricTone,
          badge: tx("รอรับชำระ", "Unpaid"),
        },
        {
          key: "claims",
          label: tx("ค่าใช้จ่ายรออนุมัติ", "Expenses awaiting approval"),
          value: satang(snap?.pending_expense_claims_satang),
          to: "/expenses" as const,
          tone: "warning" as MetricTone,
          badge: tx("รออนุมัติ", "Pending"),
        },
        {
          key: "pipeline",
          label: tx("ดีลขายที่กำลังเจรจา", "Open sales pipeline"),
          value: satang(snap?.pipeline_satang),
          to: "/deals" as const,
          tone: "info" as MetricTone,
          badge: access.full ? tx("รวมทั้งบริษัท", "Company total") : tx("ยอดตามสิทธิ์", "Authorized total"),
          subtitle: session?.operating_site ? tx("ดูดีลสาขาที่เลือก", "View selected branch deals") : undefined,
        },
      ].filter((k): k is typeof k & { value: string } => k.value !== null && access.canPath(k.to))
    : [];
  return { kpis, finance };
}

export function HomeKpis({
  kpis,
}: {
  kpis: ReadonlyArray<{ key: string; label: string; value: string | null; to: string; tone?: MetricTone; badge?: string; subtitle?: string }>;
}) {
  const items = kpis
    .filter((k): k is typeof k & { value: string } => k.value !== null)
    .map((k) => ({
      key: k.key,
      label: k.label,
      value: k.value,
      to: k.to,
      tone: k.tone ?? ("info" as MetricTone),
      badge: k.badge,
      subtitle: k.subtitle,
      testId: `kpi-${k.key}`,
    }));
  return <MetricStrip items={items} testId="home-kpis" />;
}

/**
 * The home AI box's draft, held by the shell: a drop from 3D to 2D (frame guard, lost GPU) at the
 * 3D home lands on the 2D home, another page, and the box there starts from this draft.
 */
export const HomeAskDraft = createContext<{
  current: string;
  workReturn?: { from: string; to: WorkPath };
} | null>(null);

/** One AI box: a question is sent at once as a new chat in the AI panel; an empty one opens the chat. */
function HomeAsk() {
  const th = useI18n().locale === "th";
  const tx = (a: string, b: string) => (th ? a : b);
  const navigate = useNavigate();
  const draft = useContext(HomeAskDraft);
  const [prompt, setDraft] = useState(() => draft?.current ?? "");
  const setPrompt = (text: string) => {
    setDraft(text);
    if (draft) draft.current = text;
  };
  const askAi = (e: FormEvent) => {
    e.preventDefault();
    const text = prompt.trim();
    if (!text) return void navigate({ to: "/ai" });
    window.dispatchEvent(new CustomEvent("obserp:ask-ai", { detail: { prompt: text, mode: "auto", send: true } }));
    setPrompt("");
  };
  // A draft here, also one carried over from the 3D view's box, holds a reload to a new build.
  const drafting = Boolean(prompt.trim());
  useEffect(() => (drafting ? holdReload() : undefined), [drafting]);
  return (
    <form className="cl-card cl-exec-ask flex-wrap" onSubmit={askAi} data-testid="home-ask">
      <Sparkles size={18} aria-hidden />
      <input
        className="cl-input min-w-[min(100%,180px)]! flex-1"
        aria-label={tx("ถาม AI", "Ask AI")}
        placeholder={
          isNativeMobileShell()
            ? tx("ถาม AI…", "Ask AI…")
            : tx("ถาม AI เช่น บิลค้างชำระเดือนนี้ หรือ ลาพักร้อนได้กี่วัน", "Ask AI, e.g. unpaid invoices, or vacation days")
        }
        value={prompt}
        onChange={(e) => setPrompt(e.target.value)}
        data-testid="home-ask-input"
      />
      <Link to="/ai" search={{ voice: 1 } as never} className="cl-btn" aria-label={tx("ถามด้วยเสียง", "Ask by voice")} data-testid="home-ask-voice">
        <Mic size={16} aria-hidden />
      </Link>
      <button type="submit" className="cl-btn cl-btn-primary" data-testid="home-ask-send">
        <Send size={14} aria-hidden />
        {tx("ถาม", "Ask")}
      </button>
    </form>
  );
}

/** The 3D office's floating overlay: the home page's AI box and its five figures. */
export function OfficeHome() {
  const access = useAccess();
  const { kpis } = useHomeKpis();
  return (
    <section className="cl-world-home" aria-label={useI18n().locale === "th" ? `ภาพรวม${OFFICE_ZONES.overview.labelTh}` : `${OFFICE_ZONES.overview.label} overview`} data-testid="office-home">
      {access.canPath("/ai") ? <HomeAsk /> : null}
      <HomeKpis kpis={kpis} />
      <RoleWork compact />
    </section>
  );
}

const requisitionsPath = "/api/v2/erp/procurement/requisitions";
const expensesPath = "/api/v2/finance/expenses";

function useWorkList<T>(path: string, key: readonly unknown[], enabled: boolean) {
  return useQuery({
    queryKey: key,
    queryFn: ({ signal }) => fetchJSON<T>(path, { signal }),
    enabled, staleTime: 30_000, retry: false,
  });
}

function useAiHome(enabled: boolean) {
  return useWorkList<AIHomeStatus>("/api/v2/ai/home", AI_HOME_QUERY_KEY, enabled);
}

// A refetch can keep the previous successful result even while its replacement is pending.
function settledWorkData<T>(query: UseQueryResult<T>): T | undefined {
  return query.isSuccess && query.fetchStatus === "idle" ? query.data : undefined;
}

function useRoleWork(hubSummary?: ErpHubSummary) {
  const { locale, routeTitle } = useI18n();
  const tx = (th: string, en: string) => locale === "th" ? th : en;
  const { ready, session } = useAuthSession();
  const access = useAccess();
  const canOpen = (path: WorkPath) => ready && access.canPath(path);
  const canFinance = canOpen("/finance");
  const canExpenses = canOpen("/expenses");
  const canReq = canOpen("/requisitions") && access.can("requisitions");
  const canApprovals = canOpen("/ai") && access.can("assistant");
  const canOcr = canOpen("/ocr");

  // BranchWorkspace gives each confirmed identity and branch its own QueryClient.
  const invoices = useWorkList<ModuleListResponse>("/api/v2/finance/invoices", ["finance", "invoices"], canFinance);
  const expenses = useWorkList<ModuleListResponse>(expensesPath, ["module", expensesPath], canExpenses);
  const requisitions = useWorkList<{ requisitions: Array<{ can_approve?: boolean; status?: string; requested_by?: string }> }>(
    requisitionsPath, [requisitionsPath], canReq,
  );
  const approvals = useQuery({
    queryKey: ["ai-harness", "approvals"],
    queryFn: fetchAiApprovals,
    enabled: canApprovals,
    staleTime: 10_000,
    retry: false,
  });
  const ocr = useAiHome(canOcr);

  const invoiceData = settledWorkData(invoices);
  const expenseData = settledWorkData(expenses);
  const requisitionData = settledWorkData(requisitions);
  const approvalData = settledWorkData(approvals);
  const ocrData = settledWorkData(ocr);
  const malformedOcr = canOcr && ocr.isSuccess && ocr.fetchStatus === "idle"
    && (ocrData == null || typeof ocrData !== "object" || Array.isArray(ocrData));
  const hub = hubSummary?.modules;
  const overdue = countOverdue(invoiceData?.items);
  const unpaid = countUnpaid(invoiceData?.items);
  const billCount = !invoiceData?.has_more ? (overdue || unpaid || null) : null;
  const expenseItem: TodoItem | false = canExpenses && !!expenseData && [
    "/expenses", access.full ? tx("ใบเบิกรออนุมัติ", "Claims to approve") : routeTitle("expenses"),
    expenseData.has_more ? null : access.full ? countPending(expenseData.items) : countInProgress(expenseData.items),
  ];

  // The server marks which requisitions this actor can decide, including delegated approvers.
  const reqRows = requisitionData?.requisitions;
  const reqDecisions = reqRows?.filter((row) => row.can_approve).length ?? 0;
  const reqItem: TodoItem | false = canReq && !!requisitionData && [
    "/requisitions", reqDecisions ? tx("ใบขอซื้อรออนุมัติ", "Requisitions to approve") : routeTitle("requisitions"),
    reqDecisions || (reqRows && session?.user_id ? countInProgress(reqRows, session.user_id) : null),
  ];
  const aiItem: TodoItem | false = canApprovals && !!approvalData && [
    "/ai", tx("ร่าง AI รออนุมัติ", "AI drafts awaiting approval"),
    approvalData.data.items.filter((a) => a.status === "PENDING_APPROVAL").length, { approvals: 1 },
  ];
  const remindersCount = hub?.reminders?.pending ?? null;
  const driveCount = hub?.drive ? ((hub.drive.files ?? 0) + (hub.drive.sops ?? 0)) : null;
  const expiringLots = hub?.inventory?.expiring_lots ?? hub?.erp_suite?.expiring_lots ?? null;
  const clinicToday = hub?.clinic?.appointments_today ?? null;
  const cmmsOpen = access.can("cmms") ? (hub?.erp_suite?.work_orders_open ?? 0) : 0;
  const ticketsOpen = access.can("tickets") ? (hub?.erp_suite?.tickets_open ?? 0) : 0;
  const leavePending = canOpen("/hr") ? (hub?.hr?.leave_pending ?? 0) : 0;
  const closeStatus = canOpen("/close") ? hub?.erp_suite?.close_status : undefined;
  const closeOpen = Boolean(closeStatus && closeStatus.toLowerCase() !== "closed" && closeStatus.toLowerCase() !== "approved");

  const candidates: Array<TodoItem | false> = [
    access.full && expenseItem,
    reqDecisions > 0 && reqItem,
    aiItem,
    canFinance && !!invoiceData && [
      "/finance", overdue ? tx("บิลเกินกำหนด", "Overdue bills") : tx("บิลค้างชำระ", "Unpaid bills"),
      billCount,
    ],
    canOcr && !!ocrData && !malformedOcr && ["/ocr", tx("ตรวจเอกสารสแกน", "Check scanned documents"), ocrData.ocr_pending],
    !access.full && expenseItem,
    reqDecisions === 0 && reqItem,
    canOpen("/reminders") && ["/reminders", routeTitle("reminders"), remindersCount || null],
    canOpen("/drive") && ["/drive",
      session?.has_published_documents ? tx("ระเบียบปฏิบัติ", "Published procedures") : routeTitle("drive"),
      driveCount || null],
    access.can("inventory") && canOpen("/erp-suite") && [
      "/erp-suite",
      expiringLots ? tx("ยา/พัสดุใกล้หมดอายุและรับสินค้า", "Expiring lots & goods receipts") : tx("ใบรับสินค้า", "Goods receipts"),
      expiringLots || null,
      { tab: "supply" },
    ],
    access.desk && canOpen("/clinic") && ["/clinic", routeTitle("clinic"), clinicToday || null],
    cmmsOpen > 0 && canOpen("/erp-suite") && ["/erp-suite", tx("ใบสั่งซ่อม CMMS ค้างอยู่", "Open CMMS work orders"), cmmsOpen, { tab: "ops" }, "erp-suite-cmms"],
    ticketsOpen > 0 && canOpen("/erp-suite") && ["/erp-suite", tx("ทิกเก็ต Helpdesk ค้างอยู่", "Open Helpdesk tickets"), ticketsOpen, { tab: "ops" }, "erp-suite-tickets"],
    leavePending > 0 && ["/hr", tx("คำขอลาพนักงานรออนุมัติ", "HR leave requests pending"), leavePending, undefined, "hr"],
    closeOpen && ["/close", tx("สถานะปิดงบประจำเดือน", "Month-end close status"), tx("เปิดอยู่", "Open"), undefined, "close"],
  ];
  const sources = [canExpenses && expenses, canReq && requisitions, canApprovals && approvals, canFinance && invoices, canOcr && ocr];
  return {
    visible: sources.some(Boolean) || candidates.some(Boolean),
    pending: sources.some((q) => q && (q.isPending || q.fetchStatus !== "idle")),
    failed: malformedOcr || sources.some((q) => q && q.isError && q.fetchStatus === "idle"),
    items: candidates.filter((item): item is TodoItem => Boolean(item && item[2] !== 0)),
  };
}

/** Same inbox in the office HUD, home page and ERP hub. */
export function RoleWork({ compact = false, hubSummary, title: customTitle }: { compact?: boolean; hubSummary?: ErpHubSummary; title?: string }) {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const work = useRoleWork(hubSummary);
  const title = customTitle ?? (th ? "งานของฉัน" : "My work");
  const draft = useContext(HomeAskDraft);
  const pathname = useRouterState({ select: (state) => state.location.pathname });
  const [returnTarget] = useState(() => draft?.workReturn?.from === pathname ? draft.workReturn : undefined);
  const focusRestored = useRef(false);
  // The old outlet can briefly mount under the destination URL. Only the originating route consumes the target.
  useEffect(() => {
    if (returnTarget && draft?.workReturn === returnTarget) delete draft.workReturn;
  }, [draft, returnTarget]);
  const restoreFocus = useCallback((link: HTMLAnchorElement | null) => {
    if (!link || focusRestored.current) return;
    const frame = requestAnimationFrame(() => {
      focusRestored.current = true;
      link.focus();
    });
    return () => cancelAnimationFrame(frame);
  }, []);
  if (!work.visible) return null;

  const status = work.failed ? "error" : work.pending ? "loading" : "empty";
  const inbox = (
    <section className="cl-card" aria-label={title} data-testid="home-todo">
      {!compact && <h2 className="text-sm font-semibold">{title}</h2>}
      {(status !== "empty" || !work.items.length) && (
        <p className="cl-page-sub" role={work.failed ? "alert" : "status"} data-testid={`home-todo-${status}`}>
          {work.failed ? t("loadFailed") : work.pending ? t("loadingWorkspace") : th ? "ไม่มีงานค้าง" : "No items waiting"}
        </p>
      )}
      {work.items.length > 0 && (
        <ul className="cl-exec-todo grid sm:grid-cols-2 xl:grid-cols-3">
          {work.items.map(([to, label, count, search, itemKey]) => (
            <li key={itemKey ?? to}>
              <AccessLink
                to={to} search={search} className="cl-exec-row hover:underline" data-testid={`todo-${itemKey ?? to.slice(1)}`}
                ref={to === returnTarget?.to ? restoreFocus : undefined}
                onClick={(event) => {
                  if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
                  if (draft) draft.workReturn = { from: pathname, to };
                }}
              >
                {label}
                {count != null && <strong className="tabular-nums">{count}</strong>}
              </AccessLink>
            </li>
          ))}
        </ul>
      )}
    </section>
  );

  if (!compact) return inbox;
  return (
    <details className="relative pointer-events-none!" open={Boolean(returnTarget)}>
      <summary className="cl-btn min-h-11 pointer-events-auto" style={{ borderColor: "var(--ring)" }} data-testid="office-work-entry">
        {title}
      </summary>
      <div className="absolute bottom-full z-10 mb-2 max-h-[60dvh] w-full max-w-xl overflow-auto pointer-events-auto rounded-lg">
        {inbox}
      </div>
    </details>
  );
}

export function ExecutiveHome() {
  const { locale, routeTitle } = useI18n();
  const th = locale === "th";
  const tx = (a: string, b: string) => (th ? a : b);
  const { branches, ready, session } = useAuthSession();
  const canAi = useAccess().canPath("/ai");
  const impact = impactAccess(session);
  const { kpis, finance } = useHomeKpis();
  const aiHome = useAiHome(ready && canAi);
  const view = aiHome.data ? aiHomeTrust(aiHome.data) : null;

  return (
    <section aria-labelledby="title-dashboard" className="cl-exec-home space-y-4" data-testid="exec-home">
      <header>
        <p className="cl-page-sub" data-testid="home-greeting">
          {tx("สวัสดี", "Hello")} · {thaiDay(bangkokToday())}
          {branches ? <> · <span data-testid="home-branch">{branchLabel(branches)}</span></> : null}
        </p>
        {/* The phone shell's top bar already shows the page name. */}
        <h1 id="title-dashboard" className={isNativeMobileShell() ? "cl-sr-input" : "cl-page-title"} data-testid="page-title">
          {routeTitle("dashboard")}
        </h1>
      </header>

      {canAi ? <HomeAsk /> : null}

      <HomeKpis kpis={kpis} />
      {finance.isError ? (
        <div className="cl-card cl-row" role="alert" data-testid="dashboard-error">
          <span className="cl-page-sub">{tx("โหลดตัวเลขการเงินไม่สำเร็จ", "Could not load the finance figures")}</span>
          <button type="button" className="cl-btn" onClick={() => void finance.refetch()}>
            {tx("ลองใหม่", "Retry")}
          </button>
        </div>
      ) : null}

      <RoleWork />

      {impact.view ? (
        <Suspense fallback={<p className="cl-page-sub">{tx("กำลังโหลดผลลัพธ์ AI…", "Loading AI impact…")}</p>}>
          <ExecutiveImpactPanel canManage={impact.manage} />
        </Suspense>
      ) : null}

      {canAi && ready ? <PulseSurveyModal /> : null}

      {canAi ? (
        <details className="cl-exec-trust" data-testid="home-trust">
          <summary className="min-h-11">
            <ShieldCheck size={15} aria-hidden />
            {!view
              ? tx("สถานะ AI", "AI status")
              : !view.localOnly
                ? tx("AI ไม่ได้ประมวลผลในเครื่อง ระบบจึงไม่ส่งคำถามออกไป", "The AI is not on this network, so no question is sent")
                : tx("AI ประมวลผลในเครื่อง · ข้อมูลไม่ออกนอกองค์กร", "AI runs on your own machine · data stays in the organisation")}
          </summary>
          {view ? (
            <dl className="cl-aihome-status">
              {view.security.map((row) => (
                <div key={row.label} data-ok={row.ok}>
                  <dt>{row.label}</dt>
                  <dd>{row.value}</dd>
                </div>
              ))}
            </dl>
          ) : aiHome.isError ? (
            <p className="cl-page-sub" role="alert">{tx("อ่านสถานะ AI ไม่สำเร็จ", "Could not read the AI status")}</p>
          ) : (
            <p className="cl-page-sub">{tx("กำลังอ่านสถานะ…", "Reading status…")}</p>
          )}
        </details>
      ) : null}
    </section>
  );
}
