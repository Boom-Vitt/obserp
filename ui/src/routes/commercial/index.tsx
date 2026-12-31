import { bangkokToday } from "../../lib/invoiceStatus";
import { fitFigure } from "../../lib/fitFigure";
import { useRecordView } from "../../components/RecordView";
import { AccessLink } from "../../components/AccessLink";
import { ConversionActions, SaleDetail, SaleDocumentReads } from "../../components/BusinessActions";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  createColumnHelper,
  flexRender,
  getCoreRowModel,
  getFilteredRowModel,
  getSortedRowModel,
  useReactTable,
  type SortingState,
} from "@tanstack/react-table";
import { lazy, Suspense, useEffect, useMemo, useRef, useState, type FormEvent } from "react";

import { ArrowUpDown, ChevronRight, Columns3, LayoutGrid, RefreshCw, ShieldAlert, Sparkles, Table2, X } from "lucide-react";
import { Can, useAccess, useAuthSession } from "../../components/AuthGate";
import { CrmInboxPanel, MarkInboxRead, useInboxGrants, type InboxConnectionMeta, type InboxThreadSummary } from "../../components/crm/CrmInboxPanel";
import { EmptyActionCard } from "../../components/EmptyActionCard";
import { ShellPortal } from "../../components/Portal";
import { formatSatangTHB } from "../../lib/money";
import { useToast } from "../../components/ToastProvider";
import {
  displayBaht,
  fetchJSON,
  readErrorKey,
  writeErrorKey,
  type ModuleListResponse,
} from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { isNativeMobileShell } from "../../lib/platform";
import { SharedDomainPage } from "../SharedDomainPage";
import { columnLabel, docNumber, formatDateValue, valueLabel } from "../../lib/labels";
import { parseSalesBahtInput } from "../../lib/money";


const LazyAppointmentsCalendar = lazy(() => import("../../components/LazyAppointmentsCalendar"));

const DEAL_STAGES = [
  "lead",
  "contacted",
  "discovery",
  "proposal",
  "negotiation",
  "won",
  "lost",
] as const;

type ClientRow = Record<string, unknown>;
const clientCol = createColumnHelper<ClientRow>();

import { RecordView } from "../../components/RecordView";

// Compare the wire amount exactly, including satang beyond Number.MAX_SAFE_INTEGER.
function clientSatang(value: unknown) {
  const match = typeof value === "string" && /^(-?\d+)(?:\.(\d{1,2}))?$/.exec(value.trim());
  return match ? BigInt(match[1] + (match[2] ?? "").padEnd(2, "0")) : undefined;
}

export function ClientsPage() {
  const { locale, routeTitle, t } = useI18n();
  const { ready } = useAuthSession();
  // Lifetime value is for the owner and admins alone (owner decision 2026-12-06); the server leaves it out for others.
  const showValue = useAccess().full;
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const [period, setPeriod] = useState<"all" | "this_month">("all");
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [emailMismatch, setEmailMismatch] = useState(false);
  const [showErrors, setShowErrors] = useState(false);
  const submitting = useRef(false);
  const [sorting, setSorting] = useState<SortingState>([]);
  const [globalFilter, setGlobalFilter] = useState("");

  const clientsQuery = useQuery({
    queryKey: ["commercial", "clients", period],
    queryFn: () =>
      fetchJSON<ModuleListResponse>(`/api/v2/commercial/clients?period=${encodeURIComponent(period)}`),
    enabled: ready,
    staleTime: 30_000,
    retry: false,
  });

  const createClient = useMutation({
    mutationFn: () =>
      fetchJSON<{ item: Record<string, unknown> }>("/api/v2/commercial/clients", {
        method: "POST",
        body: JSON.stringify({ name, email, period: "this_month" }),
      }),
    onSuccess: () => {
      setName("");
      setEmail("");
      pushToast(t("savedSuccess"), "success");
      void queryClient.invalidateQueries({ queryKey: ["commercial", "clients"] });
    },
    onSettled: () => { submitting.current = false; },
  });

  const th = locale === "th";
  const textError = (value: string, label: string) => {
    // Match CleanText's Unicode whitespace and code-point limit.
    const text = value.match(/\P{White_Space}(?:.*\P{White_Space})?/su)?.[0] ?? "";
    if (!text.trim()) return th ? `กรุณาระบุ${label}` : `Enter the ${label.toLowerCase()}.`;
    if ([...text].length > 200) return th ? `${label}ต้องไม่เกิน 200 ตัวอักษร` : `${label} must be at most 200 characters.`;
    if (/[\x00-\x1f\x7f]/.test(text)) return th ? `กรุณาตรวจสอบ${label}` : `Check the ${label.toLowerCase()}.`;
  };
  const errors = {
    name: textError(name, t("clientNamePlaceholder")),
    email: textError(email, t("emailPlaceholder")) ?? (emailMismatch
      ? (th ? "กรุณาระบุอีเมลให้ถูกต้อง" : "Enter a valid email address.") : undefined),
  };
  const handleSubmit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (submitting.current || createClient.isPending) return;
    const first = Object.entries(errors).find(([, error]) => error)?.[0];
    setShowErrors(!!first);
    if (first) {
      (e.currentTarget.elements.namedItem(first) as HTMLInputElement).focus();
      return;
    }
    submitting.current = true;
    createClient.mutate();
  };

  const clientInput = (field: keyof typeof errors, label: string, value: string) => {
    const id = `client-${field}`;
    const error = showErrors && errors[field];
    return <div className="grid w-56 max-w-full gap-1">
      <label className="cl-page-sub" htmlFor={id}>{label}</label>
      <input id={id} name={field} type={field === "email" ? "email" : "text"} required
        className="cl-input min-w-0! w-full" placeholder={label}
        aria-invalid={error ? true : undefined} aria-describedby={error ? `${id}-error` : undefined}
        value={value} readOnly={createClient.isPending} onChange={(e) => {
          if (submitting.current || createClient.isPending) return;
          if (createClient.isError) createClient.reset();
          if (field === "email") {
            setEmailMismatch(e.target.validity.typeMismatch);
            setEmail(e.target.value);
          } else setName(e.target.value);
        }} />
      {error && <span id={`${id}-error`} className="cl-page-sub" role="alert">{error}</span>}
    </div>;
  };

  // BranchWorkspace keys the cache by workspace. A failed refetch can still carry old data.
  const data = ready && clientsQuery.isSuccess ? clientsQuery.data : undefined;
  const items = data?.items;
  const paused = ready && clientsQuery.isPaused;
  const notice = (paused || (data && clientsQuery.isFetching)) && (
    <span role="status">
      {paused
        ? (th ? "ออฟไลน์ จะลองอีกครั้งเมื่อเชื่อมต่อได้" : "Offline. Will retry when you reconnect.")
        : (th ? "กำลังอัปเดตรายชื่อลูกค้า" : "Refreshing clients.")}
      {data && (th ? " ข้อมูลที่แสดงอาจไม่เป็นปัจจุบัน" : " Displayed data may be out of date.")}
    </span>
  );
  // Some stores return virtual "all" even when the request specifies this_month.
  const rows = useMemo(() => {
    if (!items) return [];
    return period === "all" ? items : items.filter(row => row.period === "this_month");
  }, [items, period]);
  const omitted = items && rows.length < items.length;
  const visibleSorting = useMemo(() => showValue ? sorting : sorting.filter(s => s.id !== "lifetime_baht"), [showValue, sorting]);

  let empty: React.ReactNode = t("noRecordsYet");
  if (!ready || (!data && clientsQuery.isFetching)) empty = t("loadingWorkspace");
  else if (paused && !data) empty = null;
  else if (clientsQuery.isError) empty = (
    <span role="alert">
      {t("loadFailed")}{" "}
      <button type="button" className="cl-btn" onClick={() => void clientsQuery.refetch()}>
        {t("retry")}
      </button>
    </span>
  );
  else if (omitted && !rows.length) empty = null;
  else if (data?.has_more && !rows.length) empty = th ? "ไม่มีลูกค้าในส่วนที่โหลดแล้ว" : "No clients in the loaded results.";
  else if (globalFilter && rows.length) empty = data?.has_more
    ? (th ? "ไม่พบลูกค้าในส่วนที่โหลดแล้ว" : "No matches in the loaded results.")
    : (th ? "ไม่พบลูกค้าที่ตรงกับคำค้นหา" : "No clients match your search.");

  return (
    <section aria-labelledby="title-clients" className="space-y-3">
      <div className="cl-page-head">
        <div>
          <h1 id="title-clients" className="cl-page-title" data-testid="page-title">
            {routeTitle("clients")}
          </h1>
        </div>
        <div className="cl-row">
          <input
            type="search"
            className="cl-input"
            aria-label={t("searchButton")}
            placeholder={t("searchButton")}
            value={globalFilter}
            onChange={(e) => setGlobalFilter(e.target.value)}
          />
          <button
            type="button"
            className={`cl-btn${period === "all" ? " cl-btn-primary" : ""}`}
            aria-pressed={period === "all"}
            onClick={() => setPeriod("all")}
          >
            {t("allPeriods")}
          </button>
          <button
            type="button"
            className={`cl-btn${period === "this_month" ? " cl-btn-primary" : ""}`}
            aria-pressed={period === "this_month"}
            onClick={() => setPeriod("this_month")}
          >
            {t("thisMonth")}
          </button>
        </div>
      </div>

      <Can module="clients" action="create">
      <form className="cl-card cl-row" noValidate onSubmit={handleSubmit}>
        {clientInput("name", t("clientNamePlaceholder"), name)}
        {clientInput("email", t("emailPlaceholder"), email)}
        <button type="submit" className="cl-btn cl-btn-primary" disabled={createClient.isPending}>
          {t("addClient")}
        </button>
        {createClient.isError ? (
          <span className="cl-page-sub" role="alert">
            {t(writeErrorKey(createClient.error))}
          </span>
        ) : null}
      </form>
      </Can>

      {period === "this_month" && <p className="cl-page-sub">
        {th ? "เดือนที่สร้างลูกค้า ตามเวลาไทย" : "Client creation month (Bangkok time)"}
        {showValue && (th ? " · ยอดสะสมรวมทุกเดือน" : " · Lifetime value includes all months")}
      </p>}
      {notice && <p className="cl-page-sub">{notice}</p>}
      {data?.has_more && (
        <p className="cl-page-sub" role="status">
          {th ? "ยังมีลูกค้าเพิ่มเติม การค้นหาและเรียงลำดับใช้กับข้อมูลที่โหลดแล้วเท่านั้น"
            : "More clients are available. Search and sorting apply only to loaded results."}
        </p>
      )}
      {omitted && (
        <div className="cl-row" role="status">
          {rows.length
            ? (th ? "แสดงเฉพาะลูกค้าที่ระบุงวดเป็นเดือนนี้" : "Showing only clients marked for this month.")
            : (th ? "ไม่สามารถกรองลูกค้าตามเดือนนี้ได้จากข้อมูลที่ได้รับ" : "The returned data cannot identify clients for this month.")}
          <button type="button" className="cl-btn" onClick={() => setPeriod("all")}>
            {th ? "กลับไปดูทุกงวด" : "View all periods"}
          </button>
        </div>
      )}
      {/* Reset cached cell values when the period or visible columns change. */}
      <ClientTable
        key={`${period}:${locale}:${showValue}`}
        rows={rows} showValue={showValue} globalFilter={globalFilter}
        sorting={visibleSorting} setSorting={setSorting} empty={empty} notice={notice}
      />
    </section>
  );
}

function ClientTable({ rows, showValue, globalFilter, sorting, setSorting, empty, notice }: {
  rows: ClientRow[];
  showValue: boolean;
  globalFilter: string;
  sorting: SortingState;
  setSorting: React.Dispatch<React.SetStateAction<SortingState>>;
  empty: React.ReactNode;
  notice: React.ReactNode;
}) {
  const { locale } = useI18n();
  // The table reverses the comparator for descending sorts. Keep missing values last.
  const missingOrder = sorting.some(s => s.id === "lifetime_baht" && s.desc) ? -1 : 1;
  const columns = useMemo(
    () => [
      clientCol.accessor((row) => String(row.name ?? ""), {
        id: "name",
        header: columnLabel("Client", locale),
      }),
      clientCol.accessor((row) => String(row.email ?? ""), {
        id: "email",
        header: columnLabel("Email", locale),
      }),
      clientCol.accessor((row) => valueLabel(row.period, locale), {
        id: "period",
        header: columnLabel("Period", locale),
      }),
      ...(showValue
        ? [
            clientCol.accessor((row) => clientSatang(row.lifetime_baht) === undefined ? "—" : displayBaht(row, "lifetime_baht"), {
              id: "lifetime_baht",
              header: columnLabel("Lifetime Value", locale),
              sortDescFirst: false,
              sortingFn: (a, b) => {
                const left = clientSatang(a.original.lifetime_baht);
                const right = clientSatang(b.original.lifetime_baht);
                if (left === right) return 0;
                if (left === undefined) return missingOrder;
                if (right === undefined) return -missingOrder;
                return left < right ? -1 : 1;
              },
            }),
          ]
        : []),
    ],
    [showValue, locale, missingOrder],
  );

  const table = useReactTable({
    data: rows,
    columns,
    state: { sorting, globalFilter },
    onSortingChange: setSorting,
    getCoreRowModel: getCoreRowModel(),
    getSortedRowModel: getSortedRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
  });
  const visible = table.getRowModel().rows;
  const [selected, setSelected] = useState<ClientRow | null>(null);
  // Query structural sharing preserves unchanged rows. A hidden or replaced row must not reopen.
  if (selected && !visible.some(row => row.original === selected)) setSelected(null);
  const fieldsOf = (client: ClientRow) => [
    ...columns.map(col => ({ label: String(col.header), value: col.accessorFn(client, 0) })),
    ...(notice ? [{ label: columnLabel("Status", locale), value: notice }] : []),
  ];
  const record = {
    ...useRecordView(fieldsOf, setSelected),
    view: selected && <RecordView onClose={() => setSelected(null)} fields={fieldsOf(selected)} />,
  };
  return (
    <>
      {visible.length > 0 && <p className="cl-page-sub">
        {locale === "th" ? "คลิกแถวหรือกด Enter เพื่อดูรายละเอียดลูกค้า" : "Click a row or press Enter to view client details."}
      </p>}
      <div className="cl-card overflow-x-auto">
        <table className="cl-table cl-table-stack">
          <thead>
            {table.getHeaderGroups().map((hg) => (
              <tr key={hg.id}>
                {hg.headers.map((header) => {
                  const direction = header.column.getIsSorted();
                  return (
                    <th key={header.id} aria-sort={direction === "asc" ? "ascending" : direction === "desc" ? "descending" : undefined}>
                      <button
                        type="button"
                        className="inline-flex items-center gap-1 font-bold"
                        onClick={header.column.getToggleSortingHandler()}
                      >
                        {flexRender(header.column.columnDef.header, header.getContext())}
                        {direction
                          ? <ChevronRight size={14} aria-hidden className={direction === "asc" ? "-rotate-90" : "rotate-90"} />
                          : <ArrowUpDown size={12} aria-hidden />}
                      </button>
                    </th>
                  );
                })}
              </tr>
            ))}
          </thead>
          <tbody>
            {!visible.length && empty && (
              <tr><td colSpan={columns.length} className="cl-page-sub">{empty}</td></tr>
            )}
            {visible.map((row) => (
              <tr key={String(row.original.id ?? row.id)} {...record.rowProps(row.original)}>
                {row.getVisibleCells().map((cell) => (
                  <td
                    key={cell.id}
                    data-label={String(cell.column.columnDef.header ?? "")}
                    className={cell.column.id === "lifetime_baht" ? "tabular-nums" : undefined}
                  >
                    {flexRender(cell.column.columnDef.cell, cell.getContext())}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {record.view}
    </>
  );
}

// The five reasons every organisation starts with are stored in English; its own reasons show as written.
const LOST_REASON_TH: Record<string, string> = {
  "Too expensive": "ราคาสูงเกินไป",
  "Chose a competitor": "เลือกคู่แข่ง",
  "No budget": "ไม่มีงบประมาณ",
  "No response": "ติดต่อไม่ได้",
  "Not a fit": "บริการไม่ตรงความต้องการ",
};
export const lostReasonLabel = (name: string, th: boolean) => (th ? LOST_REASON_TH[name] ?? name : name);

export function DealsPage() {
  const { locale, routeTitle, t } = useI18n();
  const th = locale === "th";
  const boardRef = useRef<HTMLDivElement>(null);
  const jumpToStage = (index: number) => {
    const board = boardRef.current;
    const column = board?.children[index];
    if (board && column instanceof HTMLElement) {
      board.scrollLeft = column.offsetLeft;
      column.focus({ preventScroll: true });
    }
  };
  const { ready } = useAuthSession();
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const [viewMode, setViewMode] = useState<"kanban" | "table">(() => {
    if (typeof window === "undefined") return "kanban";
    if (typeof window.matchMedia === "function") return window.matchMedia("(max-width: 768px)").matches ? "table" : "kanban";
    return window.innerWidth <= 768 ? "table" : "kanban";
  });
  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const mql = window.matchMedia("(max-width: 768px)");
    const onChange = (e: MediaQueryListEvent) => setViewMode(e.matches ? "table" : "kanban");
    mql.addEventListener?.("change", onChange);
    return () => mql.removeEventListener?.("change", onChange);
  }, []);
  const [title, setTitle] = useState("");
  const [stage, setStage] = useState("proposal");
  const [ownerName, setOwnerName] = useState("");
  const [valueSatang, setValueSatang] = useState("");
  const [formError, setFormError] = useState<string | null>(null);

  const dealsQuery = useQuery({
    queryKey: ["module", "/api/v2/commercial/deals"],
    queryFn: () => fetchJSON<ModuleListResponse>("/api/v2/commercial/deals"),
    enabled: ready,
    staleTime: 20_000,
    retry: false,
  });

  const [showErrors, setShowErrors] = useState(false);
  const submitting = useRef(false);
  const createDeal = useMutation({
    mutationFn: (satang: number) =>
      fetchJSON<{ item: Record<string, unknown> }>("/api/v2/commercial/deals", {
        method: "POST",
        body: JSON.stringify({
          title,
          stage,
          owner_name: ownerName,
          value_satang: satang,
        }),
      }),
    onError: (error) => setFormError(t(writeErrorKey(error))),
    onSettled: () => { submitting.current = false; },
    onSuccess: () => {
      setShowErrors(false);
      setTitle("");
      setOwnerName("");
      setValueSatang("");
      setFormError(null);
      pushToast(t("savedSuccess"), "success");
      void queryClient.invalidateQueries({ queryKey: ["module", "/api/v2/commercial/deals"] });
    },
  });

  // The deal waiting for a reason before it can be marked lost.
  const [losing, setLosing] = useState<string | null>(null);
  const lostReasons = useQuery({
    queryKey: ["module", "/api/v2/commercial/deal-lost-reasons"],
    queryFn: () => fetchJSON<ModuleListResponse>("/api/v2/commercial/deal-lost-reasons"),
    enabled: ready && losing !== null,
    retry: false,
  });

  const moveDealStage = useMutation({
    mutationFn: ({ id, nextStage, reason }: { id: string; nextStage: string; reason?: string }) =>
      fetchJSON<{ item: Record<string, unknown> }>("/api/v2/commercial/deals", {
        method: "PATCH",
        body: JSON.stringify({ id, stage: nextStage, lost_reason_id: reason }),
      }),
    onError: (error) => pushToast(t(writeErrorKey(error)), "error"),
    onSettled: () => setLosing(null),
    onSuccess: () => {
      pushToast(t("moveStage"), "success");
      void queryClient.invalidateQueries({ queryKey: ["module", "/api/v2/commercial/deals"] });
    },
  });

  const parsed = parseSalesBahtInput(valueSatang);
  const textError = (value: string, label: string, max: number) => {
    // Count from the first to last non-space as Go does, including U+FEFF. Keep rejecting blank-only input.
    const text = value.match(/\P{White_Space}(?:.*\P{White_Space})?/su)?.[0] ?? "";
    if (!text.trim()) return th ? `กรุณาระบุ${label}` : `Enter the ${label.toLowerCase()}.`;
    if ([...text].length > max) return th ? `${label}ต้องไม่เกิน ${max} ตัวอักษร` : `${label} must be at most ${max} characters.`;
    if (/[\x00-\x1f\x7f]/.test(text)) return th ? `กรุณาตรวจสอบ${label}` : `Check the ${label.toLowerCase()}.`;
  };
  const errors = {
    title: textError(title, t("dealTitlePlaceholder"), 200),
    owner_name: textError(ownerName, t("dealOwnerPlaceholder"), 120),
    value_baht: parsed === null ? t("invalidBahtInput") : undefined,
  };
  const handleSubmit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (submitting.current || createDeal.isPending) return;
    setFormError(null);
    setShowErrors(true);
    const first = Object.entries(errors).find(([, error]) => error)?.[0];
    if (first) (e.currentTarget.elements.namedItem(first) as HTMLInputElement).focus();
    else if (parsed !== null) {
      submitting.current = true;
      createDeal.mutate(parsed);
    }
  };
  const dealInput = (name: keyof typeof errors, label: string, value: string, change: (value: string) => void) => {
    const id = `deal-${name}`;
    const error = showErrors && errors[name];
    const decimal = name === "value_baht";
    return <div className="grid w-56 max-w-full gap-1">
      <label className="cl-page-sub" htmlFor={id}>{label}</label>
      <input id={id} name={name} className={`cl-input min-w-0! w-full${decimal ? " tabular-nums" : ""}`}
        inputMode={decimal ? "decimal" : undefined} placeholder={label} aria-label={label} aria-required="true"
        aria-invalid={error ? true : undefined} aria-describedby={error ? `${id}-error` : undefined}
        value={value} readOnly={createDeal.isPending} onChange={(e) => {
          if (submitting.current || createDeal.isPending) return;
          setFormError(null);
          change(e.target.value);
        }} />
      {error && <span id={`${id}-error`} className="cl-page-sub" role="alert">{error}</span>}
    </div>;
  };

  const deals = dealsQuery.data?.items ?? [];
  const record = useRecordView((d) => [
    { label: columnLabel("Deal", locale), value: String(d.title ?? "") },
    { label: columnLabel("Stage", locale), value: valueLabel(d.stage, locale) },
    { label: columnLabel("Owner", locale), value: String(d.owner_name ?? "") },
    { label: columnLabel("Value", locale), value: displayBaht(d, "value_baht") },
    { label: th ? "เอกสาร" : "Documents", value: <ConversionActions source="deal" row={d} /> },
  ]);

  return (
    <SaleDocumentReads>
    <section aria-labelledby="title-deals" className="space-y-3">
      {record.view}
      <div className="cl-page-head">
        <div>
          <h1 id="title-deals" className="cl-page-title" data-testid="page-title">
            {routeTitle("deals")}
          </h1>
          <p className="cl-page-sub tabular-nums">{deals.length} {th ? "รายการ" : "deals"}</p>
        </div>
        <div className="cl-row">
          <button
            type="button"
            className={`cl-btn${viewMode === "kanban" ? " cl-btn-primary" : ""}`}
            onClick={() => setViewMode("kanban")}
          >
            <Columns3 size={14} />
            {t("viewModeKanban")}
          </button>
          <button
            type="button"
            className={`cl-btn${viewMode === "table" ? " cl-btn-primary" : ""}`}
            onClick={() => setViewMode("table")}
          >
            <Table2 size={14} />
            {t("viewModeTable")}
          </button>
        </div>
      </div>

      <SaleDetail kind="deal" />
      <Can module="deals" action="create">
      <form className="cl-card cl-row" onSubmit={handleSubmit}>
        {dealInput("title", t("dealTitlePlaceholder"), title, setTitle)}
        <div className="grid w-56 max-w-full gap-1">
          <label className="cl-page-sub" htmlFor="deal-stage">{columnLabel("Stage", locale)}</label>
          <select
            id="deal-stage"
            name="stage"
            aria-label={columnLabel("Stage", locale)}
            aria-describedby="deal-stage-help"
            className="cl-input min-w-0! w-full"
            value={stage}
            disabled={createDeal.isPending}
            onChange={(e) => {
              if (submitting.current || createDeal.isPending) return;
              setFormError(null);
              setStage(e.target.value);
            }}
          >
            {DEAL_STAGES.filter((st) => st !== "lost").map((st) => (
              <option key={st} value={st}>
                {valueLabel(st, locale)}
              </option>
            ))}
          </select>
        </div>
        {dealInput("owner_name", t("dealOwnerPlaceholder"), ownerName, setOwnerName)}
        {dealInput("value_baht", t("valueBahtPlaceholder"), valueSatang, setValueSatang)}
        <button type="submit" className="cl-btn cl-btn-primary" disabled={createDeal.isPending}>
          {t("addDeal")}
        </button>
        <p id="deal-stage-help" className="cl-page-sub w-full">
          {th
            ? "แบบฟอร์มนี้ไม่มีขั้น “ไม่ได้งาน” เพราะต้องระบุเหตุผล ผู้มีสิทธิ์แก้ไขย้ายดีลที่มีอยู่ไปยังขั้นนี้ได้ในมุมมองคัมบัง"
            : "Lost requires a reason, so it’s unavailable on this form. Users with edit access can move an existing deal to Lost on the Kanban board."}
        </p>
        {formError && <span className="cl-page-sub" role="alert">{formError}</span>}
      </form>
      </Can>

      {!ready || dealsQuery.isPending ? (
        <div className="cl-card cl-page-sub" data-testid="loading-state">
          {t("loadingWorkspace")}
        </div>
      ) : deals.length === 0 ? (
        <div data-testid="empty-state">
          <EmptyActionCard title={t("noRecordsYet")} />
        </div>
      ) : viewMode === "kanban" ? (
        <>
        <div className="cl-row" role="group" aria-labelledby="deal-board-help">
          <span id="deal-board-help">{th ? "เลื่อนบอร์ดไปยังขั้นการขาย" : "Jump to a stage on the board"}</span>
          {DEAL_STAGES.map((st, i) => (
            <button key={st} type="button" className="cl-btn max-w-full"
              aria-controls={`deal-column-${st}`} onClick={() => jumpToStage(i)}>
              {valueLabel(st, locale)}
            </button>
          ))}
        </div>
        <div ref={boardRef} className="cl-kanban-grid relative flex! flex-nowrap overflow-x-auto pb-2">
          {DEAL_STAGES.map((st) => {
            const colDeals = deals.filter((d) => String(d.stage ?? "lead").toLowerCase() === st);
            return (
              <div key={st} id={`deal-column-${st}`} role="group" aria-label={valueLabel(st, locale)} tabIndex={-1}
                className="cl-kanban-col min-w-[240px] flex-1 shrink-0 focus:outline-2 focus:-outline-offset-2 focus:outline-[var(--ring)]">
                <div className="flex items-center justify-between text-xs font-bold uppercase text-[var(--muted-ink)]">
                  <span>{valueLabel(st, locale)}</span>
                  <span className="cl-badge tabular-nums">{colDeals.length}</span>
                </div>
                {colDeals.map((d) => (
                  <div key={String(d.id)} className="cl-kanban-card" {...record.rowProps(d)}>
                    <strong className="text-sm">{String(d.title ?? "")}</strong>
                    <span className="text-xs text-[var(--muted-ink)]">{String(d.owner_name ?? "")}</span>
                    <span ref={fitFigure} className="text-sm font-semibold tabular-nums text-[var(--ring)]">
                      {displayBaht(d, "value_baht")}
                    </span>
                    <ConversionActions source="deal" row={d} />
                    <Can module="deals" action="edit">{losing === String(d.id) ? (
                      <select
                        aria-label={th ? "เหตุผลที่ไม่ได้งาน" : "Lost reason"}
                        className="cl-input min-w-0 w-full text-xs"
                        autoFocus
                        value=""
                        disabled={moveDealStage.isPending}
                        onChange={(e) => e.target.value === "cancel"
                          ? setLosing(null)
                          : moveDealStage.mutate({ id: String(d.id), nextStage: "lost", reason: e.target.value })}
                      >
                        <option value="" disabled>{th ? "เลือกเหตุผลที่ไม่ได้งาน" : "Why was it lost?"}</option>
                        {(lostReasons.data?.items ?? []).map((r) => (
                          <option key={String(r.id)} value={String(r.id)}>{lostReasonLabel(String(r.name), th)}</option>
                        ))}
                        <option value="cancel">{th ? "ยกเลิก" : "Cancel"}</option>
                      </select>
                    ) : <select
                      aria-label={`${t("moveStage")} ${String(d.title ?? "")}`}
                      className="cl-input min-w-0 w-full text-xs"
                      value={String(d.stage ?? "lead")}
                      disabled={moveDealStage.isPending}
                      onChange={(e) => e.target.value === "lost"
                        ? setLosing(String(d.id))
                        : moveDealStage.mutate({ id: String(d.id), nextStage: e.target.value })}
                    >
                      {DEAL_STAGES.map((target) => (
                        <option key={target} value={target}>
                          {th ? `ย้าย → ${valueLabel(target, locale)}` : `Stage: ${valueLabel(target, locale)}`}
                        </option>
                      ))}
                    </select>}</Can>
                  </div>
                ))}
              </div>
            );
          })}
        </div>
        </>
      ) : (
        <div className="cl-card overflow-x-auto">
          <table className="cl-table cl-table-stack">
            <thead>
              <tr>
                <th>{columnLabel("Deal", locale)}</th>
                <th>{columnLabel("Stage", locale)}</th>
                <th>{columnLabel("Owner", locale)}</th>
                <th>{columnLabel("Value", locale)}</th>
              </tr>
            </thead>
            <tbody>
              {deals.map((d) => (
                <tr key={String(d.id)} {...record.rowProps(d)}>
                  <td className="flex-wrap" data-label={columnLabel("Deal", locale)}>{String(d.title ?? "")}<ConversionActions source="deal" row={d} /></td>
                  <td data-label={columnLabel("Stage", locale)}>{valueLabel(d.stage, locale)}</td>
                  <td data-label={columnLabel("Owner", locale)}>{String(d.owner_name ?? "")}</td>
                  <td data-label={columnLabel("Value", locale)} className="tabular-nums">{displayBaht(d, "value_baht")}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
    </SaleDocumentReads>
  );
}

export interface WorkerPipelineSummary {
  owner: string;
  openCount: number;
  wonCount: number;
  lostCount: number;
  openSatang: number;
  wonSatang: number;
}

export function summarizeWorkerPipeline(deals: Record<string, unknown>[]): WorkerPipelineSummary[] {
  const byOwner = new Map<string, WorkerPipelineSummary>();
  for (const deal of deals) {
    const rawOwner = String(deal.owner_name ?? "").trim();
    const owner = rawOwner || "Unassigned";
    const entry = byOwner.get(owner) ?? {
      owner,
      openCount: 0,
      wonCount: 0,
      lostCount: 0,
      openSatang: 0,
      wonSatang: 0,
    };
    const stage = String(deal.stage ?? "lead").toLowerCase();
    const val = Number(deal.value_satang ?? 0);
    const satang = Number.isFinite(val) ? val : 0;
    if (stage === "won") {
      entry.wonCount += 1;
      entry.wonSatang += satang;
    } else if (stage === "lost") {
      entry.lostCount += 1;
    } else {
      entry.openCount += 1;
      entry.openSatang += satang;
    }
    byOwner.set(owner, entry);
  }
  return Array.from(byOwner.values()).sort((a, b) => {
    if (b.openSatang !== a.openSatang) return b.openSatang - a.openSatang;
    return b.wonSatang - a.wonSatang;
  });
}

function askAgentBriefing(prompt: string) {
  window.dispatchEvent(new CustomEvent("obserp:ask-ai", { detail: { prompt } }));
}

function MobileExecutiveCrmObserver({
  canAccessInbox,
  ready,
  th,
}: {
  canAccessInbox: boolean;
  ready: boolean;
  th: boolean;
}) {
  const access = useAccess();
  const { visible, scope } = useInboxGrants();
  const [queueFilter, setQueueFilter] = useState<"all" | "open" | "pending" | "unread">("all");
  const [inspectThreadId, setInspectThreadId] = useState<string | null>(null);

  const dealsQuery = useQuery({
    queryKey: ["module", "/api/v2/commercial/deals"],
    queryFn: () => fetchJSON<ModuleListResponse>("/api/v2/commercial/deals"),
    enabled: ready && access.canPath("/deals"),
    staleTime: 20_000,
    retry: false,
  });

  const telesaleQuery = useQuery({
    queryKey: ["module", "/api/v2/commercial/telesale"],
    queryFn: () => fetchJSON<ModuleListResponse>("/api/v2/commercial/telesale"),
    enabled: ready && access.canPath("/telesale"),
    staleTime: 30_000,
    retry: false,
  });

  const crmQuery = useQuery({
    queryKey: ["module", "/api/v2/commercial/crm"],
    queryFn: () => fetchJSON<{ data?: Record<string, unknown> }>("/api/v2/commercial/crm"),
    enabled: ready,
    staleTime: 30_000,
    retry: false,
  });

  const inboxQuery = useQuery({
    queryKey: ["commercial", "inbox", "overview", ...scope],
    queryFn: () =>
      fetchJSON<{ meta?: InboxConnectionMeta; threads?: InboxThreadSummary[] }>(
        "/api/v2/commercial/inbox/overview",
      ),
    enabled: ready && canAccessInbox,
    staleTime: 15_000,
    retry: false,
  });

  const threads = useMemo(() => (inboxQuery.data?.threads ?? []).filter(visible), [inboxQuery.data?.threads, visible]);
  const inspectedThread = threads.find((item) => item.id === inspectThreadId);
  const threadDetailQuery = useQuery({
    queryKey: ["commercial", "inbox", "thread", inspectThreadId, ...scope],
    queryFn: () =>
      fetchJSON<{
        thread: { id: string; title: string; status: string; assigned_to?: string };
        messages: { id: string; direction: "in" | "out"; body: string; happened_at: string }[];
      }>(`/api/v2/commercial/inbox/thread?thread_id=${encodeURIComponent(inspectThreadId ?? "")}`),
    enabled: ready && canAccessInbox && Boolean(inspectedThread),
    staleTime: 10_000,
    retry: false,
  });

  const deals = useMemo(() => dealsQuery.data?.items ?? [], [dealsQuery.data?.items]);
  const workers = useMemo(() => summarizeWorkerPipeline(deals), [deals]);
  const telesales = useMemo(() => telesaleQuery.data?.items ?? [], [telesaleQuery.data?.items]);
  const meta = inboxQuery.data?.meta;
  const metaConnected = meta?.status === "connected" && meta.enabled;
  const hasInboxHistory = threads.length > 0;

  const totalOpenPipelineSatang = workers.reduce((sum, w) => sum + w.openSatang, 0);
  const openDealsCount = workers.reduce((sum, w) => sum + w.openCount, 0);
  const wonDealsCount = workers.reduce((sum, w) => sum + w.wonCount, 0);
  const openChatCount = threads.filter((tItem) => tItem.status !== "closed").length;
  const unreadChatCount = threads.filter((tItem) => tItem.unread).length;

  const filteredThreads = useMemo(
    () =>
      threads.filter((item) => {
        if (queueFilter === "unread") return item.unread;
        if (queueFilter === "open" || queueFilter === "pending") return item.status === queueFilter;
        return true;
      }),
    [threads, queueFilter],
  );

  const segmentsRaw = crmQuery.data?.data?.segments;
  const segments = Array.isArray(segmentsRaw)
    ? (segmentsRaw as Array<Record<string, unknown>>)
    : [];

  const refreshAll = () => {
    void Promise.all([
      access.canPath("/deals") && dealsQuery.refetch(),
      access.canPath("/telesale") && telesaleQuery.refetch(),
      crmQuery.refetch(),
      canAccessInbox ? inboxQuery.refetch() : Promise.resolve(),
    ]);
  };

  return (
    <section aria-labelledby="title-crm" className="space-y-4">
      <h1 id="title-crm" className="cl-sr-input" data-testid="page-title">
        {th ? "ทีมงานและ CRM" : "Team & CRM"}
      </h1>

      <div className="cl-exec-hero">
        <div className="cl-exec-hero-top">
          <span>{th ? "ภาพรวมการทำงานทีมขายและลูกค้า" : "Sales Team & Customer Observation"}</span>
          <button
            type="button"
            className="cl-exec-icon-btn"
            aria-label={th ? "รีเฟรชข้อมูล" : "Refresh"}
            onClick={refreshAll}
          >
            <RefreshCw size={15} aria-hidden />
          </button>
        </div>
        <div className="cl-exec-hero-label">
          {th ? "มูลค่าไปป์ไลน์ที่ทีมกำลังดูแล" : "Active Team Pipeline"}
        </div>
        <div ref={fitFigure} className="cl-exec-hero-figure tabular-nums">
          {dealsQuery.isPending ? "…" : formatSatangTHB(totalOpenPipelineSatang)}
        </div>
        <div className="cl-exec-ledger">
          <div>
            <div className="cl-exec-ledger-label">{th ? "พนักงานขายที่มีดีล" : "Active Reps"}</div>
            <div ref={fitFigure} className="cl-exec-ledger-val tabular-nums">{workers.length}</div>
          </div>
          <div>
            <div className="cl-exec-ledger-label">{th ? "ดีลเปิด / ปิดชนะ" : "Deals Open / Won"}</div>
            <div ref={fitFigure} className="cl-exec-ledger-val tabular-nums">
              {openDealsCount} / {wonDealsCount}
            </div>
          </div>
          <div>
            <div className="cl-exec-ledger-label">{th ? "แชทลูกค้าค้างตอบ" : "Open CRM Chats"}</div>
            <div ref={fitFigure} className="cl-exec-ledger-val tabular-nums">
              {canAccessInbox && inboxQuery.isSuccess
                ? th
                  ? `${openChatCount} (ยังไม่อ่าน ${unreadChatCount})`
                  : `${openChatCount} (${unreadChatCount} unread)`
                : "—"}
            </div>
          </div>
          <div>
            <div className="cl-exec-ledger-label">{th ? "สายโทรติดตาม" : "Telesale Calls"}</div>
            <div ref={fitFigure} className="cl-exec-ledger-val tabular-nums">{telesales.length}</div>
          </div>
        </div>
      </div>

      <div className="cl-exec-list">
        <div className="cl-exec-list-head flex-wrap">
          <span>{th ? "ผลงานรายบุคคล (Sales Reps)" : "Sales Rep Activity"}</span>
          <span className="cl-exec-row-sub tabular-nums">
            {workers.length} {th ? "คน" : "reps"}
          </span>
        </div>
        {workers.length === 0 ? (
          <div className="cl-exec-row">
            <span className="cl-exec-row-sub">
              {th ? "ยังไม่มีข้อมูลดีลของพนักงานขาย" : "No sales rep deals recorded yet."}
            </span>
          </div>
        ) : (
          workers.map((w) => (
            <button
              key={w.owner}
              type="button"
              className="cl-exec-row w-full text-left"
              style={{ background: "transparent", borderLeft: 0, borderRight: 0, borderBottom: 0, cursor: "pointer" }}
              onClick={() =>
                askAgentBriefing(
                  th
                    ? `ช่วยสรุปผลงานและดีลที่ ${w.owner} กำลังดูแลอยู่ตอนนี้`
                    : `Brief me on sales rep ${w.owner}'s active pipeline and closed deals`,
                )
              }
            >
              <div className="min-w-0 flex-1">
                <div className="truncate text-sm font-semibold">{w.owner}</div>
                <div className="cl-exec-row-sub tabular-nums">
                  {th
                    ? `เปิด ${w.openCount} · ปิดชนะ ${w.wonCount}${w.wonSatang > 0 ? ` (${formatSatangTHB(w.wonSatang)})` : ""}`
                    : `${w.openCount} open · ${w.wonCount} won${w.wonSatang > 0 ? ` (${formatSatangTHB(w.wonSatang)})` : ""}`}
                </div>
              </div>
              <div className="cl-row max-w-[60%]" style={{ gap: 6, flexWrap: "nowrap" }}>
                <span ref={fitFigure} className="text-sm font-semibold tabular-nums">{formatSatangTHB(w.openSatang)}</span>
                <ChevronRight size={14} aria-hidden className="text-[var(--muted-ink)]" />
              </div>
            </button>
          ))
        )}
      </div>

      {canAccessInbox ? (
        <div className="cl-exec-list">
          <div className="cl-exec-list-head flex-wrap">
            <span>{th ? "คิวแชทลูกค้า (ดูอย่างเดียว)" : "Customer Queue (Read-Only)"}</span>
            {inboxQuery.isSuccess && <span className="cl-exec-row-sub">
              {metaConnected ? meta?.page_name || "Facebook Page" : th ? "ยังไม่เชื่อมต่อ Facebook Page" : "Facebook Page not connected"}
            </span>}
            {inboxQuery.isSuccess && !metaConnected && (
              <AccessLink to="/settings" className="text-xs font-semibold text-[var(--ring)]">
                {th ? "ตั้งค่าเพจ" : "Settings"}
              </AccessLink>
            )}
          </div>
          {inboxQuery.isError ? <p role="alert">{inboxQuery.error.message}</p>
            : inboxQuery.isPending ? <p role="status">{th ? "กำลังโหลดกล่องข้อความ…" : "Loading inbox…"}</p>
            : !metaConnected && !hasInboxHistory ? (
            <div className="cl-exec-row">
              <span className="cl-exec-row-sub">
                {th
                  ? "ยังไม่ได้เชื่อมเพจ Facebook/IG (ผู้ดูแลสามารถผูกเพจได้ที่เมนูตั้งค่า)"
                  : "Facebook/IG page not linked yet. Admins can connect it in Settings."}
              </span>
            </div>
          ) : (
            <>
              <div className="px-4 py-2" style={{ borderBottom: "1px solid var(--exec-line)" }}>
                <div className="cl-exec-pill-row">
                  {(["all", "open", "pending", "unread"] as const).map((f) => (
                    <button
                      key={f}
                      type="button"
                      className={`cl-btn text-xs${queueFilter === f ? " cl-btn-primary" : ""}`}
                      style={{ minHeight: 44, padding: "4px 10px" }}
                      onClick={() => setQueueFilter(f)}
                    >
                      {f === "all"
                        ? th ? "ทั้งหมด" : "All"
                        : f === "unread"
                          ? th ? "ยังไม่อ่าน" : "Unread"
                          : f}
                    </button>
                  ))}
                </div>
              </div>
              {filteredThreads.length === 0 ? (
                <div className="cl-exec-row">
                  <span className="cl-exec-row-sub">{th ? "ไม่มีแชทในตัวกรองนี้" : "No conversations in this filter."}</span>
                </div>
              ) : (
                filteredThreads.slice(0, 12).map((item) => (
                  <button
                    key={item.id}
                    type="button"
                    className="cl-exec-row w-full text-left"
                    style={{ background: "transparent", borderLeft: 0, borderRight: 0, borderBottom: 0, cursor: "pointer" }}
                    onClick={() => setInspectThreadId(item.id)}
                  >
                    <div className="min-w-0 flex-1 pr-2">
                      <div className="flex items-center gap-2 text-sm font-semibold">
                        <span
                          className="cl-badge-dot"
                          style={{ background: item.unread ? "var(--ring)" : "var(--muted-ink)" }}
                        />
                        <span className="truncate">{item.display_name || item.title}</span>
                        <span className="cl-badge text-xs uppercase">{item.platform}</span>
                      </div>
                      <div className="cl-exec-row-sub truncate pt-0.5">
                        {item.last_message || item.status}
                      </div>
                    </div>
                    <ChevronRight size={14} aria-hidden className="text-[var(--muted-ink)]" />
                  </button>
                ))
              )}
            </>
          )}
        </div>
      ) : null}

      {segments.length > 0 ? (
        <div className="cl-exec-list">
          <div className="cl-exec-list-head">
            <span>{th ? "กลุ่มลูกค้า" : "Customer segments"}</span>
          </div>
          {segments.map((seg, i) => (
            <div key={String(seg.name ?? i)} className="cl-exec-row">
              <div>
                <div className="text-sm font-semibold">{String(seg.name ?? `Segment ${i + 1}`)}</div>
                <div className="cl-exec-row-sub tabular-nums">
                  {String(seg.count ?? 0)} {th ? "ราย" : "customers"}
                </div>
              </div>
              <span ref={fitFigure} className="text-sm font-semibold tabular-nums">
                {seg.revenue_baht ? `฿${String(seg.revenue_baht)}` : ""}
              </span>
            </div>
          ))}
        </div>
      ) : null}

      <div className="cl-exec-list">
        <button
          type="button"
          className="cl-exec-row w-full text-left"
          style={{ background: "transparent", border: 0, cursor: "pointer" }}
          onClick={() =>
            askAgentBriefing(
              th
                ? "ช่วยสรุปการทำงานของทีมขาย สถานะดีล และคิวแชทลูกค้า CRM วันนี้ให้หน่อย"
                : "Give me an executive briefing on sales team performance and customer CRM queue today",
            )
          }
        >
          <div className="cl-row" style={{ gap: 10 }}>
            <Sparkles size={16} aria-hidden style={{ color: "var(--ring)" }} />
            <span className="text-sm font-semibold">
              {th ? "ให้ AI Agent สรุปผลงานทีมขายและลูกค้าวันนี้" : "Ask AI Agent for Team & CRM Briefing"}
            </span>
          </div>
          <ChevronRight size={15} aria-hidden className="text-[var(--muted-ink)]" />
        </button>
      </div>

      {inspectedThread && (!threadDetailQuery.data || visible(threadDetailQuery.data.thread)) ? (
        <ShellPortal>
        <div className="cl-modal-backdrop" role="presentation" onClick={() => setInspectThreadId(null)}>
          <div
            className="cl-modal space-y-3"
            role="dialog"
            aria-modal="true"
            aria-label="Customer Conversation Observer"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="cl-row justify-between">
              <strong className="text-sm">
                {threadDetailQuery.data?.thread.title ?? (th ? "รายละเอียดแชทลูกค้า" : "Customer Thread")}
              </strong>
              {threadDetailQuery.isSuccess && inspectedThread.unread
                && <MarkInboxRead key={inspectedThread.id} threadId={inspectedThread.id} />}
              <button
                type="button"
                className="cl-exec-icon-btn"
                aria-label="Close"
                onClick={() => setInspectThreadId(null)}
              >
                <X size={16} />
              </button>
            </div>
            <div className="space-y-2 max-h-[55dvh] overflow-y-auto">
              {threadDetailQuery.isPending ? (
                <p className="cl-page-sub text-xs">{th ? "กำลังโหลดข้อความ..." : "Loading transcript..."}</p>
              ) : threadDetailQuery.isError ? (
                <p role="alert">{threadDetailQuery.error.message}</p>
              ) : (threadDetailQuery.data?.messages.length ?? 0) === 0 ? (
                <p className="cl-page-sub text-xs">{th ? "ยังไม่มีข้อความ" : "No messages in thread."}</p>
              ) : (
                threadDetailQuery.data!.messages.map((m) => (
                  <div
                    key={m.id}
                    className={m.direction === "out" ? "cl-exec-msg-user" : "cl-exec-msg-ai"}
                  >
                    <div className={m.direction === "out" ? "text-xs opacity-80" : "text-xs text-[var(--muted-ink)]"}>
                      {m.direction === "in" ? (th ? "ลูกค้า" : "Customer") : th ? "ทีมงาน" : "Team"}
                    </div>
                    <p className="m-0 whitespace-pre-wrap text-sm">{m.body}</p>
                  </div>
                ))
              )}
            </div>
            <button
              type="button"
              className="cl-btn cl-btn-primary w-full justify-center text-xs"
              onClick={() => {
                const title = threadDetailQuery.data?.thread.title || inspectThreadId;
                setInspectThreadId(null);
                askAgentBriefing(
                  th
                    ? `ช่วยตรวจคิวแชทและสรุปสถานะลูกค้าจาก CRM (หัวข้อ ${title}) ให้หน่อย`
                    : `Observe CRM inbox and summarize customer thread ${title}`,
                );
              }}
            >
              <Sparkles size={13} />
              {th ? "ให้ AI Agent สรุปเคสนี้" : "Ask AI Agent to Summarize"}
            </button>
          </div>
        </div>
        </ShellPortal>
      ) : null}
    </section>
  );
}

export function CrmPage() {
  const { locale, routeTitle } = useI18n();
  const th = locale === "th";
  const { ready, session } = useAuthSession();
  const canAccessInbox = session?.inbox_access === true;
  const mobileExecutive = isNativeMobileShell();
  const initialTab = (() => {
    const q = new URLSearchParams(window.location.search);
    const tParam = q.get("tab");
    if (tParam === "channels" || tParam === "rfm") return tParam;
    if (q.get("code") || q.get("error")) return "channels";
    return "inbox";
  })();
  const [crmTab, setCrmTab] = useState<"inbox" | "channels" | "rfm">(initialTab);
  const activeTab = canAccessInbox ? crmTab : "rfm";

  const segmentScopeReady = Boolean(ready && session?.authenticated && session.org_id && session.user_id);
  const canReadClients = useAccess().can("clients");
  const crmQuery = useQuery({
    queryKey: ["module", "/api/v2/commercial/crm", session?.org_id, session?.user_id, session?.session_id,
      session?.operating_site, session?.allowed_sites, canReadClients],
    queryFn: () => fetchJSON<{ org_id?: string; data?: Record<string, unknown> }>("/api/v2/commercial/crm"),
    enabled: segmentScopeReady && activeTab === "rfm" && !mobileExecutive,
    staleTime: 30_000,
    retry: false,
  });

  if (mobileExecutive && activeTab !== "channels") {
    return <MobileExecutiveCrmObserver canAccessInbox={canAccessInbox} ready={ready} th={th} />;
  }

  const segmentsRaw = crmQuery.data?.org_id === undefined || crmQuery.data.org_id === session?.org_id
    ? crmQuery.data?.data?.segments : undefined;
  const segments = Array.isArray(segmentsRaw) && segmentsRaw.every(seg => {
    const count = seg?.matched ?? seg?.count;
    return typeof seg?.name === "string" && seg.name.trim() && Number.isSafeInteger(count) && count >= 0;
  }) ? segmentsRaw : null;

  return (
    <section aria-labelledby="title-crm" className="space-y-3">
      <div className="cl-page-head">
        <div>
          <h1 id="title-crm" className="cl-page-title" data-testid="page-title">
            {routeTitle("crm")}
          </h1>
        </div>
        <div className="cl-row">
          <div className="cl-row" role="tablist" aria-label={routeTitle("crm")}>
            {(
              [
                ...(canAccessInbox
                  ? ([
                      ["inbox", "กล่องแชทลูกค้า", "Inbox"],
                      ["channels", "เชื่อม Facebook / เพจ", "Facebook / Pages"],
                    ] as const)
                  : []),
                ["rfm", "กลุ่มลูกค้า", "Customer segments"],
              ] as const
            ).map(([tab, thLabel, enLabel]) => (
              <button
                key={tab}
                type="button"
                role="tab"
                aria-selected={activeTab === tab}
                className={`cl-btn${activeTab === tab ? " cl-btn-primary" : ""}`}
                onClick={() => setCrmTab(tab)}
              >
                {th ? thLabel : enLabel}
              </button>
            ))}
          </div>
          {activeTab === "rfm" ? (
            <button type="button" className="cl-btn" disabled={!segmentScopeReady || crmQuery.isFetching} onClick={() => void crmQuery.refetch()}>
              {th ? "อัปเดตกลุ่มลูกค้า" : "Refresh Segments"}
            </button>
          ) : null}
        </div>
      </div>

      {activeTab === "rfm" ? (
        !segmentScopeReady || crmQuery.isPending || (crmQuery.isFetching && (!crmQuery.isSuccess || !segments?.length)) ? (
          <p className="cl-card" role="status">{th ? "กำลังโหลดกลุ่มลูกค้า…" : "Loading customer segments…"}</p>
        ) : crmQuery.isError || !segments ? (
          <p className="cl-card" role="alert">
            {th ? "โหลดกลุ่มลูกค้าไม่ได้ กดอัปเดตกลุ่มลูกค้าเพื่อลองอีกครั้ง" : "Could not load customer segments. Select Refresh Segments to try again."}
          </p>
        ) : segments.length ? (
          // Names and counts only: the server also sends ids and filter rules, which are not for reading.
          <div className="cl-exec-list">
            {segments.map((seg, i) => (
              <div key={String(seg.id ?? seg.name ?? i)} className="cl-exec-row">
                <div className="text-sm font-semibold">{seg.name}</div>
                <span className="text-sm tabular-nums">
                  {seg.matched ?? seg.count} {th ? "ราย" : "customers"}
                </span>
              </div>
            ))}
          </div>
        ) : (
          <p className="cl-card" role="status">
            {th ? "ยังไม่มีกลุ่มลูกค้า กดอัปเดตกลุ่มลูกค้าเพื่อตรวจสอบอีกครั้ง" : "No customer segments yet. Select Refresh Segments to check again."}
          </p>
        )
      ) : (
        <CrmInboxPanel
          initialSection={activeTab === "channels" ? "channels" : "inbox"}
          onSectionChange={setCrmTab}
        />
      )}
    </section>
  );
}

function isCallbackInstant(value: unknown): value is string {
  // Require a zone and reject rollovers such as February 30 or 24:00 before formatting.
  if (typeof value !== "string" || !/^\d{4}-\d{2}-\d{2}T(?:[01]\d|2[0-3]):\d{2}(?::\d{2}(?:\.\d+)?)?(?:Z|[+-]\d{2}:\d{2})$/.test(value)) return false;
  const day = value.slice(0, 10);
  return Number.isFinite(Date.parse(value)) && new Date(day).toISOString().startsWith(day);
}

export function TelesalePage() {
  const { locale } = useI18n();
  const th = locale === "th";
  return (
    <SharedDomainPage
      routeKey="telesale"
      endpoint="/api/v2/commercial/telesale"
      recordHeading={th ? "รายละเอียดการโทร" : "Call details"}
      columns={[
        { key: "lead_name", label: "Lead" },
        { key: "outcome", label: "Outcome", render: ({ outcome }) =>
          outcome === "dnc" && !th ? "Do not call" : valueLabel(outcome, locale) },
        { key: "duration_sec", label: "Duration (s)", render: ({ duration_sec: seconds }) => {
          if (typeof seconds !== "number" || !Number.isSafeInteger(seconds) || seconds < 0) {
            return th ? "ไม่มีข้อมูลระยะเวลา" : "Duration unavailable";
          }
          // The PostgreSQL compatibility layer can supply zero without a measurement.
          if (seconds === 0) return th ? "ระบบระบุ 0 วินาที (ยังไม่ยืนยัน)" : "Reported 0 seconds (unconfirmed)";
          return th ? `${seconds} วินาที` : `${seconds} ${seconds === 1 ? "second" : "seconds"}`;
        } },
        { key: "follow_up_at", label: th ? "เวลานัดโทรกลับ" : "Callback time", render: ({ outcome, follow_up_at }) => {
          if (outcome !== "callback") return "—";
          if (!isCallbackInstant(follow_up_at)) return th ? "ไม่มีข้อมูลเวลานัดโทรกลับ" : "Callback time unavailable";
          return `${formatDateValue(follow_up_at, locale)} (${th ? "เวลากรุงเทพฯ" : "Bangkok time"})`;
        } },
      ]}
    />
  );
}

function posProducts(rows: Record<string, unknown>[]) {
  return rows.map(row => {
    const name = typeof row.name === "string" ? row.name.trim() : "";
    const sku = typeof row.sku === "string" ? row.sku.trim() : "";
    const satang = clientSatang(row.unit_price_baht);
    const price = satang !== undefined && satang >= 0n && Number.isSafeInteger(Number(satang))
      ? displayBaht(row, "unit_price_baht") : null;
    return { name, sku, price };
  });
}

export function PosPage() {
  const { locale, routeTitle, t } = useI18n();
  const th = locale === "th";
  const { ready, session } = useAuthSession();
  const scope = JSON.stringify([session?.org_id, session?.user_id, session?.session_id, session?.operating_site,
    session?.role, session?.roles, session?.permissions, session?.allowed_sites, session?.allowed_departments]);
  const productsQuery = useQuery({
    queryKey: ["module", "/api/v2/ops/products", scope],
    queryFn: () => fetchJSON<ModuleListResponse>("/api/v2/ops/products"),
    enabled: ready,
    staleTime: 30_000,
    retry: false,
  });


  const waitingForProducts = !ready || productsQuery.isPending || productsQuery.fetchStatus !== "idle";
  const data = ready && session?.authenticated && productsQuery.isSuccess ? productsQuery.data : null;
  const valid = Array.isArray(data?.items) && (data.org_id === undefined || data.org_id === session?.org_id)
    && data.items.every(row => row && typeof row === "object" && !Array.isArray(row)
      && (row.org_id === undefined || row.org_id === session?.org_id));
  const catalog = valid ? posProducts(data.items) : [];

  return (
    <section aria-labelledby="title-pos" className="space-y-4">
      <div className="cl-page-head">
        <div>
          <h1 id="title-pos" className="cl-page-title" data-testid="page-title">
            {routeTitle("pos")}
          </h1>
        </div>
      </div>

      <div className="cl-card min-w-0 space-y-3 [overflow-wrap:anywhere]">
        <strong className="flex items-center gap-2 text-sm">
          <LayoutGrid size={15} />
          {th ? "รายการสินค้าหน้าร้าน" : "POS Product Grid"}
        </strong>
        {waitingForProducts && (
          <p role="status">
            {ready && productsQuery.isPaused
              ? (th ? "ออฟไลน์ จะโหลดสินค้าเมื่อเชื่อมต่ออีกครั้ง" : "Offline. Products will load when you reconnect.")
              : valid
                ? (th ? "กำลังอัปเดตข้อมูลสินค้า…" : "Refreshing products…")
                : (th ? "กำลังโหลดสินค้า…" : "Loading products…")}
            {catalog.length > 0 && (th ? " ข้อมูลที่แสดงอาจไม่เป็นปัจจุบัน" : " Displayed products may be out of date.")}
          </p>
        )}
        {waitingForProducts && !catalog.length ? null : !valid ? (
          <p role="alert">{t(readErrorKey(productsQuery.error))}</p>
        ) : catalog.length === 0 ? (
          <p>{th ? "ไม่มีสินค้าในรายการ" : "No products in this list."}</p>
        ) : (
          <ul className="cl-pos-grid">
            {catalog.map((item, index) => (
              <li key={index} className="cl-card min-w-0">
                <span className="text-xs tabular-nums">{item.sku}</span>
                <strong className="block text-sm">{item.name}</strong>
                <span ref={fitFigure} className="mt-1 block font-semibold tabular-nums">{item.price ?? "—"}</span>
              </li>
            ))}
          </ul>
        )}
      </div>

      <SharedDomainPage
        routeKey="pos"
        endpoint="/api/v2/commercial/pos"
        recordHeading={th ? "รายละเอียดเอกสารหน้าร้าน" : "POS document details"}
        omitHeader
        columns={[
          { key: "receipt_no", label: th ? "เลขที่เอกสาร" : "Document number", render: (row) => docNumber(row.receipt_no, locale) },
          { key: "payment_method", label: "Method", render: ({ payment_method }) =>
            typeof payment_method === "string" && payment_method.trim() ? valueLabel(payment_method, locale)
              : th ? "ไม่มีข้อมูลวิธีชำระเงิน" : "Payment method unavailable" },
          { key: "status", label: "Status" },
          { key: "total_baht", label: "Total", satangFormattedKey: "total_baht", render: row =>
            clientSatang(row.total_baht) === undefined ? "—" : displayBaht(row, "total_baht") },
        ]}
      />
    </section>
  );
}

export function appointmentOnDay(value: unknown, day: Date) {
  if (typeof value !== "string") return false;
  const instant = new Date(value);
  return Number.isFinite(instant.getTime()) && bangkokToday(instant) === day.toLocaleDateString("en-CA");
}

export function AppointmentsPage() {
  const { locale, t } = useI18n();
  const [selectedDay, setSelectedDay] = useState<Date>();

  return (
    <div className="space-y-3">
      <SharedDomainPage
        routeKey="appointments"
        endpoint="/api/v2/commercial/appointments"
        filterRow={selectedDay ? row => appointmentOnDay(row.scheduled_at, selectedDay) : undefined}
        emptyMessage={selectedDay ? () => locale === "th"
          ? "ไม่พบนัดหมายของวันที่เลือกในรายการที่โหลดแล้ว"
          : "No appointments for this date in the loaded list." : undefined}
        columns={[
          { key: "client_name", label: "Client" },
          { key: "branch_name", label: "Branch" },
          { key: "scheduled_at", label: "Scheduled" },
          { key: "status", label: "Status" },
        ]}
      >
        <div className="mt-3">
          <Suspense fallback={<div className="cl-card cl-page-sub">{t("loadingWorkspace")}</div>}>
            <LazyAppointmentsCalendar selected={selectedDay} onSelect={setSelectedDay} thai={locale === "th"} />
          </Suspense>
        </div>
      </SharedDomainPage>
    </div>
  );
}

export function ClinicChartsPage() {
  const { locale } = useI18n();
  const { ready, session } = useAuthSession();
  const th = locale === "th";
  const scope = JSON.stringify([ready, session?.org_id, session?.user_id, session?.session_id, session?.operating_site,
    session?.role, session?.roles, session?.permissions, session?.allowed_sites, session?.allowed_departments]);
  // The PG adapter puts HN in patient_name. Fixtures can supply other text here.
  const reference = (row: Record<string, unknown>) => typeof row.patient_name === "string" ? row.patient_name.trim() : "";

  return (
    <SharedDomainPage
      key={scope}
      recordScope={scope}
      routeKey="clinic-charts"
      endpoint="/api/v2/commercial/clinic/charts"
      clinicReference={reference}
      recordHeading={th ? "รายละเอียดเวชระเบียน" : "Chart details"}
      columns={[
        { key: "patient_name", label: th ? "รหัสผู้ป่วย (HN)" : "Patient reference (HN)", render: row => reference(row) || "—" },
        {
          key: "visit_date", label: th ? "วันที่มารับบริการล่าสุด" : "Last visit",
          render: ({ visit_date }) => typeof visit_date === "string" && /^[1-9]\d{3}-\d{2}-\d{2}$/.test(visit_date)
            && new Date(visit_date).toJSON()?.slice(0, 10) === visit_date
            ? formatDateValue(visit_date, locale) : "—",
        },
        {
          key: "status", label: th ? "ประเภทการเข้าถึง" : "Access type",
          render: ({ status }) => status === "care_team" || status === "break_glass" ? valueLabel(status, locale) : "—",
        },
      ]}
    >
      <div className="cl-card cl-row" style={{ marginTop: 12 }}>
        <ShieldAlert size={16} aria-hidden />
        <span className="text-xs font-semibold">
          {th
            ? "หน้านี้แสดงเฉพาะรหัสผู้ป่วย วันที่มารับบริการล่าสุด และประเภทการเข้าถึง ไม่แสดงบันทึกการรักษา"
            : "Only the patient reference, last visit date and access type are shown. Clinical notes are not displayed here."}
        </span>
      </div>
    </SharedDomainPage>
  );
}
