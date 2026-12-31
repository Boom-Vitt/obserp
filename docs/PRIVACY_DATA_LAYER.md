# Shared privacy data layer

This is an initial integration layer for issue #349. It is not a clinical module,
a legal determination, or evidence of PDPA compliance or certification. Use fake
data to evaluate it. The operator and qualified Thai counsel must review actual
processing purposes, lawful bases, retention schedules, and deployment controls.

## Coverage

`privacy_classification` registers every public base-table column. Its five classes
are public, internal, personal, sensitive, and health. Existing fields start with
conservative classifications and `review_required = true`. Identity and credential
names receive a sensitive default. These are inferred defaults, not a completed
classification review. `protection = unverified` makes no encryption claim.
The database test fails when a later migration adds an unregistered column.
Platform-managed authentication and storage schemas need their own review.

The vault, clinic patient profile and health payloads, FHIR resource payloads,
and employee documents use installation encryption. Tax and national IDs (#257)
and the emergency chart's name and text, SOAP history and note attachments use
the protected-value tables described in [sensitive fields](./sensitive-fields.md),
with an owner-run migration for values stored before them. Other legacy module
fields still need review.

The production runtime is the bundled Next.js server. The separate Go operation
port has no installation-key or privacy-scheduler capability. Its two privacy
operations, and the research export page and routes, return an explicit 503
without touching storage. A reviewed Go adapter remains outside this slice; the
catalog test does not imply native port parity.

The vault uses AES-256-GCM for all payload classes. Authenticated additional data
binds workspace, record, opaque subject ID, purpose, and classification. Metadata
remains queryable inside authorized commands. Payloads and installation keys are
excluded from audit metadata. Direct API table access to the vault is revoked.

## API and hooks

`POST /api/privacy` uses the existing verified session, MFA, owner/admin, and
mutation-origin boundary. Responses use `Cache-Control: no-store`. Supply an
`operation` and the following fields:

| Operation | Fields | Result |
| --- | --- | --- |
| `profile` | None | Saved business-type requirements and `shared_vault_only` scope |
| `consent` | `subjectId`, `purpose`, `granted`, `explicit`, `noticeRef` | Consent ID and recorded transition |
| `retention` | `purpose`, `days`, `healthReviewed`, `reviewRef` | Operator-approved policy |
| `reschedule_retention` | `purpose`, `reviewRef`, optional `limit` (1–500, default 100) | Number of existing vault expiries shortened |
| `rotate` | Optional `limit` (1–10, default 10) | Rotated count, conflict count and configured key version |
| `key_inventory` | None | Encrypted-source, key-version and retained-count inventory for this workspace |
| `write` | `subjectId`, `purpose`, `classification`, `value` | New encrypted record ID |
| `read` | `id` | Decrypted value after mandatory database read audit |
| `hold` | `id`, `held`, `reviewRef` | Recorded legal-hold state |
| `erase` | None | Count of due, unheld payloads erased in this workspace |
| `processor` | `processorRef`, `purpose`, `legalBasisRef`, `agreementRef`, `dataClasses` | Processor metadata ID |
| `export_processors` | None | Processor metadata for a ROPA adapter, up to 1,000 rows |

Purposes are lowercase identifiers of at most 80 characters. Subject IDs are
opaque UUIDs. References identify reviewed documents, without copying subject
names or document contents. Requests are limited to 64 KiB; plaintext payloads
are limited to 32,000 bytes. Vault payload classes are personal, sensitive, or
health. The processor hook records declared references; it neither signs an
agreement nor authorizes or transmits data to a processor.

Versioned CRM consent capture (#253) records every purpose in these shared
consent records, with the purpose key, the contact as subject and the notice
version as reference, so ROPA consent counts and vault consent checks include it.
Withdrawing in either place, or erasing the contact, withdraws in the other. A
shared re-grant for a CRM contact needs new versioned evidence.

The restricted vault slice supports consent-based processing only. Withdrawal
immediately blocks further consent-based reads and writes. It preserves an audit
transition and does not automatically erase legally retained or held data.
Other lawful bases and proof of consent capture belong to the reviewed adapters
in #253. The API cannot infer a payload's legal classification from its contents.

Sensitive and health payloads require explicit consent in every business type.
Clinic and Hospital also require explicit consent for personal vault payloads
and a health-reviewed retention policy. General and Other share the baseline.
Changing the saved profile re-evaluates these requirements on subsequent reads.
A downgrade never disables encryption, read auditing, or health-class checks.
Commands serialize per workspace so consent withdrawal, profile changes, holds,
and erasure cannot race their authorization decisions.

Vault and clinic detail reads mirror their trusted command audit events into
the shared `security_events` data-access trail. Emergency chart and visit-note
reads mirror `personal_access_log` events into that trail. The event contains
actor, record reference and field names. It contains no decrypted values or
ciphertext. A shared-audit failure rolls back the command. Direct RPC callers
receive the same protection. Clinic/Hospital selection sets access logging to
`all` and refuses a lower scope while that profile is selected. These mandatory
vault and clinical events also survive a later profile downgrade.

## Retention and scheduling

There is no invented medical retention period. An owner/admin must record a
reviewed policy before storage. `healthReviewed` records the operator's assertion;
it does not certify lawyer review. The 1–36,500 day range is a technical input
bound. Each record snapshots its approved expiry when created. Policy changes
apply to new records. After approving a shorter policy, explicitly invoke
`reschedule_retention` with a review reference. Repeat bounded batches until the
returned count is zero. Each affected expiry becomes the earlier of its previous
expiry and collection time plus the approved period. Rescheduling never extends
retention or clears a legal hold. Each batch records its review reference and
count. This command only reschedules vault records. Clinical charts follow the
`clinical_records` personal-data retention category, and customer and registry
patient erasure covers linked clinical records (see sensitive fields).

`POST /api/cron/privacy` uses the existing `X-Cron-Secret` boundary. Configure the
installation's scheduler to invoke it; this change creates no host scheduler.
It calls the service-only `purge_privacy_vault` command, processing up to 100
workspaces and 100 due records per workspace per invocation. Repeat invocations
continue the batch. Legal holds prevent erasure. Expired records remain unavailable
for ordinary reads even while held. Erasure and its payload-free audit commit
together. No legacy table is erased by this job.

## Installation keys and rotation

Set `OBSERP_DATA` to the installation's protected absolute data directory.
The application creates a private 32-byte `privacy-key-1` file with the operating
system CSPRNG on the first write. Key publication is atomic across processes.
Symlinks, malformed keys, and group/world-readable key files are rejected.
No key is sent to the database, browser, processor, or external key service.
Provision private filesystem permissions on every deployment platform; failures
to verify them fail closed.

To rotate new writes, set `OBSERP_PRIVACY_KEY_VERSION` to a new positive
integer and restart the application. A new key file is created for that version.
Existing envelopes select their original key version and remain readable.
Never overwrite an existing key file. Database-only backups cannot recover
missing keys.

### Re-encrypt existing installation payloads

1. Stop application writes and take a coordinated database and private key-file
   backup. Keep the recovery copy on protected storage under operator control.
2. Choose a previously unused key version, set `OBSERP_PRIVACY_KEY_VERSION`
   and restart the application.
3. As an owner/admin, invoke `rotate` for each workspace. Repeat until the
   `key_inventory` reports no rows on earlier versions. Inspect conflict counts
   and retry after concurrent writes finish. The server rechecks the initiating
   administrator's membership for each maintenance operation.
4. Verify representative authorized reads and restore the backup to an isolated
   installation with its original key files. Confirm its records remain readable.

The bounded inventory covers vault payloads, clinic patient profile and health
payloads, imported FHIR payloads, and employee document metadata and bytes. Each
envelope is authenticated with its original workspace, record, subject, purpose
and classification. The server verifies the replacement decrypts to identical
bytes before a ciphertext compare-and-swap. A concurrent modification is skipped,
and a damaged envelope or missing key fails closed. A failure after earlier
records committed can be retried. HTTP maintenance responses contain only counts
and versions. SQL maintenance capabilities belong only to the server service role;
ordinary authenticated sessions cannot replace ciphertext.

### Recover and retire keys

Keep old keys while any retained record **in any workspace**, retained database
backup or recovery copy needs them. An inventory for one workspace cannot prove
a key is unused by the whole installation. Independent inbox and research-export
key domains are outside this inventory. It does not encrypt legacy plaintext.

For recovery, stop writes, restore a matched database backup and its key files to
the protected installation directory, verify private file permissions, and test
authorized reads before reopening access. A wrong, missing or damaged key must
produce an unavailable response; do not generate a replacement with the same
version. Preserve the original failure evidence without recording key material.

Automatic key deletion is deliberately absent. Before manually retiring a key,
verify all workspace inventories and expire every dependent backup/recovery copy
under the approved retention schedule. Keep a verified recovery copy until that
review is complete. The fake-data test rehearses old-key loss and restoration;
it is not proof of an operator's actual backup procedure.

## Remaining integrations

Keep #349 open for the owner's review of inferred legacy classifications,
broader read adapters (#258) and the Go operation-port adapters (owner decision
#747). ROPA assembly (#259) already includes processor purpose,
agreement, legal basis and data classes through `ropa_command` and `RopaDraft`.
Application sharing controls (#358) remain separate. Emergency
access (#353) is a separate restricted-chart grant on Emergency records.
Research exports (#355) are a separate audited API: they do not read or write
this vault, and a pseudonymised file is still personal data. This API grants
no clinical care-team roles and provides no emergency-access exception.
