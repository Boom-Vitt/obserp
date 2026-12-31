# Security event audit trail

The `public.security_events` table is the append-only trail for
security-relevant events: sign-in, two-step verification, membership and role
changes, the machine-operator allowlist, and database backup and restore. It
supports the logging and monitoring controls in the
[Statement of Applicability](compliance/SOA.md) (8.15, 8.16). It does not make
an installation certified or compliant.

Business activity (invoices, quotes, deals, settings) stays in `audit_log`,
written by `writeAudit` in `lib/audit.ts`. That feed is best effort by design.
Security events are not.

## Schema

The table was created by `20261115100000_break_glass.sql` for one workflow and
is generalised in place by `20261116090000_security_events.sql`. Column names
are kept from the first migration.

| Column | Meaning |
| --- | --- |
| `id` | Primary key. |
| `org_id` | Workspace. Null for account-level and host-level events. |
| `source` | Event category: `auth`, `mfa`, `role`, `operator`, `backup`, `update`, `data_access`, `break_glass`, `guardrail`. |
| `event` | Action in lower snake case, for example `sign_in_failed`. |
| `outcome` | `success`, `failure` or `denied` (break-glass rows keep `granted`, `reviewed`, `updated`). |
| `actor_id` | The account that acted, when the database knows it. Null for a failed sign-in and for host actions. |
| `target_type`, `target_id` | What the event is about, for example `user` and the account id. |
| `meta` | Structured context, at most 2000 characters. |
| `ip` | Network prefix only: `/24` for IPv4, `/48` for IPv6. |
| `user_agent` | Client user agent, at most 300 characters. |
| `created_at` | Database server time, stored in UTC. |

`source = 'update'` is reserved for installer and update actions; nothing
writes it yet. `source = 'data_access'` holds the access log for reads of
personal data, described in [DATA_ACCESS_LOG.md](DATA_ACCESS_LOG.md). Those
rows have their own view and are left out of the security event view.

## Events

| Source | Event | Recorded by |
| --- | --- | --- |
| `auth` | `sign_in` | Trigger on the sign-in service's session table. |
| `auth` | `sign_in_failed`, `lockout` | The native sign-in gateway (`obserp/internal/bundle/auth_ratelimit.go`). A lockout is recorded once per 15-minute window. |
| `mfa` | `step_up` | Trigger on the session table, when a session reaches the second assurance level. |
| `mfa` | `factor_enrolled`, `factor_removed` | Trigger on the factor table. A factor counts once it is verified. |
| `mfa` | `verify_failed`, `lockout` | Native verification gateway through the administrator-only `record_mfa_attempt` command. No verification code is stored. |
| `guardrail` | `tool_deny`, `tool_confirm`, `tool_confirmed`, `tool_flag` | Guardrail audit trigger, in the same transaction. Memory confirmation and its event commit together. |
| `guardrail` | `rate_limited` | Shared request limiter, once per refused window; local agent backpressure, once per refusal. |
| `role` | `member_added`, `member_removed` | Trigger on `memberships`. |
| `role` | `roles_changed` | `public.set_member_roles`, in the same transaction as the change. |
| `role` | `member_deactivated`, `member_reactivated` | `public.set_member_active`, in the same transaction as the change. |
| `role` | `ownership_transferred` | `public.transfer_workspace_ownership`, in the same transaction as the change. |
| `operator` | `operator_granted`, `operator_revoked` | The native server at start, when the allowlist takes effect. One event per account added or removed. |
| `operator` | `access_denied` | The backup routes, when an owner or admin without operator authority tries an export or restore. |
| `backup` | `export`, `restore` | `lib/install/local-backup-run.ts`. One event per authorised attempt, with its outcome. |
| `break_glass` | `break_glass_*` | The break-glass commands (unchanged). |

An owner reset of a member's two-step verification appears as `factor_removed`
for that account. The owner who did it is in `audit_log` (`mfa_reset`).

## What is never stored

- Passwords, one-time codes, factor secrets, tokens, cookies and API keys. The
  writers do not pass them. As a second barrier, `private.redact_security_metadata`
  replaces any value under a secret-looking key and any token-shaped string
  before the row is written. `lib/security-events.ts` applies the same rule
  before the request leaves the server.
- Full client addresses. `private.mask_ip` keeps the network prefix only.
- The identifier typed into a failed sign-in. It is used to find the account
  and then discarded. An unknown identifier leaves no identity in the event.
- Dump contents, file paths and database credentials. A backup event holds the
  dump size and its SHA-256 digest.

## Append-only protection

- Row level security is enabled and forced. API roles hold `SELECT` only.
- No API role can insert. Every row comes from a database trigger or a
  `SECURITY DEFINER` function, and `public.record_security_event` accepts only
  the `operator`, `backup` and `update` sources, so a session cannot forge a
  sign-in or role event. The actor is always the caller.
- A trigger refuses every direct `UPDATE`, `DELETE` and `TRUNCATE`, for every
  role including the database owner. It lets through only the table's own
  foreign-key actions (removing a workspace removes its events; removing an
  account clears `actor_id`) and the retention function below.

A database superuser can still disable a trigger. A per-workspace hash chain,
which would make that visible, is not implemented.

## Write path

| Writer | If the write fails |
| --- | --- |
| Membership and role triggers | The membership or role change fails with it. |
| Session and factor triggers | The sign-in continues and PostgreSQL logs a warning. A recording fault must not lock every account out. |
| `recordSecurityEvent` (backup, operator gate) | Tried twice. In tests it throws. In production the event is appended to `security-events.fallback.jsonl` beside the database directory and an error is logged. If that also fails, the request fails: an export that cannot be recorded is not sent. |
| Native sign-in gateway | Tried twice, then appended to the same fallback file without any identifier or address. |
| AI guardrail audit and shared request limiter | The required transaction fails. The app withholds the AI response or returns an unavailable response. Memory confirmation rolls back with its audit event. |
| Operator allowlist report | Idempotent. A failed report is repeated at the next start. |

The fallback file is not imported automatically. An administrator reviews it
after a database outage.

## Who can read

Owners and admins read events of their own workspace, and account-level events
(sign-in, two-step verification, operator changes) whose actor or target is a
member of a workspace they own or administer. Members read nothing, including
their own events. Break-glass rows keep their earlier rule (owner or admin who
also holds the records module) and are reviewed in Records.

Events linked to no account, such as a failed sign-in for an unknown identifier
or a lockout of a network address, are visible to the database administrator
only:

```sql
select created_at, event, outcome, ip, meta
from public.security_events
where org_id is null and actor_id is null and target_id is null
order by created_at desc
limit 100;
```

The view is at **Settings → Security events** (`/settings/security-events`). It
filters by type and outcome, shows the latest 200 events, and warns when three
or more sign-in lockouts are visible within 15 minutes.

## Retention

Events are kept for 730 days by default. `public.purge_security_events(p_keep_days)`
removes older rows and refuses a period shorter than 365 days. Only the database
administrator can run it, by hand or from a scheduler; nothing schedules it
automatically.

## Limits

- Sign-in and two-step events need triggers on the sign-in service's tables.
  The bundled installation and the local development stack allow this. A
  managed database that refuses such triggers applies the migration with a
  warning and records no sign-in or two-step events.
- Failed sign-ins and lockouts are recorded by the native sign-in gateway
  only. A deployment that uses a hosted sign-in service must read those from
  that service's own logs.
- Installer and update actions are not recorded yet.
- The lockout limiter and its "once per window" rule are per process and reset
  on restart.

## Tests

- `db/tests/security_events.sql` (pgTAP): schema, privileges, append-only
  for every role, read rules, one event per sign-in, step-up, factor
  enrollment and removal, member and role change, failed sign-in, lockout,
  operator change, backup export and restore, and no fake secret in any row.
- `lib/security-events.test.ts` and `lib/install/local-backup-run.test.ts`
  (Vitest): redaction, retry, failure in tests, the production fallback file,
  and one event per backup export, restore and operator refusal.
- `obserp/internal/bundle/security_events_test.go` (Go): one event per
  failed sign-in, one per lockout window, no password or token in an event,
  and statements that untrusted input cannot break.
