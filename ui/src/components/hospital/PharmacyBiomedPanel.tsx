import { fitFigure } from "../../lib/fitFigure";
import type { PharmacySummary } from "../../lib/hospitalApi";
import { assetAlert, assetTone, daysBetween, fmtMilliC, fmtMinor, type AssetAlert, type BiomedAsset, type Tone } from "./engine";
import { useRecordView } from "../RecordView";
import { fmtBaht, fmtDate, Status, sumSatang, useTx, type Bilingual } from "./ui";

const ASSET_LABEL: Record<AssetAlert, Bilingual> = {
  DOWN: { th: "หยุดใช้งาน รอซ่อม", en: "Out of service, awaiting repair" },
  PM_OVERDUE: { th: "บำรุงรักษาเกินกำหนด", en: "Maintenance overdue" },
  CAL_OVERDUE: { th: "สอบเทียบเกินกำหนด", en: "Calibration overdue" },
  DUE_SOON: { th: "ครบกำหนดภายใน 14 วัน", en: "Due within 14 days" },
  COMMISSIONING: { th: "ทดสอบรับมอบก่อนเปิด", en: "Commissioning before opening" },
  OK: { th: "ปกติ", en: "In service" },
};

const nonNegInt = (v: unknown): number | null => (Number.isSafeInteger(v) && (v as number) >= 0 ? (v as number) : null);
const sumNonNeg = (values: readonly unknown[]): bigint | null => {
  let total = 0n;
  for (const v of values) {
    const n = nonNegInt(v);
    if (n === null) return null;
    total += BigInt(n);
  }
  return total;
};
const fmtCost = (v: unknown): string => (Number.isSafeInteger(v) ? fmtMinor(v as number) : "—");
const fmtCount = (v: unknown): string => {
  const n = nonNegInt(v);
  return n === null ? "—" : String(n);
};
const fmtQty = (v: unknown): string => {
  const n = nonNegInt(v);
  return n === null ? "—" : n.toLocaleString("en-US");
};
const fmtPacks = (s: PharmacySummary["stock_levels"][number]): string => {
  const packs = nonNegInt(s.packs);
  const loose = nonNegInt(s.loose_base);
  if (packs === null || (s.loose_base !== undefined && loose === null)) return "—";
  return `${packs.toLocaleString("en-US")} ${s.pack_unit}${loose !== null && loose > 0 ? ` + ${loose} ${s.base_unit}` : ""}`;
};
const fmtQtyUnit = (v: unknown, unit: string): string => {
  const n = nonNegInt(v);
  return n === null ? "—" : `${n.toLocaleString("en-US")} ${unit}`;
};
const fmtTemp = (v: unknown): string | null => (Number.isSafeInteger(v) ? fmtMilliC(v as number) : null);
const fmtTempRange = (min: unknown, max: unknown): string => {
  const lo = fmtTemp(min);
  const hi = fmtTemp(max);
  return lo === null && hi === null ? "—" : `${lo ?? "—"} – ${hi ?? "—"}`;
};
const fmtDuration = (v: unknown): string => {
  const secs = nonNegInt(v);
  return secs === null ? "—" : `${Math.round(secs / 60)} min`;
};

/** Items needing action from the organisation's own pharmacy records; built-in demo biomed assets never count. */
export function alertCount(pharmacy: PharmacySummary): number {
  return pharmacy.expiry_alerts.length + pharmacy.cold_chain_alerts.length;
}

export function PharmacyBiomedPanel({
  pharmacy,
  assets,
  asOf,
  demoAssets,
}: {
  pharmacy: PharmacySummary;
  assets: BiomedAsset[];
  asOf: string;
  demoAssets: boolean;
}) {
  const { th, tx, pick } = useTx();
  const drugName = new Map(pharmacy.stock_levels.map((s) => [s.drug_code, s.name ?? s.drug_code]));
  // Stock value reaches only finance or purchasing callers; others get levels without it.
  const showValue = pharmacy.stock_levels.some((s) => s.value_satang != null);
  const totalValue = showValue ? sumSatang(pharmacy.stock_levels.map((s) => s.value_satang)) : null;
  const openWorkOrders = demoAssets ? sumNonNeg(assets.map((a) => a.open_work_orders)) : null;
  const blockedCount = pharmacy.expiry_alerts.filter((a) => a.status === "RECALLED" || a.expired).length;

  const dueIn = (date: string) => {
    const days = daysBetween(asOf, date);
    if (!Number.isFinite(days)) return "—";
    return days < 0 ? tx(`เกิน ${-days} วัน`, `${-days} days overdue`) : tx(`อีก ${days} วัน`, `in ${days} days`);
  };

  const expiryStatus = (alert: PharmacySummary["expiry_alerts"][number]): { tone: Tone; label: Bilingual } => {
    if (alert.status === "RECALLED") return { tone: "crit", label: { th: "ถูกเรียกคืน กักไว้", en: "Recalled, quarantined" } };
    if (alert.expired) return { tone: "crit", label: { th: "หมดอายุแล้ว กักไว้", en: "Expired, quarantined" } };
    if (Number.isSafeInteger(alert.days_left) && alert.days_left <= 30) return { tone: "warn", label: { th: "หมดอายุภายใน 30 วัน", en: "Expires within 30 days" } };
    return { tone: "warn", label: { th: "หมดอายุภายใน 90 วัน", en: "Expires within 90 days" } };
  };

  // Read-only details; each table's row opens its own record.
  const stockRec = useRecordView<PharmacySummary["stock_levels"][number]>((s) => [
    { label: tx("รายการ", "Drug"), value: s.name ?? s.drug_code },
    { label: tx("รหัสยา", "Code"), value: s.drug_code },
    { label: tx("แพ็ก / เศษ", "Packs / loose"), value: fmtPacks(s) },
    { label: tx("รวมหน่วยจ่าย", "Base qty"), value: fmtQtyUnit(s.qty_base, s.base_unit) },
    { label: tx("มูลค่าทุน (บาท)", "Cost value (THB)"), value: fmtCost(s.value_satang) },
  ]);
  const lotRec = useRecordView<PharmacySummary["expiry_alerts"][number]>((a) => [
    { label: tx("รายการ", "Drug"), value: drugName.get(a.drug_code) ?? a.drug_code },
    { label: tx("ล็อต", "Lot"), value: a.lot_no },
    { label: tx("คลัง", "Location"), value: a.location },
    { label: tx("วันหมดอายุ", "Expiry"), value: fmtDate(a.expiry, th) },
    { label: tx("คงเหลือ (หน่วยจ่าย)", "On hand (base)"), value: fmtQty(a.qty_base) },
    { label: tx("สถานะ", "Status"), value: pick(expiryStatus(a).label) },
  ]);
  const assetRec = useRecordView<BiomedAsset>((a) => [
    { label: tx("เครื่องมือ", "Equipment"), value: pick(a.device) },
    { label: tx("รหัสสินทรัพย์", "Asset tag"), value: a.asset_tag },
    { label: tx("ศูนย์ต้นทุน", "Cost centre"), value: a.cost_center },
    { label: tx("บำรุงรักษาครั้งถัดไป", "Next maintenance"), value: `${fmtDate(a.pm_due_date, th)} (${dueIn(a.pm_due_date)})` },
    { label: tx("สอบเทียบครั้งถัดไป", "Next calibration"), value: `${fmtDate(a.calibration_due_date, th)} (${dueIn(a.calibration_due_date)})` },
    { label: tx("ใบสั่งงาน", "Work orders"), value: fmtCount(a.open_work_orders) },
    { label: tx("มูลค่าตามบัญชี (บาท)", "Book value (THB)"), value: fmtCost(a.book_value_satang) },
    { label: tx("สถานะ", "Status"), value: pick(ASSET_LABEL[assetAlert(a, asOf)]) },
  ]);

  return (
    <div className="hx-stack">
      {stockRec.view}
      {lotRec.view}
      {assetRec.view}
      <p className="hx-note">
        {tx(
          "มุมมองคลังและสินทรัพย์เท่านั้น: ล็อต วันหมดอายุ มูลค่า และรอบบำรุงรักษา ไม่มีข้อมูลการสั่งยา ขนาดยา หรือการวินิจฉัย",
          "Inventory and asset upkeep only: lots, expiry, value and maintenance cycles. No prescribing, dosing or diagnosis data.",
        )}
      </p>

      <dl className="hx-figures">
        <div>
          <dt>{tx("มูลค่าคลังยาคงเหลือ", "Pharmacy stock value")}</dt>
          <dd ref={fitFigure} className="tabular-nums">
            {fmtBaht(totalValue)}
            <small>{tx(`${fmtQty(pharmacy.lots)} ล็อต`, `${fmtQty(pharmacy.lots)} lots tracked`)}</small>
          </dd>
        </div>
        <div>
          <dt>{tx("ล็อตหมดอายุ / ถูกเรียกคืน / ใกล้หมดอายุ", "Expiry & recall alerts")}</dt>
          <dd ref={fitFigure} className="tabular-nums">
            {pharmacy.expiry_alerts.length}
            <small>{tx(`${blockedCount} ล็อตกักจ่าย`, `${blockedCount} quarantined`)}</small>
          </dd>
        </div>
        <div>
          <dt>{tx("เตือนอุณหภูมิตู้เย็น 2–8 °C", "Cold-chain excursions (2–8 °C)")}</dt>
          <dd ref={fitFigure} className="tabular-nums">
            {pharmacy.cold_chain_alerts.length}
            <small>{tx("แจ้งเภสัชกรตรวจสอบตู้เย็น", "Pharmacist fridge review")}</small>
          </dd>
        </div>
        <div>
          <dt>{tx("ใบสั่งงานซ่อมเครื่องมือแพทย์", "Biomed open work orders")}</dt>
          <dd ref={fitFigure} className="tabular-nums">
            {openWorkOrders === null ? "—" : openWorkOrders.toString()}
            <small>{demoAssets ? tx("ตัวอย่าง ยังไม่ได้เชื่อม CMMS", "Sample, CMMS not wired") : tx("ยังไม่ได้เชื่อมระบบซ่อมบำรุง", "Maintenance system not connected")}</small>
          </dd>
        </div>
      </dl>

      <section className="hx-block" aria-labelledby="hx-stock-h">
        <h2 id="hx-stock-h" className="hx-h2">{tx("สต็อกยาและรหัสยา 24 หลัก (TMT)", "Pharmacy stock levels (24-digit drug code)")}</h2>
        <div className="hx-scroll hx-stock-scroll" role="region" aria-labelledby="hx-stock-h" tabIndex={0}>
          <table className="hx-statement" data-testid="pharmacy-stock">
            <thead>
              <tr>
                <th scope="col">{tx("รายการและรหัสยา", "Drug & code")}</th>
                <th scope="col" className="hx-num">{tx("แพ็ก / เศษ", "Packs / loose")}</th>
                <th scope="col" className="hx-num">{tx("รวมหน่วยจ่าย", "Base qty")}</th>
                <th scope="col" className="hx-num">{tx("มูลค่าทุน (บาท)", "Cost value (THB)")}</th>
              </tr>
            </thead>
            <tbody>
              {pharmacy.stock_levels.map((s) => (
                <tr key={s.drug_code} {...stockRec.rowProps(s)}>
                  <th scope="row">
                    {s.name ?? s.drug_code}
                    <span className="hx-sub tabular-nums">{s.drug_code}</span>
                  </th>
                  <td className="hx-num tabular-nums">{fmtPacks(s)}</td>
                  <td className="hx-num tabular-nums">{fmtQtyUnit(s.qty_base, s.base_unit)}</td>
                  <td className="hx-num tabular-nums">{fmtCost(s.value_satang)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>

      <section className="hx-block" aria-labelledby="hx-fefo-h">
        <h2 id="hx-fefo-h" className="hx-h2">{tx("แจ้งเตือนวันหมดอายุและการกักจ่าย (ล่วงหน้า 90 วัน)", "Expiry and recall alerts (90 days ahead)")}</h2>
        <div className="hx-scroll">
          <table className="hx-statement" data-testid="fefo-lots">
            <thead>
              <tr>
                <th scope="col">{tx("รายการและรหัสยา", "Drug & code")}</th>
                <th scope="col">{tx("ล็อต / คลัง", "Lot / location")}</th>
                <th scope="col">{tx("วันหมดอายุ", "Expiry")}</th>
                <th scope="col" className="hx-num">{tx("คงเหลือ (หน่วยจ่าย)", "On hand (base)")}</th>
                <th scope="col">{tx("สถานะ", "Status")}</th>
              </tr>
            </thead>
            <tbody>
              {pharmacy.expiry_alerts.map((a) => {
                const st = expiryStatus(a);
                return (
                  <tr key={a.lot_no} data-status={a.status} {...lotRec.rowProps(a)}>
                    <th scope="row">
                      {drugName.get(a.drug_code) ?? a.drug_code}
                      <span className="hx-sub tabular-nums">{a.drug_code}</span>
                    </th>
                    <td className="tabular-nums">
                      {a.lot_no}
                      <span className="hx-sub">{a.location}</span>
                    </td>
                    <td>
                      {fmtDate(a.expiry, th)}
                      <span className="hx-sub">
                        {!Number.isSafeInteger(a.days_left)
                          ? "—"
                          : a.days_left < 0
                            ? tx(`หมดอายุ ${-a.days_left} วัน`, `${-a.days_left} days ago`)
                            : tx(`อีก ${a.days_left} วัน`, `in ${a.days_left} days`)}
                      </span>
                    </td>
                    <td className="hx-num tabular-nums">{fmtQty(a.qty_base)}</td>
                    <td>
                      <Status tone={st.tone}>{pick(st.label)}</Status>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </section>

      {pharmacy.recalls.length > 0 || pharmacy.cold_chain_alerts.length > 0 ? (
        <div className="hx-split is-even">
          {pharmacy.recalls.length > 0 ? (
            <section className="hx-block" aria-labelledby="hx-recall-h">
              <h2 id="hx-recall-h" className="hx-h2">{tx("การติดตามล็อตเรียกคืน", "Lot recall trace")}</h2>
              {pharmacy.recalls.map((rec) => (
                <div key={rec.lot_no} className="hx-block">
                  <p className="hx-note">
                    <strong>{rec.lot_no}</strong> ({drugName.get(rec.drug_code) ?? rec.drug_code}):{" "}
                    {tx(
                      `กักคงคลัง ${fmtCount(rec.quarantined_qty_base)} หน่วย · จ่ายออกแล้ว ${fmtCount(rec.issued_qty_base)} หน่วย`,
                      `quarantined ${fmtCount(rec.quarantined_qty_base)} units · issued ${fmtCount(rec.issued_qty_base)} units`,
                    )}
                  </p>
                  <div className="hx-scroll">
                    <table className="hx-statement">
                      <thead>
                        <tr>
                          <th scope="col">{tx("เลขอ้างอิงรับบริการ", "Encounter ref")}</th>
                          <th scope="col" className="hx-num">{tx("จำนวนที่จ่าย", "Issued qty")}</th>
                        </tr>
                      </thead>
                      <tbody>
                        {rec.issued.map((item) => (
                          <tr key={item.encounter_ref}>
                            <th scope="row" className="tabular-nums">{item.encounter_ref}</th>
                            <td className="hx-num tabular-nums">{fmtCount(item.qty_base)}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </div>
              ))}
            </section>
          ) : null}

          {pharmacy.cold_chain_alerts.length > 0 ? (
            <section className="hx-block" aria-labelledby="hx-cold-h">
              <h2 id="hx-cold-h" className="hx-h2">{tx("แจ้งเตือนอุณหภูมิตู้เย็นยา (2–8 °C)", "Cold-chain excursion log (2–8 °C)")}</h2>
              <div className="hx-scroll">
                <table className="hx-statement" data-testid="cold-chain-alerts">
                  <thead>
                    <tr>
                      <th scope="col">{tx("ตู้เย็น", "Location")}</th>
                      <th scope="col">{tx("ช่วงอุณหภูมิ", "Min–max")}</th>
                      <th scope="col" className="hx-num">{tx("ระยะเวลา", "Duration")}</th>
                      <th scope="col">{tx("สถานะ", "State")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {pharmacy.cold_chain_alerts.map((c) => (
                      <tr key={`${c.location}-${c.started_at}`}>
                        <th scope="row">
                          {c.location}
                          <span className="hx-sub">{tx(`${fmtCount(c.readings)} ครั้งที่อ่านเกินช่วง`, `${fmtCount(c.readings)} out-of-range readings`)}</span>
                        </th>
                        <td className="tabular-nums">{fmtTempRange(c.min_milli_c, c.max_milli_c)}</td>
                        <td className="hx-num tabular-nums">{fmtDuration(c.duration_seconds)}</td>
                        <td>
                          <Status tone={c.open ? "crit" : "warn"}>
                            {c.open ? tx("ยังเกินช่วง รอตรวจ", "Open, review fridge") : tx("กลับสู่ช่วงปกติ (รอเภสัชกรทบทวน)", "Recovered, review")}
                          </Status>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <p className="hx-note">
                {tx(
                  "แจ้งเตือนเพื่อตรวจสอบตู้เย็นเท่านั้น ระบบไม่ตัดสินว่ายาคงคุณภาพหรือต้องทำลาย",
                  "Flags fridge excursions for pharmacist inspection only; never decides whether stock remains usable.",
                )}
              </p>
            </section>
          ) : null}
        </div>
      ) : null}

      <section className="hx-block" aria-labelledby="hx-cmms-h">
        <h2 id="hx-cmms-h" className="hx-h2">{tx("งานบำรุงรักษาเครื่องมือแพทย์", "Medical equipment maintenance")}</h2>
        {demoAssets ? (
          <p className="hx-note">
            {tx(
              "ตารางบำรุงรักษาและสอบเทียบตัวอย่าง (ยังไม่ได้เชื่อมระบบซ่อมบำรุง)",
              "Illustrative maintenance and calibration schedule (the maintenance system is not connected yet).",
            )}
          </p>
        ) : (
          <p className="hx-note" data-testid="cmms-none">
            {tx(
              "ยังไม่ได้เชื่อมระบบซ่อมบำรุง จึงยังไม่มีรายการเครื่องมือแพทย์ให้แสดง",
              "The maintenance system is not connected, so there is no equipment to show yet.",
            )}
          </p>
        )}
        {demoAssets ? <div className="hx-scroll">
          <table className="hx-statement" data-testid="cmms-assets">
            <thead>
              <tr>
                <th scope="col">{tx("เครื่องมือและรหัสสินทรัพย์", "Equipment and asset tag")}</th>
                <th scope="col">{tx("ศูนย์ต้นทุน", "Cost centre")}</th>
                <th scope="col">{tx("บำรุงรักษาครั้งถัดไป", "Next maintenance")}</th>
                <th scope="col">{tx("สอบเทียบครั้งถัดไป", "Next calibration")}</th>
                <th scope="col" className="hx-num">{tx("ใบสั่งงาน", "Work orders")}</th>
                <th scope="col" className="hx-num">{tx("มูลค่าตามบัญชี (บาท)", "Book value (THB)")}</th>
                <th scope="col">{tx("สถานะ", "Status")}</th>
              </tr>
            </thead>
            <tbody>
              {assets.map((a) => {
                const alert = assetAlert(a, asOf);
                return (
                  <tr key={a.asset_tag} data-status={alert} {...assetRec.rowProps(a)}>
                    <th scope="row">
                      {pick(a.device)}
                      <span className="hx-sub tabular-nums">{a.asset_tag}</span>
                    </th>
                    <td className="tabular-nums">{a.cost_center}</td>
                    <td>
                      {fmtDate(a.pm_due_date, th)}
                      <span className="hx-sub">{dueIn(a.pm_due_date)}</span>
                    </td>
                    <td>
                      {fmtDate(a.calibration_due_date, th)}
                      <span className="hx-sub">{dueIn(a.calibration_due_date)}</span>
                    </td>
                    <td className="hx-num tabular-nums">{fmtCount(a.open_work_orders)}</td>
                    <td className="hx-num tabular-nums">{fmtCost(a.book_value_satang)}</td>
                    <td>
                      <Status tone={assetTone(alert)}>{pick(ASSET_LABEL[alert])}</Status>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div> : null}
      </section>
    </div>
  );
}
