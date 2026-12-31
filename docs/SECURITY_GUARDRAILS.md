# Security guardrails

Guardrails for issue #352. Each layer below is checked on its own, so a mistake in one layer does not expose another workspace's or another role's data. This is engineering support for readiness reviews. It is not a compliance claim.

## Row level security on every exposed table

`db/audit/check_rls.sql` runs in the `ERP core flows` CI job after the migrations replay. It reads the catalog for every relation in the configured REST schemas (`public`, `graphql_public`). Native REST exposes only `public`; raw storage internals are not REST endpoints. Storage SDK operations use the separate Storage API. The check fails when it finds any of these:

- a table with row level security disabled
- a table with no policy
- a view without `security_invoker`, or a materialized view
- a permissive policy that admits `anon` or `PUBLIC`
- a permissive policy whose condition is literally `true`, unless it only reads a global catalog (a table with no `org_id` column)

`db/audit/tests/rls_coverage.sql` proves each rule rejects a deliberately wrong table and accepts a correct one.

Sixteen tables are written and read only by `SECURITY DEFINER` commands and service connections. They had row level security enabled with no policy, which PostgreSQL treats as deny-all. Migration `20261112210000_server_only_policies.sql` states that rule with a restrictive `server_only` policy. Behaviour does not change. A new server-only table needs the same policy:

```sql
create policy server_only on public.example as restrictive for all to public using (false) with check (false);
```

`db/tests/rls_roles.sql` signs in as owner, admin, accountant, staff, an owner of another workspace and an anonymous caller against the same rows. It covers one table per access tier: shared records, finance-only, owner and admin only, and server-only.

Migration `20261118010000_rls_module_guardrails.sql` adds restrictive module and assurance policies alongside the existing workspace, base-role, ownership, and command policies. Its private table registry records module requirements, shared infrastructure exceptions, and server-only tables. Raw business records require their owning module. Mixed document tables also check the module of the individual row. Raw invoices, receipts, credits, costs, and cost rates require finance access. Cross-module pages hide unavailable financial details rather than show a denied read as zero. Writes require the same owning module, including imports. Operational reports require their underlying finance, timesheet, inventory, purchasing, client, and project modules before any totals load. A module grant never overrides a stricter existing policy.

`db/tests/rls_module_matrix.sql` evaluates the installed restrictive policy expressions on typed synthetic rows for every classified table and built-in role. It also checks an empty custom role, foreign-workspace access, unknown assurance, enrolled AAL1, and revoked sessions. Seeded client and finance rows exercise policy composition; existing domain suites exercise their command and ownership rules. The matrix does not count empty-table queries as proof of access control.

A new exposed table must enable RLS, declare its base policies, and add a reviewed `private.guardrail_table_rules` entry with the applicable restrictive policies in its migration. The coverage check rejects unclassified tables, missing session or module policies, unknown modules, unsafe scalar module unions, missing per-row mixed-table restrictions, and a server-only classification that opens direct access. Shared infrastructure entries include a reason and retain their existing role and workspace policies.

`org_settings` mixes ordinary company settings with cash and burn amounts. Authenticated sessions can select only its explicitly granted nonfinancial columns; raw financial columns and `select *` are denied. `read_financial_settings` checks the live workspace session and finance module before returning amounts. `update_financial_settings` also requires staff authority and saves the workspace name and amounts together. App readers use these commands, settings pages hide financial fields without finance access, and generic MCP projections exclude both amounts. The catalog audit rejects a later grant that would reopen either column.

POS payment-recipient fields also remain closed to raw reads. `read_pos_payment_settings` uses the existing POS command authorization, including the required finance, inventory, products, and clients permissions. Ordinary metadata grants never reopen command-only tax, lock-date, reviewer, retention, or payment settings.

The database reads live memberships, effective role permissions, enrolled factors, and native session revocation. A recognized AAL2 session passes assurance. AAL1 passes only when the account has no verified factor, preserving onboarding and installations that explicitly allow optional MFA. The application separately requires enrollment by default. Missing assurance and enrolled AAL1 are denied. These engineering controls do not establish certification.

Run the checks on an isolated development database only:

```sh
sh .github/scripts/pg-stack.sh start
psql=.local-stack/bin/psql
"$psql" -X -U postgres -d postgres -v ON_ERROR_STOP=1 -f db/audit/check_rls.sql
for file in db/audit/tests/rls_coverage.sql db/audit/tests/guardrail_coverage.sql db/tests/rls_roles.sql \
  db/tests/rls_module_matrix.sql db/tests/guardrail_limits.sql db/tests/guardrail_security_events.sql; do
  sh .github/scripts/pgtap.sh "$PWD/$file"
done
node db/tests/guardrail-limits-concurrency.test.mjs
```

## AI Agent tool guardrails

`lib/ai/tool-guardrails.ts` holds one declaration per tool the AI can be offered: its risk (`read`, `memory`, `write`, `money`, `external_send`) and the module or capability the caller needs. `decideTool` returns one of three outcomes.

| Outcome | When | Effect |
| --- | --- | --- |
| allow | a declared read, or a `memory` change to the caller's own agent memory, the caller's role holds | the tool runs |
| confirm | a declared write, money movement or external send | only a proposal is recorded; a person confirms it in the app with a separate request |
| deny | the tool is not declared, or the caller lacks the module or capability | the tool does not run |

`guardTools` wraps a tool runner. Denied tools are removed from the list the model sees and are refused again if the model names them anyway. A tool that is not a read can only reach the runner's `propose` path, never `call`. The one exception is `memory` risk: `remember_user` and `forget_memory` change only the caller's own scoped agent memory and run directly, still gated by the assistant module action, blocked after untrusted instructions and audited (docs/AGENT_MEMORY.md). Current proposal tools include `propose_agent_output`, `propose_work`, and `propose_ocr_draft`. The model has no executable money-movement or external-send tool. OCR bill and journal posting requires a separate authorized human confirmation command. Tests cover all non-read risk levels, including refusal when no proposal handler exists.

To add a tool, declare it in `TOOL_GUARDS`. A tool without a declaration is denied, and a test fails for an undeclared agent tool.

## Documents, chats and OCR are data

Text from documents, chat exports, OCR and tool results is passed to the model as data. Two rules limit what that text can cause:

1. Fixed rule: nothing except a read runs without a person confirming it. Role, workspace and module checks apply to every exposed read independently of model text.
2. Heuristic: `instructsModel` looks for text that addresses the model (for example "ignore previous instructions" or a system prompt marker). When retained OCR/history, a document read or a tool result matches, the turn is flagged and stops: no further ERP reads, document reads or proposals run. The source read and flag are still audited.

OCR draft preparation checks resolved saved scans, structured fields, and warnings before reading finance context or creating a proposal. A source flag from that preparation also stops later model tools in the same turn.

The heuristic can miss a cleverly worded instruction and can flag an innocent document. Detected instructions cause a deterministic stop; this does not claim perfect detection. Normal source discovery still supports multiple rounds of authorized reads. Freezing the entire tool plan before reading any source would remove that workflow and is not implemented.

## Rate limits

| Surface | Limit | Where |
| --- | --- | --- |
| Password sign-in | 5 failures per account and 50 per IP in 15 minutes | native Auth gateway, see [SECURITY_MFA_RATE_LIMITS.md](SECURITY_MFA_RATE_LIMITS.md) |
| One-time codes | 5 failed verifications per factor and 50 per IP in 15 minutes, plus Auth server limits | native Auth gateway; email confirmation also uses the shared OAuth bucket |
| JSON API routes | 600 requests per user per minute | `getVerifiedApiContext` in `lib/auth.ts` |
| Pairing redemption and status | 30 requests per minute per verified peer or device | shared public admission |
| Integration and CRM webhooks | 300 requests per minute per verified peer | shared public admission |
| Public OAuth endpoints and confirmation callbacks | 60 requests per minute per verified peer | shared public admission |
| Public requests without a verified peer | 6,000 requests per minute per endpoint | bounded aggregate fallback |
| AI chat and agent routes | 60 requests per user per minute, plus 20 agent turns per 10 minutes and one turn at a time | `rateLimit: "agent"` and `acquireAgentTurn` |

A refused API request gets HTTP 429 with a `Retry-After` header and this body:

```json
{ "error": "Too many requests. Try again in 12 seconds.", "code": "rate_limited", "retryAfterSeconds": 12 }
```

API, AI, pairing, webhook, and OAuth request counts use `consume_guardrail_limit`, a service-only PostgreSQL command with an atomic fixed-window upsert. Counts survive app restarts and are shared across app processes. Keys are SHA-256 digests. A missing or malformed limiter response fails closed with HTTP 503. Native password and factor-failure windows remain in the single gateway process. The additional agent turn quota and one-turn-at-a-time backpressure remain per app process; the shared minute limit applies before them.

The native socket ingress authenticates a peer address with its process credential before Next handles API and confirmation routes. Each verified peer has a separate public bucket. Verified devices and MCP actors also receive separate identity buckets. Caller-supplied forwarding headers and unverified credential strings never create new buckets.

Without a verified transport identity, public requests share a larger 6,000-per-minute aggregate bucket per endpoint. This bound can still temporarily throttle unidentified clients during a large flood. Non-native deployments need a trusted ingress identity for peer-specific public limits. Signed-in API and AI requests retain separate user buckets.

## Audit trail

Verified server requests append AI guardrail decisions to `audit_log` with entity `guardrail`. Authenticated REST clients cannot insert this entity. A database trigger writes the dedicated `security_events` trail in the same transaction:

| Action | Meaning |
| --- | --- |
| `tool_deny` | a tool was refused (undeclared, missing permission, or blocked after flagged content) |
| `tool_confirm` | a tool was turned into a proposal awaiting a person |
| `tool_confirmed` | the person confirmed a proposal |
| `tool_flag` | untrusted content tried to instruct the model |
| `rate_limited` | a request was refused; shared limiters write once per window and local agent backpressure records each refusal |

Rows carry bounded tool names, risk, reason, and scope, never tool arguments or document contents. Permitted reads use the tool-call trail below. Required audit failures withhold the AI response. Memory and OCR accounting confirmations commit with their audit events; refused or idempotent retries do not duplicate events. An audit failure also rolls back OCR posting. Streamed progress holds record counts until the final audited response.

The shared limiter writes the first refusal directly to `security_events` in its admission transaction. Native gateway sign-in and factor failures and lockouts use the same trail, with the existing private fallback when the database is unavailable. See [SECURITY_EVENTS.md](SECURITY_EVENTS.md).

### Tool-call trail

Every tool call is appended to `audit_log` with entity `agent_tool` (`lib/ai/tool-audit.ts`), whatever its outcome. The row names its surface:

| Surface | Calls |
| --- | --- |
| `agent` | the AI Agent |
| `chat` | the assistant chat, ERP scope and guidance / documents scope |
| `mcp` | an external MCP client connected through the work connector (`/api/mcp/work`), as the member who granted it |
| `mcp_stdio` | the local ERP MCP server (`lib/mcp/erp-server.mjs`) when it reads with the service-role key. No user is signed in, so the row has no acting user |

| Action | Meaning |
| --- | --- |
| `tool_completed` | the tool ran and returned a result |
| `tool_error` | the tool ran and failed, or its arguments were invalid |
| `tool_pending` | the call became a proposal awaiting a person |
| `tool_denied` | a guardrail or a missing permission refused the call; nothing ran |

- The row holds the acting user, the tool name, the conversation ID (AI Agent only), and bounded excerpts of the inputs and outputs.
- Inputs and outputs are redacted before they are stored: values under personal-looking field names, e-mail addresses, long digit runs (phone, national ID, tax ID, bank account), and secret keys and tokens. The rules are heuristic; a personal name inside free text is not detected.
- Raw source text (documents, OCR, notes, memory, attachment text) is never stored. The row keeps only its length. The same applies to a person's own writing in an input (`body`, `comment`, `note`, `description`, `title` and similar fields) and to the records returned to an MCP client. The local MCP server stores argument names only.
- This write is required: when the rows cannot be written, the turn fails and the answer is withheld. An MCP reply is withheld the same way (HTTP 503). A change made by an MCP write tool before the failed log write stays saved; the client is told to read the record before it retries.
- Only the app server writes these rows, with the service role, after it has verified the session or token. Row level security refuses an `agent_tool` insert from any signed-in session, so a member cannot add a made-up call. Signed-in users cannot update or delete a row, and only a workspace owner or admin can read one. The viewer is `/audit/agent-tools`, with filters for tool, result, user and date.
- Retention: no period is set by default, so rows are kept. An owner or admin can set a period of 90 days or more under Settings → Personal data ("AI tool-call log"). The manual run, its dry run and the scheduled job (`/api/cron/personal-data`) then delete older rows and record the count. A legal-hold flag is part of the wider retention work in issue #256.
- The Go runtime in `obserp/` has a handler for the assistant routes but no chat service is wired to it, so it answers 503 and calls no tool. A chat service added there must write these rows before it replies.
- A local MCP call that names no workspace on a multi-workspace database is refused by the tool and has no workspace to be logged under.

## Boundaries

- Service-role and `SECURITY DEFINER` commands retain their explicit authorization contracts. Restrictive table policies do not remove PostgreSQL's trusted administrator bypass.
- The injection heuristic can miss an instruction or flag innocent text. Role filters and the confirmation-only rule remain independent of that heuristic.
- Future money or external-send tools must implement a separate authorized human confirmation command before they can execute. No such executable tool is added here.
- Native gateway failure windows reset on gateway restart. App request limits are shared in PostgreSQL.
