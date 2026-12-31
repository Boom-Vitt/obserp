# Personal-data breach runbook

> **TEMPLATE / DRAFT — not legal advice.** Must be reviewed by a qualified Thai lawyer before use. obserp holds no PDPA certification (none exists) and this does not make any deployment compliant.

Applies to any breach of security that leads to loss of, or unauthorised or unlawful access to, use, alteration, correction or disclosure of personal data: confidentiality, integrity or availability breaches. Owner decisions on the incident owner and regulator contact are tracked in #250.

Legal basis: PDPA section 37(4) (controller notifies the PDPC Office without delay and, where feasible, within 72 hours after becoming aware, unless the breach is unlikely to result in a risk to rights and freedoms; if high risk, also notify data subjects and remedial measures without delay); section 40(2) (processor notifies the controller); PDPC Notification on Criteria and Procedures for Notifying Personal Data Breaches B.E. 2565 (2022).

> **Register status (evidence review 2026-12-02): database only.** The register tables and the `breach_incident_command` RPC remain ([breach register migration](../../../db/migrations/20261118031957_breach_incident_register.sql), [guardrails migration](../../../db/migrations/20261118040000_breach_register_guardrails.sql), [pgTAP test](../../../db/tests/breach_incident_register.sql)). The **Settings > Personal-data incidents** screen (`/settings/breach-incidents`) that called them was TypeScript. It was retired with the Next.js cutover ([NEXTJS-RETIREMENT-GATE.md](../../architecture/NEXTJS-RETIREMENT-GATE.md)) and has not been ported to the Go kernel or the embedded UI ([routes](../../../ui/src/router.tsx)); this is a gap. Until it is ported, keep the register in the operator's own private record, using the fields under [Register entry](#register-entry-fake-example). The steps in the next section describe the retired screen and the rules the database command enforces.

The register helps track incident assessments and
notification evidence. It does not send notifications. Related security-event IDs
can be linked from the same workspace, including sign-in, verification, role,
operator, backup and emergency-access events. Security-event retention preserves
events linked to incident revisions while removing unrelated expired events.

## Track an incident in the register

1. Select **New incident**. Record when the controller became aware, the reporter,
   breach type, description, data categories, approximate counts and sensitive-data
   involvement. Enter dates in your device's local time. The register stores UTC.
2. Save the initial revision while the assessment is pending. The entry and the
   owner/admin dashboard show the deadline derived from awareness plus 72 hours.
   An overdue entry warns until a PDPC notice is recorded or an assessment records
   that notification is not required. Changing status alone does not clear it.
3. Record the risk level and reasoning. A decision that PDPC notification is not
   required needs a documented no-risk assessment. A later correction creates a
   new revision and retains the previous assessment.
4. After sending a PDPC notice, record its timestamp, channel, reference and content
   summary. A notice sent after 72 hours also needs a reason for the delay.
5. Record containment and remediation notes. For high-risk incidents, record that
   data-subject notification is required, its sent time, method and notified count
   before closing. Every closed incident needs a closure time and a completed
   notification decision. Send notices through the channel confirmed by your lawyer.
6. Open **Revision history** to inspect earlier snapshots. Select **Export entry as
   JSON** to obtain all revisions, notification details and related event IDs for
   review. Protect the exported file as incident evidence containing personal data.

Only owners and administrators in the active workspace can read or save entries.
Each save appends a full snapshot. A stale editor must reload before saving, and
existing revisions cannot be edited or deleted through the application. The
Go kernel has no route for this feature, and the bundled TypeScript ERP server
that had one is retired (see the status note above).

## Roles

| Role | Who (fill in) | Duty |
| --- | --- | --- |
| Incident owner | [Name, 081-234-5678] | Leads response, decides on notification with the DPO / lawyer |
| DPO or privacy contact | [Name, dpo@example.com] | Risk assessment, regulator and data-subject communication |
| Technical lead | [Name] | Contain, investigate, preserve evidence |
| Communications | [Name] | Data-subject and customer messages |
| Lawyer | [Firm] | Confirms notification decisions |
| Processor contact (if obserp hosts or manages) | [Name] | Notifies the controller within the DPA deadline (e.g. 24 h) and assists |

## Timeline (T0 = time the controller becomes aware)

| When | Action |
| --- | --- |
| T0 | Open a register entry. Record time of awareness, who reported it and how. |
| T0 – 4 h | Assess whether the report is credible and check the facts. Contain: revoke sessions, rotate keys, disable accounts, isolate hosts. Preserve logs and evidence. |
| T0 – 24 h | Assess risk to rights and freedoms: data types (sensitive data raises risk), number of people, identifiability, likely harm (fraud, discrimination, distress), whether data was encrypted. Decide: no risk / risk / high risk. |
| ≤ T0 + 72 h | If there is a risk: **notify the PDPC Office** in writing or by the electronic channel it designates. If not all facts are known, send what is known and follow up. |
| Without delay | If **high risk**: notify affected data subjects with the breach details and remedial measures, and what they can do (e.g. change passwords, watch for phishing). |
| If later than 72 h | Record the reasons for delay. The PDPC notification allows a controller to ask the Office to waive liability for late notice by explaining the unavoidable reason; check the current rule and deadline with the lawyer. |
| After closure | Review security measures, fix root cause, update the risk register (PR #246) and this runbook. |

If the breach is assessed as unlikely to result in any risk, do not notify, but **record the assessment and reasons** in the register.

## Content of the notice to the PDPC Office (as far as known)

- Nature and categories of the breach; categories and approximate number of data subjects and records involved.
- Name and contact of the DPO, or of the person coordinating.
- Likely consequences.
- Measures taken or proposed to prevent, stop or fix the breach and to remedy harm.

## Register entry (fake example)

| Field | Example |
| --- | --- |
| Breach ID | BR-2027-0001 |
| Aware at | 2027-04-02 09:30 (UTC+7) |
| Reported by | Staff member via helpdesk |
| Type | Confidentiality |
| Description | Synthetic customer CSV disclosed to an unintended recipient |
| Data / subjects | Name, phone, e-mail · 120 customers |
| Risk level | Risk (not high): recipient confirmed deletion in writing |
| PDPC notified | 2027-04-03 15:00 (UTC+7), reference [PDPC-REF-0000] |
| Data subjects notified | No — not high risk; reason recorded |
| Containment / remediation | Recipient deletion confirmed; export permission limited to owners |
| Closed | 2027-04-10 |

---

> Fake data only.
