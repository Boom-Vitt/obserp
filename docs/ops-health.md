# Owner ops health

Open **Dashboard → Ops health and risk radar**, or `/dashboard/ops`.
The Thai and English page requires an owner or admin, dashboard permission,
and verified workspace membership. Each signal also requires its source
module. Revoked access hides source records rather than reporting them as zero.

## Signals

The database snapshot counts every matching record and returns the oldest
20 details per group. It does not maintain a second risk registry.

| Signal | Definition |
| --- | --- |
| Stale work | Unfinished project tasks and tickets unchanged for more than seven days |
| Blocked work | Paused projects and unfinished tickets in explicitly blocked board columns |
| Overdue approvals | Expense claims submitted over seven days ago; pending work proposals, agent outputs, leave requests, payment claims and period reopen requests created over seven days ago; unresolved purchase and discount decisions on records created over seven days ago |
| Background jobs | Failed or stale outbound events, report deliveries, payment reminders, mobile notifications and owner-visible work routing |
| Agent usage | Recorded agent and assistant chat turns over thirty days, with measurement coverage and incomplete turns |

Owners and admins can mark a custom ticket column **Blocked stage** in board
settings. A column cannot be both blocked and done. Labels and custom status
names do not imply blocked status. Existing columns remain unblocked.

Purchase approval checks compare the current lines and sections with the
approved and rejected snapshots. Discount decisions apply only to the current
discount and subtotal. Decided, paid, completed and foreign records are excluded.
The purchase and discount age is the record's creation age because those
sources have no separate approval-request timestamp. This does not claim a
measured seven-day wait after a recent edit. Leave titles omit private reasons.

## Repair and reconciliation

**Requeue** supports outbound events and stalled report deliveries. The
workspace-scoped command locks the job and records its audit entry in the
same transaction. It preserves stable identity and prior attempts. Concurrent
repair commands queue once. Delivered jobs and live leases cannot be repaired.
A changed or ineligible job returns HTTP 409.

Report repair retains payload, first-attempt time, schedule revision and
recipient identity. It refuses exhausted attempts, terminal states and the
expired 23-hour safe retry window. It rechecks the enabled schedule, revision
and current creator and recipient permissions. The worker repeats those checks.
Repair never sends a message itself. After an uncertain acknowledgement,
consumers or providers must deduplicate the stable delivery identity.

Jobs without a safe one-click retry contract show **Reconcile first** and link
to the existing source page. Payment reminders retain their evidence-based
provider reconciliation. Routing retains its human fallback and budget rules.
Expired mobile notifications are not resurrected. Clinic appointment reminders
are one-shot delivery records, not a retry queue; this feature does not resend
them or change their delivery policy. No job payloads, addresses, device tokens
or lease tokens appear in the radar or model evidence.

## Usage, costs and reconciliation

Trusted server instrumentation assigns one run UUID, records a running row,
and finalizes the same row after completion or failure. Repeated finalization
is a no-op. A crashed or interrupted writer leaves a visible incomplete turn.
The ledger is best effort; a failed write logs a fixed message and does not
stop chat. Missing history cannot be reconstructed and is not backfilled.

Each actual model request reports input and output token counters when the
runtime provides valid nonnegative safe integers. Lookup rounds, answer
repairs and rejected answers all count. Missing counters stay unmetered.
Displayed token totals cover measured requests only, alongside their coverage.
The schema follows the [runtime usage response specification](https://github.com/ollama/ollama/blob/main/docs/api/usage.mdx).

The supported local inference path has no external provider inference fee.
That fee is shown separately as zero for finalized server-recorded turns.
Electricity, hardware, hosting and total operating cost remain unknown.
`cost_satang` is never inferred from tokens or overwritten with zero.
Historical known-cost metadata remains visible, with its limited coverage.
Legacy session-reported rows remain explicitly self-reported and do not enter
server token totals. Browser callers cannot write trusted measurements or fees.
No prompts, replies, document text or credentials are stored in usage rows.

TypeScript instruments both agent and assistant chat. The native source
instruments its chat provider and uses a narrowly scoped recorder that verifies
the live actor before its fixed telemetry command. Ordinary native business
transactions retain their authenticated role. Native constructor activation
and counter emission on a real installed runtime have not been verified here.
Standalone OCR and the separate runtime-management subproject are excluded.

## API and agent

- `GET /api/ops` reads the verified actor's active workspace snapshot.
- `POST /api/ops` accepts `{ "eventId": "<UUID>", "source": "outbound" }`
  or `source: "report"`. Omitting source preserves outbound compatibility.
  Mutation origin, verified membership, session assurance, role and source
  permissions are enforced. SQL repeats the authorization checks.
- The read-only `ops_health` agent tool returns permitted counts and usage.
  It cannot retry jobs or expose item titles, payloads or job identifiers.
- `/audit` filters entity, action, actor UUID and inclusive Bangkok dates.
  It shows at most 100 rows and reports database errors as unavailable.

Apply `20261112212000_ops_health.sql` followed by
`20261121101500_ops_health_completion.sql` through the normal migration path.
Usage has forced RLS, indexed workspace and actor keys, conservative privacy
classification, and a fixed instrumentation command available only to the service and native telemetry writer roles. Retain the
additive schema and history when reverting the application. No compliance
certification is claimed.

## Verification

Synthetic unit tests cover parsing, source selection, permissions, unknown
cost and metering. `db/tests/ops_health.sql` checks database authorization,
measurement reconciliation and repair refusal rules in a rollback transaction.
`db/tests/ops-concurrency.test.mjs` races independent repair sessions and
a worker lease on the isolated CI database. `e2e/ops-health.spec.ts` exercises
the real authenticated Thai and English page, guarded repair, audit results,
replays and revoked roles. CI owns database and full-stack browser execution.
