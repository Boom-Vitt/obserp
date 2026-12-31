# Sub-processor list (template)

> **TEMPLATE / DRAFT — not legal advice.** Must be reviewed by a qualified Thai lawyer before use. obserp holds no PDPA certification (none exists) and this does not make any deployment compliant.

Use this list only when the obserp team acts as a **processor** (hosted cloud, FDE / managed services, support). A self-hosted community install has no obserp sub-processors; see [ROLES.md](./ROLES.md). The owner must approve the real list before it is published (tracked in #250). Keep the real list in a private, versioned location and give customers a stable link to it.

List version: [v0.1] · Last updated: [2027-01-01] · Approved by: [owner name, role]

## Current sub-processors (fake examples)

| # | Sub-processor | Service / purpose | Personal data involved | Data subjects | Processing location | Transfer outside Thailand? | Safeguard (see [CROSS-BORDER-TRANSFERS.md](./CROSS-BORDER-TRANSFERS.md)) | Contract in place |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | Example Hosting Co., Ltd. | Server and database hosting | All workspace data | All | Thailand | No | n/a | DPA signed [date] |
| 2 | Example Backup Storage Ltd. | Encrypted off-site backups | Encrypted database dumps | All | [Singapore] | Yes | [Adequacy decision / appropriate safeguards / other basis — lawyer to confirm] | DPA signed [date] |
| 3 | Example Mail Delivery Inc. | Transactional e-mail (invitations, password reset) | Name, e-mail address | Users | [Country] | [Yes/No] | [ ] | [ ] |
| 4 | Example Error Monitoring Ltd. | Application error reports (personal data scrubbed before sending) | Pseudonymous user ID, IP prefix | Users | [Country] | [Yes/No] | [ ] | [ ] |

## Change process

1. Assess the new sub-processor: security measures, location, transfer safeguard, contract terms no weaker than the DPA.
2. Update this list with a new version number.
3. Notify each customer at least [30] days before the change (DPA clause 7.2) by [e-mail to the customer's nominated contact, e.g. privacy@example.com].
4. Record objections and their outcome.
5. Remove sub-processors that are no longer used and confirm deletion of data they held.

## Change log

| Version | Date | Change | Notified on |
| --- | --- | --- | --- |
| v0.1 | [2027-01-01] | Initial list | n/a |

---

> Fake data only.
