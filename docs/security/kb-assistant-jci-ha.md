# Staff knowledge assistant: security controls for JCI, HA and PDPA

Item 72. The "ถาม AI" tab answers staff questions from published helpdesk KB
articles only. This page maps its controls to accreditation and privacy points.
The standard references are at chapter level. Check them against the edition
the hospital is surveyed on before quoting them in a survey binder.
Roles, article access and the publishing lifecycle are in
[kb-assistant-rbac.md](kb-assistant-rbac.md).

| Control | Where it lives | Evidence (test) |
|---|---|---|
| Audience by role, department and branch. Owners and admins read every article. Other staff read articles meant for everyone, or ones that list their role, their org-chart department or their current home branch. Non-members read nothing. | `private.kb_audience_allows` in `db/migrations/20261231020000_kb_assistant_security.sql`, called by the `kb_articles` RLS policy, so retrieval, suggestions and article fetch are filtered in the database | `db/tests/kb_assistant_security.sql` (tests 1-4, 8, 9, 11) |
| Zero egress. Chat and embedding origins must be loopback; a remote URL stops the answer path. | `kbsec.CheckLocalModelURL` (`obserp/internal/kbsec`) on every KB model call; `resolveLocalAIBackend` refuses non-loopback `AI_BASE_URL`, `MLX_HOST`, `OLLAMA_HOST` | `TestCheckLocalModelURL`, `TestKBModelOriginMustBeLoopback` (`cmd/obserpd/kb_egress_test.go`) |
| PII/PHI redaction before logging. Thai ID numbers, phone numbers and other digit runs of 9 or more digits, and HN/AN/VN/MRN and "เลขผู้ป่วย" identifiers become `[ปกปิด]`. | `kbsec.Redact`; the audit RPC also refuses any unbroken run of 9 or more digits | `TestRedact`, `TestRecordAskRedactsBeforeWriting`, pgTAP test 6 |
| Audit trail. One row per question: user and time from the session, redacted question and its SHA-256, redacted answer, cited article ids, refused flag. Staff cannot read or change it. | `private.kb_ask_audit`, written only through `public.kb_record_ask_audit` (`kbsec.RecordAsk`) | pgTAP tests 5, 7, 10, 12-14 |
| Knowledge scope. Only published articles are indexed; tickets, chats, drafts and patient data are never indexed. | database-rag indexer (W1) | W1 index/unindex tests |
| Least privilege and separation of duties. `kb:read`/`kb:ask` for every member; writing, approving and auditing are separate roles, and an author cannot publish their own article. Every change is versioned. | `db/migrations/20261231030000_kb_assistant_rbac.sql`; see [kb-assistant-rbac.md](kb-assistant-rbac.md) | `db/tests/kb_assistant_rbac.sql`, `TestKBManageCapabilityMatrixAndLifecycle` |

## Mapping

- **JCI, Management of Information (MOI).** Confidentiality, security and
  integrity of information, with access based on need and job role: the
  audience rule, the zero-egress guard and the immutable audit trail.
  Staff get current approved policies at the point of work: the
  published-only scope and article citations.
- **HA (Thailand), Part I-4, information and knowledge management.** Staff can
  reach reliable, current organisational knowledge. Information is kept
  secure and confidential: citations to published articles, a refusal when no
  permitted article supports an answer, and the controls above.
- **PDPA B.E. 2562.**
  - Section 26 (sensitive data, including health): patient identifiers are
    redacted before anything is stored, and patient data is out of the KB scope.
  - Section 37(1) (security measures): access control by role, department and
    branch; processing stays on this machine; the audit log.
  - Section 39 (records of processing): `kb_ask_audit` records who asked what
    and when, without the identifiers.
  - Section 40 (processors): no third-party AI processor is involved, because
    no model call leaves loopback.

## Known limits

- Redaction is pattern based. Names, and identifiers with fewer than 9 digits
  and no HN/AN/VN/MRN label, are not caught. Over-redaction (for example two
  dates written next to each other) is accepted.
- Branch audience uses the employee record's `home_branch`. Per-user branch
  grants (item 63) should replace it once they reach main.
- Retention of `kb_ask_audit` follows the workspace retention policy. No purge
  job is added here. Holders of `kb:audit` (owner, kb_auditor) read it in the
  audit tab of จัดการคลังความรู้, with the asker shown as a pseudonym.
