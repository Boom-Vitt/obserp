<!-- codex-project-context:begin v1 -->
## Mobile package instructions

Use the repository-root context bundle (`python3 ../.project-memory/read.py` from
`mobile/`, or `python3 .project-memory/read.py` from the repository root). Do not
create a separate `mobile/.project-memory/` directory.
<!-- codex-project-context:end v1 -->

## Workflow and invariants (v2.1.0 native shell + Go `obserpd`)

- Mobile iOS, iPadOS, Android Phone, and Android Tablet run the **exact same v2.1.0
  Cream Ledger SPA (`../ui`) and pure-Go `obserpd` Sovereign Kernel (`../obserp/cmd/obserpd`)**
  as the macOS/Windows/Linux Wails desktop app — hosted inside thin native `WKWebView`
  (`mobile/ios/Runner`) and Android `WebView` (`mobile/android/app`) shells with zero Dart/Flutter.
- Keep `MARKETING_VERSION` in `ios/Runner.xcodeproj/project.pbxproj`, `versionName` in
  `android/app/build.gradle.kts`, and `AppVersion` in `../obserp/internal/update/version.go`
  strictly synchronized (`2.1.0`).
- Preserve the iOS bundle identifier (`org.boombignose.bbnMobile.app`), development team
  (`YOURTEAMID`), and Android application ID (`org.boombignose.bbnmobile.app`).
- Navigation inside the native WebViews permits only the in-process loopback `127.0.0.1`
  `obserpd` port, private Tailscale HTTPS on port 443 (`*.ts.net`), and the fixed reviewer
  demo `https://obserp-dev.example.ts.net:10000`.
- Before committing changes affecting mobile/UI/kernel, run:
  - `pnpm --dir ui build && pnpm --dir ui test`
  - `cd obserp && go test ./cmd/obserpd`
  - `xcodebuild -project mobile/ios/Runner.xcodeproj -scheme Runner -sdk iphonesimulator build`
