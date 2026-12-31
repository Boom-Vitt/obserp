# Controller and processor roles

> **TEMPLATE / DRAFT — not legal advice.** Must be reviewed by a qualified Thai lawyer before use. obserp holds no PDPA certification (none exists) and this does not make any deployment compliant.

Under the PDPA a **data controller** decides why and how personal data is collected, used or disclosed; a **data processor** acts only on the controller's instructions (section 40). A processor that goes beyond the controller's instructions is treated as a controller for that processing (section 40, paragraph two). The role depends on the facts of each deployment, not on a label in a contract, so a lawyer should confirm each row below.

## Role map

| Deployment / activity | Who runs the infrastructure | Customer (operator) | obserp team | Agreement needed |
| --- | --- | --- | --- | --- |
| Self-hosted community install (default: desktop app or headless server on the customer's own machines) | Customer | **Controller** for all business data entered into obserp | Not a processor: has no access to the customer's data. Publishes software only. | None for data. Software licence only. |
| obserp-hosted cloud (if offered) | obserp team, using sub-processors | **Controller** | **Processor** for hosting, backup and support | DPA ([EN](./DPA-TEMPLATE.en.md) / [TH](./DPA-TEMPLATE.th.md)) + [sub-processor list](./SUB-PROCESSORS-TEMPLATE.md) |
| FDE / managed services (obserp engineers install, configure, migrate or operate the customer's instance) | Customer, or obserp on the customer's behalf | **Controller** | **Processor** for the duration of the engagement | DPA + statement of work naming the systems, data and duration |
| Remote support session (screen share, log review, data fix at the customer's request) | Customer | **Controller** | **Processor** while it has access | DPA, or support terms that include the DPA clauses |
| Bug reports and issues on the public GitHub repository | GitHub | Reporter | **Controller** of the report content it chooses to keep | Public rule: fake data only. Delete any real personal data that appears. |
| obserp team's own staff, contractors, sales leads and website contacts | obserp team | n/a | **Controller** | Own privacy notice and ROPA |

## Data held in obserp modules

The operator is controller for all of the following when they use these modules. Source links were checked against the code on 2026-12-02. The server is the Go kernel `obserpd`, the screens are the embedded UI under `ui/src`, and the tables come from `db/migrations`. "Not ported" marks a part whose TypeScript implementation was retired with the Next.js cutover ([NEXTJS-RETIREMENT-GATE.md](../../architecture/NEXTJS-RETIREMENT-GATE.md)) and has no Go or UI surface today; this is a gap, and the tables remain in the database.

| Module | Personal data (examples) | Source |
| --- | --- | --- |
| CRM: contacts, leads, deals, lead forms | Name, phone, e-mail, company, notes, form answers | Clients and deals: [commercial handler](../../../obserp/internal/modules/commercial/handler.go) ([test](../../../obserp/internal/modules/commercial/handler_test.go)), [commercial screens](../../../ui/src/routes/commercial/index.tsx), [CRM migration](../../../db/migrations/20261025120000_crm.sql). Inbox: [inbox handlers](../../../obserp/cmd/obserpd/crm_inbox_handlers.go). Lead forms: not ported; tables in the [lead forms migration](../../../db/migrations/20261024100000_lead_forms.sql) ([pgTAP test](../../../db/tests/lead_forms.sql)) |
| Telesale desk | Call recordings, caller number, call notes (recordings have `retention_days`) | Read-only call list (number and outcome): [commercial handler](../../../obserp/internal/modules/commercial/handler.go), [telesale migration](../../../db/migrations/20261111100200_crm_telesale.sql) ([pgTAP test](../../../db/tests/crm_telesale.sql)). Recording, playback and call notes: not ported |
| Sales, quotes, invoices | Customer name, address, tax ID, contact person | [finance handler](../../../obserp/internal/modules/finance/handler.go) ([test](../../../obserp/internal/modules/finance/handler_test.go)), [finance screens](../../../ui/src/routes/finance/index.tsx) |
| Purchasing, vendors | Supplier contact persons | [finance handler](../../../obserp/internal/modules/finance/handler.go) (purchases and vendors; the vendor list returns the name and a masked tax ID), [purchasing migration](../../../db/migrations/20261024090000_purchasing.sql) |
| Team members, devices, MFA | Staff name, e-mail, role, enrolled device metadata, MFA factors | Sign-in, sessions and second factor: [native auth service](../../../obserp/internal/nativeauth/service.go) ([test](../../../obserp/internal/nativeauth/nativeauth_test.go)), [auth handlers](../../../obserp/cmd/obserpd/auth_handlers.go). Roles: [access screen](../../../ui/src/routes/access.tsx). [Membership and MFA migration](../../../db/migrations/20261111090000_org_membership_mfa.sql) ([pgTAP test](../../../db/tests/membership_mfa.sql)). Mobile device pairing (device name and pairing record, kept in the kernel's local encrypted harness database): [pairing handlers](../../../obserp/cmd/obserpd/tailscale_handlers.go) ([test](../../../obserp/cmd/obserpd/brand_signup_tailscale_test.go)); sync device keys in the [sync mesh migration](../../../db/migrations/20261228000000_sync_mesh.sql) |
| Timesheets, expenses, attachments, OCR | Staff time records, expense claims, receipts and scanned documents | Expenses: [finance handler](../../../obserp/internal/modules/finance/handler.go). OCR: [OCR handlers](../../../obserp/cmd/obserpd/ai_ocr.go) ([test](../../../obserp/cmd/obserpd/ai_rag_memory_ocr_test.go)), [OCR field parsing](../../../obserp/internal/localai/ocr_fields.go). Timesheets and the record-attachment route: not ported; tables in the [sales documents migration](../../../db/migrations/20260702090000_v3_sales_docs.sql) (`time_entries`) and the [record history migration](../../../db/migrations/20261023120000_record_history.sql) (`record_attachments`) |
| Assistant chat | Prompts and answers that may quote any of the above | [assistant handlers](../../../obserp/cmd/obserpd/ai_handlers.go) ([test](../../../obserp/cmd/obserpd/ai_handlers_test.go)), [assistant memory](../../../obserp/cmd/obserpd/ai_memory.go), [assistant screen](../../../ui/src/components/ai/AiChat.tsx), local model runtime in the [AI runtime](../../../obserp/cmd/obserpd/ai_runtime.go) |

Clinic tables exist in the database (patient registry, appointments, visit notes, emergency charts and FHIR storage; [HEALTH-DATA-ADDENDUM.md](./HEALTH-DATA-ADDENDUM.md), [HOSPITAL-PROFILE.md](./HOSPITAL-PROFILE.md) and [FHIR-DATA-SHARING-RISKS.md](./FHIR-DATA-SHARING-RISKS.md) cite the migrations). The Go kernel exposes only read-only lists: clinical charts at `/api/v2/commercial/clinic/charts` (`records:access`), the front-desk queue at `/api/v2/commercial/clinic` ([contract](../../clinic-appointments.md#front-desk-queue)) and appointments at `/api/v2/commercial/appointments` ([commercial handler](../../../obserp/internal/modules/commercial/handler.go)); it has no screen for entering patient data and no FHIR code. A business-type label does not create a health module.

## Sub-processors

When the obserp team is a processor (hosted cloud, FDE, support), any third party it uses to process the customer's personal data is a **sub-processor** (for example: hosting provider, backup storage, e-mail delivery, error monitoring). Rules:

- List every sub-processor in [SUB-PROCESSORS-TEMPLATE.md](./SUB-PROCESSORS-TEMPLATE.md) with purpose, data, location and transfer safeguard.
- Bind each sub-processor in writing to obligations no weaker than the DPA.
- Give the customer advance notice of a new sub-processor and a chance to object (see DPA clause 7).
- A self-hosted install has no obserp sub-processors. Any provider the customer chooses (their own cloud, backup, e-mail) is the customer's own processor.

## What the operator must still do (any deployment)

- Write a privacy notice ([template](./PRIVACY-NOTICE-TEMPLATE.md)) and a record of processing ([template](./ROPA-TEMPLATE.md)).
- Choose a lawful basis per purpose ([guide](./CONSENT-AND-LAWFUL-BASIS.md)).
- Handle data subject requests ([procedures](./DSR-PROCEDURES.md)) and breaches ([runbook](./BREACH-RUNBOOK.md)).
- Decide whether a DPO is required ([guidance](./DPO-GUIDANCE.md)).

---

> Fake data only.
