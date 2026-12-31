# Clinic courses and session check-in

Development with fake data only. The clinic and health product decision remains with the owner in #250. Do not use real patient data until that decision and the health-data addendum requirements are resolved. This feature does not establish legal compliance or certification.

Open a patient in **Clinic → Patient registry**. The **Courses and check-in** panel shows remaining sessions, inclusive Bangkok expiry date, recognized value and deferred value. **Check in and use one session** records attendance against that package. This first slice provides patient-based check-in; it does not complete or alter scheduling appointments.

Record a fully paid package with a nonmedical label, session count (1–100), amount received, cash or bank, expiry and an explicit transfer rule. The amount must allocate at least one satang per session. No invoice, tax calculation, payment gateway or receipt is created. Do not record the same payment again in another finance flow.

A course may transfer in full only before first use, when its sale permits transfer and it is unexpired. The recipient must be an accessible, consenting patient in the same workspace. Transfer preserves expiry, price and pending postings. A consumed or expired package cannot transfer. Expiry prevents consumption and leaves unused value deferred; it never recognizes revenue automatically.

## Recognition and posting

Sale and session events form a restricted subledger. Sale records the full payment as deferred. Session `k` recognizes `floor(price × k / sessions) - floor(price × (k-1) / sessions)` integer satang. Thus a 100-satang three-session course recognizes 33, 33 and 34 satang. A row lock, unique session number and caller-generated retry identifier prevent concurrent overdrafts and duplicate recognition.

Events show **Journal pending** until posted. After finance closes the event's period, a user with both clinical access and finance access posts events in order. This reuses the existing closed-period draft-journal API and original event dates. It does not bypass the finance lock rule or give clinic staff accounting privileges.

| Event | Debit | Credit |
| --- | --- | --- |
| Paid course | 1110 Cash or 1120 Bank | 2120 Customer deposits |
| Session used | 2120 Customer deposits | 4100 Sales |

Install the existing Thai SME chart before posting. Journal retries return the existing result without duplicate entries. Journal memos contain no patient identifiers, HNs or package labels. These are operational draft journals, not signed statutory books or a tax filing.

## Access and boundaries

The API requires the clinic module and the existing verified session/CSRF boundary. Every database command independently reuses patient-registry access, including active membership, clinical role, clinic/hospital profile, reviewed retention and explicit consent. Reads are audited in that transaction. Owners and accountants do not gain patient access through finance privileges. Tables have forced RLS, revoked direct grants, privacy classifications and command-only guardrails.

The panel and API support Thai and English. A patient is limited to 50 courses. Transfer recipients come from the current registry HN page. Refunds, cancellation/correction documents, partial payments, VAT documents, package catalogues and scheduling-linked check-in remain outside this slice. Do not use this development workflow for real clinical or financial operations.

## Verification

- `pnpm exec vitest run lib/clinic --maxWorkers=1` checks API boundaries and synthetic request contracts.
- PR CI runs `db/tests/clinic_courses.sql`, the RLS/FK audits and `db/tests/clinic-courses-concurrency.test.mjs` against its isolated stack.
- Keep Docker stopped on the owner machine. Do not run SQL against a real install.
