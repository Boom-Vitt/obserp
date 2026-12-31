# Consent and lawful basis

> **TEMPLATE / DRAFT — not legal advice.** Must be reviewed by a qualified Thai lawyer before use. obserp holds no PDPA certification (none exists) and this does not make any deployment compliant.

## Lawful bases

Every purpose needs a lawful basis chosen **before** collection and written in the [ROPA](./ROPA-TEMPLATE.md) and the [privacy notice](./PRIVACY-NOTICE-TEMPLATE.md).

General personal data (PDPA section 24): consent is required unless one of these applies:

| Basis | Section | Typical obserp use |
| --- | --- | --- |
| Research, statistics or archives in the public interest, with safeguards | s.24(1) | Rare |
| Preventing or suppressing a danger to life, body or health | s.24(2) | Emergencies only |
| Contract with the data subject, or steps at their request before a contract | s.24(3) | Quotes, sales orders, invoices, staff contracts |
| Public task or official authority | s.24(4) | Public bodies only |
| Legitimate interests, unless overridden by the data subject's fundamental rights | s.24(5) | Supplier contacts, internal security logs, B2B contact persons |
| Compliance with a law | s.24(6) | Tax invoices and accounting records |

Sensitive data (section 26: for example health, biometric, criminal record, religion, disability, genetic data) needs **explicit consent** unless a section 26 exception applies (for example medical diagnosis or treatment under the conditions in s.26(5)(a)). See [HEALTH-DATA-ADDENDUM.md](./HEALTH-DATA-ADDENDUM.md).

Do not use consent when another basis fits better: if the data is needed for a contract or required by law, refusing "consent" would be meaningless, and the data subject can withdraw consent at any time.

## Rules for valid consent (section 19)

- Ask before or at the time of collection.
- Ask in writing or electronically, unless that is impossible by nature.
- State the purpose. Keep the request clearly separate from other terms, easy to access and understand, in plain language, not misleading.
- Consent must be freely given. Do not make a contract or service conditional on consent to processing that the contract does not need.
- Withdrawal must be as easy as giving consent. Tell the data subject about any consequences of withdrawal.
- Minors, incompetent and quasi-incompetent persons: consent from the holder of parental responsibility, custodian or curator as section 20 requires (for children under 10, always the holder of parental responsibility).
- New purpose: tell the data subject and get consent first, unless the PDPA or another law allows it (section 21).
- A consent request that does not meet these rules does not bind the data subject.

## What to record for each consent

The CRM consent tables record purpose, the exact notice version, channel,
server timestamp (UTC), subject or guardian attribution, evidence reference and
staff actor. Withdrawal adds an event; it never edits the grant
([CRM consent migration](../../../db/migrations/20261126140000_crm_consent.sql),
[pgTAP test](../../../db/tests/crm_consent.sql)).

| Field | Example (fake) |
| --- | --- |
| Data subject reference | Contact `C-000123` |
| Purpose | Marketing e-mail newsletter |
| Notice / consent text version | `marketing-v2` (2027-01-01) |
| Channel | Lead form "Example Spring Promo" |
| Given at | 2027-01-05 10:15 (UTC+7) |
| Given by | Data subject / parent (for a minor) |
| Withdrawn at | — |
| Evidence | Form submission ID `LF-0001` |

## Using CRM consent records

> **Status (evidence review 2026-12-02): database only.** The consent tables and commands (`consent_purposes`, `consent_notice_versions`, `consent_events`, `publish_consent_notice`, `record_contact_consent`, `consent_history`) remain in the migration cited above. The screens in the steps below (`/settings/consent`, the public lead-form page, the contact **Consent** section, the Clients filter and the export links) were TypeScript. They were retired with the Next.js cutover ([NEXTJS-RETIREMENT-GATE.md](../../architecture/NEXTJS-RETIREMENT-GATE.md)) and have not been ported to the Go kernel or the embedded UI ([routes](../../../ui/src/router.tsx)); this is a gap. The steps describe the retired screens and the behaviour the database commands enforce. Until the screens are ported, keep consent evidence in the operator's own record with the fields in the table above.

1. An owner or administrator with Clients access opens **Settings → Lead forms
   → Consent purposes and notice versions** (`/settings/consent`). Create a
   purpose key, name and plain-language notice. Use the exact key `marketing`
   for the existing marketing broadcast list. Other purposes remain separate.
2. Publish a new version when notice text changes. Published versions cannot
   be edited or deleted. Existing grants retain their original wording. A new
   version does not automatically renew or withdraw existing grants.
3. Create a lead form and choose an optional consent purpose. Its public page
   shows the latest notice with a separate, unticked checkbox. An enquiry can
   be submitted without consent. A checked submission records the version
   actually displayed, even if a newer version was published while it was open.
   The server records the submission ID as evidence. Leaving it unticked does
   not withdraw an earlier grant.
4. On a client page, expand a contact's **Consent** section to see current
   status, history and notice text. Owners/admins with Clients access can record
   already-given consent using a safe evidence reference and manual/import
   channel. The timestamp is when the record was captured; for older imported
   evidence, retain the original giving time in the referenced evidence.
   Subject/guardian attribution is recorded, not independently verified.
5. Use **Withdraw [purpose]** to append a timestamped staff withdrawal in one
   click. Withdrawing `marketing` immediately removes the contact from the
   existing marketing audience. Segment unsubscribe and contact erasure also
   create withdrawal evidence. Erasure withdraws all active CRM purposes.
   A fresh grant needs new versioned evidence; the older privacy API cannot
   silently override a recorded withdrawal.
6. On **Clients**, use **Has a contact with active consent for**. A client
   matches when at least one of its contacts has active consent for the chosen
   purpose. This client filter does not authorize contacting every person at
   that client; marketing uses the contact-level broadcast list.
7. A contact's **Download history** links export JSON or spreadsheet-safe CSV.
   Owner/admin personal-data exports and the DSR inbox's shared CRM export
   include the same `consentHistory`, with original notice wording and actors.
   Export reads use the workspace's existing personal-data access log policy.

History is append-only, permission-scoped and tenant-isolated. It contains
opaque subject/actor references rather than copied contact details. Keep
personal material out of notice text and evidence-reference fields. Existing
privacy grants without versioned evidence stay legacy records; no notice or
giving time is invented for them. Historic evidence survives contact deletion;
after hard deletion it requires an operator database review because the normal
contact export requires an existing contact. Entire-workspace deletion is
blocked by retained consent evidence; arrange a separately reviewed retention
or disposal procedure before attempting it.

This first slice supports one optional purpose per lead form. Existing segment
broadcasts honor marketing withdrawal, including after a delivery was queued.
Their signed public unsubscribe links also append withdrawal history without
inventing a staff actor. Once a workspace configures the `marketing` purpose,
new marketing grants require versioned evidence through the Consent section.
Unconfigured workspaces retain their legacy consent behavior.

Operators must verify guardian authority, choose the correct lawful basis,
provide accessible withdrawal channels, review evidence retention, and obtain
qualified advice for minors or sensitive data.

## Module guide (starting point for the operator; lawyer to confirm)

| obserp module | Suggested basis | Consent needed? |
| --- | --- | --- |
| CRM leads from lead forms | s.24(3) to reply; consent for marketing | Only for marketing or optional purposes |
| CRM contacts (existing customers) | s.24(3) | No, except marketing |
| Telesale call recordings | Consent or s.24(5) after a balancing test; announce recording at the start of the call | Depends on assessment |
| Telesale call log (dialled number, outcome) | s.24(5) legitimate interest: call history and evidence that do-not-call requests and s.32(2) objections are honoured (#756) | No |
| Quotes, invoices, tax documents | s.24(3), s.24(6) | No |
| Vendor contact persons | s.24(5) | No |
| Team members, MFA, devices | s.24(3), s.24(5) | No (employment is not automatically a basis for every staff-monitoring activity; assess each) |
| Timesheets, expenses, receipts, OCR | s.24(3), s.24(6) | No |
| Assistant chat | s.24(5) for internal use; avoid entering sensitive data | No, but minimise |
| Any health / clinic data | s.26 explicit consent or s.26(5)(a) | Usually yes |

---

> Fake data only.
