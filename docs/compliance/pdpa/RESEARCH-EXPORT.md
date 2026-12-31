# Research and analytics export

> **Not legal advice.** A qualified Thai lawyer must confirm the basis for each release. obserp holds no PDPA certification (none exists). A pseudonymised file is still personal data. This feature does not decide that a dataset is anonymous.

> **Status (evidence review 2026-12-02): not available in the current build.** The database objects remain: `research_field_registry`, `research_export_grants`, `research_exports`, `research_export_command` and `purge_research_exports` ([research export migration](../../../db/migrations/20261114190000_research_export.sql), [pgTAP test](../../../db/tests/research_export.sql)). The TypeScript implementation that transformed the rows, held the pseudonym key, encrypted the file and served the screen was retired with the Next.js cutover ([NEXTJS-RETIREMENT-GATE.md](../../architecture/NEXTJS-RETIREMENT-GATE.md)) and has not been ported to the Go kernel; this is a gap. The shipped product cannot produce a research export today. The rest of this page describes the retired design, so that a port can be checked against it.

In that design, operators build a population file for research or statistics without copying direct identifiers into a spreadsheet. The export covers CRM **clients** and **contacts** for a date range. It is not a clinical record and it does not read the privacy vault.

## Who may export

The owner may export. The owner may also approve other built-in roles for that workspace. Every other role is denied, and the denial is written to `audit_log` with entity `research_export`. Preparation, confirmation, download, role approval, revocation, expiry, and the ROPA listing are logged too. The log records counts and purpose codes, not row contents and not the pseudonym key.

The retired screen was **Settings → Research export** (`/settings/research-export`), in Thai or English; the embedded UI has no such route ([routes](../../../ui/src/router.tsx)). The file and the screen both said the output is still personal data.

## What the file contains

The field list is `research_field_registry`, seeded by the [research export migration](../../../db/migrations/20261114190000_research_export.sql). The TypeScript transform that applied the same profile was retired with the Next.js cutover and has not been ported to the Go kernel; this is a gap. The treatments it applied were:

- **Drop** direct identifiers: name, national ID, tax ID, hospital number, phone, e-mail, address, and photo. A portal token is dropped and is not read.
- **Pseudonymise** record keys with HMAC-SHA256. The key is derived from a private 32-byte file, `research-master-key-<version>`, in the directory `OBSERP_DATA`. The file is not exported, not stored in the database, and not sent to the browser. The same input and key produce the same pseudonym. A different key produces a different pseudonym. The pseudonym is not reversible. Set `OBSERP_RESEARCH_KEY_VERSION` to a new positive integer and restart to rotate; keep the old file while an unexpired export must still be decrypted. Turning pseudonyms off drops the record keys instead.
- **Generalise** a birth date to a year or an age band, a Thai postcode to a province when the area prefix is known, and a timestamp to a month. Unknown postcode prefixes are omitted.
- **Exclude** free-text fields.
- **Suppress** groups smaller than the chosen threshold. A group of exactly that size is kept. The default of 5 is an example, not a legal rule.

Fields that are not in the registry are omitted. The risk report shows the treatments, the smallest group before and after suppression, the rows removed, and the warnings. The operator must acknowledge that the file is still personal data before it can be downloaded.

## Storage and expiry

The file is encrypted with AES-256-GCM under a key derived separately from the pseudonym key. The database stores the envelope and the report metadata. An unconfirmed preview expires after one hour and is then deleted. A confirmed file expires after the chosen 1–30 days (7 by default). Expiry clears the ciphertext and keeps the activity record.

The production path was the bundled TypeScript server, which is retired. The Go kernel has no research key, no research export route and no screen for it.

`POST /api/cron/research-export` was the retired server's scheduled route; it called `purge_research_exports`. The Go kernel registers no `/api/cron/` route ([kernel routes](../../../obserp/cmd/obserpd/main.go)), although the bundle scheduler still lists the path ([cron.go](../../../obserp/internal/bundle/cron.go)), so expiry is not scheduled today.

## Records of processing

`research_export_command(org, 'ropa')` returns confirmed and expired exports for an owner, an admin, or an approved role. The TypeScript ROPA generator that added those entries to processor metadata (#259) was retired with the Next.js cutover and has not been ported to the Go kernel; this is a gap ([ROPA-TEMPLATE.md](./ROPA-TEMPLATE.md)). When the workspace has no confirmed export, the list is empty.

## What this does not do

It does not export hospital, clinic, or vault records. It does not make a dataset anonymous. It does not replace counsel, an ethics review, or the re-identification check before a release. Small groups and generalised dates can still be identifying in a small population. The operator assesses that before confirming.

Fake data only in tests and examples.
