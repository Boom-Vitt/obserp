# ISO/IEC 29110 Basic Profile Readiness

> **Status: PLANNED / IN PROGRESS.** ISO/IEC 29110 Basic profile readiness only. obserp has **not** been assessed or certified against ISO/IEC 29110 or any other standard. Fake data only.

ISO/IEC 29110 (software engineering lifecycle profiles for very small entities) defines two processes for the Basic profile: **Project Management (PM)** and **Software Implementation (SI)**. This folder maps both to evidence that already exists in this repository and provides record templates for the gaps.

| File | Purpose |
| --- | --- |
| [MAPPING.md](./MAPPING.md) | PM and SI activities mapped to concrete repository evidence, with status |
| [GAPS.md](./GAPS.md) | Gap list for the owner and the fix team |
| [templates/PROJECT-PLAN.md](./templates/PROJECT-PLAN.md) | Project plan (PM.1) |
| [templates/PROGRESS-STATUS-RECORD.md](./templates/PROGRESS-STATUS-RECORD.md) | Progress status record (PM.2, PM.3) |
| [templates/MEETING-RECORD.md](./templates/MEETING-RECORD.md) | Meeting record (PM.2, PM.3) |
| [templates/CHANGE-REQUEST.md](./templates/CHANGE-REQUEST.md) | Change request (PM.2, SI) |
| [templates/REQUIREMENTS-SPECIFICATION.md](./templates/REQUIREMENTS-SPECIFICATION.md) | Requirements specification (SI.2) |
| [templates/TRACEABILITY-RECORD.md](./templates/TRACEABILITY-RECORD.md) | Requirement to design, code and test traceability (SI.2 to SI.5) |
| [templates/TEST-RECORD.md](./templates/TEST-RECORD.md) | Test cases, procedures and test report (SI.5) |
| [templates/CHANGE-LOG.md](./templates/CHANGE-LOG.md) | Release change log (SI.6) |
| [templates/ACCEPTANCE-RECORD.md](./templates/ACCEPTANCE-RECORD.md) | Acceptance and project closure (PM.4, SI.6) |

## Edition and scheme (checked 2026-12-02)

- The management and engineering guide for the Basic profile is now ISO/IEC 29110-5-1-2:2025, a full International Standard that replaced the 2011 technical report. The profile specification is ISO/IEC 29110-4-1:2018.
- The mapping in this folder uses the Basic profile's PM and SI activity names. It has not been re-read against the 2025 text. Do that before applying for an assessment.
- In Thailand, depa's [digital service account criteria](https://www.depa.or.th/storage/app/media/file/Criteria%20for%20preparing%20a%20digital%20service%20account%20to%20promote%20Thai%20digital%20entrepreneurs%20Signed.pdf) accept an unexpired process certificate such as ISO/IEC 29110 or CMMI, and depa offers a [standardisation voucher](https://depa.or.th/en/digitalservice/digital-standardization-voucher) toward the cost.
- depa's [dSURE mark](https://www.depa.or.th/th/dsure) publishes criteria for hardware and cloud services only. We found none for packaged software, so do not plan on dSURE for this product without asking depa first.

## How it fits

- Most evidence already lives in GitHub: milestones, issues, the PR template, CODEOWNERS review, CI workflows and release assets.
- Templates are filled only where GitHub does not already hold the record. Filled records that contain real customer or company data are kept privately, never in this public repository.
- Related: ISO/IEC 27001 groundwork in `docs/compliance/` (#203). The assessment application and digital-voucher steps are owner-only (#207) and require a registered company (#206).

## Tracking

- Issue: #205
- Tracker: #210

---

> Fake data only. No real company data, personal data, passwords or tokens. Not assessed, not certified.
