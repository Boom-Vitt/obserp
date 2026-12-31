# Hospital demo knowledge base (synthetic)

A mock knowledge base for **โรงพยาบาลสาธิต กรุ๊ป**, a fictional hospital group, to demo and test ถาม AI
(RAG with citations, the article graph, and row security by audience).

Everything here is invented and marked as demo data: the group, its 4 sites, 49 staff, every phone
extension, e-mail address (`@demo-hospital.example`) and policy figure. No article contains patient data,
not even fake patient records. Nothing was scraped; no real hospital's name, staff or logo is used.
Each article body ends with its document code and a line saying it is synthetic demo data.

## What is in the pack

| File | Contents |
|---|---|
| `org.json` | 4 sites (`00000` group office, `00001` สาขา 1, `00002` สาขา 2, `00003` สาขา 3) with their services, 20 departments (OPD, IPD, ER, ICU, OR, Lab, Radiology, Pharmacy, Nursing, Quality, HR, Finance, IT, Purchasing, Engineering, Housekeeping, Kitchen, Laundry, Security, Transport) with positions, and 50 staff (49 seed accounts plus a fixture-only owner) mapped to catalog roles and a home site |
| `articles/*.json` | 166 Thai articles: 156 published (128 general, 20 internal, 8 confidential), 4 drafts, 6 archived |
| `eval.json` | 72 questions: 24 direct, 6 paraphrase, 8 multi-hop, 8 branch, 4 department, 10 outside the KB, 12 access probes |

Article categories: HR (leave, OT, shifts, welfare, uniform, training, CME), IT (passwords, VPN, HIS
downtime, printers, e-mail, phishing), quality and safety (JCI/HA, incident reporting, fire, Code
Blue/Red/Pink, hand hygiene, waste), patient-service SOPs (registration, visiting hours, complaints),
purchasing and finance (petty cash, claims, travel), facilities (parking, cafeteria, laundry), site
notices, a pharmacy formulary FAQ (paracetamol, ibuprofen and antihistamine doses, drug-allergy
reporting, the drug information line, high-alert drugs; each body cites its source) and 29 common
staff questions (HR, IT, facilities, nursing procedures, patient service).

Restricted articles name their audience explicitly (`aud`: departments, sites or membership roles).
The 8 confidential ones are the HR salary bands, disciplinary procedure and executive bonus (HR), the
HIS break-glass procedure and the cyber-incident plan (IT, plus the workspace owner), the RCA review
process (Quality), the cash vault procedure (Finance) and the price-negotiation ceilings (Purchasing
and Finance).

Graph edges come from shared tags (the KB graph links articles by tag and category): topic tags link a
policy to its SOP (`Code Blue`, `Code Red`, `รายงานอุบัติการณ์`, `RM Online`), form tags link a form to its
process (`แบบฟอร์ม HR-05`), site tags link a site to its services (`สาขา 2`, `ศูนย์ส่งต่อ`), and every
article belongs to a department. Bodies also cite each other by code (`ดูเพิ่มเติม: HR-005`).

Discharge workflow: สาขา 1 (`00001`) has a holder, with a site binding, for every role its steps use:
`doctorb1` (practitioner), `nurseb1` (ward_nurse), `wardheadb1` (ward_head), `pharmacistb1` (pharmacist),
`pharmb1` (pharmacy_head), `billingb1` (ipd_billing), `claimsb1` (ar_claims_acct), `cashierb1` (cashier) and
`finleadb1` (acct_manager). `wardnurseb2` is a ward nurse at สาขา 2 only, to show that another site sees nothing.
`itmanager` and `helpdesk` (technology_ops, group office) edit and test a workflow and see no case; `kbadmin` (admin), who did not
edit it, publishes. สาขา 1 has one claims officer, so a recheck of the claim pack there goes to the owner and admins.
Add new staff at the end of the list: employee codes follow its order.

## Loading

```sh
node scripts/seed/hospital-demo/load.mjs --origin http://127.0.0.1:<port> --pg-port <pg port> \
  --data <OBSERP_DATA> (--signup | --org-slug <slug>) [--expect-vectors]
```

- `--signup` (empty fixture): the owner signs up through `/api/auth/signup` and enrols TOTP through
  `/api/auth/mfa/totp/enroll`, which creates the workspace.
- `--org-slug` (an existing profile): loads into that workspace; no owner account is added.
- Organisation layer: the kernel has no member, org-chart or role-binding API, so sites, departments,
  seats, seed accounts (bcrypt password and a verified TOTP factor), memberships, catalog roles, HR
  records (`home_branch`) and site role bindings are written in one transaction with the database
  admin role. Role bindings keep their two signatures: the KB admin proposes, the owner approves.
  Each person's `approver` is set through `hr_set_leave_allowance`, the function the app uses, and `leave_days` and
  `leave_types` (made-up numbers) through `hr_set_leave_quota` and `hr_set_leave_type`, this year only.
- Knowledge base: every write goes through `/api/v2/kb/manage`. The KB admin assigns author departments,
  the author saves and submits to a named approver, the approver (never the author) publishes, archives,
  or unpublishes and sends back when an article changed. The background indexer then chunks and embeds
  published articles; the loader waits until every published article is indexed (and has vectors with
  `--expect-vectors`) and fails if a draft or archived article has chunks.
- Idempotent: articles are matched by their `HDG-<code>` tag. A re-run writes nothing when the pack is
  unchanged, and updates an article in place (no duplicate) when it changed. Archived articles are final.
- Seed account secrets (one shared password, a TOTP seed per account) are written to
  `<OBSERP_DATA>.hospital-demo-accounts.json`, mode 0600, outside the repository.
- It refuses ports 3100, 3200, 54329 and 54429.

## Demo-only Data Factory store

`node scripts/seed/hospital-demo/export-docs.mjs <dir>` writes the 128 published general articles as
Markdown, one file per article. Internal and confidential articles stay out, because the Data Factory
graph has no audience rule. `scripts/seed/demo-all/parts/data-factory.mjs` exports them to
`<dirname(OBSERP_DATA)>/data-factory-docs` and confirms only that folder via
`/api/v2/ai/data-factory/pipeline/roots`. To index them with MLX vectors, run the pipeline with an
embedder, the store's own `EmbedMLX` as obserpd uses it. `obserp-cli data-factory pipeline --root <dir>`
writes hash vectors only (after `confirm-root <dir>`). Both the API and CLI require explicit confirmed
`roots` and refuse empty or unconfirmed folders.

## Eval

```sh
node scripts/seed/hospital-demo/eval.mjs --origin <url> --data <OBSERP_DATA> [--owner-as kbadmin] \
  [--serve-pid <daemon pid>] [--out <dir>] [--gate]
```

Every question is asked through `/api/v2/ai/kb/ask` by the owner, the HR director, an IPD nurse at
สาขา 1 and a housekeeper at สาขา 3. Who may read which article is computed from the pack with the same
rule as `kb_articles_read`; a row whose gold article the asker may not read becomes a denial check.
Reported per audience: citation hit (a gold article cited), first cited, graph hop (the expected
second article among citations or related articles), refusal of outside questions, denials, leaks
(any cited or related article the asker may not read; target 0), p50/p95 latency and answer source
(`model` = MLX answered). `--serve-pid` samples the daemon's process tree with `lsof` for non-loopback
sockets during the run. Results go to `eval-results.json` (full answers) and `eval-report.md`.

## Fixture daemon (also the CI step)

```sh
sh scripts/seed/hospital-demo/fixture.sh [--mlx] [--keep] [--work <dir>] [-- --gate]
```

Builds `obserpd` and `obserp-cli` from this checkout, stages a bundle with this branch's migrations,
starts it with a scratch home, a scratch profile and random ports, loads the pack twice (the second run
must change nothing) and runs the eval. `--mlx` clones (APFS, no copy, no download) the trusted
Qwen3-Embedding-4B and Qwen3.8-27B checkpoints and the MLX venv from `~/.data-factory` into a scratch
home under `~/Library/Caches`, because the MLX trust checks refuse world-writable ancestors such as
`/tmp`. CI runs it without models (lexical leg and quoted fallback) with `--gate`: no leak, no egress,
and no drop below the measured lexical floors.

`pack.test.mjs` (in `pnpm test:qa`) checks the pack itself: every article can go through the lifecycle,
restricted articles have an audience, confidential approvers sit in the audience, eval golds exist, and
no text looks like patient data.
