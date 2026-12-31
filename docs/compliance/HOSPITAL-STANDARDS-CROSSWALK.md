# Hospital standards crosswalk

> **Self-assessment only. Neither the product nor the company holds any certificate or accreditation named on this page.** Hospital accreditations are awarded to the hospital, not to its software supplier. This page shows which product controls a reviewer would look at under each framework, and where evidence is still missing. It is not legal advice. Framework descriptions are our paraphrases, not the standards' text.

| Field | Value |
| --- | --- |
| Document ID | ISMS-XWALK-001 |
| Version | 0.1, draft |
| Evidence review | 2026-12-02 |
| Source control set | [Statement of Applicability](./SOA.md): 93 controls, of which 60 are partial, 28 planned and 5 proposed exclusions. None is marked implemented. |
| Approval | Pending human and legal review |

## How to read this page

The product has one control set, the 93 rows of the Statement of Applicability. This page does not restate their status or gaps. Each row of the [matrix](#crosswalk-matrix) groups those controls and names the part of each hospital framework that the same evidence serves.

"Maps to" means a reviewer working under that clause would ask for this evidence. It does not mean the clause is met. Where the product contributes nothing, the cell says "hospital".

## Frameworks and editions

Editions were checked against the publishers' pages on 2026-12-02.

| Framework | Edition | Who is assessed | Standing of the product |
| --- | --- | --- | --- |
| ISO/IEC 27001:2022 with Amd 1:2024 | 93 Annex A controls. The 2024 amendment adds climate-change text to clauses 4.1 and 4.2 only. | The supplier's management system | Self-assessed, not certified. Audit dates are targets in the [roadmap](./ROADMAP.md). |
| ISO 27799:2025 | Third edition, December 2025. Health guidance on ISO/IEC 27002. It keeps the 2022 control numbers and adds eight health controls. | Nobody: it is guidance, with no certificate | Used as guidance. See [health-specific controls](#iso-277992025-health-specific-controls). |
| HAIT and HAIT Plus 2569 (TMI) | HAIT rests on the Hospital IT Quality Improvement Framework version 2 (seven categories). HAIT Plus 2569 version 2.0 has 39 items in three tiers. | The hospital. HAIT Plus is written for government hospitals, so for a private group it is a reference, not a duty. | Supports the hospital's evidence. Items are not mapped one by one. |
| Cybersecurity Act B.E. 2562 and the NCSA code of practice and standard framework B.E. 2564 | Framework topics: risk identification, protection, detection, response, recovery | An organisation designated as critical information infrastructure. Public health is a listed sector (Section 49). We found no public list naming private hospitals, so designation is for the hospital to confirm. | Supports. See [duties if designated](#cybersecurity-act-duties-if-the-hospital-is-designated). |
| Computer Crime Act B.E. 2550, Section 26, and the traffic-data notification B.E. 2564 | Traffic data kept at least 90 days, extended on an official's order up to two years in total | The hospital as a service provider | Partial support. See [logs and time](#computer-crime-act-section-26-logs-and-time). |
| JCI Accreditation Standards for Hospitals | 8th Edition, effective 1 January 2025 | The hospital | Supports HCT.01.04, HCT.01.05 and MOI.01.02. Elsewhere chapter level only. |
| GHA Standards for Medical Travel | Version 5.0, used for surveys since January 2024 | The hospital's medical travel programme | Back-office records for a Longstay business only |
| PDPA B.E. 2562 | Sections 26, 28 to 29, 33, 37 and 39 | The hospital as controller. The supplier is a processor only where it hosts or supports. | [PDPA pack](./pdpa/README.md) |
| ETDA AI governance guidelines and ISO/IEC 42001:2023 | ETDA guidelines of 2023 and 2024 are voluntary. ISO/IEC 42001 is the AI management system standard. | Either party | Alignment only. No certificate is sought yet. |
| PCI DSS | Version 4.0.1 | Whoever handles account data | Out of scope by design. See [card data](#card-data-pci-dss). |
| Medical Device Act B.E. 2551, amended B.E. 2562 | Section 4 definition | The manufacturer of a medical device | Not a medical device. See [the boundary statement](#non-samd-boundary-statement). |

## Crosswalk matrix

The ISO 27799:2025 column lists only what it adds; every Statement of Applicability number is also an ISO 27799 number. The HAIT column uses the seven framework categories. The JCI column cites a standard number only where we read the standard's own summary; chapter abbreviations alone mean chapter level.

| Control group | Statement of Applicability | ISO 27799:2025 adds | HAIT category | NCSA topic | JCI 8th Edition | Thai law |
| --- | --- | --- | --- | --- | --- | --- |
| Governance, policy, roles | 5.1 to 5.4, 5.31, 5.35 to 5.37 | 6.9 management training | 1 Structure and role | Risk identification | GLD; HCT.01.00 oversight of health IT | Cybersecurity Act duties, if designated |
| Asset inventory and classification | 5.9 to 5.13 | none | 7 Data and information | Risk identification | MOI | PDPA s.39 records of processing |
| Access and authentication | 5.15 to 5.18, 8.2 to 8.5 | 8.35 zero trust principles | 5 Control | Protection | HCT.01.05 | PDPA s.37(1) security measures |
| Cryptography and keys | 8.24 | none | 2 Technology | Protection | HCT.01.01 electronic transmission of patient data | PDPA s.37(1) |
| Logging, monitoring, time | 8.15 to 8.17 | none | 6 Metrics | Detection | HCT.01.05 | Computer Crime Act s.26 |
| Backup, continuity, downtime | 5.29, 5.30, 8.13, 8.14 | 5.42 emergency communication (hospital) | 4 Processes | Recovery | HCT.01.04 planned and unplanned downtime; MOI.01.02 ransomware and cyberattack | none |
| Secure development, change, testing | 5.8, 8.25 to 8.34 | 5.38 requirements analysis and specification | 4 Processes | Protection | HCT.01.05 | none |
| Vulnerabilities and supply chain | 5.19 to 5.23, 8.7 to 8.9, 8.19 | none | 2 Technology | Risk identification, protection | HCT.01.05; GLD for contract oversight | none |
| Incidents and breach notice | 5.24 to 5.28, 6.8 | 5.43 external incident reporting | 4 Processes | Response | MOI.01.02 | PDPA s.37(4), 72 hours; Cybersecurity Act incident reporting, if designated |
| Privacy and health data | 5.34, 8.10 to 8.12 | 5.39, 5.40, 5.41 (hospital and HIS) | 7 Data and information | Protection | MOI; PCC (hospital) | PDPA s.26, s.28 to 29, s.33 |
| People and training | 6.1 to 6.8 | 6.9 management training | 3 People | Protection | SQE; MOI.01.04 security training | none |
| Physical and environmental | 7.1 to 7.14 | none | 2 Technology | Protection | FMS | none |
| AI use | [Kernel evidence annex](./SOA.md#agentic-ai-and-inference-isolation) | none | not mapped | not mapped | HCT.01.03 clinical decision support and AI: not applicable, the product gives no clinical decision support | ETDA guidelines, voluntary |
| Stock, lot and expiry records | Business function, not a security control | none | not mapped | not mapped | MMU, records only; no prescribing or dispensing decision | none |

Not mapped: the individual HAIT Plus 2569 items, JCI measurable elements, and GHI. Mapping those needs the hospital's own accreditation team and the licensed standard text.

## ISO 27799:2025 health-specific controls

| Control | Paraphrase | Position for a back-office ERP |
| --- | --- | --- |
| 5.38 | Analyse and specify security requirements | Same evidence and gap as Statement of Applicability 8.26 |
| 5.39 | Identify each subject of care uniquely | Hospital and HIS. The ERP receives the HIS identifier on a charge line and does not issue or reconcile patient identity. |
| 5.40 | Validate health data shown or printed | Hospital and HIS. The ERP prints financial documents, not health records. |
| 5.41 | Protect health information that is made public | Hospital |
| 5.42 | Communicate in an emergency | Hospital |
| 5.43 | Report incidents to outside bodies | Planned, with the [breach runbook](./pdpa/BREACH-RUNBOOK.md); same gap as Statement of Applicability 5.24 to 5.26 |
| 6.9 | Train management | Planned, with the people controls |
| 8.35 | Apply zero trust principles | Partial. Every request is authenticated and authorised in the same database transaction ([session context](../../obserp/internal/erpcore/store.go)), the model endpoint is loopback only ([policy](../../obserp/internal/policy/policy.go)), and the kernel rejects foreign `Host` and cross-site requests ([server](../../obserp/internal/kernel/server.go)). Gap: no written zero-trust design or network micro-segmentation evidence. |

## Computer Crime Act Section 26: logs and time

**What the law asks, in short.** A service provider keeps computer traffic data for at least 90 days from the day it enters the system. Under the Ministry of Digital Economy and Society notification on traffic data B.E. 2564, an official may order extensions of up to six months at a time and two years in total (clause 12), and device clocks must be set to international reference time, which the notification names as Stratum 0 (clause 11). A hospital that gives staff or patients network access is a service provider for this purpose; counsel should confirm its category.

**What the product records.** Security events go to an append-only table that API roles cannot change ([migration](../../db/migrations/20261116090000_security_events.sql), [description](../SECURITY_EVENTS.md)). Since the Next.js retirement only membership and role changes reach it, through database triggers. The kernel writes no sign-in, two-step verification or backup events, and its own create routes write no audit-log row; database commands still write theirs. Timestamps come from the database. This is the open gap under Statement of Applicability 8.15.

**What it does not do.**

- It is not the hospital's traffic-data log. It records application events, and it stores the network prefix of an address only (`/24` for IPv4, `/48` for IPv6) as a privacy measure. Traffic data that identifies a user's connection must come from the hospital's network, proxy and identity systems.
- It has no hold that an official's order could be applied to. The only deletion path for security events is an administrator command that refuses to remove anything younger than 365 days, with a default of 730 ([test](../../db/tests/security_events.sql)). Nothing schedules that command. Deleting a workspace deletes its events with it.
- It does not check that the host clock is synchronised. This is the open gap under Statement of Applicability 8.17.

**What the hospital should do.** Keep network, proxy and sign-in logs in its own log system for at least 90 days with synchronised clocks, and export the ERP's security events to that system if it wants one timeline.

## Cybersecurity Act duties, if the hospital is designated

These duties fall on the designated organisation, not on its supplier. The product can supply evidence for three of them.

| Duty | Section | Evidence the product can supply |
| --- | --- | --- |
| Risk assessment and audit at least once a year, with a summary to NCSA | 54 | The Statement of Applicability and its gap list as the supplier's input to the hospital's assessment |
| Monitoring for threats | 56 | Security events and the repeated-lockout warning (Statement of Applicability 8.15, 8.16). Automated alerting is an open gap. |
| Reporting and responding to an incident | 57, 58 | The [breach runbook](./pdpa/BREACH-RUNBOOK.md) draft. A later NCSA notification adds a 24-hour report; the hospital's own procedure governs. |

## PDPA Section 26 and the Google Workspace boundary

Health data is sensitive personal data under PDPA Section 26. The product's position for a hospital back office:

- **What it holds.** Charge and billing data from the HIS, supplier and staff records, and documents the finance team scans. A charge line carries a patient identifier and a service code, so it is personal data and can reveal health information. Treat it as sensitive.
- **Where it runs.** On the hospital's own server. The language model and OCR run on that machine; the model endpoint must be loopback and cloud model credentials are refused ([policy](../../obserp/internal/policy/policy.go), [tests](../../obserp/internal/policy/policy_test.go)). The product itself sends no personal data to a cloud service. Sections 28 and 29 are engaged by any external service the hospital connects.
- **Phones and tablets.** The mobile shells run no model. They send assistant requests to the hospital's server at a private Tailscale address ([relay](../../obserp/cmd/obserpd/tailnet_ai_relay.go)). Tailscale encrypts traffic between devices, but its coordination service is operated abroad and its fallback relays may sit outside Thailand, so the hospital should assess that path or use its own private network. The relay's built-in default address is a development node and must be replaced before any hospital device is enrolled.
- **What it cannot do yet.** The data-subject request inbox, erasure, export, retention purge, consent records and incident register exist as tested database commands, but no screen or kernel route reaches them in this revision. See the status notes in the [PDPA pack](./pdpa/README.md).
- **Google Workspace.** Workspace offers data regions in the United States and the European Union only, with no Thailand option, and data regions do not cover logs or every service. Putting health data in Workspace is therefore a cross-border transfer of sensitive data. The rule for this deployment is that **no health data is sent to Workspace**: Workspace is used for sign-in, directory and mail delivery of non-clinical notices. The software guard that enforces this rule is being built and is not in this revision; until it merges the rule is a configuration and policy commitment, not a tested control. See [cross-border transfers](./pdpa/CROSS-BORDER-TRANSFERS.md).

## Non-SaMD boundary statement

The Medical Device Act B.E. 2551, as amended in B.E. 2562, defines a medical device in Section 4 by the manufacturer's intended use. Software is within the definition when it is intended for purposes such as diagnosing, preventing, monitoring, treating or alleviating disease or injury in humans.

The Thai FDA's guideline on software, issued in November 2022, lists a facility's software for internal operations, appointments and payment among software that is not a medical device (item 9.6). It lists software that stores or transmits patient-specific medical images or data among devices (item 10.1). The back-office functions below fall on the first side of that line.

**Declaration.** obserp is back-office enterprise resource planning software. Its intended use is finance, purchasing, inventory, human resources, customer management and document handling. It is not intended for, and is not marketed for, any medical purpose. Specifically:

- It does not diagnose, screen, triage or predict a condition.
- It does not recommend, select or calculate a treatment or a dose.
- It gives no clinical decision support and raises no clinical alert.
- It does not process medical images or signals and does not drive or read a medical device.
- It is not a hospital information system, laboratory system or picture archive, and does not replace one.
- Its AI features work on business documents: receipts, invoices, procedures. They are not offered for clinical questions.

**Two facts a reviewer should know.**

1. The product has a visit-records module for standalone clinics: appointments and visit notes, with clinical fields hidden from roles without clinic permission ([commercial module](../../obserp/internal/modules/commercial/handler.go)). It stores and shows what a clinician typed. It does not analyse it. Because it holds patient-specific clinical data it sits near the line the guideline draws, and it would need its own assessment before being offered to a health facility. It is not part of the hospital offer, where the clinical record stays in the HIS.
2. The database enables that module when a workspace's business type is `clinic` or `hospital`. A hospital back-office installation must therefore either use a business type that leaves it off or withhold the clinic permission from every role. This is an installation decision that has to be written into the deployment record; it is not enforced by a hospital-specific switch today.

Stock, lot and expiry records for medicines are inventory records. They support the hospital's medication management but make no prescribing or dispensing decision.

This declaration is the supplier's statement of intended use. It is not a ruling by the Thai FDA. A change that adds any function in the list above would need a fresh assessment before release.

## Card data (PCI DSS)

The product has no field, table or API for a card number, expiry date, security code or other account data, and no code path that receives one. It has no card-acquiring integration. A card payment is taken on the acquirer's or payment provider's own terminal or page, and the ERP records the method as the label `card` with the amount and a reference.

Under PCI DSS v4.0.1 a system is out of scope when it does not store, process or transmit account data and is segmented so that it cannot affect the security of the cardholder data environment. The product meets the first condition by design. The second depends on the hospital's network: the ERP server must not share a segment with payment terminals. The hospital, as the merchant, remains responsible for its own PCI DSS obligations and for its payment provider.

## What is still owed

- Legal review of every Thai-law line on this page.
- Item-level mapping to HAIT Plus 2569 and to JCI measurable elements, done with the hospital.
- The Workspace guard, with a test that shows a blocked message.
- A per-installation server address for the mobile shells in place of the development default.
- Screens or kernel routes for the privacy commands that are database-only today.
- A hospital deployment record that fixes the business type and the clinic permission.
- Clock synchronisation evidence and a log retention decision for each installation.
- Everything marked as a gap in the [Statement of Applicability](./SOA.md).
