# Synthetic backup recovery drills

The [recovery workflow](../../.github/workflows/backup-drill.yml) runs only when
started manually from Actions with **Run workflow**: CI is macOS-only since
2026-11-24 and the drill needs a GitHub-hosted Linux runner, so the monthly
schedule and the pull request trigger were removed. It accepts no database connection settings or archive inputs. Its one
job for #204, `drill`, runs the shipped CLI against a small synthetic
PostgreSQL database.

The full ERP drill, the [native profile drill](#native-profile-drill), runs locally
with the shipped desktop runtime: a full native profile, attachment bytes, and a
restore through Settings in a browser. No hosted job runs it yet (see
[Open items](#open-items)). The native PostgreSQL bundle also has a local test (see
[Native desktop restore](#native-desktop-restore)). A pass is not a production
recovery guarantee or a compliance certification.

## Native profile drill

One command from the repository root, given a copy of a portable bundle:

```sh
BACKUP_DRILL_NATIVE_BUNDLE=/path/to/copy/of/bundle node .github/scripts/backup-drill.mjs native
```

`BACKUP_DRILL_NATIVE_BUNDLE` names a portable bundle tree with `node`, `postgres/`,
`auth/` and `postgrest/`, for example `Contents/Resources/bundle` of a staged
macOS build or `bundle/` of the Linux tarball. The drill copies that runtime into
a private temporary folder and pairs it with this checkout's ERP build,
migrations and `obserp-cli`. It refuses:

- a bundle under `/Applications` or `~/Applications`, or one missing a tool;
- Windows (not yet supported);
- a checkout with `.env.local`, whose public values would be built into the app.

It never reads `OBSERP_DATA` or an existing profile. Each install gets a new
profile, new random loopback ports and its own `HOME` inside that folder. Local
models stay off (`OBSERP_LOCAL_MODELS=0`), and the bundle's model runtime is
not copied. It needs Go, installed dependencies and Playwright's Chromium.

Stages, in order:

1. **setup**: creates the private folder and builds `obserp-cli` from this checkout.
2. **build**: `pnpm build` with the bundle packaging settings. Not recovery time.
3. **assemble**: a bundle made of the copied Node, PostgreSQL, Auth and PostgREST,
   this checkout's standalone ERP and every migration.
4. **install**: `obserp-cli serve` on a new profile. The Go supervisor creates
   the full native profile: PostgreSQL cluster, `pg.secrets/` credentials and
   cluster marker, JWT and API keys and `attachments/`. It then starts real Auth,
   applies every migration and starts the ERP.
5. **seed**: loads the fake seed `db/seed.sql` and an account with no
   membership (`drill-outsider@example.invalid`). It also makes the seeded owner
   machine operator. A first signup would do that, but SQL seeding is not a signup.
6. **backup**: phase `source` of
   `e2e/backup-drill-native.spec.ts` in
   Chromium:
   - the seeded member and owner set up authenticators (every native account must);
   - the owner attaches three files of random bytes to a seeded client: text, CSV
     and 256 KiB of binary;
   - the owner exports an encrypted backup in Settings. The `.dump.age` and
     `.sha256` downloads go to the private folder.
7. **snapshot** records:
   - per table, the row count and the SHA-256 of sorted complete row JSON;
   - one SHA-256 over every relation's owner and effective ACL;
   - the mode, size and SHA-256 of every attachment directory and object.

   Security events from the export's own record on are left out, because the
   export writes that record after its dump. Any other event recorded after the
   dump fails the drill.
8. **cold-backup**: stops the install and archives `<DATA>/attachments` with
   `tar`. This is the attachment part of the full cold backup in
   [BUNDLE.md](../obserp/BUNDLE.md#backup-migration-and-recovery).
9. **wipe**: deletes the whole original profile: database, attachments,
   credentials and keys.
10. **reinstall**: a fresh install of the same release on a new profile and ports.
11. **restore**: phase `restore`. The fresh install's first account signs up,
    sets up an authenticator and creates its workspace. It then restores the
    archive in Settings with the checksum file, the passphrase, the trusted-source
    box and `RESTORE ALL WORKSPACES`.
12. **files**: extracts the attachment archive into the new profile with
    permissions preserved (`tar -xpf`).
13. **verify**: the snapshot must match exactly, and every `record_attachments` row
    must have its object at the recorded size. The latest account write time must
    match too, so RPO is 0.
14. **app**: phase `verify`:
    - a wrong password and the fresh install's replaced first account are refused;
    - the restored owner is asked for the restored authenticator's code, not to
      set up a new one. The owner opens the owner-only activity log and the
      backup API, which needs the restored operator grant. Each attachment
      downloaded from the client record has the SHA-256 it was uploaded with;
    - the restored member gives their restored authenticator's code and sees
      seeded clients, but gets 403 on the activity log and the backup API;
    - the outsider signs in, sets up an authenticator, is sent to onboarding and
      sees no workspace data.

`rto_ms` runs from the wipe through the passing browser check, including the fresh
install. The report `.local-stack/backup-drill-native-result.json` has the same
allowlisted fields as the other drills, plus `acl_sha256` and aggregate attachment
`objects`, `bytes` and `sha256`. It holds no file names, paths, ports, accounts or
passphrases. Build and browser output is shown. Other child output, including the
supervisor log, stays in the private folder, which is removed at the end. If a
stack cannot be confirmed stopped, the folder is kept (fake data only) and the
stage is `cleanup`.

### Local run, 2026-11-18

Two runs of the one command on an Apple-silicon Mac both **passed**. Each used
the staged 1.5.16 runtime (PostgreSQL 16.15, Auth v2.197.0, PostgREST v16.5 and
Node 22.21.1) with this branch's ERP, CLI and 303 migrations. The second run:

| Stage | Seconds | Stage | Seconds |
|---|---:|---|---:|
| setup | 1.2 | cold-backup | 0.5 |
| build | 25.8 | wipe | 0.1 |
| assemble | 8.8 | reinstall | 9.0 |
| install | 23.0 | restore (Settings) | 16.4 |
| seed | 0.5 | files | 0.04 |
| backup (Settings) | 25.3 | verify | 0.4 |
| snapshot | 0.3 | app (browser checks) | 10.6 |

- **RTO 36.7 s** (the first run: 32.6 s). **RPO 0.** Total 124 s.
- Database: 366 tables and 5,516 rows matched before and after, with an identical
  owner and ACL hash.
- Attachments: 3 objects (262,262 bytes) matched by mode, size and SHA-256. The
  restored owner downloaded all three through the app with matching SHA-256.
- All 8 browser checks passed: 3 for backup, 1 for restore, 4 after restore.

Findings, not fixed here:

- The restore's own security event is not in the restored database. The account
  that ran the restore no longer exists once the database is replaced, so the
  event goes to the fallback file `security-events.fallback.jsonl` beside the
  data folder. Keep that file with the recovery record.
- After a restore into a fresh install, that install's first account is gone,
  and the machine operator is the backup's operator. Sign in with an account
  from the backup.
- Every native account must set up an authenticator before it can create a
  workspace. A fresh install's first account therefore sets one up before it can
  reach Settings to restore.
- Native Auth gives every refused sign-in the same message: "Authentication
  failed. Check your credentials or authenticator."

## Open items

- **Windows and Linux bundles.** The native drill has run only on macOS. It
  refuses Windows. On Linux it is written for the tarball's `bundle/` but has not
  been run.
- **A second machine.** The drill reinstalls on the same machine with a new
  profile, new ports and new credentials and keys. Copying to other hardware and
  another operating system user has not been exercised.
- **Scheduled hosted run.** GitHub check workflows are disabled (owner decision,
  2026-11-17), so there is no green scheduled run of any drill. No hosted job runs
  the native drill, because a runner needs a portable bundle for its platform.
- **Attachments in the Settings archive.** The Settings and CLI archive holds the
  database only. Attachment bytes come from the cold backup, as above. Putting
  them in one archive would change the backup format and is a product decision.

## Known limits found by the container ERP drill

The container (Supabase CLI) full ERP drill was removed on 2026-12-11 under the
zero-Docker rule; the native profile drill covers the same backup, reinstall,
restore and sign-in.

- PostgreSQL's default `max_locks_per_transaction` (64) cannot hold the locks of
  one `--single-transaction --clean` restore of the whole ERP schema ("out of
  shared memory"). The drill raises the setting only on its own disposable
  stack. The native bundle now starts PostgreSQL with 512 (see below).
- Supabase's dated `realtime.messages` partitions in a fresh install make
  `pg_restore --clean` fail ("cannot drop inherited constraint"). The native
  bundle has no realtime schema.

## Native desktop restore

[`native_restore_live_test.go`](../../obserp/internal/cutover/native_restore_live_test.go)
checks the native path with the real bundled PostgreSQL 16, Auth and PostgREST
binaries. It installs every migration with real Auth, loads the fake seed
(355 tables, 4055 rows), exports with the shipped encrypted CLI code and restores
that archive:

- over the populated original install, as Settings restore does;
- into a fresh install of the same release, the second-machine path.

Each restore must reproduce every table's row count and SHA-256 of sorted
complete row JSON, plus every relation's owner and effective ACL, and leave no
recovery role behind. The test skips unless `OBSERP_NATIVE_TEST_BUNDLE`
names an unpacked bundle containing `postgres`, `auth` and `postgrest`:

```sh
cd obserp
OBSERP_NATIVE_TEST_BUNDLE=/path/to/copy/of/bundle \
  go test ./internal/cutover -run TestNativeWholeERPBackupRestore -count=1 -v
```

Use a copy of the bundle. The test uses its own temporary data folders and
random loopback ports; it never touches an installed profile.

What it found before the fix, on 2026-11-17 with the bundled PostgreSQL 16.15:

- Both restores failed with `ERROR: out of shared memory`, `HINT: You might need
  to increase max_locks_per_transaction`. The whole ERP needs between 80 and 96
  (the bundled server allows 100 connections). The bundle now starts
  PostgreSQL with `max_locks_per_transaction=512`, about 20 MB more shared
  memory. The setting applies the next time obserp starts its PostgreSQL. A
  restore that still runs out of locks is rolled back and the CLI says so.
- Restoring into an empty database fails with `type "public.payment_method"
  does not exist`: `--clean` first replaces views with placeholders that use
  the ERP's own types. The CLI now refuses a whole-ERP archive (one containing
  `public.erp_schema_migrations`) before changing a database that lacks that
  journal.

Native recovery procedure:

1. Install and start the same obserp release that made the backup, on the
   machine or in an isolated profile. This creates the database, roles and
   schema. If obserp was already running before an update that includes this
   fix, quit and reopen it once so PostgreSQL restarts with the higher lock
   limit.
2. Restore the `.dump.age` file and its `.sha256` sidecar in Settings, or with
   `obserp-cli backup restore` as in [BUNDLE.md](../obserp/BUNDLE.md).
3. Sign in as an ordinary account and check workspace data, as BUNDLE.md
   describes.

The whole restore is one transaction: it commits completely or not at all.
Attachment bytes and native secrets are not in the archive; recover them from
the full cold backup. Restore `<DATA>/attachments` with its permissions intact
(for example `tar -xpf`): the app refuses an object that other users can read or
that anyone can write (`native-attachments.ts`).
The [native profile drill](#native-profile-drill) exercises this procedure.

## CLI database drill

### What the job proves

The runner refuses execution outside a GitHub-hosted Linux CI job. It creates its
own private temporary profile and PostgreSQL cluster on an unused loopback port,
with SCRAM authentication and generated private credentials. It never discovers
or selects an existing installation. All PostgreSQL tools come from the same
installed version directory.

The fixture has related records, duplicate rows, nulls, an empty table, a large
integer and a recorded write timestamp. A read-only role gives the archive real
grant metadata. The job builds `obserp-cli` from source, invokes its encrypted
`backup export`, drops the synthetic database, recreates it empty and invokes
`backup restore`. A runtime-generated passphrase stays in memory and reaches both
commands through stdin only. The CLI verifies the encrypted `.dump.age` archive's
checksum and authenticated plaintext before restoration. The runner
then compares the complete user-table set, row counts and SHA-256 fingerprints of
sorted complete PostgreSQL row JSON strings. It retains the exact numeric text
rather than converting database numbers through JavaScript floating point.

The runner stops only its owned cluster and removes its private temporary files.
A stop failure fails the job and leaves the profile for the disposable runner to
discard. It never runs a container, app or AI model.

### Evidence and timing definitions

Only `.local-stack/backup-drill-result.json` is uploaded, retained for 3 days.
The allowlisted report contains the scope, pass/fail status, failing stage,
aggregate before/after table and row counts, SHA-256 fingerprints and durations.
It contains no record values, database names, connection details, filesystem
paths, dump, checksum sidecar, process logs, environment, generated credentials or
backup passphrase.
Child command output is captured privately and errors expose only the stage.

`timings_ms` records setup, seed, snapshot, backup, wipe, restore, verification and
total elapsed durations. `rto_ms` measures the interval from immediately before
database deletion until restored rows and the recovered timestamp are verified.
It excludes cluster setup, fixture creation and backup time.

`rpo_ms` is the difference between the latest fixture write timestamp before
backup and the latest recovered fixture timestamp. All fixture writes stop before
backup. A successful drill requires identical rows and timestamps, so this
synthetic recovery gap must be zero. It does not estimate production backup age,
write loss under concurrent activity or a recovery service objective. Failed runs
can have null recovery timings because recovery was not demonstrated.

## Failure handling

Any failed command, changed table set, row-count mismatch, row-value mismatch,
timestamp mismatch or cleanup failure fails the job. Scheduled and manual runs on
`main` create a failure issue with a fixed deduplication marker and a link to the
Actions run. Further failures comment on the existing open issue. The separate
reporting job is the only job with issue-write permission. Pull requests and
manual runs on other branches never file issues.

Inspect the failing stage and aggregate report first. Reproduce using a new
manual workflow run after fixing the cause. Do not download or publish database
dumps or add a real connection string to this workflow. A runner setup failure
can occur before a report exists; its failed job still triggers issue reporting.

## Local checks

Run `node --test .github/scripts/backup-drill.test.mjs` for verification, safety,
failure sanitization and notification tests without starting PostgreSQL. The real
CLI database drill runs only in the isolated hosted CI job. The full ERP drill also
runs on a local lane, and the native profile drill runs locally, as above.
