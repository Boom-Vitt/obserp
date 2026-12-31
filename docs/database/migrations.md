# Migration versions

Each file in `db/migrations` is named `YYYYMMDDHHMMSS_lower_snake.sql`. The
14-digit prefix is the version, and the file name decides the order.

## Why a new file must sort last

- A fresh install applies every file in file-name order: the desktop runner
  (`applyMigrations` in `obserp/internal/bundle/postgres.go`), `.github/scripts/pg-stack.sh`
  and the CI test stacks.
- An installed database records file names in `public.erp_schema_migrations`.
  On upgrade it applies every file that is not recorded, in name order. A late
  file that sorts early is therefore not skipped. It runs after the newer files
  on an upgraded database, but before them on a fresh install, so the two can
  end with different schemas.

## Future-dated history

As of 2026-12-12, the 475 files include 123 that are dated after that day. Of
these, 106 are dated 2026-12-31, and their `HHMMSS` part is used as a counter
up to `20261231099800`. Also, 53 versions are not real clock times, for example
minute `98`. A file stamped with today's time would sort before all 123 of
them.

These names are already recorded in installed databases. Never rename, edit or
delete a migration after it merges. Correct it with a new migration.

## Create the next migration

```sh
pnpm db:migration next add_widgets   # dry run: prints the version and path
pnpm db:migration new add_widgets    # creates db/migrations/<version>_add_widgets.sql
node scripts/learning-pack-migration.mjs ai-basics   # course packs use the same allocator
```

The new version is the later of:

- the first valid UTC time after the highest version in your working tree and
  in the base branch;
- the current UTC time.

Until the clock passes the 31 December series, the version continues one
second at a time: `20261231100000`, then `20261231100001`, and so on. Invalid
times roll over to the next valid time, for example `20261231099800` becomes
`20261231100000` and `20261231235959` becomes `20270101000000`. The tool stops
on a malformed existing version, on an overflow past year 9999, and before it
would overwrite an existing file. It writes the body to a hidden staging file in
the same folder and links it into place only once the write has succeeded, so a
failed write (a full disk, a file size limit) leaves no partial `.sql` file.
Concurrent `new` runs on the same migration
folder take turns through the lock directory `db/migrations/.db-migration.lock`,
so they meet whatever their TMPDIR, working directory or path to the folder.
Appliers read only `*.sql` files. A run that waits more than 2 seconds stops and
names the lock; remove it yourself only if no run holds it.

## Check before merging

```sh
pnpm db:migration check   # or: pnpm test:qa, which the local gate and CI run
```

The check compares the working tree with a base. The base is
`MIGRATION_BASE`, otherwise the first of `local/integration`, `origin/main` and
`main` that exists. A file counts as new if neither the base nor the fork point
contains it. Each new file needs a valid name and a real UTC time. Its version
must also be above every version in the base and the fork point, and must not
repeat another new file's version. Older history is never checked against
these rules. A named base that cannot be resolved, or a base tree git cannot
read, stops both `check` and `new` instead of being treated as empty.

If the base gains newer migrations while your branch is open, the check fails.
Move your unmerged file to a new version:
`git mv db/migrations/<old>.sql db/migrations/<version from next>_<name>.sql`.

## Limits

- When no base exists (a shallow CI checkout, or no `.git`), or the base and
  fork point have no `db/migrations` history (`origin/main` still uses
  `supabase/migrations`), the check uses a verified baseline instead: the 475
  files up to `20261231099800`, pinned by a SHA-256 of their names in
  `scripts/qa/migration-versions-lib.mjs`. Any change to that set, such as a new
  file below the tip or a renamed old file, fails the check; new files must sort
  after it. Once `origin/main` carries `db/migrations`, the base takes over.
- Git commands run without inherited `GIT_*` variables, so a hook's `GIT_DIR`
  or `GIT_INDEX_FILE` cannot point them at another repository.
- On the base branch itself, nothing counts as new. Run the check on the lane
  branch before you merge it.
- The check does not detect edits to, or deletion of, merged migrations.
- A hand-picked version far in the future passes the check. It moves the
  starting point up for every later migration. Use `pnpm db:migration new`.
