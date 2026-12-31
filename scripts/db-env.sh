#!/bin/sh
# Manage isolated Sovereign Kernel PostgreSQL 16 environments (prod & dev).
# - prod: 127.0.0.1:54329 (~/.local/share/boombignose/pg) — TOTP enforced
# - dev:  127.0.0.1:54429 (~/.local/share/boombignose-dev/pg) — TOTP relaxed for local dev
# Protected reviewer demo (:54331/:54339, ~/.local/share/boombignose-demo/pg) is never touched.
set -eu

REPO=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
export OBSERP_REPO_ROOT="$REPO"
BIN_DIR="${XDG_CACHE_HOME:-$HOME/.cache}/obserp-db-cli"
CLI="$BIN_DIR/obserp-cli"

ensure_cli() {
  if [ ! -x "$CLI" ] || [ -n "$(find "$REPO/obserp/cmd/obserp-cli" -name '*.go' -newer "$CLI" 2>/dev/null)" ]; then
    mkdir -p -m 700 "$BIN_DIR"
    (cd "$REPO/obserp" && go build -o "$CLI" ./cmd/obserp-cli)
  fi
}

resolve_pg_tools() {
  for cand in \
    "${OBSERP_BUNDLE:-}/postgres" \
    "$REPO/dist/bundle/postgres" \
    "$REPO/dist/slim-bundle/postgres" \
    "/Applications/obserp.app/Contents/Resources/bundle/postgres"
  do
    if [ -x "$cand/bin/psql" ]; then
      PG_ROOT="$cand"
      return 0
    fi
  done
  echo "db-env: portable psql not found" >&2
  exit 1
}

cmd=${1:-status}
shift || true

case "$cmd" in
  up|down|status|migrate|env)
    ensure_cli
    exec "$CLI" db "$cmd" "$@"
    ;;
  sql)
    target=${1:-}
    [ -n "$target" ] || { echo "usage: scripts/db-env.sh sql <prod|dev> [SQL|-f file.sql]" >&2; exit 2; }
    shift
    ensure_cli
    resolve_pg_tools
    eval "$("$CLI" db env "$target")"
    export DYLD_LIBRARY_PATH="$PG_ROOT/lib${DYLD_LIBRARY_PATH:+:$DYLD_LIBRARY_PATH}"
    if [ $# -eq 0 ]; then
      exec "$PG_ROOT/bin/psql" -w -h 127.0.0.1 -p "$OBSERP_PG_PORT" -U boombignose -d boombignose
    elif [ "$1" = "-f" ]; then
      shift
      exec "$PG_ROOT/bin/psql" -w -v ON_ERROR_STOP=1 -h 127.0.0.1 -p "$OBSERP_PG_PORT" -U boombignose -d boombignose -f "$@"
    else
      exec "$PG_ROOT/bin/psql" -w -v ON_ERROR_STOP=1 -h 127.0.0.1 -p "$OBSERP_PG_PORT" -U boombignose -d boombignose -c "$*"
    fi
    ;;
  backup)
    target=${1:-prod}
    shift || true
    out_dir=${1:-}
    [ $# -gt 0 ] && shift || true
    ensure_cli
    resolve_pg_tools
    eval "$("$CLI" db env "$target")"
    export DYLD_LIBRARY_PATH="$PG_ROOT/lib${DYLD_LIBRARY_PATH:+:$DYLD_LIBRARY_PATH}"
    if [ -z "$out_dir" ]; then
      out_dir="$(dirname "$OBSERP_DATA")/backups"
    fi
    mkdir -p -m 700 "$out_dir"
    if [ $# -eq 0 ]; then
      set -- --unencrypted
    fi
    "$CLI" backup export "$@" --url "postgresql://boombignose@127.0.0.1:${BOOMBIGNOSE_PG_PORT}/boombignose" --dir "$out_dir"
    ;;
  *)
    echo "usage: scripts/db-env.sh <status|up|down|migrate|env|sql|backup> [prod|dev|all]" >&2
    exit 2
    ;;
esac
