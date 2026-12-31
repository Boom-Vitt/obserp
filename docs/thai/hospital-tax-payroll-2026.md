# Hospital tax and payroll rules, 2026: specification notes

These notes record the Thai rules a hospital back office must apply from 2026, checked against published sources on 2026-12-02. They are the specification for work in progress, not tax or legal advice. The hospital's accountant decides the treatment of each revenue stream, each doctor agreement and each employee.

## Status in this revision

None of the rules on this page is applied by the shipped app yet.

- The hospital module (HIS charge feed, doctor-fee calculation, mixed-VAT apportionment) is being built on a separate branch and is not in this revision.
- Payroll keeps the social security rate and wage ceiling as values stored on each payroll run ([schema](../../db/migrations/20261113031600_payroll.sql), [test](../../db/tests/payroll.sql)), so the 2026 ceiling needs no schema change. The screens that created a run were Next.js pages and were removed with that runtime; the kernel only lists payroll runs ([ops module](../../obserp/internal/modules/ops/handler.go)). No wage floor is modelled.
- Leave types are free-text names per workspace ([schema](../../db/migrations/20261126143500_hr_leave_policy_completion.sql)). No statutory entitlement or pay rule is encoded.
- Tax invoice and withholding-tax status is in [tax-invoice-gaps.md](./tax-invoice-gaps.md) and [wht-efiling-export.md](./wht-efiling-export.md).

All amounts are whole satang (`int64`). Rates are basis points. A percentage test is written as a multiplication of integers, never as a division into a fraction.

## 1. VAT for a business with exempt and taxable revenue

**Rule.** Medical services of a licensed medical facility are exempt from VAT under Revenue Code Section 81(1)(ญ). A hospital that also makes taxable sales is a mixed business. Input tax that serves only taxable sales is claimable, input tax that serves only exempt services is not, and shared input tax is apportioned under Section 82/6 and the Director-General's Notification on VAT No. 29.

**The 90% election (Notification No. 29, clause 3).** It applies to the shared input tax and uses the previous year's revenue:

- If taxable revenue was at least 90% of total revenue, the registrant may elect to claim all of the shared input tax.
- If non-taxable revenue was at least 90% of total revenue, the registrant may elect to claim none of it and treat it as an expense.

The election is optional, must be applied consistently, and can be changed only with the Director-General's approval. Input tax on buildings follows a separate clause and is outside this note.

**What the calculation must store.** Previous-year revenue split into taxable and non-taxable, the election made and its start date, and for each purchase whether its input tax is direct-taxable, direct-exempt or shared. The app records the election; it does not make it.

**Worked example.** Previous-year revenue: exempt medical services 95,000,000,000 satang, taxable sales 5,000,000,000 satang, total 100,000,000,000 satang.

- Test for the second branch: `non_taxable × 100 ≥ total × 90`, that is 9,500,000,000,000 ≥ 9,000,000,000,000. True.
- The hospital may elect to claim none of the shared input tax. Shared input tax of 7,000,000 satang in a month then becomes a 7,000,000 satang expense and a 0 satang claim.
- Input tax bought only for the taxable sales stays claimable in full. The election does not touch it.

Which sales are taxable (for example retail goods that are not part of treatment, or services of a non-medical business line) is the accountant's classification, not the app's.

## 2. Doctor fees by income type

The type of income depends on the arrangement, and it decides who withholds. The app stores the type the accountant assigns to each doctor agreement. It never infers the type.

| Arrangement | Income type | Who is the payer | Withholding by the hospital |
| --- | --- | --- | --- |
| The doctor is an employee, including extra pay per patient | Section 40(1) | Hospital | Yes, under Section 50(1) at the progressive rates |
| No employment relationship; the hospital bills the patient in its own name, books the fee as its revenue and pays the doctor | Section 40(2) | Hospital | Yes, under Section 50(1) |
| The doctor treats patients in the doctor's own name under a written fee-split agreement, using the hospital's premises; the hospital may collect on the doctor's behalf | Section 40(6), medical profession | Patient. The whole patient fee is the doctor's income. | No. The hospital is not the payer. |

Where a juristic person does pay Section 40(6) income to a doctor, it withholds 3% under Departmental Instruction Tor Por 4/2528, clause 7.

**Worked example for the 3% case.** Fee 5,000,000 satang. Withholding = 5,000,000 × 300 ÷ 10,000 = 150,000 satang. Net paid 4,850,000 satang.

**What the calculation must store.** For each agreement: the assigned income type, who invoices the patient, the reference of the written agreement, and the split in basis points. For each fee line: the HIS charge it came from, so the monthly total ties back to the HIS.

**Source caution.** The Revenue Department's guidance on doctors is circular กค 0811/ว.2497 of 29 March 2000 (B.E. 2543). We read rulings that apply it, not the circular itself. Departmental Instruction Por 161/2566 is sometimes cited for this; it concerns foreign-source income and is not the authority. Confirm each agreement type with the hospital's tax adviser.

## 3. Social security contributions from 2026

A ministerial regulation of B.E. 2568 raised the wage ceiling in steps from 1 January 2026.

| Wage months | Wage ceiling (THB) | Ceiling in satang | Maximum employee contribution (THB) |
| --- | ---: | ---: | ---: |
| 2026 to 2028 | 17,500 | 1,750,000 | 875 |
| 2029 to 2031 | 20,000 | 2,000,000 | 1,000 |
| From 2032 | 23,000 | 2,300,000 | 1,150 |

The wage floor is 1,650 THB (165,000 satang). The maximum contributions above correspond to a rate of 5% (500 basis points).

**Calculation.** `base = min(max(wage, floor), ceiling)`, then `contribution = base × rate_bps ÷ 10,000`.

- Wage 3,000,000 satang in March 2026: base 1,750,000, contribution 87,500 satang (875.00 THB).
- Wage 1,200,000 satang: base 1,200,000, contribution 60,000 satang (600.00 THB).

**What must change.** A run for a wage month from January 2026 must carry a ceiling of 1,750,000 satang, not the 1,500,000 used in the existing test data. The ceiling must come from an effective-dated table, not a constant, because it changes again in 2029 and 2032. The floor needs a field. The Social Security Office's rule for rounding a contribution to whole baht was not verified here; confirm it before coding.

## 4. Leave under the Labour Protection Act (No. 9)

The Act was published on 7 November 2025 and took effect on 7 December 2025.

| Leave | Length | Pay from the employer |
| --- | --- | --- |
| Maternity | Up to 120 days | Up to 60 days |
| Spouse leave, for the employee whose spouse gave birth | Up to 15 days, within 90 days of the birth | In full |
| Care of a newborn with complications, abnormality or disability | Up to 15 further days, with a medical certificate | 50% |

The spouse leave is gender-neutral in the Act; do not label it paternity leave.

**What must change.** Each of the three needs a leave type with a day limit, a window where one applies, a pay percentage in basis points, and the paid-day limit. Payroll must read approved leave of these types when it builds a run.

## 5. Revenue Department software standard (Software House, ชนิด ก)

This is the Revenue Department's standard for software that produces VAT reports under Section 87. It rests on Departmental Order ท.378/2543 as amended by ท.643/2556 and on VAT Notification No. 89, and the application form is ล.ซ.1. It is separate from the e-Tax Invoice service-provider status.

The standard has four kinds. ชนิด ก requires that posted entries cannot be changed without a trace, that the software helps prevent tax avoidance, that access is controlled, and that entries are double-entry. ชนิด ข and ค add direct posting to the ledger from some or all modules. ชนิด ง adds a password lodged with the Revenue Department.

The product has not applied. The application is planned for 2027 and depends on the VAT report screens being rebuilt on the kernel.

## 6. e-Tax Invoice

The message standard is ETDA Recommendation ขมธอ. 3-2560, with an XAdES signature, and data goes to the Revenue Department by the 15th of the following month. Which Revenue Department instrument currently governs issuers should be confirmed with the department before design: the 2017 regulation is shown as repealed on its site. The app does not build, sign or submit an e-Tax Invoice ([status](./tax-invoice-gaps.md)).

## 7. How long records are kept

- Accounts and supporting documents: at least 5 years from the closing date, which the Director-General may extend to 7 (Accounting Act B.E. 2543, Section 14).
- VAT reports and tax invoices: at least 5 years, extendable to 7 (Revenue Code Section 87/3). An e-Tax Invoice is kept in electronic form.

These periods override a personal-data erasure request for the same records. See [retention and erasure](../compliance/pdpa/RETENTION-ERASURE.md).

## Sources

Read on 2026-12-02. Where we read a ruling or a secondary summary instead of the instrument, the text above says so.

- VAT: [Director-General's Notification on VAT No. 29](https://rd.go.th/3403.html); [ruling on Section 81(1)(ญ)](https://rd.go.th/39318.html)
- Doctor fees: rulings [กค 0811(กม.03)/1903](https://rd.go.th/24195.html), [กค 0811/9966](https://rd.go.th/25261.html), [กค 0811/09841](https://rd.go.th/23732.html), [กค 0702/พ/245](https://rd.go.th/54838.html); [Tor Por 4/2528](https://rd.go.th/3479.html)
- Social security: [report quoting the ministerial regulation](https://www.thebangkokinsight.com/news/politics-general/general/1591608/). The gazette page was not opened.
- Leave: [Labour Protection Act (No. 9), Royal Gazette](https://ratchakitcha.soc.go.th/documents/89818.pdf)
- Software standard: [Order ท.378/2543](https://rd.go.th/5993.html), [VAT Notification No. 89](https://rd.go.th/3374.html), [approved software list](https://rd.go.th/314.html)
- e-Tax: [ETDA Recommendation 3-2560](https://www.etda.or.th/getattachment/43f4a6d7-946e-4fc3-b5d4-e3c64f9d197a/20250515_ETDA-Rec-3-2560_English-V03.pdf.aspx), [Revenue Department regulations list](https://rd.go.th/60046.html)
- Retention: [ruling on Accounting Act Section 14](https://rd.go.th/25480.html), [ruling on Section 87/3](https://rd.go.th/28312.html)
