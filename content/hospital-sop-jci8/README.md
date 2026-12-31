# Hospital Back-Office SOP Pack (JCI 8th Ed. / HA / PDPA / Longstay)

Thai + English standard operating procedures and accounting policies for a private Thai hospital's
**non-clinical back office**. The pack is the corpus of the offline retriever in
`obserp/internal/hospitalrag`: staff ask a question, the retriever returns verbatim passages with
a citation (document ID, version, section, file and line range, SHA-256 of the passage). Nothing is
generated and nothing leaves the machine.

> **Status: DRAFT-TEMPLATE.** These documents are realistic templates for demonstration and gap
> analysis. They are not the Hospital's approved controlled documents and are not legal, tax or
> accreditation advice. Before use, each owner must review the text against the current law and the
> licensed standards, and Document Control must approve it. Thresholds marked "Hospital policy" are
> proposals, not legal requirements.

## Documents

| ID | File | Topic | Framework |
| --- | --- | --- | --- |
| BO-GOV-001 | `BO-GOV-001-scope-non-samd-boundary.md` | ERP scope, Non-SaMD boundary, Zero-PHI, Zero-PAN, AI assistant use, integer-satang money | Medical Device Act, PDPA, PCI DSS scope |
| BO-FMS-001 | `BO-FMS-001-biomedical-cmms-calibration.md` | Biomedical equipment CMMS, preventive maintenance, calibration, device recalls | JCI 8th Ed. FMS, HA II-3 |
| BO-MMU-001 | `BO-MMU-001-pharmacy-fefo-cold-chain-lot-recall.md` | Pharmacy inventory: FEFO, cold chain 2–8 °C, lot recall, write-offs | JCI 8th Ed. MMU, HA II-6 |
| BO-SQE-001 | `BO-SQE-001-license-expiry-tracking.md` | Professional license and credential expiry tracking | JCI 8th Ed. SQE, HA I-5 / II-2 |
| BO-GHA-001 | `BO-GHA-001-international-gop-multicurrency-ar.md` | International patients: Guarantee of Payment, multi-currency AR | GHA (medical travel), TAS 21 |
| BO-PDPA-001 | `BO-PDPA-001-pdpa-sec26-workspace-zero-phi.md` | PDPA Sec. 26 sensitive data, Google Workspace Zero-PHI policy | PDPA B.E. 2562 |
| BO-TAX-001 | `BO-TAX-001-mixed-vat-90-percent-rule.md` | Mixed VAT: exempt medical services, VATable revenue, 90% rule | Revenue Code, DG Notification VAT No. 29 |
| BO-TAX-002 | `BO-TAX-002-doctor-fee-40-6-accounting.md` | Doctor fee accounting and withholding tax: Sec. 40(6) / 40(2) / 40(1) | Revenue Code |
| BO-LSW-001 | `BO-LSW-001-longstay-wellness-billing.md` | Longstay wellness residence: package billing, deposits, revenue recognition | TFRS 15, Revenue Code |

## Boundaries every document keeps

- **Non-SaMD.** No medication doses, diagnostic criteria, treatment advice or interpretation of
  imaging and lab results. Clinical decisions stay with licensed professionals in the HIS.
- **Zero-PHI.** No patient names, HN/AN, national IDs or diagnoses — not even invented ones. The ERP
  works with opaque billing references (`encounter_ref`).
- **Zero-PAN.** No payment card numbers of any kind.
- **Integer satang.** Worked examples show THB with two decimals and the `int64` satang value,
  half-up rounding, basis points for ratios.
- **No reproduced standards.** JCI, HA and GHA are cited at chapter level only; their text and
  element numbers are copyrighted and are mapped in the Quality Department's own crosswalk.

`go test ./internal/hospitalrag/...` (run in `obserp/`) enforces the first four mechanically and
runs the golden question set against this directory.

## File format (the indexer depends on it)

```
---
id: BO-XXX-001            required, unique
title: English title      required
title_th: ชื่อภาษาไทย
standards: ...
version: 1.0              required
effective: 2027-01-01     required
owner: ...
status: DRAFT-TEMPLATE
keywords: synonyms, abbreviations, transliterations (comma-separated)
---

# BO-XXX-001 — Title / ชื่อเอกสาร
## 5. Procedure / ขั้นตอนปฏิบัติ
### 5.1 Step / ขั้นตอน
English text, then the same content in Thai.
```

- One `key: value` per line between the `---` lines. A document missing `id`, `title`, `version` or
  `effective`, or reusing another document's `id`, makes the whole pack fail to load.
- Each `#`, `##` or `###` heading starts a citable passage; a section over about 3,000 characters is
  split at the next blank line, which can separate the two languages. Keep one topic per `###`
  section, both languages inside it, and the section under that size (the tests check this).
- `keywords` are how staff actually name the topic ("ลองสเตย์", "ตู้เย็นยา", "LOG"). A question that
  uses one is routed to this document even when the body text words it differently; the text alone
  decides which section answers. Add a keyword when a real question misses the document.
- This `README.md` is the only Markdown file that is not indexed.

## Changing the pack

1. Edit the document, raise `version`, add a row to its revision history.
2. In `obserp/`, run `go test ./internal/hospitalrag/...`. Fix any golden question that no longer
   returns its expected section, or update the expectation if the section moved on purpose.
3. Commit the document and the test change together.
