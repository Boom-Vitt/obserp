# Sensitive fields and default masking

#257 protects the Social Security insured number in `hr_ssf_employees` and the
tax or national ID of clients, vendors, the organization (seller and payer) and
payroll tax profiles. It does not certify a deployment or change backup formats.
The SSF sections below come first; tax IDs follow in their own section.

Ordinary Social Security lists, API results and CSV support reports return only
`xxxxxxxxxx000` style masks, including while legacy migration is pending.
Accountants retain those report and support-export permissions. Only an owner
or admin with current HR access can explicitly download an SSO filing containing
full insured numbers. That request records a `field_revealed` security event
before the server decrypts anything. Audit failure, unavailable keys, wrong
bindings and damaged envelopes prevent the download. The employee editor leaves
an existing number unchanged when its number input is blank; a new employee
requires a number.

The assistant's fixed reader catalog excludes the employee table, its protected
columns and all reveal and migration RPCs. There is no assistant reveal tool for
this field. A user can still type personal data into free text or chat; this is
not a detector or scrubber for such content.

## Storage and keys

`ssf_ciphertext` uses the existing Node authenticated AES-256-GCM `p1` envelope.
Authenticated additional data binds the workspace, employee, purpose
`hr_ssf.number` and sensitive classification. Encryption happens in the server
before a normal write reaches PostgreSQL. Direct session SELECT access to
`ssf_number`, `ssf_ciphertext` and `ssf_lookup` is revoked. The old plaintext
write RPC is also revoked; protected writes are service-only and recheck the
current actor's owner/admin membership. The session HR check runs before key use.

Keys are private files in the existing `OBSERP_DATA` directory outside
PostgreSQL. `privacy-key-N` encrypts envelopes at version N.
`privacy-lookup-key-1` is a separate stable HMAC key used for workspace-scoped
uniqueness. Its public fingerprint accompanies the keyed digest, and a different
fingerprint is rejected when protected workspace rows exist. Do not remove or
replace the lookup key during encryption-key rotation. No model or additional
library is required.

On Windows, the data directory and key files must have the current user's owner
SID and a protected, single-owner allow DACL with read access. New keys receive
an owner-only ACL before any secret bytes are written. Existing loose ACLs and
reparse points are rejected, never silently repaired. Unix installations retain
the owner-only key mode check. Key reads reject extra hard links and verify the
opened file's identity before returning its bytes.

Back up and protect **all** installation key files separately from database-only
exports, with owner-only filesystem permissions. Losing a required encryption key
prevents decryption. Losing the lookup key prevents further insured-number
changes or migration in an already protected workspace. Restore the original
private files from a secured key backup; generating replacement keys does not
recover the records. Existing backup files, PostgreSQL WAL and older dumps may
still contain historical plaintext and need their own retention and protection.
If any key is lost, stop writes and restore the original key before restarting.
The existing key writer can create a replacement file for a missing active
version; that replacement cannot decrypt records encrypted with the lost key.

## Existing installations

The schema migration does not access a key or automatically rewrite existing
personal data. Legacy values remain privileged plaintext until the owner runs
the bounded server migration. Session reads are masked immediately. Filing
reveal fails closed for any selected employee whose value is still legacy.
New or changed numbers are blocked while any legacy row remains in that
workspace, so uniqueness cannot split between plaintext and keyed digests.
Other employee details and existing monthly wage workflows remain editable.

After taking a recoverable database and key backup, sign in as the owner or
admin, open the ERP site's browser developer console and run this same-origin
request. It uses the existing signed-in session and prints counts only.

```js
const response = await fetch('/api/privacy', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ operation: 'migrate_ssf', limit: 100 }),
});
if (!response.ok) throw new Error('Migration unavailable; review server/key setup');
console.log(await response.json());
```

Repeat until `{ migrated: 0, conflicts: 0 }`. A conflict means the row changed
since selection and was preserved; rerun the request. Each committed row is
verified by decrypting the newly generated envelope before a compare-and-swap
update replaces the old value. The API returns counts, never migration values.
Migration is installation privacy maintenance and requires current owner/admin
membership, independently checked in SQL. It does not grant ordinary report
readers access to legacy rows.

The classification registry intentionally keeps the legacy presentation column
`unverified`, since an installation may not have completed migration. It marks
`ssf_ciphertext` as application encrypted and `ssf_lookup` as sensitive metadata.

## Rotation

Set `OBSERP_PRIVACY_KEY_VERSION` to the new positive integer and restart the
ERP server through its normal operator process. Preserve old keys. From the same
signed-in console, send `{ operation: 'rotate', limit: 10 }` to `/api/privacy`
using the request above. Repeat until `rotated` and `conflicts` are both zero.
SSF envelopes participate in the existing bounded rotation inventory and
compare-and-swap commits. Send `{ operation: 'key_inventory' }` to inspect source,
version and count before considering key retirement. Retain every old key needed
by backups or other retained encrypted data. The stable lookup key does not rotate
with envelope keys.

## Tax and national IDs

`clients.tax_id`, `vendors.tax_id`, `org_settings.tax_id` and
`payroll_tax_profiles.tax_id` stay readable but hold only a mask such as
`xxxxxxxxxx123` (the last three characters). Lists, record pages, edit forms,
CSV and report screens, the Go and mobile readers, the MCP reader catalog and
the assistant evidence builder therefore receive masks without code changes.
The MCP reader and the evidence builder also mask any tax-ID-named value inside
JSON, such as the buyer and seller IDs in issued invoice snapshots.

The value lives in the server-only `protected_tax_ids` table, keyed by
workspace, source (`client`, `vendor`, `org`, `payroll`), record and, for payroll,
tax year. Sessions and the service role have no table privileges. A row holds
either `legacy` plaintext or a `p1` envelope with a keyed lookup, never both.
Envelopes use the installation privacy key with authenticated data binding the
workspace, record (`<id>` or `<employee>:<year>`), purpose `tax_id.<source>` and
the sensitive classification. The lookup uses the same stable
`privacy-lookup-key-1`, scoped to the workspace, and a replacement lookup key is
refused.

**Writes.** Existing writers keep sending the full ID. A trigger moves it into
`protected_tax_ids` and stores the mask before the row is written, so plaintext
never sits in a readable column. The ERP server then encrypts the written rows
in the same request (clients, vendors, business profile, payroll declarations,
customer import; customer and vendor migration encrypt pending rows after an
import). Unlike the SSF slice, the plaintext does reach PostgreSQL briefly, and
its WAL. If the key store is unavailable the save still succeeds and the value
waits as server-only legacy until the next save or the owner migration. An edit
form shows the mask; resubmitting it keeps the stored ID, another mask is
refused, and clearing the field removes the protected value.

**Reveal on purpose.** `reveal_tax_ids(org, purpose, refs)` checks the caller and
records a `field_revealed` security event with the purpose and a count, never
the values. A failed audit returns nothing.

| Purpose | Sources | Who | Used by |
| --- | --- | --- | --- |
| `tax_invoice` | org, client | members with the finance module | invoice, tax invoice, POS and legacy adoption issuance; returns envelopes only |
| `tax_filing` | org, client, vendor | owner, admin, accountant | VAT export and recorded filing copy, accountant pack CSV/print, WHT CSV and PND.3/53 transfer text, 50 ทวิ vendor certificates, accounting sync, OCR crosscheck matching |
| `payroll_filing` | org, payroll | payroll module | PND.1 / PND.1 Kor working copy, RD and fund files, annual and issued certificates |

Issued records keep the full IDs they are legally required to carry. The
issuing SQL reads legacy values itself. For an encrypted value it needs the
server's proof: the server reveals, decrypts and sends the value with its keyed
lookup in the `x-obserp-tax-reveal` request header, or for the many-payee
vendor certificate command in its `p_tax_reveal` parameter. A session cannot read
stored lookups, so it cannot substitute a value; without the proof issuance fails
closed with no number or snapshot written. The server first issues without a
reveal and retries once only when the database asks for one. Filing exports fail
closed rather than emit a mask.

Screens that check presence (business profile checklist, POS ABB readiness,
month-end checklist, WHT counts) accept the mask of a 13-digit ID. Scheduled
report attachments and new payment-run lines carry masks.

**Legacy migration.** The schema migration moves existing plaintext into
`protected_tax_ids` and masks the readable columns, without touching any key, so
every reader is masked immediately and issuance and filing keep working. It also
masks payment-run line copies and customer-migration tracking snapshots that equal
the protected value. After a database and key backup, the owner or admin encrypts
the legacy values from the same signed-in console as above:

```js
const response = await fetch('/api/privacy', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ operation: 'migrate_tax_ids', limit: 100 }),
});
if (!response.ok) throw new Error('Migration unavailable; review server/key setup');
console.log(await response.json());
```

Repeat until `{ migrated: 0, conflicts: 0 }`. Each envelope is decrypted and
compared before a compare-and-swap commit; a conflict means the value changed
and is retried on the next request. Tax ID envelopes join the existing
`rotate` and `key_inventory` operations as source `tax_id`.

## Clinical records

#349 protects the legacy clinical plaintext: the emergency chart's display name
(a copy of the patient's identity) and summary, every SOAP note version with its
amendment reason, and note attachments (file name and bytes). The readable
columns of `health_records`, `clinic_visit_note_versions` and
`clinic_visit_note_attachments` now hold nothing, enforced by check constraints.
The values live in the server-only `protected_clinical_values` table, keyed by
workspace, source (`chart_name`, `chart_summary`, `note_version`, `attachment`),
record and note version. Sessions and the service role have no table privileges.

A row holds either `legacy` plaintext, or a `p2` envelope with authenticated data
binding the workspace, record (`<id>` or `<note>:<version>`), the chart as subject,
purpose `clinical.<source>` and the health classification. An attachment also
holds its bytes as a second envelope with purpose `clinical.attachment_file`. A
note version keeps a keyed digest (the stable lookup key, scoped to the note) so
"an amendment must change the note" still works against an encrypted version.

**Writes.** Existing writers keep sending plaintext. A trigger moves it into the
protected table before the row is written. In profiles with the Field
encryption control (Clinic and Hospital; Retail also lists it), the ERP server
encrypts each chart, note, amendment and attachment in the same request. An
attachment's file is read back from the file store, verified, sealed into the
database, and the plaintext file is then removed. If the key store is
unavailable the save still succeeds and the value waits as server-only legacy
until the owner migration. Other profiles keep written values as server-only
legacy until the owner runs the migration.

**Readers.** Chart reads, the emergency review queue (chart name only), visit
notes with their full amendment history, print and JSON export, and file
download receive either the legacy value or the envelope, which the server
decrypts after the existing clinical checks and access log. The database can
only search legacy text, so a visit-note search reads every page of the chart
(each one logged) and matches the decrypted text on the server. The search text
still never reaches the database. A wrong binding, a damaged envelope or a missing
key fails closed.

**Legacy migration.** The schema migration moved existing chart text, note
versions and attachment file names into the protected table without a key, and
marks every existing attachment file as still stored in plaintext. After a
database, file-store and key backup, the owner or admin encrypts them from the
same signed-in console as above:

```js
const response = await fetch('/api/privacy', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify({ operation: 'migrate_clinical', limit: 10 }),
});
if (!response.ok) throw new Error('Migration unavailable; review server/key setup');
console.log(await response.json());
```

Repeat until `migrated`, `conflicts` and `releasedFiles` are all zero. Text
values go first and attachments last. `unavailable` counts attachments whose
stored file is missing or no longer matches its size and type; they stay legacy
and need the original file restored. `releasedFiles` counts plaintext files
removed after their envelope was stored. Each envelope is decrypted and compared
before a compare-and-swap commit. Clinical envelopes join the `rotate` and
`key_inventory` operations as sources `clinical` and `clinical_document`; rotation
now accepts document envelopes up to the 10 MB document limit.

**Retention and erasure.** The `clinical_records` retention category (off by
default) erases a chart's protected values once its latest clinical write is
older than the period; a retention hold on the chart (`retention_hold` with
category `clinical_records` and the chart ID) prevents it. Chart, note and
version rows, authors, dates and the access log stay, and readers show the
values as erased. Erasing a customer also erases the registry patients linked to
that customer through **Link chart and scheduling client**, with their charts;
`erase_person` with kind `patient` erases one registry patient. Registry erasure
removes the patient's encrypted profile and health payloads, imported FHIR
resources and source links, withdraws clinic care consent and keeps the row and
hospital number. It needs the clinic module's delete action (Clinic staff or
Practitioner) under the action matrix, and a held chart refuses the erasure.
Course packages stay as accounting records. Plaintext files of erased
attachments are removed by the retention file cleanup.

## Remaining scope

Issued accounting records keep their full IDs: invoice, credit-note and
replacement snapshots, recorded VAT filing copies, issued payroll and vendor
withholding certificates, and payment-run lines issued before this change whose
copy differed from the vendor. Import staging (`customer_migration_batches`,
`migration_batches`), OCR document fields, the POS PromptPay recipient setting,
DSR personal-data exports (masked) and free text are not field-encrypted. The Go
port's ERP readers, which are not the production runtime, see masks and have no
reveal path. Issued SSF and tax ID envelopes depend on the same retained keys.
Break-glass grant reasons and review notes, workspace note templates, clinic
appointments and other free-text names and contact details are not encrypted or masked.
The bank-account table currently stores labels and matching settings, not a typed
bank-account-number field. Future typed bank and health fields need their own
source-bound encryption and caller review. OS administrators or a compromised
server process can still access installation keys. This is field protection,
not transparent full-disk encryption.
