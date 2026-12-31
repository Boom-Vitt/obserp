# Clinic visit notes

The SOAP pages extend the restricted emergency chart. Every note keeps its original text and all amendments. Notes and attachment records cannot be deleted or overwritten. Examples and automated tests use synthetic records only.

## Access

Read, create, amend, attach, preview, print and export require the practitioner role, the Emergency records module, and either chart care-team membership or an active emergency grant. The database applies these rules on every request. A removed role, expired grant or different workspace does not retain access. Clinic staff have no SOAP access.

Owners and admins can manage workspace templates and review chart-access references. Those operations grant no additional permission to read clinical text. The owner decision for other clinical roles is tracked in issue 662.

## Web and mobile

Open **Emergency records → Visit notes (SOAP)**. Pick a chart, select a built-in or active workspace template, and enter the visit text. An amendment requires a reason and creates a new version. The history shows every version, author and time.

Owners and admins use **Manage templates** to create, edit or retire bilingual templates. A permanent `workspace_` key identifies each custom template. Template changes affect future notes only. Clearing **Available for new notes** retires a template without removing existing notes.

The iOS companion's **Visit notes** entry opens these same responsive pages in its signed-in ERP WebView on the selected private ERP origin. Account sign-in and MFA still apply. Pairing alone does not authorize records. This change adds no native health-record cache or external transport.

Saving a note, amendment or attachment refreshes the first page and clears the current search. Search matches literal text across all amendment versions, reasons, visit dates, encounter references and attachment filenames. Note text and file names are encrypted at rest ([sensitive fields](./sensitive-fields.md#clinical-records)), so the server reads every page of the chart, each one logged, and matches the decrypted text. Results contain 100 notes per page, with **Previous** and **Next** controls. Search terms travel in a POST body, are never sent to the database and are omitted from application audit events. Text erased under retention or erasure is shown as erased.

## Link a scheduled appointment

Registry patients, restricted charts and scheduling clients have separate identities. No association is inferred from a name or hospital number.

1. Copy the chart reference from its Visit notes page.
2. Open the intended scheduling client's detail page and copy its reference from the page address.
3. Open the intended patient in **Patient registry**, then expand **Link chart and scheduling client**.
4. Enter both references and save. The practitioner needs the existing FHIR import permission, chart access, appointment-module access, consent and a reviewed registry retention policy.
5. Reopen Visit notes. The appointment selector offers that explicitly linked client's booked or completed appointments dated today or earlier. Selecting one sets the visit date in Bangkok time. A standalone note remains available without an appointment.

Creation checks the appointment's workspace, linked patient/client, status and visit date on the server. A linked note preserves a patient reference even if the registry mapping is erased. Later source-link changes cannot reassign its identity. A referenced appointment cannot move to another client or visit day, while same-day time corrections remain possible.

## Attachments, printing and access review

PDF, JPEG, PNG and WebP files up to 10 MB are supported. The server checks file contents. Object-storage registration requires a matching private object, owner, size and MIME type. Native files are published and read back before the server attests their identity; authenticated clients cannot issue that attestation. Registration consumes the matching short-lived proof after the clinical access check. Uncertain database replies retain bytes rather than risk deleting a registered file.

**Preview** loads the file only when requested. Preview and download use the same authorized, audited route, with private no-store, sandbox and content-type headers. PDF.js renders PDF pages as canvas images with annotations disabled. It uses the bundled worker, without external document resources or OCR. Changing PDF pages fetches and authorizes the file again, and closing the preview cancels its work. Native PDF plugins are not embedded because document sandboxing blocks them. There are no public storage URLs.

**Print / PDF** reads every page and renders an escaped, self-contained HTML document for the browser's Print command. **Export JSON** includes every note version and attachment metadata. Download attachment contents separately. Both operations recheck and log access on each page and return no partial output if access is lost. Pagination reads current data rather than a frozen transaction snapshot. An insertion that shifts pages causes export to fail with a retry response when a duplicate appears. The export limit is 100,100 notes; reaching the next page beyond that limit fails explicitly.

The owner/admin **Chart access log** lists actor and chart references, timestamps, access kind and purpose. Existing rows cover chart, SOAP and attachment reads without distinguishing those types. Clinical text is excluded. The log uses the existing workspace-scoped database read policy and pages 100 rows at a time.

## Session API

All routes use the signed-in user's session, current workspace membership, MFA and module gates. POST requests also require the trusted selected Origin. Pairing credentials and API-client bearer credentials do not substitute for this clinical session. Responses are uncached. The database remains authoritative for clinical standing.

| Request | Result |
| --- | --- |
| `GET /api/records/notes` | Accessible chart references |
| `POST /api/records/notes` with `operation: "read"`, `recordId`, optional `offset` and `query` | One authorized, logged result page with `nextOffset`, or null `nextOffset` on the last page |
| `POST /api/records/notes` with the create or amend command below | A note ID or new version number |
| `POST /api/records/notes/attachments` as multipart fields `noteId` and `file` | Registered attachment ID |
| `GET /records/notes/attachments/<attachment-id>` | Authorized download |
| The download URL with `?preview=1` | Authorized inline preview |
| `GET /records/notes/<chart-id>/export` | Full-history JSON download |
| The export URL with `?format=print` | Printable HTML |

Create command:

```json
{
  "operation": "create",
  "recordId": "c3310000-0000-4000-8000-000000000030",
  "visitDate": "2026-11-12",
  "template": "general",
  "appointmentId": null,
  "encounterRef": "SYNTHETIC-331",
  "subjective": "Synthetic history",
  "objective": "Synthetic findings",
  "assessment": "Synthetic assessment",
  "plan": "Synthetic plan"
}
```

Amend uses `operation: "amend"`, `noteId`, `reason` and the four SOAP fields. At least one section needs text; each section is limited to 4,000 characters. No delete command exists. Search input is limited to 200 characters. JSON bodies are bounded to 75,000 bytes, and multipart bodies to 10 MB plus 64 KB of form overhead before parsing.

## Checks

`lib/records/visit-notes.test.ts`, `visit-note-api.test.ts` and `visit-note-access.test.ts` cover command, file, API, export, preview and log boundaries with fake data. `db/tests/clinic_visit_notes.sql`, `clinic_note_completion.sql` and `break_glass.sql` run in the isolated ERP CI job. `mobile/test/widget_test.dart` checks that the mobile entry opens the selected ERP origin without passing pairing material in its URL.

Physical-phone file selection and operating-system printing are outside automated-test claims. No real patient records, external hospital endpoint or live installation are required by these tests.
