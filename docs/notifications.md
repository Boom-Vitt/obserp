# Notification center

The web header shows a live unread badge. The center and native mobile screen show up to 100 recent notifications, mark one or all read, and save Thai/English per-event channel preferences. All reads and writes use the current verified account and workspace with the notifications module. The assistant's existing `my_notifications` tool stays read-only.

## Choices and sources

Each event has independent in-app, email and mobile-push choices. An owner or administrator can edit workspace defaults in the center. Members inherit those choices until they save that event; the first save preserves the other effective channels. Changing defaults does not replace an explicit personal choice. Defaults start with in-app on and external channels off.

Sources cover ticket assignments, mentions, status and due dates; invitation acceptance and expiry; team messages and explicit chat mentions (including mentions added by edits); inbox assignments and SLA; work assignments and work/agent review requests; HR requests and decisions (including leave) and employee dates; meeting invitations; stored agent/OCR results; callbacks and appointments. Team chat follows each member's channel level: "all" hears every message, "mentions" hears direct mentions and @channel/@here, and a muted channel ("none") hears nothing, mentions included. A direct mention arrives as a chat mention instead of a team message. Recipients must be active (not deactivated) members that retain the notification module and the source module; `private.notification_event_permission` names each event's module. Deactivating a member drops their queued email and push and suspends their push registrations; reactivating restores those registrations, so delivery resumes, but nothing skipped while deactivated is sent. Existing source-specific visibility checks still apply. Notifications link to protected application pages and never authorize an approval by themselves.

Expiring invitations notify their inviter once per expiry timestamp, within one day of expiry or up to seven days afterward. An inviter with team-management permission can renew and copy a link from the center. This uses the existing pending-invitation action, rotates the token and invalidates the previous link. It does not send an invitation automatically.

Due tickets notify their assignee once per due date and assignee, on the Bangkok due date or within the next seven days. Maintenance removes notifications read more than 90 days ago; unread and recently read rows remain. Delivery queues expire after one day and stop after five attempts.

## Operator scheduling

Configure the existing server-only email provider settings and shared `CRON_SECRET` privately. Schedule authenticated `POST /api/cron/notifications` calls with `X-Cron-Secret` regularly, for example every minute. This performs bounded reminder scans and read retention, then sends up to ten eligible emails. Without email configuration maintenance still runs and email reports disabled. A failed batch returns 503 for retry. No task installs a scheduler or configures a real installation. Owner email receipt verification #636 tracks the real-provider check.

The existing `POST /api/cron/mobile-push` worker handles push. See [mobile push setup and physical-device acceptance](mobile/push-notifications.md) and owner verification #627. Registration is optional and session-bound. Events predating enrollment are not delivered. Every event except HR requests and employee dates supports push when its recipient, preferences and registration permit it; HR events stay in the app. Each channel receives at most one delivery per event. The new-sign-in email keeps its own once-per-account queue (`POST /api/cron/sign-in-email`), so the workspace email worker never sends it.

Both external channels contain fixed event labels only. They exclude source messages, names, document contents, approval details and record links. Email necessarily discloses the recipient address to the configured provider; push necessarily uses the registered device credential. Eligibility is checked again at claim time. A preference or permission change cannot recall a provider request already in flight. Email retries use stable idempotency keys, persisted leases and bounded retry attempts.

## API and validation

`GET /api/mobile/notifications` returns the caller's feed, unread count, effective preferences and Thai/English event labels with `Cache-Control: no-store`. `PATCH` accepts exactly `{id}`, `{all:true}` or `{event,channel,enabled}`. It requires a trusted Origin and the existing session, membership, MFA and module gate. No request accepts a user or workspace selector.

`GET /api/notifications/events` provides the header's scoped counts through server-sent events, polling every five seconds and reconnecting after 25 seconds to recheck session access. That 25-second end is deliberate: it bounds how long a signed-out or removed member keeps receiving counts, so do not lengthen it without another way to recheck access. The bell keeps the last count while the browser reconnects and clears it only when the browser gives up on the connection (`components/notification-live.ts`). Source pages enforce their own permissions.

Synthetic checks live in `db/tests/notification_completion.sql`, `db/tests/deactivated_member_notifications.sql`, `lib/notifications/*.test.ts`, `e2e/notifications.spec.ts`, and `mobile/test/notifications_test.dart`. Automated provider tests do not claim physical-device delivery or real provider setup.
