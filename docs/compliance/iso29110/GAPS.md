# ISO/IEC 29110 Basic Profile: Gap List

> **Status: PLANNED / IN PROGRESS.** ISO/IEC 29110 Basic profile readiness only. obserp has **not** been assessed or certified against ISO/IEC 29110 or any other standard. Fake data only.

| # | Gap | Activity | Who | Action |
| --- | --- | --- | --- | --- |
| G1 | No single approved project plan (scope, roles, schedule, risks, delivery instructions) | PM.1 | Fix team drafts, owner approves | Fill [PROJECT-PLAN.md](./templates/PROJECT-PLAN.md) for the next release |
| G2 | Progress status not recorded against plan | PM.2, PM.3 | Monitor / fix team | Fill [PROGRESS-STATUS-RECORD.md](./templates/PROGRESS-STATUS-RECORD.md) every two weeks (can reuse tracker #210 data) |
| G3 | Meetings and decisions with the customer/owner not recorded | PM.2 | Owner | Use [MEETING-RECORD.md](./templates/MEETING-RECORD.md); keep records with real data private |
| G4 | Change requests not distinguished from new work | PM.2 | Fix team | Use [CHANGE-REQUEST.md](./templates/CHANGE-REQUEST.md) or an issue with the same fields |
| G5 | Requirements spread across issues and docs, not versioned per release | SI.2 | Fix team | Fill [REQUIREMENTS-SPECIFICATION.md](./templates/REQUIREMENTS-SPECIFICATION.md) per release |
| G6 | No traceability from requirement to design, code and test | SI.3 to SI.5 | Fix team | Fill [TRACEABILITY-RECORD.md](./templates/TRACEABILITY-RECORD.md); optionally automate from `Fixes #` links |
| G7 | No release-level test report | SI.5 | Fix team | Fill [TEST-RECORD.md](./templates/TEST-RECORD.md) per release, linking CI runs |
| G8 | No change log file in the repository | SI.6 | Fix team | Start a change log from [CHANGE-LOG.md](./templates/CHANGE-LOG.md) |
| G9 | No formal acceptance / closure record per release | PM.4, SI.6 | Owner | Fill [ACCEPTANCE-RECORD.md](./templates/ACCEPTANCE-RECORD.md) |
| G10 | Project repository backup not evidenced | PM.2 | Owner | Schedule an off-GitHub mirror or backup and record restore tests |
| G11 | Company entity not registered | Prerequisite | **Owner only** | #206 |
| G12 | Assessment body selection, application, fees and digital-voucher application | Assessment | **Owner only** | #207 |

Items G11 and G12 are `status:needs-owner`. Agents can prepare drafts and checklists only.

---

> Fake data only. Not assessed, not certified.
