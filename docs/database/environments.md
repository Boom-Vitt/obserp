# PostgreSQL Environments (`prod` & `dev`)

`obserp` runs Sovereign Kernel loopback SCRAM-SHA-256 PostgreSQL 16 clusters with least-privilege roles (`boombignose_auth`, `boombignose_rest` `noinherit nobypassrls`) and zero cloud database dependencies.

| Environment | Loopback Address | Data Directory (`0700`) | Secrets (`0700` / `0600`) | MFA Policy (`totp_required`) | App Port |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **`prod`** | `127.0.0.1:54329` | `~/.local/share/boombignose/pg` | `~/.local/share/boombignose/pg.secrets` | `true` (preserved on live clusters) | `3100` |
| **`dev`** | `127.0.0.1:54429` | `~/.local/share/boombignose-dev/pg` | `~/.local/share/boombignose-dev/pg.secrets` | `false` (relaxed for local worktrees) | `3200` |
| **`demo`** *(protected)* | `127.0.0.1:54339` | `~/.local/share/boombignose-demo/pg` | `~/.local/share/boombignose-demo/pg.secrets` | Untouched reviewer stack (`3210`/`54331`) | `3210` |

## Commands (`scripts/db-env.sh` / `obserp-cli db`)

### Upgrading the KB index (20261231100514 and 20261231100515)

Back up the intended profile, quit the app and its daemon, and let other
transactions in that database finish before upgrading. Keep clients closed
until startup completes. The bundled runner and CLI commit each file
separately. Do not batch these two migrations in one transaction.

If the drain check in `20261231100515_kb_index_drain.sql` reports SQLSTATE
`55006`, close any remaining clients normally after saving their work.
Have the database operator resolve outstanding prepared transactions if
present. Retry the same app startup or `sh scripts/db-env.sh migrate <profile>`
on the same profile with the default READ COMMITTED migration connection.
Do not clear the migration journal, kill sessions, or change the application's
transaction isolation. Completed migrations stay recorded. Replaying a file
whose journal entry was interrupted is safe. The cleanup discards only stale
KB excerpts. Use a reviewed forward migration for corrections and re-index
from the published originals.

```sh
# Inspect both prod and dev clusters (running state, migration count, org/user counts)
sh scripts/db-env.sh status

# Initialize / start and apply all db/migrations/*.sql idempotently
sh scripts/db-env.sh up all
sh scripts/db-env.sh up dev
sh scripts/db-env.sh migrate prod

# Point obserpd / obserp-cli / psql in a terminal at dev (or prod)
eval "$(sh scripts/db-env.sh env dev)"

# Run a read/write SQL query against dev via PGPASSFILE (no password prompt or argv leak)
sh scripts/db-env.sh sql dev "SELECT count(*) FROM public.erp_schema_migrations;"

# Export a verified custom-format pg_dump backup
sh scripts/db-env.sh backup prod
sh scripts/db-env.sh backup dev

# Stop dev (stopping prod requires explicit --confirm-prod)
sh scripts/db-env.sh down dev
```
