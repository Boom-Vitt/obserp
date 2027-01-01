#!/bin/sh
# Start and stop one job's database natively, on a shared Mac or a throwaway VM. No container runs:
# it is the source-built PostgreSQL 16 the fast lane caches, given the roles and schemas the migrations
# expect (pg-shape.sql), the installed product's auth schema (obserp/internal/bundle/slim_auth.sql) and
# then every ERP migration.
#
#   pg-stack.sh prepare   take the host lock and remove this checkout's leftover cluster
#   pg-stack.sh start     create, start and migrate the cluster; write .local-stack/isolation.json
#   pg-stack.sh stop      stop and delete this checkout's cluster and release the host lock
#
# The bootstrap superuser is the installed product's (PG_SUPERUSER). `start` records it in
# isolation.json and, in a workflow, in $GITHUB_ENV, so later steps and tests read it from there.
#
# The cluster lives in .local-stack/pgdata and listens on 127.0.0.1 only, on a random free port in
# 55000-59999 that is neither one of the owner's installs nor one the job's other services were given.
# Every login role gets one random password, kept in .local-stack/pgpass. Steps and tests reach the
# cluster through .local-stack/bin/psql, which is pinned to it. ERP_PG_TREE overrides the PostgreSQL
# tree (default dist/postgres-server).
# pgtap-all.sh supplies its own private ERP_STACK_DIR and prepares its tree with install-extensions.
#
# One host lock keeps a single ERP stack running at a time on a shared Mac. The lock names its owner by
# the job's Runner.Worker process (pid and start time), so a waiter takes it over once that process is
# gone, as after a cancelled job; `stop` releases it, and so does a `prepare` that is interrupted or
# fails before it is done.
set -eu

command_name=${1:-start}
case "$command_name" in
  prepare|start|stop|install-extensions) ;;
  *)
    echo "usage: pg-stack.sh [prepare|start|stop|install-extensions]" >&2
    exit 2
    ;;
esac

self_hosted() { [ -z "${ERP_STACK_DIR:-}" ] && [ "${RUNNER_ENVIRONMENT:-}" = self-hosted ]; }

state=${ERP_STACK_DIR:-.local-stack}
data=$state/pgdata
tree=${ERP_PG_TREE:-dist/postgres-server}
PG_SUPERUSER=${PG_SUPERUSER:-boombignose}
lock_dir=${ERP_STACK_LOCK:-/tmp/obserp-erp-stack.lock}
# A lock with no usable owner (killed between mkdir and the owner file, or an old pid=0 entry) is
# abandoned after this many minutes; an owner file is written a few milliseconds after the mkdir.
orphan_minutes=${ERP_STACK_LOCK_ORPHAN_MINUTES:-2}
me="${RUNNER_NAME:-local} ${GITHUB_RUN_ID:-0}.${GITHUB_RUN_ATTEMPT:-0} ${GITHUB_JOB:-job}"

# The runner process that owns this step. The lock outlives a step, so a waiter can tell a
# dead holder (runner stopped or killed mid-job) from a live one. A step whose job was torn down
# has no Runner.Worker above it: that is a failure, never an owner "0".
# ERP_STACK_OWNER_PID names the owner directly; tests use it.
worker_pid() {
  if [ -n "${ERP_STACK_OWNER_PID:-}" ]; then
    echo "$ERP_STACK_OWNER_PID"
    return 0
  fi
  pid=$$
  while [ "$pid" -gt 1 ]; do
    case $(ps -o comm= -p "$pid" 2>/dev/null) in
      *Runner.Worker*) echo "$pid"; return 0 ;;
    esac
    pid=$(ps -o ppid= -p "$pid" 2>/dev/null | tr -d ' ')
    [ -n "$pid" ] || break
  done
  return 1
}

process_start() {
  ps -o lstart= -p "$1" 2>/dev/null | sed 's/^ *//; s/ *$//'
}

lock_is_stale() {
  holder=$(sed -n 's/^pid=//p' "$lock_dir/owner" 2>/dev/null || true)
  if [ -n "$holder" ] && [ "$holder" != 0 ]; then
    kill -0 "$holder" 2>/dev/null || return 0
    # The pid is alive, but a process that started later is not the job that took the lock.
    started=$(sed -n 's/^start=//p' "$lock_dir/owner" 2>/dev/null || true)
    [ -z "$started" ] || [ "$(process_start "$holder")" = "$started" ] || return 0
    return 1
  fi
  [ -n "$(find "$lock_dir" -maxdepth 0 -mmin "+$orphan_minutes" 2>/dev/null)" ]
}

take_lock() {
  self_hosted || return 0
  if ! owner=$(worker_pid); then
    echo "No Runner.Worker above this step: its job is being torn down, so it does not take the ERP stack lock" >&2
    exit 1
  fi
  owner_start=$(process_start "$owner")
  waited=0
  until mkdir "$lock_dir" 2>/dev/null; do
    if lock_is_stale; then
      echo "Removing the ERP stack lock of a finished job: $(sed -n 's/^job=//p' "$lock_dir/owner" 2>/dev/null)" >&2
      # Rename first: only one waiter can move the stale directory away.
      if mv "$lock_dir" "$lock_dir.stale.$$" 2>/dev/null; then
        rm -rf "$lock_dir.stale.$$"
      fi
      continue
    fi
    if [ $((waited % 300)) -eq 0 ]; then
      echo "Waiting for the ERP stack lock held by $(sed -n 's/^job=//p' "$lock_dir/owner" 2>/dev/null) (${waited}s)" >&2
    fi
    sleep 15
    waited=$((waited + 15))
  done
  printf 'job=%s\npid=%s\nstart=%s\n' "$me" "$owner" "$owner_start" > "$lock_dir/owner"
  echo "Holding the ERP stack lock as $me"
}

release_lock() {
  self_hosted || return 0
  if [ "$(sed -n 's/^job=//p' "$lock_dir/owner" 2>/dev/null)" = "$me" ]; then
    rm -rf "$lock_dir"
  fi
}

stack_intact() {
  [ -n "$state_id" ] && [ "$(stack_directory_id "$stack_path")" = "$state_id" ] &&
    plain_stack_child "$stack_path/pgdata" && plain_stack_child "$stack_path/bin" &&
    [ ! -L "$data/postmaster.pid" ] || {
    echo "Refusing to use an aliased or changed stack directory: $state" >&2
    return 1
  }
}

stack_children_intact() {
  stack_intact &&
    current_data_id=$(stack_child_id "$stack_path/pgdata") && [ "$current_data_id" = "$data_id" ] &&
    current_bin_id=$(stack_child_id "$stack_path/bin") && [ "$current_bin_id" = "$bin_id" ]
}

# Stop and delete this checkout's cluster and its secrets, and nothing else.
free_stack() {
  if [ -z "${ERP_STACK_DIR:-}" ]; then
    if [ ! -e "$stack_path" ] && [ ! -L "$stack_path" ]; then return 0; fi
    state_id=$(stack_directory_id "$stack_path") || state_id=
  fi
  stack_intact || return 1
  data_id=$(stack_child_id "$stack_path/pgdata") || return 1
  bin_id=$(stack_child_id "$stack_path/bin") || return 1
  if [ -n "${ERP_STACK_DIR:-}" ]; then
    if [ -f "$data/postmaster.pid" ]; then
      read -r pid < "$data/postmaster.pid" || return 1
      case "$pid" in ''|*[!0-9]*) return 1 ;; esac
      [ "$pid" -gt 1 ] 2>/dev/null || return 1
      if kill -0 "$pid" 2>/dev/null; then
        postgres=$(CDPATH='' cd -- "$tree/bin" && pwd -P)/postgres
        case $(ps -ww -o command= -p "$pid") in
          "$postgres -D $data "*)
            stack_children_intact || return 1
            "$tree/bin/pg_ctl" -D "$data" -m fast -w -t 60 stop >/dev/null || return 1
            ;;
          *) echo "Refusing to stop PID $pid: it does not own $data" >&2; return 1 ;;
        esac
      fi
    fi
  elif [ -f "$data/PG_VERSION" ] && [ -x "$tree/bin/pg_ctl" ]; then
    stack_children_intact || return 1
    "$tree/bin/pg_ctl" -D "$data" -m fast -w -t 60 stop >/dev/null 2>&1 || true
  fi
  stack_children_intact || return 1
  rm -rf "$data" "$state/pgpass" "$state/pg.password" "$state/bin/psql" "$state/isolation.json"
}

if [ "$command_name" != install-extensions ]; then
  script_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd -P)
  . "$script_dir/stack-directory.sh"
  if [ -n "${ERP_STACK_DIR:-}" ]; then
    stack_path=$state
    state_id=${ERP_STACK_ID:-$(stack_directory_id "$stack_path")} || state_id=
    stack_intact || exit 1
  else
    stack_path=$(physical_directory .)/$state
  fi
fi

# Add a pinned extension release to this tree once: install_extension CONTROL_NAME REPO VERSION SHA256 [MAKE_ARG...]
install_extension() {
  control=$1 repo=$2 version=$3 sha=$4
  shift 4
  [ ! -f "$tree/share/extension/$control.control" ] || return 0
  archive=${repo#*/}-$version
  curl -fsSL --retry 3 --retry-all-errors --max-time 120 -o "$state/$archive.tar.gz" "https://github.com/$repo/archive/refs/tags/v$version.tar.gz"
  (cd "$state" && echo "$sha  $archive.tar.gz" | shasum -a 256 -c - >/dev/null)
  tar -xzf "$state/$archive.tar.gz" -C "$state"
  make -s -C "$state/$archive" install PG_CONFIG="$bin/pg_config" "$@" >/dev/null
}
install_extensions() {
  # pg_prove's container brought pgTAP.
  install_extension pgtap theory/pgtap 1.3.3 325ea79d0d2515bce96bce43f6823dcd3effbd6c54cb2a4d6c2384fffa3a14c7
  # assemble-server.sh builds pgvector on macOS only, and pg-shape.sql needs it. Same pin and options as there.
  install_extension vector pgvector/pgvector 0.8.7 cac0b10c360f05b2d521200105ba3697e773d4cd3731f5a915a7e37ebe0bea85 OPTFLAGS=
}

case "$command_name" in
  install-extensions)
    tree=$(CDPATH='' cd -- "$tree" && pwd)
    bin=$tree/bin
    install_extensions
    ;;
  prepare)
    # A lock taken here is released by `stop`. If this step is interrupted or fails before it is
    # done, release it now: the cancelled job's own `stop` may run before this step has taken the
    # lock, and then nothing would.
    prepared=0
    trap 'if [ "$prepared" = 0 ]; then release_lock; fi' EXIT
    trap 'exit 129' HUP
    trap 'exit 130' INT
    trap 'exit 143' TERM
    take_lock
    uptime
    free_stack
    prepared=1
    ;;
  stop)
    free_stack
    release_lock
    ;;
  start)
    port=$(node --input-type=module -e '
      import { freePort } from "./scripts/qa/isolation.mjs"
      const env = process.env, job = [env.OBSERP_PG_PORT, env.OBSERP_API_PORT, env.OBSERP_AUTH_PORT, env.OBSERP_REST_PORT, env.SMOKE_PORT]
      if (env.OBSERP_ERP_URL) job.push(new URL(env.OBSERP_ERP_URL).port)
      console.log(await freePort(55000, 60000, job.map(Number)))')
    tree=$(CDPATH='' cd -- "$tree" && pwd -P)
    bin=$tree/bin
    [ -x "$bin/initdb" ] || { echo "No PostgreSQL build in $tree" >&2; exit 1; }
    if [ -z "${ERP_STACK_DIR:-}" ]; then
      free_stack
    elif [ -e "$data" ]; then
      echo "Refusing to reuse PostgreSQL data in $state" >&2
      exit 1
    fi
    mkdir -p "$state/bin"
    chmod 700 "$state"
    old_umask=$(umask)
    umask 077
    openssl rand -hex 24 > "$state/pg.password"
    password=$(cat "$state/pg.password")
    printf '127.0.0.1:%s:*:*:%s\n' "$port" "$password" > "$state/pgpass"
    umask "$old_umask"
    state_path=$(CDPATH='' cd -P -- "$state" && pwd -P)
    export PGHOST=127.0.0.1 PGPORT="$port" PGUSER=postgres PGDATABASE=postgres PGPASSFILE="$state_path/pgpass"
    install_extensions

    # The same server settings as the desktop's cluster, with a UTC clock.
    "$bin/initdb" -D "$data" -U "$PG_SUPERUSER" --pwfile="$state/pg.password" --auth-local=scram-sha-256 --auth-host=scram-sha-256 \
      --encoding=UTF8 --locale=C --no-instructions >/dev/null
    "$bin/pg_ctl" -D "$data" -l "$state/postgres.log" -w -t 60 \
      -o "-c listen_addresses=127.0.0.1 -c port=$port -c unix_socket_directories= -c timezone=UTC -c fsync=off" start >/dev/null
    psql() { "$bin/psql" -X -q -v ON_ERROR_STOP=1 "$@"; }
    psql -U "$PG_SUPERUSER" -v "password=$password" -f .github/scripts/pg-shape.sql >/dev/null
    psql -U "$PG_SUPERUSER" -f obserp/internal/bundle/slim_auth.sql >/dev/null

    # Every ERP migration in order, one transaction each.
    applied=0
    for migration in db/migrations/*.sql; do
      PGOPTIONS='-c client_min_messages=warning' "$bin/psql" -X -q -v ON_ERROR_STOP=1 --single-transaction -f "$migration" >/dev/null \
        || { echo "Migration failed: $migration" >&2; exit 1; }
      applied=$((applied + 1))
    done
    # Owners are otherwise sent to two-step enrolment first; the browser fixtures sign in with a password.
    psql -c "update private.authentication_policy set totp_required=false" >/dev/null

    printf '#!/bin/sh\nexport PGHOST=127.0.0.1 PGPORT=%s PGPASSFILE="%s"\nexec "%s/psql" "$@"\n' "$port" "$PGPASSFILE" "$bin" > "$state/bin/psql"
    chmod 755 "$state/bin/psql"
    node -e 'const fs = require("node:fs"); fs.writeFileSync(process.argv[1], JSON.stringify({ root: fs.realpathSync("."), db: Number(process.argv[2]), superuser: process.argv[3] }, null, 2))' "$state/isolation.json" "$port" "$PG_SUPERUSER"
    if [ -n "${GITHUB_ENV:-}" ]; then echo "PG_SUPERUSER=$PG_SUPERUSER" >> "$GITHUB_ENV"; fi
    echo "Native ERP database on 127.0.0.1:$port ($applied migrations)"
    ;;
esac
