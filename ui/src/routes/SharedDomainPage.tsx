import { RecordView, useRecordView, type RecordField } from "../components/RecordView";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { ChevronRight, X } from "lucide-react";
import { useEffect, useId, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { useAccess, useAuthSession } from "../components/AuthGate";
import { EmptyActionCard } from "../components/EmptyActionCard";
import { MenuItem, MoreMenu } from "../components/Menu";
import { useToast } from "../components/ToastProvider";
import { displayBaht, fetchJSON, readErrorKey, type ModuleListResponse } from "../lib/api";
import { useI18n, type RouteKey } from "../lib/i18n";
import { cellText, columnLabel, docNumber, formatDateValue } from "../lib/labels";

export interface ColumnDef {
  key: string;
  /** The English header; columnLabel gives the Thai one (lib/labels.ts). */
  label: string;
  satangFormattedKey?: string;
  render?: (row: Record<string, unknown>) => ReactNode;
}

/** Rows the caller may archive: POST `${endpoint}/archive` hides one from the default list. */
export interface ArchiveOption {
  module: string;
  /** Owners and admins alone (shared catalog data), whatever module:delete says. */
  adminOnly?: boolean;
  label: (row: Record<string, unknown>) => string;
}

interface SharedDomainPageProps {
  routeKey: RouteKey;
  endpoint: string;
  columns: ColumnDef[];
  filterRow?: (row: Record<string, unknown>) => boolean;
  compareRows?: (a: Record<string, unknown>, b: Record<string, unknown>) => number;
  recordHeading?: string;
  recordScope?: string;
  recordColumns?: (row: Record<string, unknown>) => ColumnDef[];
  refreshMessage?: string;
  emptyMessage?: (archived: boolean) => string;
  clinicReference?: (row: Record<string, unknown>) => string;
  emptyActionLabel?: string;
  onEmptyAction?: () => void;
  omitHeader?: boolean;
  children?: ReactNode;
  archive?: ArchiveOption;
  /** For a record with its own screen; otherwise a row opens the shared record view. */
  onOpen?: (row: Record<string, unknown>) => void;
}

function stableRowId(id: unknown) {
  if (typeof id === "string" && id.trim()) return id;
  if (typeof id === "number" && Number.isFinite(id)) return String(id);
  return null;
}

const reviewControl = { borderColor: "var(--ring)" };
const noRouteChanges = () => () => {};
const emptyLocation = () => "";

function SelectedRecord({ recordId, fields, index, count, th, step, onClose }: {
  recordId: string;
  fields: RecordField[];
  index: number;
  count: number;
  th: boolean;
  step: (index: number) => void;
  onClose: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const cleanupClose = useRef(false);
  const title = useId();
  useEffect(() => {
    const el = dialog.current;
    cleanupClose.current = false;
    if (el && !el.open) el.showModal?.();
    return () => {
      if (el?.open) {
        cleanupClose.current = true;
        el.close?.();
      }
    };
  }, []);
  const dismiss = () => {
    if (dialog.current?.close) dialog.current.close();
    else onClose();
  };

  return (
    <dialog
      ref={dialog}
      className="cl-card cl-record"
      aria-labelledby={title}
      onClose={(event) => {
        if (!cleanupClose.current && !event.currentTarget.open) onClose();
      }}
      onClick={(event) => { if (event.target === event.currentTarget) dismiss(); }}
    >
      <div className="sticky top-0 z-10 mb-2 flex items-start justify-between gap-2 bg-[var(--card)] pb-1">
        <div>
          <h2 id={title} className="font-semibold">{th ? "ตรวจรายการที่เลือก" : "Review selected"}</h2>
          <p role="status" className="cl-page-sub m-0">{index + 1} / {count}</p>
        </div>
        <button
          type="button"
          className="cl-btn shrink-0 justify-center p-0"
          style={{ minWidth: 44, minHeight: 44 }}
          aria-label={th ? "ปิด" : "Close"}
          onClick={dismiss}
        >
          <X size={18} aria-hidden />
        </button>
      </div>
      {/* Reset record renderers on each step while retaining focus in the dialog controls. */}
      <dl key={recordId}>{fields.map((field) => <div key={field.label}><dt>{field.label}</dt><dd>{field.value}</dd></div>)}</dl>
      <form method="dialog" className="cl-row flex-wrap">
        <button type="submit" className="cl-btn cl-review-control" style={reviewControl} autoFocus>{th ? "ปิด" : "Close"}</button>
        {[-1, 1].map((direction) => {
          const target = index + direction;
          const unavailable = target < 0 || target >= count;
          return (
            <button
              key={direction}
              type="button"
              className="cl-btn cl-review-control"
              style={unavailable ? { ...reviewControl, borderStyle: "dashed", color: "var(--muted-ink)" } : reviewControl}
              // Keep focus on the step button when reaching either end of the selection.
              aria-disabled={unavailable}
              onClick={() => { if (!unavailable) step(target); }}
            >
              {direction < 0 ? (th ? "ก่อนหน้า" : "Previous") : (th ? "ถัดไป" : "Next")}
            </button>
          );
        })}
      </form>
    </dialog>
  );
}

function SettingsDiagnostics({ data }: { data: unknown }) {
  const { locale } = useI18n();
  const [open, setOpen] = useState(false);
  return (
    <details className="cl-card cl-diagnostics mt-3" data-testid="raw-diagnostics" onToggle={e => setOpen(e.currentTarget.open)}>
      <summary className="py-3">{locale === "th" ? "ข้อมูลวินิจฉัยระบบ (ผู้ดูแลระบบ)" : "System diagnostics (administrators)"}</summary>
      {open && <SettingsReport data={data} />}
    </details>
  );
}

function SettingsReport({ data }: { data: unknown }) {
  const { locale } = useI18n();
  const th = locale === "th";
  const [showRaw, setShowRaw] = useState(false);
  const fields = (value: unknown): Record<string, unknown> =>
    value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : {};
  const report = fields(data);
  const sections = fields(report.sections);
  const agent = fields(report.agent);
  const rows: [string, string][] = [];
  const addCount = (label: string, value: unknown) => {
    if (typeof value === "number" && Number.isSafeInteger(value) && value >= 0) {
      rows.push([label, value.toLocaleString(th ? "th-TH" : "en-GB")]);
    }
  };
  const observed = report.observed_at;
  const timestamp = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/;
  if (typeof observed === "string" && timestamp.test(observed) && Number.isFinite(Date.parse(observed))) {
    rows.push([th ? "เวลาที่บันทึก (กรุงเทพฯ)" : "Recorded (Bangkok)", formatDateValue(observed, locale)]);
  }
  // The response caps item lists at 20. Only the reported counts are totals.
  addCount(th ? "งานที่ไม่มีความคืบหน้า" : "Stale work", fields(sections.stale).count);
  addCount(th ? "งานที่ติดขัด" : "Blocked work", fields(sections.blocked).count);
  addCount(th ? "รายการรออนุมัตินาน" : "Overdue approvals", fields(sections.approval).count);
  addCount(th ? "งานระบบที่ล่าช้าหรือล้มเหลว" : "Delayed or failed jobs", fields(report.jobs).count);
  const period = agent.window_days === 30 ? (th ? " (30 วัน)" : " (30 days)") : "";
  addCount((th ? "จำนวนครั้งที่เอเจนต์ทำงาน" : "Agent runs") + period, agent.runs);
  addCount((th ? "ครั้งที่เอเจนต์ทำงานล้มเหลว" : "Failed agent runs") + period, agent.failures);
  if (report.sqlite_aead === "healthy") rows.push([th ? "การเข้ารหัส SQLite" : "SQLite encryption", th ? "ปกติ" : "Healthy"]);
  if (report.pqtls === "X25519MLKEM768") rows.push([th ? "การแลกเปลี่ยนกุญแจ TLS" : "TLS key exchange", report.pqtls]);
  if (report.osjail === "active") rows.push([th ? "การแยกโปรเซส" : "Process isolation", th ? "ทำงานอยู่" : "Active"]);

  return (
    <>
      <p role="status" className="cl-page-sub">
        {rows.length ? (th ? "ข้อมูลตามรายงานเท่านั้น" : "Reported values only") : (th ? "ไม่มีข้อมูลสำหรับสรุป" : "No summary available")}
      </p>
      {rows.length > 0 && (
        <dl className="my-3 space-y-2">
          {rows.map(([label, value]) => (
            <div className="flex flex-wrap items-baseline justify-between gap-x-3" key={label}>
              <dt>{label}</dt>
              <dd className="font-semibold tabular-nums">{value}</dd>
            </div>
          ))}
        </dl>
      )}
      <details className="cl-diagnostics" onToggle={e => setShowRaw(e.currentTarget.open)}>
        <summary className="py-3">{th ? "ดูข้อมูลดิบ (JSON)" : "View raw data (JSON)"}</summary>
        {showRaw && <pre className="whitespace-pre-wrap break-all tabular-nums">{JSON.stringify(data, null, 2)}</pre>}
      </details>
    </>
  );
}

export function SharedDomainPage({
  routeKey,
  endpoint,
  columns,
  filterRow,
  compareRows,
  recordHeading,
  recordScope,
  recordColumns,
  refreshMessage,
  emptyMessage,
  clinicReference,
  emptyActionLabel,
  onEmptyAction,
  omitHeader = false,
  children,
  archive,
  onOpen,
}: SharedDomainPageProps) {
  const { locale, routeTitle, t } = useI18n();
  const th = locale === "th";
  const { ready, session } = useAuthSession();
  const history = useRouter({ warn: false })?.history;
  const location = useSyncExternalStore(
    history?.subscribe ?? noRouteChanges,
    () => history ? history.location.pathname + history.location.search : "",
    emptyLocation,
  );
  const access = useAccess();
  const admin = access.full;
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const [showArchived, setShowArchived] = useState(false);
  const products = routeKey === "products";
  const inventory = routeKey === "inventory";
  const hr = routeKey === "hr";
  const keyboardTable = inventory || hr;
  const boundedTable = products || keyboardTable;
  const archivedProducts = products && showArchived;
  const [pending, setPending] = useState<Record<string, unknown> | null>(null);
  const [listSearch, setListSearch] = useState("");
  const [chart, setChart] = useState<WeakSet<object> | null>(null);
  const [selection, setSelection] = useState<{ scope: string; ids: Set<string>; index: number | null } | null>(null);
  const selectButton = useRef<HTMLButtonElement>(null);
  const reviewButton = useRef<HTMLButtonElement>(null);
  const selectionHint = useId();
  const refreshed = hr ? (th ? "รีเฟรชรายชื่อบุคลากรแล้ว" : "Personnel list refreshed.") : refreshMessage;
  const [manualRefresh, setManualRefresh] = useState<{ scope: string; version?: number } | null>(null);
  const canArchive = !!archive && !showArchived && (archive.adminOnly ? admin : access.can(archive.module, "delete"));
  // Mutations elsewhere invalidate ["module", endpoint], which covers the archived view too.
  const queryKey = ["module", endpoint, ...(recordScope ? [recordScope] : []), ...(showArchived ? ["archived"] : [])];
  const query = useQuery({
    queryKey,
    queryFn: () => fetchJSON<ModuleListResponse | { data?: unknown }>(showArchived ? `${endpoint}?archived=1` : endpoint),
    enabled: ready,
    staleTime: 30_000,
    retry: false,
  });
  useEffect(() => {
    if (!recordScope) return;
    // Retire only previous scopes, including pending reads. Keep the current list fresh across remounts.
    queryClient.removeQueries({
      queryKey: ["module", endpoint], type: "inactive", predicate: q => q.queryKey[2] !== recordScope,
    });
  }, [queryClient, endpoint, recordScope]);

  const payload = (clinicReference || hr) && (!ready || !query.isSuccess) ? undefined : query.data;
  const loaded = payload && "items" in payload && Array.isArray(payload.items) ? payload.items : [];
  const items = filterRow ? loaded.filter(filterRow) : loaded;
  const quotes = routeKey === "quotes";
  const canSearch = (!!clinicReference || quotes) && items.length > 0;
  const normalizeReference = (value: string) =>
    value.toLowerCase().replace(/[๐-๙]/g, digit => String(digit.charCodeAt(0) - 0x0e50));
  const needle = canSearch ? normalizeReference(listSearch.trim()) : "";
  const rows = needle ? items.filter(row => {
    if (clinicReference) return normalizeReference(clinicReference(row)).includes(needle);
    return normalizeReference(docNumber(row.quote_no, locale)).includes(needle)
      || normalizeReference(cellText("client_name", row.client_name, locale)).includes(needle);
  }) : compareRows ? [...items].sort(compareRows) : items;
  // A chart is open only while that exact row is visible. Never retain a clinical payload in dialog state.
  const currentChart = chart && rows.find(row => chart.has(row));
  if (chart && !currentChart) setChart(null);
  if (listSearch && !items.length) setListSearch("");
  const filterList = (value: string) => {
    setListSearch(value);
    setChart(null);
    setSelection(null);
  };
  const rpcData = !clinicReference && payload && "data" in payload ? payload.data : undefined;
  const hasRpcData = rpcData !== undefined && rpcData !== null;
  const isLoading = !ready || query.isPending;
  const rowIds = rows.map((row) => stableRowId(row.id));
  const uniqueIds = new Set<string>();
  const duplicateIds = new Set<string>();
  for (const id of rowIds) {
    if (id === null) continue;
    if (uniqueIds.has(id)) duplicateIds.add(id);
    uniqueIds.add(id);
  }
  const canSelect = !isLoading && !query.isError && columns.length > 0 && uniqueIds.size > duplicateIds.size;
  const listScope = [routeKey, endpoint, location, session?.org_id, session?.user_id, session?.session_id,
    session?.operating_site, session?.role, session?.roles, session?.permissions, showArchived];
  const scope = JSON.stringify([...listScope, rowIds]);
  const refreshScope = refreshed ? JSON.stringify([...listScope, recordScope]) : "";
  const resultChanged = manualRefresh?.version !== undefined && (!query.isSuccess || query.fetchStatus !== "idle"
    || queryClient.getQueryState(queryKey)?.dataUpdateCount !== manualRefresh.version);
  if (manualRefresh && (!ready || manualRefresh.scope !== refreshScope || resultChanged)) setManualRefresh(null);
  const refresh = () => {
    setSelection(null);
    // A slow first read of either HR panel would otherwise be reused by invalidation.
    if (hr) void queryClient.cancelQueries({ queryKey });
    const reads = hr ? queryClient.invalidateQueries({ queryKey }, { throwOnError: true }) : query.refetch();
    if (!refreshed) return;
    // refetch() can resolve with cached data or a replacement fetch after cancellation.
    // Only the in-flight request started by this click may announce success.
    const entry = queryClient.getQueryCache().find({ queryKey });
    const request = { scope: refreshScope };
    setManualRefresh(request);
    void Promise.all([entry?.promise?.then(() => entry.state.dataUpdateCount), reads]).then(
      ([version]) => setManualRefresh(active => active === request ? { ...request, version } : active),
      () => setManualRefresh(active => active === request ? null : active),
    );
  };
  // Drop stale state before displaying any controls or detail from a different result list.
  if (selection && (!canSelect || selection.scope !== scope)) setSelection(null);
  const selectedRows = selection ? rows.flatMap((row, idx) => {
    const id = rowIds[idx];
    return id !== null && selection.ids.has(id) ? [{ id, row }] : [];
  }) : [];
  const reviewIndex = selection?.index ?? null;
  const reviewed = reviewIndex === null ? undefined : selectedRows[reviewIndex];
  const archiveRow = useMutation({
    mutationFn: (id: string) => fetchJSON(`${endpoint}/archive`, { method: "POST", body: JSON.stringify({ id }) }),
    onSuccess: () => {
      setPending(null);
      pushToast(th ? "เก็บเข้าคลังแล้ว" : "Archived", "success");
      void queryClient.invalidateQueries({ queryKey: ["module", endpoint] });
    },
    onError: (error) => pushToast(t(readErrorKey(error)), "error"),
  });

  const cell = (c: ColumnDef, row: Record<string, unknown>) =>
    c.render ? c.render(row) : c.satangFormattedKey ? displayBaht(row, c.satangFormattedKey) : cellText(c.key, row[c.key], locale);
  const fieldsOf = (row: Record<string, unknown>) => (recordColumns?.(row) ?? columns)
    .map((c) => ({ label: columnLabel(c.label, locale), value: cell(c, row) }));
  const record = useRecordView((row: Record<string, unknown>) => {
    if (!recordColumns) return fieldsOf(row);
    const { id, identity } = row;
    const current = identity instanceof WeakSet ? rows.find(item => identity.has(item))
      : typeof id === "string" && !duplicateIds.has(id) ? rows[rowIds.indexOf(id)] : undefined;
    if (!isLoading && !query.isError && current) return fieldsOf(current);
    const message = isLoading ? t("loadingWorkspace") : query.isError ? t(readErrorKey(query.error))
      : th ? "ไม่พบรายการนี้ในรายการปัจจุบัน" : "This record is no longer in the list.";
    return [{ label: columnLabel("Status", locale), value: message }];
  }, clinicReference ? row => setChart(new WeakSet([row])) : onOpen, recordHeading);

  const noMatch = !needle || rows.length ? "" : quotes
    ? (th ? "ไม่พบใบเสนอราคาในรายการที่โหลดแล้ว" : "No matching quote in the loaded list.")
    : (th ? "ไม่พบรหัสผู้ป่วยในรายการที่โหลดแล้ว" : "No matching patient reference in the loaded charts.");
  const badgeText = (() => {
    if (canSearch) return th ? `แสดง ${rows.length} จาก ${items.length} รายการที่โหลดแล้ว`
      : `${rows.length} of ${items.length} loaded ${quotes ? "quotes" : "charts"}`;
    if (rows.length > 0) return `${rows.length} ${locale === "th" ? "รายการ" : "records"}`;
    if (hasRpcData) return "";
    if (query.isError) return t("loadFailed");
    if (query.isSuccess) return t("emptyBadge");
    return "...";
  })();

  return (
    <section
      className="min-w-0 max-w-full [overflow-wrap:anywhere]"
      aria-labelledby={omitHeader ? undefined : `title-${routeKey}`}
      onKeyDown={(event) => {
        if (event.key === "Escape" && !event.defaultPrevented && selection &&
            !(event.target as Element).closest("dialog[open]")) {
          setSelection(null);
          selectButton.current?.focus();
        }
      }}
    >
      {!omitHeader ? (
        <div className="cl-page-head">
          <div>
            <h1 id={`title-${routeKey}`} className="cl-page-title" data-testid="page-title">
              {archivedProducts ? (th ? "สินค้าที่เก็บเข้าคลัง" : "Archived products") : routeTitle(routeKey)}
            </h1>
            {archivedProducts ? (
              <p className="cl-page-sub">
                {th ? "กด “รายการที่เก็บเข้าคลัง” อีกครั้งเพื่อกลับไปรายการสินค้า" : "Select Archived again to return to active products."}
              </p>
            ) : null}
          </div>
          <div className="cl-row flex-wrap">
            {canSearch ? (
              <span className="cl-badge tabular-nums" role="status" aria-live="polite" aria-atomic="true">
                {badgeText}
                {noMatch && <span className="sr-only"> {noMatch}</span>}
              </span>
            ) : badgeText ? <span className="cl-badge tabular-nums">{badgeText}</span> : null}
            {archive ? (
              <button
                type="button"
                className={`cl-btn${showArchived ? " cl-btn-primary" : ""}`}
                aria-pressed={showArchived}
                data-testid="show-archived"
                onClick={() => {
                  setPending(null);
                  setShowArchived((value) => !value);
                }}
              >
                {th ? "รายการที่เก็บเข้าคลัง" : "Archived"}
              </button>
            ) : null}
            <button
              type="button"
              className="cl-btn"
              disabled={!ready || query.isFetching}
              onClick={refresh}
            >
              {t("refresh")}
            </button>
            {refreshed && manualRefresh?.version !== undefined ? (
              <span role="status" className="cl-page-sub">{refreshed}</span>
            ) : null}
          </div>
        </div>
      ) : null}

      {archivedProducts ? null : children}

      {canSearch ? (
        <div className="cl-row mt-3 flex-wrap items-end">
          <label className="grid min-w-0 gap-1 text-sm font-semibold">
            {quotes
              ? (th ? "ค้นหาใบเสนอราคาที่โหลดแล้วด้วยเลขที่หรือชื่อลูกค้า" : "Search loaded quotes by number or client")
              : th ? "ค้นหารหัสผู้ป่วย (HN) ในรายการที่โหลดแล้ว" : "Search loaded charts by patient reference (HN)"}
            <input
              type="search"
              className="cl-input min-w-0"
              autoComplete="off"
              autoCorrect="off"
              spellCheck={false}
              value={listSearch}
              onChange={event => filterList(event.currentTarget.value)}
            />
          </label>
          <button type="button" className="cl-btn" disabled={!listSearch} onClick={() => filterList("")}>
            {th ? "ล้างการค้นหา" : "Clear search"}
          </button>
        </div>
      ) : null}

      {pending && archive ? (
        <div className="cl-card cl-row" style={{ marginTop: 12, overflowWrap: "anywhere" }} role="group" aria-label={th ? "ยืนยันการเก็บเข้าคลัง" : "Confirm archive"} data-testid="archive-confirm">
          <span>
            {th
              ? `เก็บ “${archive.label(pending)}” เข้าคลังหรือไม่ รายการจะหายจากรายการหลัก แต่เอกสารที่อ้างถึงยังเก็บไว้ครบ`
              : `Archive “${archive.label(pending)}”? It leaves this list; documents that refer to it keep it.`}
          </span>
          <button
            type="button"
            className="cl-btn cl-btn-primary"
            autoFocus
            data-testid="archive-confirm-button"
            disabled={archiveRow.isPending}
            onClick={() => archiveRow.mutate(String(pending.id))}
          >
            {th ? "เก็บเข้าคลัง" : "Archive"}
          </button>
          <button type="button" className="cl-btn" onClick={() => setPending(null)}>
            {th ? "ยกเลิก" : "Cancel"}
          </button>
        </div>
      ) : null}

      {isLoading ? (
        <div className="cl-card cl-page-sub" style={{ marginTop: 12 }} data-testid="loading-state">
          {t("loadingWorkspace")}
        </div>
      ) : query.isError ? (
        <div className="cl-card cl-row" style={{ marginTop: 12 }} role="alert" data-testid="error-state">
          <span className="cl-page-sub">
            {t(readErrorKey(query.error))}
          </span>
          <button type="button" className="cl-btn" onClick={() => void query.refetch()}>
            {t("retry")}
          </button>
        </div>
      ) : rows.length > 0 ? (
        <>
          {canSelect ? (
            <div className="cl-row mt-3">
              <button
                ref={selectButton}
                type="button"
                className={`cl-btn cl-review-control${hr && selection ? " cl-btn-primary" : ""}`}
                style={reviewControl}
                aria-pressed={selection !== null}
                aria-describedby={hr && selection ? selectionHint : undefined}
                onClick={() => setSelection(selection ? null : { scope, ids: new Set(), index: null })}
              >
                {hr && selection ? (th ? "ออกจากโหมดเลือก" : "Exit selection") : (th ? "เลือกแถว" : "Select rows")}
              </button>
              {hr && selection ? (
                <span role="status" className="font-semibold tabular-nums">
                  {th ? `เลือกแล้ว ${selectedRows.length} แถว` : `${selectedRows.length} selected`}
                </span>
              ) : null}
              {selection && selectedRows.length > 0 ? (
                <button
                  ref={reviewButton}
                  type="button"
                  className="cl-btn cl-review-control cl-btn-primary"
                  style={reviewControl}
                  onClick={() => setSelection({ ...selection, index: 0 })}
                >
                  {th ? "ตรวจรายการที่เลือก" : "Review selected"}
                </button>
              ) : null}
              {hr && selection ? (
                <span id={selectionHint} className="cl-page-sub">
                  {th ? "เมื่อออกจากโหมดเลือกหรือกด Escape ระบบจะล้างการเลือกทั้งหมด"
                    : "Exiting selection or pressing Escape clears all selections."}
                </span>
              ) : null}
            </div>
          ) : null}
          {hr ? (
            <p className="cl-page-sub mt-3">{th ? "คลิกแถวหรือกด Enter เพื่อดูรายละเอียด" : "Click a row or press Enter to view details."}</p>
          ) : null}
          <div
            className={`cl-card min-w-0 max-w-full overflow-x-auto${boundedTable ? " sm:max-h-[60dvh] sm:overflow-y-auto sm:scroll-pt-14" : ""}`}
            role={keyboardTable ? "region" : undefined}
            aria-labelledby={keyboardTable ? `title-${routeKey}` : undefined}
            tabIndex={keyboardTable ? 0 : undefined}
            style={{ marginTop: 12 }}
          >
            <table className="cl-table cl-table-stack">
              <thead className={boundedTable ? "sm:sticky sm:top-0 sm:z-10" : undefined}>
                <tr>
                  {selection ? <th scope="col">{th ? "เลือก" : "Select"}</th> : null}
                  {columns.map((c) => (
                    <th key={c.key}>{columnLabel(c.label, locale)}</th>
                  ))}
                  {canArchive ? <th aria-label={th ? "การทำงาน" : "Actions"} /> : null}
                </tr>
              </thead>
              <tbody>
                {rows.map((row, idx) => {
                  const id = rowIds[idx];
                  const selectable = id !== null && !duplicateIds.has(id);
                  // Only IDs unique at click time may follow a refresh. Don't keep a private row snapshot alive.
                  const target = !recordColumns || onOpen ? row : selectable ? { id } : { identity: new WeakSet([row]) };
                  const firstCell = selection && selectable
                    ? (routeKey === "expenses" ? row.claim_no : cell(columns[0], row)) : null;
                  return (
                    <tr key={selectable ? `id:${id}` : `row:${idx}`} {...record.rowProps(target)}>
                      {selection ? (
                        <td>
                          {selectable ? (
                            <label className="cl-row-select inline-flex min-h-11 min-w-11 cursor-pointer items-center justify-center">
                              <span className="cl-row-select-text" aria-hidden="true">{th ? "เลือก" : "Select"}</span>
                              <input
                                type="checkbox"
                                className="size-5 cursor-pointer"
                                style={{ accentColor: "var(--ring)" }}
                                aria-label={`${th ? "เลือกแถว" : "Select row"} ${idx + 1}${typeof firstCell === "string" ? ` ${firstCell}` : ""}`}
                                checked={selection.ids.has(id)}
                                onChange={(event) => {
                                  const ids = new Set(selection.ids);
                                  if (event.currentTarget.checked) ids.add(id);
                                  else ids.delete(id);
                                  setSelection({ ...selection, ids });
                                }}
                              />
                            </label>
                          ) : null}
                        </td>
                      ) : null}
                      {columns.map((c) => (
                        <td
                          key={c.key}
                          data-label={columnLabel(c.label, locale)}
                          className={inventory && c.key === "sku" ? "font-mono" : c.satangFormattedKey ? "tabular-nums" : undefined}
                        >
                          {hr && c.key === "employee_code" ? <ChevronRight size={16} aria-hidden className="mr-1 hidden sm:inline" /> : null}
                          {cell(c, row)}
                        </td>
                      ))}
                      {canArchive && archive ? (
                        <td>
                          <MoreMenu testId="row-more" label={`${th ? "เพิ่มเติม" : "More"}: ${archive.label(row)}`}>
                            <MenuItem testId="row-archive" onSelect={() => setPending(row)}>
                              {th ? "เก็บเข้าคลัง" : "Archive"}
                            </MenuItem>
                          </MoreMenu>
                        </td>
                      ) : null}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </>
      ) : clinicReference || noMatch ? (
        <div className="cl-card mt-3" data-testid="empty-state" role={noMatch ? undefined : "status"}>
          {noMatch || (th ? "ไม่มีเวชระเบียนในรายการที่โหลดแล้ว" : "No charts in the loaded list.")}
        </div>
      ) : emptyMessage ? (
        <div className="cl-card mt-3" data-testid="empty-state" role="status">{emptyMessage(showArchived)}</div>
      ) : archivedProducts ? (
        <div className="cl-card mt-3" data-testid="empty-state" role="status">
          {th ? "ยังไม่มีสินค้าที่เก็บเข้าคลัง" : "No archived products."}
        </div>
      ) : routeKey === "expenses" && showArchived && query.isSuccess ? (
        <div className="cl-card mt-3" data-testid="empty-state" role="status">
          {th
            ? "ยังไม่มีค่าใช้จ่ายที่เก็บเข้าคลัง กด “รายการที่เก็บเข้าคลัง” อีกครั้งเพื่อกลับไปยังรายการหลัก"
            : "No archived expenses. Select “Archived” again to return to the main list."}
        </div>
      ) : hasRpcData ? (
        // Raw server output is a diagnostic for administrators only, closed until asked for.
        (Array.isArray(rpcData) && rpcData.length === 0) || !admin ? (
          <div data-testid="empty-state">
            <EmptyActionCard
              title={t("noRecordsYet")}
              actionLabel={showArchived ? undefined : emptyActionLabel}
              onAction={showArchived ? undefined : onEmptyAction}
            />
          </div>
        ) : routeKey === "settings" ? (
          <SettingsDiagnostics data={rpcData} />
        ) : (
          <details className="cl-card cl-diagnostics" style={{ marginTop: 12 }} data-testid="raw-diagnostics">
            <summary>{locale === "th" ? "ข้อมูลวินิจฉัยระบบ (ผู้ดูแลระบบ)" : "System diagnostics (administrators)"}</summary>
            <pre className="tabular-nums" style={{ margin: 0, whiteSpace: "pre-wrap", fontSize: 14 }}>
              {JSON.stringify(rpcData, null, 2)}
            </pre>
          </details>
        )
      ) : (
        <div data-testid="empty-state">
          <EmptyActionCard
            title={t("noRecordsYet")}
            actionLabel={showArchived ? undefined : emptyActionLabel}
            onAction={showArchived ? undefined : onEmptyAction}
          />
        </div>
      )}
      {record.view}
      {currentChart ? <RecordView fields={fieldsOf(currentChart)} heading={recordHeading} onClose={() => setChart(null)} /> : null}
      {selection && reviewIndex !== null && reviewed ? (
        <SelectedRecord
          recordId={reviewed.id}
          fields={fieldsOf(reviewed.row)}
          index={reviewIndex}
          count={selectedRows.length}
          th={th}
          step={(index) => setSelection({ ...selection, index })}
          onClose={() => {
            setSelection({ ...selection, index: null });
            reviewButton.current?.focus();
          }}
        />
      ) : null}
    </section>
  );
}
