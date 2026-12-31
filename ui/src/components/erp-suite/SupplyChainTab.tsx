import { Can } from "../AuthGate";
import { useRef, useState, type FormEvent } from "react";
import { AlertTriangle, CheckCircle2, PackageCheck, Search } from "lucide-react";
import {
  allocateFefoLots,
  evaluateThreeWayMatchLocal,
  formatBaht,
  formatSatang,
  parseBahtToSatang,
  type ErpFefoResult,
  type ErpLotRecall,
  type ErpOverviewData,
  type ErpRfqQuote,
  type ErpStockLot,
  type ErpStockOnHand,
  type ErpThreeWayMatchRecord,
  type ThreeWayMatchInput,
} from "../../lib/erpSuiteApi";
import { ResponsiveDataList, StatusPill, useErpTx } from "./ui";
import { PurchaseReceiptForms } from "./ErpWriteForms";

export function SupplyChainTab({
  data,
  asOf,
  onAllocateFefo,
  onLookupRecall,
  onEvaluateThreeWay,
  isBusy,
}: {
  data: ErpOverviewData["supply_chain"];
  asOf: string;
  onAllocateFefo?: (input: { sku: string; qty: number; warehouse_id?: string }) => Promise<ErpFefoResult>;
  onLookupRecall: (lotNo: string) => Promise<ErpLotRecall | null>;
  onEvaluateThreeWay?: (input: ThreeWayMatchInput & { sku: string }) => Promise<ErpThreeWayMatchRecord>;
  isBusy?: boolean;
}) {
  const { tx } = useErpTx();

  const stock = data.lots.filter((lot) => lot.sku.trim() && lot.warehouse_id.trim() && lot.qty > 0);
  const skus = [...new Set(stock.map((lot) => lot.sku))];
  const [selectedSku, setSku] = useState(() => stock.find(lot => lot.status === "AVAILABLE")?.sku ?? skus[0] ?? "");
  const sku = skus.includes(selectedSku) ? selectedSku : "";
  const warehouses = [...new Set(stock.filter((lot) => lot.sku === sku).map((lot) => lot.warehouse_id))];
  const [selectedWarehouse, setWarehouse] = useState(warehouses[0] ?? "");
  const warehouse = warehouses.includes(selectedWarehouse) ? selectedWarehouse : "";
  // Forget withdrawn choices permanently, even if a later refresh lists them again.
  if (selectedSku && !sku) setSku("");
  if (selectedWarehouse && !warehouse) setWarehouse("");
  const fefoHint = !skus.length ? tx("ไม่มีล็อตที่มียอดคงเหลือมากกว่าศูนย์และระบุคลังสินค้า", "No lots with positive stock and a warehouse are available.")
    : !sku || !warehouse ? tx("เลือกสินค้าและคลังสินค้าจากรายการปัจจุบัน", "Select an item and warehouse from the current list.") : "";
  const [allocating, setAllocating] = useState(false);
  const allocatingRef = useRef(false);
  const [qtyStr, setQtyStr] = useState<string>();
  const qty = Number(qtyStr);
  const validQty = /^\d+$/.test(qtyStr ?? "") && Number.isSafeInteger(qty) && qty > 0;
  const showQtyError = qtyStr !== undefined && !validQty;
  const fefoReady = sku && warehouse && validQty;
  const fefoDisabled = isBusy || allocating || !fefoReady;
  const [allocation, setAllocation] = useState<ErpFefoResult | null>(null);
  const [fefoError, setFefoError] = useState("");
  const clearFefo = () => {
    setAllocation(null);
    setFefoError("");
  };
  if (!fefoReady && (allocation || fefoError)) clearFefo();
  const fefoResult = fefoReady ? allocation ?? allocateFefoLots(data.lots, { sku, qty, warehouse_id: warehouse, as_of: asOf }) : null;

  const [lotQuery, setLotQuery] = useState("");
  // undefined: not searched yet; null: the organisation has no lot with that number.
  const [recallTrace, setRecallTrace] = useState<ErpLotRecall | null | undefined>(undefined);
  const [recallState, setRecallState] = useState<"idle" | "blank" | "pending" | "failed">("idle");
  const recallInput = useRef<HTMLInputElement>(null);
  const recallVersion = useRef(0);

  const availableOrders = (data.purchase_order_lines ?? []).filter(line => line.po_no.trim() && line.sku.trim());
  const orderKey = (line: (typeof availableOrders)[number]) => line.po_no + ":" + line.sku;
  const [selectedOrder, setOrder] = useState(() => {
    const first = availableOrders.find(line => line.grn_qty > 0) ?? availableOrders[0];
    return first ? orderKey(first) : "";
  });
  const currentOrder = availableOrders.find(line => orderKey(line) === selectedOrder);
  if (selectedOrder && !currentOrder) setOrder("");
  const [billNo, setBillNo] = useState("");
  const [billQty, setBillQty] = useState("1");
  const [billUnitBaht, setBillUnitBaht] = useState<string>();
  const orderPrice = currentOrder ? formatSatang(currentOrder.po_unit_satang) : "";
  const billUnitSatang = parseBahtToSatang(billUnitBaht ?? orderPrice);
  const matchInput = currentOrder && billUnitSatang !== null ? {
    ...currentOrder, bill_no: billNo.trim(), bill_qty: Number(billQty), bill_unit_satang: billUnitSatang,
  } : null;
  // A receipt refresh can change the figures while a bill is being saved.
  const matchKey = JSON.stringify(matchInput);
  const [feedback, setFeedback] = useState<{ key: string; record?: ErpThreeWayMatchRecord; error?: string }>();
  if (feedback && feedback.key !== matchKey) setFeedback(undefined);
  const lastMatch = feedback?.record;
  const match = lastMatch ?? (matchInput ? evaluateThreeWayMatchLocal(matchInput) : null);
  const [savingBill, setSavingBill] = useState(false);
  const savingBillRef = useRef(false);
  const matchDisabled = isBusy || savingBill || !currentOrder || !matchInput || !billNo.trim();

  const handleFefo = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (!onAllocateFefo || fefoDisabled || allocatingRef.current) return;
    const form = new FormData(e.currentTarget);
    if (form.get("sku") !== sku) return setSku("");
    if (form.get("warehouse") !== warehouse) return setWarehouse("");
    if (form.get("qty") !== qtyStr) return setQtyStr("");
    allocatingRef.current = true;
    setAllocating(true);
    clearFefo();
    try {
      setAllocation(await onAllocateFefo({ sku, qty, warehouse_id: warehouse }));
    } catch (err) {
      setFefoError(err instanceof Error ? err.message : "Allocation failed");
    } finally {
      allocatingRef.current = false;
      setAllocating(false);
    }
  };

  const resetRecall = () => {
    setRecallState("idle");
    setRecallTrace(undefined);
    // Edits and repeated submissions invalidate older replies even for the same lot.
    return ++recallVersion.current;
  };

  const handleRecall = async (e: FormEvent) => {
    e.preventDefault();
    if (isBusy) return;
    const version = resetRecall();
    const lot = lotQuery.trim();
    if (!lot) {
      setRecallState("blank");
      recallInput.current?.focus();
      return;
    }
    setRecallState("pending");
    try {
      const trace = await onLookupRecall(lot);
      if (version !== recallVersion.current) return;
      setRecallTrace(trace);
      setRecallState("idle");
    } catch {
      if (version === recallVersion.current) setRecallState("failed");
    }
  };

  const handleThreeWay = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    if (matchDisabled || !matchInput || !onEvaluateThreeWay || savingBillRef.current) return;
    if (new FormData(e.currentTarget).get("po") !== selectedOrder) return setOrder("");
    savingBillRef.current = true;
    setSavingBill(true);
    setFeedback(undefined);
    try {
      setFeedback({ key: matchKey, record: await onEvaluateThreeWay(matchInput) });
    } catch (err) {
      setFeedback({ key: matchKey, error: err instanceof Error ? err.message : "Could not save vendor bill" });
    } finally {
      savingBillRef.current = false;
      setSavingBill(false);
    }
  };

  return (
    <div className="ex-stack" data-testid="erp-tab-supply">
      <div className="ex-grid-2"><PurchaseReceiptForms data={data} asOf={asOf} /></div>
      <div className="ex-grid-2">
        {/* FEFO Allocator */}
        <Can module="inventory"><section className="ex-section" aria-labelledby="fefo-h">
          <div className="ex-section-head">
            <div>
              <h2 id="fefo-h" className="ex-h2">
                {tx("จัดสรรคลังสินค้าแบบ FEFO (บล็อกล็อตหมดอายุ)", "Multi-Warehouse FEFO Lot Allocator")}
              </h2>
              <p className="ex-sub">
                {tx("เลือก Lot ที่ใกล้หมดอายุที่สุดที่ยังใช้ได้ และบล็อก Lot หมดอายุ/ถูกเรียกคืนอัตโนมัติ", "Automatically picks earliest non-expired lot and hard-blocks EXPIRED or RECALLED stock.")}
              </p>
            </div>
          </div>

          {fefoHint && <p id="fefo-hint" className="ex-sub" role="status">{fefoHint}</p>}
          <form onSubmit={(e) => void handleFefo(e)} className="ex-form-grid">
            <label className="ex-field">
              SKU
              <select name="sku" value={sku} disabled={!skus.length || allocating} aria-describedby={fefoHint ? "fefo-hint" : undefined}
                onChange={(e) => {
                  setSku(e.target.value);
                  setWarehouse(stock.find(lot => lot.sku === e.target.value)?.warehouse_id ?? "");
                  clearFefo();
                }} data-testid="fefo-sku-select">
                {!sku && <option value="">{tx("เลือกสินค้า", "Select an item")}</option>}
                {skus.map((s) => (
                  <option key={s} value={s}>
                    {s}
                  </option>
                ))}
              </select>
            </label>
            <label className="ex-field">
              {tx("คลัง", "Warehouse")}
              <select name="warehouse" value={warehouse} disabled={!warehouses.length || allocating} aria-describedby={fefoHint ? "fefo-hint" : undefined}
                onChange={(e) => { setWarehouse(e.target.value); clearFefo(); }} data-testid="fefo-warehouse-select">
                {!warehouse && <option value="">{tx("เลือกคลังสินค้า", "Select a warehouse")}</option>}
                {warehouses.map((location) => <option key={location} value={location}>{location}</option>)}
              </select>
            </label>
            <label className="ex-field">
              {tx("จำนวนเบิก", "Quantity")}
              <input
                name="qty" inputMode="numeric" required disabled={allocating}
                aria-invalid={showQtyError} aria-describedby={showQtyError ? "fefo-qty-error" : undefined}
                value={qtyStr ?? ""}
                onChange={(e) => { setQtyStr(e.target.value); clearFefo(); }}
                data-testid="fefo-qty-input"
              />
              {showQtyError && <span id="fefo-qty-error" role="alert">
                {tx("ระบุจำนวนเบิกเป็นจำนวนเต็มตั้งแต่ 1 ถึง 9,007,199,254,740,991 โดยใช้ตัวเลขเท่านั้น", "Enter a whole number from 1 to 9,007,199,254,740,991 using digits only.")}
              </span>}
            </label>
            {onAllocateFefo ? (
              <button type="submit" className="cl-btn cl-btn-primary" disabled={fefoDisabled} data-testid="fefo-allocate-btn">
                <PackageCheck size={14} aria-hidden />
                {tx("จัดสรร FEFO", "Allocate FEFO")}
              </button>
            ) : null}
          </form>

          {fefoError ? <p className="ex-banner-crit" role="alert">{fefoError}</p> : null}
          {fefoResult ? <div className="space-y-2 text-xs">
            <div className={fefoResult.status === "ALLOCATED" ? "ex-banner-ok" : "ex-banner-crit"} data-testid="fefo-result">
              {allocation ? "" : tx("ตัวอย่าง · ", "Preview · ")}
              {fefoResult.status}: {fefoResult.allocated_qty}/{fefoResult.requested_qty}{" "}
              {fefoResult.picks.map((p) => `${p.lot_no} (${p.warehouse_id}, exp ${p.expiry}, qty ${p.qty})`).join(" → ")}
            </div>
            {fefoResult.blocked_lots.length > 0 ? (
              <div className="ex-banner-crit">
                <AlertTriangle size={13} className="mr-1 inline" aria-hidden />
                {tx("บล็อกอัตโนมัติ:", "Hard-Blocked:")}{" "}
                {fefoResult.blocked_lots.map((b) => `${b.lot_no} [${b.reason}]`).join(", ")}
              </div>
            ) : null}
          </div> : (
            <p className="ex-sub text-xs" data-testid="fefo-choose">{tx("เลือกสินค้าและคลัง แล้วระบุจำนวนเบิกเพื่อดูการจัดสรร", "Choose an item and warehouse, then enter a quantity to preview the allocation.")}</p>
          )}
        </section></Can>

        {/* Lot Recall Trace */}
        <Can module="inventory"><section className="ex-section" aria-labelledby="recall-h">
          <div className="ex-section-head">
            <div>
              <h2 id="recall-h" className="ex-h2">
                {tx("แกะรอยเรียกคืนล็อตสินค้า (Lot Recall Trace)", "Batch & Lot Recall Trace")}
              </h2>
              <p className="ex-sub">
                {tx("ย้อนรอยจากเลข Lot → PO ผู้จำหน่าย → คลังกักกัน → แผนกปลายทาง", "Traces lot_no upstream to supplier PO and downstream to quarantined sites & issues.")}
              </p>
            </div>
          </div>

          <form onSubmit={(e) => void handleRecall(e)} className="ex-row">
            <label htmlFor="recall-lot">{tx("เลขล็อต", "Lot number")}</label>
            <input
              id="recall-lot"
              ref={recallInput}
              aria-invalid={recallState === "blank" || undefined}
              aria-describedby={recallState === "blank" ? "recall-validation" : undefined}
              type="text"
              className="cl-input flex-1"
              value={lotQuery}
              onChange={(e) => {
                resetRecall();
                setLotQuery(e.target.value);
              }}
              data-testid="recall-lot-input"
            />
            <button type="submit" className="cl-btn cl-btn-primary" disabled={isBusy} data-testid="recall-trace-btn">
              <Search size={14} aria-hidden />
              {tx("สืบค้น Lot", "Trace Recall")}
            </button>
          </form>

          {recallState === "blank" && (
            <p id="recall-validation" className="ex-banner-crit" role="alert">
              {tx("กรุณากรอกเลขล็อต", "Enter a lot number.")}
            </p>
          )}
          {recallState === "failed" && (
            <p className="ex-banner-crit" role="alert">{tx("ค้นหาล็อตไม่สำเร็จ กรุณาลองอีกครั้ง", "Lot lookup failed. Try again.")}</p>
          )}
          <div role="status" data-testid="recall-status">
            {recallState === "pending" && <p className="ex-sub">{tx("กำลังค้นหาล็อต…", "Looking up lot…")}</p>}
            <LotRecallResult trace={recallTrace} />
          </div>
        </section></Can>
      </div>

      {/* 3-Way Match Evaluator + Queue */}
      <Can module="finance"><section className="ex-section" aria-labelledby="three-way-h">
        <div className="ex-section-head">
          <div>
            <h2 id="three-way-h" className="ex-h2">
              {tx("ตรวจรับ 3 ทาง (3-Way Match: PO – GRN – Vendor Bill)", "3-Way Match Evaluator (PO – GRN – Vendor Bill)")}
            </h2>
            <p className="ex-sub">
              {tx("กักบิลอัตโนมัติ (HELD) หากจำนวนหรือราคาต่อหน่วยเกินใบรับของ (GRN) / ใบสั่งซื้อ (PO)", "Automatically evaluates MATCHED vs HELD when billed quantity or unit price exceeds GRN/PO.")}
            </p>
          </div>
        </div>

        {!currentOrder && <p id="three-way-hint" className="ex-sub" role="status">
          {availableOrders.length ? tx("เลือกรายการสั่งซื้อจากรายการปัจจุบัน", "Select a current PO line.")
            : tx("ไม่มีรายการสั่งซื้อให้ตรวจสอบใบแจ้งหนี้", "No PO lines are available to match this bill.")}
        </p>}
        <form onSubmit={(e) => void handleThreeWay(e)} className="ex-form-grid">
          <label className="ex-field">
            {tx("ใบสั่งซื้อ / SKU", "Purchase order / SKU")}
            <select name="po" value={currentOrder ? orderKey(currentOrder) : ""} disabled={!availableOrders.length || savingBill}
              aria-describedby={!currentOrder ? "three-way-hint" : undefined} onChange={(e) => {
                setOrder(e.target.value);
                setBillUnitBaht(undefined);
              }} data-testid="three-way-po-select">
              {!currentOrder && <option value="">{tx("เลือกรายการสั่งซื้อ", "Select a PO line")}</option>}
              {availableOrders.map((line) => <option key={orderKey(line)} value={orderKey(line)}>{line.po_no} · {line.sku}</option>)}
            </select>
          </label>
          <label className="ex-field">
            {tx("เลขที่ใบแจ้งหนี้", "Bill number")}
            <input required value={billNo} onChange={(e) => setBillNo(e.target.value)} data-testid="three-way-bill-no" />
          </label>
          <label className="ex-field">
            {tx("จำนวน PO", "PO Qty")}
            <input type="number" readOnly value={currentOrder?.po_qty ?? 0} />
          </label>
          <label className="ex-field">
            {tx("ราคา/หน่วย PO", "PO Unit (THB)")}
            <input className="tabular-nums" readOnly value={currentOrder ? orderPrice : ""} />
          </label>
          <label className="ex-field">
            {tx("จำนวนรับจริง (GRN)", "GRN Qty")}
            <input type="number" readOnly value={currentOrder?.grn_qty ?? 0} data-testid="three-way-grn-qty" />
          </label>
          <label className="ex-field">
            {tx("จำนวนวางบิล (Bill)", "Bill Qty")}
            <input type="number" min={1} required value={billQty} onChange={(e) => setBillQty(e.target.value)} data-testid="three-way-bill-qty" />
          </label>
          <label className="ex-field">
            {tx("ราคา/หน่วย Bill", "Bill Unit (THB)")}
            <input className="tabular-nums" value={billUnitBaht ?? (currentOrder ? orderPrice : "")} onChange={(e) => setBillUnitBaht(e.target.value)} />
          </label>
          {onEvaluateThreeWay ? (
            <button type="submit" className="cl-btn cl-btn-primary" disabled={matchDisabled} data-testid="three-way-eval-btn">
              {tx("ประเมิน 3-Way Match", "Evaluate & Save")}
            </button>
          ) : null}
        </form>

        {feedback?.error ? <p className="ex-banner-crit" role="alert">{feedback.error}</p> : null}
        {match ? (
          <div className={match.status === "MATCHED" ? "ex-banner-ok tabular-nums" : "ex-banner-crit tabular-nums"} data-testid="three-way-status">
            {match.status === "MATCHED" ? <CheckCircle2 size={14} className="mr-1 inline" aria-hidden /> : <AlertTriangle size={14} className="mr-1 inline" aria-hidden />}
            {match.status} ({match.reason}) · GRN {formatBaht(match.grn_total_satang)} vs Bill{" "}
            {formatBaht(match.bill_total_satang)} · Variance {formatBaht(match.variance_satang)}
            {lastMatch ? ` · Saved ${lastMatch.id}` : ""}
          </div>
        ) : (
          <p className="cl-page-sub" data-testid="three-way-status">
            {tx("เลือกใบสั่งซื้อเพื่อประเมินใบแจ้งหนี้", "Select a purchase order to evaluate a bill.")}
          </p>
        )}

        <ResponsiveDataList<ErpThreeWayMatchRecord>
          testId="erp-three-way-list"
          rows={data.three_way_matches}
          rowKey={(m) => m.id}
          mobileTitle={(m) => `${m.bill_no} · ${m.vendor_name}`}
          mobileBadge={(m) => <StatusPill tone={m.status === "MATCHED" ? "ok" : "crit"}>{m.status}</StatusPill>}
          columns={[
            { key: "docs", label: tx("ใบสั่งซื้อ / ใบรับของ / ใบแจ้งหนี้", "PO / GRN / Bill"), render: (m) => `${m.po_no} → ${m.grn_no} → ${m.bill_no}` },
            { key: "qty", label: tx("จำนวน (PO/GRN/Bill)", "Qty (PO/GRN/Bill)"), render: (m) => <span className="tabular-nums">{m.po_qty}/{m.grn_qty}/{m.bill_qty}</span> },
            { key: "bill", label: tx("ยอดวางบิล", "Bill Total"), align: "right", render: (m) => <span className="tabular-nums">{formatBaht(m.bill_total_satang)}</span> },
            { key: "status", label: tx("ผลตรวจ", "Status"), render: (m) => <StatusPill tone={m.status === "MATCHED" ? "ok" : "crit"}>{m.status} · {m.reason}</StatusPill> },
          ]}
        />
      </section></Can>

      {/* Warehouse Stock Lots & RFQ Comparison */}
      <div className="ex-grid-2">
        {data.on_hand ? <Can module="inventory"><section className={data.on_hand.length ? "ex-section ex-on-hand" : "ex-section"} aria-labelledby="on-hand-h">
          <div className="ex-section-head">
            <h2 id="on-hand-h" className="ex-h2">{tx("สต็อกคงคลังของคุณ", "Your stock on hand")}</h2>
            <span className="cl-badge tabular-nums">{data.on_hand.length}</span>
          </div>
          {data.on_hand.length === 0 ? <p className="ex-sub" data-testid="on-hand-empty">{tx("ไม่มีสต็อกในคลังที่คุณดูได้", "No stock in the warehouses you can see.")}</p> : null}
          <ResponsiveDataList<ErpStockOnHand>
            testId="erp-on-hand-list"
            scrollLabelledBy="on-hand-h"
            rows={data.on_hand}
            rowKey={(r) => `${r.sku}@${r.warehouse_code}`}
            mobileTitle={(r) => `${r.sku} · ${r.name}`}
            mobileBadge={(r) => <StockFlags row={r} />}
            columns={[
              { key: "sku", label: tx("สินค้า", "Product"), render: (r) => `${r.sku} · ${r.name}` },
              { key: "wh", label: tx("คลัง", "Warehouse"), render: (r) => r.warehouse_name || r.warehouse_code },
              { key: "qty", label: tx("คงเหลือ", "On hand"), align: "right", render: (r) => <span className="tabular-nums">{r.qty_on_hand} {r.unit}</span> },
              { key: "min", label: tx("จุดสั่งซื้อ", "Reorder at"), align: "right", render: (r) => <span className="tabular-nums">{r.reorder_min > 0 ? r.reorder_min : "—"}</span> },
              { key: "value", label: tx("มูลค่า", "Value"), align: "right", render: (r) => <span className="tabular-nums">{r.value_satang === undefined ? "—" : formatSatang(r.value_satang)}</span> },
              { key: "lots", label: tx("ล็อตใกล้หมดอายุ", "Lots expiring"), render: (r) => r.expiring_lots.map((l) => `${l.lot_number} (${l.expiry_date})`).join(", ") || "—" },
              { key: "flags", label: tx("สถานะ", "Status"), render: (r) => <StockFlags row={r} /> },
            ]}
          />
        </section></Can> : null}

        {data.on_hand ? null : <Can module="inventory"><section className="ex-section" aria-labelledby="lots-h">
          <div className="ex-section-head">
            <h2 id="lots-h" className="ex-h2">{tx("สต็อกหลายคลังและวันหมดอายุ", "Multi-Warehouse Stock & Lots")}</h2>
            <span className="cl-badge tabular-nums">{data.lots.length}</span>
          </div>
          <ResponsiveDataList<ErpStockLot>
            testId="erp-lots-list"
            rows={data.lots}
            rowKey={(l) => `${l.lot_no}-${l.warehouse_id}`}
            mobileTitle={(l) => `${l.lot_no} · ${l.item_name}`}
            mobileBadge={(l) => <StatusPill tone={l.status === "AVAILABLE" ? "ok" : "crit"}>{l.status}</StatusPill>}
            columns={[
              { key: "lot", label: tx("ล็อต / รหัสสินค้า", "Lot / SKU"), render: (l) => `${l.lot_no} (${l.sku})` },
              { key: "wh", label: tx("คลัง", "Warehouse"), render: (l) => l.warehouse_id },
              { key: "exp", label: tx("หมดอายุ", "Expiry"), render: (l) => <span className="tabular-nums">{l.expiry}</span> },
              { key: "qty", label: tx("คงเหลือ", "Qty"), align: "right", render: (l) => <span className="tabular-nums">{l.qty} {l.unit}</span> },
              { key: "status", label: tx("สถานะ", "Status"), render: (l) => <StatusPill tone={l.status === "AVAILABLE" ? "ok" : "crit"}>{l.status}</StatusPill> },
            ]}
          />
        </section></Can>}

        <Can module="purchases"><section className="ex-section" aria-labelledby="rfq-h">
          <div className="ex-section-head">
            <h2 id="rfq-h" className="ex-h2">{tx("เปรียบเทียบใบเสนอราคาผู้ขาย (RFQ)", "RFQ Multi-Vendor Comparison")}</h2>
            <span className="cl-badge tabular-nums">{data.rfqs.length}</span>
          </div>
          <ResponsiveDataList<ErpRfqQuote>
            testId="erp-rfq-list"
            rows={data.rfqs}
            rowKey={(r) => `${r.rfq_no}-${r.vendor_name}`}
            mobileTitle={(r) => `${r.vendor_name} · ${r.item_name}`}
            mobileBadge={(r) => <StatusPill tone={r.status === "RECOMMENDED" ? "ok" : "neutral"}>{r.status}</StatusPill>}
            columns={[
              { key: "vendor", label: tx("ผู้ขาย", "Vendor"), render: (r) => r.vendor_name },
              { key: "lead", label: tx("ส่งมอบ", "Lead Time"), align: "right", render: (r) => <span className="tabular-nums">{r.lead_time_days}d</span> },
              { key: "unit", label: tx("ต่อหน่วย", "Unit"), align: "right", render: (r) => <span className="tabular-nums">{formatBaht(r.unit_price_satang)}</span> },
              { key: "total", label: tx("รวม", "Total"), align: "right", render: (r) => <strong className="tabular-nums">{formatBaht(r.total_satang)}</strong> },
              { key: "status", label: tx("อันดับ", "Decision"), render: (r) => <StatusPill tone={r.status === "RECOMMENDED" ? "ok" : "neutral"}>{r.status}</StatusPill> },
            ]}
          />
        </section></Can>
      </div>
    </div>
  );
}

function StockFlags({ row }: { row: ErpStockOnHand }) {
  const { tx } = useErpTx();
  if (row.expired) return <StatusPill tone="crit">{tx("มีล็อตหมดอายุ", "Expired lot")}</StatusPill>;
  if (row.near_expiry) return <StatusPill tone="warn">{tx("ใกล้หมดอายุ", "Near expiry")}</StatusPill>;
  if (row.under_reorder) return <StatusPill tone="warn">{tx("ต่ำกว่าจุดสั่งซื้อ", "Below reorder")}</StatusPill>;
  return <StatusPill tone="ok">{tx("ปกติ", "OK")}</StatusPill>;
}

const RECEIPT_KINDS = new Set(["receipt", "transfer_in", "adjustment_in"]);

/** A recall search result: the organisation's own trace, "not found" (null), or nothing before a search (undefined). */
export function LotRecallResult({ trace }: { trace: ErpLotRecall | null | undefined }) {
  const { tx } = useErpTx();
  if (trace && "stock" in trace) {
    return (
      <>
        {trace.stock.map((lot) => (
          <div key={`${lot.lot_number}@${lot.warehouse_code}:${lot.sku}`} className="rounded-lg border border-[var(--border)] bg-[var(--card)] p-3 text-xs space-y-1.5" data-testid="recall-trace-result">
            <div className="ex-row justify-between">
              <strong>{lot.lot_number} · {lot.name} ({lot.sku})</strong>
              <span className="tabular-nums">{lot.quantity} {lot.unit}</span>
            </div>
            <div className="text-[var(--muted-ink)]">
              {tx("คลัง", "Warehouse")}: <strong>{lot.warehouse_name || lot.warehouse_code}</strong>
              {lot.expiry_date ? <> · {tx("หมดอายุ", "Expiry")}: <strong className="tabular-nums">{lot.expiry_date}</strong></> : null}
            </div>
            {lot.moves.length === 0 ? <div className="text-[var(--muted-ink)]">{tx("ยังไม่มีการเคลื่อนไหว", "No movements yet")}</div> : null}
            {lot.moves.map((m, i) => (
              <div key={i} className="tabular-nums" data-testid="recall-move">
                {new Date(m.moved_at).toLocaleDateString("en-CA", { timeZone: "Asia/Bangkok" })} · {RECEIPT_KINDS.has(m.kind) ? tx("รับเข้า", "Receipt") : tx("จ่ายออก", "Issue")} · {m.quantity} {lot.unit}
              </div>
            ))}
          </div>
        ))}
      </>
    );
  }
  return (
    <>
      {trace === null ? (
        <p className="ex-sub" data-testid="recall-not-found">{tx("ไม่พบเลขล็อตนี้ในองค์กร", "No lot with this number in your organisation.")}</p>
      ) : null}
      {trace ? (
        <div className="rounded-lg border border-[var(--border)] bg-[var(--card)] p-3 text-xs space-y-1.5" data-testid="recall-trace-result">
          <div className="ex-row justify-between">
            <strong>
              {trace.lot_no} · {trace.item_name}
            </strong>
            <StatusPill tone={trace.status === "RECALLED" ? "crit" : "ok"}>{trace.status}</StatusPill>
          </div>
          <div className="text-[var(--muted-ink)]">
            PO: <strong>{trace.supplier_po}</strong> ({trace.supplier_name}) · Quarantined:{" "}
            <strong className="tabular-nums">{trace.quarantined_qty}</strong>
          </div>
          <div>
            {trace.issued_destinations.map((d) => (
              <div key={d.encounter_ref} className="tabular-nums">
                → {d.department} ({d.encounter_ref}) · qty {d.qty} · {d.issued_at}
              </div>
            ))}
          </div>
        </div>
      ) : null}
    </>
  );
}
