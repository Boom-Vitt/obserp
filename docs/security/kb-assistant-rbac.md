# Staff knowledge base: roles, article access and publishing

Item 72 (W15). Who may read, ask, write, approve and audit the staff knowledge
base. It reuses the workspace role catalog (`rbac_roles.sql`: `roles`,
`permissions`, `role_permissions`, `user_roles`, `my_permissions`) and the
audience rule `private.kb_audience_allows`. There is no second permission
system. Controls for JCI, HA and PDPA are in
[kb-assistant-jci-ha.md](kb-assistant-jci-ha.md).

Migration: `db/migrations/20261231030000_kb_assistant_rbac.sql`.

## Capabilities

| Capability | Allows |
|---|---|
| `kb:read` | Read published articles the audience rule allows |
| `kb:ask` | Ask "ถาม AI" and keep KB conversations |
| `kb:author` | Write drafts and submit them for review, only in the departments assigned to the author |
| `kb:publish` | Publish, send back with a reason, unpublish with a reason, and archive |
| `kb:admin` | Every department, and assign author departments (`kb_set_author_departments`) |
| `kb:audit` | Read the audit view: redacted questions with a pseudonymous asker, and the publishing trail |

## Permission matrix

The table uses the built-in roles. The three new roles are job roles with base
role `member`, like `technology_ops`, so they also keep the member's module
rights.

| Role | read | ask | author | publish | admin | audit | Opens จัดการคลังความรู้ |
|---|:-:|:-:|:-:|:-:|:-:|:-:|:-:|
| owner | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | yes |
| admin | ✓ | ✓ | ✓ | ✓ | ✓ | – | yes |
| knowledge_author (ผู้เขียนคลังความรู้) | ✓ | ✓ | ✓ (own departments) | – | – | – | yes |
| knowledge_approver (ผู้อนุมัติคลังความรู้) | ✓ | ✓ | – | ✓ | – | – | yes |
| kb_auditor (ผู้ตรวจสอบคลังความรู้) | ✓ | ✓ | – | – | – | ✓ | yes (audit tab only) |
| member and other built-in roles | ✓ | ✓ | – | – | – | – | no: menu hidden, page guard, API 403 |
| member with only custom roles | ✓ | ✓ | – | – | – | – | no |

`kb:read` and `kb:ask` are the membership baseline: `public.my_permissions` and
`private.permission_org_ids` give them to every active member, whatever roles
they hold, so they are not rows in `role_permissions`. Custom roles still take
only module actions. The audience rule decides per article.

The knowledge base does not depend on the assistant module. `kb_articles`,
`kb_conversations`, `kb_messages` and `kb_message_feedback` are `shared` in
`private.guardrail_table_rules`: they keep the session and SSO restrictions,
and their own policies decide rows. `knowledge_chunks` is `shared` too. Its
policies still require the source module plus assistant access to read (and
assistant create to write) for notes, memory, OCR and documents. A
`kb_article` chunk is readable by whoever reads the published article and is
written only by the server indexer (see Indexing). Its text is always derived
from the article (`knowledge_chunk_from_source`).

## Article access

- **Audience.** `audience_everyone` ("ทุกคนในองค์กร") is a stored column
  generated from the audience lists: it is true exactly when no role,
  department or branch is listed, so it cannot disagree with them.
- **Confidentiality.** Each level enforces something (`kb_articles_named_audience_check`,
  the `kb_articles` read policy, `kb_article_command` and `kb_audit_feed`):

  | Level | Audience | Who reads it | Audit feed (`kb:audit`) |
  |---|---|---|---|
  | ทั่วไป `general` | May be everyone | Its audience; owners and admins (staff pass); approvers and admins at any status | Title and answer excerpt if the auditor is in the audience (staff pass included) |
  | ภายใน `internal` | Must name roles, departments or branches; never everyone | Same as general | Same as general; outside the audience: article id and level only, no excerpt |
  | ลับ `confidential` | Must name an audience; never everyone | Only its listed audience (no owner/admin pass). Approvers and admins outside it only as the assigned reviewer while it is in review. Authors of its department before publication | Title only for an auditor in the listed audience; answer excerpts never, for anyone |

  Allow and deny rows for each level are in `kb_assistant_rbac.sql` section 10.
- **Row security** (`kb_articles` read policy, once-per-statement helpers):
  - Published articles: `kb:read` and the audience: `kb_audience_allows`, or
    `kb_in_audience` (lists only) for confidential.
  - All statuses: holders of `kb:publish` or `kb:admin` in that workspace,
    except a confidential article outside their audience unless they are its
    `reviewer_id`.
  - Drafts, in-review and archived: authors whose assigned departments include
    the article's department.
  - Direct insert, update and delete are revoked. Every write goes through
    `public.kb_article_command`.
  - Since `20261231040000_kb_vector_search.sql` the policy compares the
    article's audience against `private.kb_audience_keys()`, the caller's
    member, staff, role, department and branch keys computed once per
    statement, instead of calling the per-row helpers. The rule is unchanged;
    `db/tests/kb_rls_parity.sql` checks the old and new rules give the
    same rows for every fixture caller.
- **KB chunks** (`knowledge_chunks_read`): a KB article chunk is readable when
  its article is in `private.kb_readable_article_ids()`, the published
  articles `kb_articles_read` lets the caller read, computed once per
  statement. Only `kb_indexer` writes KB chunks and their embeddings
  (`kb_index_article`, `kb_embed_chunks`); a restrictive policy keeps member
  updates off them.
- **Suggestions.** `public.kb_suggestions` runs as the caller, so
  `kb_articles_read` decides which published articles appear, and it requires
  `kb:ask`. Popularity is the number of distinct askers in the server's ask
  audit (`private.kb_ask_audit`) citing the article, from the definer helper
  `private.kb_article_citations`, which returns nothing for an article the
  caller does not read. `kb_record_ask_audit` keeps only cited articles the
  asker reads, so one member can add at most one vote per article, and
  member-written `kb_messages` never affect ranking.
- **Audience picker.** `kb_manage_context` gives authors, approvers and admins
  the choices `kb_audience_allows` checks: org-chart departments
  (`org_positions`), active branches (`org_branches`, matched against the
  employee record's `home_branch`) and membership roles.
- **Indexing.** Only published articles are chunked. The #914 chunk triggers
  run unchanged, so drafts, in-review and archived articles never reach
  retrieval. No member writes a `kb_article` chunk (`knowledge_chunks_insert`
  excludes the kind): obserpd's indexer switches to the `kb_indexer` role
  (granted only to its `boombignose_rest` login, like `ops_runtime_writer`)
  and calls `public.kb_index_article`, so spans and embeddings in everyone's
  retrieval context come only from the server.
- **Background indexing.** Since `20261231060000_kb_background_index.sql`
  obserpd runs one indexer per workspace, off the request path. It starts at
  daemon start and after every KB command (publish, republish after an edit,
  archive), lists pending published articles newest first with
  `kb_index_pending` (granted only to `kb_indexer`), whatever their audience,
  and embeds one article per call. Listing every audience is safe only
  because a reader's search re-checks the audience on every chunk
  (`knowledge_chunks_read`). An ask waits at most 3 s for the indexer, then
  answers from what is indexed; a refusal while articles are pending adds a
  Thai note that the knowledge base is still being prepared.

## Lifecycle

`draft → in_review → published → archived`. `send_back` returns a review to
draft and `unpublish` returns a published article to draft; both need a reason.

| Command | Capability | Rule |
|---|---|---|
| `save` | `kb:author` | New article or draft edit, in an assigned department |
| `audience` | `kb:publish` | Change audience and confidentiality of an article that is not archived. Narrowing (a subset of the lists, a higher level) is direct. Widening (a new role, department or branch, everyone, or a lower level) is recorded as `widen` and sends a published article back to in_review |
| `submit` | `kb:author` | draft → in_review. May name a `reviewer_id`: an approver who is neither the actor nor the creator |
| `send_back` | `kb:publish` | in_review → draft, reason required |
| `publish` | `kb:publish` | in_review → published. Separation of duties: refused (403) for the creator and for anyone who saved, submitted or widened any revision |
| `unpublish` | `kb:publish` | published → draft, reason required |
| `archive` | `kb:publish` | draft, in_review or published → archived |

The reviewer is cleared whenever the article leaves review. On a confidential
article every command needs the actor in its listed audience, its reviewer, or
(before publication) an author of its department.

Every command writes a version row to `private.kb_article_versions` with a
snapshot, the changed fields, the actor, the reason and a clock timestamp.
`kb_article_history` reads it. Publish, unpublish and archive also appear in
the audit view's publishing trail (`kb_audit_feed`), with `audience` and
`widen`. Askers appear as the first 12 hex characters of
HMAC-SHA256(per-workspace key, user id). The key is random, lives in
`private.kb_audit_secrets` (no grants), and is made at the workspace's first
ask. The HMAC is built on the built-in `sha256`, so it does not depend on where
pgcrypto is installed. It is checked against RFC 4231 case 2.

## API

| Route | Capability |
|---|---|
| `/api/v2/ai/kb/*` (ask, suggestions, conversations) | `kb:ask` |
| `/api/v2/kb/articles/{id}` | `kb:read`, then row security |
| `GET /api/v2/kb/manage/context` | signed in; returns the caller's `kb:*` and departments |
| `GET/POST /api/v2/kb/manage/articles`, `GET/PUT …/articles/{id}` | `kb:author`, `kb:publish` or `kb:admin` to list; `kb:author` to write |
| `POST …/articles/{id}/{submit,send_back,publish,unpublish,archive,audience}` | as in the lifecycle table |
| `GET …/articles/{id}/history` | author, publish, admin or audit |
| `GET /api/v2/kb/manage/audit` | `kb:audit` |
| `PUT /api/v2/kb/manage/authors/{user_id}` | `kb:admin` |

A signed-in user without the capability gets 403, never 401. The database
raises 42501 for the same cases, so a request that skips the Go check is still
refused.

## Evidence

| What | Test |
|---|---|
| Allow/deny matrix, separation of duties, drafts hidden and unindexed, versions, custom-only member (general allowed, internal denied), caller-scoped suggestions, audience choices; section 10: widening back to review, server-only KB chunks, distinct-asker ranking, HMAC pseudonyms, auditor redaction, per-level allow/deny with the confidential reviewer | `db/tests/kb_assistant_rbac.sql` (116) |
| Audience rule and ask audit (cited article now a real published one) | `db/tests/kb_assistant_security.sql` (14) |
| Old and new KB row rules return the same articles and chunks for every caller (13 callers, both workspaces); indexer-only embedding writes | `db/tests/kb_rls_parity.sql` (26) |
| Background indexer lists every published article as `kb_indexer`, never a draft or archived one; each reader still gets only its audience's chunks; archiving removes chunks, an edit re-queues | `db/tests/kb_background_index.sql` (17) |
| Fixture: indexing at start without an ask, the restricted article indexed yet never found or cited for a non-audience member, publish returns before embedding, the ask backstop bounded to 3 s with the Thai preparing note | `cmd/obserpd/ai_kb_indexer_test.go` |
| Vector leg: the indexer backfills embeddings as `kb_indexer` and cites an article sharing no word with the question; text-only without pgvector or an embedder | `TestKBAskVectorLegOnBundledPostgres` |
| 1,000 chunks: the member reads exactly its audience, never the restricted article; search and ask latency | `TestKBSearchAtScaleOnBundledPostgres` (`OBSERP_KB_BENCH=1`) |
| Thai staff question eval (18 answerable, 6 outside) for `employee@` and `custom@` | `TestKBThaiStaffQuestionEval` (`cmd/obserpd/ai_kb_eval_test.go`) |
| Role and permission catalog counts | `db/tests/rbac_roles.sql`, `custom_roles.sql` |
| RLS coverage, guardrails, tenant isolation, FK indexes, initplan parity | `db/audit/tests/*.sql`, `db/tests/rls_initplan_parity.sql` |
| HTTP matrix and lifecycle on the fixture, 0×401 | `TestKBManageCapabilityMatrixAndLifecycle` (`cmd/obserpd/ai_kb_manage_test.go`) |
| Same on PostgreSQL, plus a custom-only member without the assistant module who asks and is cited (chunks written by `kb_indexer`), a department audience with auditor redaction, and a confidential article with a named reviewer | `TestKBManagePostgresHTTPProof` |
| Confidential reviewer, owner outside the audience, audit redaction on the fixture | `TestKBConfidentialOnTheFixture` |
| Department and branch audiences, audience choices, suggestions on the fixture | `TestKBAudiencePickerOnTheFixture` |
| Every KB fixture user passes the voice gate (`assistant:access`) | `TestKBFixtureUsersPassTheVoiceGate` |
| Author → approver → employee ask → archive at 390 px, 0×401; author makes a confidential article for one department with the picker and names the reviewer, HR cited, others refused, the reviewer loses it once published | `ui/tests/kb-rbac-phone.spec.ts` |

Fixture users on the `:3199` memory fixture: `employee@` (IT, head office
00001), `hr@` (HR, Chiang Mai branch 00002), `author@` (writes for HR),
`approver@` and `auditor@` at `creamledger.local`.

## Known limits

- Categories, tags and feedback analytics have no management UI.
- Author departments are assigned through the API only.
- The baseline means an owner cannot take `kb:read` or `kb:ask` away from one
  member. Use the article audience instead.
- `kb_record_ask_audit` stays callable by members (obserpd records asks as the
  asker). A member can add fake asks, but only for articles they read and only
  one vote per article.
- An admin who saves a confidential article outside its audience into a
  department they are not assigned to cannot see it afterwards. Put yourself in
  the audience, or write it as an assigned author.
