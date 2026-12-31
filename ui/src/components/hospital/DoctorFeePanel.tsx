import { fitFigure } from "../../lib/fitFigure";
import { useQuery } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useRecordView } from "../RecordView";
import type { DfContractResult, DfDoctor, DfDoctorResult, DfRequest, DfResult, IncomeType, PayeeKind } from "../../lib/hospitalApi";
import { fmtMinor, parseBaht } from "./engine";
import { errorAdvice, runDf, useRequestGuard, type Source } from "./source";
import { BahtField, EngineNote, fmtBaht, fmtDate, Status, sumSatang, useTx, type Bilingual } from "./ui";

const TYPES: readonly IncomeType[] = ["40(6)", "40(2)", "40(1)"];

const TYPE_LABEL: Record<IncomeType, Bilingual> = {
  "40(6)": { th: "ม.40(6) วิชาชีพอิสระ", en: "Sec. 40(6) independent profession" },
  "40(2)": { th: "ม.40(2) รับจ้างและค่าเวร", en: "Sec. 40(2) hire of work, shifts" },
  "40(1)": { th: "ม.40(1) เงินเดือน", en: "Sec. 40(1) salary" },
};

const WHT_RULE: Record<IncomeType, Bilingual> = {
  "40(6)": { th: "3% คงที่ ตาม ท.ป.4/2528", en: "Flat 3%, Order Tor Por 4/2528" },
  "40(2)": { th: "อัตราก้าวหน้า ตาม ม.50(1)", en: "Progressive, Sec. 50(1)" },
  "40(1)": { th: "อัตราก้าวหน้า ตาม ม.50(1)", en: "Progressive, Sec. 50(1)" },
};

const EXPENSE_RULE: Record<IncomeType, Bilingual> = {
  "40(6)": { th: "เหมา 60% ไม่มีเพดาน", en: "60% standard, uncapped" },
  "40(2)": { th: "เหมา 50% รวม 40(1) ไม่เกิน ฿100,000", en: "50%, ฿100,000 cap with 40(1)" },
  "40(1)": { th: "เหมา 50% รวม 40(2) ไม่เกิน ฿100,000", en: "50%, ฿100,000 cap with 40(2)" },
};

const PND_LABEL: Record<DfContractResult["wht_form"], Bilingual> = {
  "PND.1": { th: "ภ.ง.ด.1", en: "PND.1" },
  "PND.3": { th: "ภ.ง.ด.3", en: "PND.3" },
  "PND.53": { th: "ภ.ง.ด.53", en: "PND.53" },
};

const TAWI_ITEM: Record<string, Bilingual> = {
  "1": { th: "ข้อ 1 เงินเดือน ค่าจ้าง ตาม ม.40(1)", en: "Item 1: salary and wages, Sec. 40(1)" },
  "2": { th: "ข้อ 2 ค่าธรรมเนียม ค่านายหน้า ตาม ม.40(2)", en: "Item 2: fees and commissions, Sec. 40(2)" },
  "5": { th: "ข้อ 5 เงินได้ที่หัก ณ ที่จ่ายตาม ม.3 เตรส (ค่าวิชาชีพอิสระ)", en: "Item 5: withheld under Sec. 3 tredecim (professional fees)" },
};

interface Form {
  gross: string;
  share: string;
  guarantee: string;
  held: string;
  payee: PayeeKind;
}

const DEFAULT_FORM: Form = {
  gross: "",
  share: "",
  guarantee: "",
  held: "",
  payee: "INDIVIDUAL",
};

function nonNegSatang(v: unknown): number | null {
  return Number.isSafeInteger(v) && (v as number) >= 0 ? (v as number) : null;
}

function roundDiv(num: bigint, den: bigint): bigint {
  return (num * 2n + den) / (den * 2n);
}

function toForm(doc?: DfDoctorResult): Form {
  if (!doc) return DEFAULT_FORM;
  const first = doc.contracts?.[0];
  if (!first) return { gross: "", share: "", guarantee: "", held: "", payee: doc.payee_kind };
  const revenue = nonNegSatang(first.revenue_satang);
  const fixed = nonNegSatang(first.fixed_satang);
  const share = nonNegSatang(first.doctor_share_satang);
  const topUp = nonNegSatang(first.guarantee_top_up_satang);
  const heldGross = sumSatang([nonNegSatang(first.held_insurance_satang), nonNegSatang(first.accrued_satang)]);
  if (revenue === 0 && fixed !== null && fixed > 0) {
    return {
      gross: fmtMinor(fixed),
      share: share === 0 ? "100.00" : "",
      guarantee: topUp === null ? "" : fmtMinor(topUp),
      held: heldGross === 0n ? "0.00" : "",
      payee: doc.payee_kind,
    };
  }
  const gross = revenue === null || (revenue === 0 && fixed === null) ? "" : fmtMinor(revenue);
  let sharePct = "";
  if (revenue !== null && share !== null) {
    if (revenue > 0) {
      const bps = roundDiv(BigInt(share) * 10_000n, BigInt(revenue));
      if (bps <= BigInt(Number.MAX_SAFE_INTEGER)) sharePct = fmtMinor(Number(bps));
    } else if (fixed === 0 && share === 0) {
      sharePct = "70.00";
    }
  }
  const guaranteeMin = topUp === null ? null : topUp === 0 ? 0n : share === null ? null : BigInt(share) + BigInt(topUp);
  const guarantee = guaranteeMin !== null && guaranteeMin <= BigInt(Number.MAX_SAFE_INTEGER) ? fmtMinor(Number(guaranteeMin)) : "";
  let held = "";
  if (heldGross === 0n) {
    held = "0.00";
  } else if (heldGross !== null && heldGross > 0n && revenue !== null && revenue > 0 && share !== null && share > 0) {
    const scaled = roundDiv(heldGross * BigInt(revenue), BigInt(share));
    held = fmtMinor(scaled > BigInt(revenue) ? revenue : Number(scaled));
  }
  return {
    gross,
    share: sharePct,
    guarantee,
    held,
    payee: doc.payee_kind,
  };
}

function buildCompareRequest(period: string, f: Form): { bad: Record<"gross" | "share" | "guarantee" | "held", boolean>; request: DfRequest | null } {
  const gross = parseBaht(f.gross);
  const share = parseBaht(f.share);
  const guarantee = parseBaht(f.guarantee);
  const held = parseBaht(f.held);
  const bad = {
    gross: gross === null,
    share: share === null || share > 10_000,
    guarantee: guarantee === null,
    held: held === null || (gross !== null && held > gross),
  };
  if (gross === null || share === null || guarantee === null || held === null || bad.share || bad.held) {
    return { bad, request: null };
  }
  const collected = gross - held;
  const lines = [
    ...(collected > 0 ? [{ encounter_ref: "CALC-COLLECTED", payer_type: "SELF_PAY" as const, fee_satang: collected, collected: true }] : []),
    ...(held > 0 ? [{ encounter_ref: "CALC-HELD", payer_type: "INSURER_GOP" as const, fee_satang: held, collected: false }] : []),
  ];
  const tiers = [{ up_to_satang: 0, doctor_bps: share }];
  const types: readonly IncomeType[] = f.payee === "JURISTIC" ? ["40(6)"] : TYPES;
  const doctors: DfDoctor[] = types.map((income_type) => ({
    doctor_ref: `CALC-${income_type.replace(/[()]/g, "-")}`,
    payee_kind: f.payee,
    contracts: [
      {
        income_type,
        tiers,
        ...(guarantee > 0 ? { guarantee_min_satang: guarantee } : {}),
        ...(lines.length > 0 ? { lines } : {}),
      },
    ],
  }));
  return { bad, request: { period, doctors } };
}

export function DoctorFeePanel({ df, period, source }: { df?: DfResult; period: string; source: Source }) {
  const { th, tx, pick } = useTx();
  const rows = df?.doctors ?? [];
  const [form, setForm] = useState<Form>(DEFAULT_FORM);
  const [selected, setSelected] = useState(rows[0]?.doctor_ref ?? "");
  const [submitted, setSubmitted] = useState<DfRequest | null>(null);
  const [tries, setTries] = useState(0);
  // Each submit asks again: an unchanged retry after a failed call must reach the server, not replay the error.
  const submit = (next: DfRequest) => {
    setSubmitted(next);
    setTries((n) => n + 1);
  };
  const { bad, request } = buildCompareRequest(period, form);
  const set = (key: keyof Form) => (value: string) => {
    setSubmitted(null);
    setForm((f) => ({ ...f, [key]: value }));
  };
  const editing = form !== DEFAULT_FORM;

  // A comparison belongs to this source and this mount only.
  const { stamp } = useRequestGuard(source);
  const compare = useQuery({
    queryKey: ["hospital", "df", stamp, submitted, tries],
    queryFn: () => runDf(source === "live", submitted as DfRequest),
    enabled: submitted !== null,
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
  });

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (request) submit(request);
  };

  const choose = (doc: DfDoctorResult) => {
    const next = toForm(doc);
    setSelected(doc.doctor_ref);
    setForm(next);
    setSubmitted(null);
  };

  const contractByType = new Map<IncomeType, DfContractResult>();
  for (const doc of compare.data?.data.doctors ?? []) {
    for (const c of doc.contracts) contractByType.set(c.income_type, c);
  }

  const pndTotal = (formKind: DfContractResult["wht_form"]) =>
    sumSatang(rows.flatMap((d) => d.contracts.filter((c) => c.wht_form === formKind).map((c) => c.wht_satang)));

  // A doctor's row is its own screen: opening it loads that doctor into the form and statement.
  const doctorRow = useRecordView<DfDoctorResult>(() => [], choose);
  const chosen = rows.find((r) => r.doctor_ref === selected) ?? rows[0];
  const chosenHeld =
    chosen && Array.isArray(chosen.contracts) && chosen.contracts.length > 0
      ? sumSatang(chosen.contracts.flatMap((c) => [nonNegSatang(c.held_insurance_satang), nonNegSatang(c.accrued_satang)]))
      : null;

  const line = (label: string, value: (c: DfContractResult) => string, text = false) => (
    <tr>
      <th scope="row">{label}</th>
      {TYPES.map((type) => {
        const c = contractByType.get(type);
        return (
          <td key={type} className={text ? "hx-txt" : "hx-num tabular-nums"}>
            {c ? value(c) : "—"}
          </td>
        );
      })}
    </tr>
  );

  return (
    <div className="hx-stack">
      <div className="hx-stack">
        <section className="hx-block" aria-labelledby="hx-dfcalc-h">
          <h2 id="hx-dfcalc-h" className="hx-h2">{tx("เทียบค่าแพทย์ก้อนเดียวกันใน 3 ประเภทเงินได้", "One doctor fee under three income types")}</h2>
          <form className="hx-block" onSubmit={onSubmit} noValidate>
            <div className="hx-form">
              <BahtField label={tx("ค่าแพทย์ที่เรียกเก็บในงวด (บาท)", "Doctor fee billed in the period (THB)")} value={form.gross} onChange={set("gross")} invalid={editing && bad.gross} />
              <BahtField label={tx("ส่วนแบ่งแพทย์ (%)", "Physician share (%)")} value={form.share} onChange={set("share")} invalid={editing && bad.share} />
              <BahtField label={tx("ประกันรายได้ขั้นต่ำ (บาท)", "Guaranteed minimum (THB)")} value={form.guarantee} onChange={set("guarantee")} invalid={editing && bad.guarantee} />
              <BahtField label={tx("ส่วนที่ยังเก็บจากประกันไม่ได้ (บาท)", "Not yet collected from insurers (THB)")} value={form.held} onChange={set("held")} invalid={editing && bad.held} />
            </div>
            <div className="hx-row">
              <div className="hx-seg" role="group" aria-label={tx("ผู้รับเงิน", "Payee")}>
                {(["INDIVIDUAL", "JURISTIC"] as const).map((kind) => (
                  <button
                    key={kind}
                    type="button"
                    aria-pressed={form.payee === kind}
                    onClick={() => set("payee")(kind)}
                  >
                    {kind === "INDIVIDUAL" ? tx("บุคคลธรรมดา", "Individual") : tx("นิติบุคคลของแพทย์", "Physician's company")}
                  </button>
                ))}
              </div>
              <button type="submit" className="cl-btn cl-btn-primary" disabled={!request} data-testid="df-calculate">
                {tx("คำนวณค่าแพทย์", "Calculate doctor fee")}
              </button>
            </div>
            {!editing || request ? null : (
              <p className="hx-error" role="alert">
                {tx(
                  "กรอกจำนวนเงินเป็นบาท ทศนิยมไม่เกิน 2 ตำแหน่ง ส่วนแบ่งไม่เกิน 100% และส่วนที่ยังเก็บไม่ได้ต้องไม่เกินค่าแพทย์ที่เรียกเก็บ",
                  "Enter baht amounts with at most 2 decimals, a share of at most 100%, and an uncollected part no larger than the fee billed.",
                )}
              </p>
            )}
          </form>
          {compare.isError ? (
            <p className="hx-error" role="alert">
              {pick(errorAdvice(compare.error))}
            </p>
          ) : null}
          {compare.data && !compare.isError ? (
            <>
              <div className="hx-scroll" role="region" aria-label={tx("ตารางเปรียบเทียบค่าแพทย์", "Doctor fee comparison table")} tabIndex={0}>
                <table className="hx-statement is-compare hx-df-compare" data-testid="df-compare">
                  <thead>
                    <tr>
                      <th scope="col">{tx("รายการ (บาท)", "Line (THB)")}</th>
                      {TYPES.map((type) => (
                        <th key={type} scope="col" className="hx-num">
                          {pick(TYPE_LABEL[type])}
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    {line(tx("ส่วนแบ่งแพทย์", "Physician share"), (c) => fmtBaht(c.doctor_share_satang))}
                    {line(tx("เติมให้ถึงขั้นต่ำ", "Top-up to the minimum"), (c) => fmtBaht(c.guarantee_top_up_satang))}
                    {line(tx("พักไว้รอเก็บจากประกัน", "Held until insurers pay"), (c) => fmtBaht(sumSatang([c.accrued_satang, c.held_insurance_satang], -1)))}
                    {line(tx("ยอดจ่ายรอบนี้", "Payable this run"), (c) => fmtBaht(c.payable_gross_satang))}
                    {line(tx("หักภาษี ณ ที่จ่าย", "Withholding tax"), (c) => fmtBaht(sumSatang([c.wht_satang], -1)))}
                    {line(tx("วิธีหัก", "Withholding rule"), (c) => pick(WHT_RULE[c.income_type]), true)}
                    {line(tx("แบบยื่น", "Return"), (c) => pick(PND_LABEL[c.wht_form]), true)}
                    {line(tx("ค่าใช้จ่ายของแพทย์", "Physician's deduction"), (c) => pick(EXPENSE_RULE[c.income_type]), true)}
                  </tbody>
                  <tfoot>{line(tx("แพทย์รับสุทธิ", "Net to physician"), (c) => fmtBaht(c.net_payable_satang))}</tfoot>
                </table>
              </div>
              <EngineNote source={compare.data.source} />
            </>
          ) : compare.isError || submitted === null ? null : (
            <p className="hx-note" role="status">
              {tx("กำลังคำนวณ…", "Calculating…")}
            </p>
          )}
          <p className="hx-note">
            {tx(
              "นิติบุคคลใช้ได้เฉพาะเงินได้ ม.40(6) (ภ.ง.ด.53) เงินได้ ม.40(1) และ 40(2) คำนวณแบบก้าวหน้ารวมฐานตาม ม.50(1) ฝ่ายบัญชีและที่ปรึกษาภาษียืนยันกติกาก่อนจ่ายจริง",
              "Corporate payees apply to Sec. 40(6) (PND.53) only. Sec. 40(1) and 40(2) pool regular and variable pay under Sec. 50(1). Finance confirms tax rules before real payouts.",
            )}
          </p>
        </section>
      </div>

      <div className="hx-stack">
        <section className="hx-block" aria-labelledby="hx-dfsum-h">
          <h2 id="hx-dfsum-h" className="hx-h2">
            {tx(`ค่าแพทย์งวด ${fmtDate(df?.period ?? period, th)}`, `Doctor fees for ${fmtDate(df?.period ?? period, th)}`)}
          </h2>
          <dl className="hx-figures">
            {(["PND.3", "PND.53", "PND.1"] as const).map((kind) => (
              <div key={kind}>
                <dt>{tx(`ภาษีนำส่ง ${PND_LABEL[kind].th}`, `Withheld for ${PND_LABEL[kind].en}`)}</dt>
                <dd ref={fitFigure} className="tabular-nums">{fmtBaht(pndTotal(kind))}</dd>
              </div>
            ))}
          </dl>
          {rows.length === 0 ? (
            <p className="hx-note">{tx("ยังไม่มีรอบจ่ายค่าแพทย์ในงวดนี้", "No doctor-fee run recorded for this period.")}</p>
          ) : (
            <>
              <p className="hx-note">{tx("เลือกแพทย์เพื่อดูการคำนวณและร่าง 50 ทวิ", "Select a physician to see the calculation and draft Form 50 Tawi.")}</p>
              <div className="hx-scroll">
                <table className="hx-statement" data-testid="df-physicians">
                  <thead>
                    <tr>
                      <th scope="col">{tx("แพทย์", "Physician")}</th>
                      <th scope="col">{tx("เงินได้ / แบบ", "Income / Return")}</th>
                      <th scope="col" className="hx-num">{tx("ยอดจ่าย", "Payable")}</th>
                      <th scope="col" className="hx-num">{tx("ภาษีหัก", "Withheld")}</th>
                      <th scope="col" className="hx-num">{tx("สุทธิ", "Net")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {rows.map((d) => {
                      const forms = [...new Set(d.contracts.map((c) => pick(PND_LABEL[c.wht_form])))].join(", ");
                      const types = d.contracts.map((c) => c.income_type).join(" + ");
                      return (
                        <tr key={d.doctor_ref} aria-current={chosen?.doctor_ref === d.doctor_ref ? "true" : undefined} {...doctorRow.rowProps(d)}>
                          <th scope="row">
                            <button type="button" className="hx-link tabular-nums" onClick={() => choose(d)}>
                              {d.doctor_ref}
                            </button>
                            <span className="hx-sub">
                              {d.payee_kind === "JURISTIC" ? tx("นิติบุคคล", "Juristic") : tx("บุคคลธรรมดา", "Individual")}
                            </span>
                          </th>
                          <td>
                            {types}
                            <span className="hx-sub">{forms}</span>
                          </td>
                          <td className="hx-num tabular-nums">{fmtBaht(d.payable_gross_satang)}</td>
                          <td className="hx-num tabular-nums">{fmtBaht(d.wht_satang)}</td>
                          <td className="hx-num tabular-nums">{fmtBaht(d.net_payable_satang)}</td>
                        </tr>
                      );
                    })}
                  </tbody>
                  <tfoot>
                    <tr>
                      <th scope="row" colSpan={2}>
                        {tx(`รวม ${rows.length} ราย`, `Total, ${rows.length} payees`)}
                      </th>
                      <td className="hx-num tabular-nums">{fmtBaht(sumSatang(rows.map((d) => d.payable_gross_satang)))}</td>
                      <td className="hx-num tabular-nums">{fmtBaht(sumSatang(rows.map((d) => d.wht_satang)))}</td>
                      <td className="hx-num tabular-nums">{fmtBaht(sumSatang(rows.map((d) => d.net_payable_satang)))}</td>
                    </tr>
                  </tfoot>
                </table>
              </div>
            </>
          )}
        </section>

        {chosen ? (
          <section className="hx-cert" aria-labelledby="hx-tawi-h" data-testid="df-tawi50">
            <h3 id="hx-tawi-h">{tx("ร่างหนังสือรับรองการหักภาษี ณ ที่จ่าย (50 ทวิ)", "Draft withholding tax certificate (Form 50 Tawi)")}</h3>
            <dl>
              <dt>{tx("ผู้ถูกหักภาษี", "Payee")}</dt>
              <dd>
                {chosen.tawi_50.doctor_ref}, {chosen.payee_kind === "JURISTIC" ? tx("นิติบุคคล", "juristic person") : tx("บุคคลธรรมดา", "individual")}
              </dd>
              <dt>{tx("งวดที่จ่าย", "Period paid")}</dt>
              <dd>{fmtDate(chosen.tawi_50.period, th)}</dd>
              {chosen.tawi_50.rows.map((row) => (
                <div key={`${row.item}-${row.income_type}`} style={{ display: "contents" }}>
                  <dt>{pick(TAWI_ITEM[row.item] ?? { th: `ข้อ ${row.item}`, en: `Item ${row.item}` })}</dt>
                  <dd className="tabular-nums">
                    {fmtBaht(row.income_satang)} ({tx("หัก", "WHT")} {fmtBaht(row.wht_satang)}, {pick(PND_LABEL[row.wht_form as DfContractResult["wht_form"]] ?? { th: row.wht_form, en: row.wht_form })})
                  </dd>
                </div>
              ))}
              <dt>{tx("รวมจำนวนเงินที่จ่าย", "Total amount paid")}</dt>
              <dd className="tabular-nums">{fmtBaht(chosen.tawi_50.total_income_satang)}</dd>
              <dt>{tx("รวมภาษีที่หักและนำส่ง", "Total tax withheld")}</dt>
              <dd className="tabular-nums">{fmtBaht(chosen.tawi_50.total_wht_satang)}</dd>
              <dt>{tx("สถานะ", "Status")}</dt>
              <dd>
                {chosenHeld === null ? (
                  "—"
                ) : chosenHeld > 0n ? (
                  <Status tone="warn">{tx("จ่ายเฉพาะส่วนที่เก็บเงินแล้ว ที่เหลือรอเก็บ", "Paid collected share; balance held")}</Status>
                ) : (
                  <Status tone="ok">{tx("พร้อมจ่ายทั้งจำนวน", "Ready to pay in full")}</Status>
                )}
              </dd>
            </dl>
          </section>
        ) : null}
      </div>
    </div>
  );
}
