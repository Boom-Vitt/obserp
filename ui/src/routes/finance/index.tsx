import { fitFigure } from "../../lib/fitFigure";
import { ClaimReference } from "../../components/ClaimReference";
import { AcceptedQuoteHandoff, ConversionActions, readableRef, SaleDetail, SaleDocumentReads } from "../../components/BusinessActions";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createRef, lazy, Suspense, useId, useMemo, useRef, useState, type FormEvent } from "react";
import { BarChart3, ShieldCheck } from "lucide-react";
import { Can, useAccess, useAuthSession } from "../../components/AuthGate";
import { useToast } from "../../components/ToastProvider";
import { VirtualLedgerTable } from "../../components/VirtualLedgerTable";
import {
  bahtText,
  fetchJSON,
  HttpError,
  readErrorKey,
  writeErrorKey,
  type ModuleListResponse,
} from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { isNativeMobileShell } from "../../lib/platform";
import { MobileInvoiceList } from "../../components/finance/MobileInvoiceList";
import { SharedDomainPage, type ColumnDef } from "../SharedDomainPage";
import { ExpensesWaiting } from "./ExpensesWaiting";
import { expenseStatusLabel, knownExpenseError } from "../../lib/expenseClaim";
import { cellText, columnLabel, costCategoryLabel, docNumber } from "../../lib/labels";
import { useRecordView } from "../../components/RecordView";
import { bahtStringToSatang, formatBahtWhole, formatSatangTHB, parseSalesBahtInput, roundToWholeBaht } from "../../lib/money";
import { AccessLink } from "../../components/AccessLink";

const CommercialDocument = lazy(() => import("../../components/finance/CommercialDocument"));
const LazyPdfPreview = lazy(() => import("../../components/LazyPdfPreview"));
const LazyFinanceCharts = lazy(() => import("../../components/charts/FinanceCharts"));

export function FinancePage() {
  const { locale, routeTitle, t } = useI18n();
  const th = locale === "th";
  const mobileExecutive = isNativeMobileShell();
  const { ready, session } = useAuthSession();
  const canReceiveQuotes = session?.roles?.includes("ar_claims_acct")
    && session.permissions?.includes("finance:access") && session.permissions.includes("finance:create");
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const access = useAccess();
  const canRead = ready && !!session?.authenticated && access.can("finance") && access.canPath("/finance");
  const scope = JSON.stringify([session?.org_id, session?.user_id, session?.session_id, session?.operating_site,
    session?.role, session?.roles, session?.permissions, session?.allowed_sites, session?.allowed_departments,
    session?.effective_tabs, session?.surface_mode, session?.bot_only_mode]);
  const [selection, setSelection] = useState<{ id: string; scope: string } | null>(null);
  const [docNo, setDocNo] = useState("");
  const [clientName, setClientName] = useState("");
  const [subtotalSatang, setSubtotalSatang] = useState("");

  const invoicesQuery = useQuery({
    queryKey: ["finance", "invoices", canRead ? scope : null],
    queryFn: async ({ signal, queryKey }) => {
      try {
        return await fetchJSON<ModuleListResponse>("/api/v2/finance/invoices", { signal });
      } catch (error) {
        const transient = error instanceof HttpError
          ? error.status >= 500 || error.status === 408 || error.status === 429
          : error instanceof TypeError;
        // A later network failure must never revive rows from before a denial or invalid reply.
        if (!signal.aborted && !transient) queryClient.setQueryData(queryKey, null);
        throw error;
      }
    },
    enabled: canRead,
    staleTime: 30_000,
    retry: false,
  });

  const ledgerQuery = useQuery({
    queryKey: ["finance", "ledger", canRead ? scope : null],
    queryFn: ({ signal }) => fetchJSON<ModuleListResponse>("/api/v2/finance/ledger?limit=120", { signal }),
    enabled: canRead,
    staleTime: 30_000,
    retry: false,
  });

  const createInvoice = useMutation({
    mutationFn: (satang: number) =>
      fetchJSON<{ item: Record<string, unknown> }>("/api/v2/finance/invoices", {
        method: "POST",
        body: JSON.stringify({
          doc_no: docNo,
          client_name: clientName,
          subtotal_satang: satang,
        }),
      }),
    onError: (error) => {
      if (error instanceof HttpError && error.code === "duplicate_document") {
        // A retry after a lost reply finds its own invoice already saved: show it.
        void queryClient.invalidateQueries({ queryKey: ["finance", "invoices"] });
      }
    },
    onSuccess: () => {
      setDocNo("");
      setClientName("");
      setSubtotalSatang("");
      pushToast(t("savedSuccess"), "success");
      void queryClient.invalidateQueries({ queryKey: ["finance", "invoices"] });
      void queryClient.invalidateQueries({ queryKey: ["finance", "overview"] });
    },
  });

  const entries = useMemo(() => {
    const ledger = ledgerQuery.data;
    const items = ledger?.items;
    if (!session?.org_id || ledger?.org_id !== session.org_id || !Array.isArray(items)
      || (ledger.total != null && (!Number.isSafeInteger(ledger.total) || ledger.total < items.length))
      || (!items.length && (ledger.has_more || ledger.total))
      || !items.every(row => row && typeof row === "object" && !Array.isArray(row)
        && (row.org_id === undefined || row.org_id === session.org_id))) return null;
    return items.map((r, i) => ({
      id: String(r.id ?? `led-${i + 1}`),
      doc_no: String(r.doc_no ?? ""),
      posted_at: String(r.posted_at ?? ""),
      account_code: String(r.account_code ?? ""),
      description: String(r.description ?? ""),
      subtotal_baht: String(r.subtotal_baht ?? "0.00"),
      vat_baht: String(r.vat_baht ?? "0.00"),
      net_baht: String(r.net_baht ?? "0.00"),
    }));
  }, [ledgerQuery.data, session?.org_id]);

  const data = invoicesQuery.data;
  // This GET has no site_code. The server applies the finance grant, including statutory branch rules.
  const sites = Array.isArray(session?.allowed_sites) ? session.allowed_sites : [];
  const valid = canRead && !!session.user_id && !!session.org_id && !invoicesQuery.isPlaceholderData
    && data?.org_id === session.org_id && Array.isArray(data.items);
  const invoices = valid ? data.items.filter(row => row && typeof row === "object" && !Array.isArray(row)
    && (row.org_id === undefined || row.org_id === session.org_id)
    && (row.operating_site_code == null || (typeof row.operating_site_code === "string"
      && row.operating_site_code !== "" && sites.includes(row.operating_site_code)))) : [];
  const loaded = valid && (data.items.length === 0 || invoices.length > 0);
  function invoiceNotice() {
    if (invoicesQuery.isPaused) return <p role="status">{th ? "หยุดโหลดใบแจ้งหนี้ชั่วคราว รอการเชื่อมต่อ" : "Invoice loading paused. Waiting for a connection."}</p>;
    if (invoicesQuery.isPending) return <p role="status">{th ? "กำลังโหลดใบแจ้งหนี้…" : "Loading invoices…"}</p>;
    if (!loaded) return <p role="alert">{t(readErrorKey(invoicesQuery.error))}</p>;
    if (invoicesQuery.isError) return <p role="alert">{th ? "ยังยืนยันข้อมูลล่าสุดไม่ได้ กำลังแสดงใบแจ้งหนี้ที่โหลดไว้"
      : "Could not confirm the latest invoices. Showing the last loaded data."}</p>;
    if (invoicesQuery.isFetching) return <p role="status">{th ? "กำลังอัปเดตใบแจ้งหนี้…" : "Refreshing invoices…"}</p>;
    if (!mobileExecutive && !invoices.length) return <p role="status">{th ? "ไม่พบใบแจ้งหนี้" : "No invoices found."}</p>;
    return null;
  }
  // Keep only unambiguous keys. A refresh can replace, reorder or withdraw any invoice.
  const byId = new Map<string, Record<string, unknown> | null>();
  const documentId = /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;
  const keyOf = (inv: Record<string, unknown>) => typeof inv.id === "string" ? inv.id.toLowerCase() : "";
  for (const inv of invoices) {
    const id = keyOf(inv);
    // The memory store also uses inv1, inv2, …, but document reads require UUIDs.
    if (!documentId.test(id) && !/^inv-?\d+$/.test(id)) continue;
    byId.set(id, byId.has(id) ? null : inv);
  }
  const selected = selection?.scope === scope ? byId.get(selection.id) : null;
  if (selection && !selected) setSelection(null);
  const selectableId = (inv: Record<string, unknown>) => byId.get(keyOf(inv)) === inv ? keyOf(inv) : null;
  // Unusable IDs still count. Keep their display keys independent of order, filtering and valid IDs.
  const occurrences = new Map<string, number>();
  const identities = invoices.map(inv => {
    const id = selectableId(inv);
    if (id) return { key: id, selectable: true };
    const number = docNumber(inv.doc_no, locale);
    const n = occurrences.get(number) ?? 0;
    occurrences.set(number, n + 1);
    return { key: `row:${number}:${n}`, selectable: false };
  });
  // Only the handlers attached to this render can open a row.
  const current = createRef<HTMLElement>();
  const open = (inv: Record<string, unknown>) => {
    const id = selectableId(inv);
    if (current.current && id) setSelection({ id, scope });
  };
  const record = useRecordView(() => [], open);
  const amount = (value: unknown) => typeof value === "string" && /^-?\d+\.\d{2}$/.test(value)
    && bahtStringToSatang(value) !== null ? value : null;
  const preVatBaht = (inv: Record<string, unknown>) => {
    if (!("total_baht" in inv)) return amount(inv.subtotal_baht);
    // Line prices may include VAT. The total already reflects discounts and precedes withholding.
    const total = bahtStringToSatang(amount(inv.total_baht));
    const vat = bahtStringToSatang(amount(inv.vat_baht));
    if (total === null || vat === null || vat < 0 || total < vat) return null;
    const digits = String(total - vat).padStart(3, "0");
    return `${digits.slice(0, -2)}.${digits.slice(-2)}`;
  };
  const formatted = (inv: Record<string, unknown>, key: string) => {
    const value = key === "subtotal_baht" ? preVatBaht(inv) : amount(inv[key]);
    return value === null ? "—" : bahtText(value);
  };

  const invoiceForm = (
    <DocumentForm kind="invoice" create={createInvoice} numberField={[docNo, setDocNo]}
      client={[clientName, setClientName]} subtotal={[subtotalSatang, setSubtotalSatang]} />
  );

  return (
    <section ref={current} aria-labelledby="title-finance" className="space-y-3">
      <div className="cl-page-head">
        <div>
          <h1 id="title-finance" className="cl-page-title" data-testid="page-title">
            {routeTitle("finance")}
          </h1>
          <MonthlyCosts />
          {canRead && access.canPath("/close") && <a href="/close?book=gl" className="cl-btn">
            {th ? "ปิดงบบัญชีองค์กร" : "Company close"}
          </a>}
        </div>
      </div>

      <SaleDetail kind="invoice" />
      {canReceiveQuotes && <AcceptedQuoteHandoff />}

      <Can module="finance" action="create">{mobileExecutive ? (
        <details className="cl-exec-accordion">
          <summary>{th ? "สร้างใบแจ้งหนี้ใหม่" : "Create Invoice"}</summary>
          <div className="cl-exec-accordion-body">{invoiceForm}</div>
        </details>
      ) : (
        invoiceForm
      )}</Can>

      {canRead && invoiceNotice()}
      {mobileExecutive && loaded ? (
        <MobileInvoiceList invoices={invoices} identities={identities} onOpen={open} />
      ) : invoices.length > 0 ? (
        <div className="space-y-3" style={{ marginTop: 12, marginBottom: 12 }}>
          <div className="cl-card overflow-x-auto cl-fit-frame">
            <table className="cl-table cl-table-stack">
              <thead>
                <tr>
                  <th>{columnLabel("Invoice", locale)}</th>
                  <th>{columnLabel("Client", locale)}</th>
                  <th>{columnLabel("Subtotal", locale)}</th>
                  <th>{columnLabel("VAT", locale)}</th>
                  <th>{columnLabel("WHT", locale)}</th>
                  <th>{columnLabel("Net", locale)}</th>
                  <th>{th ? "ค้างรับ" : "Outstanding"}</th>
                </tr>
              </thead>
              <tbody>
                {invoices.map((inv, index) => {
                  const { key, selectable } = identities[index];
                  const number = docNumber(inv.doc_no, locale);
                  return <tr key={key} {...(selectable && record.rowProps(inv))}>
                    <td data-label={columnLabel("Invoice", locale)} className="tabular-nums">
                      <div className="grid min-w-0 gap-1 whitespace-normal [overflow-wrap:anywhere]">
                        {number}
                        {selectable && <button type="button" className="cl-btn max-w-full whitespace-normal"
                          aria-haspopup="dialog" aria-label={`${t("invoiceSummary")} · ${number} · ${inv.client_name ?? ""}`}
                          onClick={() => open(inv)}>{t("invoiceSummary")}</button>}
                      </div>
                    </td>
                    <td data-label={columnLabel("Client", locale)}>{String(inv.client_name ?? "")}</td>
                    <td data-label={columnLabel("Subtotal", locale)} className="tabular-nums">{formatted(inv, "subtotal_baht")}</td>
                    <td data-label={columnLabel("VAT", locale)} className="tabular-nums">{formatted(inv, "vat_baht")}</td>
                    <td data-label={columnLabel("WHT", locale)} className="tabular-nums">{formatted(inv, "wht_baht")}</td>
                    <td data-label={columnLabel("Net", locale)} className="tabular-nums">{formatted(inv, "net_baht")}</td>
                    <td data-label={th ? "ค้างรับ" : "Outstanding"} className="tabular-nums">{formatted(inv, "outstanding_baht")}</td>
                  </tr>;
                })}
              </tbody>
            </table>
          </div>
        </div>
      ) : null}

      {canRead && (ledgerQuery.isPaused ? (
        <p role="status">{th ? "หยุดโหลดสมุดรายวันชั่วคราว รอการเชื่อมต่อ" : "Ledger loading paused. Waiting for a connection."}</p>
      ) : ledgerQuery.isPending || ledgerQuery.isFetching ? (
        <p role="status">{th ? "กำลังโหลดสมุดรายวัน…" : "Loading ledger…"}</p>
      ) : ledgerQuery.isError || !entries ? (
        <div className="cl-card cl-row">
          <p role="alert">{t("ledgerRowsLabel")} · {t(readErrorKey(ledgerQuery.error))}</p>
          <button type="button" className="cl-btn" onClick={() => void ledgerQuery.refetch()}>{t("retry")}</button>
        </div>
      ) : <VirtualLedgerTable entries={entries} total={ledgerQuery.data?.total} />)}

      {selected ? (
        <Suspense fallback={null}>
          <LazyPdfPreview
            title={t("invoiceSummary")}
            docNo={docNumber(selected.doc_no, locale)}
            source={<>
              {invoiceNotice()}
              <p>{columnLabel("Client", locale)} · {String(selected.client_name ?? "—")}</p>
              <p>{columnLabel("Status", locale)} · {cellText("status", selected.status, locale)}</p>
              {!invoicesQuery.isError && !invoicesQuery.isPaused && documentId.test(keyOf(selected))
                && <><SaleDetail kind="invoice" id={keyOf(selected)} /><Suspense fallback={null}><CommercialDocument type="invoice" id={keyOf(selected)} /></Suspense></>}
            </>}
            subtotalBaht={preVatBaht(selected)}
            vatBaht={amount(selected.vat_baht)}
            whtBaht={amount(selected.wht_baht)}
            netBaht={amount(selected.net_baht)}
            onClose={() => setSelection(null)}
          />
        </Suspense>
      ) : null}
    </section>
  );
}

/** ค่าใช้จ่ายต่อเดือน from assistant_finance_snapshot.monthly_burn_satang, the figure ถาม AI quotes under the same name. */
export function MonthlyCosts() {
  const th = useI18n().locale === "th";
  const { ready } = useAuthSession();
  const overview = useQuery({
    queryKey: ["finance", "overview"],
    queryFn: () => fetchJSON<{ snapshot?: { monthly_burn_satang?: string | number } }>("/api/v2/finance/overview"),
    enabled: ready,
    staleTime: 30_000,
    retry: false,
  });
  const satang = overview.data?.snapshot?.monthly_burn_satang;
  if (satang === undefined || satang === null || satang === "") return null;
  return (
    <p className="cl-page-sub tabular-nums" data-testid="finance-monthly-costs">
      {th ? "ค่าใช้จ่ายต่อเดือน" : "Monthly costs"} {formatSatangTHB(Number(satang))}
    </p>
  );
}

type DocumentField = [value: string, change: (value: string) => void];

// Largest s with half-up gross floor((107*s + 50)/100) <= MaxSafeSatang at 700 bps.
// Both manual endpoints check this before withholding. See TestQA365ManualDocumentSubtotalLimit.
const MAX_DOCUMENT_SUBTOTAL_SATANG = 8_417_943_228_729_898;

function DocumentForm({ kind, numberField, client, subtotal, create }: {
  kind: "invoice" | "quote";
  numberField: DocumentField;
  client: DocumentField;
  subtotal: DocumentField;
  create: {
    isPending: boolean;
    error: Error | null;
    reset: () => void;
    mutate: (satang: number, options: { onSettled: () => void }) => void;
  };
}) {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const invoice = kind === "invoice";
  const numberName = invoice ? "doc_no" : "quote_no";
  const [showErrors, setShowErrors] = useState(false);
  const submitting = useRef(false);
  const duplicate = invoice && create.error instanceof HttpError && create.error.code === "duplicate_document";
  const parsed = parseSalesBahtInput(subtotal[0]);
  const subtotalError = () => {
    if (parsed !== null && parsed <= MAX_DOCUMENT_SUBTOTAL_SATANG) return;
    const text = subtotal[0].trim();
    // Mask digits only to distinguish parser overflow from invalid syntax.
    if (parsed !== null || parseSalesBahtInput(text.replace(/\d/g, "0")) !== null) {
      const max = formatSatangTHB(MAX_DOCUMENT_SUBTOTAL_SATANG);
      return th ? `ยอดก่อนภาษีต้องไม่เกิน ${max}` : `The pre-tax subtotal must be at most ${max}.`;
    }
    if (!invoice) return `${columnLabel("Subtotal", locale)} — ${t("invalidBahtInput")}`;
    if (!text) return th ? "กรุณาระบุยอดก่อนภาษีเป็นบาท เช่น 1,250.50" : "Enter the pre-tax subtotal in baht, e.g. 1,250.50.";
    if (/^฿?\s*[-−]/.test(text)) {
      return th ? "กรอกยอดก่อนภาษีที่ไม่ติดลบโดยไม่ใส่เครื่องหมายลบ"
        : "For the pre-tax subtotal, enter a non-negative amount without a minus sign.";
    }
    return th ? "กรอกยอดก่อนภาษีโดยไม่เว้นวรรค ใช้จุลภาคคั่นหลักพันได้ และใส่ทศนิยมได้ไม่เกิน 2 ตำแหน่ง เช่น 1,250.50 หรือ ฿1,250.50"
      : "Enter the pre-tax subtotal without spaces. Use commas only for thousands and up to 2 decimal places, e.g. 1,250.50 or ฿1,250.50.";
  };
  const textError = (value: string, label: string, max: number, required: boolean) => {
    // Count from the first to last non-space as Go does, including U+FEFF. Keep rejecting blank-only input.
    const text = value.match(/\P{White_Space}(?:.*\P{White_Space})?/su)?.[0] ?? "";
    if (required && !text.trim()) return th ? `กรุณาระบุ${label}` : `Enter the ${label.toLowerCase()}.`;
    if ([...text].length > max) return th ? `${label}ต้องไม่เกิน ${max} ตัวอักษร` : `${label} must be at most ${max} characters.`;
    if (/[\x00-\x1f\x7f]/.test(text)) return th ? `กรุณาตรวจสอบ${label}` : `Check the ${label.toLowerCase()}.`;
  };
  const numberLabel = invoice ? (th ? "เลขที่ใบแจ้งหนี้" : "Invoice number") : (th ? "เลขที่ใบเสนอราคา" : "Quote number");
  const errors = {
    [numberName]: textError(numberField[0], numberLabel, 64, invoice),
    client_name: textError(client[0], t("quoteClientPlaceholder"), 200, true),
    subtotal_baht: subtotalError(),
  };
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (submitting.current || create.isPending) return;
    const first = Object.entries(errors).find(([, error]) => error)?.[0];
    setShowErrors(!!first);
    if (first) (e.currentTarget.elements.namedItem(first) as HTMLInputElement).focus();
    else if (parsed !== null) {
      submitting.current = true;
      create.mutate(parsed, { onSettled: () => { submitting.current = false; } });
    }
  };
  const input = (name: string, label: string, [value, change]: DocumentField) => {
    const error = (showErrors && errors[name]) || (duplicate && name === numberName && t("duplicateInvoiceNumber"));
    const decimal = name === "subtotal_baht";
    const id = `${kind}-${name}`;
    const errorId = `${id}-error`;
    const title = name !== numberName ? label : invoice ? numberLabel : `${numberLabel} (${th ? "ไม่บังคับ" : "optional"})`;
    return <div className="grid w-56 max-w-full gap-1">
      <label className="cl-page-sub" id={`${id}-label`} htmlFor={id}>{title}</label>
      <input id={id} name={name} aria-labelledby={`${id}-label`} className={`cl-input min-w-0! w-full${decimal ? " tabular-nums" : ""}`}
        inputMode={decimal ? "decimal" : undefined} placeholder={label} aria-label={label} aria-required={name !== "quote_no"}
        aria-invalid={error ? true : undefined} aria-describedby={error ? errorId : undefined}
        value={value} readOnly={create.isPending} onChange={(e) => {
          if (submitting.current || create.isPending) return;
          if (create.error && (!duplicate || name === numberName)) create.reset();
          change(e.target.value);
        }} />
      {error && <span id={errorId} className="cl-page-sub" role="alert">{error}</span>}
    </div>;
  };
  return (
    <form className="cl-card cl-row" style={{ marginTop: 12, marginBottom: invoice ? 12 : undefined }} onSubmit={submit}>
      {input(numberName, t(invoice ? "invoiceDocNoPlaceholder" : "quoteNoPlaceholder"), numberField)}
      {input("client_name", t("quoteClientPlaceholder"), client)}
      {input("subtotal_baht", t("subtotalBahtPlaceholder"), subtotal)}
      <button type="submit" disabled={create.isPending}
        className={`cl-btn cl-btn-primary${invoice ? " focus-visible:outline-3! focus-visible:outline-offset-4!" : ""}`}>
        {t(invoice ? "addInvoice" : "addQuote")}
      </button>
      {create.error && !duplicate && <span className="cl-page-sub" role="alert">{t(writeErrorKey(create.error))}</span>}
    </form>
  );
}

export function QuotesPage() {
  const access = useAccess();
  const { t, locale } = useI18n();
  const th = locale === "th";
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const [quoteNo, setQuoteNo] = useState("");
  const [clientName, setClientName] = useState("");
  const [subtotalSatang, setSubtotalSatang] = useState("");

  const createQuote = useMutation({
    mutationFn: (satang: number) =>
      fetchJSON<{ item: Record<string, unknown> }>("/api/v2/finance/quotes", {
        method: "POST",
        body: JSON.stringify({
          quote_no: quoteNo,
          client_name: clientName,
          subtotal_satang: satang,
        }),
      }),
    onSuccess: () => {
      setQuoteNo("");
      setClientName("");
      setSubtotalSatang("");
      pushToast(t("savedSuccess"), "success");
      void queryClient.invalidateQueries({ queryKey: ["module", "/api/v2/finance/quotes"] });
    },
  });

  function conversionHint(status: unknown) {
    switch (String(status).toLowerCase()) {
      case "draft":
      case "sent":
        return th ? "ลูกค้าต้องตอบรับใบเสนอราคา และคุณต้องมีสิทธิ์สร้างเอกสารนั้น"
          : "The customer must accept the quote and you must have permission to create that document.";
      case "accepted":
      case "converted":
        return th ? "เอกสารที่สร้างได้ขึ้นอยู่กับสิทธิ์ของคุณและสถานะของเอกสารที่มีอยู่"
          : "What you can create depends on your permissions and the status of existing documents.";
      default:
        return th ? "สร้างเอกสารจากใบเสนอราคาสถานะนี้ไม่ได้" : "Conversion is unavailable for this status.";
    }
  }

  const columns: ColumnDef[] = [
        { key: "quote_no", label: "Quote No", render: row => docNumber(row.quote_no, locale) },
        ...(access.canAny(["finance", "longstay"]) ? [{
          key: "conversion", label: th ? "สร้างเอกสาร" : "Convert",
          render: (row: Record<string, unknown>) => (
            <div className="min-w-0">
              <ConversionActions source="quote" row={row} />
              <p className="cl-page-sub max-w-[36ch]">{conversionHint(row.status)}</p>
            </div>
          ),
        }] : []),
        { key: "client_name", label: "Client" },
        { key: "status", label: "Status" },
        { key: "total_baht", label: "Total", satangFormattedKey: "total_baht" },
  ];
  return (
    <SaleDocumentReads>
    {/* The first labelled cell stays the number when selection adds a checkbox column. */}
    <div className="contents md:[&_td:nth-child(1_of_[data-label])]:min-w-[18ch]">
    <SharedDomainPage
      routeKey="quotes"
      endpoint="/api/v2/finance/quotes"
      recordHeading={th ? "รายละเอียดใบเสนอราคา" : "Quote details"}
      columns={columns}
      recordColumns={() => columns.map(c => c.key !== "status" ? c : {
        ...c, render: row => <>
          {cellText("status", row.status, locale)}
          <Suspense fallback={null}><CommercialDocument type="quote" id={String(row.id ?? "")} /></Suspense>
        </>,
      })}
    >
      <SaleDetail kind="quote" />
      <Can module="quotes" action="create">
        <DocumentForm kind="quote" create={createQuote} numberField={[quoteNo, setQuoteNo]}
          client={[clientName, setClientName]} subtotal={[subtotalSatang, setSubtotalSatang]} />
      </Can>
    </SharedDomainPage>
    </div>
    </SaleDocumentReads>
  );
}

function useSupplyScope(path: "/purchases" | "/vendors") {
  const { ready, session } = useAuthSession();
  const access = useAccess();
  if (!ready || !session?.authenticated || !access.canPath(path)) return null;
  // Reset the open record, archive confirmation and any tax ID draft with the authorized list.
  return JSON.stringify([session.org_id, session.user_id, session.session_id, session.operating_site,
    session.role, session.roles, session.permissions, session.allowed_sites, session.allowed_departments, session.effective_tabs]);
}

function vendorName(value: unknown) {
  return typeof value === "string" && value.trim() ? value : "—";
}

// VAT, withholding and vendor totals can be zero placeholders in the supplied records.
function unavailableAmount(th: boolean) {
  return th ? "ไม่ระบุในข้อมูลที่ได้รับ" : "Not available in supplied data";
}

function supplyAmount(field: string, label: string, zeroLabel = "฿0.00") {
  const key = `${field}_baht`;
  return {
    key, label, satangFormattedKey: key,
    render: row => {
      // Fixed decimals remain exact even beyond JS's safe integer range. Never infer a missing amount.
      const raw = row[key];
      const match = typeof raw === "string" && /^(-?)(0|[1-9]\d{0,16})\.(\d{2})$/.exec(raw);
      if (match) {
        if (match[2] === "0" && match[3] === "00") return zeroLabel;
        return `${match[1]}฿${match[2].replace(/\B(?=(\d{3})+(?!\d))/g, ",")}.${match[3]}`;
      }
      const satang = row[`${field}_satang`];
      if (satang === 0) return zeroLabel;
      return typeof satang === "number" && Number.isSafeInteger(satang) ? formatSatangTHB(satang) : "—";
    },
  } satisfies ColumnDef;
}

export function PurchasesPage() {
  const { locale } = useI18n();
  const th = locale === "th";
  const access = useAccess();
  const scope = useSupplyScope("/purchases");
  if (!scope) return null;
  const order: ColumnDef[] = [
    { key: "po_no", label: "PO No", render: ({ po_no }) => typeof po_no === "string" ? docNumber(po_no, locale) : "—" },
    { key: "vendor_name", label: "Vendor", render: row => vendorName(row.vendor_name) },
    { key: "status", label: "Status", render: ({ status }) => typeof status === "string" ? cellText("status", status, locale) : "—" },
  ];
  const amount = supplyAmount("net", th ? "ยอดใบสั่งซื้อ" : "PO amount");
  const total = supplyAmount("total", th ? "ยอดรวมตามข้อมูล" : "Reported total");
  const subtotal = supplyAmount("subtotal", th ? "ยอดย่อยตามข้อมูล" : "Reported subtotal");
  const vat = supplyAmount("vat", "VAT", unavailableAmount(th));
  const wht = supplyAmount("wht", "WHT", unavailableAmount(th));
  // The supply overview omits receipts without inventory access, even for a PO reader.
  const canSeeReceipts = access.canPath("/erp-suite") && access.can("inventory");
  const canMatch = canSeeReceipts && access.can("finance");
  const canReceive = canSeeReceipts && access.can("inventory", "create");
  const receipt: ColumnDef = {
    key: "receipt", label: th ? "การรับสินค้า" : "Goods receipts",
    render: () => {
      if (!canMatch && !canReceive) return th
        ? "แจ้งเลขที่ใบสั่งซื้อให้ทีมคลังสินค้าช่วยตรวจสอบการรับสินค้า"
        : "Ask the warehouse team to check receipts using the PO number.";
      const path = th ? "ในระบบ ERP ครบวงจร เปิดแท็บคลังและตรวจรับ" : "In ERP Suite, open Supply Chain & FEFO.";
      const match = th ? "เลือก PO และ SKU ในส่วนตรวจรับ 3 ทางเพื่อดูจำนวนรับจริง (GRN)"
        : "Select the PO and SKU in 3-Way Match to check the GRN quantity.";
      const receive = th ? "หากมีรายการค้างรับ ให้เปิด “บันทึกใบรับสินค้า” แล้วตรวจสอบ PO และ SKU ก่อนบันทึก"
        : "For open lines, open Save goods receipt and check the PO and SKU before saving.";
      return [path, canMatch && match, canReceive && receive].filter(Boolean).join(" ");
    },
  };
  return (
    <SharedDomainPage
      key={scope}
      recordScope={scope}
      routeKey="purchases"
      endpoint="/api/v2/finance/purchases"
      refreshMessage={th ? "รีเฟรชรายการใบสั่งซื้อแล้ว" : "Purchase orders refreshed."}
      columns={[...order, amount]}
      recordHeading={th ? "รายละเอียดใบสั่งซื้อ" : "Purchase order details"}
      recordColumns={row => {
        // A line sum can be repeated in all three fields. Collapse only duplicate amounts, never taxes.
        const amountValue = amount.render(row);
        const totalValue = total.render(row);
        const subtotalValue = subtotal.render(row);
        const showSubtotal = subtotalValue === "—" || (subtotalValue !== totalValue && subtotalValue !== amountValue);
        const showTotal = totalValue === "—" || totalValue !== amountValue;
        return [...order, ...(showSubtotal ? [subtotal] : []), vat, wht, ...(showTotal ? [total] : []), amount, receipt];
      }}
    />
  );
}

export function VendorsPage() {
  const th = useI18n().locale === "th";
  const scope = useSupplyScope("/vendors");
  if (!scope) return null;
  const columns: ColumnDef[] = [
    { key: "name", label: "Vendor", render: row => vendorName(row.name) },
    {
      key: "tax_id_masked", label: "Tax ID",
      // PostgreSQL returns x masks and fixtures use stars. Never fall back to a raw identifier.
      render: ({ tax_id_masked: mask }) => typeof mask === "string" && /^(?:x+.{0,3}|\*+.{0,4})$/iu.test(mask) ? mask : "—",
    },
    {
      key: "payment_terms_days", label: "Terms (days)",
      render: ({ payment_terms_days: days }) => Number.isSafeInteger(days) ? String(days) : "—",
    },
    supplyAmount("total", "Total", unavailableAmount(th)),
  ];
  return (
    <SharedDomainPage
      key={scope}
      recordScope={scope}
      routeKey="vendors"
      endpoint="/api/v2/finance/vendors"
      archive={{ module: "vendors", label: row => vendorName(row.name) }}
      columns={columns}
      recordHeading={th ? "รายละเอียดผู้ขาย" : "Vendor details"}
      recordColumns={() => columns}
      emptyMessage={archived => archived
        ? (th ? "ยังไม่มีผู้ขายที่เก็บเข้าคลัง" : "No archived vendors.")
        : (th ? "ยังไม่มีผู้ขายในรายการหลัก" : "No active vendors.")}
    >
      <div className="cl-card space-y-2" style={{ marginTop: 12 }}>
        <div className="flex items-center gap-2 text-xs text-[var(--muted-ink)]">
          <ShieldCheck size={14} />
          <span>{th ? "รายการผู้ขายแสดงเลขประจำตัวผู้เสียภาษีแบบปิดบัง" : "The vendor list shows masked tax IDs."}</span>
        </div>
        <Can module="vendors" action="create">
          <VendorForm scope={scope} />
        </Can>
      </div>
    </SharedDomainPage>
  );
}

const emptyVendor = { name: "", tax_id: "", payment_terms_days: "30" };

// Match rpcutil.CleanText's Unicode whitespace and code points, including non-BMP characters.
function vendorText(raw: string) {
  return raw.replace(/\p{White_Space}+/gu, (space, offset) =>
    offset === 0 || offset + space.length === raw.length ? "" : space);
}

function VendorForm({ scope }: { scope: string }) {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const formId = useId();
  const [draft, setDraft] = useState(emptyVendor);
  const [submitted, setSubmitted] = useState(false);
  const saving = useRef(false);
  const name = vendorText(draft.name);
  const taxId = vendorText(draft.tax_id);
  const digits = draft.payment_terms_days.replace(/[๐-๙]/g, digit => String(digit.charCodeAt(0) - 0x0e50));
  const days = Number(digits);
  const textError = (text: string, limit: number) => {
    if ([...text].length > limit) return th ? `กรอกได้ไม่เกิน ${limit} อักขระ` : `Use at most ${limit} characters.`;
    if (/[\x00-\x1f\x7f]/.test(text)) return th ? "กรุณาลบอักขระควบคุม" : "Remove control characters.";
    return null;
  };
  const fields = [
    {
      key: "name", label: t("vendorNamePlaceholder"),
      hint: th ? "จำเป็น · ไม่เกิน 200 อักขระ" : "Required · Up to 200 characters",
      error: name ? textError(name, 200) : (th ? "กรุณาระบุชื่อผู้ขาย" : "Enter a vendor name."),
    },
    {
      key: "tax_id", label: th ? "เลขประจำตัวผู้เสียภาษี (ไม่บังคับ)" : "Tax ID (optional)",
      hint: th ? "ไม่เกิน 80 อักขระ" : "Up to 80 characters",
      // The compatibility store discards inputs beginning with a masking character.
      error: /^[xX*]/.test(taxId)
        ? (th ? "กรอกเลขภาษีที่ไม่ปิดบัง ไม่ขึ้นต้นด้วย x, X หรือ * หรือเว้นว่าง" : "Enter an unmasked ID without a leading x, X or *, or leave it blank.")
        : textError(taxId, 80),
    },
    {
      key: "payment_terms_days", label: columnLabel("Terms (days)", locale),
      hint: th ? "ต้องกรอก 1–3650 วัน เพราะหากเว้นว่างหรือส่ง 0 ระบบจะใช้ค่าเริ่มต้น 30 วัน"
        : "Required here (1–3650 days). A blank or 0 would default to 30 days on the server.",
      error: /^\d+$/.test(digits) && days >= 1 && days <= 3650 ? null
        : (th ? "กรอกจำนวนเต็ม 1–3650 วัน หากต้องการใช้ค่าเริ่มต้น ให้กรอก 30" : "Enter a whole number from 1 to 3650. Enter 30 for the default."),
    },
  ] as const;

  const createVendor = useMutation({
    mutationFn: () => fetchJSON("/api/v2/finance/vendors", {
      method: "POST",
      body: JSON.stringify({ name, tax_id: taxId, payment_terms_days: days }),
    }),
    // Invalidate the submitting list even after leaving. Only a still-mounted form should announce success.
    onSuccess: () => { void queryClient.invalidateQueries({ queryKey: ["module", "/api/v2/finance/vendors", scope] }); },
    onSettled: () => { saving.current = false; },
  });

  const handleSubmit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (saving.current || createVendor.isPending) return;
    const invalid = fields.find(field => field.error);
    if (invalid) {
      setSubmitted(true);
      const input = e.currentTarget.elements.namedItem(invalid.key);
      if (input instanceof HTMLElement) input.focus();
      return;
    }
    saving.current = true;
    createVendor.mutate(undefined, {
      onSuccess: () => {
        setDraft(emptyVendor);
        setSubmitted(false);
        pushToast(t("savedSuccess"), "success");
      },
    });
  };

  return (
    <form aria-label={t("addVendor")} noValidate onSubmit={handleSubmit}>
      <div className="cl-grid">
        {fields.map(({ key, label, hint, error }) => {
          const id = `${formId}-${key}`;
          const invalid = submitted && !!error;
          const terms = key === "payment_terms_days";
          return (
            <div key={key} className="flex min-w-0 flex-col gap-1">
              <label htmlFor={id} className="font-semibold">{label}</label>
              <input
                id={id}
                name={key}
                className={key === "name" ? "cl-input" : "cl-input tabular-nums"}
                style={{ minWidth: 0 }}
                placeholder={terms ? label : undefined}
                inputMode={terms ? "numeric" : undefined}
                autoComplete="off"
                required={key !== "tax_id"}
                aria-invalid={invalid || undefined}
                aria-describedby={invalid ? `${id}-hint ${id}-error` : `${id}-hint`}
                readOnly={createVendor.isPending}
                value={draft[key]}
                onChange={e => {
                  if (saving.current) return;
                  if (createVendor.isError) createVendor.reset();
                  setDraft({ ...draft, [key]: e.target.value });
                }}
              />
              <span id={`${id}-hint`} className="cl-page-sub">{hint}</span>
              {invalid ? <span id={`${id}-error`} role="alert" className="text-[var(--danger)]">{error}</span> : null}
            </div>
          );
        })}
      </div>
      <div className="cl-row mt-3">
        <button type="submit" className="cl-btn cl-btn-primary" aria-disabled={createVendor.isPending} aria-busy={createVendor.isPending}>
          {createVendor.isPending ? (th ? "กำลังบันทึก…" : "Saving…") : t("addVendor")}
        </button>
        {createVendor.isError ? <span className="cl-page-sub" role="alert">{t(writeErrorKey(createVendor.error))}</span> : null}
      </div>
    </form>
  );
}

export function ExpensesPage() {
  const { t, locale } = useI18n();
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const [category, setCategory] = useState("");
  const [amountBaht, setAmountBaht] = useState("");
  const [showErrors, setShowErrors] = useState(false);
  const submitting = useRef(false);

  const createExpense = useMutation({
    mutationFn: (satang: number) =>
      fetchJSON<{ item: Record<string, unknown> }>("/api/v2/finance/expenses", {
        method: "POST",
        body: JSON.stringify({
          category,
          subtotal_satang: satang,
        }),
      }),
    onSuccess: ({ item }) => {
      setCategory("");
      setAmountBaht("");
      // The database numbers every claim; say which number this one got.
      pushToast(`${t("expenseSavedAs")} ${readableRef(String(item.claim_no ?? ""))}`.trim(), "success");
      void queryClient.invalidateQueries({ queryKey: ["module", "/api/v2/finance/expenses"] });
      void queryClient.invalidateQueries({ queryKey: ["finance", "overview"] });
    },
    onSettled: () => { submitting.current = false; },
  });

  const th = locale === "th";
  const categoryError = () => {
    const text = category.match(/\P{White_Space}(?:.*\P{White_Space})?/su)?.[0] ?? "";
    if (!text.trim()) return th ? "กรุณาระบุหมวดหมู่" : "Enter a category.";
    if ([...text].length > 120) return th ? "หมวดหมู่ต้องไม่เกิน 120 ตัวอักษร" : "Category must be at most 120 characters.";
    if (/[\x00-\x1f\x7f]/.test(text)) return th ? "กรุณาตรวจสอบหมวดหมู่" : "Check the category.";
  };
  const satang = parseSalesBahtInput(amountBaht);
  const amountError = () => {
    if (satang !== null) return;
    const text = amountBaht.trim();
    if (!text) return th ? "กรุณาระบุจำนวนเงินที่จ่าย" : "Enter the amount paid.";
    if (/^฿?-/.test(text) && parseSalesBahtInput(text.replace("-", "")) !== null) {
      return th ? "จำนวนเงินต้องไม่ติดลบ" : "Amount cannot be negative.";
    }
    // Zero the digits to distinguish overflow from a format error using the same grouping rules.
    if (parseSalesBahtInput(text.replace(/\d/g, "0")) !== null) {
      const max = formatSatangTHB(Number.MAX_SAFE_INTEGER);
      return th ? `จำนวนเงินต้องไม่เกิน ${max}` : `Amount must be at most ${max}.`;
    }
    return th ? "กรอกจำนวนเงินเป็นบาท ทศนิยมไม่เกิน 2 ตำแหน่ง เช่น 1,250.50"
      : "Enter baht with up to 2 decimal places, e.g. 1,250.50.";
  };
  const errors = { category: categoryError(), subtotal_baht: amountError() };
  const handleSubmit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (submitting.current || createExpense.isPending) return;
    const first = Object.entries(errors).find(([, error]) => error)?.[0];
    setShowErrors(!!first);
    if (first) (e.currentTarget.elements.namedItem(first) as HTMLInputElement).focus();
    else if (satang !== null) {
      submitting.current = true;
      createExpense.mutate(satang);
    }
  };
  const expenseInput = (field: keyof typeof errors, label: string, value: string, change: (value: string) => void) => {
    const id = `expense-${field}`;
    const decimal = field === "subtotal_baht";
    const error = showErrors && errors[field];
    return <div className="grid w-56 max-w-full gap-1">
      <label className="cl-page-sub" htmlFor={id}>{label}</label>
      <input id={id} name={field} required className={`cl-input min-w-0! w-full${decimal ? " tabular-nums" : ""}`}
        inputMode={decimal ? "decimal" : undefined} placeholder={label}
        aria-invalid={error ? true : undefined} aria-describedby={error ? `${id}-error` : undefined}
        value={value} readOnly={createExpense.isPending} onChange={(e) => {
          if (submitting.current || createExpense.isPending) return;
          if (createExpense.isError) createExpense.reset();
          change(e.target.value);
        }} />
      {error && <span id={`${id}-error`} className="cl-page-sub" role="alert">{error}</span>}
    </div>;
  };

  return (
    <SharedDomainPage
      routeKey="expenses"
      recordHeading={th ? "รายละเอียดใบเบิกค่าใช้จ่าย" : "Expense claim details"}
      endpoint="/api/v2/finance/expenses"
      archive={{ module: "expenses", label: (row) => String(row.claim_no ?? "") }}
      columns={[
        { key: "claim_no", label: "Claim No", render: row => <ClaimReference id={row.id} claim_no={row.claim_no} /> },
        { key: "category", label: "Category", render: (row) => costCategoryLabel(row.category, locale) },
        { key: "status", label: "Status", render: (row) => expenseStatusLabel(row.status, locale) },
        { key: "net_baht", label: "Amount", satangFormattedKey: "net_baht" },
      ]}
    >
      <ExpensesWaiting />
      <Can module="expenses" action="create">
      <form className="cl-card cl-row" style={{ marginTop: 12 }} noValidate onSubmit={handleSubmit}>
        {expenseInput("category", t("expenseCategoryPlaceholder"), category, setCategory)}
        {expenseInput("subtotal_baht", t("expenseAmountPlaceholder"), amountBaht, setAmountBaht)}
        <button type="submit" className="cl-btn cl-btn-primary" disabled={createExpense.isPending}>
          {t("addExpense")}
        </button>
        {createExpense.isError ? (
          <span className="cl-page-sub" role="alert">
            {knownExpenseError(createExpense.error, th) ?? t(writeErrorKey(createExpense.error))}
          </span>
        ) : null}
      </form>
      </Can>
    </SharedDomainPage>
  );
}

export function ReportsPage() {
  const { routeTitle } = useI18n();
  // Without finance rights the endpoint lists the caller's own report schedules instead of figures.
  if (!useAccess().can("finance")) return <SharedDomainPage routeKey="reports" endpoint="/api/v2/finance/reports" columns={[]} />;
  return (
    <section className="space-y-4">
      <h1 className="cl-page-title" data-testid="page-title">{routeTitle("reports")}</h1>
      <ReportFigures />
    </section>
  );
}

// Keep the original route grant for each card, even when there is no matching list to open.
const REPORT_FIGURES = [
  { key: "invoiced_total_satang", th: "ยอดแจ้งหนี้สุทธิ", en: "Net invoiced", to: "/finance" },
  { key: "verified_paid_satang", th: "ยอดรับชำระที่ตรวจสอบแล้ว", en: "Verified collections", to: "/finance" },
  { key: "unpaid_satang", th: "ลูกหนี้ค้างรับ", en: "Receivables", to: "/finance" },
  { key: "costs_total_satang", th: "ต้นทุนและค่าใช้จ่ายสะสม", en: "Recorded costs to date", to: "/finance" },
  { key: "monthly_burn_satang", th: "ค่าใช้จ่ายต่อเดือน", en: "Monthly burn", to: "/finance" },
  { key: "pending_expense_claims_satang", th: "ใบเบิกรออนุมัติ", en: "Claims awaiting approval", to: "/expenses" },
] as const;

/** The books' own totals. The snapshot has no split by period, so the chart shows one: to date. */
export function reportFigures(snap: Record<string, unknown> | undefined, th: boolean) {
  const satang = (key: string) => Number(snap?.[key] ?? 0);
  return {
    figures: REPORT_FIGURES.map((f) => ({ ...f, label: th ? f.th : f.en, satang: satang(f.key) })),
    chart: [{
      label: th ? "สะสมทั้งหมด" : "To date",
      revenueBaht: roundToWholeBaht(satang("invoiced_total_satang")),
      expenseBaht: roundToWholeBaht(satang("costs_total_satang")),
    }],
  };
}

function ReportFigures() {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const { ready } = useAuthSession();
  const access = useAccess();

  const overviewQuery = useQuery({
    queryKey: ["finance", "overview"],
    queryFn: () => fetchJSON<{ snapshot?: Record<string, unknown> }>("/api/v2/finance/overview"),
    enabled: ready,
    staleTime: 30_000,
    retry: false,
  });

  if (overviewQuery.isPending) return <p role="status">{t("loadingWorkspace")}</p>;
  if (overviewQuery.isError) return <div className="cl-card cl-row" role="alert">
    <span>{t(readErrorKey(overviewQuery.error))}</span>
    <button type="button" className="cl-btn" onClick={() => void overviewQuery.refetch()}>{t("retry")}</button>
  </div>;
  const snapshot = overviewQuery.data?.snapshot;
  const { figures, chart } = reportFigures(snapshot, th);
  const visibleFigures = figures.filter(f => access.canPath(f.to));
  const showComparison = visibleFigures.some(f => f.key === "invoiced_total_satang")
    && visibleFigures.some(f => f.key === "costs_total_satang");
  // The helper's zero fallback is for calculations only. A missing source is not a measured zero.
  const available = (key: string) => {
    const raw = snapshot?.[key];
    return (typeof raw === "number" || (typeof raw === "string" && /^-?\d+$/.test(raw))) && Number.isSafeInteger(Number(raw));
  };
  const unavailable = th ? "ไม่มีข้อมูล" : "Unavailable";
  const canCompare = available("invoiced_total_satang") && available("costs_total_satang");
  const source = {
    invoiced_total_satang: th
      ? "รวมยอดใบแจ้งหนี้ที่ออกแล้ว ยกเว้นฉบับร่างและฉบับยกเลิก แล้วหักยอดใบลดหนี้"
      : "Issued invoice totals, excluding drafts and cancelled invoices, less credit notes.",
    verified_paid_satang: th
      ? "รวมเฉพาะยอดรับชำระที่ตรวจสอบแล้ว คิดแยกจากยอดแจ้งหนี้"
      : "Only verified payments count toward collections, independently of invoice totals.",
    unpaid_satang: th
      ? "รวมยอดค้างรับตามใบแจ้งหนี้ที่ออกแล้ว ยกเว้นฉบับร่างและฉบับยกเลิก"
      : "Sum of outstanding balances on issued invoices, excluding drafts and cancellations.",
    costs_total_satang: th
      ? "รวมต้นทุนและค่าใช้จ่ายที่บันทึกไว้ทุกหมวด รวมถึงสินค้าคงคลัง"
      : "Recorded costs across all categories, including inventory.",
    monthly_burn_satang: th
      ? "ใช้ยอดรายเดือนที่องค์กรตั้งค่าไว้ หากไม่มีข้อมูลนี้ ให้รวมเฉพาะค่าใช้จ่ายที่คุณมีสิทธิ์ดูและเกิดขึ้นในเดือนของข้อมูลสรุปตามเวลากรุงเทพฯ ไม่รวมสินค้าคงคลัง"
      : "Uses the organization’s monthly setting when available. Otherwise sums costs you can view that were incurred in the snapshot’s Bangkok calendar month, excluding inventory.",
    pending_expense_claims_satang: th
      ? "รวมยอดทุกรายการในใบเบิกค่าใช้จ่ายที่อยู่ในสถานะส่งแล้วและยังไม่เก็บถาวร"
      : "Sum of line amounts on submitted expense claims that have not been archived.",
  };
  const back = <span className="hidden group-open:inline">{th ? "กลับไปดูสรุป" : "Back to summary"}</span>;
  return (
    <>
      {visibleFigures.length > 0 && (
        <p className="cl-page-sub">{th
          ? "ยอดจากรายการคำนวณจากข้อมูลที่คุณมีสิทธิ์ดูเท่านั้น โดยอาจจำกัดตามสาขา"
          : "Transaction totals include only records you can view. Access may be limited by branch."}</p>
      )}
      <div className="cl-grid" style={{ marginTop: 12 }} data-testid="report-figures">
        {visibleFigures.map((f) => (
          <details key={f.key} className="group cl-card cl-exec-kpi">
            <summary className="cursor-pointer">
              <span className="cl-kpi-label">{f.label}</span>
              <span ref={fitFigure} className="block cl-kpi-value tabular-nums">{available(f.key) ? formatBahtWhole(f.satang) : unavailable}</span>
              <span className="cl-page-sub group-open:hidden">{th ? "ที่มาและเงื่อนไข" : "Source and conditions"}</span>
              {back}
            </summary>
            <p className="cl-page-sub">{source[f.key]}</p>
            {(f.key === "invoiced_total_satang" || f.key === "unpaid_satang") && (
              <AccessLink to="/finance" className="underline">
                {th ? "รายการใบแจ้งหนี้ทั่วไป (ไม่กรองตามยอดนี้)" : "General invoice list (unfiltered by this metric)"}
              </AccessLink>
            )}
            {f.key === "pending_expense_claims_satang" && (
              <AccessLink to="/expenses" className="underline">
                {th ? "รายการใบเบิกทั่วไป (ไม่กรองตามสถานะ)" : "General expense claims list (unfiltered by status)"}
              </AccessLink>
            )}
          </details>
        ))}
      </div>
      {showComparison && (
        <figure className="cl-card space-y-3">
          <figcaption>
            <div className="cl-brand-mark font-bold">
              <BarChart3 size={16} aria-hidden="true" />
              <span>{th ? "ยอดสะสมตามข้อมูลสรุป (บาท)" : "Snapshot totals to date (THB)"}</span>
            </div>
            <p className="cl-page-sub tabular-nums">
              {th ? "ยอดแจ้งหนี้สุทธิ" : "Net invoiced"} {available("invoiced_total_satang") ? chart[0].revenueBaht.toLocaleString(locale) : unavailable}
              {" · "}{th ? "ต้นทุนและค่าใช้จ่าย" : "Recorded costs"} {available("costs_total_satang") ? chart[0].expenseBaht.toLocaleString(locale) : unavailable}
            </p>
          </figcaption>
          {canCompare && (
            <Suspense fallback={<div className="cl-page-sub">{t("loadingWorkspace")}</div>}>
              <LazyFinanceCharts data={chart} mode="bar" th={th} />
            </Suspense>
          )}
          <details className="group">
            <summary className="cursor-pointer">
              <span className="group-open:hidden">{th ? "ที่มาของกราฟ" : "Chart sources"}</span>
              {back}
            </summary>
            <p className="cl-page-sub">{th
              ? "ข้อมูลสรุปแสดงยอดสะสม ไม่แยกตามช่วงเวลา กราฟใช้ยอดแจ้งหนี้สุทธิ ส่วนยอดรับชำระที่ตรวจสอบแล้วคำนวณแยกต่างหาก"
              : "The snapshot has no period breakdown. The chart compares net invoiced amounts with costs. Only verified payments count toward the separate collections figure."}</p>
            <p className="cl-page-sub">{source.invoiced_total_satang}</p>
            <p className="cl-page-sub">{source.costs_total_satang}</p>
          </details>
        </figure>
      )}
    </>
  );
}
