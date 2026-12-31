# In-app update

## Native macOS desktop

On Apple Silicon, choose **Help → Check for Updates…** in the macOS menu bar. The app checks the configured HTTPS feed or the public GitHub release endpoint. A newer release offers **Cancel** (the default) and **Install and Restart**. Save your work before confirming. An offline, current, or inaccessible release leaves the session open. For private GitHub releases, configure the HTTPS feed described below or use the manual installation procedure.

The native menu and the legacy loopback Apply route share one installation lock. The helper verifies the DMG checksum, the signed app's identity and release version, and the copied application's seal before requesting a normal GUI quit. A Developer ID install also requires the replacement to satisfy the current app's designated signing requirement. After the old process exits, the signed CLI atomically exchanges the complete staged and installed `Contents` directories. The installed `.app` keeps its directory file ID, permissions and Finder metadata. Launch Services reopens that same directory with the inherited profile. An installation or launch-request failure reopens the previous app after restoring it. An accepted launch request cannot diagnose a subsequent startup crash.

The Finder DMG contains a drag-to-Applications shortcut. For a manual upgrade, quit the running app normally, wait for it to exit, then replace and reopen it. Copying files over a live app outside the updater can leave the old process running from an earlier executable. Reopening the bundle can focus that process. The native restart fixture and the single-writer installed-path procedure are in the [macOS update test guide](../../obserp/internal/update/testdata/macos/README.md).

## Legacy bundled ERP

The published installer stays on the previous tag until someone creates `boombignose-vX.Y.Z` and `.github/workflows/obserp-release.yml` uploads the installers (macOS DMG, Windows setup, Linux AppImage and tarball) plus `SHA256SUMS`. This tree's `APP_VERSION`, Go desktop helper, macOS bundle version, and Windows version resource are `1.4.4`. Creating the tag is a separate step after merge. The workflow does not create the tag.

Windows installers are unsigned. The macOS app and its nested native runtimes are signed and checked with `codesign --verify --deep --strict`; runtime resources live under `Contents/Resources/bundle` so signing does not treat JavaScript/SQL as executables. A release built with the signing secrets is Developer ID signed, notarized and stapled; any other build is ad-hoc signed (see `RELEASE.md`). There is no Authenticode certificate.

## What the operator does

1. Open the obserp window. A browser tab on the same port cannot replace the program.
2. Sign in as an owner or admin and open Settings. The update card is under the local-model card.
3. When the desktop window is online, it checks after launch and at most once every six hours. A newer version opens **มีอัปเดตใหม่ / Update available** with release notes, **ดาวน์โหลดและติดตั้ง / Download and install**, and **ข้ามรุ่นนี้ / Skip this version**. Settings has **ตรวจอัปเดตอัตโนมัติในแอปเดสก์ท็อป / Automatically check for desktop updates**. Manual **ตรวจอัปเดต / Check for updates** works even when automatic checks are off or the version was skipped.
4. Choose ดาวน์โหลดและติดตั้ง / Download and install. This works on macOS Apple Silicon, Windows x64 and Linux x64. Other platforms see the release-page link only.
5. The window quits and opens again on the new version. Postgres data in `~/.local/share/boombignose/pg` is not inside the app folder and is not replaced.

## Automatic checks and privacy

Only the version dock schedules automatic checks, after the local desktop helper is discovered. Hosted servers without the helper do not automatically contact GitHub. The first check waits ten seconds; a local timestamp limits subsequent attempts to once per six hours, including page reloads. Reconnection can trigger a due check. Offline machines and failed automatic requests show no message. Installation always requires a click and the existing local operator authorization.

The check makes an anonymous `GET` to `https://api.github.com/repos/Boom-Vitt/obserp/releases/latest`, or to `latest.json` on the configured feed (below), with generic `User-Agent: obserp`. It refuses redirects and sends no authentication, cookies, installed version, settings, hostname, or device identifier. GitHub or the feed host necessarily sees the network source IP. Installer and checksum downloads use only the documented release URLs and redirect host allowlist. No telemetry endpoint is added.

## Private repository and the public release feed (#753)

`Boom-Vitt/obserp` stays private, so GitHub answers the anonymous check with 404. The Settings card and the version dock then show numbered manual-upgrade steps (`state: "manual_upgrade_required"`) instead of an error: download the installer for this system and `SHA256SUMS` from the release page while signed in to an account with access, check the hash, quit obserp, install over it, and open it again. The data directory is not inside the app and is not replaced. Automatic checks stay silent in this state.

To turn in-app updates back on, the operator sets `OBSERP_UPDATE_FEED_URL` to a public HTTPS base URL (no credentials, query or fragment) in the launcher environment. The feed serves:

| Path under the feed | Content |
| --- | --- |
| `latest.json` | The GitHub release object for the newest release, at least `{"tag_name":"boombignose-vX.Y.Z","body":"notes"}` |
| `boombignose-vX.Y.Z/SHA256SUMS` | The release checksum file |
| `boombignose-vX.Y.Z/<installer>` | `obserp-macos-arm64.dmg` and the other installers, with the same names |

With a feed, the release page link is `boombignose-vX.Y.Z/` under the feed; `html_url` and asset URLs in `latest.json` are ignored. Downloads and redirects must stay on the feed's own HTTPS host. The tag format, newer-version check, `SHA256SUMS` match in the ERP and again in the helper, and the macOS `codesign --verify --deep --strict` check are the same as for GitHub. An invalid feed setting is refused rather than falling back to GitHub, and a feed that does not answer shows an error so the operator can fix it.

Release notes render as bounded plain text. HTML, Markdown images, and embedded links do not load remote resources. The release-page link opens only when selected.

The automatic toggle, skipped version, and last-check time stay in this webview's local storage. They are not organization settings and are not sent to a server. Skipping one version allows a later version to prompt. Manual checks ignore the toggle and skipped version. Clearing webview storage resets the preferences. If storage is unavailable, preferences last only for the current session. Other browser profiles have separate preferences.

## What the helper accepts

`GET /v1/status` returns `{"apply": bool, "file": "<asset for this OS>"}`. The ERP downloads that file, checks it against `SHA256SUMS`, then calls `POST /v1/apply {version, file}`. The helper accepts only the file that belongs to the running OS and architecture, otherwise it answers 400 `request`:

| Running on | `file` |
| --- | --- |
| macOS arm64 | `obserp-macos-arm64.dmg` |
| Windows x64 | `obserp-windows-x64-setup.exe` |
| Linux x64 | `obserp-linux-amd64.AppImage` when `$APPIMAGE` names an existing regular file, else `obserp-linux-amd64.tar.gz` |

On Linux the helper accepts either name but applies the AppImage only when the app runs from an AppImage and the tarball only when it does not. Every platform re-hashes the staged file against the `SHA256SUMS` it fetches itself before anything runs. Unsupported platforms (`AssetFor` returns an empty name, `apply` is false) answer 409 `deferred`.

## What the app does on macOS Apple Silicon

1. The desktop process listens on `127.0.0.1` and a random port. It passes that URL and a random token to the bundled ERP process. The browser does not receive the token.
2. The ERP downloads `SHA256SUMS` and `obserp-macos-arm64.dmg` from `https://github.com/Boom-Vitt/obserp/releases/download/boombignose-vX.Y.Z/`. Redirects are limited to GitHub's release hosts. The file is hashed while it is written under `~/.local/share/boombignose/updates` and kept only when the hash matches `SHA256SUMS`.
3. The helper reads that file again, fetches `SHA256SUMS` itself, and refuses the file when the hash differs or the version is not newer than the helper's `AppVersion`.
4. It mounts the image read-only, validates the application identity, version, signature and required `Contents/Resources/bundle` files, stages the app intact in a private folder beside the installation, verifies that copy, and starts the relaunch script in its own session.
5. The script waits for the desktop process to exit, exchanges the two signed `Contents` directories on the same volume, verifies the installed signature, and opens the exact path. The updater requires a writable package directory with a real `Contents` as its sole entry and a compatible signed CLI. It refuses an incoming package with root metadata that it cannot retain. Verification or launch-request failure restores and reopens the previous app. The Postgres data directory stays in place.

A failed checksum leaves the running app in place. The partial download is removed.

## What the app does on Windows x64

1. The helper checks that the staged file is a Windows program (`MZ` header, `PE` signature, at least 1 MiB), that the running copy is an installed `obserp.exe`, that it is not in a drive root or under `%SystemRoot%`, and that its folder is writable by this user. Any failure answers 400 `apply` while the app keeps running.
2. It starts `powershell.exe -EncodedCommand` detached (`CREATE_NEW_PROCESS_GROUP | DETACHED_PROCESS`, no window). The script is a constant; the process ID, installer path, install folder and log path are passed in `BBN_UPD_*` environment variables and are only read, so no path is parsed as code. Because it is not a script file, a machine execution policy does not block it.
3. The script waits up to 90 seconds for the window process to exit, waits 2 more seconds for its children, then runs `obserp-windows-x64-setup.exe /S /D=<current install folder>`. `/S` is the NSIS silent flag. `/D=` must be last and unquoted, which is why the script builds that one argument as a raw string and refuses a folder containing a quote or newline. It retries up to 3 times if the installer exits non-zero, for example while a bundled child process still holds a file.
4. It then starts `<install folder>\obserp.exe`, whether or not the installer succeeded, so the operator is never left without a window. The log is `%USERPROFILE%\.local\share\boombignose\updates\update.log`.

The NSIS script uses `RequestExecutionLevel user` and installs per user (default `%LOCALAPPDATA%\obserp`), so no UAC prompt is expected. The script starts the installer through ShellExecute, so if a future installer asks for administrator rights Windows shows UAC from the non-elevated process instead of failing. The installer is not signed: SmartScreen can warn about it. The operator sees a brief window close, no installer UI, and the app reopening, usually within a minute. The installer overwrites its own files and does not remove files an older version left in `bundle\`. The data directory is outside the install folder and is not touched. The app does not check an Authenticode signature; integrity rests on the SHA-256 match.

## What the app does on Linux x64

AppImage (`$APPIMAGE` set): the helper checks the staged file is a 64-bit x86-64 ELF of at least 1 MiB, copies it to `<AppImage path>.new` in the same folder (so the last step is an atomic rename), and sets mode 0755. It starts `sh` detached with `setsid` and a cleaned environment (no `APPIMAGE`, `APPDIR`, `ARGV0`, `OWD`). The script waits up to 90 seconds for the app to exit, runs `mv -f <path>.new <path>`, and executes the new AppImage. If the move or the executable bit fails it deletes the `.new` file and starts the old AppImage.

Tarball (no `$APPIMAGE`): the running binary must be named `obserp` and its folder must be writable and not a system prefix. The helper extracts the archive in Go into `updates/payload` (no absolute names, `..`, hard links, device files or FIFOs; symlinks only with a relative target inside the payload; no write through a symlink; permission bits kept, setuid/setgid dropped; at most 8 GiB and 200000 entries). It requires `obserp` and `bundle/node`. The script waits for the app to exit, moves the old `obserp`, `obserp` and `bundle` into `<folder>/.boombignose-previous`, moves the new ones in, checks they are executable, starts `obserp` and deletes the backup. If any step fails it puts the old entries back and starts the old app. Other files in the folder are untouched. This replaces those three entries, not the whole folder, so a folder shared with unrelated files is safe.

The Postgres data directory is never part of either path. Linux needs the same system WebKitGTK as the first install.

None of these Windows or Linux flows has been run end to end on a real Windows or Linux machine from this tree; the Go unit tests cover the file-name rules, the extractor, header checks, script arguments and the shell scripts' swap and rollback on a Unix host, and the Windows script is verified only by cross-compiling.

## macOS layout cutover in 1.4.4

Versions through 1.4.3 assumed `Contents/MacOS/bundle`. Their old update helper cannot stage the new Resources layout. Upgrade those installations to 1.4.4 by replacing the app from the verified DMG (preserve `~/.local/share/boombignose/pg` and back it up first). The 1.4.4 helper uses the signed Resources layout for subsequent updates. No legacy runtime-directory alias is installed.

## Installs made before the obserp rename

Releases up to `boombignose-v1.5.4` shipped `BoomBigNose-*` installers, `BoomBigNose.app`, and a window binary named `Obserp`. The installed 1.5.4 parser requires the exact former `Boom-Vitt/nose-erp` release-page URL. GitHub's repository redirect returns canonical `obserp` metadata, which that parser rejects before download. Asset aliases cannot repair the installed parser or its old payload and relaunch names. The supported path is one manual installation of obserp. An optional old-repository bridge requires the owner's decision in #651.

1. Quit the old desktop app and stop its owned native stack. Do not run both windows against the same profile.
2. Make a cold backup of the stopped `<DATA>` directory and its sibling `<DATA>.secrets`, if present. Include separately configured attachment storage. Keep the existing OS account, `OBSERP_DATA`, and other profile environment settings.
3. Download the matching `obserp-*` installer and `SHA256SUMS` from the [latest release](https://github.com/Boom-Vitt/obserp/releases/latest). Confirm the asset hash matches before opening it. If the published release still contains only old-named installers, wait for an obserp release; renaming an old download does not upgrade it.
4. Replace the application for your platform as described below. Keep the data and secrets directories in place.
5. Open obserp with the same profile. Confirm your existing workspace, records, and attachments are available before removing the old application or its backup. Later obserp releases use the private in-app update popup.

- macOS: open `obserp-macos-arm64.dmg`, drag `obserp.app` to Applications, open it, then move the old `BoomBigNose.app` to the Trash. The bundle identifier is unchanged.
- Windows: run `obserp-windows-x64-setup.exe`. Select the existing application folder if it was customized. The default remains `%LOCALAPPDATA%\BoomBigNose`. The installer removes the old `BoomBigNose.exe` and its Start menu shortcut and adds `obserp.exe`.
- Linux: extract `obserp-linux-amd64.tar.gz` into the application folder, or replace the AppImage file. Start `obserp`, then remove the old `BoomBigNose` binary after checking the profile. Keep application files separate from the data profile.

### What is preserved and what is migrated

The rename replaces application files only. It does not copy, move, rename, or reset the data profile. `bundle.DataDir()` keeps `~/.local/share/boombignose/pg` on macOS, Windows, and Linux, or the same absolute `OBSERP_DATA` override. `~` means the home directory of the OS account running the app. Switching accounts or dropping a custom override selects a different profile.

| Existing content | Behavior after application replacement |
| --- | --- |
| PostgreSQL cluster in `<DATA>` | Reused in place, including accounts, business records, and migration history. Pending schema migrations run through the normal startup path. |
| `<DATA>/attachments` | Default attachment storage stays in place. Preserve any custom `OBSERP_FILES_ROOT` separately. |
| `<DATA>/jwt.secret`, `anon.key`, `service.key`, and `inbox-worker.key` | Existing local authentication keys remain in the same profile. |
| `<DATA>.secrets` | Existing database credentials, secure-cluster marker, and `runtime.json` origin/operator settings remain beside the same data directory. |
| Webview state | The rename does not export browser sessions or local storage. Sign in again if needed. Automatic update preferences are local to the new webview. |

Older trust-authenticated clusters need a separate explicit migration to SCRAM. The new app refuses to convert them silently. After the cold backup, use the splash screen's database-upgrade action or the [documented `obserp-cli secure-db` procedure](./BUNDLE.md#backup-migration-and-recovery). The splash action first backs up the stopped data directory, then secures that same cluster and starts the ERP. This changes database authentication, not the data location, and retains existing rows. Preserve the complete backup, including sibling secrets, for recovery. Do not initialize an empty database to bypass an upgrade error.

The `boombignose-v*` tag prefix and `OBSERP_*` environment names remain unchanged. The headless CLI is `obserp-cli`, with the documented deprecated alias for older scripts.

Regression coverage in `obserp/internal/bundle/rename_upgrade_test.go` checks the retained default path and reads an existing synthetic profile through the new app's path, key, credential, and runtime-configuration readers without changing its bytes. The Windows installer-layout test checks that the install section removes only old application files and shortcuts. The separate `TestOfflineLegacyMigrationPreservesExistingRows` integration test covers SCRAM conversion with an isolated PostgreSQL fixture. These tests do not claim a real installed-machine or signed-installer migration.

## Optional bridge for installed 1.5.4 builds

#651 records the owner decision. A release actually served under the old repository name, with old-named assets and compatible inner app/executable names, is the only identified way through the immutable 1.5.4 discovery check. Occupying that repository name can break existing rename redirects and split release history. No such repository, release, or payload is created by #500. The one-time manual upgrade above is the supported path.
