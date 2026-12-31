# Local drive

The drive at `/drive` stores workspace files on the disk of the computer that runs
the ERP. It is reachable only from that computer and from devices on the same
private Tailscale network. It is available on self-hosted (native) installs only;
a hosted install shows a notice and stores nothing.

This is engineering support for keeping files private. It is not a statement of
compliance with any standard or law.

## What the drive does

| Area | Behavior |
| --- | --- |
| Folders | Nested folders (16 levels), rename, move, trash and restore. |
| Files | Upload, download, rename, move, trash and restore. PDF, JPEG, PNG, WebP, plain text, CSV, and `.docx` / `.xlsx` / `.pptx`, up to 1 GB each. Uploads and downloads are streamed, so a large file does not have to fit in memory. |
| Preview | Images, PDF and plain text open in the browser. Office documents (`.docx`, `.xlsx`, `.pptx`, up to 10 MB) show a text preview: paragraphs, cell values or slide text. |
| Versions | Uploading a new version keeps every earlier version. Each one can be downloaded. |
| Search | By file name, across every file you can see. Trashed items are skipped. |
| Sharing | Per member, per workspace role or per custom role, with view, edit or owner access. A folder share covers everything inside it. |
| Quota | One storage limit per workspace (1 GB by default). The page shows how much is used. Owners and admins change the limit on the drive page. |
| Trash | Trashed items can be restored. An owner of an item can delete it for good, and the workspace sets how many days the trash is kept (30 by default). |
| Virus scan | An optional hook runs your scanner on every upload before the file is accepted. |
| Audit | A folder owner can mark a folder sensitive. Opens, previews, downloads, uploads, renames, moves, trash, restore, permanent deletion and share changes inside it are then recorded, as is turning the flag on or off. Repeats of the same action on the same item by the same member are recorded once a minute. The log is shown 50 entries per page. |

On a phone, the drive opens inside the mobile app's ERP view, which loads the
same page over the private link. There is no separate native screen.

### Office document preview

The preview is built on the host machine. The file is never sent to a
converter or viewer service, and no document code (macros, scripts, embedded
objects) runs. The server opens the document package, reads the text out of
it and shows it as plain text. Page layout, images, charts, formulas and
number formats are not reproduced: a date cell shows the stored number, for
example. Long documents show the first part (400 paragraphs, 100 rows by 26
columns of up to 5 sheets, or 60 slides). Download the file to see it as its
author made it.

## Where the files are

File bytes are written to `<data directory>/attachments/drive` on the host
machine. The directory is owner-only (`0700`), each file is read-only (`0400`)
and is named by a random ID, never by the uploaded file name. The database holds
only names, sizes, hashes and permissions. Nothing is sent to a storage bucket or
any third-party service.

An upload is streamed into a private staging file in that directory. It
becomes a drive file only after its content matches its type, the virus scan
(when configured) accepts it, and the database accepts the record. A refusal
at any step removes the staged bytes.

A member's browser session cannot record a file or a version. Only the ERP
server can, after the bytes are on disk, and the database still applies that
member's permissions and the quota to the record.

Before a download is sent, the stored bytes are checked against the recorded
size and hash.

Include the data directory in your backups.

## Trash and permanent deletion

Trashing an item hides it but keeps its bytes, so trashed files still count
toward the quota. Anyone with edit access can trash and restore.

Nothing can be uploaded into the trash, and a member cannot set how long an
item has been there: the database records the time itself.

Deleting for good needs owner access on the trashed item. It removes the
records (a folder goes with everything inside it), and then the bytes are
removed from the host disk. The database queues the bytes for removal in the
same step as the deletion, so if the server stops in between, the removal
finishes the next time the drive is used.

Each workspace sets how many days items stay in the trash (30 by default; 0
keeps them until someone deletes them). Items past that period are deleted
for good the next time anyone opens the drive. The check runs at most every
ten minutes.

Permanent deletion is not secure erasure. The file is unlinked; the disk
blocks are not overwritten, and copies in your backups remain until those
backups expire.

When a sensitive folder is deleted for good, its access log is kept. Workspace
owners and admins find it at the bottom of the trash view.

## Virus-scan hook

The drive can run a scanner of your choice on every upload before the file is
accepted. It ships no scanner and scans nothing until you configure one.

Set `OBSERP_DRIVE_SCAN_COMMAND` in the environment the ERP is started
with. The value is the absolute path of one executable on the host machine.
For each upload the ERP runs it with the staged file's path as the only
argument, without a shell and without the ERP's own secrets in its
environment.

| Exit code | Result |
| --- | --- |
| `0` | The file is accepted. |
| `1` | The file is refused as infected. Nothing is stored. |
| anything else, a crash, or more than 2 minutes | The upload is refused. The hook fails closed. |

To pass options to a scanner, point the setting at a small wrapper script. For
a ClamAV daemon, for example:

```sh
#!/bin/sh
exec clamdscan --no-summary --fdpass "$1"
```

The staged file is readable only by the account that runs the ERP. A scanner
daemon that runs as another account needs the file handed to it, which is
what `--fdpass` does above.

Owners and admins see on the drive page whether the hook is configured. Files
uploaded before you configured it were not scanned.

## Access levels

| Level | Can do |
| --- | --- |
| View | Open folders, download and preview files, see versions. |
| Edit | View, plus upload files and new versions, create subfolders, rename, trash and restore. |
| Owner | Edit, plus share, remove shares, move, delete for good from the trash, mark a folder sensitive and read its access log. |

- The member who creates a folder or file is its owner.
- Workspace owners and admins are owners of every item.
- Everyone else sees an item only when it, or a folder above it, is shared with
  them, with their workspace role, or with a custom role they hold.
- Moving an item changes who can reach it, the way sharing does. It needs owner
  access on the item and edit access on the destination folder.
- A link to a file or folder (`Copy link`) is not a secret. It only works for a
  signed-in member who has access and is on the private network.

The rules are enforced in the database with row-level security, so they hold
for every caller, not only the drive page.

## Network restriction

Three layers keep the drive off the public internet:

1. **Bind address.** The ERP server listens on `127.0.0.1` only. Other machines
   cannot connect to it directly.
2. **Private front door.** Remote devices reach it only through the Tailscale
   Serve mapping described in [mobile/README.md](mobile/README.md). The ERP
   never enables a public Funnel.
3. **Per-request check.** Every drive page, action and file route asks the
   native ingress for the real client address, and answers only loopback
   (`127.0.0.0/8`, `::1`) and tailnet device addresses (`100.64.0.0/10`,
   `fd7a:115c:a1e0::/48`). Anything else gets `403` before sign-in, the
   database or the disk is touched. A caller cannot supply the address itself.

The check fails closed. If a local proxy forwards requests but the server did
not verify a private Serve mapping at startup, the drive refuses those requests.
After you set up or change the mapping, run
`obserp-cli configure-tailnet-origin` and restart the ERP.

Limit: the check trusts the Tailscale Serve front door. If you deliberately put
another tunnel or reverse proxy in front of the loopback port and make it hide
the forwarding headers, its visitors look local. Do not do that.

### How to verify

Run these on the host machine. Replace `3100` with your ERP port.

1. The server listens on loopback only:

   ```sh
   lsof -nP -iTCP:3100 -sTCP:LISTEN
   ```

   The address column must show `127.0.0.1:3100`, not `*:3100` or a LAN address.

2. The LAN address is refused. From another computer on the same Wi-Fi that is
   **not** on your tailnet:

   ```sh
   curl -m 5 http://<host LAN address>:3100/drive
   ```

   The connection must fail.

3. The private link is not public:

   ```sh
   tailscale serve status
   tailscale funnel status
   ```

   Serve must list this ERP's loopback address. Funnel must list nothing for it.

4. A device on your tailnet can open `https://<your private name>/drive` after
   signing in. A device that is not on your tailnet cannot resolve or reach
   that address.

5. A forwarded public address is refused even when it reaches the server.
   Signed in on the host, open the browser console on `/drive` and run:

   ```js
   (await fetch("/drive/upload", { method: "POST", headers: { "x-forwarded-for": "203.0.113.9" } })).status
   ```

   The result must be `403`.

The automated tests for this are `lib/drive/network.test.ts` and
`lib/drive/routes.test.ts` (network restriction, upload and download),
`lib/drive/store.test.ts` and `lib/drive/scan.test.ts` (disk storage and the
virus-scan hook), `lib/drive/office.test.ts` (office preview) and
`db/tests/local_drive.sql` (permissions, server-only records, quota,
moves, permanent deletion, retention and the audit log).
