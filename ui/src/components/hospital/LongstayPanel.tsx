import { fitFigure } from "../../lib/fitFigure";
import type { ReactNode } from "react";
import type { LongstayRun } from "../../lib/hospitalApi";
import { useRecordView } from "../RecordView";
import { fmtMinor } from "./engine";
import { fmtBaht, fmtDate, Status, sumSatang, useTx } from "./ui";

export const occupancyBps = (run?: LongstayRun): number => run?.occupancy_bps ?? 0;

/** `jumps` are the page's router links, passed in so this panel stays free of router context. */
export function LongstayPanel({ longstay, jumps }: { longstay?: LongstayRun; jumps: ReactNode }) {
  const { th, tx } = useTx();
  const invoiceRec = useRecordView<LongstayRun["invoices"][number]>((inv) => [
    { label: tx("เลขที่ใบแจ้งหนี้", "Invoice"), value: inv.invoice_ref },
    { label: tx("สัญญา", "Contract"), value: inv.contract_ref },
    { label: tx("ห้องพัก", "Room"), value: tx(`ห้อง ${inv.unit_ref}`, `Room ${inv.unit_ref}`) },
    { label: tx("แพ็กเกจ", "Package"), value: inv.package_code },
    { label: tx("วันคิดเงิน", "Days billed"), value: `${inv.days_billed}/${inv.days_in_month}` },
    { label: tx("ฐาน VAT 7%", "VATable base"), value: fmtBaht(inv.vatable_satang) },
    { label: tx("ส่วนยกเว้น VAT", "Exempt care"), value: fmtBaht(inv.exempt_satang) },
    { label: tx("VAT 7%", "VAT 7%"), value: fmtBaht(inv.vat_satang) },
    { label: tx("ยอดสุทธิ", "Total"), value: fmtBaht(inv.total_satang) },
  ]);

  if (!longstay) {
    return (
      <div className="hx-stack">
        <div className="hx-row" style={{ justifyContent: "space-between" }}>
          <p className="hx-note">{tx("ยังไม่มีรอบบิลดูแลระยะยาวในงวดนี้", "No long-stay billing run is loaded for this period.")}</p>
          <div className="hx-row">{jumps}</div>
        </div>
      </div>
    );
  }

  const exVat = [longstay.vatable_satang, longstay.exempt_satang];
  const occupancy = longstay.occupancy_bps;
  const byPkg = new Map<string, LongstayRun["invoices"]>();
  for (const inv of longstay.invoices) byPkg.set(inv.package_code, [...(byPkg.get(inv.package_code) ?? []), inv]);
  const packages = [...byPkg].map(([package_code, invs]) => {
    const total = (key: "vatable_satang" | "exempt_satang" | "vat_satang" | "total_satang") => sumSatang(invs.map((inv) => inv[key]));
    return { package_code, contracts: invs.length, vatable: total("vatable_satang"), exempt: total("exempt_satang"), vat: total("vat_satang"), total: total("total_satang") };
  });

  return (
    <div className="hx-stack">
      {invoiceRec.view}
      <div className="hx-row" style={{ justifyContent: "space-between" }}>
        <p className="hx-note">
          {tx(
            `โครงการนำร่องดูแลระยะยาว งวด ${fmtDate(longstay.period, th)}: คิดค่าบริการรายเดือนแบบเฉลี่ยรายวัน แยกส่วนเสีย VAT 7% และส่วนการแพทย์ที่ยกเว้น VAT`,
            `Long-stay care pilot billing run for ${fmtDate(longstay.period, th)}: day-prorated monthly contracts splitting 7% VATable stay from VAT-exempt medical care.`,
          )}
        </p>
        <div className="hx-row">{jumps}</div>
      </div>

      <dl className="hx-figures">
        <div>
          <dt>{tx("อัตราเข้าพัก (วัน-ห้อง)", "Room-day occupancy")}</dt>
          <dd ref={fitFigure} className="tabular-nums" data-testid="longstay-occupancy">
            {Number.isSafeInteger(occupancy) ? `${fmtMinor(occupancy)}%` : "—"}
            <small>{tx(`${longstay.occupied_unit_days} จาก ${longstay.available_unit_days} วัน-ห้อง`, `${longstay.occupied_unit_days} of ${longstay.available_unit_days} room-days`)}</small>
          </dd>
          <div className="cl-meter-track" style={{ marginTop: 8 }} role="presentation">
            <div className="cl-meter-fill" style={{ width: `${Number.isSafeInteger(occupancy) ? occupancy / 100 : 0}%` }} />
          </div>
        </div>
        <div>
          <dt>{tx("รายได้ประจำเดือน (ไม่รวม VAT)", "Monthly recurring revenue (ex-VAT)")}</dt>
          <dd ref={fitFigure} className="tabular-nums" data-testid="longstay-mrr">
            {fmtBaht(sumSatang(exVat))}
            <small>{tx(`${longstay.invoices.length} สัญญา (${fmtBaht(longstay.exempt_satang)} ยกเว้น VAT)`, `${longstay.invoices.length} contracts (${fmtBaht(longstay.exempt_satang)} exempt)`)}</small>
          </dd>
        </div>
        <div>
          <dt>{tx("ภาษีขาย 7%", "Output VAT (7%)")}</dt>
          <dd ref={fitFigure} className="tabular-nums">{fmtBaht(longstay.vat_satang)}</dd>
        </div>
        <div>
          <dt>{tx("ยอดเรียกเก็บรวม VAT", "Total billed incl. VAT")}</dt>
          <dd ref={fitFigure} className="tabular-nums" data-testid="longstay-total">
            {fmtBaht(longstay.total_satang)}
            <small>{tx(`ประมาณการทั้งปี (ไม่รวม VAT) ${fmtBaht(sumSatang(exVat, 12))}`, `Annualised ex-VAT ${fmtBaht(sumSatang(exVat, 12))}`)}</small>
          </dd>
        </div>
      </dl>

      <section className="hx-block" aria-labelledby="hx-pkg-h">
        <h2 id="hx-pkg-h" className="hx-h2">{tx("สรุปตามแพ็กเกจรายเดือน", "Breakdown by monthly package")}</h2>
        <div className="hx-scroll">
          <table className="hx-statement" data-testid="longstay-packages">
            <thead>
              <tr>
                <th scope="col">{tx("แพ็กเกจ", "Package")}</th>
                <th scope="col" className="hx-num">{tx("สัญญา", "Contracts")}</th>
                <th scope="col" className="hx-num">{tx("ฐาน VAT 7%", "VATable base")}</th>
                <th scope="col" className="hx-num">{tx("ส่วนยกเว้น VAT", "Exempt care")}</th>
                <th scope="col" className="hx-num">{tx("VAT 7%", "VAT 7%")}</th>
                <th scope="col" className="hx-num">{tx("รวมเรียกเก็บ", "Total billed")}</th>
              </tr>
            </thead>
            <tbody>
              {packages.map((p) => (
                <tr key={p.package_code}>
                  <th scope="row" className="tabular-nums">{p.package_code}</th>
                  <td className="hx-num tabular-nums">{p.contracts}</td>
                  <td className="hx-num tabular-nums">{fmtBaht(p.vatable)}</td>
                  <td className="hx-num tabular-nums">{fmtBaht(p.exempt)}</td>
                  <td className="hx-num tabular-nums">{fmtBaht(p.vat)}</td>
                  <td className="hx-num tabular-nums">{fmtBaht(p.total)}</td>
                </tr>
              ))}
            </tbody>
            <tfoot>
              <tr>
                <th scope="row">{tx("รวมทั้งรอบ", "Run total")}</th>
                <td className="hx-num tabular-nums">{longstay.invoices.length}</td>
                <td className="hx-num tabular-nums">{fmtBaht(longstay.vatable_satang)}</td>
                <td className="hx-num tabular-nums">{fmtBaht(longstay.exempt_satang)}</td>
                <td className="hx-num tabular-nums">{fmtBaht(longstay.vat_satang)}</td>
                <td className="hx-num tabular-nums">{fmtBaht(longstay.total_satang)}</td>
              </tr>
            </tfoot>
          </table>
        </div>
      </section>

      <section className="hx-block" aria-labelledby="hx-lsinv-h">
        <h2 id="hx-lsinv-h" className="hx-h2">{tx("ใบแจ้งหนี้รายสัญญา (คำนวณเฉลี่ยตามวันจริง)", "Contract invoices (day-prorated)")}</h2>
        <div className="hx-scroll">
          <table className="hx-statement" data-testid="longstay-invoices">
            <thead>
              <tr>
                <th scope="col">{tx("เลขที่ใบแจ้งหนี้", "Invoice")}</th>
                <th scope="col">{tx("ห้องพัก / แพ็กเกจ", "Room / Package")}</th>
                <th scope="col" className="hx-num">{tx("วันคิดเงิน", "Days billed")}</th>
                <th scope="col" className="hx-num">{tx("ฐาน VAT + ยกเว้น", "Ex-VAT base")}</th>
                <th scope="col" className="hx-num">{tx("VAT 7%", "VAT 7%")}</th>
                <th scope="col" className="hx-num">{tx("ยอดสุทธิ", "Total")}</th>
              </tr>
            </thead>
            <tbody>
              {longstay.invoices.map((inv) => {
                const prorated = inv.days_billed < inv.days_in_month;
                return (
                  <tr key={inv.invoice_ref} {...invoiceRec.rowProps(inv)}>
                    <th scope="row" className="tabular-nums">
                      {inv.invoice_ref}
                      <span className="hx-sub">{inv.contract_ref}</span>
                    </th>
                    <td className="tabular-nums">
                      {tx(`ห้อง ${inv.unit_ref}`, `Room ${inv.unit_ref}`)}
                      <span className="hx-sub">{tx(`แพ็กเกจ ${inv.package_code}`, `Package ${inv.package_code}`)}</span>
                    </td>
                    <td className="hx-num tabular-nums">
                      {inv.days_billed}/{inv.days_in_month}{" "}
                      {prorated ? <Status tone="info">{tx("เฉลี่ยรายวัน", "Prorated")}</Status> : null}
                    </td>
                    <td className="hx-num tabular-nums">{fmtBaht(sumSatang([inv.vatable_satang, inv.exempt_satang]))}</td>
                    <td className="hx-num tabular-nums">{fmtBaht(inv.vat_satang)}</td>
                    <td className="hx-num tabular-nums">{fmtBaht(inv.total_satang)}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  );
}
