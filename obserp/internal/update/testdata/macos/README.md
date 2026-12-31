# Verify a macOS update handoff

## Isolated fixture on Apple Silicon

From the repository root:

```sh
cd obserp
go test -race -count=1 -v ./internal/update -run 'TestMacSignedUpdateHandoff|TestNativeMenuCancelRetryAndSingleHandoff'
go test -count=1 -tags 'desktop,production' ./cmd/obserp -run TestMacWindowMenuKeepsEditingAndFullscreenShortcut
```

The fixture creates two ad-hoc-signed background apps with a unique bundle ID, a private profile, a real DMG, and a loopback HTTPS feed. It runs the old executable, records its coordinated quit, and uses real Launch Services to reopen the replacement. Both processes report their PID, signed revision, bundle ID, resolved executable and profile. After the restart it issues two more Launch Services opens and resolves a Foundation bookmark created before the update. It checks the installed directory file ID, original root metadata, one new process, the old PID's exit, the preserved record, signature and version checks, rejection of a separately identified app, and rollback after an injected seal failure. The test exits its own fixture processes. The menu test checks registration in the real menu constructor. Interactive dialogs, a full ERP boot, migrations and Gatekeeper assessment require a real application.

## Exact installed path with one authorized installation owner

Use a dedicated macOS test account or a single-writer maintenance window. The starting **signed real app** must include both the native menu and the matching signed `obserp-cli` with directory-exchange support. Use a real, locally built, signed candidate DMG with the same app identity and a strictly newer embedded release version. The current app and candidate must satisfy the same signing requirement for a Developer ID run. Keep the single writer's copy of the original signed app outside the installation folder. Use the owner's prepared, isolated working ERP profile and its assigned private ports. Keep the production user's session closed for the entire installed-path test.

1. Prepare a temporary feed. Set `QA_DMG` to the local candidate, `QA_VERSION` to its actual signed `CFBundleShortVersionString`, and `QA_CERT`/`QA_KEY` to a preexisting test TLS certificate and key trusted by this account for `localhost`. With Python 3.14 or newer, run the following in a test terminal:

   ```sh
   feed_dir=$(mktemp -d)
   release_dir="$feed_dir/boombignose-v${QA_VERSION:?}"
   mkdir "$release_dir"
   cp "${QA_DMG:?}" "$release_dir/obserp-macos-arm64.dmg"
   (cd "$release_dir" && shasum -a 256 obserp-macos-arm64.dmg > SHA256SUMS)
   printf '{"tag_name":"boombignose-v%s"}\n' "$QA_VERSION" > "$feed_dir/latest.json"
   python3.14 -m http.server 18443 --bind 127.0.0.1 --directory "$feed_dir" \
     --tls-cert "${QA_CERT:?}" --tls-key "${QA_KEY:?}"
   ```

2. In a terminal with the owner's existing isolated environment and data/service ports, set `QA_APP` to the exact installed path (for example `/Applications/obserp.app`). Start the old app once from that path. If it is already running with the fixture feed, continue in that session. Otherwise have its owner quit it normally before starting it with the feed.

   ```sh
   : "${QA_APP:?}" "${OBSERP_DATA:?set the prepared isolated profile}"
   exe="$QA_APP/Contents/MacOS/obserp"
   OBSERP_UPDATE_FEED_URL=https://localhost:18443 open "$QA_APP"
   ```

3. After the ERP is ready, record one known record in the isolated workspace and capture its PID, installed inode, bundle ID, and revision. The `lsof` command must return exactly one PID. In **Help → Check for Updates…**, choose **Cancel**, verify the PID and version, then try again and choose **Install and Restart**.

   ```sh
   old_pid=$(lsof -t -a -d txt "$exe" | sort -u)
   app_file_id=$(stat -f '%d:%i' "$QA_APP")
   stat -f '%d:%i' "$exe"
   plutil -extract CFBundleIdentifier raw -o - "$QA_APP/Contents/Info.plist"
   go version -m "$exe" | grep 'vcs.revision'
   ```

4. Once the new workspace is ready, capture the following from the same terminal. Require the old PID to be gone, exactly one new PID mapping the exact installed executable, the expected signed candidate version/revision, and the same profile and record. Check the restarted process's `lsof` executable mapping against the installed inode if the process path is in doubt. Where the build omits Go VCS metadata, compare the installed executable hash with the candidate executable in its mounted signed DMG.

   ```sh
   ! ps -p "$old_pid" >/dev/null
   open "$QA_APP"
   open "$QA_APP"
   test "$(stat -f '%d:%i' "$QA_APP")" = "$app_file_id"
   new_pid=$(lsof -t -a -d txt "$exe" | sort -u)
   ps -p "$new_pid" -o pid=,lstart=,comm=
   lsof -a -p "$new_pid" -d txt "$exe"
   stat -f '%d:%i' "$exe"
   codesign --verify --deep --strict "$QA_APP"
   plutil -extract CFBundleIdentifier raw -o - "$QA_APP/Contents/Info.plist"
   plutil -extract CFBundleShortVersionString raw -o - "$QA_APP/Contents/Info.plist"
   go version -m "$exe" | grep 'vcs.revision'
   shasum -a 256 "$exe"
   ```

Stop the local feed with Control-C. Any restoration of the original installation should follow the same owner-controlled quit, process-exit check, replacement and reopen sequence. A raw Finder or QA bundle swap during a live session bypasses the updater and its shutdown callback.
