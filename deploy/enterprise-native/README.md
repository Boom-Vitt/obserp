# obserp enterprise deployment without containers

These files deploy obserp on bare-metal or VM hosts with native packages, systemd or launchd only. The repository holds no Dockerfile or Compose file, and [`TestZeroDockerPolicy`](../../obserp/internal/bundle/zero_docker_test.go) fails the Go test suite if one is added. The architecture, its research basis and its limits are in [ENTERPRISE-ZERO-DOCKER-INFRA.md](../../docs/architecture/ENTERPRISE-ZERO-DOCKER-INFRA.md).

```text
browsers, mobile ──TCP 443, L4 pass-through──► obserpd nodes (obserpd :8443, PQ-TLS 1.3)
                                                 │ PgBouncer 127.0.0.1:6432, transaction and LISTEN session aliases
                                                 ▼ TLS 1.3
                                     pg-primary VIP :5432 ── Patroni pg1/pg2/pg3 + etcd x3
                                                 │ pgBackRest: WAL archive + backups
                                                 ▼
                                     S3 bucket with Object Lock (COMPLIANCE, WORM)
metrics: otelcol-contrib on every node ──OTLP/HTTP──► VictoriaMetrics (or Prometheus)
audit:   rsyslog on every node ──RFC 5424 over RFC 5425 mTLS, TCP 6514──► ARR / SIEM
```

| File | Install to | Runs on |
| --- | --- | --- |
| `systemd/obserpd.service`, `systemd/obserpd.socket` | `/etc/systemd/system/` | obserpd nodes (Linux) |
| `launchd/com.obserp.obserpd.plist` | `/Library/LaunchDaemons/` | a single macOS host |
| `postgres-ha/patroni.yml` | the path your `patroni.service` reads, for example `/etc/patroni/config.yml` | database nodes |
| `postgres-ha/pgbackrest.conf` | `/etc/pgbackrest/pgbackrest.conf` | database nodes |
| `postgres-ha/pgbouncer.ini` | `/etc/pgbouncer/pgbouncer.ini` | obserpd nodes |
| `observability/otel-victoriametrics.yml` | `/etc/otelcol-contrib/config.yaml` | every node |
| `observability/atna-syslog-tls.conf` | `/etc/rsyslog.d/60-obserp-atna.conf` | every node |

Replace the example names (`erp.example.com`, `*.example.internal`, `10.10.0.0/24`) before use. No secret belongs in these files: passwords come from root-only environment or credential files, as each step shows.

## Integration status (read first)

| Documented gap | Runtime contract |
| --- | --- |
| `Type=notify` startup timed out | The daemon sends `READY=1` after initialization and TLS setup, if enabled. It sends `STOPPING=1` when graceful shutdown starts. A configured notify socket must accept the readiness datagram. |
| The daemon rebound the inherited service port | Linux adopts one listening TCP descriptor at FD 3 for its own `LISTEN_PID`. A matching activation request with an invalid count or descriptor fails startup. Without activation the daemon binds `OBSERPD_LISTEN`. A public listener requires TLS in both modes. |
| `/ws` lost push with transaction pooling | Set `OBSERP_LISTEN_DATABASE_URL` to the local session alias for the same PostgreSQL database. Startup requires the explicit connection to execute `LISTEN`. Reconnects use its configured targets. PostgreSQL notifications committed during a disconnected interval are missed. |
| `pool_*` URL options could become startup parameters | pgxpool consumes supported options such as `pool_max_conns` before a dedicated pgx connection is opened. Unsupported `pool_*` options fail validation. Query and auth pools require a positive `pool_health_check_period`. |

The daemon validates loopback TCP and local Unix socket targets, including driver fallbacks. It cannot infer PgBouncer's pooling mode from a connection URL. When the listener URL is absent, the daemon uses the main pool's parsed connection settings for standalone PostgreSQL. Set the listener URL on every node that uses transaction pooling. `OBSERP_AUTH_DATABASE_URL` keeps auth on its own role and pool.

Local verification covers native PostgreSQL 16 through `/ws`, standalone readiness datagrams, and TCP descriptor adoption. Running the installed units under Linux systemd, running the installed macOS launchd plist, and routing through PgBouncer or a Patroni failover require site verification.

## 1. obserpd nodes (Linux)

Build on any machine with the Go version in `obserp/go.mod`. The binary is static (`CGO_ENABLED=0`). Use `GOARCH=arm64` for ARM servers.

```sh
cd obserp
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o /tmp/obserpd-linux-amd64 ./cmd/obserpd
```

On each obserpd node, from a copy of the repository root with the binary beside it:

```sh
sudo install -m 0755 obserpd-linux-amd64 /usr/local/bin/obserpd
sudo install -m 0644 deploy/enterprise-native/systemd/obserpd.service deploy/enterprise-native/systemd/obserpd.socket /etc/systemd/system/
sudo install -d -m 0700 /etc/obserp /etc/obserp/tls
sudo install -m 0600 fullchain.pem /etc/obserp/tls/fullchain.pem   # chain for erp.example.com
sudo install -m 0600 privkey.pem /etc/obserp/tls/privkey.pem
sudo tee /etc/obserp/obserpd.env >/dev/null <<'EOF'
OBSERP_PUBLIC_ORIGIN=https://erp.example.com
OBSERP_DATABASE_URL=postgres://boombignose_rest@127.0.0.1:6432/boombignose?sslmode=disable&application_name=obserpd
OBSERP_AUTH_DATABASE_URL=postgres://boombignose_auth@127.0.0.1:6432/boombignose?sslmode=disable&application_name=obserpd-auth
OBSERP_LISTEN_DATABASE_URL=postgres://boombignose_rest@127.0.0.1:6432/boombignose_listen?sslmode=disable&application_name=obserpd-listen
EOF
sudo chmod 0600 /etc/obserp/obserpd.env
sudo install -m 0600 /dev/null /etc/obserp/pgpass
sudoedit /etc/obserp/pgpass
```

Add entries for `boombignose` with `boombignose_rest` and `boombignose_auth`, and for `boombignose_listen` with `boombignose_rest`. All three use `127.0.0.1:6432`. The two REST entries use the same password.

`OBSERP_PUBLIC_ORIGIN` must be exactly the origin users open, with the port if it is not 443. Requests carrying any other Host header are refused. systemd passes the TLS files and `pgpass` to the service as credentials, so the dynamic service user never needs read access to `/etc/obserp`.

Every obserpd node must sign and seal sessions with the same keys, or a user who lands on another node is signed out. Create the keys once, then copy them to every node before its first start:

```sh
umask 077
openssl rand -hex 32 > cookie_vault.key
openssl rand -hex 32 > obserpd_jwt.key
sudo install -d -m 0700 /var/lib/private /var/lib/private/obserp /var/lib/private/obserp/data.secrets
sudo install -m 0600 cookie_vault.key obserpd_jwt.key /var/lib/private/obserp/data.secrets/
```

systemd hands that directory to the dynamic service user on start. Then:

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now obserpd.socket
```

For a continuously started daemon, also enable `obserpd.service`. For a self-binding setup, keep the socket unit disabled and start `obserpd.service` on its own. Remove a previous `Type=exec` workaround after upgrading the binary. To roll back, restore the previous binary, manifest and site settings together, including the previous service mode.

## 2. macOS host (launchd)

For a single Mac server. Pick a free ID below 500 (`dscl . -list /Users UniqueID`), here 488:

```sh
sudo dscl . -create /Groups/_obserp PrimaryGroupID 488
sudo dscl . -create /Users/_obserp UniqueID 488
sudo dscl . -create /Users/_obserp PrimaryGroupID 488
sudo dscl . -create /Users/_obserp UserShell /usr/bin/false
sudo dscl . -create /Users/_obserp NFSHomeDirectory /var/empty
sudo dscl . -create /Users/_obserp Password '*'
sudo install -m 0755 obserpd-darwin-arm64 /usr/local/bin/obserpd
sudo install -d -m 0700 -o _obserp -g _obserp /var/db/obserp /var/db/obserp/tls
sudo install -d -m 0750 -o _obserp -g _obserp /var/log/obserp
sudo install -m 0600 -o _obserp -g _obserp fullchain.pem privkey.pem /var/db/obserp/tls/
sudo install -m 0600 -o _obserp -g _obserp pgpass /var/db/obserp/pgpass
sudo install -m 0644 -o root -g wheel deploy/enterprise-native/launchd/com.obserp.obserpd.plist /Library/LaunchDaemons/
sudo launchctl bootstrap system /Library/LaunchDaemons/com.obserp.obserpd.plist
sudo launchctl print system/com.obserp.obserpd | grep -E 'state|pid'
```

Build the binary with `GOOS=darwin GOARCH=arm64`. Edit `OBSERP_PUBLIC_ORIGIN` in the plist first and configure the same PgBouncer entries in the local `pgpass` file as above. The daemon binds `OBSERPD_LISTEN` under launchd. If the macOS application firewall is on, allow the binary with `sudo /usr/libexec/ApplicationFirewall/socketfilterfw --add /usr/local/bin/obserpd`. Stop the service with `sudo launchctl bootout system/com.obserp.obserpd`.

## 3. PostgreSQL high availability (database nodes)

Use three database nodes and an etcd 3.5+ cluster of three members with client TLS. Install from the PostgreSQL (PGDG) repository: PostgreSQL 16 (the major version the obserp bundle ships), Patroni, pgBackRest 2.54+, and `postgresql-16-pgvector` when the source database lists `vector` in `\dx`.

Patroni's `watchdog: required` needs `/dev/watchdog`. Without a hardware watchdog:

```sh
echo softdog | sudo tee /etc/modules-load.d/softdog.conf && sudo modprobe softdog
echo 'KERNEL=="watchdog", OWNER="postgres", MODE="0600"' | sudo tee /etc/udev/rules.d/61-watchdog.rules
sudo udevadm trigger
```

Install `patroni.yml` with each node's own `name` and addresses. Put the four `PATRONI_*_PASSWORD` values in `/etc/patroni/patroni.env` (root:postgres 0640) and load it with a `patroni.service` drop-in (`EnvironmentFile=/etc/patroni/patroni.env`). Start Patroni on pg1, then on pg2 and pg3. Make `pg-primary.example.internal` follow the leader with a VIP that tracks the DCS key `/service/obserp/leader` (vip-manager or keepalived). Give each node's certificate both its own name and `pg-primary.example.internal`.

Load the obserp database from an existing install. Stop its writes first, then dump with that install's host, port and superuser `boombignose`:

```sh
pg_dumpall --roles-only --no-role-passwords > obserp-roles.sql
pg_dump --format=custom --file=obserp.dump boombignose
```

On the new primary, as the OS user `postgres`:

```sh
psql -U boombignose -d postgres -f obserp-roles.sql   # "role boombignose already exists" is expected
pg_restore -U boombignose --create --dbname=postgres --exit-on-error obserp.dump
psql -U boombignose -d boombignose <<'EOF'
\password boombignose_rest
\password boombignose_auth
ALTER ROLE boombignose_auth SET search_path = auth, public;
CREATE ROLE otel_monitor LOGIN IN ROLE pg_monitor;
\password otel_monitor
EOF
```

The role default `search_path` replaces the `options=` startup parameter that the bundled stack puts in its auth URL, because PgBouncer refuses untracked startup parameters.

### Backups, point-in-time recovery and WORM storage

Create the bucket with Object Lock. `ap-southeast-7` (Thailand) is an opt-in region, so enable it in the account first. Try the setup in `GOVERNANCE` mode: a `COMPLIANCE` lock cannot be shortened or removed by anyone, including the account root.

```sh
aws s3api create-bucket --bucket obserp-pgbackrest --region ap-southeast-7 \
  --create-bucket-configuration LocationConstraint=ap-southeast-7 --object-lock-enabled-for-bucket
aws s3api put-object-lock-configuration --bucket obserp-pgbackrest --object-lock-configuration \
  '{"ObjectLockEnabled":"Enabled","Rule":{"DefaultRetention":{"Mode":"COMPLIANCE","Days":35}}}'
aws s3api put-bucket-lifecycle-configuration --bucket obserp-pgbackrest --lifecycle-configuration \
  '{"Rules":[{"ID":"old-versions","Status":"Enabled","Filter":{"Prefix":""},"NoncurrentVersionExpiration":{"NoncurrentDays":36},"Expiration":{"ExpiredObjectDeleteMarker":true}}]}'
```

The lock covers the 35-day PITR window (`repo1-retention-full=35`). Keep noncurrent versions at least that long, because they are what `--repo-target-time` restores from. Put `repo1-cipher-pass` and the S3 keys in `/etc/pgbackrest/conf.d/secrets.conf` (postgres 0600), then on the primary:

```sh
sudo -u postgres pgbackrest --stanza=obserp stanza-create
sudo -u postgres pgbackrest --stanza=obserp check
sudo -u postgres pgbackrest --stanza=obserp --type=full backup
```

`check` proves that `archive_command` works and that the locked bucket accepts uploads. Object Lock buckets can refuse uploads that lack an integrity header, so do not rely on the repository until `check` and the first backup succeed. Schedule backups on every database node; only the leader runs them:

```sh
sudo tee /etc/cron.d/obserp-pgbackrest >/dev/null <<'EOF'
15 1 * * 0   postgres [ "$(psql -U boombignose -d postgres -Atqc 'select pg_is_in_recovery()')" = f ] && pgbackrest --stanza=obserp --type=full backup
15 1 * * 1-6 postgres [ "$(psql -U boombignose -d postgres -Atqc 'select pg_is_in_recovery()')" = f ] && pgbackrest --stanza=obserp --type=diff backup
EOF
```

## 4. PgBouncer (obserpd nodes)

Install PgBouncer 1.21+ (1.22+ preferred), `pgbouncer.ini` and the CA that signed the database certificates (`/etc/pgbouncer/tls/ca.crt`). On the primary, print the SCRAM verifiers:

```sh
psql -U boombignose -d postgres -Atc "select format('\"%s\" \"%s\"', rolname, rolpassword) from pg_authid where rolname in ('boombignose_rest','boombignose_auth')"
```

Save the two lines (`"boombignose_rest" "SCRAM-SHA-256$4096:..."`) as `/etc/pgbouncer/userlist.txt` on every obserpd node, mode 0640, readable by the PgBouncer service user. Identical verifiers let PgBouncer log in to PostgreSQL as the client. Start PgBouncer before obserpd.

## 5. Observability

**Metrics.** Install the `otelcol-contrib` package (.deb or .rpm from the OpenTelemetry Collector releases), copy `otel-victoriametrics.yml` to `/etc/otelcol-contrib/config.yaml`, and keep only the receivers the node runs. Put `VM_PASSWORD` and, on database nodes, `OTEL_PG_PASSWORD` in the service's environment file. Then run `otelcol-contrib validate --config=/etc/otelcol-contrib/config.yaml` and restart the service. VictoriaMetrics needs TLS (`-tls`, `-tlsCertFile`, `-tlsKeyFile`) and basic auth (`-httpAuth.username`, `-httpAuth.password`).

**Audit (IHE ATNA transport).** Install `rsyslog-openssl`, the node certificate and the CA under `/etc/rsyslog.d/tls/`, readable by the rsyslog user, then:

```sh
sudo install -m 0644 deploy/enterprise-native/observability/atna-syslog-tls.conf /etc/rsyslog.d/60-obserp-atna.conf
sudo rsyslogd -N1 && sudo systemctl restart rsyslog
logger -p authpriv.notice "obserp ATNA path test"   # must reach the ARR over TCP 6514
```

To add obserp's own security events (`public.security_events`) to that stream without changing obserp, enable pgAudit object auditing. Add `pgaudit` to `shared_preload_libraries` and set `pgaudit.role: obserp_auditor` with `patronictl edit-config`, restart the cluster, then run `CREATE EXTENSION pgaudit; CREATE ROLE obserp_auditor NOLOGIN; GRANT INSERT ON public.security_events TO obserp_auditor;`.

## 6. Verify

```sh
systemctl show -p Type -p ActiveState -p SubState obserpd
curl -fsS --cacert ca.crt --resolve erp.example.com:8443:127.0.0.1 https://erp.example.com:8443/healthz
# expect {"ok":true,"kernel":"obserpd"}
openssl s_client -connect 127.0.0.1:8443 -servername erp.example.com -tls1_3 -groups X25519MLKEM768 </dev/null
# OpenSSL 3.5+: only the hybrid group is offered, so the handshake succeeds only if obserpd negotiates X25519MLKEM768
systemd-analyze security obserpd.service
psql "host=127.0.0.1 port=6432 dbname=boombignose user=boombignose_rest" -c 'select 1'
patronictl -c /etc/patroni/config.yml list   # one Leader, one Sync Standby, one Replica, lag 0
sudo -u postgres pgbackrest --stanza=obserp info
```

## 7. Disaster-recovery drill (quarterly)

Restore onto an isolated drill host with the same PostgreSQL 16 and `pgbackrest.conf`, never onto a cluster member. `--archive-mode=off` keeps the drill copy from pushing WAL into the production repository. The restored directory carries Patroni's `postgresql.conf`, so the start overrides its node certificates, listen address and synchronous standbys.

```sh
sudo -u postgres pgbackrest --stanza=obserp info
sudo -u postgres pgbackrest --stanza=obserp --pg1-path=/var/lib/postgresql/16/drill \
  --type=time --target="2026-12-01 09:00:00+07" --target-action=promote --archive-mode=off restore
sudo -u postgres /usr/lib/postgresql/16/bin/pg_ctl -D /var/lib/postgresql/16/drill -w start \
  -o "-p 5499 -c listen_addresses=localhost -c ssl=off -c synchronous_standby_names="
sudo -u postgres psql -p 5499 -U boombignose -d boombignose -Atc "select now(), count(*) from public.security_events"
sudo -u postgres /usr/lib/postgresql/16/bin/pg_ctl -D /var/lib/postgresql/16/drill -m fast stop
```

Record the restore duration (RTO), the newest restored transaction against the target time (RPO) and the row counts, then delete the drill directory. After tampering or ransomware, read the repository as it was before the incident: add `--repo-target-time="<time before the incident>"` to `info` and `restore`, which works because the bucket is versioned and locked.

For a full-cluster loss, stop Patroni on every node and clear the cluster state with `patronictl -c /etc/patroni/config.yml remove obserp`. Restore onto pg1's `data_dir` with the same command, without `--pg1-path` and `--archive-mode=off`, so the new timeline keeps archiving. Start Patroni on pg1, then rebuild the others with `patronictl -c /etc/patroni/config.yml reinit obserp pg2` (and `pg3`). Rehearse this on a staging cluster before you need it.

## 8. Optional: vLLM without containers

This replaces the removed `packaging/inference` Compose profile for `AI_PROVIDER=vllm` on a Linux NVIDIA host, with the same limits. Install vLLM 0.12.0 in a virtual environment and run it under systemd in the same way as obserpd:

```sh
python3 -m venv /opt/obserp/vllm && /opt/obserp/vllm/bin/pip install 'vllm==0.12.0'
HF_HUB_OFFLINE=1 TRANSFORMERS_OFFLINE=1 VLLM_NO_USAGE_STATS=1 DO_NOT_TRACK=1 \
  /opt/obserp/vllm/bin/vllm serve /srv/obserp/models/chat --served-model-name chat \
  --host 127.0.0.1 --port 8080 --max-model-len 32768 --max-num-seqs 1 --gpu-memory-utilization 0.85
```

Then set `AI_PROVIDER=vllm`, `AI_BASE_URL=http://127.0.0.1:8080` and `AI_MODEL=chat` for obserp on that host. The model directory stays offline and read-only, and the port stays on loopback.
