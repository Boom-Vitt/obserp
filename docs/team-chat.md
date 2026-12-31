# Team chat

Open **Team chat** to create public or private channels, group rooms or direct messages. Public discovery lists only the channel ID and name. Join before reading messages, participants or activity. Custom roles need `chat:access`, including direct database API clients.

The web app and bundled desktop share the same chat implementation. The mobile Connect screen opens the responsive chat in its existing signed-in ERP view. It preserves normal authentication, private connection rules and workspace permissions.

## Messages and search

Messages support threads, identity-bearing mention tokens, emoji reactions and a channel read marker. Only the author can edit or delete their message. Each revision requires the current revision number. Concurrent changes require a reload. Deletion leaves a tombstone and preserves replies. Current channel members can inspect immutable history. Deletion is not erasure of that history.

Search reads only accessible messages, excludes tombstones and returns up to 50 results per page. English uses PostgreSQL full-text search. Escaped case-insensitive substring matching also finds Thai text inside unspaced sentences. Thai substring matching scans accessible messages; it does not require an extension absent from the native bundle. The timestamp and message ID form the next-page cursor.

Typing expires after six seconds on the database clock. Clients throttle heartbeats and clear typing on send, blur or inactivity. The existing SSE connection delivers message activity, unread counts, mute settings and typing updates. It reconnects and rechecks the session every 25 seconds, and ends at once when a member is removed or deactivated. The current transport polls the overview and typing once per second per open stream; [the benchmark](team-chat-events-benchmark.md) records its load. An opted-in desktop watcher stays alive across ERP pages and background tabs. It requires the app to remain open.

## Local files

The attachment picker uses the existing local drive upload, content validation, storage quota and private ingress checks. Bytes stay in the configured local drive. The sender must own the available file. Current channel members receive read access through the message. Leaving or removal revokes that derived access. A separate drive share or staff permission can still authorize the file independently. Deleting a message removes its attachment grant; it does not erase the original drive file. Failed message delivery leaves a successfully uploaded file in the sender's drive for recovery. Permanently deleting the drive file removes the attachment link and preserves the conversation.

## Notifications and channel settings

Select **Enable desktop notifications** explicitly. The bundled desktop uses its installed Wails notification runtime. Browsers use their Notification API and permission prompt. Unavailable or denied permissions are reported. Notification detection uses the latest incoming message ID, including after the unread badge reaches its display cap. Alerts contain a generic event label, never message text or file names.

On iPhone, sign in to ERP and select **Enable mobile notifications** on Connect. Grant device permission and enable **New team message** under notification preferences. The existing APNs worker sends generic alerts. Queue claims recheck current channel membership, per-channel mute, module permissions, event opt-in and active workspace membership. This requires the operator's existing worker configuration and a valid push-capable signed app. Physical delivery is tracked in owner verification #562.

Mute changes affect notification delivery while unread badges remain available. The channel creator can rename, set a topic, archive and remove participants. Archived channels retain readable history and refuse new messages and edits. A direct message keeps its original two participants.

## Files, thread summaries, sections and sent messages

These lists are served by server actions in `app/(app)/chat/actions.ts`. Each page is read 50 rows at a time and returns `hasMore` and a `cursor`; pass the cursor back for the following page.

- **Files & links** (`chatChannelFiles`): a channel's attachments and the messages that contain an `http://` or `https://` address, newest first. Only channel members can list them. Deleted messages are left out.
- **Threads** (`chatThreads`): each thread also carries `participantIds`, everyone who wrote in it: the author first, then the people who replied, most recent first. Unread replies still follow the thread's own read position (`markChatThreadRead`).
- **Reply summaries**: a message with replies carries `lastReplyAt` and `threadParticipantIds`, up to three people who replied, most recent first. One query reads them for a whole page. Deleted replies do not count as a reply from their author.
- **Sidebar sections** (`createChatSection`, `renameChatSection`, `deleteChatSection`, `reorderChatSections`, `moveChatChannelToSection`): your own named groups of channels, up to 50. Nobody else can read or change them. A channel sits in one section at most. Deleting a section returns its channels to the default list. The chat state and the live stream's `sections` event carry the list; each channel carries its `sectionId` and `pinnedCount`.
- **Sent** (`chatSentMessages`): your own messages in channels you can still read, newest first, without deleted ones. Drafts stay in the browser that wrote them.

Apply `20261125090000_team_chat_slack_views.sql` after `20261124110000_team_chat_slack_follow.sql`. It adds the sections table, one column on channel membership, two indexes and read commands, and recreates the live overview with two more columns. It does not delete existing messages or drive files.

## Migration and checks

Apply `20261117083000_team_chat_completion.sql` before deploying this UI. It depends on the existing team chat, local drive, role, lifecycle and mobile push migrations. It adds revision history and typing tables, message metadata, channel settings, a full-text index and RPCs. It tightens public channel activity visibility and database permission checks. It does not delete existing messages or drive files.

The chat PR runs the existing portable bundle migration/smoke checks on macOS, Windows and Linux in bundle-only mode, without installer signing or publication.

The chat pgTAP suite includes role boundaries, author-only optimistic revisions, immutable history, soft deletion, Thai and English search, timestamp ties, typing expiry, attachment revocation and push suppression after mute, deactivation or permission loss. Unit tests cover mentions, validation, fixed push payloads and desktop notification transport. The browser spec exercises separate synthetic members against an isolated stack. Local drive byte checks additionally run when that stack has its own private ingress and storage configuration.

Message text, revisions and files can contain personal data. They retain the conservative personal/unverified privacy classification. This implementation does not claim certification, encryption of chat text or completed privacy compliance.
