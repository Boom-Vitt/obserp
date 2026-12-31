import { fitFigure } from "../../lib/fitFigure";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useState, type FormEvent } from "react";
import type { EntitySummary, RevenueClass, VatRequest, VatResult, VatRule } from "../../lib/hospitalApi";
import { fmtMinor, parseBaht, REVENUE_CLASSES } from "./engine";
import { errorAdvice, runVat, useRequestGuard, type Source } from "./source";
import { BahtField, EngineNote, entityName, fmtBaht, fmtDate, Status, sumSatang, useTx, type Bilingual } from "./ui";

const CLASS_LABEL: Record<RevenueClass, Bilingual> = {
  MEDICAL: { th: "ค่ารักษาพยาบาล OPD/IPD (ยกเว้น ม.81(1)(ญ))", en: "OPD/IPD medical services (exempt Sec. 81(1)(ญ))" },
  COSMETIC: { th: "ศัลยกรรมและเวชศาสตร์ความงาม", en: "Cosmetic and aesthetic procedures" },
  RETAIL: { th: "ร้านค้า OTC และเวชภัณฑ์ขายปลีก", en: "Retail OTC and pharmacy shop" },
  CAFETERIA: { th: "ศูนย์อาหารและเครื่องดื่ม", en: "Cafeteria and food court" },
  PARKING: { th: "ค่าจอดรถ", en: "Parking" },
  RENTAL: { th: "ค่าเช่าพื้นที่", en: "Space rental" },
  LONGSTAY: { th: "แพ็กเกจดูแลระยะยาวและส่งเสริมสุขภาพ", en: "Long-stay care and wellness packages" },
};

const RULE_TEXT: Record<VatRule, Bilingual> = {
  EXEMPT_GE_90: {
    th: "รายได้ยกเว้นถึง 90% จึงไม่นำภาษีซื้อส่วนกลางมาเครดิตใน ภ.พ.30 และบันทึกเป็นรายจ่ายทางภาษีทั้งจำนวน",
    en: "Exempt revenue reaches 90%, so no common input VAT is credited on PP30. All of it is booked as a tax-deductible expense.",
  },
  VATABLE_GE_90: {
    th: "รายได้ที่เสีย VAT ถึง 90% จึงนำภาษีซื้อส่วนกลางมาเครดิตได้ทั้งจำนวน",
    en: "Taxable revenue reaches 90%, so all common input VAT is credited.",
  },
  APPORTIONED: {
    th: "ยังไม่ถึงเกณฑ์ 90% (หรือเลือกเฉลี่ยตามสัดส่วน) จึงเฉลี่ยภาษีซื้อส่วนกลางตามสัดส่วนรายได้ที่เสีย VAT",
    en: "Below the 90% threshold (or pro-rata elected), so common input VAT is apportioned by the taxable share of revenue.",
  },
};

interface Form {
  amounts: Record<RevenueClass, string>;
  directVatable: string;
  directExempt: string;
  common: string;
  forgo90: boolean;
}

const EMPTY_FORM: Form = {
  amounts: Object.fromEntries(REVENUE_CLASSES.map((c) => [c, "0.00"])) as Record<RevenueClass, string>,
  directVatable: "0.00",
  directExempt: "0.00",
  common: "0.00",
  forgo90: false,
};

function toForm(mv?: VatResult): Form {
  if (!mv) return EMPTY_FORM;
  const amounts = { ...EMPTY_FORM.amounts };
  amounts.MEDICAL = fmtMinor(mv.exempt_revenue_satang);
  for (const v of mv.vatable_revenue_by_class) amounts[v.class] = fmtMinor(v.amount_satang);
  return {
    amounts,
    directVatable: fmtMinor(mv.direct_vatable_input_vat_satang),
    directExempt: fmtMinor(mv.direct_exempt_input_vat_satang),
    common: fmtMinor(mv.common_input_vat_satang),
    forgo90: false,
  };
}

function readForm(f: Form): VatRequest | null {
  const directVatable = parseBaht(f.directVatable);
  const directExempt = parseBaht(f.directExempt);
  const common = parseBaht(f.common);
  if (directVatable === null || directExempt === null || common === null) return null;
  const revenue: VatRequest["revenue"] = [];
  for (const cls of REVENUE_CLASSES) {
    const satang = parseBaht(f.amounts[cls]);
    if (satang === null) return null;
    if (satang > 0) revenue.push({ class: cls, amount_satang: satang });
  }
  return {
    revenue,
    direct_vatable_input_vat_satang: directVatable,
    direct_exempt_input_vat_satang: directExempt,
    common_input_vat_satang: common,
    forgo_90_rule: f.forgo90,
  };
}

export function MixedVatPanel({
  entity,
  entities,
  asOf,
  source,
}: {
  entity?: EntitySummary;
  entities: EntitySummary[];
  asOf: string;
  source: Source;
}) {
  const { th, tx, pick } = useTx();
  const registrants = entities.filter((e) => e.mixed_vat !== undefined);
  const [pickedId, setPickedId] = useState(entity?.mixed_vat ? entity.id : registrants[0]?.id ?? entity?.id);
  const active = entity?.mixed_vat ? entity : registrants.find((e) => e.id === pickedId) ?? registrants[0];
  const mv = active?.mixed_vat;

  const [form, setForm] = useState<Form>(() => toForm(mv));
  const [submitted, setSubmitted] = useState<VatRequest | null>(null);
  const [tries, setTries] = useState(0);
  // Each submit asks again: an unchanged retry after a failed call must reach the server, not replay the error.
  const submit = (next: VatRequest) => {
    setSubmitted(next);
    setTries((n) => n + 1);
  };

  useEffect(() => {
    setForm(toForm(mv));
    setSubmitted(null);
  }, [active?.id, active?.revenue_satang, active?.output_vat_satang]);

  const whatIf = submitted !== null;
  // Answers are kept for this source and this mount only: a remount or a switch always asks again.
  const { stamp } = useRequestGuard(source);
  const calc = useQuery({
    queryKey: ["hospital", "vat", stamp, active?.id ?? "", submitted, tries],
    queryFn: () => runVat(source === "live", submitted as VatRequest),
    enabled: Boolean(mv) && whatIf,
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
  });

  if (!active || !mv) {
    return (
      <p className="hx-note">
        {tx("ยังไม่มีข้อมูลการยื่น ภ.พ.30 สำหรับกิจการนี้", "No VAT registrant data is available for this selection.")}
      </p>
    );
  }

  const request = readForm(form);
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (request) submit(request);
  };

  const reset = () => {
    setForm(toForm(mv));
    setSubmitted(null);
  };

  // A what-if shows only its own answer: never the booked figures while pending or after a failure.
  const answer = whatIf ? calc.data : { data: mv, source };
  const r = answer?.data;
  const exemptPct = r ? `${fmtMinor(r.exempt_ratio_bps)}%` : "";
  const month = fmtDate(asOf.slice(0, 7), th);

  return (
    <div className="hx-stack">
      {!entity?.mixed_vat && registrants.length > 0 ? (
        <div className="hx-block">
          <p className="hx-note">
            {tx(
              "ภ.พ.30 และกฎ 90% ยื่นแยกตามนิติบุคคลผู้จดทะเบียน VAT เลือกกิจการเพื่อดูและจำลองการเฉลี่ยภาษีซื้อ",
              "PP30 and the 90% rule are filed per VAT registrant. Pick an entity to inspect or run a what-if.",
            )}
          </p>
          <div className="hx-seg" role="group" aria-label={tx("เลือกผู้เสียภาษี VAT", "Choose VAT registrant")}>
            {registrants.map((reg) => (
              <button
                key={reg.id}
                type="button"
                aria-pressed={active.id === reg.id}
                onClick={() => setPickedId(reg.id)}
              >
                {entityName(reg, th)}
              </button>
            ))}
          </div>
        </div>
      ) : null}

      <div className="hx-split">
        <form className="hx-stack" onSubmit={onSubmit} noValidate>
          <section className="hx-block" aria-labelledby="hx-vatrev-h">
            <h2 id="hx-vatrev-h" className="hx-h2">
              {tx(`รายได้เดือนภาษี ${month} — ${entityName(active, th)} (ไม่รวม VAT)`, `Tax month ${month} revenue — ${entityName(active, th)} (ex-VAT)`)}
            </h2>
            <div className="hx-scroll">
              <table className="hx-statement">
                <thead>
                  <tr>
                    <th scope="col">{tx("ประเภทรายได้", "Revenue class")}</th>
                    <th scope="col">{tx("ภาษีมูลค่าเพิ่ม", "VAT treatment")}</th>
                    <th scope="col" className="hx-num">{tx("จำนวนเงิน (บาท)", "Amount (THB)")}</th>
                  </tr>
                </thead>
                <tbody>
                  {REVENUE_CLASSES.map((cls) => (
                    <tr key={cls}>
                      <th scope="row" id={`hx-vat-${cls}`}>
                        {pick(CLASS_LABEL[cls])}
                      </th>
                      <td>{cls === "MEDICAL" ? tx("ยกเว้น ม.81(1)(ญ)", "Exempt, Sec. 81(1)(ญ)") : tx("เสีย VAT 7%", "VAT 7%")}</td>
                      <td className="hx-num">
                        <span className="hx-field">
                          <input
                            className="tabular-nums"
                            inputMode="decimal"
                            autoComplete="off"
                            aria-labelledby={`hx-vat-${cls}`}
                            aria-invalid={parseBaht(form.amounts[cls]) === null}
                            value={form.amounts[cls]}
                            onChange={(e) =>
                              setForm((f) => ({
                                ...f,
                                amounts: { ...f.amounts, [cls]: e.target.value },
                              }))
                            }
                          />
                        </span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>

          <section className="hx-block" aria-labelledby="hx-vatin-h">
            <h2 id="hx-vatin-h" className="hx-h2">{tx("ภาษีซื้อของเดือน", "Input VAT for the month")}</h2>
            <div className="hx-form">
              <BahtField label={tx("ใช้กับกิจการที่เสีย VAT โดยตรง", "Directly for taxable activity")} value={form.directVatable} onChange={(v) => setForm((f) => ({ ...f, directVatable: v }))} invalid={parseBaht(form.directVatable) === null} />
              <BahtField label={tx("ใช้กับกิจการยกเว้นโดยตรง", "Directly for exempt activity")} value={form.directExempt} onChange={(v) => setForm((f) => ({ ...f, directExempt: v }))} invalid={parseBaht(form.directExempt) === null} />
              <BahtField label={tx("ส่วนกลาง ใช้ร่วมกันทั้งสองกิจการ", "Common, shared by both")} value={form.common} onChange={(v) => setForm((f) => ({ ...f, common: v }))} invalid={parseBaht(form.common) === null} />
            </div>
            <label className="hx-row">
              <input
                type="checkbox"
                checked={form.forgo90}
                onChange={(e) => setForm((f) => ({ ...f, forgo90: e.target.checked }))}
              />
              <span>{tx("สละสิทธิ์กฎ 90% และเฉลี่ยภาษีซื้อตามสัดส่วนรายได้", "Forgo 90% rule and apportion pro-rata")}</span>
            </label>
            <div className="hx-row">
              <button type="submit" className="cl-btn cl-btn-primary" disabled={!request} data-testid="vat-calculate">
                {tx("คำนวณ VAT ผสม", "Calculate mixed VAT")}
              </button>
            </div>
            {request ? null : (
              <p className="hx-error" role="alert">
                {tx("กรอกจำนวนเงินเป็นบาท ไม่ติดลบ ทศนิยมไม่เกิน 2 ตำแหน่ง", "Enter non-negative baht amounts with at most 2 decimals.")}
              </p>
            )}
          </section>
        </form>

        <div className="hx-stack">
          {calc.isError ? (
            <p className="hx-error" role="alert">
              {pick(errorAdvice(calc.error))}
            </p>
          ) : null}
          <section className="hx-block" aria-labelledby="hx-vatout-h">
            <h2 id="hx-vatout-h" className="hx-h2">{tx("กฎ 90% และการเฉลี่ยภาษีซื้อ", "The 90% rule and input VAT apportionment")}</h2>
            {whatIf ? (
              <div className="hx-row" data-testid="vat-whatif">
                <Status tone="info">{tx("ผลจำลอง ไม่ใช่ยอดที่บันทึกบัญชีของเดือนนี้", "A what-if result, not this month's booked figures")}</Status>
                <button type="button" className="cl-btn" onClick={reset}>
                  {tx("กลับไปใช้ยอดของเดือน", "Back to the month's figures")}
                </button>
              </div>
            ) : null}
            {!answer || !r ? (
              calc.isError ? null : (
                <p className="hx-note" role="status">
                  {tx("กำลังคำนวณ…", "Calculating…")}
                </p>
              )
            ) : (
              <>
                <dl className="hx-figures">
                  <div>
                    <dt>{tx("สัดส่วนรายได้ยกเว้น", "Exempt share of revenue")}</dt>
                    <dd ref={fitFigure} className="tabular-nums" data-testid="vat-exempt-ratio">
                      {exemptPct}
                    </dd>
                  </div>
                  <div>
                    <dt>{tx("ผลตามกฎ 90%", "90% rule outcome")}</dt>
                    <dd>
                      <Status tone={r.rule === "EXEMPT_GE_90" ? "warn" : r.rule === "VATABLE_GE_90" ? "ok" : "info"}>
                        <span data-testid="vat-rule">
                          {r.rule === "EXEMPT_GE_90"
                            ? tx("ไม่เครดิตภาษีซื้อส่วนกลาง", "No common credit")
                            : r.rule === "VATABLE_GE_90"
                              ? tx("เครดิตส่วนกลางทั้งจำนวน", "Full common credit")
                              : tx("เฉลี่ยตามสัดส่วน", "Apportioned")}
                        </span>
                      </Status>
                    </dd>
                  </div>
                </dl>
                <div
                  className="hx-ratio"
                  role="img"
                  aria-label={tx(`รายได้ยกเว้น ${exemptPct} เทียบเกณฑ์ 90%`, `Exempt revenue ${exemptPct} against the 90% threshold`)}
                >
                  <div className="hx-ratio-fill" style={{ width: `${r.exempt_ratio_bps / 100}%` }} />
                  <div className="hx-ratio-mark">
                    <span>{tx("เกณฑ์ 90%", "90% threshold")}</span>
                  </div>
                </div>
                <p className="hx-note">{pick(RULE_TEXT[r.rule])}</p>
                <div className="hx-scroll">
                  <table className="hx-statement" data-testid="vat-result">
                    <tbody>
                      <tr>
                        <th scope="row">{tx("รายได้ยกเว้น VAT (บริการรักษาพยาบาล)", "VAT-exempt revenue (medical services)")}</th>
                        <td className="hx-num tabular-nums">{fmtBaht(r.exempt_revenue_satang)}</td>
                      </tr>
                      <tr>
                        <th scope="row">{tx("รายได้ที่เสีย VAT 7% (ความงาม ดูแลระยะยาว ร้านค้า ค่าเช่า)", "Revenue at VAT 7% (cosmetic, long-stay care, retail, rental)")}</th>
                        <td className="hx-num tabular-nums">{fmtBaht(r.vatable_revenue_satang)}</td>
                      </tr>
                      <tr>
                        <th scope="row">{tx("ภาษีขาย 7%", "Output VAT at 7%")}</th>
                        <td className="hx-num tabular-nums">{fmtBaht(r.output_vat_satang)}</td>
                      </tr>
                      <tr>
                        <th scope="row">{tx("ภาษีซื้อส่วนกลางที่เครดิตได้", "Common input VAT credited")}</th>
                        <td className="hx-num tabular-nums">{fmtBaht(r.common_claimable_satang)}</td>
                      </tr>
                      <tr>
                        <th scope="row">{tx("ภาษีซื้อส่วนกลางที่เครดิตไม่ได้", "Common input VAT not credited")}</th>
                        <td className="hx-num tabular-nums">{fmtBaht(r.common_disallowed_satang)}</td>
                      </tr>
                      <tr>
                        <th scope="row">{tx("ภาษีซื้อที่เครดิตใน ภ.พ.30 รวม", "Total input VAT credited on PP30")}</th>
                        <td className="hx-num tabular-nums">{fmtBaht(sumSatang([r.claimable_input_vat_satang], -1))}</td>
                      </tr>
                      <tr>
                        <th scope="row">{tx("ภาษีซื้อที่ถือเป็นรายจ่ายทางภาษี (ภ.ง.ด.50)", "Input VAT booked as a deductible expense (CIT)")}</th>
                        <td className="hx-num tabular-nums">{fmtBaht(r.cit_deductible_expense_satang)}</td>
                      </tr>
                    </tbody>
                    <tfoot>
                      <tr>
                        <th scope="row">
                          {r.pp30_net_vat_payable_satang < 0
                            ? tx("ภ.พ.30 เครดิตภาษียกไปเดือนถัดไป", "PP30 credit carried forward")
                            : tx("ภ.พ.30 ภาษีที่ต้องชำระ", "PP30 VAT payable")}
                        </th>
                        <td className="hx-num tabular-nums" data-testid="vat-net">
                          {fmtBaht(r.pp30_net_vat_payable_satang)}
                        </td>
                      </tr>
                    </tfoot>
                  </table>
                </div>
                <EngineNote source={answer.source} />
              </>
            )}
            <p className="hx-note">
              {tx(
                "อ้างอิง ม.81(1)(ญ) ม.82/6 และประกาศอธิบดีกรมสรรพากรเกี่ยวกับภาษีมูลค่าเพิ่ม ฉบับที่ 29 ฝ่ายบัญชีและที่ปรึกษาภาษียืนยันการเลือกใช้สิทธิ์ก่อนยื่นแบบ",
                "Based on Sec. 81(1)(ญ), Sec. 82/6 and Director-General Notification on VAT No. 29. Finance and the tax adviser confirm the election before filing.",
              )}
            </p>
          </section>
        </div>
      </div>
    </div>
  );
}
