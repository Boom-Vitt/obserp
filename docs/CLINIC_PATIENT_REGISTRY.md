# Patient registry

The first registry slice for #328 lives at `/clinic`. It stores patients separately
from CRM clients. The existing business profile must be `clinic` or `hospital`.
Other profiles hide navigation and deny both page and database commands.

| Assigned workspace role | HN list, registration, demographics | Allergy field |
| --- | --- | --- |
| Clinic staff | Allowed | Masked; cannot write |
| Practitioner | Allowed | Can record at registration and read |
| Owner, admin, accountant, sales, telesale, warehouse, HR, member alone | Denied | Denied |

Multiple roles combine: an owner also assigned practitioner may access records.
The authenticated database command checks membership, session assurance, current
clinical role and business profile independently of browser navigation. Anonymous
and service-role callers have neither command nor table grants. Patient data is
excluded from the general search, assistant and CRM readers.

## Setup and use

1. Select a clinic or hospital business profile in workspace settings.
2. Assign clinic staff or practitioner roles using the existing role manager.
3. Through the existing owner/admin `POST /api/privacy` endpoint, approve a
   `retention` command with purpose `clinic_care`, a reviewed `days` value,
   `healthReviewed: true` and the operator's actual `reviewRef`. The software
   does not select or approve a retention period for the operator.
4. Open `/clinic`. Record the patient's explicit consent and the privacy notice
   reference when registering. This consent is scoped to `clinic_care`.
5. Open an HN to view demographics. Practitioners can also view the allergy field.
   Close the record to remove those details from the visible page.

Registration assigns a unique, sequential HN within the workspace. Lists show
only HNs and opaque IDs, at most 50 per page. Names, birth date, sex and allergies
are encrypted with the shared AES-256-GCM installation-key mechanism. Workspace,
patient and field bindings prevent envelope swaps. Backups require both database
and private installation keys; see [the privacy data layer](PRIVACY_DATA_LAYER.md).

Every successful list or detail command writes an audit event in the same
transaction before returning. Audit failure prevents results or registration.
Events carry opaque identifiers/counts and a health-access flag, never patient
values or ciphertext. Client error responses are generic and uncached.

Existing purpose consent withdrawal through `/api/privacy` immediately blocks
both list and detail access. The stored expiry and any shorter current reviewed
retention policy apply to reads. Switching away from a clinical business profile
blocks access without silently deleting or decrypting patient records.

## First-slice limits

This slice has no demographic editing, allergy updates after registration,
care-team assignment, patient search or deletion command. The separate
[FHIR adapter](interop/fhir-r4-mapping.md) adds explicit source links,
permission-gated import/export and demographic upserts without replacing
registry consent or retention checks. A data subject request can
link an HN and include that record in its bundle through the existing read
command; see [DSR procedures](compliance/pdpa/DSR-PROCEDURES.md). Expiry blocks reads. An
owner or admin who also holds the clinic module's delete action can erase a
patient through `erase_person` (kind `patient`, or the linked customer): the
encrypted payloads, FHIR resources and source links go and clinic care consent
is withdrawn, while the row keeps its HN so numbers are never reused; see
[sensitive fields](sensitive-fields.md#clinical-records). The DSR erasure report
still lists linked patients as kept for clinical and legal review. Consent and retention administration reuse the
existing API rather than adding a second policy interface. Only synthetic data
is used in tests; production fixture data is not added.

Validation: `pnpm test` covers API validation, encryption bindings and the role
catalog. `node --test db/tests/clinic-concurrency.test.mjs` verifies HN
allocation and role-change races against an isolated stack;
`db/tests/clinic_patients.sql` exercises actual database access,
masking, consent, retention, HNs and audit failures, and runs in the ERP CI gate.
These controls do not establish legal or standards certification.
