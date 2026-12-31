# Enterprise zero-Docker infrastructure

- Date: 2026-12-02.
- Origin: Wave 2, Track A plan. Owner sign-off is not recorded in this document.
- Delivered here are the zero-Docker policy test, native supervision and database listener wiring, and operator manifests in the [native deployment guide](../../deploy/enterprise-native/README.md).

## Summary

- obserp ships native binaries only. The last container artifact (the vLLM build file and its Compose profile under `packaging/inference`) is removed. [`TestZeroDockerPolicy`](../../obserp/internal/bundle/zero_docker_test.go) fails if a `Dockerfile*`, `*.dockerfile`, `Containerfile*`, `docker-compose*.y(a)ml` or `compose*.y(a)ml` file appears anywhere in the repository. Files git ignores, such as scratch exports, do not count.
- Servers run `obserpd` under systemd (Linux) or launchd (macOS). systemd provides the isolation a container runtime would (namespaces, seccomp, cgroup v2 limits, a dynamic unprivileged user), with no root container daemon to secure.
- PostgreSQL runs as a three-node Patroni cluster with synchronous replication and watchdog fencing. PgBouncer sits on each application node's loopback in transaction pooling mode, and pgBackRest archives WAL continuously to S3 under Object Lock (WORM).
- Metrics (OTLP to VictoriaMetrics or Prometheus) and the compliance audit trail (RFC 5424 over RFC 5425 mutual TLS to an IHE ATNA audit record repository) are separate streams that never share a pipeline.
- The AI harness follows 2024–2026 lab research where obserp implements it, and the gaps are named: no reranker, no bi-temporal memory, and a CaMeL-style taint gate rather than CaMeL's full interpreter.

## 1. Decision, and how it relates to ADR 0001

[ADR 0001](0001-server-stack-and-rollout.md) (owner reconciliation of 2026-11-18, #749) left a server Compose/Coolify template *deferred* and kept "the native and headless paths" as the supported deployments. This document makes that permanent: the native path is the only one, and a test enforces it.

The same reconciliation *rejected* bundling OpenTelemetry, Prometheus or Grafana: "No observability stack is bundled." Nothing here bundles one. obserp gains no telemetry dependency, and `obserpd` exports nothing new. The collector and rsyslog files are operator-side references for sites that already run those systems. Shipping any of them inside obserp still needs a superseding ADR.

Why no containers:

1. **One artifact to secure.** obserp's product is a static Go daemon ([`cmd/obserpd`](../../obserp/cmd/obserpd/main.go)) plus a bundled PostgreSQL. An image adds a base OS layer to patch, scan and attest for no product benefit. This is the supply-chain risk named by OWASP LLM03 and ASI04.
2. **Equal isolation without a daemon.** systemd's sandboxing (section 3.2) covers namespaces, system call filtering and cgroup v2 limits per service, with no root container daemon or socket.
3. **Data residency.** Everything runs on hosts the customer controls, and backups can stay in Thailand (`ap-southeast-7`) or on-premises object storage, which supports PDPA obligations.

## 2. Topology

```text
browsers, mobile ──TCP 443, L4 pass-through──► obserpd nodes (obserpd :8443, PQ-TLS 1.3)
                                                 │ PgBouncer 127.0.0.1:6432, transaction pooling
                                                 ▼ TLS 1.3, verify-full
                                     pg-primary VIP :5432 ── Patroni pg1/pg2/pg3 + etcd x3
                                                 │ pgBackRest: WAL archive + backups
                                                 ▼
                                     S3 bucket with Object Lock (COMPLIANCE)
metrics: otelcol-contrib ──OTLP/HTTP, TLS──► VictoriaMetrics (or Prometheus)
audit:   rsyslog ──RFC 5424 over RFC 5425 mTLS, TCP 6514──► ARR / SIEM
```

The load balancer passes TCP through rather than terminating TLS, so the post-quantum key exchange runs end to end between client and `obserpd`. PgBouncer is local to each `obserpd` node because `obserpd` refuses non-loopback PostgreSQL hosts (`openLoopbackPool` in [`cmd/obserpd/main.go`](../../obserp/cmd/obserpd/main.go)).

## 3. Process supervision without containers

### 3.1 Readiness: `sd_notify` in pure Go

[`bundle.NotifyReady` and `bundle.NotifyStopping`](../../obserp/internal/bundle/sdnotify.go) send `READY=1` and `STOPPING=1` datagrams over `AF_UNIX`/`SOCK_DGRAM` to `$NOTIFY_SOCKET`, using only the standard library:

- No-op when `NOTIFY_SOCKET` is unset, which covers desktop, launchd and tests.
- Accepts an absolute path or an abstract name (`@…`; Go maps a leading `@` to the abstract namespace on Linux). Anything else is an error, never a silent skip.
- Applies a 2-second write deadline, so a stalled service manager cannot hang startup or shutdown.

[The tests](../../obserp/internal/bundle/sdnotify_test.go) bind a real `unixgram` socket in a short temporary directory (macOS caps `sun_path` at 104 bytes), read both datagrams back, and check the no-op and error paths.

`Type=notify` lets systemd order dependants after daemon initialization. The daemon reports ready after its database, routes and TLS listener are initialized. It adopts one Linux listening TCP descriptor from `obserpd.socket` when `LISTEN_PID` matches. The socket unit can queue new TCP connections during a daemon restart. Existing HTTP and WebSocket connections must reconnect.

### 3.2 systemd in place of a container runtime

| Container concern | [`obserpd.service`](../../deploy/enterprise-native/systemd/obserpd.service) |
| --- | --- |
| Unprivileged identity | `DynamicUser=yes` with an empty `CapabilityBoundingSet=`, `NoNewPrivileges=yes` |
| Read-only root file system | `ProtectSystem=strict`, `ProtectHome=yes`, `PrivateTmp=yes`, `PrivateDevices=yes`; writable only `StateDirectory=obserp` and `RuntimeDirectory=obserp` (both 0700, `UMask=0077`) |
| Kernel attack surface | `ProtectKernelTunables`, `ProtectKernelModules`, `ProtectKernelLogs`, `ProtectControlGroups`, `ProtectClock`, `ProtectHostname`, `RestrictNamespaces`, `LockPersonality`, `RestrictRealtime` |
| seccomp profile | `SystemCallFilter=@system-service`, `SystemCallErrorNumber=EPERM`, `SystemCallArchitectures=native`, `RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK` |
| cgroup v2 limits | `MemoryHigh=2G`, `MemoryMax=3G`, `CPUQuota=400%`, `TasksMax=512` |
| Secrets | TLS key and `pgpass` arrive through `LoadCredential=` (`%d/…`), so the dynamic user never reads `/etc/obserp`; site settings come from a root-only `EnvironmentFile` |
| Sizing | `OBSERP_DB_PROFILE=server` ([`bundle.dbProfileFrom`](../../obserp/internal/bundle/postgres.go)) sizes the bundled PostgreSQL and its pool. With `OBSERP_DATABASE_URL` set, Patroni and PgBouncer size the database instead |

`OBSERP_DATA=/var/lib/obserp/data` is a subdirectory on purpose: `obserpd` keeps its keys in the sibling `data.secrets`, which then also stays inside the state directory.

### 3.3 macOS: launchd

[`com.obserp.obserpd.plist`](../../deploy/enterprise-native/launchd/com.obserp.obserpd.plist) runs the same binary as the hidden service account `_obserp`, with `WorkingDirectory=/var/empty`, `Umask` 0077, `KeepAlive` `SuccessfulExit=false` (restart after a failure, stay down after a clean exit), `ExitTimeOut=30` and `SoftResourceLimits.NumberOfFiles=65536`. The plist is world-readable, so it holds no secrets; the database password comes from `PGPASSFILE`.

## 4. Post-quantum TLS 1.3

[`kernel.PQServerTLSConfig`](../../obserp/internal/kernel/tls_pq.go) accepts TLS 1.3 only and pins `CurvePreferences` to the hybrid ML-KEM groups (`X25519MLKEM768`, `SecP256r1MLKEM768`, `SecP384r1MLKEM1024`) followed by `X25519` and `P-256`. Clients without ML-KEM therefore still connect, over X25519.

**The `GODEBUG=tlsmlkem=0` escape hatch has a precise scope.** In Go's `crypto/tls` (Go 1.27.3, `common.go`, `supportsCurve`), the `tlsmlkem` setting is read only when `CurvePreferences` is empty. Measured with in-memory handshakes (`net.Pipe`, Go 1.27.3, the same pinned list as `obserpd`):

| Server | Client | No GODEBUG | `GODEBUG=tlsmlkem=0` |
| --- | --- | --- | --- |
| pinned (`obserpd`) | pinned (`kernel.PQClientTLSConfig`) | `X25519MLKEM768` | `X25519MLKEM768` |
| pinned (`obserpd`) | Go default | `X25519MLKEM768` | `X25519` |
| Go default | Go default | `X25519MLKEM768` | `X25519` |

So `GODEBUG=tlsmlkem=0` on `obserpd` turns off ML-KEM only in its *outbound* default-config Go clients. That is the right lever when a TLS-inspecting middlebox drops the larger hybrid ClientHello on an outbound path. It does not change the listener. A browser behind a broken middlebox must disable ML-KEM on its own side and will then connect over X25519. A server-side switch would need a code change, and none is provided. The unit keeps the variable commented out with this explanation.

Verify a listener with OpenSSL 3.5+: `openssl s_client -tls1_3 -groups X25519MLKEM768` offers only the hybrid group, so the handshake succeeds only if it is negotiated. The PgBouncer-to-PostgreSQL hop uses TLS 1.3 with `verify-full`. Whether that hop is post-quantum depends on the OpenSSL builds of PostgreSQL and PgBouncer and is not claimed here.

## 5. PostgreSQL: HA, pooling and RLS transaction discipline

### 5.1 Patroni

[`patroni.yml`](../../deploy/enterprise-native/postgres-ha/patroni.yml):

- etcd v3 over TLS as the consensus store; `ttl 30`, `loop_wait 10` and `retry_timeout 10` satisfy Patroni's `loop_wait + 2 × retry_timeout ≤ ttl`.
- `synchronous_mode: true` with one synchronous standby, so a failover loses no acknowledged commit.
- `watchdog: required` fences a hung leader before a standby is promoted. `use_pg_rewind` and replication slots are on.
- `initdb` matches the bundled cluster (`UTF8`, `C` locale), so ordering matches desktop installs.
- The bootstrap superuser is named `boombignose`, as in the bundle, so `pg_dumpall --roles-only` of an existing install restores cleanly. pgBackRest and Patroni reach it on the local socket through a peer map from the OS user `postgres`.
- Parameters mirror the `OBSERP_DB_PROFILE=server` sizing (200 connections, 512 MB shared buffers, 16 MB work memory, 2 GB effective cache).

### 5.2 PgBouncer and pgx/v5

[`pgbouncer.ini`](../../deploy/enterprise-native/postgres-ha/pgbouncer.ini) uses `pool_mode = transaction` with `max_prepared_statements = 1000`. pgx v5.12.0 (`doc.go`) states: "By default pgx automatically uses protocol-level named prepared statements. PgBouncer 1.21.0 and newer can use these prepared statements in transaction and statement pooling modes when its max_prepared_statements setting is greater than zero." It also warns never to use `QueryExecModeDescribeExec` with transaction pooling. obserp keeps pgx's default mode.

Three application nodes allow up to 49 query/auth connections and one LISTEN connection per PgBouncer instance. That leaves 50 of `max_connections = 200` for replication, the superuser and monitoring. Authentication is SCRAM with verifiers copied from `pg_authid`, so PgBouncer can authenticate to PostgreSQL as the client (SCRAM pass-through).

### 5.3 RLS: identity bound per transaction

PgBouncer's feature map lists session `SET`/`RESET`, `LISTEN` and SQL `PREPARE` as "Never" supported in transaction pooling, because the next transaction may run on another client's server connection. obserp's RLS identity is therefore bound inside each transaction and nowhere else. [`beginVerifiedTx`](../../obserp/internal/erpcore/store.go):

1. Verifies the bearer JWT locally.
2. Opens one `REPEATABLE READ` transaction.
3. Runs `set local role authenticated`.
4. Sets the claims with `set_config('request.jwt.claims', $1, true)` and the matching `request.jwt.claim.sub` and `request.jwt.claim.role` keys. The `true` makes each setting transaction-local, exactly like `SET LOCAL`.
5. Resolves session, ban, MFA and workspace authority through `public.session_context` in the same transaction.

The role and claims end with the transaction, so a pooled server connection never carries one user's identity into another's query. `obserpd` uses the same three-claim `set_config(..., true)` form in `cmd/obserpd/main.go` and `crm_inbox_handlers.go`. The rule for new code: never use a session-level `SET` or `set_config(..., false)` on a pooled connection, and run every RLS-scoped statement inside the transaction that bound the identity.

### 5.4 Connection settings behind PgBouncer

- `OBSERP_DATABASE_URL` targets the transaction-pooled query alias. `OBSERP_AUTH_DATABASE_URL` uses the auth role on that alias. The HA install uses `ALTER ROLE boombignose_auth SET search_path = auth, public` as the role default for PgBouncer.
- `OBSERP_LISTEN_DATABASE_URL` targets the session alias mapped to the same PostgreSQL database. The daemon registers `LISTEN` before readiness when this URL is configured. The [WebSocket bus](../../obserp/internal/kernel/ws_bus.go) reconnects using that configuration and delivers committed notifications to authorized subscribers. Notifications have no replay after a disconnect.
- pgxpool consumes recognized `pool_*` keys before the standalone or dedicated LISTEN connection uses its parsed pgx configuration. The daemon rejects unsupported `pool_*` keys and restricts PostgreSQL targets and fallbacks to loopback TCP or local Unix sockets.

## 6. Backup, point-in-time recovery and WORM

[`pgbackrest.conf`](../../deploy/enterprise-native/postgres-ha/pgbackrest.conf):

- Continuous, asynchronous WAL archiving (`archive_mode=on`, `archive_timeout=60s` bounds archive lag on a quiet primary).
- `compress-type=lz4`.
- Client-side `repo1-cipher-type=aes-256-cbc`: data is encrypted before it leaves the database node, and the passphrase stays on those nodes.
- Time-based retention giving 35 days of point-in-time recovery.

The bucket uses S3 Object Lock in `COMPLIANCE` mode with a default retention of at least that window. On a versioned, locked bucket:

- `pgbackrest expire` only writes delete markers.
- Locked versions survive until their retention ends; nobody, including the account root, can shorten a `COMPLIANCE` lock.
- `--repo-target-time` (pgBackRest 2.54+) reads the repository as it was before a deletion or overwrite. That is the ransomware recovery path.

Object Lock buckets can refuse uploads without an integrity header, so the install treats `pgbackrest check` and the first backup as the acceptance test for the bucket. The quarterly drill in the [deployment README](../../deploy/enterprise-native/README.md) restores to a target time on an isolated host with archiving off and records RTO, RPO and row counts as evidence.

## 7. Metrics and audit: two streams that never mix

| | Metrics | Compliance audit |
| --- | --- | --- |
| Content | host, `obserpd` `/healthz` probe, PostgreSQL statistics, Patroni `/metrics` | PostgreSQL server log (connections, failed authentication, DDL, pgAudit records), host `authpriv` (sshd, sudo, su) |
| Transport | OTLP/HTTP with gzip, TLS, basic auth | RFC 5424 records over RFC 5425 TLS, TCP 6514, mutual X.509, octet-counted framing |
| Destination | VictoriaMetrics `/opentelemetry/v1/metrics` (or Prometheus 3's OTLP receiver) | audit record repository or SIEM |
| Durability | best effort, aggregated | disk-assisted queue that survives outages and restarts |
| File | [`otel-victoriametrics.yml`](../../deploy/enterprise-native/observability/otel-victoriametrics.yml) | [`atna-syslog-tls.conf`](../../deploy/enterprise-native/observability/atna-syslog-tls.conf) |

The streams stay separate because audit records are evidence, with their own integrity, retention and access rules, while metrics are sampled aggregates that should carry no personal data. The collector configuration enforces this by construction: it has no logs pipeline and no OTLP receiver, so nothing can push audit records into it.

**IHE ATNA scope.** The transport matches what ATNA asks of a secure node: syslog over TLS with mutual node authentication. The payloads are PostgreSQL log lines, not DICOM audit messages or FHIR `AuditEvent` resources, so confirm that the site's ARR accepts them. obserp's own trail, the append-only `public.security_events` table ([SECURITY_EVENTS.md](../SECURITY_EVENTS.md)), joins the stream through pgAudit object auditing (an operator step; obserp is unchanged). The Google Workspace guard's hash-chained JSONL stays on the node.

## 8. The AI harness, mapped to current research

| Research | What it shows | In obserp | Gap or next step |
| --- | --- | --- | --- |
| Anthropic, *Building effective agents* (Schluntz & Zhang, 19 Dec 2024) | Prefer simple, composable workflows (prompt chaining, routing, parallelization, orchestrator-workers, evaluator-optimizer) before autonomous agents | The deterministic agent kernel ([`internal/agent`](../../obserp/internal/agent/prefix.go)) routes by query complexity ([`router.go`](../../obserp/internal/agent/router.go)), delegates to bounded subagents and exposes read-only ERP observation tools | Keep write actions out of the tool set unless they go through the existing approval paths |
| Anthropic, *Contextual Retrieval* (19 Sep 2024) | On its benchmark, top-20 retrieval failure (1 − recall@20) fell 35% with contextual embeddings (5.7% → 3.7%), 49% adding contextual BM25 (2.9%) and 67% adding reranking (1.9%). Results are merged "using rank fusion techniques" | Hybrid vector cosine + FTS5 BM25 merged by reciprocal rank fusion with 2-hop graph expansion ([`graphvec.go`](../../obserp/internal/datafactory/graphvec.go)); BM25 with verbatim cited passages ([`hospitalrag`](../../obserp/internal/hospitalrag/hospitalrag.go)) | No contextualized chunks and no reranker, so the 67% does not transfer. Measure on [`evals/thai_erp_bench`](../../evals/thai_erp_bench/) before claiming any gain |
| Anthropic, *The "think" tool* (20 Mar 2025) | A scratchpad tool between tool calls helped policy-heavy, multi-step tool use (the post reports a 54% relative improvement on τ-bench airline with an optimized prompt). A 15 Dec 2025 note recommends extended thinking in most cases instead | The router sets a thinking tier per query ([`router.go`](../../obserp/internal/agent/router.go)) | Prefer the model's own extended thinking where the local model supports it |
| Anthropic, *Effective harnesses for long-running agents* (Young, 26 Nov 2025) | An initializer session writes `init.sh`, a progress log and a JSON feature list with pass flags; each later session works on one feature, then commits and updates the progress file | Data Factory tasks carry a title, goal and budget (`obserp-cli data-factory task`); agent memory persists in the encrypted [`harnessdb`](../../obserp/internal/harnessdb/page_aead_vfs.go) store | Durable harness state belongs in the service state directory (`StateDirectory`, `/var/db/obserp`) with `UMask=0077`, as the manifests do |
| Google DeepMind, *CaMeL: Defeating Prompt Injections by Design* (Debenedetti et al., arXiv:2503.18813, Mar 2025) | A privileged LLM plans from the trusted query; a quarantined LLM parses untrusted data; an interpreter tracks data flow and capabilities and enforces policy at tool calls. v2 (June 2025): 77% of AgentDojo tasks with provable security against 84% undefended | Taint tracking and `AuthorizeToolCall` block tool calls under untrusted taint ([`camel.go`](../../obserp/internal/agent/camel.go)), with injection tests ([`camel_injection_test.go`](../../obserp/internal/pentest/camel_injection_test.go)); memory writes only from untainted user turns ([`ai_handlers.go`](../../obserp/cmd/obserpd/ai_handlers.go)) | CaMeL-style gate plus pattern checks, not CaMeL's interpreter and quarantined LLM, so CaMeL's provable guarantee does not carry over |
| Zep / Graphiti, *A Temporal Knowledge Graph Architecture for Agent Memory* (Rasmussen et al., arXiv:2501.13956, Jan 2025) | Bi-temporal knowledge graph: facts carry validity intervals and are invalidated, not overwritten. 94.8% vs MemGPT's 93.4% on DMR; on LongMemEval up to 18.5% higher accuracy with 90% lower latency | Graph expansion over the Data Factory graph (`graphvec.go`) | No validity intervals on facts. Add them so a superseded fact stays queryable for audit |
| Mem0 (Chhikara et al., arXiv:2504.19413, Apr 2025) | Extract-then-update memory (add, update, delete, no-op). On LOCOMO: 26% relative gain over OpenAI's memory (LLM-as-a-Judge), graph variant about 2% higher, 91% lower p95 latency and over 90% fewer tokens than full context | Explicit `recall_memory`, `save_memory` and `forget_memory` tools ([`ai_tools.go`](../../obserp/cmd/obserpd/ai_tools.go)) | No automatic extraction. Any future automatic writes must stay behind the taint gate |
| MemGPT (Packer et al., arXiv:2310.08560, Oct 2023), continued as Letta | Virtual context management: memory tiers like an operating system, with self-editing memory through function calls | The memory tools are self-editing memory through function calls, persisted in [`harnessdb`](../../obserp/internal/harnessdb/page_aead_vfs.go) (4 KB page-level XChaCha20-Poly1305) | None for this infrastructure |

## 9. OWASP mapping

Sources: OWASP Top 10 for LLM Applications 2025 (LLM01–LLM10) and OWASP Top 10 for Agentic Applications for 2026 (ASI01–ASI10, 9 Dec 2025). "Present" means evidence in this repository, not certification.

| Risk | Control in obserp | Status |
| --- | --- | --- |
| LLM01 Prompt Injection, ASI01 Agent Goal Hijack | CaMeL-style taint gate and prompt-safety checks ([`camel.go`](../../obserp/internal/agent/camel.go)) | Present, not provable (section 8) |
| LLM02 Sensitive Information Disclosure | Per-transaction RLS (section 5.3); `policy.CheckEnv` refuses cloud model keys and non-loopback AI endpoints at startup ([`policy.go`](../../obserp/internal/policy/policy.go)) | Present |
| LLM03 Supply Chain, ASI04 Agentic Supply Chain Vulnerabilities | No container images (`TestZeroDockerPolicy`); pinned Go modules (`go.sum`); GitHub Actions pinned to full commit SHAs ([ACTIONS-PERMISSIONS.md](../compliance/ACTIONS-PERMISSIONS.md)) | Present |
| LLM06 Excessive Agency, ASI02 Tool Misuse and Exploitation, ASI03 Identity and Privilege Abuse | Read-only observation tools; agent capabilities gated by workspace role (`erpwire.Can` in [`main.go`](../../obserp/cmd/obserpd/main.go)); RLS identity per transaction | Present |
| ASI06 Memory & Context Poisoning | Memory-poisoning patterns and untainted-only memory writes | Present. The code labels this check `asi04-memory-poisoning`; in the published list it is ASI06 (section 10) |
| LLM10 Unbounded Consumption, ASI08 Cascading Failures | cgroup v2 limits in the unit; inference deadlines and a one-million-byte response cap ([ai-inference.md](../ai-inference.md)); Patroni fencing; PgBouncer `query_wait_timeout` | Present |
| ASI05 Unexpected Code Execution (RCE) | A wazero sandbox with memory and time limits exists ([`internal/sandbox`](../../obserp/internal/sandbox/wasm.go)), but `obserpd` does not link it today | Gap |
| LLM04, LLM05, LLM07, LLM08, LLM09; ASI07, ASI09, ASI10 | Not assessed in this infrastructure change | Open |

## 10. Open items outside this change

1. **OWASP label.** Rename `asi04-memory-poisoning` to the published ASI06 in `internal/agent/camel.go`, and update its tests and docs.
2. **Stale vLLM instructions.** [docs/ai-inference.md](../ai-inference.md) still describes the removed Compose profile; the native replacement is section 8 of the [deployment README](../../deploy/enterprise-native/README.md).
3. **ADR status.** Record the owner's decision, or supersede ADR 0001's deferred Compose row with this policy.

## References

- Anthropic. "Building effective agents." 19 Dec 2024. https://www.anthropic.com/research/building-effective-agents
- Anthropic. "Introducing Contextual Retrieval." 19 Sep 2024. https://www.anthropic.com/news/contextual-retrieval
- Anthropic. "The 'think' tool: Enabling Claude to stop and think in complex tool use situations." 20 Mar 2025. https://www.anthropic.com/engineering/claude-think-tool
- Anthropic. "Effective harnesses for long-running agents." 26 Nov 2025. https://www.anthropic.com/engineering/effective-harnesses-for-long-running-agents
- Debenedetti, E. et al. "Defeating Prompt Injections by Design." arXiv:2503.18813, 2025. https://arxiv.org/abs/2503.18813
- Rasmussen, P. et al. "Zep: A Temporal Knowledge Graph Architecture for Agent Memory." arXiv:2501.13956, 2025. https://arxiv.org/abs/2501.13956
- Chhikara, P. et al. "Mem0: Building Production-Ready AI Agents with Scalable Long-Term Memory." arXiv:2504.19413, 2025. https://arxiv.org/abs/2504.19413
- Packer, C. et al. "MemGPT: Towards LLMs as Operating Systems." arXiv:2310.08560, 2023. https://arxiv.org/abs/2310.08560
- OWASP GenAI Security Project. "OWASP Top 10 for LLM Applications 2025." https://genai.owasp.org/llm-top-10/
- OWASP GenAI Security Project. "OWASP Top 10 for Agentic Applications for 2026." 9 Dec 2025. https://genai.owasp.org/resource/owasp-top-10-for-agentic-applications/
- PgBouncer. Features (SQL feature map) and configuration (`max_prepared_statements`). https://www.pgbouncer.org/features.html, https://www.pgbouncer.org/config.html
- pgBackRest. User guide, "Target Time for Versioned Storage" (2.54.0). https://pgbackrest.org/user-guide.html
- VictoriaMetrics. OpenTelemetry ingestion. https://docs.victoriametrics.com/victoriametrics/integrations/opentelemetry/
- IETF. RFC 5424 (The Syslog Protocol) and RFC 5425 (TLS Transport Mapping for Syslog).
- Go. `crypto/tls` `Config.CurvePreferences` and the `tlsmlkem` GODEBUG setting. https://pkg.go.dev/crypto/tls
