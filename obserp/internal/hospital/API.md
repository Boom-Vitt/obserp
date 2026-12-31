# Hospital back-office API (`/api/v2/hospital/*`)

Contract between `obserpd` (`cmd/obserpd/hospital_handlers.go`) and the `/hospital` UI.
The Go structs in this package are the source of truth; every field below is a JSON tag there.

## Rules that hold for every route

- **Session required.** Same cookie session as the rest of `/api/v2`. No session: `401 {"error":"authentication_required"}`. Role without access: `403 {"error":"forbidden"}`.
- **Permissions.** Each route checks its module grant. Site and department bindings constrain identifiable records. [Route permissions](../erpmodules/ACCESS.md)
- **Money is integer satang.** Every `*_satang` field is a JSON integer, never a decimal, at most 9,007,199,254,740,991. Rates are basis points (`*_bps`, 10000 = 100%). Format to baht in the UI by integer division only.
- **Unknown fields are refused** (`400 {"error":"bad_request"}`). There is no field for a patient name, diagnosis, note or card number; do not add one client-side.
- **References are codes**: 1 to 64 characters of `A-Z a-z 0-9 _ . : / # -`, starting with a letter or digit.
- **Errors**: `400 {"error":"invalid_request","detail":"..."}` for a refused request (the detail names the rule and the line number, never the value), `409 {"error":"idempotency_conflict"}`, `507 {"error":"ledger_full"}`.
- **`"persistence":"memory"`**: the ledger is in memory and is lost when the daemon restarts. Do not present it as the book of record yet.
- An organisation starts empty. Synthetic data is confined to isolated QA builds.

## `GET /api/v2/hospital/overview`

Returns the cockpit sections the caller can read. The example shows the full set.

```jsonc
{
  "as_of": "2026-12-21",              // Thai business date
  "demo": true,
  "persistence": "memory",
  "scope": ["NON_CLINICAL_BACK_OFFICE", "ZERO_PHI", "NON_SAMD", "ZERO_PAN"],  // render as the badge
  "entities": [ /* EntitySummary, in display order */ ],
  "consolidated": { /* EntitySummary with id "GROUP"; no mixed_vat */ },
  "doctor_fees": { /* same shape as POST df/calculate */ },
  "pharmacy": { "lots": 9, "stock_levels": [], "expiry_alerts": [], "recalls": [], "cold_chain_alerts": [] },
  "longstay": { /* LongstayRun for the as_of month */ },
  "sample_hl7": "MSH|^~\\&|HIS|DGH-NEW|..."   // send as {"hl7": sample_hl7} for the live import demo
}
```

Demo entity ids, in order: `DGH9`, `DGH1`, `DGH3`, `DGH8`, `DGH-RIVERSIDE2`, `DGH-SEASIDE`, `PARKSIDE`, `LONGSTAY`, `DGH-NEW`.
Selector mapping: Group = `consolidated`; Longstay = entity `LONGSTAY` plus `longstay`; New Hospital = entity `DGH-NEW` (`status: "PRE_OPENING"`, `simulated: true`).

**EntitySummary**

| Field | Meaning |
|---|---|
| `id`, `name_en`, `name_th`, `kind` (`HOSPITAL` / `LONGSTAY` / `GROUP`), `status` (`LIVE` / `PRE_OPENING`), `beds`, `simulated` | Identity |
| `revenue_satang`, `exempt_revenue_satang`, `vatable_revenue_satang` | Revenue excluding VAT, from the GL |
| `output_vat_satang`, `receivable_satang` | Output VAT and receivables, from the GL |
| `payer_mix[]` | `{payer_type, amount_satang}` receivable by payer |
| `tie_out` | TieOutReport for the entity's latest business day |
| `ipd_wip` | `{period, encounters, total_satang, accrual_date, reversal_date}`; absent when none |
| `mixed_vat` | VATResult (below); absent on `consolidated`, because VAT is filed per registrant |

**TieOutReport**: `hospital_id`, `business_date`, `his_net_satang`, `erp_gl_satang`, `diff_satang`, `tied`, `messages_posted`, `duplicates_ignored`, `messages_rejected`, `by_payer[] {payer_type, his_satang, gl_satang, diff_satang}`. Show green only when `tied` is true; `diff_satang` is `0` then.

**Pharmacy**

- `stock_levels[]`: `drug_code` (24 digits), `name`, `pack_unit`, `base_unit`, `base_per_pack`, `qty_base`, `packs`, `loose_base`, `value_satang`.
- `expiry_alerts[]`: `lot_no`, `drug_code`, `location`, `expiry`, `days_left` (negative once expired), `qty_base`, `expired`, `status` (`AVAILABLE` / `RECALLED`). Window: 90 days.
- `recalls[]`: `lot_no`, `drug_code`, `quarantined_qty_base`, `issued_qty_base`, `issued[] {encounter_ref, qty_base}`.
- `cold_chain_alerts[]`: `location`, `started_at`, `ended_at` (RFC 3339), `duration_seconds`, `min_milli_c`, `max_milli_c` (thousandths of a degree C; in range is 2000 to 8000), `readings`, `open`. An alert means "review this fridge"; it does not say the stock is unusable.

**LongstayRun**: `period`, `invoices[] {invoice_ref, contract_ref, unit_ref, package_code, period, days_billed, days_in_month, vatable_satang, exempt_satang, vat_satang, total_satang}`, totals `vatable_satang`, `exempt_satang`, `vat_satang`, `total_satang`, and `occupied_unit_days`, `available_unit_days`, `occupancy_bps`.

## `POST /api/v2/hospital/his-ingest`

Body is exactly one of:

```jsonc
{ "hl7": "MSH|^~\\&|HIS|DGH9|...\rPID|...\rPV1|...\rFT1|..." }
```

```jsonc
{ "batch": {
    "hospital_id": "DGH9", "sending_app": "HIS", "msg_control_id": "MSG-0001",
    "business_date": "2026-12-21",
    "control_total_satang": 1000001,          // optional; must equal charges minus credits
    "charges": [
      { "txn_ref": "T1", "encounter_ref": "AN6912-0001", "cost_center": "ICU",
        "charge_code": "ICU-DAY",             // optional
        "tmt_code": "100005",                 // optional, digits only
        "revenue_class": "MEDICAL",           // optional; MEDICAL (default, VAT exempt) or COSMETIC, RETAIL, CAFETERIA, PARKING, RENTAL, LONGSTAY (7%, amount includes VAT)
        "payers": [ { "payer_type": "INSURER_GOP", "amount_satang": 800000 },
                    { "payer_type": "SELF_PAY",    "amount_satang": 200001 } ] },
      { "txn_ref": "C1", "type": "CREDIT", "reverses_txn_ref": "T0", "encounter_ref": "AN6912-0001",
        "payers": [ { "payer_type": "SELF_PAY", "amount_satang": 5000 } ] },
      { "txn_ref": "V1", "type": "VOID", "reverses_txn_ref": "T9", "encounter_ref": "VN6912-0007" }
    ] } }
```

`payer_type`: `SELF_PAY`, `INSURER_GOP`, `SSO`, `NHSO_UCEP`, `CSMBS`, `CORPORATE`. A batch holds 1 to 5000 charges. A `CREDIT` cannot exceed what is left of the charge it names; a `VOID` reverses whatever is left and carries no amounts.

HL7 mapping: `MSH-4` hospital, `MSH-3` sending app, `MSH-10` control id, `MSH-7` business date, `PV1-19` encounter, `FT1-6` `CG` charge / `CD` credit (a `CD` names the charge it reverses in `FT1-2`; a `CD` with no amount is a void), `FT1-7` code (`^TMT` marks a drug code), `FT1-11` amount, `FT1-13` department, `FT1-14`/`FT1-15` insurer and insured part. `PID` and `FT1-19` are read past and never stored.

Response `200` for both a first post and a replay:

```jsonc
{
  "status": "posted",                 // or "duplicate_ignored"
  "hospital_id": "DGH9", "sending_app": "HIS", "msg_control_id": "MSG-0001",
  "business_date": "2026-12-21",
  "entry_ref": "HIS:DGH9:HIS:MSG-0001",
  "posted_satang": 1000001,           // 0 on a replay; negative for a net credit
  "journal": { "entry_ref": "...", "date": "2026-12-21", "total_satang": 1000001,
               "lines": [ { "account": "113002", "account_name": "AR - Insurer (GOP)", "payer_type": "INSURER_GOP",
                            "cost_center": "", "debit_satang": 800000, "credit_satang": 0 } ] },   // absent on a replay
  "tie_out": { /* TieOutReport after this call */ },
  "gl_totals": [ { "account": "113001", "account_name": "AR - Self pay", "balance_satang": 200001 } ],  // debit positive
  "persistence": "memory"
}
```

Replay rule: the same `(hospital_id, sending_app, msg_control_id)` with the same charges answers `duplicate_ignored` and changes nothing. The same key with different charges is `409 idempotency_conflict`. A refused message posts none of its lines.

Demo flow for the tie-out panel: `POST {"hl7": overview.sample_hl7}` shows `posted` and `posted_satang: 1556000`; the same call again shows `duplicate_ignored`, `posted_satang: 0`, and an unchanged `his_net_satang`.

## `POST /api/v2/hospital/df/calculate`

```jsonc
{ "period": "2026-12",
  "periods_per_year": 12,                       // optional, default 12
  "doctors": [ {
    "doctor_ref": "DR-CARD-014",
    "payee_kind": "INDIVIDUAL",                 // or "JURISTIC" (Sec. 40(6) only)
    "annual_allowance_satang": 6000000,         // optional, default 60,000 THB; used for 40(1)/40(2)
    "contracts": [ {
      "income_type": "40(6)",                   // "40(1)", "40(2)" or "40(6)"; one contract per type
      "fixed_satang": 0,                        // salary or shift pay of the period
      "guarantee_min_satang": 0,
      "tiers": [ { "up_to_satang": 50000000, "doctor_bps": 7000 }, { "up_to_satang": 0, "doctor_bps": 8000 } ],
      "lines": [ { "encounter_ref": "AN6912-0001", "payer_type": "SELF_PAY", "fee_satang": 18500000, "collected": true } ]
    } ] } ] }
```

Tiers are bands of cumulative fee revenue in the period; the last tier has `up_to_satang: 0`.

Response: `period`, `doctors[]`, `totals[]`.

- Per contract: `income_type`, `revenue_satang`, `doctor_share_satang`, `hospital_share_satang`, `accrued_satang` (self pay, not collected), `held_insurance_satang` (third-party payer, not collected), `payable_share_satang` (collected), `guarantee_top_up_satang`, `fixed_satang`, `payable_gross_satang`, `wht_satang`, `net_payable_satang`, `wht_method` (`FLAT_3_PERCENT` / `SEC_50_1_PROGRESSIVE`), `wht_form` (`PND.1` / `PND.3` / `PND.53`), `deemed_expense_bps`, `deemed_expense_cap_satang` (0 = no cap).
- Per doctor: `doctor_ref`, `payee_kind`, `contracts[]`, `payable_gross_satang`, `wht_satang`, `net_payable_satang`, and `tawi_50 { doctor_ref, period, rows[] { item, income_type, wht_form, income_satang, wht_satang }, total_income_satang, total_wht_satang }`. Form 50 Tawi item `1` is 40(1), `2` is 40(2), `5` is 40(6).
- `totals[]` per income type in the order 40(1), 40(2), 40(6): `contracts`, `revenue_satang`, `payable_gross_satang`, `held_satang`, `wht_satang`, `net_payable_satang`.

## `POST /api/v2/hospital/vat/apportion`

```jsonc
{ "revenue": [ { "class": "MEDICAL", "amount_satang": 80000000 },      // excluding VAT
               { "class": "COSMETIC", "amount_satang": 15000000 } ],
  "direct_vatable_input_vat_satang": 700000,
  "direct_exempt_input_vat_satang": 300000,
  "common_input_vat_satang": 1000001,
  "output_vat_satang": 0,       // optional: output VAT on the tax invoices; 0 = 7% of the VATable revenue
  "forgo_90_rule": false }      // optional: keep apportioning even when a 90% election applies
```

Response: `exempt_revenue_satang`, `vatable_revenue_satang`, `total_revenue_satang`, `exempt_ratio_bps`, `vatable_ratio_bps` (both truncated), `rule`, `output_vat_satang`, `direct_vatable_input_vat_satang`, `direct_exempt_input_vat_satang`, `common_input_vat_satang`, `common_claimable_satang`, `common_disallowed_satang`, `claimable_input_vat_satang`, `cit_deductible_expense_satang`, `pp30_net_vat_payable_satang` (negative = credit carried forward), `vatable_revenue_by_class[]`.

`rule` is `EXEMPT_GE_90` (exempt revenue is at least 90%: all common input VAT becomes a CIT expense), `VATABLE_GE_90` (VATable revenue is at least 90%: all of it is claimable) or `APPORTIONED` (shared by revenue ratio, half-up to the satang). The test is on the exact amounts: 89.99% apportions, 90.00% does not.
