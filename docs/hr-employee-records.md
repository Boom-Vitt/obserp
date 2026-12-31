# Employee records and private documents

Owners and admins with the HR module can open **HR → Employee records and contracts**. Add an employee code, name and start date without a Social Security number. Personnel and Social Security enrollment share the same employee ID. In the Social Security register, select the existing employee when enrolling them; creating another employee would duplicate the person. Personnel edits preserve enrollment fields. Unenrolled employees are excluded from Social Security reports and cannot receive Social Security wages. Existing employment and wage-date constraints still apply.

Add position, department, probation end and contract end on the personnel page. Employee lists use 25 records per page. Document lists use 10 versions per employee per page. Upcoming dates have their own 25-row pages and cover the whole register independently of employee pagination.

## Reminders and installation scheduling

HR administrators choose a lead time from 0 through 365 calendar days and enable scheduled in-app reminders. Both the page and job use the Bangkok business date, including the due day. Terminated employees are excluded after their termination date. Scheduling is off until an administrator enables it.

Configure the installation's scheduler to call `POST /api/cron/hr-employees` with its existing `X-Cron-Secret` authentication at least daily. The server uses `CRON_SECRET`; it never accepts a caller-supplied date or workspace. This endpoint is part of the bundled Next.js ERP. No scheduler, external account or message provider is installed by this feature.

The service-only database job scans up to 100 enabled workspaces and 1,000 undelivered recipient/deadline pairs per workspace per call. Repeat calls advance through larger batches; checked workspaces move behind older ones. Each recipient receives a deadline once per employee, deadline type and due date, including retry and concurrent job calls. A changed due date is a new deadline. Dates already past are not sent. Recipients must currently be owners or admins with both HR and notification permissions. In-app preferences are respected.

Notifications contain a fixed generic message and a link to the HR page, without employee names, IDs, dates or documents. Revoked HR access also hides existing HR notifications. This feature delivers in-app; it does not send email or mobile push.

The same job erases up to 100 expired, unheld document payloads per call even if reminders are disabled. Call it repeatedly to drain an erasure backlog. Expired unheld content is unavailable immediately, before the job runs.

## Access and personal data

- Pages, server actions, downloads, DSR actions and the database command enforce workspace and HR administrator access. Accountants retain existing Social Security reporting access but cannot read this personnel view, unenrolled profiles or private documents. Direct document and contract table access is revoked, with forced RLS and deny policies. The generic attachment flow and assistant tools do not expose these documents.
- The personnel view selects names, codes and employment dates, never insured numbers. Document lists use generic labels, IDs and lifecycle dates. Filenames remain encrypted until download or verified export.
- Document content uses AES-256-GCM through the existing installation privacy key mechanism. The `p2` envelope authenticates the workspace, document, employee, purpose and classification. Filename, type and size use a separately bound encrypted `p1` envelope. PDF, JPEG, PNG, WebP, UTF-8 text and CSV are supported up to 10 MiB. Actual content is checked before encryption and after decryption.
- Encrypted documents live in the database without a public bucket or external processor. The server requires private installation key storage through `OBSERP_DATA`. New writes use `OBSERP_PRIVACY_KEY_VERSION`, default `1`. Retain previous key versions and back up keys securely and separately. A database dump cannot recover plaintext without the keys.
- Personnel reads, document reads and lifecycle changes write reference-based audit events before returning data or committing changes. Personnel views and document/rights exports also call the shared personal-data access logger under its configured scope, before returning data. Audit failure rolls back the operation. Lifecycle review references must be process identifiers, without personal details. Downloads use private, no-store headers and attachment disposition.
- Contract and identity fields remain personal data, with protection marked `unverified` in the classification registry. Document contents and filenames are application encrypted. These controls do not complete all product work in #257/#258 or establish compliance.

Collect only necessary employment documents. Operators still need a lawful basis, notice, reviewed retention policy, rights-request process, host security and protected backups. Encryption does not erase exported copies or protect against a compromised authorized server.

## Versions, retention and erasure

Each upload needs a future erasure date under the operator's reviewed policy. Dates entered on this page mean midnight at the start of that date in Bangkok. No legal retention duration is invented by the software. Documents migrated from the first slice have no automatic erasure date until HR reviews them.

To add a version, supply the previous document ID for the same employee. The new version gets a new ID and encryption binding. A version can have only one successor; competing successors fail instead of branching silently. Every version has its own retention date and hold.

HR can revise an erasure date or apply/release a legal hold with a review reference. A hold blocks manual, scheduled and rights-request erasure. Expired held documents remain readable to authorized HR. Releasing an expired hold makes content unavailable immediately.

Manual erasure requires explicit confirmation and a review reference. Erasure clears both encrypted content and encrypted filename metadata permanently from the live database. A minimal tombstone retains IDs, lineage and lifecycle timestamps for audit. Removing one version does not remove another. Backups and previously exported files require the operator's separate retention process.

## Verified employee rights requests

Use **Settings → Data subject requests** and enter the **Employee record ID** displayed on the HR page. An employee need not have a workspace account. Intake checks that the employee belongs to the workspace and the operator has HR access. Do not enter an employee ID into the workspace member ID field.

The existing inbox records identity verification, request type, response target, action history, outcome and refusal/partial-fulfilment reasons. It requires verified identity before searching, exporting or erasing. HR access is checked again when each personnel action runs. Employee-only requests do not use name matching to export or erase records in other modules. Supply other verified identifiers only when those modules are also in scope.

Access and portability bundles include the selected personnel profile and decrypted copies of available documents as base64 with original filename and content type. Each copy goes through the audited HR document reader. Exports fail explicitly above 20 documents or 20 MiB rather than returning a truncated bundle; larger requests can use the paginated HR document downloads and record the response in the same inbox.

Confirmed erasure requests erase all unheld document versions. Held documents stay and are counted in the result. Contract details are erased when no document is held. The shared employment identity and payroll/Social Security evidence remain for a separate retention review, with an explicit reason in the request report. Repeating an erasure returns the recorded result. Rectification uses the audited profile/contract editor, then the operator records the response and closes the existing request.

The separate Go operation port keeps its existing fail-closed HR behavior. It has no installation-key or employee-maintenance adapter and returns a private `503` without accessing the store. The bundled Next.js ERP serves these operations.

## Verification

`lib/hr/employees.test.ts`, `employee-service.test.ts`, `employee-route.test.ts`, `employee-cron.test.ts`, `employee-dsr.test.ts`, the Social Security tests and `lib/privacy/encryption.test.ts` cover validation, authorization, private downloads, scheduled route authentication, export boundaries and authenticated encryption with synthetic data.

`db/tests/hr_employee_records.sql` and `hr_employee_lifecycle.sql` run in CI against a disposable database. They exercise real role grants, tenant/module/MFA denial, enrollment, pagination, versions, holds, retention erasure, generic reminder delivery and retries, and verified rights-request operations. No real installation or employee data is used.
