# Mobile push notifications

The iOS companion enrolls through the existing notification center and per-user preferences. Alerts cover the notification center event types, including ticket, invitation, team, work, meeting, appointment, sign-in and agent/OCR updates. HR events stay in the app. Push is opt-in. Physical-device delivery requires owner-operated provider configuration and device verification.

Delivery and enrollment run on the bundled Next.js ERP server. The separate Go application port registers these operations and returns a closed 503 response without touching device storage or contacting APNs.

## Events and privacy

- A newly pending agent approval notifies workspace owners and administrators who can access the assistant and notifications modules.
- A stored agent conversation turn ending in an assistant reply notifies its owner.
- A retained OCR result notifies its owner. Ephemeral web OCR previews are excluded.
- A new account sign-in notifies its owner when the member opts in. It requires notification access, without assistant or document access. Every native sign-in is covered, including recognized installations.

All supported events have Thai and English labels in `/notifications`. The in-app and push choices are independent. Push defaults to off. The queue records only an event, an internal source key and a registered device reference. APNs receives only `aps.alert.title` and `aps.alert.body`, assembled from fixed labels. It receives no workspace, user or record IDs, document links, names, amounts, approval titles, prompts, messages or OCR text. The provider necessarily receives the device credential and delivery timing. This is an external delivery service, separate from ERP inference.

Eligibility and preference checks run at enqueue and again when the worker claims delivery. Revoked memberships cascade registrations and pending deliveries. Missing module permissions and removed reviewer eligibility discard pending deliveries. Changes after a worker has claimed an event cannot recall a request already in flight.

## Enrollment API

`POST /api/mobile/push` accepts exactly `{ deviceToken, language }`. `deviceToken` is a lowercase hexadecimal APNs device credential and `language` is `th` or `en`. Use the existing verified ERP session and exact trusted Origin. Pairing credentials do not authorize enrollment. The server selects the active workspace and caller. The underlying RPC enforces membership, session assurance and notification permissions too. Credentials are never returned.

This implementation supports one registration per user and workspace, bound to the verified account session. Legacy unbound registrations are retired before delivery or the next enrollment. Users must explicitly enroll again after this migration. Retrying the same device credential updates its language and preserves pending deliveries. Actual credential rotation replaces the registration and discards pending deliveries to the old registration. A device credential already bound elsewhere cannot be reassigned. No historical events are delivered to newly enrolled devices. `GET /api/mobile/push` returns only a boolean for the current verified session and workspace. `PUT` accepts the same token/language body as `POST`, but refreshes only an existing registration. A delayed refresh cannot recreate enrollment after cleanup. `DELETE /api/mobile/push` removes the current session's registrations and queued deliveries. It requires an authenticated user and exact trusted Origin, but remains available after workspace, module or MFA changes.

The server removes the current session's registrations before sign-out, account switching or workspace activation. Workspace activation also records the permitted workspace under a session lock, so an old in-flight enrollment cannot recreate a prior workspace registration. Cleanup failure preserves the old session/workspace for retry. Deleting an account session cascades registration removal; the worker retires expired sessions before sending. A token bound to another live identity cannot be reassigned.

## iOS lifecycle and controls

On a paired iOS connection, choose **Enable mobile notifications** and grant notification permission. Then open the ERP notification center to select the desired event types. The controls and status include Thai and English strings. Alerts use the device's Thai or English language. Demo and preview connections do not enroll.

Launch and resume check the current session's existing enrollment before requesting a fresh APNs token. Silent refresh checks OS authorization without requesting permission. Revoked OS permission removes the server registration. Tokens are never cached on the device. A non-sensitive local boolean records that enrollment cleanup may be needed, including an interrupted enrollment attempt.

**Disable mobile notifications** removes the server registration before unregistering with iOS and clearing delivered alerts. Connection removal uses the same ordering and waits for enrollment already in progress. If required cleanup fails or the session is unavailable, the connection remains available for sign-in and retry. A device that never attempted enrollment can remove its connection without signing in.

Taps in foreground, background and cold launch carry only a pending boolean across the native bridge. The app ignores notification content as navigation input. After a current-session notification-access check, it opens the selected connection's native notification screen through the protected notification API, which checks the current workspace again. No tap performs an approval or opens a record supplied by a payload. Signed-out or unauthorized taps show the bilingual recovery message.

The Xcode project includes the push entitlement. Debug uses the development APNs environment; Release and Profile use production. The existing app identity and team are unchanged. Configure the provider worker for the matching environment. CI compiles without signing.

## Operator configuration

The worker is disabled unless `MOBILE_PUSH_ENABLED=1`. Server-only configuration also requires `APNS_KEY_ID`, `APNS_TEAM_ID`, `APNS_TOPIC`, `APNS_PRIVATE_KEY` and `APNS_ENVIRONMENT` (`sandbox` or `production`). The private key must be an ES256 P-256 provider key. The topic must match the app's bundle identifier. These values belong in the operator's private configuration. Do not put them into source, UI, client builds or logs. Use a separate deployment for each APNs environment. Registrations must be removed and enrolled again when changing its topic, provider identity or environment.

An existing external scheduler can call `POST /api/cron/mobile-push` with the established `X-Cron-Secret` authentication. No scheduler is installed by this change. Only the service-role worker can claim and finish deliveries. Each call handles at most ten claims with two-minute leases. Each request has a ten-second timeout. Transient failures retry after lease expiry, for at most five attempts and one day. Invalid device responses remove the registration. Delivery acknowledgement loss can cause retries; a stable opaque collapse header limits duplicate pending alerts but does not guarantee exactly-once delivery.

The transport follows Apple's [APNs request format](https://developer.apple.com/documentation/usernotifications/sending-notification-requests-to-apns) and [provider authentication](https://developer.apple.com/documentation/usernotifications/establishing-a-token-based-connection-to-apns). It connects only to fixed APNs hosts over HTTP/2. Provider credentials are cached for fifty minutes. Raw provider responses and errors are not persisted or returned.

## Verification and remaining work

`pnpm exec vitest run lib/notifications` covers exact payload allowlists, Thai and English labels, strict enrollment input, session gates, worker leases, generic errors and mocked HTTP/2 delivery. Transport tests generate ephemeral synthetic keys and never contact APNs or sign an app. `db/tests/mobile_push.sql` uses synthetic identities and rollback-only assertions against a disposable migrated PostgreSQL database. Its real profile, proposal and decision commands also verify the prerequisite removal of `chr(0)` checks. PostgreSQL text already rejects embedded NUL; constructing it in a validation expression rejected valid agent profiles and approvals instead. Existing length and permission checks remain enforced.

Automated Flutter tests mock the native channel and HTTP transport for permission denial, session-scoped refresh, token rotation, cleanup ordering, interrupted enrollment, retry and tap authorization. The SQL fixture also verifies session ownership, revocation, expiry and cleanup after permission removal. The existing iOS CI builds with `--no-codesign`.

The core scope remains agent approvals, stored agent results and retained OCR. Multi-device registration, unrelated business approval categories and ephemeral OCR previews are optional extensions. Provider configuration and physical-device acceptance remain owner-only checks tracked in owner verification #627. No provider setup, signed build or live-install change is performed by this implementation. See Apple's [registration guidance](https://developer.apple.com/documentation/usernotifications/registering-your-app-with-apns) and [notification action guidance](https://developer.apple.com/documentation/usernotifications/handling-notifications-and-notification-related-actions).

## Native center

The home screen's shortcuts include Notifications. The native screen loads the latest 100 notifications and unread count, marks one or all read, and edits each event's three channel choices. Thai/English labels come from the server. Tapping a record marks it read, then opens its protected ERP path through the selected connection. Only internal paths are accepted. See [notification scheduling, defaults and retention](../notifications.md).
