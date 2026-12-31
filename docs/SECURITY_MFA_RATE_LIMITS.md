# Database MFA and native password-login limits

The forward migration `20261111090000_org_membership_mfa.sql` makes the
member, staff and finance helpers enforce the application's MFA rule:

- A recognized `aal2` session can proceed with its existing live membership/role.
- A recognized `aal1` session can proceed only without a live verified factor
  in `auth.mfa_factors`. Unverified enrollment does not require step-up.
- Missing/unknown assurance or missing membership is denied. Enrollment changes
  are read from the database rather than cached JWT/user metadata.

Since 2026-11-12 the application additionally requires every account to set up
a second factor before using the workspace (see `docs/obserp/TOTP.md`).
The database rule below is unchanged.

This matches `assuranceState` in `lib/auth.ts` and `mfaStep` in
`lib/auth/totp.ts`. Users without enrolled MFA retain normal AAL1 login and
first-owner setup. Function signatures, definer search paths and ACLs are
preserved. Only a human database administrator applies the migration and runs
`db/tests/membership_mfa.sql` against an isolated database. The Vitest
source contract runs in `pnpm test`; it does not prove deployed RLS enforcement.
Older SQL fixtures must supply a recognized `aal` when emulating real sessions.

All four callers share `private.session_assurance_allowed()`, defined before
the organization helpers in `20261111090000`. Its only non-request exception
requires both the database session identity (`postgres` or the native migration
owner `boombignose`) and PostgreSQL's selected role (`none` or one of those same
administrators). `SET ROLE authenticated` or `anon` never qualifies, even when
the underlying login is postgres. Authenticator/native REST logins also never
qualify. The check does not trust JWT roles, missing claims or `current_user`,
which changes to the function owner inside `SECURITY DEFINER`. See
[PostgreSQL 15 session identity](https://www.postgresql.org/docs/15/functions-info.html#FUNCTIONS-INFO-SESSION-TABLE).

This preserves administrator-run seeds/migrations while retaining fail-closed
API behavior. `seed.sql` supplies a synthetic actor/role without an AAL for the
business-profile and invoice commands; it does not select an API database role.
The exception exempts only assurance: org membership and staff/finance predicates
still apply, so an administrator context without an actor gets no fabricated
membership. Only the still-unapplied `20261111*` migration files were amended.

CI evidence: [main run 42867821935](https://github.com/Boom-Vitt/obserp/actions/runs/42867821935)
failed at the duplicate `20261110120000` journal key, already fixed by the rename
below. [PR172 run 42872252631](https://github.com/Boom-Vitt/obserp/actions/runs/42872252631)
passed migrations but failed during the initial automatic seed with
`Only staff may edit business profile`. `supabase start` seeds before the
workflow's later `db reset --no-seed`, so skipping that later seed cannot fix it.
The core-flow job now runs `mfa_trusted_context.sql`, `membership_mfa.sql` and
`profile_mfa.sql` after its isolated reset, before building or browser flows.
The first fixture exercises the exact seed RPC, a verified factor, postgres
`SET ROLE authenticated`/`anon`, missing/invalid claims, and valid AAL2. Run
these only as an administrator in an isolated database, for example:

```sh
pnpm exec supabase test db --workdir .local-stack \
  "$PWD/db/tests/mfa_trusted_context.sql" \
  "$PWD/db/tests/membership_mfa.sql" \
  "$PWD/db/tests/profile_mfa.sql"
```

The follow-up `20261111100010_profile_session_assurance.sql` adds the same
live-factor assurance rule to profiles through one restrictive policy. Existing
own-profile updates and own/shared-workspace profile reads retain their scope.
The private session helper does not require workspace membership, so an AAL1
user without enrolled MFA can still read and set a profile during onboarding.
An administrator can validate these cases with `db/tests/profile_mfa.sql`.

The merged profile preference migration is renamed, with unchanged SQL, to
`20261110120100_profile_display_mode.sql` to avoid the duplicate
`20261110120000` version in migration history. Native startup journals complete
filenames, so an installation that recorded the old profile filename safely
replays its idempotent column, constraint, comment and grant under the new name.
For a hosted database that already recorded the ambiguous `20261110120000`
version, an administrator must inspect the actual schema and migration history
and reconcile which migration ran before applying this sequence. Do not infer
that both migrations were applied or automate a migration-history repair.

## Native identity and proxy deployment

Bundled Next starts with the fixed `packaging/native-auth-ingress.cjs` preload.
It strips incoming client-IP and forwarding headers at the Node socket boundary
for `/auth/local/`, then stamps the peer IP and a server-only process credential.
The Next relay validates this identity, constructs clean upstream headers, and
sends it to the loopback Go gateway. The gateway accepts the handoff only from
a loopback peer with the matching process credential, strips the credential and
all forwarded identities, and sets `X-BBN-Client-IP` itself. Direct gateway
requests use their socket peer. Auth is configured with
`GOTRUE_RATE_LIMIT_HEADER=X-BBN-Client-IP`.

Native Tailscale mobile login needs **no new environment setting**. At startup,
the launcher checks live, private Serve state against the configured public
origin and this exact loopback ERP backend. Only that verified mapping enables
trust of Serve's single-IP `X-Forwarded-For`. Discovery is read-only, bounded by
CLI timeouts, and rejects offline, mismatched, ambiguous and Funnel mappings.
Trust is discovered at native process launch. If discovery is unavailable, the
socket-peer fallback remains in effect until normal restart/re-evaluation.
For example, `https://host.tailnet.ts.net → 127.0.0.1:3100` qualifies for the
3100 ERP even with an unrelated `:8443 → 127.0.0.1:8765` mapping. The latter
qualifies only for a separately configured ERP on 8765 with the 8443 origin.
The Flutter companion opens the paired origin's ordinary `/login` in its WebView;
pairing credentials do not replace account login or MFA.

Tailscale Serve **replaces**, rather than appends to, `X-Forwarded-For` with the
connection's real tailnet IP. After sanitization and the authenticated Next hop,
each IPv4/IPv6 source IP has its own gateway bucket; phones are not pooled into
127.0.0.1. Multiple accounts on one device/source IP share its 50-failure bucket,
and an account's 5-failure bucket spans IPs. Source ports and the HTTPS listener
port are not part of the key. See the [Tailscale proxy implementation](https://github.com/tailscale/tailscale/blob/main/ipn/ipnlocal/serve.go).

Other loopback reverse proxies can explicitly opt in with
`OBSERP_AUTH_TRUST_PROXY=loopback` only if they enforce the same single-IP
replacement contract. Lists or invalid IPs fail closed. Unverified forwarding
headers are discarded; the socket peer is the conservative fallback. Direct
Next listeners behind other peers never trust forwarding headers.
Keep the Next listener and Auth/API/REST ports
bound to loopback; expose only the configured HTTPS front door. This protects
against remote header spoofing, not a hostile local OS account or stolen process
credentials. A stale/unprepared native Next bundle returns 503 for Auth until it
includes the ingress shim and is launched with the matching credential.

## Failed-password limits

The Go Auth gateway admits at most **5 failed password logins per account** and
**50 per IP** in a fixed **15-minute** window. It checks limits before password
verification, reserves in-flight slots, and counts credential rejection statuses
(400, 401, 403, 422). Transport/server errors and Auth's own 429 do not increment
failure counts. Successful login clears account and IP failure counts. Locked
attempts receive a generic HTTP 429 and an integer `Retry-After` in seconds;
Next preserves a bounded numeric retry delay while hiding upstream diagnostics.
Refresh operations retain the Auth server's configured limits. Factor verification also uses the gateway failure limit described below.

Keys are hashed, expired idle buckets are reclaimed, and the combined account/IP
table is limited to **10,000 buckets**. At capacity, admission fails closed for
15 minutes rather than evicting active lockouts. State belongs to the single
native gateway process and resets on restart; this is not a distributed limiter.
No passwords or account identifiers are logged by this limiter. The raw Auth
port is private: GoTrue skips its header-based limiter when called without that
header, so it must never be exposed as an alternate browser ingress.

Administrator validation should cover permitted AAL1 without enrollment,
denied AAL1 with verified factors, permitted AAL2 with the actual least-privilege
deployment identities, and distinct remote client IPs through the configured
front door. AI/API database identities remain read-only; database grants/RLS
and administrator-managed credentials enforce that boundary.

## One-time verification code limits

The native gateway applies the same 5-failure account and 50-failure IP windows to `POST /auth/v1/factors/<factor-id>/verify`. The account key is the factor identifier, hashed before storage. Challenges do not reset a failed-verification window. Only a successful verification clears it. In-flight attempts reserve slots, and a full table fails closed.

Verification refusals and first-window lockouts are recorded through the native-only `record_mfa_attempt` command. It resolves a factor to its account without storing the factor identifier or verification code. The existing private security-event fallback retains failures to write the database trail. Responses use HTTP 429 with `code: "rate_limited"`, a numeric `retryAfterSeconds`, and `Retry-After`; the Next relay preserves that shape.

## Passkey sign-in limits

Passkey sign-in (see `docs/obserp/TOTP.md`) adds two unauthenticated Auth endpoints. `POST /auth/v1/passkeys/authentication/options` uses the Auth server's own limiter, `GOTRUE_RATE_LIMIT_PASSKEY`: by default a burst of 30 requests per client IP, refilled at 30 per five minutes. It is keyed by `X-BBN-Client-IP` like the other Auth limits, so it is active in the desktop bundle and inactive on a local development stack that sets no rate-limit header. The login screen spends one request per page view for passkey autofill, one per button press, and at most two more after an unknown passkey.

`POST /auth/v1/passkeys/authentication/verify` has no limiter of its own and the gateway adds none. Each call consumes a single-use challenge from the limited endpoint above, so verification attempts are bounded by it, and an assertion cannot be guessed the way a password or a six-digit code can. The gateway's failed-password and one-time-code windows are unchanged and do not count passkey attempts. A refused passkey sign-in is not written to the security-event trail; the Auth server records a successful one as a `login` audit entry with its `passkey_id`. A 429 reaches the browser through the Next relay in the existing generic shape.

Registration, listing, renaming and removal need a signed-in session (`aal2` once the account has a second factor) and are capped by the server at 10 sign-in passkeys per account.

Email confirmation and authorization-code callbacks use the shared PostgreSQL OAuth admission limit before exchange. API and AI request limits are also shared across app processes. See [Security guardrails](SECURITY_GUARDRAILS.md).
