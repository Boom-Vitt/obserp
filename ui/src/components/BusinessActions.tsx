import { createContext, createRef, Fragment, useContext, useRef, useState, useSyncExternalStore, type FormEvent, type ReactNode } from "react";
import { onlineManager, useMutation, useMutationState, useQuery, useQueryClient, type MutationState } from "@tanstack/react-query";
import { parseNonNegativeSatangInput, fetchJSON, HttpError, readErrorKey, writeErrorKey } from "../lib/api";
import { formatBaht } from "../lib/erpSuiteApi";
import { useI18n } from "../lib/i18n";
import { valueLabel } from "../lib/labels";
import { parseSalesBahtInput } from "../lib/money";
import { useToast } from "./ToastProvider";
import { useAuthSession, useAccess, type SessionInfo } from "./AuthGate";

// The new record's number; a database id (or a draft number built from one) means nothing to the person reading it.
export const readableRef = (ref: string) => (/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-/i.test(ref) ? "" : ref);

type SaleSource = "quote" | "deal";
type ConversionTarget = "invoice" | "longstay";
type DocumentKind = SaleSource | ConversionTarget;
type SaleRef = { kind: DocumentKind; id: string; number: string; status: string };
type SaleDocument = Omit<SaleRef, "kind"> & {
  kind: DocumentKind | "handoff";
  invoice?: SaleRef | "absent" | "remaining" | null;
  longstay?: SaleRef | "absent" | null;
  source?: SaleRef | null;
  related_invoices?: SaleRef[] | null;
};
const paths = { deal: "/deals", quote: "/quotes", invoice: "/finance", longstay: "/hospital" };
const modules = { deal: "deals", quote: "quotes", invoice: "finance", longstay: "longstay" };
const titles = (th: boolean) => ({
  deal: th ? "ดีล" : "Deal", quote: th ? "ใบเสนอราคา" : "Quote",
  invoice: th ? "ใบแจ้งหนี้" : "Invoice", longstay: th ? "สัญญาดูแลระยะยาว" : "Long-stay contract",
});

// Only coalesce observers mounted together on this page. The QueryClient still
// owns each result, cancellation, retry and invalidation separately.
type ReadGroup = { ids: Map<string, AbortSignal>; response: Promise<Map<string, SaleDocument>> };
const SaleReads = createContext<Map<string, ReadGroup> | null>(null);

export function SaleDocumentReads({ children }: { children: ReactNode }) {
  const [groups] = useState(() => new Map<string, ReadGroup>());
  return <SaleReads.Provider value={groups}>{children}</SaleReads.Provider>;
}

async function fetchDocuments(kind: SaleDocument["kind"], ids: string[], signal?: AbortSignal) {
  const params = new URLSearchParams({ kind });
  for (const id of ids) params.append("id", id);
  const url = "/api/v2/erp/conversions?" + params;
  const init = { signal, cache: "no-store" as const };
  const rows = ids.length === 1 ? [await fetchJSON<SaleDocument>(url, init)]
    : (await fetchJSON<{ items: SaleDocument[] }>(url, init)).items;
  const docs = new Map<string, SaleDocument>();
  for (const doc of rows) {
    if (doc?.kind !== kind || !ids.includes(doc.id) || docs.has(doc.id) || !doc.status) throw new Error("Invalid sale document");
    docs.set(doc.id, doc);
  }
  return docs;
}

function queueRead(groups: Map<string, ReadGroup>, key: string, kind: SaleDocument["kind"], id: string, signal: AbortSignal) {
  let group = groups.get(key);
  if (!group) {
    const ids = new Map<string, AbortSignal>();
    const response = Promise.resolve().then(() => {
      if (groups.get(key)?.ids === ids) groups.delete(key);
      const live = [...ids].filter(([, s]) => !s.aborted).map(([id]) => id);
      if (!live.length) return new Map<string, SaleDocument>();
      return fetchDocuments(kind, live, live.length === 1 ? ids.get(live[0]) : undefined);
    });
    group = { ids, response };
    groups.set(key, group);
  }
  group.ids.set(id, signal);
  if (group.ids.size === 50) groups.delete(key);
  return group.response;
}

function saleScope(session: SessionInfo | null) {
  return [session?.org_id, session?.user_id, session?.session_id, session?.operating_site,
    session?.role, session?.roles, session?.permissions, session?.allowed_sites, session?.allowed_departments];
}

function useSaleDocument(kind: SaleDocument["kind"], id: string) {
  const { ready, session } = useAuthSession();
  const groups = useContext(SaleReads);
  const scope = saleScope(session);
  const queryKey = ["sale-document", scope, kind, id];
  async function read(signal: AbortSignal, batch: boolean) {
    const docs = batch && groups ? await queueRead(groups, JSON.stringify([scope, kind]), kind, id, signal)
      : await fetchDocuments(kind, [id], signal);
    signal.throwIfAborted();
    const doc = docs.get(id);
    if (!doc) throw new HttpError(404, "Document unavailable");
    return doc;
  }
  const options = {
    queryKey, retry: false, networkMode: "always" as const, staleTime: 0, gcTime: 0,
    queryFn: ({ signal }: { signal: AbortSignal }) => read(signal, false),
  };
  // Revalidate after leaving the page, but share a still-mounted row with its dialog.
  const query = useQuery({ ...options, queryFn: ({ signal }) => read(signal, true),
    enabled: ready && !!id, refetchOnWindowFocus: false,
    refetchOnMount: q => q.getObserversCount() <= 1 });
  return { query, options, scope };
}

function SaleLink({ doc }: { doc: SaleRef }) {
  const access = useAccess();
  const { locale } = useI18n();
  const th = locale === "th";
  const path = paths[doc.kind];
  if (!path || !access.can(modules[doc.kind]) || !access.canPath(path)) return null;
  const number = readableRef(doc.number || "");
  const href = path + (doc.kind === "longstay" ? "?tab=longstay&sale=" : "?sale=") + encodeURIComponent(doc.id);
  return <a className="cl-btn whitespace-normal text-left [overflow-wrap:anywhere]" href={href}>
    {titles(th)[doc.kind]} · {number || (th ? "ยังไม่มีเลขเอกสาร" : "Number pending")} · {valueLabel(doc.status, locale)}
  </a>;
}

function ReadFailure({ retry, error }: { retry: () => void; error?: Error }) {
  const { locale, t } = useI18n();
  const restricted = error instanceof HttpError && (error.status === 403 || error.status === 404);
  return <span role="alert">
    {locale === "th" ? "ยังยืนยันสถานะเอกสารไม่ได้" : "Document status unavailable"}{" "}
    {!restricted && <button type="button" className="cl-btn" onClick={retry}>{t("retry")}</button>}
  </span>;
}

// A sale link resolves by id, even if the corresponding list is filtered or paged.
export function SaleDetail({ kind, id }: { kind: DocumentKind; id?: string }) {
  const access = useAccess();
  const selected = id ?? (typeof window !== "undefined" && new URLSearchParams(window.location?.search).get("sale"));
  if (!selected || !access.can(modules[kind]) || !access.canPath(paths[kind])) return null;
  return <SaleRecord kind={kind} id={selected} sourceOnly={id !== undefined} />;
}

function SaleRecord({ kind, id, sourceOnly }: { kind: DocumentKind; id: string; sourceOnly: boolean }) {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const access = useAccess();
  const { query } = useSaleDocument(kind, id);
  if (query.isError) return <ReadFailure error={query.error} retry={() => void query.refetch()} />;
  if (!query.data || query.isFetching) return <span role="status">{t("loadingWorkspace")}</span>;
  const doc = query.data;
  const source = doc.source && (doc.source.kind === "quote" || doc.source.kind === "deal") &&
    access.can(modules[doc.source.kind]) && access.canPath(paths[doc.source.kind]) && <SaleLink doc={doc.source} />;
  if (sourceOnly) return source;
  return <div className="cl-card cl-row [overflow-wrap:anywhere]">
    <strong>{titles(th)[kind]} · {readableRef(doc.number || "") || (th ? "ยังไม่มีเลขเอกสาร" : "Number pending")}</strong>
    <span>{valueLabel(doc.status, locale)}</span>
    {kind === "longstay" && source && /^LS-(deal|quote)-/.test(doc.number) && !readableRef(doc.number) &&
      <details><summary>{th ? "รหัสอ้างอิงสัญญา" : "Contract reference"}</summary>{doc.number}</details>}
    {kind === "deal" || kind === "quote"
      ? <ConversionActions source={kind} row={{ id, status: doc.status, stage: doc.status }} />
      : source}
  </div>;
}

export function ConversionActions({ source, row }: { source: SaleSource; row: Record<string, unknown> }) {
  const status = String(source === "deal" ? row.stage : row.status).toLowerCase();
  const access = useAccess();
  if (!row.id || !access.canAny(["finance", "longstay"]) ||
      !(source === "deal" ? status === "won" : status === "accepted" || status === "converted")) return null;
  return <SaleConversionButtons source={source} sourceId={String(row.id)} />;
}

function canIssue(doc: SaleDocument, target: ConversionTarget) {
  if (target === "invoice" && doc.invoice === "remaining") {
    return doc.kind === "quote" && doc.status === "converted" && !!doc.related_invoices?.length &&
      doc.related_invoices.every(item => item.kind === "invoice" && item.id &&
        ["draft", "sent", "partially_paid", "paid", "overdue"].includes(item.status));
  }
  if (doc[target] !== "absent" || (target === "invoice" && doc.related_invoices?.length)) return false;
  if (doc.kind === "deal") return doc.status === "won";
  if (doc.kind === "handoff") return target === "invoice" && doc.status === "accepted";
  return doc.kind === "quote" && (doc.status === "accepted" || (target === "longstay" && doc.status === "converted"));
}

type ConversionResult = { record_ref: string };
type ConversionState = MutationState<ConversionResult, Error, ConversionTarget>;

function SaleConversionButtons({ source, sourceId, invoiceOnly = false }: {
  source: SaleSource; sourceId: string; invoiceOnly?: boolean;
}) {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const access = useAccess();
  const cache = useQueryClient();
  const { pushToast } = useToast();
  const { query, options, scope } = useSaleDocument(invoiceOnly ? "handoff" : source, sourceId);
  const mutationKey = ["sale-conversion", scope, source, sourceId];
  const filters = { mutationKey, exact: true };
  const attempts = useMutationState<ConversionState>({ filters });
  const pending = attempts.some((attempt) => attempt.status === "pending");
  const { mutate } = useMutation({
    mutationKey, retry: false, networkMode: "always",
    mutationFn: async (target: ConversionTarget) => {
      // A different client may have committed since this page loaded.
      const live = await cache.fetchQuery(options);
      const current = live[target];
      if (!canIssue(live, target) || current !== query.data?.[target]) {
        if (current && typeof current === "object" && current.kind === target && current.id) return { record_ref: current.id };
        throw new Error(th ? "ยังยืนยันสถานะเอกสารไม่ได้" : "Document status unavailable");
      }
      return fetchJSON<ConversionResult>("/api/v2/erp/conversions", {
        method: "POST", body: JSON.stringify({ source_type: source, source_id: sourceId, target }),
      });
    },
    onSuccess: () => {
      if (invoiceOnly) pushToast(th ? "สร้างใบแจ้งหนี้แล้ว" : "Invoice created", "success");
    },
    onSettled: async (_, _error, target) => {
      // A lost response may follow a commit. Resolve from storage before offering another action.
      void cache.invalidateQueries({ queryKey: target === "invoice" ? ["finance"] : ["hospital", "overview"] });
      void cache.invalidateQueries({ queryKey: ["module", source === "quote" ? "/api/v2/finance/quotes" : "/api/v2/commercial/deals"] });
      await cache.invalidateQueries({ queryKey: ["sale-document", scope], predicate: q => q.queryKey[3] === sourceId &&
        (q.queryKey[2] === source || (source === "quote" && q.queryKey[2] === "handoff")) });
    },
  });
  function submit(target: ConversionTarget) {
    // A table row and its dialog can both submit before React has rendered pending.
    const current = cache.getMutationCache().findAll(filters);
    const read = cache.getQueryState<SaleDocument>(options.queryKey);
    if (read?.status !== "success" || read.fetchStatus !== "idle" || !read.data || !canIssue(read.data, target) ||
        current.some(({ state }) => state.status === "pending" || (state.variables === target && state.status === "success"))) return;
    mutate(target);
  }

  const retry = () => void query.refetch();
  if (query.isError) return <ReadFailure error={query.error} retry={retry} />;
  if (!query.data || (query.isFetching && !pending)) return <span role="status">{t("loadingWorkspace")}</span>;
  const doc = query.data;
  const actions = [
    { target: "invoice", label: doc.invoice === "remaining"
      ? (th ? "สร้างใบแจ้งหนี้ส่วนที่เหลือ" : "Invoice remaining items") : (th ? "สร้างใบแจ้งหนี้" : "Create invoice") },
    { target: "longstay", label: th ? ["สร้าง", "สัญญา", "ดูแล", "ระยะยาว"] : "Create long-stay contract" },
  ] as const;
  return <div className="cl-row min-w-0 max-w-full">
    {!invoiceOnly && doc.related_invoices?.length && access.canPath("/finance") ? <div className="cl-row">
      <span>{th ? "ใบแจ้งหนี้ที่เกี่ยวข้อง" : "Related invoices"}</span>
      {doc.related_invoices.map(item => item.kind === "invoice" && <SaleLink key={item.id} doc={item} />)}
    </div> : null}
    {actions.map(({ target, label }) => {
      if ((invoiceOnly && target !== "invoice") || !access.can(modules[target])) return null;
      const result = doc[target];
      const attempt = attempts.filter(({ variables }) => variables === target).at(-1);
      if (result && typeof result === "object" && result.kind === target && result.id) return <SaleLink key={target} doc={result} />;
      if (!access.can(modules[target], "create")) return null;
      if (!canIssue(doc, target) || attempt?.status === "success") {
        if (target === "invoice" && doc.related_invoices?.length) {
          return <span key={target}>{th ? "ไม่สามารถสร้างใบแจ้งหนี้เพิ่มได้" : "Further invoicing unavailable"}</span>;
        }
        return <span key={target}>{titles(th)[target]} · <ReadFailure retry={retry} /></span>;
      }
      const creating = attempt?.status === "pending";
      return <Fragment key={target}>
        <button type="button" className="cl-btn max-w-full whitespace-normal text-left" disabled={pending}
          aria-label={!creating && typeof label !== "string" ? label.join("") : undefined} onClick={() => submit(target)}>
          {creating ? (th ? "กำลังสร้าง…" : "Creating…") : typeof label === "string" ? label : (
            <span lang="th">
              {label.map((word, i) => <Fragment key={word}>
                {i > 0 && <wbr />}<span className="inline-block whitespace-nowrap">{word}</span>
              </Fragment>)}
            </span>
          )}
        </button>
        {attempt?.error && <span role="alert">{attempt.error.message}</span>}
      </Fragment>;
    })}
  </div>;
}

interface AcceptedQuotePage {
  items: { id: string; number: string; site_code: string; total_satang: number }[];
  has_more: boolean;
}

const acceptedQuotePageSize = 50;

export function AcceptedQuoteHandoff() {
  const { ready, session } = useAuthSession();
  const { locale, t } = useI18n();
  const th = locale === "th";
  const [offset, setOffset] = useState(0);
  // Matches backend acceptedARQuotes: requires ar_claims_acct role + finance:create.
  const canReceive = Boolean(
    ready &&
    session?.roles?.includes("ar_claims_acct") &&
    session.permissions?.includes("finance:create"),
  );
  const queue = useQuery({
    queryKey: ["finance", "accepted-quotes", saleScope(session), offset],
    queryFn: ({ signal }) => fetchJSON<AcceptedQuotePage>(`/api/v2/erp/conversions/accepted-quotes?offset=${offset}`, { signal, cache: "no-store" }),
    enabled: canReceive, refetchOnWindowFocus: false, gcTime: 0,
  });
  if (!canReceive) return null;

  return (
    <section className="cl-card space-y-2" aria-labelledby="accepted-quotes-heading">
      <h2 id="accepted-quotes-heading">{th ? "ใบเสนอราคาที่อนุมัติแล้วสำหรับออกใบแจ้งหนี้" : "Approved quotes for invoicing"}</h2>
      {queue.isPending && <p role="status">{t("loadingWorkspace")}</p>}
      {queue.isError && <div className="cl-row" role="alert">
        <span>{queue.error.message}</span>
        <button type="button" className="cl-btn" onClick={() => void queue.refetch()}>{t("retry")}</button>
      </div>}
      {queue.isSuccess && (queue.data.items.length === 0
        ? <p>{th ? "ไม่มีใบเสนอราคาที่รอออกใบแจ้งหนี้ในหน้านี้" : "No quotes awaiting invoicing on this page."}</p>
        : <SaleDocumentReads><ul className="space-y-2">
          {queue.data.items.map((quote) => <li key={quote.id} className="cl-row">
            <strong>{quote.number}</strong><span>{quote.site_code}</span>
            <span className="tabular-nums">{formatBaht(quote.total_satang)}</span>
            <SaleConversionButtons source="quote" sourceId={quote.id} invoiceOnly />
          </li>)}
        </ul></SaleDocumentReads>
      )}
      {(offset > 0 || (queue.isSuccess && queue.data.has_more)) && <div className="cl-row">
        <button type="button" className="cl-btn" disabled={offset === 0} onClick={() => setOffset(offset - acceptedQuotePageSize)}>
          {th ? "ก่อนหน้า" : "Previous"}
        </button>
        <button type="button" className="cl-btn" disabled={!queue.isSuccess || !queue.data.has_more} onClick={() => setOffset(offset + acceptedQuotePageSize)}>
          {th ? "ถัดไป" : "Next"}
        </button>
      </div>}
    </section>
  );
}

interface Requisition {
  id: string;
  status: string;
  can_approve?: boolean;
  total_satang?: number | null;
  site_code?: string;
  department_code?: string;
  sku?: string;
  qty?: number;
  unit_price_satang?: number;
  fiscal_year?: number;
  po_no?: string;
  source?: "sql";
  title?: string;
}

const requisitionsPath = "/api/v2/erp/procurement/requisitions";

function requisitionStatus(status: string, locale: "th" | "en") {
  if (status === "PENDING") return locale === "th" ? "รออนุมัติ" : "Pending approval";
  if (status === "ORDERED" && locale === "th") return "สั่งซื้อแล้ว";
  return valueLabel(status, locale);
}

function refusedField(error: unknown) {
  if (!(error instanceof HttpError)) return;
  if (error.status === 404 && error.code === "unknown_item") return "sku";
  // Only on creation does workflow_state identify an existing request number.
  if (error.status === 409 && error.code === "workflow_state") return "id";
}

function RequisitionForm({ paused }: { paused: boolean }) {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const cache = useQueryClient();
  const access = useAccess();
  const { session } = useAuthSession();
  const chooseScope = access.full || Boolean(session?.allowed_sites?.length || session?.allowed_departments?.length);
  const [draft, setDraft] = useState({
    id: "", site_code: session?.operating_site ?? "", department_code: "", sku: "", qty: "", unit_price_baht: "",
  });
  const [showErrors, setShowErrors] = useState(false);
  const inputs = useRef<Record<string, HTMLInputElement | null>>({});
  // A new ref per render invalidates callbacks from a previous draft or scope.
  const currentForm = createRef<HTMLFormElement>();
  const submitting = useRef(false);
  const qty = parseNonNegativeSatangInput(draft.qty);
  const price = parseSalesBahtInput(draft.unit_price_baht);
  const create = useMutation({
    networkMode: "always", retry: false,
    mutationFn: () => fetchJSON<Requisition>(requisitionsPath, { method: "POST", body: JSON.stringify({
      id: draft.id, ...(chooseScope && { site_code: draft.site_code, department_code: draft.department_code }),
      sku: draft.sku, qty, unit_price_satang: price,
    }) }),
    onSuccess: () => cache.invalidateQueries({ queryKey: [requisitionsPath] }),
    onSettled: () => { submitting.current = false; },
  });

  // Match erpmodules.checkRef and the shorter purchase request number limit.
  function referenceError(value: string, limit = 40) {
    if (!value.trim()) return th ? "กรุณากรอกข้อมูลช่องนี้" : "This field is required.";
    if (value.length > limit) return th ? `ใส่ได้ไม่เกิน ${limit} ตัวอักษร` : `Use at most ${limit} characters.`;
    if (!/^[A-Za-z0-9][A-Za-z0-9._/-]*$/.test(value)) {
      return th ? "ขึ้นต้นด้วย A–Z, a–z หรือ 0–9 แล้วใช้ตัวอักษรหรือตัวเลขเหล่านี้และ . _ / - เท่านั้น"
        : "Start with A–Z, a–z or 0–9. Use only these characters and . _ / - without spaces.";
    }
  }
  const errors = {
    id: referenceError(draft.id, 37),
    site_code: chooseScope && referenceError(draft.site_code),
    department_code: chooseScope && referenceError(draft.department_code),
    sku: referenceError(draft.sku),
    qty: !qty && (th ? "กรอกจำนวนเต็มตั้งแต่ 1 ขึ้นไป" : "Enter a positive whole quantity, starting at 1."),
    unit_price_baht: !price
      ? (th ? "กรอกราคามากกว่า 0 บาท ทศนิยมไม่เกิน 2 ตำแหน่ง เช่น 1,250.50" : "Enter a positive baht price with up to 2 decimals, e.g. 1,250.50.")
      : !!qty && !Number.isSafeInteger(qty * price) && (th ? "ยอดรวมสูงเกินไป กรุณาลดจำนวนหรือราคา" : "Total is too large. Reduce the quantity or price."),
  };
  const refusal = create.error instanceof HttpError ? create.error : undefined;
  const refused = refusedField(refusal);
  const blocked = paused || create.isPending || create.isSuccess || refused === "id";
  const first = Object.entries(errors).find(([, error]) => error)?.[0];
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!currentForm.current || submitting.current || blocked || !onlineManager.isOnline()) return;
    setShowErrors(!!first);
    if (first) return inputs.current[first]?.focus();
    submitting.current = true;
    create.mutate(undefined, { onError: error => {
      const name = refusedField(error);
      if (name) inputs.current[name]?.focus();
    } });
  };
  const field = (name: keyof typeof draft, label: string, placeholder: string, hint: string, list?: string) => {
    const id = "pr-" + name;
    const error = refused !== name ? showErrors && errors[name] : name === "id"
      ? (th ? "เลขที่คำขอนี้ถูกใช้แล้ว โปรดตรวจสอบคำขอเดิมก่อนสร้างรายการใหม่" : "Request number already in use. Check the existing request before creating another.")
      : (th ? "ไม่พบรหัสสินค้าในคลังของสาขานี้" : "SKU not found in this site’s stock catalog.");
    return <div className="grid min-w-0 content-start gap-1">
      <label className="text-base font-semibold" htmlFor={id}>{label}</label>
      <input id={id} className="cl-input w-full min-w-0!" name={name} placeholder={placeholder} required list={list}
        ref={input => { inputs.current[name] = input; }}
        inputMode={name === "qty" ? "numeric" : name === "unit_price_baht" ? "decimal" : undefined}
        aria-invalid={error ? true : undefined} aria-describedby={error ? `${id}-hint ${id}-error` : `${id}-hint`}
        value={draft[name]} readOnly={create.isPending} onChange={e => {
          if (submitting.current || create.isPending) return;
          if (create.isSuccess || (create.isError && (name === "id" || refused !== "id"))) create.reset();
          const value = e.target.value;
          setDraft(previous => ({ ...previous, [name]: value }));
        }} />
      <span id={`${id}-hint`} className="text-sm">{hint}</span>
      {error && <span id={`${id}-error`} role={refused === name ? "alert" : undefined} className="font-semibold">{error}</span>}
    </div>;
  };
  return <details className="group">
    <summary className="min-h-11 flex flex-wrap items-center justify-between gap-2 cursor-pointer font-semibold">
      {th ? "สร้างคำขอจัดซื้อ" : "New purchase requisition"}
      <span className="cl-btn">
        <span className="group-open:hidden">{th ? "เปิดแบบฟอร์ม" : "Open form"}</span>
        <span className="hidden group-open:inline">{th ? "ปิดแบบฟอร์ม" : "Close form"}</span>
      </span>
    </summary>
    <form ref={currentForm} noValidate className="grid gap-4 pt-3 sm:grid-cols-2 lg:grid-cols-3" onSubmit={submit}>
      {field("id", th ? "เลขที่คำขอ" : "Request number", th ? "เลขที่คำขอ เช่น PR-2026-001" : "Request number, e.g. PR-2026-001",
        th ? "ใช้เลขที่ใหม่ ไม่เกิน 37 ตัวอักษร" : "Use a new request number, up to 37 characters.")}
      {chooseScope ? <>
        {field("site_code", th ? "รหัสสาขา" : "Site code", th ? "รหัสสาขา" : "Site code",
          th ? "เลือกหรือกรอกรหัสสาขาที่มีสิทธิ์เบิก" : "Select or enter an allowed site code.", "pr-sites")}
        <datalist id="pr-sites">{session?.allowed_sites?.map(s => <option key={s}>{s}</option>)}</datalist>
        {field("department_code", th ? "รหัสแผนก" : "Department code", th ? "รหัสแผนก" : "Department code",
          th ? "เลือกหรือกรอกรหัสแผนกที่ขอเบิก" : "Select or enter the requesting department code.", "pr-departments")}
        <datalist id="pr-departments">{session?.allowed_departments?.map(d => <option key={d}>{d}</option>)}</datalist>
      </> : <p className="col-span-full">{th ? "ระบบตรวจสอบสาขาและแผนกจากข้อมูลบัญชีเมื่อส่งคำขอ"
        : "The system checks your assigned site and department on submission."}</p>}
      {field("sku", th ? "รหัสสินค้า (SKU)" : "Product code (SKU)", th ? "รหัสสินค้า (SKU)" : "SKU",
        th ? "ใช้รหัสสินค้าในคลังจากรายการสินค้าของสาขา" : "Use a stock item code from the site’s catalog.")}
      {field("qty", th ? "จำนวน (หน่วย)" : "Quantity (units)", th ? "จำนวน (ชิ้น)" : "Quantity",
        th ? "จำนวนเต็มตั้งแต่ 1 ขึ้นไป" : "Whole units, 1 or more.")}
      {field("unit_price_baht", th ? "ราคาต่อหน่วย (บาท)" : "Unit price (baht)", th ? "ราคาต่อหน่วย (บาท)" : "Unit price (baht)",
        th ? "มากกว่า 0 บาท เช่น 1,250.50" : "Above zero, e.g. 1,250.50.")}
      <div className="cl-row col-span-full">
        <button type="submit" className="cl-btn cl-btn-primary" disabled={blocked}>{th ? "ส่งคำขอ" : "Submit requisition"}</button>
        {showErrors && first && <p role="alert">{th ? "โปรดตรวจสอบช่องที่มีข้อความแจ้งข้อผิดพลาด" : "Check the fields with error messages."}</p>}
        {create.isError && !refused && <p role="alert">{refusal?.code === "missing_placement"
          ? (th ? "กรุณาตรวจสอบสาขาและแผนกที่กำหนดให้บัญชีนี้" : "Check the site and department assigned to your account.")
          : refusal?.code === "budget_exceeded" ? (th ? "งบประมาณคงเหลือไม่เพียงพอ โปรดตรวจสอบยอดรวมและงบประมาณ" : "Insufficient available budget. Check the total and available funds.")
          : refusal?.status === 409 ? (th ? "ข้อมูลขัดแย้งกัน โปรดตรวจสอบรายการล่าสุดก่อนส่งอีกครั้ง" : "Submission conflict. Check the latest requests before resubmitting.")
          : !refusal || refusal.status >= 500 ? (th ? "ยังยืนยันผลการส่งไม่ได้ โปรดตรวจสอบรายการก่อนส่งอีกครั้ง" : "Could not confirm submission. Check existing requests before resubmitting.")
          : t(writeErrorKey(create.error))}</p>}
        {create.data && <p role="status">{readableRef(create.data.id) || (th ? "ส่งคำขอแล้ว" : "Request submitted")} · {requisitionStatus(create.data.status, locale)}</p>}
      </div>
    </form>
  </details>;
}

function requisitionAmount(value?: number | null) {
  return typeof value === "number" && Number.isSafeInteger(value) ? formatBaht(value) : "—";
}

function approvalFailure(error: unknown, th: boolean) {
  if (!(error instanceof HttpError) || error.status >= 500) return th
    ? "ยังยืนยันผลการอนุมัติไม่ได้ โปรดตรวจสอบสถานะล่าสุดก่อนดำเนินการอีกครั้ง"
    : "Could not confirm approval. Check the latest status before taking further action.";
  if (error.status === 403) return th
    ? "บัญชีนี้อนุมัติคำขอนี้ไม่ได้ โปรดตรวจสอบสิทธิ์และเงื่อนไขการอนุมัติ"
    : "This account cannot approve this request. Check permissions and approval requirements.";
  if (error.status === 404 && error.code === "request_not_found") return th
    ? "ไม่พบคำขอ โปรดตรวจสอบรายการล่าสุด" : "Request not found. Check the latest list.";
  if (error.status === 409 && error.code === "workflow_state") return th
    ? "สถานะคำขอเปลี่ยนไป โปรดตรวจสอบสถานะล่าสุด" : "The request status has changed. Check the latest status.";
  if (error.status === 409) return th
    ? "ข้อมูลขัดแย้งกัน โปรดตรวจสอบสถานะล่าสุด" : "Approval conflict. Check the latest status.";
  return th ? "อนุมัติไม่สำเร็จ โปรดตรวจสอบคำขอและสถานะล่าสุด" : "Approval failed. Check the request and its latest status.";
}

export function ProcurementApprovals() {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const cache = useQueryClient();
  const access = useAccess();
  const { ready, session } = useAuthSession();
  const canView = ready && session?.authenticated === true && access.canPath("/requisitions");
  const canApprove = access.canAny(["requisitions", "finance", "purchases"], "approve");
  const online = useSyncExternalStore(onlineManager.subscribe, () => onlineManager.isOnline(), () => true);
  const approving = useRef(false);
  const [approved, setApproved] = useState(() => new Set<string>());
  const currentList = createRef<HTMLUListElement>();
  const queue = useQuery({ queryKey: [requisitionsPath], enabled: canView,
    queryFn: () => fetchJSON<{ requisitions: Requisition[] }>(requisitionsPath) });
  const approval = useMutation({
    networkMode: "always", retry: false,
    mutationFn: (id: string) => fetchJSON<Requisition>(requisitionsPath + "/approve", { method: "POST", body: JSON.stringify({ id }) }),
    onSuccess: (result, id) => {
      if (result.id === id && result.status === "APPROVED") setApproved(previous => new Set(previous).add(id));
    },
    onSettled: async () => {
      await cache.invalidateQueries({ queryKey: [requisitionsPath] });
      approving.current = false;
    },
  });
  if (!canView) return null;
  const rows = queue.data?.requisitions;
  const paused = !online || queue.fetchStatus === "paused";
  const busy = paused || queue.isPending || queue.isFetching;
  const failed = queue.isError || !Array.isArray(rows) || rows.some(r => !r || typeof r.id !== "string");
  const heading = th ? "อนุมัติคำขอจัดซื้อ" : "Purchase requisition approvals";
  return <section className="cl-card space-y-3 wrap-anywhere">
    <h2>{heading}</h2>
    {access.can("requisitions", "create") && <RequisitionForm paused={paused} />}
    {paused ? <p role="status">{th ? "ออฟไลน์ พักการโหลดคำขอไว้จนกว่าจะเชื่อมต่ออีกครั้ง" : "Offline. Requisitions are paused until you reconnect."}</p>
      : busy ? <p role="status">{t("loadingWorkspace")}</p>
      : failed ? <div className="cl-row" role="alert">
        <span>{t(readErrorKey(queue.error))}</span>
        <button type="button" className="cl-btn" onClick={() => void queue.refetch()}>{t("retry")}</button>
      </div>
      : !rows.length && <p>{t("noRecordsYet")}</p>}
    {/* Keep only empty native disclosures during refresh. Changed rows and permissions start closed. */}
    {!failed && rows.length > 0 && <ul ref={currentList} hidden={busy} aria-label={heading} className="space-y-2">
        {rows.map((r, index) => {
          // SQL rows carry a title in department_code, a budget line or fallback in site_code and no item detail.
          const sql = r.source === "sql";
          const ref = readableRef(r.id).trim();
          const number = ref || (th ? `รายการที่ ${index + 1}` : `Row ${index + 1}`);
          // A lagging read must not re-enable an approval already confirmed by the write.
          const confirmed = !sql && r.status === "PENDING" && approved.has(r.id);
          const eligible = !sql && canApprove && r.status === "PENDING" && r.can_approve === true && !!r.id.trim() && !confirmed;
          return <li key={JSON.stringify([canApprove, r])} className="rounded-lg border border-[var(--border)] px-3 py-2">
            <details className="group">
              {!busy && <>
              <summary className="grid min-h-11 cursor-pointer items-center gap-2 sm:grid-cols-2 lg:grid-cols-5">
                <span>{ref && (th ? "เลขที่คำขอ" : "Request number")} <strong>{number}</strong></span>
                <span>{sql ? (th ? "เรื่อง" : "Title") : "SKU"} <strong>{(sql ? r.title : r.sku) || "—"}</strong></span>
                <span className="tabular-nums">{sql ? (th ? "ยอดประมาณการ" : "Estimated total") : (th ? "ยอดรวม" : "Total")} <strong>{requisitionAmount(r.total_satang)}</strong></span>
                <span>{confirmed ? (th ? "ได้รับผลอนุมัติแล้ว" : "Approval confirmed") : requisitionStatus(r.status, locale)}{eligible && !approval.isPending &&
                  <strong className="block">{th ? "อนุมัติได้" : "Approval available"}</strong>}</span>
                <span className="font-semibold underline">
                  <span className="group-open:hidden">{th ? "ดูรายละเอียด" : "Review"}</span>
                  <span className="hidden group-open:inline">{th ? "ซ่อนรายละเอียด" : "Hide details"}</span>
                </span>
              </summary>
              <div className="cl-row py-3">
                {sql && r.total_satang === 0 && <span>{th ? "ยอดศูนย์อาจเกิดจากข้อมูลต้นทุนไม่ครบ" : "A zero estimate may reflect missing costs."}</span>}
                {sql && r.site_code && r.site_code !== "00000" && <span>{th ? "รายการงบประมาณ" : "Budget line"} · {r.site_code}</span>}
                {!sql && <>
                  <span>{th ? "สาขา" : "Site"} · {r.site_code || "—"}</span>
                  <span>{th ? "แผนก" : "Department"} · {r.department_code || "—"}</span>
                  <span>{th ? "จำนวน" : "Quantity"} · {Number.isSafeInteger(r.qty) ? r.qty : "—"}</span>
                  <span>{th ? "ราคาต่อหน่วย" : "Unit price"} · {requisitionAmount(r.unit_price_satang)}</span>
                  {r.po_no && <span>{th ? "ใบสั่งซื้อ" : "Purchase order"} · {readableRef(r.po_no) || "—"}</span>}
                </>}
                {!!r.fiscal_year && <span>{sql ? (th ? "ปีที่สร้าง" : "Year created") : (th ? "ปีงบประมาณ" : "Fiscal year")} · {r.fiscal_year}</span>}
              </div>
              {r.status === "PENDING" && !confirmed && (eligible ? <div className="cl-row">
                <span>{th ? "ตรวจสอบรายละเอียดและยอดรวมก่อนอนุมัติ" : "Check the details and total before approving."}</span>
                <button type="button" className="cl-btn" aria-label={`${th ? "อนุมัติ" : "Approve"} ${number}`}
                  disabled={approval.isPending} onClick={() => {
                    // Invalidation can start before React detaches the last rendered button.
                    const live = cache.getQueryState([requisitionsPath]);
                    if (!currentList.current || approving.current || approval.isPending || !onlineManager.isOnline() ||
                        live?.status !== "success" || live.fetchStatus !== "idle" || live.isInvalidated || live.data !== queue.data) return;
                    approving.current = true;
                    approval.mutate(r.id);
                  }}>{th ? "อนุมัติ" : "Approve"}</button>
              </div> : sql ? <p>{th ? "ดูรายละเอียดได้เท่านั้น ไม่สามารถอนุมัติคำขอนี้ที่นี่" : "Review only. This request cannot be approved here."}</p>
                : <p>{th ? "ยังอนุมัติรายการนี้ไม่ได้ โปรดรอผู้มีสิทธิ์อนุมัติ"
                : "Approval is unavailable here. Await review by an authorized approver."}</p>)}
              </>}
            </details>
          </li>;
        })}
      </ul>}
    {canApprove && !busy && !failed && approval.data && <p role="status">{readableRef(approval.data.id) || (th ? "คำขอ" : "Request")} · {valueLabel(approval.data.status, locale)}</p>}
    {canApprove && approval.isError && <p role="alert">{approvalFailure(approval.error, th)}</p>}
  </section>;
}
