#!/bin/sh
# Run the pgTAP suite (db/tests and db/audit/tests) on a throwaway native PostgreSQL. No container.
#
#   OBSERP_PG_BIN=<postgres bin dir> pgtap-all.sh [FILE...]
#
# The PostgreSQL tree above OBSERP_PG_BIN is cached with its pinned extensions in .local-stack.
# Each invocation gets a private cluster directory under TMPDIR. A gate can supply a fresh
# PGTAP_STACK_DIR so it can clean up that exact cluster if this runner is killed.
# pg-stack.sh creates the database from empty (pg-shape.sql, the slim auth schema,
# every ERP migration) on a random free port and stops it when the run exits.
# Prints pass and fail counts (files and assertions) and the failing files; the full log is in
# a private run directory under PGTAP_OUT (default: .scratch/pgtap). Files listed one per line in
# ${PGTAP_EXPECTED_FAILURES:-.github/scripts/pgtap-expected-failures.txt}
# (blank lines and # comments ignored) may fail; any other failure exits 1. A listed file that passes is printed for removal.
set -eu
script_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd -P)
. "$script_dir/stack-directory.sh"
cd "$(git rev-parse --show-toplevel)"
bin=${OBSERP_PG_BIN:?set OBSERP_PG_BIN to a PostgreSQL bin directory}
src=$(CDPATH='' cd -- "$bin/.." && pwd)
out_root=${PGTAP_OUT:-.scratch/pgtap}
mkdir -p "$out_root"
out=$(mktemp -d "$out_root/run.$$.XXXXXX")
echo "pgTAP logs: $out"
cache=.local-stack/pgtap-trees
mkdir -p "$cache"
cache=$(physical_directory "$cache")
if [ -n "${PGTAP_STACK_DIR:-}" ]; then
  requested=$PGTAP_STACK_DIR
  refuse_stack() { echo "pgtap-all: stack path contains a symlink or ..: $requested" >&2; exit 1; }
  case /$requested/ in */../*) refuse_stack ;; esac
  case $requested in /*) ;; *) requested=$(physical_directory .)/$requested ;; esac
  parent=$(dirname -- "$requested")
  physical_parent=$(physical_directory "$parent")
  logical_parent=$(CDPATH='' cd -L -- "$parent" && pwd -L)
  [ "$physical_parent" = "$logical_parent" ] || refuse_stack
  state=${physical_parent%/}/$(basename -- "$requested")
  mkdir -m 700 -- "$state"
else
  tmp=$(physical_directory "${TMPDIR:-/tmp}")
  state=$(mktemp -d "${tmp%/}/obserp-pgtap.XXXXXX")
fi
state_id=$(stack_directory_id "$state")
export ERP_STACK_DIR=$state ERP_STACK_ID=$state_id
stage=
stage_id=
started=0
owned_stack() {
  [ "$(stack_directory_id "$state")" = "$state_id" ] && plain_stack_child "$state/pgdata"
}
cleanup() {
  rc=$?
  trap - EXIT
  stopped=1
  if ! owned_stack; then
    stopped=0
    echo "pgtap-all: stack directory changed: $state" >&2
    [ "$rc" -ne 0 ] || rc=1
  elif [ "$started" -eq 1 ] && ! ERP_PG_TREE=$tree sh .github/scripts/pg-stack.sh stop; then
    stopped=0
    echo "pgtap-all: could not stop PostgreSQL in $state" >&2
    [ "$rc" -ne 0 ] || rc=1
  fi
  if owned_stack; then
    if [ -f "$state/postgres.log" ] && [ ! -L "$state/postgres.log" ]; then
      cp "$state/postgres.log" "$out/postgres.log" || :
    fi
  fi
  if [ -n "$stage" ] && { [ -e "$stage" ] || [ -L "$stage" ]; }; then
    if [ "$(stack_directory_id "$stage")" = "$stage_id" ]; then
      rm -rf "$stage"
    else
      echo "pgtap-all: staging directory changed: $stage" >&2
      [ "$rc" -ne 0 ] || rc=1
    fi
  fi
  if [ "$stopped" -eq 1 ]; then
    if owned_stack; then
      rm -rf "$state"
    else
      echo "pgtap-all: stack directory changed: $state" >&2
      [ "$rc" -ne 0 ] || rc=1
    fi
  fi
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

key=$(printf '%s\n' "$src" | shasum -a 256 | cut -d ' ' -f1)
tree=$cache/$key
if [ ! -d "$tree" ]; then
  stage=$(mktemp -d "$cache/.build.XXXXXX")
  stage_id=$(stack_directory_id "$stage")
  for d in bin lib share include; do cp -R "$src/$d" "$stage/"; done
  # The desktop bundle has no pgvector; pg-shape.sql needs it. Same pin as assemble-server.sh.
  if [ ! -f "$stage/share/extension/vector.control" ]; then
    curl -fsSL --retry 3 --retry-all-errors --max-time 120 -o "$state/pgvector.tar.gz" https://github.com/pgvector/pgvector/archive/refs/tags/v0.8.7.tar.gz
    (cd "$state" && echo "cac0b10c360f05b2d521200105ba3697e773d4cd3731f5a915a7e37ebe0bea85  pgvector.tar.gz" | shasum -a 256 -c - >/dev/null)
    tar -xzf "$state/pgvector.tar.gz" -C "$state"
    make -s -C "$state/pgvector-0.8.7" install PG_CONFIG="$stage/bin/pg_config" OPTFLAGS= >"$out/pgvector-make.log" 2>&1 \
      || { tail -n 20 "$out/pgvector-make.log" >&2; exit 1; }
  fi
  ERP_PG_TREE=$stage sh .github/scripts/pg-stack.sh install-pgtap
  # Rename the complete tree into place. A concurrent builder can win, but its tree is already complete.
  [ "$(stack_directory_id "$stage")" = "$stage_id" ] || exit 1
  node -e 'const fs = require("node:fs"); const [stage, tree] = process.argv.slice(1)
    try { fs.renameSync(stage, tree) }
    catch (err) { if (!["EEXIST", "ENOTEMPTY"].includes(err.code)) throw err }' "$stage" "$tree"
fi

started=1
ERP_PG_TREE=$tree sh .github/scripts/pg-stack.sh start >"$out/stack.log" 2>&1 \
  || { tail -n 20 "$out/stack.log" >&2; echo "pgtap-all: database start failed" >&2; exit 1; }
# Created once here, so pgtap.sh neither creates nor drops it per file.
"$state/bin/psql" -X -q -U postgres -d postgres -v ON_ERROR_STOP=1 -c 'create extension if not exists pgtap with schema extensions'

[ "$#" -gt 0 ] || set -- db/tests/*.sql db/audit/tests/*.sql
: >"$out/run.log"
: >"$out/status.txt"
for f in "$@"; do
  rc=0
  if ! grep -q 'plan(' "$f"; then
    # Plain psql scripts (no TAP plan) pass when they run to the end, as in erp-e2e.yml.
    res=$("$state/bin/psql" -X -q -U postgres -d postgres -v ON_ERROR_STOP=1 -f "$f" 2>&1) || rc=$?
    tests=0; failed=0; [ "$rc" -eq 0 ] || failed=1
  else
    # Role switches to kb_indexer/boombignose_app/boombignose and dblink need the superuser, as in erp-e2e.yml.
    user=postgres; grep -qE 'kb_indexer|boombignose_app|role boombignose;|extension if not exists dblink' "$f" && user=$(node -p 'require(process.argv[1]).superuser' "$state/isolation.json")
    res=$(PGTAP_USER=$user sh .github/scripts/pgtap.sh "$PWD/$f" 2>&1) || rc=$?
    # prove prints "Files=1, Tests=<run>" always and "(Wstat: .. Tests: <run> Failed: <n>)" on failure.
    tests=$(printf '%s\n' "$res" | sed -n 's/^Files=[0-9]*, Tests=\([0-9]*\).*/\1/p')
    failed=$(printf '%s\n' "$res" | sed -n 's/.*Tests: [0-9]* Failed: \([0-9]*\)).*/\1/p')
  fi
  printf '=== %s rc=%s\n%s\n' "$f" "$rc" "$res" >>"$out/run.log"
  if [ "$rc" -eq 0 ]; then st=PASS; else st=FAIL; fi
  echo "$st ${tests:-0} ${failed:-0} $f" >>"$out/status.txt"
done
awk '{ f[$1]++; t += $2; x += $3 }
  END { printf "pgTAP files: %d pass, %d fail; assertions: %d run, %d failed\n", f["PASS"], f["FAIL"], t, x }' "$out/status.txt"
expect=${PGTAP_EXPECTED_FAILURES:-.github/scripts/pgtap-expected-failures.txt}
listed() { [ -f "$expect" ] && grep -v '^[[:space:]]*#' "$expect" | grep -qxF "$1"; }
unexpected=0
while read -r st tests failed f; do
  if [ "$st" = FAIL ]; then
    if listed "$f"; then echo "  expected failure: $f ($failed/$tests failed)"; else echo "  FAIL: $f ($failed/$tests failed)"; unexpected=1; fi
  elif listed "$f"; then
    echo "  now passing, remove from $expect: $f"
  fi
done <"$out/status.txt"
exit "$unexpected"
