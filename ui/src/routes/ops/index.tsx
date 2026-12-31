import { workspaceFetch } from "../../lib/workspaceFetch";
import { prepareCameraPhoto } from "../../lib/aiKnowledge";
import { AttachmentRejected, attachmentErrorText, fileReviewCode, PHOTO_ACCEPT } from "../../lib/storageFilesApi";
import { ProcurementApprovals } from "../../components/BusinessActions";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useId, useLayoutEffect, useRef, useState, type ChangeEvent, type FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { Bot, Building2, Camera, ChevronRight, Cpu, Download, Languages, LogOut, MessageSquare, Moon, Play, ShieldCheck, Smartphone, Square, Sun, Trash2, Upload, Warehouse as WarehouseIcon } from "lucide-react";
import { Can, useAccess, useAuthSession } from "../../components/AuthGate";
import { CompanyLogoBadge, fetchWorkspaceBrand, type WorkspaceBrand } from "../../components/BrandMarks";
import { AiTeamPanel } from "../../components/access/AiTeamPanel";
import { AiServerLinkRow } from "../../components/network/AiServerLinkRow";
import { TailscaleConnectionCard } from "../../components/network/TailscaleConnectionCard";
import { useToast } from "../../components/ToastProvider";
import {
  deleteLocalModel,
  fetchAIModels,
  fetchAIStatus,
  hubItemState,
  localAIProviderName,
  localModelLabel,
  pullHFModel,
  startAIRuntime,
  stopAIRuntime,
  type AIStatusResponse,
} from "../../components/ai/streamClient";
import { fetchJSON, readErrorKey, writeErrorKey, type ModuleListResponse } from "../../lib/api";
import { cellText, unitLabel, valueLabel } from "../../lib/labels";
import { parseBahtInput } from "../../lib/money";
import { useI18n } from "../../lib/i18n";
import { isNativeMobileShell } from "../../lib/platform";
import { useTheme } from "../../lib/theme";
import { SharedDomainPage, type ColumnDef } from "../SharedDomainPage";

const Approvers = lazy(() => import("./Approvers"));
const LeaveQuotas = lazy(() => import("./LeaveQuotas"));

const stockText = (value: unknown) => typeof value === "string" && value.trim() ? value : "";

// Every organisation starts with this English-named warehouse.
const warehouseName = (name: unknown, th: boolean) => th && name === "Main warehouse" ? "คลังหลัก" : stockText(name);

export function InventoryPage() {
  const th = useI18n().locale === "th";
  const missing = th ? "ไม่ระบุในรายการนี้" : "Not provided in this list";
  const columns: ColumnDef[] = [
    { key: "sku", label: "SKU", render: row => stockText(row.sku) || "—" },
    { key: "name", label: "Item", render: row => <span className="block sm:min-w-36">{stockText(row.name) || "—"}</span> },
    { key: "qty_on_hand", label: "On Hand" },
    {
      key: "warehouse_code",
      label: "Warehouse",
      render: row => {
        const code = stockText(row.warehouse_code);
        const name = warehouseName(row.warehouse_name, th);
        return code && name && name !== code ? `${name} (${code})` : name || code || "—";
      },
    },
    {
      key: "status",
      label: "Status",
      render: row => {
        if (!row.expired && !row.near_expiry && !row.under_reorder) return "—";
        return (
          <span className="inline-flex flex-wrap gap-1">
            {row.expired ? (
              <span className="cl-badge" data-testid="inventory-expired" style={{ borderColor: "var(--ring)", whiteSpace: "normal" }}>
                {th ? "หมดอายุแล้ว" : "Expired"}
              </span>
            ) : null}
            {row.near_expiry ? (
              <span className="cl-badge" data-testid="inventory-near-expiry" style={{ borderColor: "var(--warn)", whiteSpace: "normal" }}>
                {th ? "ใกล้หมดอายุ" : "Near expiry"}
              </span>
            ) : null}
            {row.under_reorder ? (
              <span className="cl-badge" data-testid="inventory-under-reorder" style={{ borderColor: "var(--warn)", whiteSpace: "normal" }}>
                {th ? "ต่ำกว่าจุดสั่งซื้อ" : "Below reorder"}
              </span>
            ) : null}
          </span>
        );
      },
    },
  ];
  return (
    <SharedDomainPage
      routeKey="inventory"
      endpoint="/api/v2/ops/inventory"
      columns={columns}
      recordHeading={th ? "รายละเอียดสินค้าคงคลัง" : "Inventory details"}
      recordColumns={row => [
        ...columns,
        { key: "unit", label: "Unit", render: () => missing },
        {
          key: "reorder_min",
          label: th ? "จุดสั่งซื้อ" : "Reorder point",
          render: () => row.under_reorder
            ? th ? "ยอดคงเหลือต่ำกว่าจำนวนขั้นต่ำของคลังนี้ รายการนี้ไม่ระบุจำนวนขั้นต่ำ"
              : "Stock is below this warehouse’s minimum. This list does not include the minimum quantity."
            : missing,
        },
      ]}
    >
      <p className="cl-page-sub">
        {th ? "รายการนี้ไม่ระบุหน่วยนับหรือจำนวนที่เป็นจุดสั่งซื้อ" : "This list does not include count units or reorder points."}
      </p>
    </SharedDomainPage>
  );
}

const emptyProduct = { sku: "", name: "", unit: "", unit_price_baht: "" };

function productTextError(raw: string, limit: number, th: boolean, required = false) {
  // Match rpcutil.CleanText's Unicode whitespace and rune count, not UTF-16 length.
  const text = raw.replace(/\p{White_Space}+/gu, (space, offset) =>
    offset === 0 || offset + space.length === raw.length ? "" : space,
  );
  if (required && !text) return th ? "กรุณาระบุชื่อสินค้าหรือบริการ" : "Enter a product or service name.";
  if ([...text].length > limit) return th ? `กรอกได้ไม่เกิน ${limit} อักขระ` : `Use at most ${limit} characters.`;
  if (/[\x00-\x1f\x7f]/.test(text)) return th ? "กรุณาลบอักขระควบคุม" : "Remove control characters.";
  return null;
}

function productPriceSatang(raw: string) {
  const amount = raw.trim();
  if (!amount) return 0;
  // parseBahtInput strips separators, so check their positions before conversion.
  if (!/^(?:฿\s*)?(?:\d+|\d{1,3}(?:,\d{3})+)(?:\.\d{1,2})?$/.test(amount)) return null;
  return parseBahtInput(amount);
}

export function ProductsPage() {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const queryClient = useQueryClient();
  const { pushToast } = useToast();
  const formId = useId();
  const [draft, setDraft] = useState(emptyProduct);
  const [submitted, setSubmitted] = useState(false);
  const saving = useRef(false);
  const satang = productPriceSatang(draft.unit_price_baht);
  const fields = [
    {
      key: "sku", label: t("skuPlaceholder"),
      hint: th ? "ไม่บังคับ · ไม่เกิน 80 อักขระ" : "Optional · Up to 80 characters",
      error: productTextError(draft.sku, 80, th),
    },
    {
      key: "name", label: t("productNamePlaceholder"),
      hint: th ? "จำเป็น · ไม่เกิน 200 อักขระ" : "Required · Up to 200 characters",
      error: productTextError(draft.name, 200, th, true),
    },
    {
      key: "unit", label: th ? "หน่วย" : "Unit",
      hint: th ? "เว้นว่างใช้ “ชิ้น” · ไม่เกิน 40 อักขระ" : "Defaults to piece · Up to 40 characters",
      error: productTextError(draft.unit, 40, th),
    },
    {
      key: "unit_price_baht", label: t("priceBahtPlaceholder"),
      hint: th ? "เว้นว่างใช้ 0.00 บาท · ทศนิยมไม่เกิน 2 ตำแหน่ง" : "Defaults to 0.00 baht · Up to 2 decimals",
      error: satang === null ? (th
        ? "กรอกราคา 0 ถึง 90,071,992,547,409.91 บาท เช่น 1,250.50"
        : "Enter 0 to 90,071,992,547,409.91 baht, e.g. 1,250.50.") : null,
    },
  ] as const;

  const createProduct = useMutation({
    mutationFn: (price: number) =>
      fetchJSON<{ item: Record<string, unknown> }>("/api/v2/ops/products", {
        method: "POST",
        body: JSON.stringify({
          sku: draft.sku,
          name: draft.name,
          unit: draft.unit, // empty: the server stores "piece", listed as ชิ้น
          unit_price_satang: price,
        }),
      }),
    onSuccess: () => {
      setDraft(emptyProduct);
      setSubmitted(false);
      pushToast(t("savedSuccess"), "success");
      void queryClient.invalidateQueries({ queryKey: ["module", "/api/v2/ops/products"] });
    },
    onSettled: () => { saving.current = false; },
  });

  const handleSubmit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (saving.current || createProduct.isPending) return;
    const invalid = fields.find(field => field.error);
    if (invalid) {
      setSubmitted(true);
      const input = e.currentTarget.elements.namedItem(invalid.key);
      if (input instanceof HTMLElement) input.focus();
      return;
    }
    if (satang !== null) {
      saving.current = true;
      createProduct.mutate(satang);
    }
  };

  return (
    <SharedDomainPage
      routeKey="products"
      endpoint="/api/v2/ops/products"
      recordHeading={th ? "รายละเอียดสินค้า" : "Product details"}
      archive={{ module: "products", adminOnly: true, label: (row) => [row.sku, row.name].filter(Boolean).join(" ") }}
      columns={[
        { key: "sku", label: "SKU" },
        { key: "name", label: "Product" },
        { key: "unit", label: "Unit", render: (row) => unitLabel(row.unit, locale) },
        { key: "unit_price_baht", label: t("priceBahtPlaceholder"), satangFormattedKey: "unit_price_baht" },
      ]}
    >
      <Can module="products" action="create">
        <form className="cl-card mt-3" aria-label={t("addProduct")} noValidate onSubmit={handleSubmit}>
          <div className="cl-grid">
            {fields.map(({ key, label, hint, error }) => {
              const id = `${formId}-${key}`;
              const invalid = submitted && !!error;
              const price = key === "unit_price_baht";
              return (
                <div key={key} className="flex min-w-0 flex-col gap-1">
                  <label htmlFor={id} className="font-semibold">{label}</label>
                  <input
                    id={id}
                    name={key}
                    className={price ? "cl-input tabular-nums" : "cl-input"}
                    style={{ minWidth: 0 }}
                    inputMode={price ? "decimal" : undefined}
                    required={key === "name"}
                    aria-invalid={invalid || undefined}
                    aria-describedby={invalid ? `${id}-hint ${id}-error` : `${id}-hint`}
                    readOnly={createProduct.isPending}
                    value={draft[key]}
                    onChange={e => {
                      if (saving.current) return;
                      if (createProduct.isError) createProduct.reset();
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
            <button
              type="submit"
              className="cl-btn cl-btn-primary"
              aria-disabled={createProduct.isPending}
              aria-busy={createProduct.isPending}
            >
              {createProduct.isPending ? (th ? "กำลังบันทึก…" : "Saving…") : t("addProduct")}
            </button>
            {createProduct.isError ? <span className="cl-page-sub" role="alert">{t(writeErrorKey(createProduct.error))}</span> : null}
          </div>
        </form>
      </Can>
    </SharedDomainPage>
  );
}

// The store reports stock against active reorder maxima, which can exceed 100%.
function warehouseCapacity(value: unknown, th: boolean) {
  const raw = typeof value === "string" ? value.trim() : value;
  if (raw == null || raw === "") return { text: th ? "ไม่ระบุ" : "Not provided" };
  const pct = typeof raw === "string" && /^\d+(?:\.\d+)?$/.test(raw) ? Number(raw) : raw;
  if (typeof pct !== "number" || !Number.isFinite(pct) || pct < 0) {
    return { text: th ? "ข้อมูลไม่ถูกต้อง" : "Invalid value" };
  }
  return { text: `${pct}%`, pct };
}

export function WarehousePage() {
  const { ready } = useAuthSession();
  const th = useI18n().locale === "th";
  const endpoint = "/api/v2/ops/warehouse";
  // Observe the shared list without starting a second read or showing cached cards after a failed refresh.
  const { data, isSuccess } = useQuery({
    queryKey: ["module", endpoint],
    queryFn: () => fetchJSON<ModuleListResponse>(endpoint),
    enabled: false,
    staleTime: 30_000,
    retry: false,
  });
  const rows = ready && isSuccess && Array.isArray(data?.items) ? data.items : [];
  const locationLabel = th ? "เมืองหรือที่อยู่" : "City or address";
  const capacityLabel = th ? "สต็อกเทียบเกณฑ์สูงสุด" : "Stock vs. maximum";
  const location = (city: unknown) => {
    if (city != null && typeof city !== "string") return th ? "ข้อมูลไม่ถูกต้อง" : "Invalid value";
    return stockText(city) || (th ? "ไม่ระบุ" : "Not provided");
  };
  const columns: ColumnDef[] = [
    { key: "code", label: "Code", render: row => stockText(row.code) || "—" },
    { key: "name", label: "Warehouse", render: row => warehouseName(row.name, th) || "—" },
    { key: "city", label: locationLabel, render: row => location(row.city) },
    { key: "capacity_pct", label: capacityLabel, render: row => warehouseCapacity(row.capacity_pct, th).text },
  ];

  return (
    <SharedDomainPage
      routeKey="warehouse"
      endpoint={endpoint}
      columns={columns}
      recordHeading={th ? "รายละเอียดคลังสินค้า" : "Warehouse details"}
      recordColumns={() => columns}
    >
      {rows.length > 0 ? (
        <div className="cl-grid" style={{ marginTop: 12 }}>
          {rows.map((w, idx) => {
            const { text, pct } = warehouseCapacity(w.capacity_pct, th);
            return (
              <article key={String(w.id ?? idx)} className="cl-card min-w-0 space-y-2">
                <div className="flex items-center justify-between gap-2 text-sm">
                  <span className="min-w-0 font-bold tabular-nums">{stockText(w.code) || "—"}</span>
                  <WarehouseIcon className="shrink-0" size={16} aria-hidden />
                </div>
                <h2 className="font-semibold">{warehouseName(w.name, th) || "—"}</h2>
                <p className="text-sm">{locationLabel} {location(w.city)}</p>
                <p className="text-sm tabular-nums">{capacityLabel} {text}</p>
                {pct !== undefined ? (
                  <div className="cl-meter-track" aria-hidden="true">
                    <div className="cl-meter-fill" style={{ width: `${Math.min(pct, 100)}%` }} />
                  </div>
                ) : null}
              </article>
            );
          })}
        </div>
      ) : null}
    </SharedDomainPage>
  );
}

export function RequisitionsPage() {
  const { routeTitle } = useI18n();
  return <section className="space-y-3">
    <h1 className="cl-page-title" data-testid="page-title">{routeTitle("requisitions")}</h1>
    <ProcurementApprovals />
  </section>;
}

export function HrPage() {
  const { locale } = useI18n();
  const access = useAccess();
  const { session } = useAuthSession();
  const scope = JSON.stringify([session?.org_id, session?.user_id, session?.session_id, session?.operating_site,
    session?.role, session?.roles, session?.permissions, session?.allowed_sites, session?.allowed_departments]);
  const endpoint = "/api/v2/ops/hr";
  const settingsKey = ["module", endpoint, scope, "settings"];
  const th = locale === "th";
  const columns = [
    { key: "employee_code", label: "Code" },
    { key: "full_name", label: "Name" },
    { key: "home_branch", label: "Branch" },
    { key: "department", label: "Department" },
    { key: "title", label: "Title" },
    { key: "hire_date", label: "Hired" },
  ];

  return (
    <SharedDomainPage
      key={scope}
      recordScope={scope}
      routeKey="hr"
      endpoint={endpoint}
      columns={columns}
      recordHeading={th ? "รายละเอียดบุคลากร" : "Personnel details"}
      recordColumns={() => columns}
    >
      {access.can("hr", "edit") && <Suspense fallback={null}>
        <Approvers settingsKey={settingsKey} /><LeaveQuotas settingsKey={settingsKey} />
      </Suspense>}
      <div className="cl-card cl-row" style={{ marginTop: 12 }}>
        <ShieldCheck size={16} />
        <span className="text-xs font-semibold">
          {th
            ? "การคุ้มครองข้อมูลส่วนบุคคล: เลขบัตรประชาชน บัญชีธนาคาร และเลขผู้เสียภาษีถูกตัดออกโดยเซิร์ฟเวอร์"
            : "Privacy protection: national ID, bank account and tax ID numbers are removed by the server."}
        </span>
      </div>
    </SharedDomainPage>
  );
}

export function PayrollPage() {
  const { locale } = useI18n();
  const { session } = useAuthSession();
  // A run ID can recur in another workspace. Reset both the dialog and its query together.
  const scope = JSON.stringify([session?.org_id, session?.user_id, session?.session_id, session?.operating_site,
    session?.role, session?.roles, session?.permissions, session?.allowed_sites, session?.allowed_departments]);
  const th = locale === "th";
  const run: ColumnDef[] = [
    {
      key: "period", label: "Period",
      render: ({ period }) => typeof period === "string" && /^[1-9]\d{3}-(0[1-9]|1[0-2])(-01)?$/.test(period)
        ? cellText("period", period, locale) : "—",
    },
    {
      key: "headcount", label: "Headcount",
      render: ({ headcount }) => typeof headcount === "number" && Number.isSafeInteger(headcount) && headcount >= 0
        ? String(headcount) : "—",
    },
    {
      key: "status", label: "Status",
      render: ({ status }) => typeof status === "string" && ["draft", "approved", "posted", "ready"].includes(status)
        ? valueLabel(status, locale) : "—",
    },
  ];
  const amount = (key: "gross_baht" | "wht_baht" | "net_baht", label: string): ColumnDef => ({
    key, label, satangFormattedKey: key,
    render: row => {
      // Group the server's fixed decimal string directly. A missing total must stay distinct from zero.
      const raw = row[key];
      const match = typeof raw === "string" && /^(-?)(0|[1-9]\d{0,16})\.(\d{2})$/.exec(raw);
      if (!match) return "—";
      const [, sign, whole, fraction] = match;
      return `${sign}฿${whole.replace(/\B(?=(\d{3})+(?!\d))/g, ",")}.${fraction}`;
    },
  });
  const net = amount("net_baht", "Net Payout");
  const review: ColumnDef = {
    key: "review", label: th ? "ตรวจสอบร่าง" : "Draft review",
    render: () => th
      ? "ตรวจสอบงวดและจำนวนคน แล้วเทียบยอดเงินกับข้อมูลของงวดนี้ หากพบข้อผิดพลาด ให้แจ้งผู้ดูแลเงินเดือน"
      : "Check the period and headcount, then compare the totals with your records for this period. Report discrepancies to the payroll team.",
  };
  return (
    <SharedDomainPage
      key={scope}
      recordScope={scope}
      routeKey="payroll"
      endpoint="/api/v2/ops/payroll"
      columns={[...run, net]}
      recordHeading={th ? "สรุปงวดเงินเดือน" : "Payroll run summary"}
      recordColumns={row => [
        ...run,
        amount("gross_baht", th ? "รายได้รวมก่อนหัก" : "Gross pay"),
        amount("wht_baht", th ? "ภาษีหัก ณ ที่จ่าย" : "Withholding tax"),
        net,
        ...(row.status === "draft" ? [review] : []),
      ]}
    />
  );
}

export function SettingsPage() {
  const { locale, toggleLocale, routeTitle, t } = useI18n();
  const th = locale === "th";
  const { ready, signOut } = useAuthSession();
  const access = useAccess();
  const { resolvedTheme, setPreference: setThemePreference } = useTheme();
  const { pushToast } = useToast();
  const queryClient = useQueryClient();

  const [companyName, setCompanyName] = useState("");
  const [nameEdited, setNameEdited] = useState(false);
  const [pendingLogoBase64, setPendingLogoBase64] = useState<string | null>(null);
  const [readingLogo, setReadingLogo] = useState(false);
  const logoRead = useRef<AbortController | null>(null);
  useLayoutEffect(() => () => logoRead.current?.abort(), []);

  const brandQuery = useQuery({
    queryKey: ["workspace", "brand"],
    queryFn: fetchWorkspaceBrand,
    enabled: ready,
    staleTime: 30_000,
    retry: false,
  });

  useEffect(() => {
    if (brandQuery.data?.org_name && !nameEdited) {
      setCompanyName(brandQuery.data.org_name);
    }
  }, [brandQuery.data?.org_name, nameEdited]);

  const aiStatusQuery = useQuery({
    queryKey: ["ai", "status"],
    queryFn: fetchAIStatus,
    enabled: ready,
    staleTime: 20_000,
    retry: false,
  });

  const saveBrandMutation = useMutation({
    retry: false,
    mutationFn: async (payload: { name?: string; logo_base64?: string; clear_logo?: boolean }) => {
      const res = await workspaceFetch("/api/v2/workspace/brand", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      const body = (await res.json().catch(() => ({}))) as WorkspaceBrand & { message?: string; error?: string };
      if (!res.ok) {
        const review = fileReviewCode(body);
        if (review) throw new AttachmentRejected(review);
        throw new Error(body.message || "Failed to update company brand");
      }
      return body;
    },
    onSuccess: (updated) => {
      setNameEdited(false);
      setPendingLogoBase64(null);
      setCompanyName(updated.org_name || "");
      queryClient.setQueryData(["workspace", "brand"], updated);
      void queryClient.invalidateQueries({ queryKey: ["workspace", "brand"] });
      pushToast(t("savedSuccess"), "success");
    },
    onError: (err: Error) => {
      pushToast(err instanceof AttachmentRejected ? attachmentErrorText(err, th) : err.message, "error");
    },
  });

  const handleLogoFileChange = async (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.currentTarget.files?.[0];
    e.currentTarget.value = "";
    if (!file || !canEditBrand || saveBrandMutation.isPending) return;
    const captured = e.currentTarget.capture === "environment";
    logoRead.current?.abort();
    const task = new AbortController();
    logoRead.current = task;
    setReadingLogo(true);
    try {
      if (file.size > 20 * 1024 * 1024) throw new AttachmentRejected("file_too_large");
      let direct = false;
      if (!captured && file.size <= 3 * 1024 * 1024 && file.type === "image/png" && /\.png$/i.test(file.name)) {
        // Preserve transparent logos that fit raster.Validate. PNG stores width and height in IHDR.
        const header = new DataView(await file.slice(16, 24).arrayBuffer());
        task.signal.throwIfAborted();
        if (header.byteLength === 8) {
          const width = header.getUint32(0), height = header.getUint32(4);
          direct = width > 0 && height > 0 && width <= 2400 && height <= 2400 && width * height <= 4_000_000;
        }
      }
      const photo = direct ? file : await prepareCameraPhoto(file, task.signal);
      const reader = new FileReader();
      const url = await new Promise<string>((resolve, reject) => {
        reader.onload = () => typeof reader.result === "string" ? resolve(reader.result) : reject();
        reader.onerror = reader.onabort = () => reject();
        reader.readAsDataURL(photo);
      });
      if (!task.signal.aborted) setPendingLogoBase64(url);
    } catch (error) {
      if (!task.signal.aborted) pushToast(error instanceof AttachmentRejected ? attachmentErrorText(error, th) : t("logoFormatHint"), "error");
    } finally {
      if (!task.signal.aborted) setReadingLogo(false);
    }
  };

  const handleBrandSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (!canEditBrand || readingLogo || saveBrandMutation.isPending) return;
    saveBrandMutation.mutate({
      name: companyName.trim(),
      logo_base64: pendingLogoBase64 ?? "",
    });
  };

  const aiStatus = aiStatusQuery.data;
  const brand = brandQuery.data;
  const effectiveOrgName = companyName.trim() || brand?.org_name || "obserp Workspace";
  const previewLogoUrl = pendingLogoBase64 || (brand?.has_logo ? brand.logo_url : undefined);
  const canEditBrand = brand?.can_edit === true;
  const mobileExecutive = isNativeMobileShell();

  const brandCard = (
    <form
      className="cl-brand-editor space-y-3"
      data-testid="company-brand-card"
      onSubmit={handleBrandSubmit}
    >
      {!mobileExecutive ? <p className="cl-page-sub text-xs">{t("companyBrandCardSub")}</p> : null}
      {brand?.role ? <span className="cl-badge">{valueLabel(brand.role, locale)}</span> : null}

      <div className="cl-brand-preview-row">
        <CompanyLogoBadge
          orgName={effectiveOrgName}
          logoUrl={previewLogoUrl}
          size="lg"
          testId="settings-company-logo"
        />
        <div className="cl-auth-field flex-1">
          <label htmlFor="company-name-input" className="cl-auth-label">
            {t("companyNameLabel")}
          </label>
          <input
            id="company-name-input"
            type="text"
            className="cl-input"
            value={companyName}
            disabled={!canEditBrand}
            onChange={(e) => {
              setNameEdited(true);
              setCompanyName(e.target.value);
            }}
            maxLength={100}
          />
        </div>
      </div>

      {canEditBrand ? (
        <div className="cl-row">
          <label className="cl-btn cl-brand-upload-label">
            <Upload size={14} aria-hidden />
            <span>{t("uploadLogoLabel")}</span>
            <input
              type="file"
              accept={PHOTO_ACCEPT}
              disabled={saveBrandMutation.isPending}
              className="cl-sr-input"
              data-testid="company-logo-input"
              onChange={e => void handleLogoFileChange(e)}
            />
          </label>
          <label className="cl-btn cl-brand-upload-label">
            <Camera size={14} aria-hidden />
            {th ? "ถ่ายรูป" : "Take photo"}
            <input type="file" accept="image/*" capture="environment" className="cl-sr-input" data-testid="company-logo-camera"
              disabled={saveBrandMutation.isPending} onChange={e => void handleLogoFileChange(e)} />
          </label>
          <button
            type="submit"
            className="cl-btn cl-btn-primary"
            data-testid="company-brand-save"
            disabled={readingLogo || saveBrandMutation.isPending}
          >
            {readingLogo ? (th ? "กำลังเตรียมภาพ…" : "Preparing photo…") : t("saveBrand")}
          </button>
          {(brand?.has_logo || pendingLogoBase64) ? (
            <button
              type="button"
              className="cl-btn"
              data-testid="company-logo-clear"
              disabled={readingLogo || saveBrandMutation.isPending}
              onClick={() => {
                setPendingLogoBase64(null);
                if (brand?.has_logo) {
                  saveBrandMutation.mutate({ clear_logo: true });
                }
              }}
            >
              <Trash2 size={14} aria-hidden />
              <span>{t("removeLogo")}</span>
            </button>
          ) : null}
        </div>
      ) : null}
      {canEditBrand && <p className="cl-page-sub text-xs">{th
        ? "รูปจากกล้องและ HEIC ขนาดไม่เกิน 20 MiB จะแปลงก่อนบันทึก โลโก้ไม่เกิน 3 MiB และ 2,400 พิกเซล"
        : "Camera images and HEIC files up to 20 MiB will be converted. The saved logo must fit 3 MiB and 2,400 pixels."}</p>}
    </form>
  );

  return (
    <section aria-labelledby="title-settings" className="cl-settings space-y-4">
      <h1 id="title-settings" className="cl-page-title" data-testid="page-title">{routeTitle("settings")}</h1>
      <div className="cl-settings-group">
        <button type="button" className="cl-settings-row" onClick={toggleLocale}>
          <Languages size={20} aria-hidden />
          <span>{t("switchLanguage")}{th ? "ทันที" : " now"}</span>
          <span className="cl-page-sub" aria-hidden>{th ? "ไทย" : "English"}</span>
        </button>
        <details>
          <summary className="cl-settings-row">
            {resolvedTheme === "light" ? <Sun size={20} aria-hidden /> : <Moon size={20} aria-hidden />}
            <span>{th ? "เลือกธีมสี" : "Choose theme"}</span>
            <span className="cl-page-sub">{resolvedTheme === "light" ? (th ? "สว่าง" : "Light") : (th ? "มืด" : "Dark")}</span>
            <ChevronRight size={17} aria-hidden />
          </summary>
          <div className="cl-settings-body cl-row" role="group" aria-label={th ? "ธีมสี" : "Appearance"}>
            {(["light", "dark"] as const).map(theme => (
              <button key={theme} type="button" className={`cl-btn${resolvedTheme === theme ? " cl-btn-primary" : ""}`}
                data-testid={`theme-pref-${theme}`} aria-pressed={resolvedTheme === theme} onClick={() => setThemePreference(theme)}>
                {theme === "light" ? (th ? "สว่าง" : "Light") : (th ? "มืด" : "Dark")}
              </button>
            ))}
          </div>
        </details>
      </div>

      <div className="cl-settings-group" data-testid="settings-workspace">
        <AiTeamPanel th={th} />
        <details>
          <summary className="cl-settings-row">
            <Building2 size={20} aria-hidden /><span>{t("companyBrandCardTitle")}</span><ChevronRight size={17} aria-hidden />
          </summary>
          <div className="cl-settings-body">{brandCard}</div>
        </details>
        <details>
          <summary className="cl-settings-row">
            <Cpu size={20} aria-hidden /><span>{th ? "โมเดล AI" : "AI models"}</span>
            <span className="cl-page-sub">{localModelLabel(aiStatus)}</span><ChevronRight size={17} aria-hidden />
          </summary>
          <div className="cl-settings-body"><LocalAIHubCard th={th} aiStatus={aiStatus} ready={ready} /></div>
        </details>
        <details id="connect" open={typeof window !== "undefined" && window.location?.hash === "#connect"} data-testid="settings-connect">
          <summary className="cl-settings-row">
            <Smartphone size={20} aria-hidden /><span>{th ? "มือถือและเครือข่าย" : "Phone and network"}</span><ChevronRight size={17} aria-hidden />
          </summary>
          <div className="cl-settings-body space-y-3">
            {mobileExecutive ? <AiServerLinkRow /> : null}
            <TailscaleConnectionCard />
          </div>
        </details>
        {access.canPath("/crm") ? (
          <Link to="/crm" search={{ tab: "channels" }} className="cl-settings-row">
            <MessageSquare size={20} aria-hidden /><span>{th ? "ช่องทางลูกค้า (Facebook และ Instagram)" : "Customer channels (Meta)"}</span>
            <ChevronRight size={17} aria-hidden />
          </Link>
        ) : null}
      </div>

      {!mobileExecutive ? <SharedDomainPage routeKey="settings" endpoint="/api/v2/ops/settings" omitHeader columns={[]} /> : null}
      <button type="button" className="cl-settings-logout" data-testid="settings-logout" onClick={() => void signOut()}>
        <LogOut size={20} aria-hidden />{t("signOut")}
      </button>
    </section>
  );
}

function LocalAIHubCard({
  th,
  aiStatus,
  ready,
}: {
  th: boolean;
  aiStatus: AIStatusResponse | undefined;
  ready: boolean;
}) {
  const { pushToast } = useToast();
  const queryClient = useQueryClient();
  const [customRepo, setCustomRepo] = useState("");
  const [customFile, setCustomFile] = useState("");
  const [customProvider, setCustomProvider] = useState<"llamacpp" | "mlx">("llamacpp");

  const modelsQuery = useQuery({
    queryKey: ["ai", "models"],
    queryFn: fetchAIModels,
    enabled: ready,
    staleTime: 5_000,
    refetchInterval: (q) => {
      const jobs = q.state.data?.downloads ?? [];
      return jobs.some((j) => j.status === "downloading" || j.status === "verifying") ? 1500 : false;
    },
    retry: false,
  });

  const refreshAI = () => {
    void queryClient.invalidateQueries({ queryKey: ["ai", "models"] });
    void queryClient.invalidateQueries({ queryKey: ["ai", "status"] });
  };

  const pullMutation = useMutation({
    mutationFn: pullHFModel,
    onSuccess: (res) => {
      pushToast(th ? `เริ่มดาวน์โหลด ${res.job.id} จาก Hugging Face แล้ว` : `Downloading ${res.job.id} from Hugging Face`, "success");
      refreshAI();
    },
    onError: (err: Error) => pushToast(err.message, "error"),
  });

  const startMutation = useMutation({
    mutationFn: startAIRuntime,
    onSuccess: (res) => {
      pushToast(th ? `เปิด ${res.provider} (${res.model_id}) บน ${res.origin} แล้ว` : `Started ${res.provider} (${res.model_id})`, "success");
      refreshAI();
    },
    onError: (err: Error) => pushToast(err.message, "error"),
  });

  const stopMutation = useMutation({
    mutationFn: stopAIRuntime,
    onSuccess: () => {
      pushToast(th ? "หยุดรันไทม์ AI ภายในเครื่องแล้ว" : "Stopped local AI runtime", "success");
      refreshAI();
    },
    onError: (err: Error) => pushToast(err.message, "error"),
  });

  const deleteMutation = useMutation({
    mutationFn: deleteLocalModel,
    onSuccess: () => {
      pushToast(th ? "ลบไฟล์โมเดลแล้ว" : "Removed model files", "success");
      refreshAI();
    },
    onError: (err: Error) => pushToast(err.message, "error"),
  });

  const hub = modelsQuery.data;
  const runtimes = hub?.runtimes ?? aiStatus?.runtimes;
  const providerName = localAIProviderName(aiStatus?.provider);
  // A phone running its own daemon has no llama-server/mlx_lm.server: models live on the desktop.
  const standaloneMobile = Boolean(hub?.mobile_mode);
  const canManage = Boolean(hub?.can_manage) && !standaloneMobile && !runtimes?.direct_mlx_only;
  const pendingJobs = (hub?.downloads ?? []).filter((d) => d.status !== "ready");
  const { t } = useI18n();

  if (runtimes?.direct_mlx_only) {
    return (
      <section className="cl-card space-y-3" data-testid="local-ai-hub-card">
        <h3>{th ? "โมเดล MLX ในเครื่อง" : "Installed MLX models"}</h3>
        {aiStatus?.models?.map((m) => <div key={m.name}>{m.name}{m.name === aiStatus.default_model ? (th ? " · ค่าเริ่มต้น" : " · Default") : ""}</div>)}
        {modelsQuery.isError && <p role="alert">{t(readErrorKey(modelsQuery.error))}</p>}
        {aiStatus?.reason === "local_models_disabled" ? (
          <p className="cl-page-sub">{th ? "โปรไฟล์นี้ปิด AI ในเครื่อง ผู้ดูแลเปิดได้ด้วยคำสั่ง" : "Local inference is disabled for this profile. An operator can enable it with"} <code>obserp-cli configure-local-models on</code> {th ? "แล้วเริ่มแอปใหม่" : "and restart the app."}</p>
        ) : <p className="cl-page-sub">{th ? "เลือกโมเดลได้ที่ ถาม AI › ตั้งค่าขั้นสูง (ผู้ดูแลระบบ)" : "Pick a model in Ask AI › Advanced (administrators)."}</p>}
      </section>
    );
  }

  return (
    <div className="cl-card space-y-3" data-testid="local-ai-hub-card">
      <div className="cl-row justify-between">
        <strong className="flex items-center gap-2 text-sm">
          <Bot size={15} />
          {th ? "AI ในเครื่อง (llama.cpp Metal GGUF / MLX + Hugging Face)" : "Local AI Runtimes (llama.cpp GGUF / MLX) & Hugging Face"}
        </strong>
        <span className="cl-badge tabular-nums" data-testid="local-ai-provider-badge">
          {aiStatus?.available ? `${providerName} · ${aiStatus.origin}` : th ? "ออฟไลน์" : "Offline"}
        </span>
      </div>

      {standaloneMobile ? (
        <div className="cl-auth-alert text-xs" data-testid="local-ai-mobile-notice">
          {th
            ? "อุปกรณ์นี้รันโมเดล AI เองไม่ได้ ให้ติดตั้งและเปิดโมเดลบน obserp เดสก์ท็อป แล้วเชื่อมต่อผ่าน Tailscale (ตั้งค่า → มือถือและเครือข่าย)"
            : "This device cannot run AI models itself. Install and start models on your desktop obserp, then connect to it over Tailscale (Settings → Phone and network)."}
        </div>
      ) : isNativeMobileShell() && hub ? (
        <div className="cl-page-sub text-xs" data-testid="local-ai-remote-notice">
          {th
            ? "คุณกำลังจัดการโมเดลบนเซิร์ฟเวอร์เดสก์ท็อปผ่าน Tailscale การดาวน์โหลดและรันไทม์ทำงานบนเครื่องนั้น"
            : "You are managing models on the desktop server over Tailscale. Downloads and runtimes run on that machine."}
        </div>
      ) : null}

      {modelsQuery.isError ? (
        <div className="cl-auth-alert cl-row justify-between text-xs" role="alert" data-testid="local-ai-hub-error">
          <span>{t(readErrorKey(modelsQuery.error))}</span>
          <button type="button" className="cl-btn text-xs" onClick={() => void modelsQuery.refetch()}>
            {th ? "ลองใหม่" : "Retry"}
          </button>
        </div>
      ) : !hub && ready ? (
        <div className="cl-page-sub text-xs" role="status" data-testid="local-ai-hub-loading">
          {th ? "กำลังโหลดรายการโมเดล…" : "Loading model catalog…"}
        </div>
      ) : null}

      {hub && !hub.can_manage && !standaloneMobile ? (
        <div className="cl-auth-alert text-xs" data-testid="local-ai-permission-notice">
          {th
            ? "เฉพาะ Owner หรือ Admin เท่านั้นที่ดาวน์โหลด เปิด หรือลบโมเดล AI ในเครื่องได้ โปรดติดต่อเจ้าของเวิร์กสเปซ"
            : "Only an Owner or Admin can download, start or remove local AI models. Ask a workspace owner."}
        </div>
      ) : null}

      <div className="flex flex-wrap gap-1.5 text-xs">
        <span className="cl-badge">
          llama.cpp Metal (GGUF): {runtimes?.llamacpp_installed ? (th ? "พร้อม" : "Ready") : (th ? "ยังไม่ติดตั้ง" : "Missing")}
        </span>
        {runtimes?.mlx_supported ? (
          <span className="cl-badge">
            macOS MLX: {runtimes?.mlx_installed ? (th ? "พร้อม" : "Ready") : (th ? "ติดตั้ง mlx-lm ได้" : "Optional (mlx-lm)")}
          </span>
        ) : null}
        {runtimes?.managed_active ? (
          <button
            type="button"
            className="cl-btn text-xs"
            disabled={stopMutation.isPending}
            onClick={() => stopMutation.mutate()}
          >
            <Square size={12} aria-hidden />
            {th ? `หยุด ${runtimes.managed_provider} (${runtimes.managed_model_id})` : `Stop ${runtimes.managed_model_id}`}
          </button>
        ) : null}
      </div>

      {aiStatus?.models?.length ? (
        <div className="space-y-1.5" data-testid="active-local-models-list">
          <div className="text-xs font-semibold">
            {th ? "โมเดลในเครื่องที่พร้อมใช้" : "Available Local Models"}
          </div>
          {aiStatus.models.map((m) => {
            const isDefault = aiStatus.default_model === m.name;
            const sizeGB = m.size > 0 ? ` · ${(m.size / (1024 * 1024 * 1024)).toFixed(1)} GB` : "";
            const meta = [m.parameter_size, m.quantization].filter(Boolean).join(" · ");
            return (
              <div key={m.name} className="cl-row justify-between rounded border border-[var(--border)] px-2.5 py-1.5 text-xs">
                <div className="font-semibold tabular-nums">
                  {m.name}{" "}
                  {isDefault ? (
                    <span className="cl-badge" style={{ borderColor: "var(--ok)", color: "var(--ok)" }}>
                      {th ? "ค่าเริ่มต้น" : "Default"}
                    </span>
                  ) : null}
                </div>
                <span className="cl-page-sub text-xs tabular-nums">
                  {meta}
                  {sizeGB}
                </span>
              </div>
            );
          })}
        </div>
      ) : null}

      {hub?.installed?.length ? (
        <div className="space-y-1.5">
          <div className="text-xs font-semibold">{th ? "โมเดล Hugging Face ที่ติดตั้งแล้ว" : "Installed Local Models"}</div>
          {hub.installed.map((m) => {
            const active = runtimes?.managed_active && runtimes?.managed_model_id === m.id;
            const canStart = m.provider === "llamacpp" ? Boolean(runtimes?.llamacpp_installed) : Boolean(runtimes?.mlx_installed);
            return (
              <div key={m.id} className="cl-row justify-between rounded border border-[var(--border)] px-2.5 py-1.5 text-xs">
                <div className="space-y-0.5">
                  <div className="font-semibold tabular-nums">
                    {m.id} <span className="cl-badge">{m.provider}</span>{" "}
                    <span className="text-xs opacity-75">({(m.size_bytes / (1024 * 1024 * 1024)).toFixed(2)} GB)</span>
                  </div>
                  {m.hf_repo ? <div className="cl-page-sub text-xs">{m.hf_repo}</div> : null}
                </div>
                {canManage ? (
                  <div className="cl-row">
                    {m.role !== "embedding" ? (
                      <button
                        type="button"
                        className={`cl-btn${active ? " cl-btn-primary" : ""}`}
                        disabled={!canStart || startMutation.isPending || active}
                        title={canStart ? undefined : m.provider === "mlx" ? "mlx_lm.server was not found on this machine" : "llama-server was not found on this machine"}
                        onClick={() => startMutation.mutate({ provider: m.provider, model_id: m.id })}
                      >
                        <Play size={12} aria-hidden />
                        {active
                          ? th ? "กำลังทำงาน" : "Running"
                          : startMutation.isPending && startMutation.variables?.model_id === m.id
                            ? th ? "กำลังโหลดโมเดล…" : "Loading model…"
                            : th ? "เปิดใช้งาน" : "Start"}
                      </button>
                    ) : null}
                    <button
                      type="button"
                      className="cl-btn"
                      disabled={Boolean(active) || deleteMutation.isPending}
                      onClick={() => deleteMutation.mutate(m.id)}
                      aria-label={`Delete ${m.id}`}
                    >
                      <Trash2 size={12} aria-hidden />
                    </button>
                  </div>
                ) : null}
              </div>
            );
          })}
        </div>
      ) : null}

      {hub && pendingJobs.length ? (
        <div className="space-y-1 text-xs" data-testid="local-ai-downloads">
          {pendingJobs.map((d) => {
            const st = hubItemState(d.id, hub);
            const failed = st.state === "failed";
            return (
              <div key={d.id} className="rounded border border-[var(--border)] px-2.5 py-1.5">
                <div className="cl-row justify-between">
                  <span className="font-semibold">
                    {d.id} · {failed ? (th ? "ล้มเหลว" : "failed") : th ? "กำลังดาวน์โหลด" : "downloading"}
                  </span>
                  <span className="cl-row tabular-nums">
                    {(d.bytes_downloaded / (1024 * 1024)).toFixed(1)} MB{st.pct !== null ? ` (${st.pct}%)` : ""}
                    {canManage ? (
                      <button
                        type="button"
                        className="cl-btn text-xs"
                        disabled={deleteMutation.isPending}
                        onClick={() => deleteMutation.mutate(d.id)}
                      >
                        {failed ? (th ? "ล้างไฟล์ค้าง" : "Discard") : th ? "ยกเลิก" : "Cancel"}
                      </button>
                    ) : null}
                  </span>
                </div>
                {st.error ? <div className="text-[var(--danger)]">{st.error}</div> : null}
                {failed ? (
                  <div className="cl-page-sub text-xs">
                    {th ? "กดโหลดอีกครั้งเพื่อดาวน์โหลดต่อจากจุดที่ค้าง" : "Pull again to resume from where it stopped."}
                  </div>
                ) : null}
              </div>
            );
          })}
        </div>
      ) : null}

      {hub && canManage ? (
        <div className="space-y-2 pt-1">
          <div className="text-xs font-semibold">{th ? "ดาวน์โหลดโมเดลตรงจาก Hugging Face (GGUF / MLX)" : "Hugging Face Model Catalog"}</div>
          <div className="grid gap-1.5">
            {(hub.catalog ?? []).map((item) => {
              const st = hubItemState(item.id, hub);
              const unsupportedMLX = item.provider === "mlx" && !runtimes?.mlx_supported;
              return (
                <div key={item.id} className="cl-row justify-between rounded border border-[var(--border)] px-2.5 py-1.5 text-xs">
                  <div>
                    <div className="font-medium">{item.label}</div>
                    <div className="cl-page-sub text-xs">
                      {item.hf_repo} · ~{item.est_size_gb} GB · RAM {item.min_ram_gb} GB+ · {item.license}
                    </div>
                  </div>
                  <button
                    type="button"
                    className="cl-btn"
                    disabled={st.state === "installed" || st.state === "downloading" || unsupportedMLX || pullMutation.isPending}
                    title={unsupportedMLX ? "Apple Silicon (macOS arm64) only" : st.error}
                    onClick={() => pullMutation.mutate({ catalog_id: item.id })}
                  >
                    <Download size={12} aria-hidden />
                    {st.state === "installed"
                      ? th ? "มีแล้ว" : "Installed"
                      : st.state === "downloading"
                        ? st.pct !== null ? `${st.pct}%` : th ? "กำลังโหลด…" : "Downloading…"
                        : st.state === "failed"
                          ? th ? "ลองใหม่" : "Retry"
                          : th ? "โหลด" : "Pull"}
                  </button>
                </div>
              );
            })}
          </div>
          <form
            className="cl-row pt-1"
            onSubmit={(e) => {
              e.preventDefault();
              if (!customRepo.trim()) return;
              pullMutation.mutate({
                provider: customProvider,
                hf_repo: customRepo.trim(),
                hf_file: customProvider === "llamacpp" ? customFile.trim() : undefined,
              });
            }}
          >
            <select
              className="cl-input text-xs"
              value={customProvider}
              onChange={(e) => setCustomProvider(e.target.value === "mlx" ? "mlx" : "llamacpp")}
              aria-label="Custom Hugging Face runtime"
            >
              <option value="llamacpp">llama.cpp (.gguf)</option>
              {runtimes?.mlx_supported ? <option value="mlx">macOS MLX</option> : null}
            </select>
            <input
              type="text"
              className="cl-input flex-1 text-xs"
              placeholder={aiStatus?.default_model || "Hugging Face repo"}
              value={customRepo}
              onChange={(e) => setCustomRepo(e.target.value)}
            />
            {customProvider === "llamacpp" ? (
              <input
                type="text"
                className="cl-input flex-1 text-xs"
                placeholder={aiStatus?.default_model?.endsWith(".gguf") ? aiStatus.default_model : "Filename (.gguf)"}
                value={customFile}
                onChange={(e) => setCustomFile(e.target.value)}
              />
            ) : null}
            <button type="submit" className="cl-btn cl-btn-primary text-xs" disabled={pullMutation.isPending}>
              {th ? "โหลดกำหนดเอง" : "Pull Custom"}
            </button>
          </form>
        </div>
      ) : null}
    </div>
  );
}
