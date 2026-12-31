# Private mobile access

The native iOS and Android shells use the shared ERP server over private Tailscale HTTPS. Install Tailscale, join the organisation’s tailnet, and verify the configured ERP host on port 443. Set OBSERP_MOBILE_SERVER_ORIGIN to the organisation’s HTTPS origin when building a custom client. Port 3443 is reserved for development.

For isolated shell tests, use an explicit QA kernel build with `OBSERP_QA_FIXTURES=1` (Debug on iOS). Normal app builds ignore test seed requests.

## Earlier companion versions

The following describes historical QR pairing and companion features.

## Pair and sign in

1. Sign in on the computer as an **owner/admin** and complete any enrolled authenticator challenge. Open Settings → Link mobile.
2. Generate the five-minute, one-use QR. The QR carries a connection-pairing token and workspace label, **never an ERP login session**. Keep it private.
3. Scan with the companion. It stores a hashed-server-side, connection/status-only device credential in platform secure storage.
4. **Open ERP** opens `/login` on the paired HTTPS origin. Sign in as the phone user's **own** account, with that user's password and enrolled MFA. The QR issuer's identity is never delegated. The WebView permits navigation only within the exact paired HTTPS origin; external links, other tailnet hosts, HTTP and executable schemes are refused.
5. Use the normal workspace switcher/recipient invitation acceptance; pairing does not select or grant workspace membership.

For native remote deployments, open public signup is disabled. An owner/admin creates a normal workspace invitation targeted at the intended email and privately sends its original link. New recipients follow that link → Sign up, choose their own password, then sign in normally and accept the invitation. Registration validates the live pending token, matching email and expiry server-side; it creates only that new user, not a session or membership, and never changes an existing password. Revoked/expired/wrong-email invitations fail. Local-only fresh installations retain normal signup; hosted Supabase retains its configured ordinary signup/confirmation flow. Invitation destinations survive login, signup, email confirmation and MFA navigation.

## Unlink is not browser sign-out

**Unlink** revokes only connection/status pairing access. It does **not** sign out independent ERP browser/WebView sessions, including sessions previously created by older releases. Sign out inside each ERP browser, or use the normal account/session controls as appropriate. Do not treat unlinking a lost phone as revocation of all user login sessions.

Historical `mobile_pairings` and `mobile_devices` tables/rows are retained. Old device tokens now authorize only status. The former `/api/mobile/session` issuer-account magic-link minting endpoint has been removed; upgrade the companion rather than relying on an authentication shim.

## API boundary

| Operation | Endpoint | Authorization |
| --- | --- | --- |
| Issue QR | `POST /api/mobile/pair/start` `{baseUrl?}` | verified owner/admin session, MFA, exact trusted Origin |
| Redeem connection QR | `POST /api/mobile/pair/redeem` `{token,deviceName}` | one-use five-minute token; bounded JSON; browser Origin if present must be trusted |
| Connection status | `GET /api/mobile/status` | device bearer token; returns no account session or ERP records |
| Serve readiness | `GET /api/mobile/serve` | verified session; read-only, names the missing step |
| Publish on tailnet | `POST /api/mobile/serve` | verified owner/admin session, MFA, trusted Origin; loopback backend only, never Funnel |
| List | `GET /api/mobile/devices` | verified owner/admin session, MFA, trusted Origin/Referer |
| Unlink | `DELETE /api/mobile/devices/:id` | verified owner/admin session, MFA, exact trusted Origin; org-scoped |
| Offline expense capture | `GET /api/mobile/expenses` verifies queue scope; `POST` uploads `{clientId,spentOn,category,description,amountBaht,receipt}` with scope headers | verified session, MFA, exact trusted Origin, expenses module, `record:write`; client and receipt keys make retries idempotent |
| Approvals inbox | `POST /api/mobile/approvals` `{action:"list",kind?,offset?}` or `{action:"decide",kind,id,decision,note?}` | the phone user's own verified session, MFA, exact trusted Origin; module access and approval capability per kind; never the device bearer |
| Dashboard numbers | `POST /api/mobile/dashboard` | the phone user's own verified session, MFA, exact trusted Origin; `dashboard` module, then `finance` and `inventory` module access per section; never the device bearer |

Sensitive responses use `Cache-Control: no-store`. Unknown/expired/used pairing codes fail, concurrent consumption is a conditional update, and only token hashes are stored. Possession of a QR during its validity can pair a connection; it cannot log in as its issuer.

## System browser sign-in

The companion opens Google, MFA and authenticator management in the iOS system authentication browser. Complete your own account sign-in and TOTP enrollment, then choose **Continue to mobile app**. For passkeys or recovery-code management, choose the management link and use **Return to mobile app** afterward.

The fixed callback carries only a short-lived code and state. The app validates state and redeems the code with a private verifier over the exact selected ERP origin. The server atomically consumes the encrypted two-minute handoff and writes the normal WebView session cookies. Pairing tokens never authenticate the account. Cancellation leaves any existing session intact and offers a retry.

See [Account authentication](../obserp/TOTP.md) for policy, recovery and operator configuration. Physical-device and real-provider verification remain separate from automated tests.

## Native browser Auth and HTTPS

Native browser Auth uses `/auth/local/<operation>` on the ERP's current origin. A fixed loopback upstream serves only the required password/refresh, user lookup, logout and MFA-factor operations. There is no REST/admin/storage/DB proxy, arbitrary upstream, redirect relay, service-key forwarding or permissive CORS. Requests and responses are bounded; unsafe headers/internal error details are not returned. Server Supabase clients continue to use the runtime internal API URL.

The browser retains the original Supabase project identity solely for the existing cookie/storage key (`sb-127-auth-token` for the normal native 127.0.0.1 API), so upgrades do not rename sessions. Its actual native Auth requests are rewritten to HTTPS same-origin, never to the phone's loopback. Hosted Supabase browser operation remains direct and unchanged. Assurance lookup errors/unknown levels fail closed; role denial renders the shared designed 403 screen rather than a generic crash.

## Development and evidence

Inventory forms also expose **เปิดกล้องสแกน / Scan with camera** inside the ERP tab. The native camera returns an EAN-13, Code128 or QR payload to the existing count, PO receiving or invoice picking draft. Product lookup and stock writes use the signed-in ERP session and its server permissions. Scanning never posts stock by itself. See [inventory scanning](../inventory-scanning.md) for review steps, duplicate-line behavior and hardware verification limits.

```sh
cd mobile
flutter pub get
flutter test
flutter run
```

Camera/Keychain/WebView require the appropriate iOS/macOS tooling and device permission. Flutter parsing/navigation/status tests and ERP Auth/origin/pairing tests are in source; check the integration report for which were actually executed. Source coverage is not a claim of TestFlight availability, signed-device installation, physical-phone reachability or completed tailnet consent.

## Offline expense capture

On **เชื่อมต่อ**, open **ค่าใช้จ่ายออฟไลน์ / Offline expenses** to photograph a receipt and enter the amount, date, category and description with no connection. Each capture is stored in the app's own storage (a queue index plus one prepared JPEG) with a client key generated once, so it survives closing the app. The queue is kept per paired server.

When the server is reachable (on app start, on resume, every minute while the app is open, or **Sync now**), items upload oldest first through the signed-in WebView session, like Agent and OCR. `POST /api/mobile/expenses` creates one **draft** expense claim with one line and attaches the photo as the claim's receipt; the claimant still reviews and submits it in ERP. The server keys the claim on the client key, so a retry after a lost reply returns the first claim. After the upload the app sends the same photo to the existing review-only OCR endpoint and shows the unverified vendor and total next to the item, with a notice when the OCR total differs from the typed amount. OCR never changes the claim; after three failed OCR attempts the item completes without it.

Each item shows its state: waiting, syncing, failed with the reason, uploaded and waiting for OCR, or synced with the claim number. The screen is Thai on a Thai-language phone and English otherwise. Sync runs while the app is open and on resume. Queues belong to the verified account and workspace used for capture; upload and queued OCR reject account changes. Earlier unassigned queues remain on disk for recovery. See [offline expense capture](offline-expenses.md) for the upgrade boundary, retry guarantees, and recovery procedure.

## Native AI Agent and OCR in 1.0.6+7

Since 1.0.13+15 the **เอไอเอเจนต์** tab shows the web organization chat (`/assistant`) in the signed-in WebView instead of the native agent; see `mobile/README.md`. The native agent described here remains for OCR **Ask AI Agent** and the UI preview build.

After pairing, use **เชื่อมต่อ**, **เอไอเอเจนต์**, **OCR**, and **ERP** in the bottom navigation. Open **ERP** first and sign in with your own account and MFA. The WebView stays alive when you switch tabs. Agent and OCR read fresh cookies through the native filtered WebView cookie bridge for the exact selected HTTPS API target and send its `Origin`. They never receive the device bearer token. API response cookies return to the iOS WebView store with their expiry, security attributes, and deleted chunk semantics. An authenticator challenge opens `/login/mfa`; an untrusted-origin error requires the selected origin in the server's configured app origins.

The mobile app is named **obserp**. Its AI Agent calls `POST /api/assistant/agent` through the existing cookie bridge. The server reuses the assistant tool runner and permission-scoped MCP readers. It returns compact, expandable tool cards alongside replies. Customers, contacts, invoices and documents use existing ERP readers; personal OCR, memory and weekly ranking tools add bounded context. Ranking respects the existing visibility and opt-out rules. Financial summaries remain capability-gated. The older web chat route remains available.

For older desktop servers without `/api/assistant/agent` (including reported 1.5.2), HTTP 404 selects `/api/assistant/chat` with `{messages: [{role, content}], dataScope: "erp"}` and a 120-second timeout. Cookies, exact Origin, redirect refusal, session rotation and 401/403/MFA/notConfigured recovery remain the existing chat contract. The app keeps at most 38 previous local messages plus the new user message. It remembers compatibility mode until app resume or **ตรวจสอบใหม่**; a modern server's missing conversation/OCR is checked with a state probe before downgrading. Other HTTP errors never downgrade.

Plain chat shows a persistent notice: **เซิร์ฟเวอร์ยังเป็นเวอร์ชันเก่า — อัปเดต ERP บนคอมเพื่อใช้เครื่องมือและความจำ** / **Your ERP server is an older version — update ERP on your computer to use tools and memory**. Tool quick actions/attachments are hidden and pending tool confirmations disabled; conversation/memory screens show the same notice. There is no server conversation or memory storage in this mode. Existing photo/OCR attachments produce an explicit newer-server requirement and remain attached until removed by the user. All failed sends show a Thai error and actual HTTP status (or no-response label), retain the draft and re-enable the composer. In a constrained keyboard viewport, a short dismissible snackbar keeps failures visible when the transcript has too little space.

Apply `db/migrations/20261111100300_assistant_agent.sql` before using agent history. Conversations, recent OCR text and preferences belong to the signed-in user in the active workspace, with owner-only RLS and live MFA checks. History has open, continue and delete actions; the memory screen lists and deletes saved preferences. The agent saves (`remember_user`) and forgets (`forget_memory`) memories itself and shows a completed card; older pending proposals still show a separate **Confirm** action before `confirm_agent_memory` stores them. Proposals expire after one day. Replaying confirmation cannot recreate a deleted memory. No business-record write tool is exposed.

Local AI configuration and unavailable-tool messages are shown as returned. There is no cloud fallback. Agent requests and OCR allow up to 300 seconds, including response-body consumption. Requests refuse redirects and abort on timeout. Agent context includes recent conversation excerpts, saved preferences and scans. It bounds history to 6,000 characters, selected OCR to about 6,000 characters and personal tool source text to 8,000 characters per read; partial excerpts do not represent an entire long document. Open the original when the needed content falls outside those excerpts.

Agent inference admits one turn per user/workspace and twenty turns per ten minutes in one server process; a multi-replica deployment needs a shared limiter. Concurrent history updates use revisions and report a conflict instead of overwriting another turn.

For OCR, take a document photo or choose one from your gallery. Select standard documents or handwriting. Images are prepared on the phone as JPEG, at most 2,000 pixels per edge, 4 million pixels, and 3 MiB. The SHA-256 header identifies the exact posted bytes. Results include raw text, fields, nullable amounts, line items, warnings, and the model. Compare every field with the original before using either copy action.

**ถาม AI Agent / Ask AI Agent** places the selected OCR result in the agent composer. A saved private scan ID is used when available; the bounded fallback is labeled unverified device context. Native OCR requests include `X-Agent-History: 1`; these scans and agent photos store extracted text, fields, warnings and model metadata in private agent history when the migration is available. Standalone web OCR preview keeps its existing ephemeral behavior. It never stores image bytes or OCR review tokens there and does not create a financial record. Existing scans and explicit preferences persist server-side; deleting a conversation does not delete preferences or the separate scan history.

**ส่งไปตรวจสอบใน ERP** opens `/documents/ocr` in the existing WebView. It does not transfer or save the native result. Reselect the image there or use clipboard text. Saving a confirmed document requires the existing signed-in expense/PO workflow. **เปิดตรวจสอบไขว้ใน ERP** opens `/audit/crosscheck`, subject to account permissions.

`flutter run --dart-define=BBN_UI_PREVIEW=true` keeps all four tabs available without a server, with sample tool cards, memory proposals, conversation and memory lists, and OCR results. The preview workspace sends no messages or images and opens no live ERP. Leaving it does not change pairing storage. Run `flutter pub get`, `dart format lib test`, `flutter analyze`, and `flutter test` from `mobile/`. Unit and widget tests cover cookie/header boundaries, API errors, OCR image preparation/provenance, navigation, review/copy actions, and large Thai text. Device cookie refresh, MFA, camera permissions, and real tailnet inference still require device testing.

The native iOS cookie-store integration check is `flutter test integration_test/cookie_store_test.dart -d <simulator-id>`. It uses synthetic cookies without contacting a server. This source tree contains iOS packaging only.

## Approvals inbox

On the **เชื่อมต่อ** tab, **รออนุมัติ / Approvals** lists what waits on the signed-in member: submitted expense claims from other people, open purchase orders over the workspace approval threshold whose current content is neither approved nor rejected, vendor bills held for a variance, and draft or sent quotes whose discount is above the workspace discount threshold. Labels and the shared connection errors are shown in Thai and English. The button shows how many records wait.

Each decision runs the same server action as the desktop screen, so module access, the `expense:approve` / `purchase:approve` / `quote:convert` capability and the SQL command checks are the desktop ones. A member without them gets an empty inbox and HTTP 403 on a decision. Every kind can be approved with an optional comment or rejected with a required reason, and the desktop record shows the comment or reason. A rejected purchase order or discount leaves the inbox until its content changes; a rejected bill stays on hold and can still be approved on desktop. The inbox loads 50 records of each kind and **โหลดเพิ่ม / Load more** fetches the next page. The discount threshold is set under Settings → Finance; blank turns discount approval off. It uses the WebView cookies and exact Origin like the agent and OCR; a server without the route answers 404 and the app asks for an ERP update. In the UI preview build the list is fake and nothing is sent.

## Dashboard

On the **เชื่อมต่อ** tab, **ภาพรวมธุรกิจ / Dashboard** shows four numbers in Thai and English: today's sales (invoices issued today before VAT, less today's credit notes), the cash balance kept in ERP settings, overdue receivables with the invoice count, and the number of products below their minimum stock with the first five names.

The server decides what each account sees. Sales, cash and receivables need the `finance` module; low stock needs the `inventory` module. A section the role lacks is not read and is sent as `null`, and the phone shows a short notice in its place. Pull down or tap refresh to reload.

The last answer is kept in the phone's secure storage and shown, marked as saved values with its time, when the server cannot be reached. It is removed when the server asks for sign-in or MFA, answers HTTP 403, or the phone is unlinked. Saved values are stored per server, not per account: a different member who signs in on the same phone sees the previous values only until the first successful load. A server without the route answers 404 and the app asks for an ERP update. In the UI preview build the numbers are fake and nothing is sent or saved.
