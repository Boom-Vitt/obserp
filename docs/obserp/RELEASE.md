# Release assets for obserp

Repository: https://github.com/Boom-Vitt/obserp

Trusted release policy (2026-11-16): release events require Developer ID signing, Apple notarization and Gatekeeper acceptance on macOS, plus a valid timestamped Windows publisher signature. Windows signing is not yet provisioned, so a trusted desktop release remains blocked. The OpenSSH key that signs `SHA256SUMS.sig` was provisioned on 2026-11-18 (#786, #470); see [Release signing key](#release-signing-key). Main/PR test artifacts may still be ad-hoc or unsigned; they are not trusted release installers. GitHub Actions budget availability is also required. Never publish a draft to work around either prerequisite.

`.github/workflows/obserp-release.yml` builds the Wails window on GitHub-hosted runners:

- `obserp-windows-x64-setup.exe` from NSIS on `windows-latest`. Test builds are currently unsigned; release mode rejects them until Authenticode signing is integrated. It installs `obserp.exe` (Windows GUI subsystem) and `bundle\` beside it: `node.exe`, `erp\server.js`, portable Postgres, `auth\auth.exe`, `postgrest\postgrest.exe`, and `ollama\ollama.exe` without the CUDA runners and without model weights. Compression is off. A silent install in CI checks those paths, then the smoke boots that directory.
- `obserp-macos-arm64.dmg` builds on `macos-15`. Release and tag builds are Developer ID signed and notarized; pull request and `main` builds are ad-hoc signed, see [the CI pipeline](../ci/pr-pipeline.md#runners). Its app contains the native executable under `Contents/MacOS` and pinned Node/Postgres/Auth/PostgREST/Ollama plus ERP under `Contents/Resources/bundle`. Nested Mach-Os, the main executable and outer app are signed inside-out, then deeply/strictly verified before imaging and again after mounting/copying. With the signing secrets below, the signatures are Developer ID with the hardened runtime and the disk image is signed, notarized and stapled; without them every signature is ad-hoc. The smoke uses a writable copied app without modifying its signed payload.
- `obserp-linux-amd64.tar.gz` contains the Linux window binary named `obserp` and `bundle/`, including `bundle/ollama/bin/ollama` without the CUDA runners. It needs the system WebKitGTK 4.1 libraries. CI extracts the archive and smokes that tree.
- `obserp-linux-amd64.AppImage` wraps that same binary and copies `bundle/` to `usr/bin/bundle`. It also needs WebKitGTK 4.1. It does not bundle Docker. The Postgres data directory stays in the home directory. CI extracts the AppImage and smokes that tree. The tarball smoke and the AppImage smoke share one runner. The smoke waits until `127.0.0.1:3100`, `54329`, `54321`, `54323`, and `54324` can be bound again. A connect check misses `TIME_WAIT`, and PostgREST then exits with `Address in use`. Workflow run [40575390744](https://github.com/Boom-Vitt/obserp/actions/runs/40575390744) failed that way after the tarball smoke had already printed `signin ok`.
- `SHA256SUMS` must cover all four installers and their SBOMs, and `SHA256SUMS.sig` must verify against the trusted release key. See [SBOMs and signed SHA256SUMS](#sboms-and-signed-sha256sums). Trusted releases require Windows, macOS, the Linux tarball and AppImage; a missing platform or failed signing check leaves the release a draft.

Settings can install a newer release from inside the window on macOS Apple Silicon, Windows x64 and Linux x64 (AppImage or tarball). The check, download, SHA-256 verify, and relaunch are described in `docs/obserp/UPDATE.md`. A release without an installer for the running system says so and links to the release page. Linux has no equivalent publisher signing gate here; Windows release delivery now requires Authenticode verification. See the signing limits below.
- Linux arm64 is not one of those four installers, and since CI became macOS-only (2026-11-24) no workflow compiles the arm64 window; the release workflow does not upload an arm64 tarball or AppImage.

The release workflow runs on pushes to `main`/release tags, manual dispatch and release events. Separate PR workflows call the reusable installer builder. Main/PR runs and manual dispatches with an empty `release-tag` build test Actions artifacts and do not upload release assets.

A desktop release starts at a validated current release commit containing the release workflow and matching version resources. Before tagging, `node scripts/qa/release-readiness.mjs --check` must pass on that commit; the owner device and external-service checklist it prints goes into the draft notes. See [Pre-release verification matrix](../qa/RELEASE-VERIFICATION.md). Create its immutable tag and draft, then request a trusted build against that exact tag. If the tag or draft already exists, verify its commit and omit the corresponding creation command; never move a release tag.

```sh
git tag boombignose-vX.Y.Z <validated-full-release-commit>
git push origin refs/tags/boombignose-vX.Y.Z
gh release create boombignose-vX.Y.Z --draft --verify-tag --title "obserp X.Y.Z" --notes-file notes.md
gh workflow run obserp-release.yml --ref boombignose-vX.Y.Z -f release-tag=boombignose-vX.Y.Z
```

GitHub does not emit `release.created` for a draft, so creating the draft alone does not start its trusted build. [GitHub documents this draft event behavior](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#release). The manual `release-tag` path requires an existing `boombignose-vX.Y.Z` tag, dispatch `--ref` equal to that tag, the live tag commit equal to `github.sha`, and an existing draft release. Every job checks out that fixed SHA. A wrong branch/tag, moved tag, missing draft or published release fails before release changes. This manual path builds fresh installers with Windows and trusted signing mandatory; artifact reuse remains exclusive to release events. Leaving the input empty, for example `gh workflow run obserp-release.yml --ref main`, remains a nonpublishing test build.

The workflow also runs on `release` types `created` and `published`. For release events it marks an incomplete `boombignose-v*` release as a draft so `releases/latest` stays on the previous release. Installer jobs smoke the built files. The upload job runs only when the Windows, macOS, and Linux installer jobs succeeded and the gate asked for a build. It uploads the four installers, one CycloneDX SBOM per installer, `SHA256SUMS`, `SHA256SUMS.sig` and `INSTALLER-TRUST.json`, downloads them again, runs `sha256sum -c` and verifies the signature. It also requests one byte of each asset URL with the workflow token. It leaves the release a draft and does not start the Pages workflow. After that check, `gh release edit <tag> --draft=false --latest` publishes it. Publishing starts the workflow again. When the installers, their SBOMs, `SHA256SUMS`, `SHA256SUMS.sig` and `INSTALLER-TRUST.json` are present, the gate skips only after the live tag SHA and GitHub digests (including `SHA256SUMS` and the SBOMs) match trusted platform smoke proofs and the signature verifies. The download page is refreshed only after the published asset URLs return HTTP 200. Do not publish the draft before the upload. The workflow does not create the draft itself, and it does not replace assets on any other tag.

### Release gate platform switch (`OBSERP_RELEASE_PLATFORMS`)

While CI and releases ship macOS only, the repository variable `OBSERP_RELEASE_PLATFORMS` controls the `gate` job completeness check in [`.github/workflows/obserp-release.yml`](../../.github/workflows/obserp-release.yml) (via [`.github/scripts/release-gate.mjs`](../../.github/scripts/release-gate.mjs)) for `published` `boombignose-v*` releases:

- Unset or `all` (default): enforces the 10-asset rule (four installers, four `.cdx.json` SBOMs, `SHA256SUMS`, `SHA256SUMS.sig`, plus `INSTALLER-TRUST.json` and tag SHA verification).
- `macos`: accepts a published release when the live tag commit matches `github.sha`, `obserp-macos-arm64.dmg` and `SHA256SUMS` are present, and the `SHA256SUMS` line for `obserp-macos-arm64.dmg` matches the asset's GitHub `digest` (`gh release view --json assets`), leaving the release published. A missing DMG, missing `SHA256SUMS`, digest mismatch, or tag commit mismatch still marks it a draft.

`Release policy` (`.github/workflows/release-policy.yml` / `.github/scripts/release-policy.py`) is read-only and still requires all four installers, their SBOMs, and `SHA256SUMS.sig`.

```sh
# Enable macOS-only release gate mode:
gh variable set OBSERP_RELEASE_PLATFORMS --body macos

# Restore the default 10-asset release gate:
gh variable delete OBSERP_RELEASE_PLATFORMS
```

Tag `boombignose-v0.2.0` is the window only. It does not contain `bundle/`. Tag `boombignose-v0.2.1` contains Node, `server.js`, and portable Postgres. It does not contain Auth, PostgREST, or Ollama. Tag `boombignose-v0.3.0` is a non-prerelease from commit `0652c87`. Workflow run [40549096601](https://github.com/Boom-Vitt/obserp/actions/runs/40549096601) packed Node, `server.js`, portable Postgres, Auth v2.197.0, PostgREST v16.5, and Ollama v0.40.11, then printed `health ok`, `signup ok`, and `signin ok` against the extracted tar.gz, the extracted AppImage, the silent NSIS directory, and a writable copy of the mounted DMG. `sha256sum -c` matched the four uploaded files. Tag `boombignose-v0.3.1` does not contain `obserp-cli cutover apply`. Tag `boombignose-v1.0.0` is a non-prerelease of commit `e345808`. It was the release `releases/latest` pointed at before `boombignose-v1.1.0`. It contains that command. Workflow run [40571061823](https://github.com/Boom-Vitt/obserp/actions/runs/40571061823) uploaded its installers. The hashes are in `docs/GOALS.md`. The macOS bundle version and the Windows version resource on that tag are `1.0.0`. That tag was created before the draft-until-upload gate was on `main`, so the release was published at creation and the same run uploaded the files. In this tree those version resources are `1.1.0`. Tag `boombignose-v1.1.0` is a non-prerelease of commit `bd35b6c` and is the release `releases/latest` points at now. It contains the port refusal and the AAL2 rollout. The hashes and the Pages run are in `docs/GOALS.md`. Tag `boombignose-v0.1.1` is the older harness command (`obserp-cli check` and `obserp-cli cutover`). These builds are compiled in CI. They have not been click-tested on a physical machine. There is no paid code-signing certificate.

The window refuses cloud model keys. When `bundle/node` and `bundle/erp/server.js` are present it starts that server. Otherwise it opens `127.0.0.1:3100` only when this ERP already answers there; when nothing listens it says to run `pnpm start`.

Development test builds can use ad-hoc signing. Trusted release delivery requires the signing and notarization checks above.

## macOS signing and notarization

`packaging/macos/make-dmg.sh` reads its signing mode from the environment (`packaging/macos/sign.sh`):

- No `MACOS_SIGN_IDENTITY`: ad-hoc signatures. Forks, pull requests and local builds take this path, and macOS shows the Gatekeeper warning for such a download.
- `MACOS_SIGN_IDENTITY="Developer ID Application"`: every Mach-O, the app and the disk image are signed with the hardened runtime and a secure timestamp. Two things get entitlements: the bundled Node runtime (`com.apple.security.cs.allow-jit`, in `packaging/macos/node.entitlements`), and the window executable `Contents/MacOS/obserp` with the app seal (`com.apple.security.device.audio-input` and `com.apple.security.device.camera`, in `packaging/macos/app.entitlements`) so huddles and meetings can capture in the webview. The CLIs and the other bundled helpers get none. `Info.plist` carries `NSMicrophoneUsageDescription` and `NSCameraUsageDescription`; macOS asks the user once, and `mediacapture_darwin.m` in `obserp/cmd/obserp` grants the loopback ERP page so WebKit does not add a second prompt.
- Notary credentials in addition (`MACOS_NOTARY_PROFILE`, or `APPLE_API_KEY_PATH` with `APPLE_API_KEY_ID` and `APPLE_API_ISSUER_ID`): the image is submitted with `xcrun notarytool submit --wait`, stapled, and must pass `stapler validate` and `spctl -a -vvv -t open --context context:primary-signature` as `Notarized Developer ID`. The mounted app must pass `spctl -a -vvv` the same way. Any other result fails the build.

The `macos` job of `.github/workflows/obserp-installers.yml` runs in the `macos-signing` environment and reads six secrets from it. Add them to that environment, not to the repository secrets: a reusable workflow does not receive repository secrets unless every caller passes them.

| Secret | Content |
| --- | --- |
| `MACOS_CERT_P12_BASE64` | Developer ID Application certificate and private key, PKCS#12, base64 |
| `MACOS_CERT_PASSWORD` | password of that PKCS#12 file |
| `APPLE_API_KEY_P8_BASE64` | App Store Connect API key (`.p8`), base64 |
| `APPLE_API_KEY_ID` | key ID of that API key |
| `APPLE_API_ISSUER_ID` | issuer ID of that API key |
| `APPLE_TEAM_ID` | team ID; the signed app must carry it |

`gh secret set MACOS_CERT_P12_BASE64 --env macos-signing < cert.p12.b64` adds one. With none of the six, test jobs build an ad-hoc image. Release jobs set `REQUIRE_TRUSTED_SIGNING=1` and fail before that fallback. Incomplete signing credentials always fail before signing. The job imports the certificate into a temporary keychain and deletes that keychain and the key file when it ends.

A trusted release reuses only exact-byte smoke proofs for the same source tree that also record successful required macOS/Windows signing checks. Legacy or unsigned proofs force a fresh trusted build; Windows is mandatory. The macOS smoke verifies the copied application seal again after serving runtime routes. Native Next caches live in the private data profile, outside the signed application resources.

To sign on a Mac that already holds the identity and a `notarytool store-credentials` profile:

```
MACOS_SIGN_IDENTITY="Developer ID Application" MACOS_NOTARY_PROFILE=<profile> sh packaging/macos/make-dmg.sh
```

## SBOMs and signed SHA256SUMS

Each desktop release carries, next to every installer, a CycloneDX 1.6 SBOM named `<installer>.cdx.json`, for example `obserp-macos-arm64.dmg.cdx.json`. [`release-sbom.mjs`](../../.github/scripts/release-sbom.mjs) writes it during upload from checked-in pins only. It needs no extra tool and downloads nothing:

- npm: the production dependency closure of `ui/pnpm-lock.yaml`, the SPA that `obserpd` embeds, with lockfile integrity hashes. Dev dependencies and peer-only edges are left out.
- Go: the modules required by `obserp/go.mod` and the Go standard library at its `go` version.
- Bundled runtimes for that installer's platform, as written to `bundle/PROVENANCE` by `packaging/*/assemble-slim-bundle.*`: PostgreSQL with its static OpenSSL and zlib, and Ollama on Windows and Linux, each with the pinned archive or source URL and SHA-256. The slim bundle ships no Node.js, Supabase Auth or PostgREST.

`metadata.component.hashes` holds the SHA-256 of the installer the SBOM describes, and its properties record the source commit and tree. `SHA256SUMS` lists the installers and then the SBOMs. `SHA256SUMS.sig` is an OpenSSH detached signature (`ssh-keygen -Y sign`, namespace `obserp-release`) over `SHA256SUMS`. The only trusted public key is in [`.github/release-allowed-signers`](../../.github/release-allowed-signers) on the default branch. The release policy gate verifies the signature, the checksums and that each SBOM names its installer's hash, so a published release without SBOMs or a valid signature fails it.

To verify a download, with OpenSSH 8.1 or newer:

```sh
tag=boombignose-vX.Y.Z
gh release download "$tag" --repo Boom-Vitt/obserp --pattern SHA256SUMS --pattern SHA256SUMS.sig \
  --pattern obserp-macos-arm64.dmg --pattern obserp-macos-arm64.dmg.cdx.json
gh api -H 'Accept: application/vnd.github.raw' repos/Boom-Vitt/obserp/contents/.github/release-allowed-signers > allowed_signers
ssh-keygen -Y verify -f allowed_signers -I obserp-release -n obserp-release -s SHA256SUMS.sig < SHA256SUMS
shasum -a 256 -c --ignore-missing SHA256SUMS    # Linux: sha256sum -c --ignore-missing SHA256SUMS
jq -r '.metadata.component.hashes[0].content' obserp-macos-arm64.dmg.cdx.json
```

`ssh-keygen` must print `Good "obserp-release" signature for obserp-release with ED25519 key SHA256:<fingerprint>`, the checksum check must print `OK` for the installer and its SBOM, and the hash from `jq` must equal the installer's line in `SHA256SUMS`. Releases published before the key was provisioned on 2026-11-18 have no signature and may have no SBOMs; for those only the GitHub-served SHA-256 can be checked.

### Linux: verify SHA256SUMS.sig and run the AppImage

Without repository access, write the trusted key line yourself instead of fetching `.github/release-allowed-signers`. The line is public and is the same as the one in that file:

```sh
printf '%s\n' 'obserp-release namespaces="obserp-release" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINevH6IifkwEU77lSO3lUfjFHCQfz5sJKt8WIFIf4S06 obserp release signing' > allowed_signers
ssh-keygen -Y verify -f allowed_signers -I obserp-release -n obserp-release -s SHA256SUMS.sig < SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS
```

Check the printed fingerprint against `SHA256:<fingerprint>`. Stop on any failure; do not open the file.

The AppImage needs the execute bit and FUSE:

```sh
chmod +x obserp-linux-amd64.AppImage
./obserp-linux-amd64.AppImage
# No FUSE on this machine (containers, minimal or hardened installs):
./obserp-linux-amd64.AppImage --appimage-extract-and-run
```

`--appimage-extract-and-run` unpacks the image into a temporary directory and runs it from there, so it needs no FUSE mount; installing the distribution's FUSE package and running the image normally also works. The Postgres data directory stays in the home directory either way. The tarball needs neither: extract it and run `./obserp`. Both still need WebKitGTK 4.1.

### Windows: interim SmartScreen guidance

Until a paid, publicly trusted Authenticode certificate is provisioned (see [Windows release prerequisite](#windows-release-prerequisite)), Windows installers carry no publisher signature. SmartScreen then shows "Windows protected your PC" with an unknown publisher. Tell users to:

1. Verify `SHA256SUMS.sig` as above in WSL, Git Bash or another Linux/macOS machine. Windows PowerShell has no `<` input redirection, and Windows PowerShell 5.1 writes `>` output as UTF-16, which breaks `allowed_signers`.
2. Compare `Get-FileHash .\obserp-windows-x64-setup.exe -Algorithm SHA256` with the installer's line in the verified `SHA256SUMS`.
3. Only when both match and their organization's policy allows it, select **More info**, then **Run anyway**. Smart App Control or managed policy may still block the file; that is for their administrator, and nobody should turn the protection off.

This is user guidance only. It does not relax the release gate: a trusted `boombignose-v*` release still requires a valid timestamped Authenticode signature, and the `SHA256SUMS.sig` signature does not replace it.

### Release signing key

Provisioned 2026-11-18 (#786, #470). The trusted line in [`.github/release-allowed-signers`](../../.github/release-allowed-signers) is the ed25519 key `SHA256:<fingerprint>`, comment `obserp release signing`. The matching private key is the `RELEASE_SIGNING_KEY` secret of the `release-signing` environment, which the `reuse` and `publish` jobs use; the owner keeps an offline copy. Release tags must contain the commit that added the line, because the upload job verifies with the tag's copy. Keep that environment restricted to `boombignose-v*` tags with a required reviewer. The workflow cannot enter a passphrase, so the secret holds the key unencrypted.

To check a local copy of the key without printing it, sign and verify a scratch file:

```sh
f=$(mktemp); echo test > "$f"
RELEASE_SIGNING_KEY="$(cat <private-key-file>)" bash .github/scripts/release-signature.sh sign "$f"
bash .github/scripts/release-signature.sh verify "$f"; rm -f "$f" "$f.sig"
```

To rotate, generate a new key on a trusted machine, add its line, replace the secret, and keep the old line so that earlier releases still verify:

```sh
ssh-keygen -t ed25519 -N '' -C 'obserp release signing' -f obserp-release-signing
printf 'obserp-release namespaces="obserp-release" %s\n' "$(cut -d' ' -f1,2 obserp-release-signing.pub)"
gh secret set RELEASE_SIGNING_KEY --env release-signing < obserp-release-signing
```

Merge the new line to `main` through a reviewed pull request. To revoke a compromised key, remove its line; releases it signed then fail verification until they are signed again.

## Windows release prerequisite

Obtain a publicly trusted code-signing certificate/service for the owner's verified publisher identity before adding a signer. No certificate purchase or service enrollment is implied by a release request. Integrate payload signing before NSIS, generated uninstaller signing, then final setup signing with SHA-256 and a secure timestamp. Set `WINDOWS_SIGNING_SUBJECT` to the approved exact certificate subject. The release verifier checks the final setup and installed first-party executables/uninstaller for `Valid` Authenticode status, the approved subject, a timestamp and Microsoft SignTool verification before smoke proofs are recorded. A valid signature establishes publisher identity; SmartScreen reputation may still warn for a new download.

The owner authorizes deployment of new tested Obserp features. Complete validation and trusted-installer checks before publishing each draft. Missing signing access or Actions budget is a release blocker, not permission to lower the gates.
