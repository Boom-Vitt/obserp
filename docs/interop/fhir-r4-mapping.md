# FHIR R4 mapping for the clinic module

The patient-scoped HTTP adapter exposes all nine resources below. Native mappings live in `lib/fhir/native.ts`, pure typed mappers in `lib/fhir/r4-mapper.ts`, and import/export in `lib/fhir/service.ts`.

## Conventions

- Ids: Patient uses the registry UUID. Other native resources use `native-<UUID>` to reserve their identity; partner resources keep their supplied IDs. Ids must match `[A-Za-z0-9\-.]{1,64}`. Anything else throws, so references cannot be broken.
- Identifier systems are placeholders: `urn:obserp:clinic:hn`, `urn:obserp:clinic:branch`, `urn:obserp:clinic:license`. A deployment replaces them with its own URIs.
- Compatibility: documents written before the rename use `urn:oserp:clinic:*`. The schemas accept those systems on parse and rewrite them to the `urn:obserp:clinic:*` form. Output never uses the old systems.
- Dates: `YYYY-MM-DD` for birth and onset dates; ISO 8601 with offset (`+07:00`) for instants.
- `meta.lastUpdated` follows source timestamps when available. Native Patient uses creation time or its latest imported update. No timestamp or clinical status is invented when the source has none.
- Every HTTP output and incoming Bundle is validated against the vendored official R4 4.0.1 JSON Schema using AJV. Pure typed mappers also retain their narrower zod contracts. No network schema fetch occurs at runtime.
- Export returns a `searchset` Bundle with absolute patient-scoped `fullUrl`, self/next links and a total. Standalone `toBundle` collections omit search-only `total` and `fullUrl`.

## Native storage mappings

The tables below distinguish actual native storage from the typed mapper contracts further down. A registry patient, emergency chart and CRM client are separate identities. An authorized practitioner must link them explicitly; there is no join by HN, name or birth date.

| Actual source | FHIR field | Transformation / gap |
| --- | --- | --- |
| `clinic_patients.id`, `hn` | Patient `id`, `identifier` | Stable UUID and immutable HN |
| decrypted `profile_ciphertext.givenName/familyName` | Patient `name[0].given/family` | Official name |
| decrypted `profile_ciphertext.sex/birthDate` | Patient `gender/birthDate` | Registry validation retained |
| `clinic_patients.created_at`, latest Patient sidecar `updated_at` | Patient `meta.lastUpdated` | Most recent known change |
| decrypted `health_ciphertext.allergies` | AllergyIntolerance `code.text`, `patient` | Entire nonempty free-text allergy field as one resource; no inferred severity, substance coding, reaction or verification |
| `user_roles` practitioner membership + `profiles.full_name` | Practitioner `id`, `name[0].text` | Only current workspace practitioners; absent name omitted; no invented license |
| `organizations.id/name` | Organization `id/name` | Workspace organization, not an invented branch |
| explicitly linked `clinic_visit_notes.id/visit_date/created_at` | Encounter `id/period.start/meta.lastUpdated` | A note is evidence of a visit date only; status and class are explicitly unknown |
| first `clinic_visit_note_versions.author_id` | Encounter `participant.individual` | Only if author remains a workspace practitioner; no SOAP section copied |
| explicit registry patient and organization | Encounter `subject/serviceProvider` | Validated source link and current chart access required |
| linked `clinic_appointments.id/status/starts_at/ends_at/updated_at` | Appointment `id/status/start/end/meta.lastUpdated` | `booked` and `cancelled` stay unchanged; `completed` maps to `fulfilled`, `no_show` to `noshow`; recorded times are preserved |
| `clinic_appointments.practitioner_id`, linked registry patient | Appointment `participant.actor` | Practitioner and Patient references |
| `clinic_fhir_resources.resource_type/resource_id/ciphertext` | Any of the nine full R4 resources | Decrypt with organization, patient, resource type and ID bindings; upsert partner resources without stripping fields |
| imported Patient `name/gender/birthDate` | encrypted registry profile | Requires full registry demographics and the existing HN; never creates a patient or consent |
| imported clinical `effectiveDateTime/recordedDate/onsetDateTime/start/period.start/effectivePeriod.start`, then `meta.lastUpdated` | Search date | First available field in that order; undated resources excluded from date filters |

Observation, Condition and MedicationStatement have no structured columns in SOAP notes. Their source is the encrypted structured interoperability table, populated through validated import. Free text is never converted into coded findings or prescriptions. Native resources take precedence at their reserved identities; native Patient demographics, HN and updated timestamp take precedence over a preserved partner Patient representation. Imported Patient activity and additional fields remain preserved.

## Pure typed mapper field tables

These reusable contracts predate the HTTP adapter and remain available for callers that already have structured clinic rows. They do not imply that every optional field exists in native storage.

### Patient

| FHIR path | Source field | Notes |
|---|---|---|
| `id` | `id` | |
| `identifier[0]` | `hn` | system `urn:obserp:clinic:hn` |
| `name[0]` | `familyName`, `givenName` | `use: official`, one entry |
| `gender` | `sex` | `male` / `female` / `other` / `unknown` |
| `birthDate` | `birthDate` | |
| `telecom[0]` | `phone` | system `phone`; optional |
| `active` | `active` | |
| `meta.lastUpdated` | `updatedAt` | |

### Practitioner

| FHIR path | Source field | Notes |
|---|---|---|
| `id` | `id` | |
| `identifier[0]` | `licenseNo` | system `urn:obserp:clinic:license`; optional |
| `name[0]` | `familyName`, `givenName` | |
| `active` | `active` | |

### Organization (clinic branch)

| FHIR path | Source field | Notes |
|---|---|---|
| `id` | `id` | |
| `identifier[0]` | `code` | system `urn:obserp:clinic:branch` |
| `name` | `name` | |
| `active` | `active` | |

### Encounter (visit)

| FHIR path | Source field | Notes |
|---|---|---|
| `status` | `status` | `planned` / `arrived` / `in-progress` / `finished` / `cancelled` |
| `class` | `visitClass` | v3-ActCode `AMB` / `IMP` / `EMER` |
| `subject` | `patientId` | `Patient/<id>` |
| `participant[0].individual` | `practitionerId` | `Practitioner/<id>` |
| `serviceProvider` | `siteId` | `Organization/<id>` |
| `period.start` / `period.end` | `startAt` / `endAt` | |
| `reasonCode[0].text` | `reason` | optional |

### Observation (vitals, one per reading)

| FHIR path | Source field | Notes |
|---|---|---|
| `status` | (fixed) | `final` |
| `category` | (fixed) | `vital-signs` |
| `code` | `kind` | LOINC, see table below |
| `subject` | `patientId` | |
| `encounter` | `visitId` | |
| `performer[0]` | `practitionerId` | optional |
| `effectiveDateTime` | `recordedAt` | |
| `valueQuantity` | `value` + `kind` | UCUM unit = code |

| `kind` | LOINC | Display | UCUM |
|---|---|---|---|
| `weight` | 29463-7 | Body weight | kg |
| `height` | 8302-2 | Body height | cm |
| `temperature` | 8310-5 | Body temperature | Cel |
| `heartRate` | 8867-4 | Heart rate | /min |
| `systolic` | 8480-6 | Systolic blood pressure | mm[Hg] |
| `diastolic` | 8462-4 | Diastolic blood pressure | mm[Hg] |

### Condition (diagnosis)

| FHIR path | Source field | Notes |
|---|---|---|
| `clinicalStatus` | `status` | `active` / `inactive` / `resolved` |
| `verificationStatus` | (fixed) | `confirmed` |
| `code` | `icd10`, `display` | system `http://hl7.org/fhir/sid/icd-10` |
| `subject` | `patientId` | |
| `encounter` | `visitId` | optional |
| `onsetDateTime` | `onsetDate` | optional |
| `recordedDate` | `recordedAt` | |

### AllergyIntolerance

| FHIR path | Source field | Notes |
|---|---|---|
| `clinicalStatus` | `status` | `active` / `inactive` / `resolved` |
| `verificationStatus` | (fixed) | `confirmed` |
| `criticality` | `criticality` | `low` / `high` / `unable-to-assess` |
| `code.text` | `substance` | no coded substance yet |
| `patient` | `patientId` | |
| `reaction[0].manifestation[0].text` | `reaction` | optional |
| `recordedDate` | `recordedAt` | |

### MedicationStatement

| FHIR path | Source field | Notes |
|---|---|---|
| `status` | `status` | `active` / `completed` / `stopped` / `on-hold` |
| `medicationCodeableConcept.text` | `name` | no coded drug yet |
| `subject` | `patientId` | |
| `context` | `visitId` | optional |
| `effectivePeriod` | `startDate` / `endDate` | optional |
| `dosage[0].text` | `dosage` | optional |

### Appointment

| FHIR path | Source field | Notes |
|---|---|---|
| `status` | `status` | `booked` / `arrived` / `fulfilled` / `cancelled` / `noshow` |
| `start` / `end` | `startAt` / `endAt` | |
| `participant[0].actor` | `patientId` | `Patient/<id>`, status `accepted` |
| `participant[1].actor` | `practitionerId` | `Practitioner/<id>`, status `accepted` |

## HTTP contract and setup

All routes use the signed-in workspace session, verified MFA, module access, rate limiting, and mutation-origin checks. HTTP writes use the installation's trusted Origin. No service-role or anonymous bypass is supported.

1. Configure the existing clinic/hospital profile and reviewed `clinic_care` retention policy. Register the patient with explicit consent through the registry.
2. An owner/admin calls `POST /api/fhir/permissions` with `{ "userId": "<member UUID>", "export": true, "import": true }`. Both permissions default to false. A grant alone never replaces the practitioner role or live registry consent/retention checks.
3. If native visit/appointment data is needed, an importing practitioner calls `POST /api/fhir/<patient UUID>/links` with `{ "recordId": "<chart UUID>", "clientId": "<CRM client UUID>" }`. Either field can be supplied independently or set to null to unlink. Chart care-team/emergency access and appointment module access are checked on linking and every later export.
4. `GET /api/fhir/<patient UUID>` returns a Bundle. Append `/<ResourceType>` for type search or `/<ResourceType>/<id>` for a single resource. Optional `from` and `to` are inclusive ISO calendar dates; `cursor` is the returned pagination offset. Patient context is mandatory, so there is no all-patient export. Each page contains up to 50 resources. Counts above 500 per storage/source category fail explicitly instead of silently truncating.
5. `POST /api/fhir/<patient UUID>` accepts an R4 collection Bundle with 1 to 100 resources, each with an explicit supported type and ID. Send `Idempotency-Key` with 8 to 128 ASCII letters, digits, dots, underscores or hyphens. Success is an OperationOutcome with count/replay metadata. An identical retry returns the stored count without rewriting; a different payload for the same actor/patient/key returns 409. Object-key ordering does not affect the payload digest.

Imports are one atomic database transaction. Resources are upserted by workspace, patient, type and ID. Patient import requires the registry UUID, existing HN in `urn:obserp:clinic:hn`, a primary name, birth date and gender; only demographics update in the registry. Partner fields remain encrypted in the sidecar. A Bundle cannot create patients, grant consent, change HNs, overwrite native resource IDs, or modify native appointment scheduling or append-only notes. Consent withdrawal, expiry, role/grant revocation and profile changes apply to retries too.

Only local `Type/id` references to the nine supported types are accepted; Patient references must match the path patient. Each clinical resource must explicitly reference that patient. Remote, contained, identifier-only patient references, transaction/batch Bundles and unsupported resource types are rejected. Other resource references may identify resources imported earlier in this patient context; this adapter does not fetch remote systems or promise referential resolution. Import body limit is 1 MB, with 32 KB plaintext per resource.

Every successful FHIR command, including reads, import context, replays, links and grant changes, writes an audit event before returning. FHIR health access also writes a mandatory security access event even if optional workspace access logging is off. An audit failure rolls back writes and prevents reads. Events contain opaque IDs, counts and grant flags, never patient values, resource JSON or ciphertext. Keys and payloads are stored as SHA-256 digests. The FHIR tables have forced RLS and no direct grants to authenticated or service roles. Responses are uncached and storage errors return generic OperationOutcome diagnostics.

## Validation and known gaps

- The unchanged official [R4 4.0.1 JSON Schema](https://hl7.org/fhir/R4/json.html#schema) checks resource shape, nested fields and unknown properties. Provenance and checksum are in `lib/fhir/schema/README.md`. HL7 explains that JSON Schema does not encode every FHIRPath invariant, terminology binding or deployment profile. The adapter additionally requires explicit IDs, Bundle type, mandatory status values, Appointment participant statuses and a MedicationStatement medication choice. Extension-only representations of required statuses are outside this subset. This is not a full clinical validator.
- FHIR runs on the bundled ERP server. The separate Go cutover adapter returns an uncached 503 for these routes because it has no installation-key capability. This is a bounded patient-scoped exchange API, not a general FHIR server, SMART authorization service, terminology service, history API or bulk-export implementation. Paging is deterministic over current data, not a frozen snapshot across edits.
- An explicit source link records an operator's association. Automated identity matching, merging charts and importing native notes/scheduling are outside this contract.
- Bilingual aliases, national IDs, clinical codes absent from native storage, Location resources, observation panels and separate allergy histories are not inferred. The pure typed mappers support explicit ICD-10 and six LOINC/UCUM vitals when supplied by a caller.
- Imported diagnoses, medications and observations remain structured external records. They do not amend signed clinical notes or make medication orders. Native allergy text exports without an invented confirmation state.
- No real external hospital endpoint or production patient data was used. Automated tests use synthetic data and the published schema.

## Validation commands

`pnpm vitest run lib/fhir lib/clinic` exercises mappings, official-schema checks and HTTP encryption/error boundaries. `db/tests/clinic_fhir.sql` tests actual database permissions, tenant scoping, consent, retention, idempotency, atomic rollback, source links and audit failure against an isolated database and in the ERP CI gate.

## Not claimed

This mapping supports interoperability engineering only. It does not establish PDPA, ISO or HIPAA compliance.
