# Pre-release verification matrix

This page replaces the standing owner checklist #778. Each item is an owner check that needs a physical device, a real external service or the installed app. `scripts/qa/release-readiness.mjs` maps every item to the checked-in source and the automated tests that cover its software side. The owner then works through the device side once per desktop release, at the `boombignose-v*` tag cut, instead of keeping a long-lived issue open.

A passing check proves that the mapped source, tests, release signer and installer scripts are in the release commit. It does not prove that a phone, mailbox, bank sandbox or Revenue Department program accepted anything. Those results come only from the owner pass below.

## Run the check

```sh
node scripts/qa/release-readiness.mjs           # Markdown checklist for the release notes
node scripts/qa/release-readiness.mjs --check   # exit 1 when anything mapped is missing
node scripts/qa/release-readiness.mjs --json    # full report with every mapped path
```

`--check` fails when any of these is missing:

- a mapped source or test file, or a mapped test that is not a recognized automated test (Vitest, Go, Flutter, Playwright, pgTAP, Node test, Python or PowerShell test);
- a valid `obserp-release` `ssh-ed25519` line with `namespaces="obserp-release"` in [`.github/release-allowed-signers`](../../.github/release-allowed-signers);
- `packaging/windows/obserp.nsi` or `packaging/macos/make-dmg.sh`;
- this page, or a mention here of any prerequisite or item number.

`scripts/qa/release-readiness.test.mjs` runs the check against the repository and against broken fixtures. `pnpm test:qa` runs it, so PR CI, Linux CI and the desktop shell workflow gate every commit that can become a release commit.

## Prerequisites

| Issue | Resolved by | What it unblocks |
| --- | --- | --- |
| #752 | PR #806 | The desktop forwards operator mail and Apple push settings to the bundled server, and the supervisor runs the `/api/cron/*` routes on loopback with a per-install secret. See `docs/obserp/BUNDLE.md`. Needed by every notification item. |
| #470 | PR #801 | `SHA256SUMS.sig` is signed with the `obserp-release` key, and Windows users follow the interim SmartScreen guidance after checking hashes. See `docs/obserp/RELEASE.md`. Authenticode still needs a paid certificate, so Authenticode-specific checks stay pending until one exists. |
| #753 | PR #806 | `OBSERP_UPDATE_FEED_URL` enables in-app updates from a public feed. Without it, Settings shows numbered manual-upgrade steps. See `docs/obserp/UPDATE.md`. Install the release under test manually or through the feed. |

## Matrix

Coverage lists the kinds of automated test mapped to the item; `--json` lists the files.

### Desktop (macOS)

| Issue | Owner check | Coverage |
| --- | --- | --- |
| #668 | Rounded icon in Finder and the Dock after a normal update | Python (ICNS pixels at every size) |
| #700 | Upgrade from an older build: editing, operator access and first signup | Vitest, Go, Playwright |
| #703 | Native fullscreen, zoom and resizing (`docs/qa/desktop-window.md`) | Go, Vitest |
| #586 | Local drive over the private link from a second device and the phone | Vitest |
| #619 | AI tool-call log with the live local model | Vitest, pgTAP |
| #751 | Offline sign-in and second-step passkeys in the system browser | Vitest, Go |
| #698 | Upgraded installed app: type right after a page opens (sign-in included) and save; the text is kept and no field freezes | Vitest, Playwright |

### Mobile (physical phone)

| Issue | Owner check | Coverage |
| --- | --- | --- |
| #624 | Approvals inbox | Flutter, Vitest |
| #646 | Paired phone desktop-agent chat | Flutter, Vitest |
| #656 | Offline expense capture | Flutter, Vitest |
| #602 | USB scanner and phone camera | Flutter, Vitest |
| #688 | Google sign-in and authenticators on real devices | Vitest, Flutter |

### Notifications and delivery (needs #752)

| Issue | Owner check | Coverage |
| --- | --- | --- |
| #562 | Team chat notifications on a physical phone | Vitest, Flutter |
| #613 | Clinic reminder and practitioner push receipt | Vitest |
| #626 | Sign-in alert delivery | Vitest |
| #627 | iOS push provider and physical-device delivery | Vitest, Flutter |
| #636 | Notification email and channel preferences | Vitest |
| #597 | Customer reminder delivery and scheduler | Vitest |
| #557 | Inbox retention scheduling and connected channels | Vitest, pgTAP |
| #553 | POS PromptPay recipient and receipt delivery | Vitest |

### Thai tax, payroll and banking (external programs)

| Issue | Owner check | Coverage |
| --- | --- | --- |
| #547 | PND.3 / PND.53 trial import into RD Prep | Vitest |
| #606 | PND.1 / PND.1 Kor files and the 50 bis print, with an accountant | Vitest |
| #603 | Printed vendor withholding certificates, reviewed by an accountant | Vitest, Playwright |
| #554 | SSO 1-10 file in the SSO validation program, and SSF imports | Vitest |
| #617 | Payment-slip authenticity against a bank sandbox | Vitest, Playwright |

### Identity

| Issue | Owner check | Coverage |
| --- | --- | --- |
| #663 | OIDC with the deployment identity provider (web deployment only; the desktop returns 503) | Vitest, pgTAP, Node |

### Windows and Linux (needs #470)

| Issue | Owner check | Coverage |
| --- | --- | --- |
| #694 | The next Windows setup installs and answers `/api/health` | PowerShell, Go, Node |
| #696 | The installer on the PC that reported #694, under its own security policy | PowerShell, Node |
| #198 | 1.5.x features on Windows, macOS and Linux installed releases | Node, Playwright |

The original issues are closed and keep their full steps. Open the issue for an item when you run it.

## Release-cut tag smoke

1. On the validated release commit, with CI green, run the checks below. Replace the iOS destination name with an available iOS simulator if needed.

   ```sh
   node scripts/qa/release-readiness.mjs --check
   pnpm test:qa
   (cd obserp && go test ./...)
   xcodebuild test -project mobile/ios/Runner.xcodeproj -scheme Runner \
     -destination 'platform=iOS Simulator,name=iPhone 18 Pro'
   (cd mobile/android && ./gradlew testDebugUnitTest)
   pnpm test && pnpm --dir ui build
   ```

2. Save the checklist with `node scripts/qa/release-readiness.mjs > owner-checklist.md` and paste it into the draft's `notes.md` under **Owner verification**.
3. Tag, create the draft and dispatch `obserp-release.yml` as described in `docs/obserp/RELEASE.md`. Its installer jobs smoke health, signup and sign-in on each platform before upload.
4. Install the draft's build on the owner's devices manually, or through the update feed when one is configured. Use disposable profiles with synthetic data. Keep the running production profile, the reviewer profile, the installed app and existing device pairings unchanged unless the item says otherwise.
5. Work through the checklist. Record only pass or fail, the app and OS versions, and sanitized failure text. Never record credentials, tokens, recipient addresses, account identifiers or private hostnames.
6. File each failure as a new bug issue that names the item number. A failure on the draft blocks publishing it. Checks that need the published update, such as #668, are recorded in the release notes after publishing.

The scheduled installed-release matrix (`qa-matrix.yml`) stays disabled under the #762 decision; this smoke does not re-enable it.
