#!/bin/sh
# Regenerates docs/database/schema-inventory.md from a throwaway native PostgreSQL (no container) after a
# migration replay. It only reads pg_catalog.
# Usage: OBSERP_PG_BIN=<postgres bin dir> db/audit/inventory.sh
# Same database setup as .github/scripts/pgtap-all.sh: random free port, stopped on every exit path.
set -eu
cd "$(dirname "$0")/../.."
: "${OBSERP_PG_BIN:?set OBSERP_PG_BIN to a PostgreSQL bin directory}"
tree=.local-stack/pgtap-tree
out=docs/database/schema-inventory.md
# pgtap-all.sh prepares the PostgreSQL tree (with pgvector) once; a one-file run does just that.
[ -f "$tree/.source" ] || PGTAP_OUT=.scratch/inventory-prep sh .github/scripts/pgtap-all.sh db/audit/check_fk_indexes.sql >/dev/null
trap 'ERP_PG_TREE=$tree sh .github/scripts/pg-stack.sh stop >/dev/null 2>&1 || true' EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
ERP_PG_TREE=$tree sh .github/scripts/pg-stack.sh start >.scratch/inventory-start.log 2>&1 \
  || { tail -n 20 .scratch/inventory-start.log >&2; echo "inventory: database start failed" >&2; exit 1; }
.local-stack/bin/psql -X -qAt -U postgres -d postgres -v ON_ERROR_STOP=1 -f db/audit/report.sql > "$out.tmp"
mv "$out.tmp" "$out"
echo "Wrote $out"
