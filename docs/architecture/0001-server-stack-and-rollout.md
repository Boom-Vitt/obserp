# ADR 0001: Incremental server stack and rollout

- Date: 2026-11-13.
- Status: Superseded in part on 2026-11-18 by the owner's no-Redis self-hosted decision (#749). The retained stack below stands; every proposed addition is rejected or deferred, and no work package is open.
- Tracking: #655, replaced by #749.
- Scope of this slice: architecture decisions and rollout criteria. No dependency, runtime, database, installer, or deployment change is made here.

## 2026-11-18 owner reconciliation

The "Accepted direction" status of 2026-11-13 was set by an agent run without a recorded owner sign-off. It conflicted with the owner's earlier decisions on #213 and #214 (2026-11-11): idempotency stays in PostgreSQL, no Redis for self-hosted installs, and no new bundled service. obserp has no hosted service, so every server install is self-hosted. Each addition also lacked a measured need. The owner's decision on #749 settles each item:

| Item | Final decision |
| --- | --- |
| PostgreSQL, Supabase (PostgREST, RLS, SQL migrations) and Supabase GoTrue | Confirmed. They remain the database, data API and identity authority. |
| Native Go desktop supervisor and headless CLI | Confirmed. Go supervises services and owns bundle, cutover and CLI work; it does not hold ERP business rules (experimental Go ERP port retired under #747). |
| Valkey and BullMQ | Rejected. Background work stays on PostgreSQL-native queues: the SQL outbox claims, lease tokens, retry state and stable event IDs, and the database idempotency contract. |
| Drizzle ORM pilot | Rejected. Keep request-bound Supabase clients, RPC commands and `db/migrations` as the only schema history. |
| Bun/Hono worker service | Rejected. Jobs stay in the native Go/local ERP runtime behind the existing cron/RPC contract. |
| OpenTelemetry, Prometheus and Grafana | Rejected. No observability stack is bundled; keep the existing private logs and health checks. |
| Server Compose/Coolify template, Dokploy guide | Deferred. Not accepted and no work package is open; the native and headless paths stay the supported deployments. |
| Keycloak guide | Deferred. The existing [workspace OIDC](../OIDC_SSO.md) boundary already accepts an operator-registered provider; no Keycloak-specific work is open. |
| Better Auth | Rejected (unchanged). |
| tRPC, Rust, general Valkey caching | Deferred (unchanged). Reopen only with a measured need. |

The rest of this ADR is the 2026-11-13 analysis. Its constraints for the rejected packages are kept as the gates any future proposal must meet; they authorize no work. Reopening a rejected item needs a new owner decision recorded in a superseding ADR.

## Context and verified baseline

The application is Next.js 16 / React 19 on Node, with TypeScript and Supabase clients, as declared in [package.json](../../package.json) and [pnpm-lock.yaml](../../pnpm-lock.yaml). A transitive dependency or package override is not an adopted application runtime. Drizzle, Bun services, Valkey, BullMQ, and an observability deployment were proposed additions, not claims about the installed product; they were rejected on 2026-11-18.

Request-bound `erpcore` connections carry the user's session to PostgreSQL. Shared authorization in [`obserp/internal/erpcore/auth.go`](../../obserp/internal/erpcore/auth.go), database RLS and SQL commands govern business access. [SQL migrations](../../db/migrations/) remain the schema history. Financial writes must retain their existing database transactions and integer satang representation.

Outbound delivery already uses PostgreSQL claims, lease tokens, retry state and stable event IDs, while [`obserp/internal/bundle/cron.go`](../../obserp/internal/bundle/cron.go) schedules delivery under workspace access checks. These mechanisms are the starting point, not disposable queue scaffolding.

The [native architecture](../obserp/ARCHITECTURE_LOCAL.md) and [deployment runbook](../obserp/BUNDLE.md) describe the Go desktop supervisor, separate headless CLI, portable Node and database services. [Workspace OIDC](../OIDC_SSO.md) already supports an operator-registered provider on web deployments, with existing membership and MFA checks. It does not currently support native desktop callbacks or mandatory SSO.

## Decisions per item (2026-11-13, superseded where marked)

| Item | Decision | Boundary and reason |
| --- | --- | --- |
| PostgreSQL and Supabase | Keep | Preserve existing SQL commands, RLS, Auth, PostgREST and portable installs. No database replacement. |
| Drizzle ORM | Rejected 2026-11-18 (was: accept incrementally for new server TypeScript data access) | Start with a narrow read path. Existing Supabase clients and RPC writes remain. Schema declarations must agree with SQL migrations. |
| Bun and Hono | Rejected 2026-11-18 (was: accept for a separately deployed server background service) | Keep Next.js on its supported Node runtime and keep its public API boundary. Extract one job handler before considering more services. |
| tRPC | Defer | No demonstrated client requirement justifies another RPC contract. Use Hono's typed HTTP client when needed, with runtime validation at network boundaries. |
| Go | Keep desktop supervision and headless CLI | Reuse native lifecycle and packaging. Do not duplicate ERP business rules in Go. |
| Rust | Defer | Require a measured hot path, baseline, and a packaging comparison before adding a language or native artifact. |
| Valkey and BullMQ | Rejected 2026-11-18 (was: accept for optional server jobs); PostgreSQL-native queues instead | Use a private, install-owned queue for OCR, report delivery, reminders and ingestion as each handler is migrated. Desktop gains no queue daemon. |
| Valkey caching | Defer general ERP caching | No cache-aside layer without a measured need and tenant isolation, invalidation and retention tests. Queue acceptance does not authorize caching business records. |
| Supabase GoTrue | Keep | Retain sessions, account recovery, MFA and supported login flows. Do not migrate identities or assume a provider's availability from SDK support alone. |
| Keycloak | Deferred 2026-11-18 (was: accept as an optional enterprise OIDC integration) | Use the existing workspace OIDC boundary. It is not a second session authority, automatic provisioning, or a required desktop service. |
| Better Auth | Do not adopt | A second identity/session system adds migration and recovery risk without a demonstrated gap. |
| Docker Compose and Coolify | Deferred 2026-11-18 (was: accept for optional server deployment) | One canonical Compose definition and a thin Coolify template. Keep desktop native and the existing headless path available. |
| Dokploy | Deferred 2026-11-18 (was: document as an alternative only) | Reuse the same Compose contract; no second deployment implementation or dependency. |
| OpenTelemetry | Rejected 2026-11-18 (was: accept for Next.js, Go supervisor and new services) | Explicit install-owned export, bounded overhead and sanitized attributes. Desktop instrumentation and exporters remain off by default. |
| Prometheus and Grafana | Rejected 2026-11-18 (was: accept for an optional server observability profile) | Keep metrics and dashboards inside the install. No hosted analytics, external collector, or mobile telemetry. |

## Data access and identity constraints

Drizzle supplies typed SQL, not automatic propagation of a Supabase browser session. A direct connection must use a restricted database role and transaction-local, verified identity and workspace context compatible with existing policies. Never use a table owner, superuser or a role with RLS bypass for ordinary user queries. Do not trust a workspace ID supplied by a client. Test denied access with absent identity, another workspace, revoked membership and insufficient MFA, including pooled-connection reuse. Keep the Supabase path until those checks pass. See the [Drizzle RLS documentation](https://orm.drizzle.team/docs/rls).

Keep `db/migrations` as the sole applied migration history. Review Drizzle schema drift against it in CI; translate any generated proposal into a reviewed, fresh-timestamp SQL migration. Do not run schema push against an install or generate a competing migration history. Rollback switches the new query path off; additive schema must remain compatible with the old application. A destructive schema rollback is not an automatic recovery procedure.

GoTrue remains responsible for identity validation. The optional Keycloak work must verify issuer, discovery, PKCE, nonce, callback allowlists, existing membership, live MFA and owner recovery through the current OIDC integration. It must not change role assignment or silently make SSO mandatory. Test with a synthetic provider before documenting live compatibility. Desktop SSO remains outside this decision's implementation scope.

## Service, queue and delivery constraints

Hono supports a [Bun runtime](https://hono.dev/docs/getting-started/bun). This is not evidence that the current Node-specific ERP handlers or BullMQ work unchanged under Bun. Pin the chosen versions and test SQL drivers, cancellation, crypto, queue reconnects and graceful shutdown before rollout. Keep a Node worker fallback if the Bun compatibility gate fails. No runtime change is required for the current Next.js app.

Next.js remains the authenticated entry point. A private worker receives bounded commands with validated identifiers and install-local service authentication. It reloads authoritative workspace/job state and checks permission at execution time. The worker is not a public replacement API for mobile or browsers.

PostgreSQL remains the source of truth for job intent, authorization and completion. Publish a queue reference only after the business transaction commits, using a replayable outbox. Queue payloads contain identifiers, not documents, prompts, report contents, bearer tokens or personal data. Validate payload versions and recheck access before reading data or performing an effect.

Preserve the existing lease token and idempotency contract. Delivery is at least once; do not claim exactly-once external effects. Use a stable database job/event ID, bounded retries and backoff, a failed-job review path, and reconciliation after a lost acknowledgement. One dispatcher owns an occurrence during cutover. Queue loss must be recoverable from pending database intent without duplicating a completed action.

BullMQ [compatibility guidance](https://docs.bullmq.io/guide/redis-tm-compatibility/) is not proof of every Valkey/Bun version combination. Gate the pinned combination with enqueue, delayed retry, reconnect, persistence recovery, stalled-job and concurrent-worker tests. Follow [production guidance](https://docs.bullmq.io/guide/going-to-production) for persistence and `noeviction`. Isolate queue storage from any future evictable cache, set resource limits, and restrict network access and credentials. Queue failure must not bypass authorization or silently switch dispatchers.

The chosen desktop execution model keeps dispatch inside the ERP process, backed by durable PostgreSQL intent. Retain the existing cron/RPC invocation contract; this ADR adds no automatic desktop scheduling. Disabling the server worker restores the previous invocation path only after draining or reconciling leases. Never run both against the same occurrence without a shared claim gate.

## Deployment and observability constraints

Server Compose must define private networks, persistent database/attachment/queue volumes, health checks, restart behavior, non-public backend ports and externally supplied secrets. Expose only the authorized ERP HTTPS entry point over the private network. Mobile continues through that entry point over Tailscale. No relay, cloud backend, or third-party service receives ERP data as part of this change.

The Coolify template must consume that Compose definition rather than fork it. Its [Compose documentation](https://coolify.io/docs/applications/builds/docker-compose) describes configuration support, not a tested obserp deployment. Document backup, restore, version-pinned upgrades and rollback before enabling a new profile. Never mount or import an existing desktop profile automatically. Operators retain the current native/headless path; no Docker requirement reaches desktop packaging.

Use the [Next.js instrumentation entry point](https://nextjs.org/docs/app/guides/open-telemetry) and runtime-appropriate OpenTelemetry SDKs. Export only to an explicitly configured, install-owned endpoint. A missing or failed exporter must not prevent startup or block a business request. Do not accept arbitrary export targets from users or propagate untrusted baggage to job payloads.

Allowlist low-cardinality service, route-template, status and duration fields. Exclude SQL parameters, URLs with query strings, headers, cookies, identifiers for people or workspaces, document contents, prompts and raw error text. Test with synthetic sentinel data and inspect the exported output, following [OpenTelemetry sensitive-data guidance](https://opentelemetry.io/docs/security/handling-sensitive-data/). Sanitizing the collector alone does not protect application-side logs or buffers.

Prometheus stores metrics; Grafana displays them. Neither supplies persistent trace storage. The first server profile provides metrics and bounded install-local trace inspection; durable trace storage requires a separate retention and capacity decision. Starter dashboards cover request rate/errors/duration, worker retry/failure counts, queue age and supervisor service health. Set sampling, batch, timeout, memory and retention limits. Disable Grafana external analytics/update checks and external data sources. Keep dashboards and scrape endpoints private. Test disabled mode for zero exports and exporter failure for bounded overhead. Do not add an SDK to Flutter.

## Rollout order, risks and rollback gates

Superseded 2026-11-18: packages 1, 3, 4 and 6 are rejected and packages 2 and 5 are deferred, so none is open. The table records the gates a future proposal would have to meet. Retained components need regression coverage, not replacement issues. Rows are specifications, not claims that work has shipped or that issues have been opened.

| Order / work package | Dependency | Risk and required acceptance evidence | Rollback |
| --- | --- | --- | --- |
| 1. Drizzle read pilot | Existing SQL migrations and authorization | Add one typed server read and drift check. CI proves same output as the Supabase path, denied cross-workspace access, revoked membership, MFA enforcement, pooled-context cleanup, and unchanged RPC financial writes. | Disable the pilot; keep compatible SQL and the previous read path. |
| 2. Server Compose, Coolify template and Dokploy guide | Existing headless contract | CI boots a disposable synthetic install, checks health and private ports, persists attachments/database across restart, and restores a backup into a second disposable profile. Secrets must be injected, never committed or baked into images. | Stop only the new profile; restore the tested image/config and compatible volumes from backup if needed. Never overwrite a desktop profile. |
| 3. Private Bun/Hono service | Package 2; package 1 only if direct SQL is used | One bounded job handler with typed HTTP contract, runtime validation, authenticated private ingress, cancellation and graceful shutdown. Test the pinned Bun/dependency combination and identical behavior on the Node fallback. | Disable service dispatch and retain the existing in-process handler. |
| 4. Server Valkey/BullMQ dispatcher | Packages 2 and 3 | Start with one scheduled-report occurrence. Prove commit-before-enqueue, replay after queue loss, stable idempotency, access revocation, retry/backoff, lease expiry, worker crash and lost acknowledgement. Then migrate reminders, OCR and ingestion one at a time. | Pause enqueue, drain/reconcile database leases, then restore the existing dispatcher. Never reset business tables or queue state blindly. |
| 5. Optional Keycloak OIDC guide and contract tests | Existing GoTrue OIDC web flow; package 2 for the disposable integration test | Synthetic-provider tests prove issuer/callback rejection, disabled provider refusal, existing-membership restriction, MFA and owner recovery. Verify a disposable Keycloak deployment without real identities. No automatic account migration. | Disable the workspace OIDC binding and retain existing login/recovery. Assess session revocation separately; disabling the binding does not revoke sessions. |
| 6. OpenTelemetry SDKs and private Prometheus/Grafana profile | Package 2; instrument package 3 when present | Add Next.js and Go lifecycle instrumentation, local collector configuration and starter dashboards. CI proves no exports in disabled mode, sentinel redaction, private targets, bounded failure/shutdown, metrics visibility and cross-service trace context without personal data. | Disable instrumentation/export and the optional profile; business startup and existing logs continue. |

Order is incremental. The OIDC package may proceed independently after the deployment test harness exists. Observability can begin on the existing app before queue cutover; baseline its overhead before enabling it on an install. No accepted addition authorizes a bulk rewrite or a change to a real install in this PR.

## Tracking and completion boundary

#655 asked for one `status:ready-to-fix` issue per accepted item. #749 replaced it, and the 2026-11-18 decision accepts no addition, so no follow-up issue is opened. The decision is also recorded in the project's decisions log. Runtime adoption of any listed item requires a new owner decision and a separately reviewed change.

The documentation link test runs with `node --test .github/scripts/docs-links.test.mjs` and in existing CI. It checks source references, not runtime compatibility, deployment health, or security acceptance of the proposed stack. Container, SQL, and installer execution belongs to isolated CI or a separately authorized test environment, not an existing install.
