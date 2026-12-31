import { onlineManager, useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useSearch } from "@tanstack/react-router";
import { RefreshCw, ShieldCheck } from "lucide-react";
import { useState, type KeyboardEvent, type ReactNode } from "react";
import { useAccess, useAuthSession } from "../../components/AuthGate";
import { useToast } from "../../components/ToastProvider";
import { AccountingAssetsTab } from "../../components/erp-suite/AccountingAssetsTab";
import "../../components/erp-suite/erp-suite.css";
import { HrDmsTab } from "../../components/erp-suite/HrDmsTab";
import { OperationsTab } from "../../components/erp-suite/OperationsTab";
import { SupplyChainTab } from "../../components/erp-suite/SupplyChainTab";
import { useErpTx } from "../../components/erp-suite/ui";
import {
  allocateErpFefo,
  closeErpFiscalPeriod,
  createErpCmmsWorkOrder,
  createErpHelpdeskTicket,
  ErpAuthError,
  ErpLeaveRefusal,
  ErpPeriodRefusal,
  fetchErpLotRecall,
  fetchErpOverview,
  formatBaht,
  postErpJournalEntry,
  postErpLeaveRequest,
  type ErpLeaveInput,
  postErpPayroll2026Calculate,
  postErpThreeWayMatch,
  reconcileErpBankLine,
} from "../../lib/erpSuiteApi";
import { allowedTabs, ERP_TAB_MODULES } from "../../lib/access";
import { useI18n } from "../../lib/i18n";

type ErpTabId = keyof typeof ERP_TAB_MODULES;
const periodKey = ["erp-suite", "period-lock"];
const offline = () => !onlineManager.isOnline() || navigator.onLine === false;

function revealSelectedTab(button: HTMLButtonElement | null) {
  button?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  const strip = button?.parentElement;
  if (!button || !strip || typeof ResizeObserver === "undefined") return;
  // Rotation can reset the strip's scroll position. Leave page scroll and focus alone.
  const observer = new ResizeObserver(() => {
    const tab = button.getBoundingClientRect();
    const bounds = strip.getBoundingClientRect();
    if (tab.left < bounds.left) strip.scrollLeft += tab.left - bounds.left;
    else if (tab.right > bounds.right) strip.scrollLeft += tab.right - bounds.right;
  });
  observer.observe(strip);
  return () => observer.disconnect();
}

export function ErpSuitePage() {
  const { ready, session } = useAuthSession();
  const { t } = useI18n();
  const { tx } = useErpTx();
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const search = useSearch({ strict: false }) as { tab?: unknown; ticket?: unknown };
  const access = useAccess();
  const TAB_IDS = allowedTabs(ERP_TAB_MODULES, access);
  const [tab, setTab] = useState<ErpTabId>(() =>
    TAB_IDS.includes(search.tab as ErpTabId) ? (search.tab as ErpTabId) : (TAB_IDS[0] ?? "accounting"),
  );
  const ticketPrefill = search.ticket != null ? String(search.ticket) : "";

  const overview = useQuery({
    queryKey: ["erp-suite", "overview"],
    queryFn: fetchErpOverview,
    enabled: ready,
    staleTime: 15_000,
    retry: false,
  });

  const refreshOverview = () => queryClient.invalidateQueries({ queryKey: ["erp-suite", "overview"] });

  const jeMutation = useMutation({
    mutationFn: postErpJournalEntry,
    onSuccess: async (res) => {
      pushToast(tx(`ผ่านรายการ ${res.data.entry_ref} แล้ว`, `Posted ${res.data.entry_ref}`), "success");
      await refreshOverview();
    },
  });

  const closing = useIsMutating({ mutationKey: periodKey });
  const periodMutation = useMutation({
    mutationKey: periodKey,
    retry: false,
    networkMode: "always", // Never queue a financial write for reconnect.
    mutationFn: async ({ period, signal }: { period: string; signal: AbortSignal }) => {
      // Query yields before dispatch. Retire a detached review, never interrupt a POST already sent.
      const current = queryClient.getQueryState(["erp-suite", "overview"]);
      if (signal.aborted || current?.data !== overview.data || current?.fetchStatus !== "idle" ||
          current.status !== "success" || current.isInvalidated || current.dataUpdatedAt !== overview.dataUpdatedAt) {
        throw new ErpPeriodRefusal("stale");
      }
      if (offline()) throw new ErpPeriodRefusal("offline");
      return (await closeErpFiscalPeriod(period)).data;
    },
    onSuccess: () => {
      // The receipt and the overview are independent. The panel checks that the lock is reflected.
      void refreshOverview().catch(() => undefined);
    },
  });

  const bankMutation = useMutation({
    mutationFn: ({ lineId, entryRef }: { lineId: string; entryRef: string }) =>
      reconcileErpBankLine(lineId, entryRef),
    onSuccess: async () => {
      pushToast(tx("กระทบยอดธนาคารเรียบร้อย", "Bank statement line reconciled"), "success");
      await refreshOverview();
    },
  });

  const woMutation = useMutation({
    mutationFn: createErpCmmsWorkOrder,
    onSuccess: async (res) => {
      pushToast(tx(`สร้างใบงาน ${res.data.wo_no} แล้ว`, `Created ${res.data.wo_no}`), "success");
      await refreshOverview();
    },
  });

  const ticketMutation = useMutation({
    mutationFn: createErpHelpdeskTicket,
    onSuccess: async (res) => {
      pushToast(tx(`เปิด Ticket ${res.data.ticket_no} แล้ว`, `Opened ${res.data.ticket_no}`), "success");
      await refreshOverview();
    },
  });

  const leaveMutation = useMutation({
    retry: false,
    networkMode: "always",
    mutationFn: async (input: ErpLeaveInput) => {
      if (offline()) throw new ErpLeaveRefusal("offline");
      const { data, recorded } = await postErpLeaveRequest(input);
      if (data.allowed && !recorded) throw new Error("Unconfirmed leave submission");
      return data;
    },
    onSuccess: (result) => {
      // Only the scoped HR panel announces a receipt. A refresh is independent of the write.
      if (result.allowed) void refreshOverview().catch(() => undefined);
    },
  });

  const head = (
    <header className="ex-head">
      <div>
        <h1 id="title-erp-suite" className="ex-title" data-testid="page-title">
          {tx("ระบบ ERP ครบวงจร", "Enterprise ERP Suite")}
        </h1>
        <p className="ex-lede">
          {tx(
            "บัญชีและสินทรัพย์ · คลังและตรวจรับสินค้า · ซ่อมบำรุงและการผลิต · บุคคลและเอกสารควบคุม",
            "Accounting & Assets · FEFO Supply Chain & 3-Way Match · CMMS/Helpdesk/MRP/Fleet · Thai 2026 Payroll, LPA No. 9, Shifts & DMS.",
          )}
        </p>
      </div>
      <div className="ex-badges">
        <span className="cl-badge whitespace-normal [overflow-wrap:anywhere]" data-testid="erp-suite-guard">
          <ShieldCheck size={14} className="shrink-0" aria-hidden />
          {tx("ยอดเงินแม่นยำ · บัญชีและปฏิบัติการ", "Exact amounts · Finance & operations")}
        </span>
        {overview.data ? (
          <span className="cl-badge" data-testid="erp-suite-source" data-source={overview.data.source}>
            {overview.data.source === "live" ? <span className="cl-badge-dot" aria-hidden /> : null}
            {overview.data.source === "live" ? tx("เชื่อมต่อข้อมูลจริง", "Live data") : tx("โหมดสาธิต Offline", "Fixture Fallback")}
          </span>
        ) : null}
        <button type="button" className="cl-btn" onClick={() => void overview.refetch()}>
          <RefreshCw size={14} aria-hidden />
          {t("refresh")}
        </button>
      </div>
    </header>
  );

  if (!overview.data) {
    return (
      <section className="ex-root" aria-labelledby="title-erp-suite">
        {head}
        {overview.isError ? (
          <div className="cl-card cl-row" role="alert" data-testid="erp-suite-error">
            <span>
              {overview.error instanceof ErpAuthError
                ? tx("สิทธิ์หรือการลงชื่อเข้าใช้ไม่ผ่านการตรวจสอบ", "Session or role authorization failed.")
                : t("loadFailed")}{" "}
              <span className="cl-page-sub">{overview.error.message}</span>
            </span>
            <button type="button" className="cl-btn" onClick={() => void overview.refetch()}>
              {t("retry")}
            </button>
          </div>
        ) : (
          <p className="cl-page-sub" role="status">
            {t("loadingWorkspace")}
          </p>
        )}
      </section>
    );
  }

  const { source, data } = overview.data;
  const openUnmatchedBank = data.accounting.bank_lines.filter((b) => b.status === "UNMATCHED").length;
  const heldMatches = data.supply_chain.three_way_matches.filter((m) => m.status === "HELD").length;
  const openTickets = data.operations.helpdesk_tickets.filter((tk) => tk.status !== "RESOLVED").length;
  const totalMrr = access.can("subscriptions") ? data.hr_dms.mrr_satang : undefined;

  const allTabs: Array<{ id: ErpTabId; label: string; figure: string; unit: string }> = [
    {
      id: "accounting",
      label: tx("1. บัญชีและสินทรัพย์", "1. Accounting & Assets"),
      figure: `${openUnmatchedBank}`,
      unit: tx("รอจับคู่ธนาคาร", "unmatched bank"),
    },
    {
      id: "supply",
      label: tx("2. คลังและตรวจรับ", "2. Supply Chain & FEFO"),
      figure: `${heldMatches}`,
      unit: tx("บิลกักรอตรวจ", "held 3-way"),
    },
    {
      id: "ops",
      label: tx("3. ซ่อมบำรุงและการผลิต", "3. Operations & CMMS"),
      figure: `${openTickets}`,
      unit: tx("งานแจ้งซ่อมค้าง", "active tickets"),
    },
    {
      id: "hr",
      label: tx("4. บุคคลและเอกสาร", "4. HR 2026 & DMS"),
      figure: totalMrr == null ? "—" : formatBaht(totalMrr),
      unit: tx("รายได้สัญญารายเดือน", "Monthly recurring revenue"),
    },
  ];
  const tabs = allTabs.filter((item) => TAB_IDS.includes(item.id));

  const onTabKey = (e: KeyboardEvent<HTMLDivElement>) => {
    const idx = TAB_IDS.indexOf(tab);
    const last = TAB_IDS.length - 1;
    const next = { ArrowRight: idx === last ? 0 : idx + 1, ArrowLeft: idx === 0 ? last : idx - 1, Home: 0, End: last }[e.key];
    if (next === undefined) return;
    e.preventDefault();
    setTab(TAB_IDS[next]);
    document.getElementById(`ex-tab-${TAB_IDS[next]}`)?.focus();
  };

  const panel = (id: ErpTabId, node: ReactNode) => !TAB_IDS.includes(id) ? null : (
    <div role="tabpanel" id={`ex-panel-${id}`} aria-labelledby={`ex-tab-${id}`} hidden={tab !== id} className="ex-panel">
      {node}
    </div>
  );

  const isMutating =
    jeMutation.isPending ||
    periodMutation.isPending ||
    bankMutation.isPending ||
    woMutation.isPending ||
    ticketMutation.isPending ||
    leaveMutation.isPending;

  return (
    <section className="ex-root" aria-labelledby="title-erp-suite">
      {head}

      {source === "fixture" ? (
        <p className="ex-notice" data-testid="erp-fixture-notice">
          {tx(
            "กำลังแสดงข้อมูลจำลองในเครื่อง (Fixture Mode) จนกว่า Backend /api/v2/erp/* จะเชื่อมต่อพร้อมใช้งาน",
            "Serving interactive local fixture data (404 fallback) until live /api/v2/erp/* routes are mounted.",
          )}
        </p>
      ) : null}

      <div>
        <div className="ex-tabs" role="tablist" aria-label={tx("หมวดระบบ ERP", "ERP Suite Modules")} onKeyDown={onTabKey}>
          {tabs.map((item) => (
            <button
              key={item.id}
              type="button"
              role="tab"
              id={`ex-tab-${item.id}`}
              data-testid={`ex-tab-${item.id}`}
              ref={tab === item.id ? revealSelectedTab : undefined}
              aria-selected={tab === item.id}
              aria-controls={`ex-panel-${item.id}`}
              tabIndex={tab === item.id ? 0 : -1}
              className="ex-tab"
              onClick={() => setTab(item.id)}
            >
              <span className="ex-tab-label">{item.label}</span>
              <span className="ex-tab-figure tabular-nums">
                {item.figure}
                <small>{item.unit}</small>
              </span>
            </button>
          ))}
        </div>

        {panel(
          "accounting",
          <AccountingAssetsTab
            data={data.accounting}
            asOf={data.as_of}
            isBusy={isMutating}
            onPostJe={access.can("finance", "create") ? async (input) => {
              await jeMutation.mutateAsync(input);
            } : undefined}
            periodBusy={!!closing || overview.fetchStatus !== "idle"}
            periodRefreshFailed={overview.isRefetchError}
            periodRevision={overview.dataUpdatedAt}
            onTogglePeriod={tab === "accounting" && ready && session?.authenticated && source === "live" &&
              access.can("finance", "approve") ? async (period, _, signal) => {
                if (offline()) throw new ErpPeriodRefusal("offline");
                if (queryClient.isMutating({ mutationKey: periodKey })) throw new ErpPeriodRefusal("stale");
                return periodMutation.mutateAsync({ period, signal });
              } : undefined}
            onReconcileBank={access.can("finance", "edit") ? async (lineId, entryRef) => {
              await bankMutation.mutateAsync({ lineId, entryRef });
            } : undefined}
          />,
        )}

        {panel(
          "supply",
          <SupplyChainTab
            data={data.supply_chain}
            asOf={data.as_of}
            isBusy={isMutating}
            onAllocateFefo={access.can("inventory", "edit") ? async (input) => {
              const result = await allocateErpFefo(input);
              await refreshOverview();
              return result.data;
            } : undefined}
            onLookupRecall={async (lotNo) => (await fetchErpLotRecall(lotNo)).data}
            onEvaluateThreeWay={access.can("finance", "edit") ? async (input) => {
              const res = await postErpThreeWayMatch(input);
              await refreshOverview();
              return res.data;
            } : undefined}
          />,
        )}

        {panel(
          "ops",
          <OperationsTab
            data={data.operations}
            isBusy={isMutating}
            initialTicketSubject={ticketPrefill}
            onCreateWorkOrder={access.can("cmms", "create") ? async (input) => {
              await woMutation.mutateAsync(input);
            } : undefined}
            onCreateTicket={access.can("tickets", "create") ? async (input) => {
              await ticketMutation.mutateAsync(input);
            } : undefined}
          />,
        )}

        {panel(
          "hr",
          <HrDmsTab
            data={data.hr_dms}
            asOf={data.as_of}
            isBusy={isMutating || overview.isFetching}
            leaveRefreshDone={receipt => leaveMutation.data === receipt && !overview.isFetching}
            onCalculatePayroll={async (grossSatang, employeeName) =>
              (await postErpPayroll2026Calculate({ gross_monthly_satang: grossSatang, employee_name: employeeName })).data
            }
            onSubmitLeave={access.can("hr", "create") ? (input) => leaveMutation.mutateAsync(input) : undefined}
          />,
        )}
      </div>
    </section>
  );
}

export default ErpSuitePage;
