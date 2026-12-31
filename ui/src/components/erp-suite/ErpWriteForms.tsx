import { useEffect, useLayoutEffect, useRef, useState, type ChangeEvent, type FormEvent, type ReactNode } from "react";
import { useMutation, useMutationState, useQueryClient, type MutationState } from "@tanstack/react-query";
import { fetchJSON, HttpError } from "../../lib/api";
import { bangkokToday } from "../../lib/invoiceStatus";
import { bahtStringToSatang } from "../../lib/money";
import { formatBaht, parseBahtToSatang, type ErpOverviewData } from "../../lib/erpSuiteApi";
import type { AccessAction } from "../../lib/access";
import { useAccess, useAuthSession } from "../AuthGate";
import { useErpTx } from "./ui";

function value(form: FormData, name: string): string {
  return String(form.get(name) ?? "").trim();
}

function satang(form: FormData, name: string): number {
  const amount = parseBahtToSatang(value(form, name));
  if (amount === null) throw new Error("Enter an amount to two decimal places or fewer.");
  return amount;
}

function ErpWriteForm({ id, label, path, payload, children, disabled, prerequisite, selectionHint, canSubmit, module, action = "create" }: {
  id: string;
  module: string;
  action?: AccessAction;
  label: string;
  path: string;
  payload: (form: FormData) => object;
  children: ReactNode;
  disabled?: boolean;
  prerequisite?: string;
  selectionHint?: string;
  canSubmit?: (form: FormData) => boolean;
}) {
  const { tx } = useErpTx();
  const cache = useQueryClient();
  const submitting = useRef(false);
  const write = useMutation({
    mutationFn: (form: FormData) => fetchJSON<{ no?: string; code?: string; entry_ref?: string; period?: string }>(
      "/api/v2/erp/" + path, { method: "POST", body: JSON.stringify(payload(form)) },
    ),
    onSuccess: () => cache.invalidateQueries({ queryKey: ["erp-suite", "overview"] }),
    onSettled: () => { submitting.current = false; },
  });
  const allowed = useAccess().can(module, action);
  const unavailable = disabled || !!prerequisite || write.isPending;
  const [mismatch, setMismatch] = useState(false);
  const hint = prerequisite || selectionHint || (mismatch && tx("ข้อมูลเปลี่ยนแปลง กรุณาเลือกจากรายการปัจจุบันอีกครั้ง", "The choices changed. Please select from the current list again."));
  const hintId = hint ? id + "-hint" : undefined;
  useEffect(() => {
    if (canSubmit && !write.isPending && write.variables && !canSubmit(write.variables)) write.reset();
  }, [canSubmit, write.isPending, write.variables, write.reset]);
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    if (canSubmit) {
      if (unavailable || submitting.current || selectionHint) return;
      if (!canSubmit(form)) return setMismatch(true);
      setMismatch(false);
      submitting.current = true;
    }
    write.mutate(form);
  };
  if (!allowed) return null;
  return (
    <details className="ex-section">
      <summary>{label}</summary>
      <form className="ex-stack" data-testid={id} onSubmit={submit} onChange={mismatch ? () => setMismatch(false) : undefined}>
        {hint && <p className="ex-sub" id={hintId} role="status">{hint}</p>}
        <fieldset className="ex-form-grid" disabled={unavailable} aria-describedby={hintId}>
          {children}
          <button className="cl-btn cl-btn-primary" type="submit" disabled={!!selectionHint} aria-describedby={hintId}>{label}</button>
        </fieldset>
      </form>
      {write.data ? (
        <p role="status">{tx("บันทึกแล้ว", "Saved")} {write.data.entry_ref ?? write.data.no ?? write.data.code ?? write.data.period}</p>
      ) : null}
      {write.isError ? <p className="ex-banner-crit" role="alert">{write.error.message}</p> : null}
    </details>
  );
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return <label className="ex-field">{label}{children}</label>;
}

const assetReference = /^[A-Za-z0-9][A-Za-z0-9._/-]{0,39}$/;
const emptyAssetDraft = { code: "", name: "", choice: "", date: "", cost: "", salvage: "0", life: "60" };

function assetSatang(raw: string) {
  const amount = raw.trim();
  if (!/^(?:\d+|[1-9]\d{0,2}(?:,\d{3})+)(?:\.\d{1,2})?$/.test(amount)) return null;
  return bahtStringToSatang(amount.replace(/,/g, ""));
}

function assetFailure(error: unknown) {
  if (!(error instanceof HttpError)) return "unknown";
  if (error.status === 401 || error.status === 403) return "permission";
  if (error.status === 409 && error.code === "duplicate_asset") return "duplicate";
  if (error.status === 422) {
    if (error.code === "period_closed") return "locked";
    if (error.code === "depreciation_period_open") return "unfinished";
    if (error.code === "nothing_to_depreciate") return "nothing";
  }
  return [400, 404, 405, 409, 422, 507].includes(error.status) ? "refused" : "unknown";
}

type AssetProps = { data: ErpOverviewData["accounting"]; asOf: string; isBusy?: boolean };
type AssetFailure = ReturnType<typeof assetFailure>;

export function FixedAssetForms(props: AssetProps) {
  const { session, ready } = useAuthSession();
  const allowed = useAccess().can("finance", "create");
  if (!ready || !session?.authenticated || !allowed) return null;
  const scope = JSON.stringify([session.org_id, session.user_id ?? session.email, session.session_id, session.operating_site]);
  return <>
    <AssetPostingForm key={scope + "-register"} {...props} scope={scope} />
    <AssetPostingForm key={scope + "-depreciate"} {...props} scope={scope} depreciation />
  </>;
}

function AssetPostingForm({ data, asOf, isBusy, scope, depreciation }: AssetProps & { scope: string; depreciation?: boolean }) {
  const { tx, locale } = useErpTx();
  const cache = useQueryClient();
  const id = depreciation ? "post-asset-depreciation" : "register-fixed-asset";
  const label = depreciation ? tx("ผ่านรายการค่าเสื่อมราคา", "Post asset depreciation")
    : tx("บันทึกสินทรัพย์และเจ้าหนี้", "Capitalise asset against payables");
  const [draft, setDraft] = useState(emptyAssetDraft);
  const [reviewing, setReviewing] = useState(false);
  // The workspace client survives a tab remount. Only expose this action's latest scoped outcome.
  const mutationKey = ["erp-suite", id, scope];
  const filters = { mutationKey, exact: true };
  const latest = useMutationState<MutationState<string, AssetFailure, void>>({ filters }).at(-1);
  const pending = latest?.status === "pending";
  const [dismissed, setDismissed] = useState(false);
  const saved = !dismissed && latest?.data;
  const failure = !dismissed && latest?.error;
  const reviewPanel = useRef<HTMLElement>(null);
  const reviewButton = useRef<HTMLButtonElement>(null);
  const feedback = useRef<HTMLDivElement>(null);
  const failureMessage = useRef<HTMLParagraphElement>(null);
  const codeInput = useRef<HTMLInputElement>(null);
  const choiceInput = useRef<HTMLSelectElement>(null);

  const choices = new Map(depreciation
    ? data.fixed_assets.filter(a => assetReference.test(a.asset_code)).map(a => [a.asset_code, tx(a.name_th, a.name_en)])
    : data.coa.filter(a => a.account_type === "ASSET" && ["1210", "1220", "1230"].includes(a.code))
      .map(a => [a.code, tx(a.name_th, a.name_en)]));
  const { choice, date } = draft;
  if (choice && !choices.has(choice)) setDraft({ ...draft, choice: "" });

  // The overview date can be stale or synthesized. The server checks its own Bangkok clock.
  const today = bangkokToday();
  const code = draft.code.trim();
  const name = draft.name.trim();
  const cost = assetSatang(draft.cost);
  const salvage = assetSatang(draft.salvage);
  const life = Number(draft.life);
  const unfinished = tx("เลือกเดือนที่สิ้นสุดแล้ว ต้องรอให้พ้นวันสิ้นเดือนตามเวลาประเทศไทย",
    "Choose a month that has ended. Wait until the day after month end in Bangkok.");
  const locked = tx("งวดบัญชีนี้ถูกล็อกแล้ว กรุณาตรวจสอบวันที่และงวดกับฝ่ายบัญชี",
    "This accounting period is locked. Check the date and period with accounting.");
  const messages = {
    duplicate: tx("รหัสสินทรัพย์ซ้ำ ตรวจสอบทะเบียนก่อนใช้รหัสอื่น", "This code already exists. Check the asset register before using another code."),
    locked, unfinished,
    nothing: tx("ไม่มีค่าเสื่อมราคาค้างผ่านรายการ ตรวจสอบสินทรัพย์ งวด และประวัติการลงบัญชี",
      "There is no unposted depreciation. Check the asset, month and journal."),
    permission: tx("กรุณาตรวจสอบสิทธิ์และการเข้าสู่ระบบก่อนลองอีกครั้ง", "Check your permission and sign-in before trying again."),
    refused: tx("ระบบปฏิเสธรายการ ตรวจสอบข้อมูล วันที่ และสิทธิ์ แล้วรีเฟรชก่อนตรวจทานอีกครั้ง",
      "Posting was rejected. Check the details, date and permission, then refresh before reviewing again."),
    unknown: tx("ยังยืนยันผลไม่ได้ ตรวจสอบทะเบียนสินทรัพย์และสมุดรายวันก่อนส่งอีกครั้งเพื่อป้องกันรายการซ้ำ",
      "Posting outcome unknown. Check the asset register and journal before retrying to avoid a duplicate."),
  };
  function problem() {
    const invalid = (field: keyof typeof draft, message: string) => ({ field, message });
    if (!choices.size) return invalid("choice", depreciation
      ? tx("ไม่มีสินทรัพย์ให้เลือก ตรวจสอบทะเบียนหรือบันทึกสินทรัพย์แล้วรีเฟรช", "No assets available. Check the register or add an asset, then refresh.")
      : tx("ไม่มีบัญชีสินทรัพย์ที่ใช้ได้ ตรวจสอบผังบัญชีแล้วรีเฟรช", "No asset accounts available. Check the chart of accounts and refresh."));
    if (!depreciation) {
      if (!assetReference.test(code)) return invalid("code", tx("รหัสสินทรัพย์ 1–40 ตัว เริ่มด้วย A–Z, a–z หรือ 0–9 ใช้ . _ / - ต่อได้",
        "Asset code must be 1–40 characters. Start with an English letter or digit, then use letters, digits or . _ / -"));
      if (!name || [...name].length > 120 || /[\p{Cc}\p{Cs}]/u.test(name)) return invalid("name", tx("ชื่อสินทรัพย์ต้องมี 1–120 ตัวอักษรและไม่มีอักขระควบคุม",
        "Enter an asset name of 1–120 characters without control characters."));
    }
    if (!choices.has(choice)) return invalid("choice", depreciation ? tx("เลือกสินทรัพย์จากทะเบียนปัจจุบัน", "Select an asset from the current register.")
      : tx("เลือกบัญชีสินทรัพย์จากผังบัญชีปัจจุบัน", "Select an asset account from the current chart."));
    if (depreciation) {
      if (!/^20\d\d-(0[1-9]|1[0-2])$/.test(date)) return invalid("date", tx("เลือกเดือนในปี ค.ศ. 2000–2099", "Choose a month in 2000–2099."));
      if (date >= today.slice(0, 7)) return invalid("date", unfinished);
    } else {
      const day = new Date(date);
      if (!/^20\d\d-\d\d-\d\d$/.test(date) || Number.isNaN(day.getTime()) || day.toISOString().slice(0, 10) !== date || date > today) {
        return invalid("date", tx("ระบุวันที่ได้มาตั้งแต่ ค.ศ. 2000–2099 ไม่เกินวันนี้ตามเวลาประเทศไทย",
          "Enter an acquisition date in 2000–2099, no later than today in Bangkok."));
      }
    }
    if (data.periods.some(p => p.status === "CLOSED" && date.slice(0, 7) <= p.period)) return invalid("date", locked);
    if (depreciation) return null;
    if (cost === null || cost <= 0) return invalid("cost", tx("ราคาทุนต้องมากกว่า 0 ไม่เกิน 90,071,992,547,409.91 บาท ใช้ทศนิยมไม่เกิน 2 ตำแหน่ง",
      "Enter a positive cost up to 90,071,992,547,409.91 THB with up to two decimal places."));
    if (salvage === null || salvage >= cost) return invalid("salvage", tx("มูลค่าซากต้องไม่น้อยกว่า 0 และน้อยกว่าราคาทุน ใช้ทศนิยมไม่เกิน 2 ตำแหน่ง",
      "Enter salvage of zero or more, below cost, with up to two decimal places."));
    if (!/^\d+$/.test(draft.life) || life < 1 || life > 600) return invalid("life", tx("อายุใช้งานต้องเป็นจำนวนเต็ม 1–600 เดือน", "Enter a useful life of 1–600 whole months."));
    return null;
  }

  const issue = problem();
  const canReview = !issue && !pending && !isBusy;
  const request = depreciation ? { asset_code: choice, period: date } : {
    code, name, account: choice, acquired_on: date, cost_satang: cost, salvage_satang: salvage, useful_life_months: life,
  };
  const active = useRef<typeof request | null>(null);
  function cancel() {
    active.current = null;
    setReviewing(false);
  }
  function input(field: keyof typeof draft) {
    const invalid = draft !== emptyAssetDraft && issue?.field === field;
    return {
      required: true, value: draft[field],
      "aria-invalid": invalid || undefined,
      "aria-describedby": invalid ? id + "-check" : undefined,
      onChange: (e: ChangeEvent<HTMLInputElement | HTMLSelectElement>) => {
        if (pending) return;
        cancel();
        if (failure !== "unknown") setDismissed(true);
        setDraft({ ...draft, [field]: e.target.value });
      },
    };
  }
  useLayoutEffect(() => {
    setReviewing(false);
  }, [data.coa, data.fixed_assets, data.periods, asOf, isBusy, locale, pending]);

  // Only the current render may submit. Consume the review before starting the request.
  useLayoutEffect(() => {
    active.current = canReview ? request : null;
    return () => { active.current = null; };
  });
  useLayoutEffect(() => {
    if (reviewing) reviewPanel.current?.focus();
    else if (!pending && document.activeElement === feedback.current) {
      (failure ? failureMessage : depreciation ? choiceInput : codeInput).current?.focus();
    }
  }, [reviewing, pending, failure, depreciation]);

  const write = useMutation<string, AssetFailure>({
    mutationKey, retry: false, networkMode: "always",
    mutationFn: async () => {
      let result;
      try {
        result = await fetchJSON<Record<string, unknown>>("/api/v2/erp/accounting/" + (depreciation ? "depreciation" : "fixed-assets"),
          { method: "POST", body: JSON.stringify(request) });
      } catch (error) {
        throw assetFailure(error);
      }
      // A successful status without the matching asset or posting is inconclusive.
      if (!result || result.error !== undefined || !Object.entries(request).every(([key, value]) => result[key] === value) ||
        (depreciation && (typeof result.entry_ref !== "string" || !result.entry_ref.trim() ||
          !Number.isSafeInteger(result.amount_satang) || Number(result.amount_satang) <= 0))) {
        throw "unknown";
      }
      return depreciation ? String(result.entry_ref) : code;
    },
    onSuccess: () => { void cache.invalidateQueries({ queryKey: ["erp-suite", "overview"] }); },
  });
  function confirm() {
    if (!reviewing || active.current !== request || cache.isMutating(filters)) return;
    cancel();
    if (reviewPanel.current?.contains(document.activeElement)) feedback.current?.focus();
    setDismissed(false);
    write.mutate(undefined, {
      onSuccess: () => setDraft(current => current === draft ? emptyAssetDraft : current),
    });
  }

  return (
    <details className="ex-section" onToggle={e => { if (!e.currentTarget.open && reviewing) cancel(); }}>
      <summary>{label}</summary>
      <form className="ex-stack" data-testid={id} noValidate onSubmit={e => {
        e.preventDefault();
        if (active.current !== request) return;
        if (reviewing) return reviewPanel.current?.focus();
        setReviewing(true);
      }}>
        <fieldset className="ex-form-grid" disabled={pending || !choices.size} aria-describedby={id + "-check"}>
          {!depreciation && <>
            <Field label={tx("รหัสสินทรัพย์", "Asset code")}><input name="code" ref={codeInput} {...input("code")} /></Field>
            <Field label={tx("ชื่อสินทรัพย์", "Asset name")}><input name="name" {...input("name")} /></Field>
          </>}
          <Field label={depreciation ? tx("สินทรัพย์", "Asset") : tx("บัญชีสินทรัพย์", "Asset account")}>
            <select name={depreciation ? "asset" : "account"} ref={choiceInput} {...input("choice")}>
              <option value="">{depreciation ? tx("เลือกสินทรัพย์", "Select an asset") : tx("เลือกบัญชี", "Select an account")}</option>
              {Array.from(choices, ([key, text]) => <option key={key} value={key}>{key} · {text}</option>)}
            </select>
          </Field>
          {depreciation ? (
            <Field label={tx("งวดบัญชี", "Period")}><input name="period" type="month" {...input("date")} /></Field>
          ) : <>
            <Field label={tx("วันที่ได้มา", "Acquisition date")}><input name="date" type="date" min="2000-01-01" max={today} {...input("date")} /></Field>
            <Field label={tx("ราคาทุน (บาท)", "Cost (THB)")}><input name="cost" inputMode="decimal" {...input("cost")} /></Field>
            <Field label={tx("มูลค่าซาก (บาท)", "Salvage (THB)")}><input name="salvage" inputMode="decimal" {...input("salvage")} /></Field>
            <Field label={tx("อายุใช้งาน (เดือน)", "Life in months")}><input name="life" inputMode="numeric" {...input("life")} /></Field>
          </>}
        </fieldset>
        <div ref={feedback} id={id + "-check"} className="ex-sub" tabIndex={-1}>
          <span role="status">{pending && tx("กำลังผ่านรายการ…", "Posting…")}</span>
          {!pending && (issue?.message ?? (isBusy ? tx("รอให้การบันทึกอื่นเสร็จก่อน", "Wait for the other posting to finish.")
            : tx("พร้อมตรวจทาน", "Ready for review")))}
        </div>
        {saved && <p role="status" className="ex-banner-ok">{tx(`บันทึกแล้ว ${saved}`, `Saved ${saved}`)}</p>}
        {failure && <p ref={failureMessage} id={id + "-failure"} className="ex-banner-crit" role="alert" tabIndex={-1}>{messages[failure]}</p>}
        <button ref={reviewButton} className="cl-btn cl-btn-primary" type="submit" disabled={!canReview} aria-describedby={id + "-check"}>
          {depreciation ? tx("ตรวจทานค่าเสื่อมราคา", "Review depreciation") : tx("ตรวจทานการได้สินทรัพย์", "Review acquisition")}
        </button>
      </form>
      {reviewing && canReview && (
        <section ref={reviewPanel} tabIndex={-1} aria-labelledby={id + "-heading"} aria-describedby={failure ? id + "-failure" : undefined}
          className="ex-section tabular-nums [overflow-wrap:anywhere]" data-testid={id + "-review"}>
          <h3 className="ex-h2" id={id + "-heading"}>{label}</h3>
          {depreciation ? <>
            <p>{choice} · {choices.get(choice)} · {tx("งวด", "Period")} {date}</p>
            <p>{tx("ระบบจะคำนวณค่าเสื่อมราคาที่ยังไม่ได้ผ่านรายการถึงสิ้นเดือนนี้",
              "The server calculates unposted depreciation through the end of this month.")}</p>
          </> : <>
            <p className="whitespace-pre-wrap">{code} · {name} · {tx("วันที่ได้มา", "Acquisition date")} {date}</p>
            <p>{tx("มูลค่าซาก", "Salvage")} {formatBaht(salvage!)} · {tx("อายุใช้งาน", "Life")} {life} {tx("เดือน", "months")}</p>
            <p>{tx("เดบิต", "Debit")} {choice} · {choices.get(choice)} · {formatBaht(cost!)}</p>
            <p>{tx("เครดิต 2110 เจ้าหนี้การค้า", "Credit 2110 Trade payables")} · {formatBaht(cost!)}</p>
          </>}
          <div className="ex-row">
            <button type="button" className="cl-btn" data-testid={id + "-cancel"} onClick={() => { cancel(); reviewButton.current?.focus(); }}>
              {tx("ยกเลิกและกลับไปแก้ไข", "Cancel and edit")}
            </button>
            <button type="button" className="cl-btn cl-btn-primary" data-testid={id + "-confirm"} onClick={() => void confirm()}>
              {tx("ยืนยันผ่านรายการ", "Confirm posting")}
            </button>
          </div>
        </section>
      )}
    </details>
  );
}

export function PurchaseReceiptForms({ data, asOf }: { data: ErpOverviewData["supply_chain"]; asOf: string }) {
  const { tx } = useErpTx();
  const items = (data.items ?? []).filter(item => item.sku.trim());
  const warehouses = (data.warehouses ?? []).filter(code => code.trim());
  const openLines = (data.purchase_order_lines ?? []).filter(line => line.po_no.trim() && line.sku.trim() && line.po_qty > line.grn_qty);
  const orderKey = (line: (typeof openLines)[number]) => `${line.po_no}:${line.sku}`;
  const [selectedSku, setSelectedSku] = useState(items[0]?.sku ?? "");
  const sku = items.some(item => item.sku === selectedSku) ? selectedSku : "";
  const [selectedLine, setSelectedLine] = useState(() => openLines.length ? orderKey(openLines[0]) : "");
  const line = openLines.find(item => orderKey(item) === selectedLine);
  const [warehouse, setWarehouse] = useState("");
  if (selectedSku && !sku) setSelectedSku("");
  if (selectedLine && !line) setSelectedLine("");
  if (warehouse && !warehouses.includes(warehouse)) setWarehouse("");
  const receiptHint = [
    !openLines.length && tx("ไม่มีรายการสั่งซื้อค้างรับ ต้องมีรายการที่ยังรับสินค้าไม่ครบ", "No open PO lines. A purchase order must have quantity left to receive."),
    !warehouses.length && tx("ไม่มีคลังสินค้าให้เลือกรับสินค้า", "No warehouses are available for receipt."),
  ].filter(Boolean).join(" ");
  return (
    <>
      <ErpWriteForm id="create-purchase-order" module="purchases" label={tx("บันทึกใบสั่งซื้อ", "Create purchase order")} path="supply/purchase-orders"
        prerequisite={items.length ? "" : tx("ไม่มีสินค้าให้เลือก ตรวจสอบรายการสินค้ากับฝ่ายจัดซื้อแล้วรีเฟรชข้อมูล", "No items available. Check the item list with purchasing, then refresh.")}
        selectionHint={!sku ? tx("เลือกสินค้าจากรายการปัจจุบัน", "Select an item from the current list.") : ""}
        canSubmit={form => !!sku && form.get("sku") === sku} payload={(form) => ({
          no: value(form, "no"), supplier: value(form, "supplier"), date: value(form, "date"),
          lines: [{ sku: value(form, "sku"), qty: Number(value(form, "qty")), unit_price_satang: satang(form, "price") }],
        })}>
        <Field label={tx("เลขที่ใบสั่งซื้อ", "PO number")}><input name="no" required /></Field>
        <Field label={tx("ผู้ขาย", "Supplier")}><input name="supplier" required /></Field>
        <Field label={tx("วันที่", "Order date")}><input name="date" type="date" defaultValue={asOf} required /></Field>
        <Field label={tx("สินค้า", "Item")}>
          <select name="sku" value={sku} onChange={e => setSelectedSku(e.target.value)} required
            aria-describedby={!sku ? "create-purchase-order-hint" : undefined}>
            {!sku && <option value="">{tx("เลือกสินค้า", "Select an item")}</option>}
            {items.map((item) => <option key={item.sku} value={item.sku}>{item.sku} {item.name}</option>)}
          </select>
        </Field>
        <Field label={tx("จำนวน", "Quantity")}><input name="qty" type="number" min="1" required /></Field>
        <Field label={tx("ราคาต่อหน่วย (บาท)", "Unit price (THB)")}><input name="price" inputMode="decimal" required /></Field>
      </ErpWriteForm>
      <ErpWriteForm id="save-goods-receipt" module="inventory" label={tx("บันทึกใบรับสินค้า", "Save goods receipt")} path="supply/goods-receipts"
        prerequisite={receiptHint}
        selectionHint={!line || !warehouse ? tx("เลือกรายการสั่งซื้อค้างรับและคลังสินค้าจากรายการปัจจุบัน", "Select an open PO line and warehouse from the current list.") : ""}
        canSubmit={form => !!line && !!warehouse && form.get("po") === selectedLine && form.get("warehouse") === warehouse}
        payload={(form) => ({
          no: value(form, "no"), po_no: line?.po_no, date: value(form, "date"),
          lines: [{ sku: line?.sku, lot_no: value(form, "lot"), warehouse: value(form, "warehouse"),
            qty: Number(value(form, "qty")), expiry: value(form, "expiry") }],
        })}>
        <Field label={tx("เลขที่ใบรับสินค้า", "Receipt number")}><input name="no" required /></Field>
        <Field label={tx("รายการสั่งซื้อค้างรับ", "Open PO line")}>
          <select name="po" value={line ? orderKey(line) : ""} onChange={(event) => setSelectedLine(event.target.value)} required
            aria-describedby={!line ? "save-goods-receipt-hint" : undefined}>
            {!line && <option value="">{tx("เลือกรายการสั่งซื้อค้างรับ", "Select an open PO line")}</option>}
            {openLines.map((item) => <option key={orderKey(item)} value={orderKey(item)}>{item.po_no} · {item.sku}</option>)}
          </select>
        </Field>
        <Field label={tx("คลังสินค้า", "Warehouse")}>
          <select name="warehouse" value={warehouse} onChange={e => setWarehouse(e.target.value)} required
            aria-describedby={!warehouse ? "save-goods-receipt-hint" : undefined}>
            <option value="">{tx("เลือกคลังสินค้า", "Select a warehouse")}</option>
            {warehouses.map((warehouse) => <option key={warehouse}>{warehouse}</option>)}
          </select>
        </Field>
        <Field label={tx("วันที่รับ", "Receipt date")}><input name="date" type="date" defaultValue={asOf} required /></Field>
        <Field label={tx("เลขล็อต", "Lot number")}><input name="lot" required /></Field>
        <Field label={tx("วันหมดอายุ (เว้นว่างหากไม่มีวันหมดอายุ)", "Expiry date (leave blank if the lot never expires)")}><input name="expiry" type="date" /></Field>
        <Field label={tx("จำนวน", "Quantity")}><input name="qty" type="number" min="1" max={line && line.po_qty - line.grn_qty} required /></Field>
      </ErpWriteForm>
    </>
  );
}

type Employee = NonNullable<ErpOverviewData["hr_dms"]["employees"]>[number];

// Payroll and leave share the visible roster, but each draft owns its choice.
export function useEmployeeChoice(rows: Employee[] | undefined) {
  const { tx } = useErpTx();
  const choices = new Map<string, Employee | null>();
  for (const row of Array.isArray(rows) ? rows : []) {
    const id = row?.id;
    // Employee IDs use the same ERP checkRef format as asset codes.
    if (typeof id !== "string" || !assetReference.test(id)) continue;
    choices.set(id, choices.has(id) || typeof row.name !== "string" || !row.name.trim() ? null : row);
  }
  const employees = [...choices.values()].filter(item => item !== null);
  const [selected, select] = useState<Employee | null>();
  // Forget withdrawn identities even if the same ID comes back on a later refresh.
  if (selected && choices.get(selected.id)?.name !== selected.name) select(null);
  const prerequisite = employees.length ? "" : Array.isArray(rows) && rows.length === 0
    ? tx("ไม่มีพนักงานให้เลือกในมุมมองนี้ ตรวจสอบรายชื่อกับฝ่ายบุคคลแล้วรีเฟรชข้อมูล",
      "No employees to select in this view. Check the list with HR, then refresh.")
    : tx("รายชื่อพนักงานยังไม่พร้อม โปรดรีเฟรชข้อมูล หากยังเลือกไม่ได้ให้ติดต่อฝ่ายบุคคล",
      "Employee choices are unavailable. Please refresh and contact HR if this continues.");
  const selectionHint = selected ? "" : selected === null
    ? tx("รายชื่อเปลี่ยนไป โปรดเลือกพนักงานใหม่และตรวจสอบข้อมูล",
      "The list changed. Select an employee again and check the details.")
    : tx("เลือกพนักงานจากรายชื่อปัจจุบัน", "Select an employee from the current list.");
  const selectProps = {
    name: "employee", required: true, disabled: !employees.length, value: selected?.id ?? "",
    onChange: (e: ChangeEvent<HTMLSelectElement>) => {
      const choice = choices.get(e.target.value);
      select(choice ? { id: choice.id, name: choice.name } : null);
    },
  };
  const options = <>
    <option value="" disabled>{prerequisite ? tx("ยังเลือกพนักงานไม่ได้", "Employee selection unavailable") : tx("เลือกพนักงาน", "Select an employee")}</option>
    {employees.map(item => <option key={item.id} value={item.id}>{item.name} ({item.id})</option>)}
  </>;
  return { employee: selected, prerequisite, selectionHint, selectProps, options };
}

export function PayrollSaveForm({ data, period }: { data: ErpOverviewData["hr_dms"]; period: string }) {
  const { tx } = useErpTx();
  const { employee, prerequisite, selectionHint, selectProps, options } = useEmployeeChoice(data.employees);
  // ErpWriteForm rechecks the same FormData on settlement. A reselected ID is a new draft.
  const submitted = useRef(new WeakMap<FormData, Employee>());
  const canSubmit = (form: FormData) => {
    if (!employee || form.get("employee") !== employee.id) return false;
    if (!submitted.current.has(form)) submitted.current.set(form, employee);
    return submitted.current.get(form) === employee;
  };
  return (
    <div className="ex-stack">
      {!!data.employees?.length && <ErpWriteForm id="save-payroll" module="payroll" action="approve" label={tx("อนุมัติงวดที่ผู้อื่นเตรียมไว้", "Approve a run prepared by another user")} path="hr/payroll-2026/save"
        prerequisite={prerequisite} selectionHint={selectionHint} canSubmit={canSubmit} payload={(form) => ({
          period: value(form, "period"),
          lines: [{ employee_ref: value(form, "employee"), monthly_salary_satang: satang(form, "salary") }],
        })}>
        <Field label={tx("งวดเงินเดือน", "Payroll period")}><input key={employee?.id} name="period" type="month" defaultValue={period} disabled={!employee} required /></Field>
        <Field label={tx("พนักงาน", "Employee")}>
          <select {...selectProps} aria-describedby={prerequisite || selectionHint ? "save-payroll-hint" : undefined}>{options}</select>
        </Field>
        <Field label={tx("เงินเดือน (บาท)", "Salary (THB)")}><input key={employee?.id} name="salary" inputMode="decimal" disabled={!employee} required /></Field>
      </ErpWriteForm>}
      {data.saved_payroll?.length ? (
        <ul data-testid="saved-payroll">
          {data.saved_payroll.map((run) =>
            <li key={run.period}>{run.period} · {formatBaht(run.gross_satang)} · SSO {formatBaht(run.sso_employee_satang)}</li>,
          )}
        </ul>
      ) : null}
    </div>
  );
}
