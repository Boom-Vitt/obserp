# obserp Mobile & Tablet (v2.1.0 Sovereign Kernel)

Native iOS, iPadOS, Android Phone, and Android Tablet shells for **obserp v2.1.0**, built on the exact same architecture as the Wails desktop app:

1. **Shared Cream Ledger v2.1.0 UI (`../ui`):** All 29 ERP routes, Three.js 3D Worlds (Warehouse 3D, Blueprint, Network, Company World), Virtual Ledger, and Local AI Studio (RAG, Vision OCR, Long-Term Memory), with adaptive phone (`< 840px` slide-over drawer + bottom tab bar) and iPad/Tablet (`>= 840px` rail + split view) layouts and native safe-area insets.
2. **Embedded Go `obserpd` Sovereign Kernel (`../obserp/cmd/obserpd`):** Compiled as an in-process static C-archive (`libobserpd_mobile.a`) on iOS/iPadOS via `../packaging/mobile/xcode-build-go.sh` and JNI shared library (`libobserpd_mobile.so`) on Android/Tablet via `../packaging/mobile/build-android-jni.sh`. Runs on `127.0.0.1:<ephemeral>` with AEAD-encrypted local SQLite (`HarnessDB`), `CookieVault` NativeAuth, and `zstd+CBOR` SyncMesh.
3. **Thin Native OS Shells (Zero Flutter / Zero Dart):**
   - **iOS & iPadOS (`mobile/ios`):** Swift `WKWebView` + `ASWebAuthenticationSession` (`obserp-auth://complete`) + APNs (`MobilePushState`), Bundle ID `org.boombignose.bbnMobile.app`.
   - **Android & Tablet (`mobile/android`):** Kotlin `WebView` + StrongBox hardware check + strict `network_security_config.xml`, Application ID `org.boombignose.bbnmobile.app`.

## Build & Run

### 1. Update Embedded Cream Ledger UI (if `../ui` changed)
```sh
pnpm --dir ui build
```

### 2. iOS & iPadOS Simulator
```sh
xcodebuild -project mobile/ios/Runner.xcodeproj -scheme Runner -configuration Debug -sdk iphonesimulator build
```

### 3. Android Phone & Tablet JNI + APK (requires Android SDK + NDK + JDK 17+)
```sh
sh packaging/mobile/build-android-jni.sh
```
