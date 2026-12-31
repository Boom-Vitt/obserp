# obserp

Go kernel, Wails desktop and headless CLI. These instructions describe the source tree. See [GitHub Releases](https://github.com/Boom-Vitt/obserp/releases) for installer contents by tag. Keep the existing data profile when upgrading.

The Wails desktop window (`cmd/obserp`, `-tags desktop`) opens the local ERP at `http://127.0.0.1:3100` by default. The Go daemon [`cmd/obserpd`](./cmd/obserpd) serves the API and embeds the React/Vite build from [`ui/`](../ui). Headless [`cmd/obserp-cli`](./cmd/obserp-cli) supervises the stack without Wails or its webview. [`site/`](../site) contains the public brochure. See [operational close and statutory accounting](../docs/obserp/LEGAL_CLOSE.md).

### Local Data Factory access

On the machine running obserpd, select the same Data Factory store as the daemon (`DATA_FACTORY_HOME`, default `~/.data-factory`). The machine administrator binds its existing contents to one workspace with `obserp-cli data-factory bind-workspace <workspace-uuid>`. Until binding, Data Factory HTTP requests from signed-in users receive 403 and AI chat omits the local graph. Binding the same UUID again is safe. A different UUID is rejected. Owners and admins of the bound workspace can access the corpus. Use a separate store for another workspace.

On macOS and Linux, keep the store in an owner-only directory (0700) to protect SQLite journal files. The local CLI can index additional folders. HTTP scan roots must be eligible workspace folders under the configured home.

Offline source entrypoint (Go toolchain pinned in `go.mod`):

```sh
cd obserp
go run ./cmd/obserp-cli check
go run ./cmd/obserp-cli cutover
CGO_ENABLED=0 go build -trimpath -buildvcs=false -o ../dist/obserp-cli ./cmd/obserp-cli
```

`check` validates local endpoint and port policy offline. `cutover` without a subcommand prints a plan. The `dry-run`, `apply` and `rollback` subcommands contact loopback databases. Use the packaging workflow to assemble a portable bundle.

For a **current-source assembled** macOS app, the headless CLI is `/Applications/obserp.app/Contents/MacOS/obserp-cli` and resources are `Contents/Resources/bundle`; Linux tar.gz places `obserp-cli` beside `obserp` and `bundle/`; Windows installs `obserp-cli.exe` beside `obserp.exe`. Do not modify a signed app in place. Exact desktop/source assembly, server account/systemd setup, local-first onboarding, private Tailscale HTTPS and recovery commands are in [`BUNDLE.md`](../docs/obserp/BUNDLE.md#headless-server-installation-and-private-access).

`obserp-cli serve` runs in the foreground; Ctrl+C gracefully stops its owned children. `obserp-cli stop` targets the configured profile only, not every process with that name. Use a private absolute `OBSERP_DATA` and distinct ERP/API/Auth/REST/PG ports for parallel profiles. Settings persist in `OBSERP_DATA + ".secrets/runtime.json"`. The first public account becomes machine operator and workspace owner automatically on desktop and server installs. Public signup then closes; an owner or admin invites further accounts. An unconfigured upgrade uses the oldest active owner as operator. Normal login/MFA uses the same-origin native Auth relay, not direct public Auth.

`obserp-cli models` lists local weights; `obserp-cli pull-model` or `obserp-cli pull-model qwen3.5:9b-q4_k_m` explicitly installs chat/assistant-image default GGUF (6,550,825,550 bytes), while `obserp-cli pull-model qwen3.5:4b` installs separate OCR (3,973,305,013 bytes). Named pull/removal must be catalog/platform-allowed. Browser host mutations require owner/admin plus an OS-enrolled operator UUID; workspace ownership alone is insufficient. No startup weight pull, silent model fallback, prompt truncation or cloud fallback. Chat requires portable bounded-context GGUF, not the bare Mac 9B alias that may resolve to MLX; separate OCR may use local MLX. `OLLAMA_MODEL` and `OCR_MODEL` are separate selectors; restart after changing them. Plan 24 GB+ RAM for chat or 12 GB for OCR plus ERP, not cross-host measured minima. See the [catalog](./internal/bundle/model_catalog.json) and [measured quality/license boundaries](../docs/local-ai-models.md); no complete current AI quality acceptance has passed. Review original documents and explicit save actions.

The [backup/migration runbook](../docs/obserp/BUNDLE.md#backup-migration-and-recovery) covers `configure-operators USER_UUID [USER_UUID...]`, `configure-operators off`, offline `secure-db`, DB-only versus full cold backup, and administrator-SQL restore risk. Source implementation is not completed recovery/mobile/page acceptance proof.

## Native macOS network collector

`/network` is an owner/admin page inside the existing desktop ERP. React/Three.js renders the view; **Go collects connections**, without a Node.js agent on monitored Macs.

Apply `db/migrations/20261106090000_network_visibility.sql` through the normal migration process before opening the new page. Do not reset an existing database. Source changes do not update an already installed application.

1. In **Network 3D → Live telemetry**, enroll each authorized Mac and download its private `bbn-collector.json`. The device credential is returned once, stored hashed, and excluded from graph/snapshot responses.
2. Remote Macs need a reachable **HTTPS ERP origin**. The desktop loopback URL is not remotely accessible. Use the [private front-door runbook](../docs/obserp/BUNDLE.md#private-tailscale-https-without-replacing-other-services) and `obserp-cli configure-public-origin https://EXACT_HOST:PORT` for native mode, then restart; do not expose Auth/REST/DB/model ports. A separately managed non-native server uses its reviewed `NEXT_PUBLIC_APP_URL`. HTTP is permitted only on loopback for testing.
3. Build and run the native collector explicitly:

   ```sh
   cd obserp
   go build -o /tmp/obserp-network ./cmd/obserp-cli
   chmod 600 ~/Downloads/bbn-collector.json
   /tmp/obserp-network network-collector --config "$HOME/Downloads/bbn-collector.json" --once
   # Omit --once for snapshots every 30 seconds. Ctrl+C stops the process.
   ```

   Build toolchain: Go 1.27.5. Monitored Macs need the binary, not Go or Node.js. The rebuilt Wails executable also accepts `--network-collector --config ABS_PATH [--once]`, before launching any window/services. Config must be an absolute-path, current-user-owned regular file, mode `0600` or stricter; symlinks are rejected. Never share the credential.
4. Set allowed IPv4/IPv6 **CIDRs** in ERP. Empty policy means **unknown**, not trusted. Revoke a device to reject subsequent reports immediately.

Coverage and privacy:

- Only enrolled Macs are observed; other ERP clients are unmonitored. Enrollment is not hardware attestation or proof of a user ERP session.
- `/usr/sbin/lsof` snapshots established TCP sockets visible to the collector's OS account. Short-lived connections and privileged processes may be missed. No automatic startup, elevation, SSH, scanning, or packet capture.
- Only the latest snapshot is stored, not traffic history. Missing/stale reports (>120 seconds) and truncation at 500 sockets produce coverage gaps. Collection errors do not send a success heartbeat.
- Metadata: IP/port, process basename, PID, evidence ID, capture time. No arguments, credentials, environment, raw logs, payloads, or byte counts. Treat even metadata as sensitive.
- Dashed arrows are collector reports; TCP initiation direction is unknown. Allowed destinations are not a “safe” verdict. Policy is for review, not a firewall or DLP. Encryption prevents identifying whether a connection carries ERP data.
- All five rules produce **รอคนตรวจ** only. Real TCP snapshots cannot prove SSH authentication; the three SSH rules use separately labelled sample events.

`/network-preview` is sample-only and returns 404 unless server environment `ERP_NETWORK_PREVIEW=1` is explicitly set. It never loads workspace telemetry.

```sh
go test ./internal/networkcollector ./cmd/obserp-cli
OBSERP_NETWORK_COLLECTOR_SMOKE=1 go test ./internal/networkcollector -run '^TestMacOSLiveCollectorToIsolatedSink$' -count=1 -v
```

The opt-in smoke sends real local metadata to an ephemeral loopback test sink, never an existing ERP workspace.

## Pull request and release checks

The [PR workflow](../.github/workflows/pr-ci.yml) always classifies the diff, checks documentation evidence links and scans repository history for secrets. The [path plan](../.github/scripts/pr-ci.mjs) selects lint, typecheck, the UI build, Go and JavaScript tests, and the browser, UI sweep, macOS desktop, bundle and artwork jobs. The extension skip is case-sensitive for lowercase `.md` and `.mdx`. Under `obserp/`, `.MD` and `.markdown` still select fast checks. Fast checks cross-compile Windows amd64 `obserp` (desktop/production), `obserp-cli`, `obserpd` and `obserp-image` plus Linux amd64 `obserp-cli`, slim-bundle `obserpd` and `obserp-image`, all with CGO disabled. The PR bundle call uses bundle-only mode with Linux and Windows disabled. The cross-build step covers compilation. Linux GTK/WebKit desktop builds, platform runtime tests, installer smokes and signing are outside its scope.

The [release workflow](../.github/workflows/obserp-release.yml) builds or verifies reusable installer proofs for macOS arm64, Windows x64 and Linux amd64 (tarball and AppImage). Linux arm64 is outside that matrix. Installer smokes cover built artifacts. See the [root README](../README.md#install) for signing requirements.
