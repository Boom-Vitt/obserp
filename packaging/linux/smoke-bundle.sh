#!/bin/sh
# Boot the Linux or macOS native bundle (slim obserpd or legacy layout) and require /api/health.
# This uses the harness serve command, not a click of the AppImage or DMG.
# Windows uses packaging/windows/smoke-bundle.ps1.
set -eu
root=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
cd "$root"
bundle=${OBSERP_SMOKE_BUNDLE:-$root/dist/bundle}
need_exec() {
  if [ ! -x "$1" ]; then
    echo "not executable: $1" >&2
    ls -l "$1" >&2 || true
    exit 1
  fi
}

# Any obserpd means a slim bundle; a leftover Node runtime beside it is refused, never smoked as legacy.
slim=0
if [ -e "$bundle/obserpd" ]; then
  slim=1
  for forbidden in node node.exe erp postgrest auth; do
    if [ -e "$bundle/$forbidden" ]; then
      echo "slim smoke refused legacy runtime: $forbidden" >&2
      exit 1
    fi
  done
fi

need_exec "$bundle/postgres/bin/postgres"
for tool in psql pg_dump pg_restore; do
  need_exec "$bundle/postgres/bin/$tool"
  "$bundle/postgres/bin/$tool" --version | grep -F '(PostgreSQL) 16.15'
done
test -s "$bundle/postgres/prelude-after-auth.sql"

if [ "$slim" = 1 ]; then
  need_exec "$bundle/obserpd"
else
  need_exec "$bundle/node"
  test -s "$bundle/erp/server.js"
  case "$(uname -s):$(uname -m)" in
    Linux:x86_64) erp_target=linux-x64 ;;
    Darwin:arm64) erp_target=darwin-arm64 ;;
    *) echo "unsupported ERP smoke host" >&2; exit 1 ;;
  esac
  "$bundle/node" "$root/packaging/erp-dependencies.mjs" smoke "$bundle/erp" "$erp_target"
  need_exec "$bundle/auth/auth"
  test -d "$bundle/auth/migrations"
  need_exec "$bundle/postgrest/postgrest"
fi

if [ "$slim" = 1 ] && [ "$(uname -s):$(uname -m)" = Darwin:arm64 ]; then
  # The Apple silicon slim bundle ships no Ollama: every AI path runs on direct MLX.
  if [ -e "$bundle/ollama" ]; then
    echo "Apple silicon slim bundle must not contain ollama" >&2
    exit 1
  fi
elif [ -x "$bundle/ollama/ollama" ]; then
  ollama_bin=$bundle/ollama/ollama
elif [ -x "$bundle/ollama/bin/ollama" ]; then
  ollama_bin=$bundle/ollama/bin/ollama
else
  echo "ollama binary missing in $bundle" >&2
  ls -l "$bundle/ollama" "$bundle/ollama/bin" >&2 || true
  exit 1
fi
if [ -n "${ollama_bin:-}" ]; then
  test -s "$bundle/ollama/OLLAMA_LICENSE.txt"
fi
if [ -d "$bundle/ollama/lib/ollama/cuda_v12" ] || [ -d "$bundle/ollama/lib/ollama/cuda_v13" ]; then
  echo "cuda runner was packed" >&2
  exit 1
fi

# shellcheck disable=SC1091
. "$root/packaging/linux/port-free.sh"

if [ "$slim" = 1 ]; then
  resolved=$(python3 - <<'PY'
import os, re
from urllib.parse import urlparse

env = os.environ
def port(value):
    if not re.fullmatch(r'[1-9][0-9]*', value) or int(value) > 65535:
        raise SystemExit("smoke ports must be canonical decimal integers 1..65535")
    return value

def origin(raw):
    m = re.fullmatch(r'http://(?:127\.0\.0\.1|localhost|\[::1\]):([0-9]+)/?', raw)
    u = urlparse(raw)
    if u.scheme != 'http' or u.hostname not in ('127.0.0.1', 'localhost', '[::1]') or u.username or u.password or u.path not in ('', '/') or u.query or u.fragment or not m:
        raise SystemExit("smoke endpoints must be HTTP loopback origins with explicit ports")
    return port(m.group(1))

erp_port = origin(env.get("OBSERP_ERP_URL", "http://127.0.0.1:3100"))
pg_port = port(env.get("OBSERP_PG_PORT", "54329"))
shared = env.get("RUNNER_ENVIRONMENT") == "self-hosted"
raw_ollama = f"127.0.0.1:{env['SMOKE_PORT']}" if (shared and env.get("SMOKE_PORT")) else env.get("OLLAMA_HOST", "127.0.0.1:11434")
ollama_port = origin(raw_ollama if "://" in raw_ollama else f"http://{raw_ollama}")
ports = [erp_port, pg_port, ollama_port]
if len(set(ports)) != len(ports):
    raise SystemExit("smoke ports must all be distinct")
if shared:
    reserved = {"3100", "3210", "5432", "11434", "54321", "54323", "54324", "54325", "54329"}
    taken = [p for p in ports if p in reserved]
    if taken:
        raise SystemExit(f"a shared machine's smoke must not use its owner's ports: {' '.join(taken)}")
print(f"http://127.0.0.1:{erp_port} {erp_port} {pg_port} {ollama_port} 127.0.0.1:{ollama_port}")
PY
  )
  read -r erp_origin erp_port pg_port ollama_port ollama_host <<EOF
$resolved
EOF
  wait_ports_free "$erp_port" "$pg_port" "$ollama_port"
else
  # Resolve the native environment once, before any process can adopt a listener.
  # The smoke requires plain HTTP loopback: the native children do not terminate TLS.
  resolved=$("$bundle/node" <<'JS'
const env = process.env;
function port(value) {
  if (!/^[1-9][0-9]*$/.test(value) || Number(value) > 65535) {
    throw new Error("smoke ports must be canonical decimal integers 1..65535");
  }
  return value;
}
function origin(raw) {
  const u = new URL(raw);
  const explicit = raw.match(/^http:\/\/(?:127\.0\.0\.1|localhost|\[::1\]):([0-9]+)\/?$/);
  if (u.protocol !== "http:" || !["127.0.0.1", "localhost", "[::1]"].includes(u.hostname) ||
      u.username || u.password || u.pathname !== "/" || u.search || u.hash || !explicit) {
    throw new Error("smoke endpoints must be HTTP loopback origins with explicit ports");
  }
  return { port: port(explicit[1]) };
}
const erp = origin(env.OBSERP_ERP_URL || "http://127.0.0.1:3100");
const api = port(env.OBSERP_API_PORT || "54321");
const auth = port(env.OBSERP_AUTH_PORT || "54323");
const rest = port(env.OBSERP_REST_PORT || "54324");
const pg = port(env.OBSERP_PG_PORT || "54329");
const shared = env.RUNNER_ENVIRONMENT === "self-hosted";
const rawOllama = shared && env.SMOKE_PORT ? `127.0.0.1:${env.SMOKE_PORT}` : env.OLLAMA_HOST || "127.0.0.1:11434";
const ollama = origin(rawOllama.includes("://") ? rawOllama : `http://${rawOllama}`);
const ports = [erp.port, api, auth, rest, pg, ollama.port];
if (new Set(ports).size !== ports.length) throw new Error("smoke ports must all be distinct");
if (shared) {
  const reserved = ["3100", "3210", "5432", "11434", "54321", "54323", "54324", "54325", "54329"];
  const taken = ports.filter((value) => reserved.includes(value));
  if (taken.length) throw new Error(`a shared machine's smoke must not use its owner's ports: ${taken.join(" ")}`);
}
// Native services bind IPv4 loopback; resolve accepted loopback aliases to it.
console.log([`http://127.0.0.1:${erp.port}`, ...ports, `127.0.0.1:${ollama.port}`].join(" "));
JS
  )
  read -r erp_origin erp_port api_port auth_port rest_port pg_port ollama_port ollama_host <<EOF
$resolved
EOF
  api_origin="http://127.0.0.1:$api_port"
  wait_ports_free "$erp_port" "$pg_port" "$api_port" "$auth_port" "$rest_port" "$ollama_port"
fi

data=$(mktemp -d)
pgdata=$data/pg
trap 'rm -rf "$data"' EXIT
unset OPENROUTER_API_KEY OPENAI_API_KEY ANTHROPIC_API_KEY RESEND_API_KEY OPENROUTER_MODEL || true
export OBSERP_BUNDLE="$bundle"
export OBSERP_DATA="$pgdata"
export OBSERP_PG_PORT="$pg_port"
export OBSERP_ERP_URL="$erp_origin"
export OLLAMA_HOST="$ollama_host"
export OBSERP_ALLOW_SIGNUP=1
unset OBSERP_PUBLIC_ORIGIN || true
if [ "$slim" = 0 ]; then
  export OBSERP_API_PORT="$api_port"
  export OBSERP_AUTH_PORT="$auth_port"
  export OBSERP_REST_PORT="$rest_port"
  export NEXT_PUBLIC_SUPABASE_URL="$api_origin"
  export NEXT_PUBLIC_SUPABASE_ANON_KEY="${NEXT_PUBLIC_SUPABASE_ANON_KEY:-local-anon-not-a-secret}"
fi
unset LD_LIBRARY_PATH || true

if [ "$slim" = 1 ] && [ -n "${ollama_bin:-}" ]; then
  # `ollama --version` is only a client call: against the free OLLAMA_HOST it prints the client version and starts no daemon.
  ollama_version=$(sed -n 's/^ollama=v//p' "$bundle/PROVENANCE")
  test -n "$ollama_version"
  "$ollama_bin" --version 2>&1 | grep -F "$ollama_version"
fi

( cd "$root/obserp" && go build -o "$data/obserp-cli" ./cmd/obserp-cli )
# Ollama's allowlisted child environment forwards HOME, not OLLAMA_MODELS.
# Change HOME only after compilation so Go keeps the caller's build cache.
export HOME="$data/home"
mkdir -m 700 "$HOME"
assert_no_weights() {
  for directory in "$HOME/.ollama/models/manifests" "$HOME/.ollama/models/blobs"; do
    if [ -d "$directory" ] && [ -n "$(find "$directory" -type f -print)" ]; then
      echo "ordinary startup/auth created model manifests or blobs" >&2
      exit 1
    fi
  done
}
pid=""
cleanup() {
  if [ -n "${pid:-}" ] && kill -0 "$pid" 2>/dev/null; then
    kill -TERM "$pid" 2>/dev/null || true
    waited=0
    while kill -0 "$pid" 2>/dev/null && [ "$waited" -lt 30 ]; do
      sleep 1
      waited=$((waited + 1))
    done
    if kill -0 "$pid" 2>/dev/null; then
      kill -KILL "$pid" 2>/dev/null || true
    fi
    wait "$pid" 2>/dev/null || true
  fi
  pid=""
  # Whatever serve left behind, found through the pid files in this run's own data folder.
  "$data/obserp-cli" stop >/dev/null 2>&1 || true
}
# A cancelled job signals the step: leave through EXIT so nothing stays running.
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'cleanup; rm -rf "$data"' EXIT
"$data/obserp-cli" serve > "$data/serve.log" 2>&1 &
pid=$!

ok=0
i=0
while [ "$i" -lt 150 ]; do
  i=$((i + 1))
  if ! kill -0 "$pid" 2>/dev/null; then
    echo "serve exited before the health check" >&2
    cat "$data/serve.log" >&2 || true
    exit 1
  fi
  assert_no_weights
  if body=$(curl -fsS --max-time 2 "$erp_origin/api/health" 2>/dev/null); then
    case "$body" in
      *'"ok":true'*) ok=1; break ;;
    esac
  fi
  sleep 2
done
if [ "$ok" != 1 ]; then
  echo "health check failed" >&2
  cat "$data/serve.log" >&2 || true
  exit 1
fi
test -s "$pgdata/PG_VERSION"
echo "health ok"
assert_no_weights
test ! -s "$pgdata/ollama.pid"
# serve manages only llama.cpp when it is configured (inference.go startModelRuntimes):
# it must never start the bundled Ollama, on any platform.
sleep 5
if [ -s "$pgdata/ollama.pid" ] || curl -fsS --max-time 2 "http://$ollama_host/api/tags" >/dev/null 2>&1; then
  echo "serve started Ollama" >&2
  cat "$data/serve.log" >&2 || true
  exit 1
fi
echo "serve started no Ollama"

if [ "$slim" = 1 ]; then
  spa_status=$(curl -sS -o "$data/spa.html" -w "%{http_code}" \
    -H "Sec-Fetch-Site: none" -H "Sec-Fetch-Mode: navigate" -H "Sec-Fetch-Dest: document" \
    "$erp_origin/dashboard")
  test "$spa_status" = 200
  grep -q 'obserp' "$data/spa.html"
  session_status=$(curl -sS -o /dev/null -w "%{http_code}" "$erp_origin/api/auth/session")
  test "$session_status" = 401
  clients_status=$(curl -sS -o /dev/null -w "%{http_code}" "$erp_origin/api/v2/commercial/clients")
  test "$clients_status" = 401
  echo "slim obserpd spa & fail-closed auth ok"
  assert_no_weights
  kill -TERM "$pid"
  wait "$pid" || true
  pid=""
  assert_no_weights
  if ! wait_ports_free "$erp_port" "$pg_port" "$ollama_port"; then
    echo "owned stack left a configured loopback port busy" >&2
    cat "$data/serve.log" >&2 || true
    exit 1
  fi
else
  anon=$(tr -d '\n\r' < "$pgdata/anon.key")
  email="smoke-$(date +%s)@example.com"
  dump_auth() {
    secret=""
    if [ -s "$pgdata/jwt.secret" ]; then
      secret=$(tr -d '\n\r' < "$pgdata/jwt.secret")
    fi
    if [ -s "$pgdata/auth.log" ]; then
      if [ -n "$secret" ]; then
        sed "s|$secret|[redacted]|g" "$pgdata/auth.log" >&2 || true
      else
        cat "$pgdata/auth.log" >&2 || true
      fi
    fi
  }
  signup=$(curl -fsS -X POST "$api_origin/auth/v1/signup" \
    -H "apikey: $anon" \
    -H "Authorization: Bearer $anon" \
    -H "Content-Type: application/json" \
    -d "{\"email\":\"$email\",\"password\":\"SmokeTest1a\"}" || true)
  case "$signup" in
    *'"access_token"'*) echo signup ok ;;
    *)
      echo "signup failed" >&2
      dump_auth
      exit 1
      ;;
  esac
  signin=$(curl -fsS -X POST "$api_origin/auth/v1/token?grant_type=password" \
    -H "apikey: $anon" \
    -H "Authorization: Bearer $anon" \
    -H "Content-Type: application/json" \
    -d "{\"email\":\"$email\",\"password\":\"SmokeTest1a\"}" || true)
  case "$signin" in
    *'"access_token"'*) echo signin ok ;;
    *)
      echo "signin failed" >&2
      dump_auth
      exit 1
      ;;
  esac
  unset signup signin anon
  assert_no_weights
  kill -TERM "$pid"
  wait "$pid" || true
  pid=""
  assert_no_weights
  if ! wait_ports_free "$erp_port" "$pg_port" "$api_port" "$auth_port" "$rest_port" "$ollama_port"; then
    echo "owned stack left a configured loopback port busy" >&2
    cat "$data/serve.log" >&2 || true
    exit 1
  fi
fi
echo "postgres stopped"
echo "ports free"
