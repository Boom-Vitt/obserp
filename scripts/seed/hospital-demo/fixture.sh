#!/bin/sh
# Isolated fixture daemon for the hospital demo pack: builds obserpd and obserp-cli from this checkout,
# stages a bundle with this branch's migrations, starts it with a scratch HOME, a scratch profile and
# random ports, loads the pack and runs the eval. Nothing touches the installed app or ports 3100,
# 3200, 54329 or 54429.
#
#   sh scripts/seed/hospital-demo/fixture.sh [--pg-tree <postgres dir>] [--work <dir>] [--mlx] [--keep] [-- <eval.mjs args>]
#
# --pg-tree  a portable PostgreSQL 16 tree with bin/lib/share (default: the installed app's)
# --mlx      clone (APFS, no copy) the trusted MLX embedder and chat model from ~/.data-factory into a
#            scratch data-factory home, so asks embed and answer with MLX; without it the lexical leg and
#            the quoted fallback answer run (CI)
# --keep     leave the daemon running and print its origin and data dir
set -eu
repo=$(cd "$(dirname "$0")/../../.." && pwd)
pg_tree=/Applications/obserp.app/Contents/Resources/bundle/postgres
work= mlx= keep=
while [ $# -gt 0 ]; do
  case $1 in
    --pg-tree) pg_tree=$2; shift 2 ;;
    --work) work=$2; shift 2 ;;
    --mlx) mlx=1; shift ;;
    --keep) keep=1; shift ;;
    --) shift; break ;;
    *) echo "unknown option $1" >&2; exit 2 ;;
  esac
done
[ -x "$pg_tree/bin/postgres" ] || { echo "no PostgreSQL tree at $pg_tree" >&2; exit 2; }
work=${work:-$(mktemp -d "${TMPDIR:-/tmp}/hdg-fixture.XXXXXX")}
mkdir -p "$work/bundle/postgres/migrations" "$work/home"
chmod 700 "$work" "$work/home"

# uidist is git-ignored: build the web UI once so the fixture serves it, not the placeholder.
[ -s "$repo/obserp/internal/kernel/uidist/index.html" ] || { pnpm --dir "$repo/ui" install --frozen-lockfile && pnpm --dir "$repo/ui" build; }
echo "[fixture] building obserpd and obserp-cli into $work/bundle"
(cd "$repo/obserp" && go build -o "$work/bundle/obserpd" ./cmd/obserpd && go build -o "$work/bundle/obserp-cli" ./cmd/obserp-cli)
for d in bin lib share; do ln -sfn "$pg_tree/$d" "$work/bundle/postgres/$d"; done
# EnsureSlimDatabase reads migrations through os.OpenRoot, which refuses symlinks leaving the root: copy them.
cp "$repo"/db/migrations/*.sql "$work/bundle/postgres/migrations/"
cp "$repo/packaging/postgres/prelude-after-auth.sql" "$work/bundle/postgres/"

# Seven distinct free loopback ports, never the shared prod/dev ones.
set -- $(node -e '
  const net = require("node:net"), bad = new Set([3100, 3200, 54329, 54429, 54339, 3210]), out = new Set()
  const one = () => new Promise((ok) => { const s = net.createServer().listen(0, "127.0.0.1", () => { const p = s.address().port; s.close(() => ok(p)) }) })
  ;(async () => { while (out.size < 6) { const p = await one(); if (!bad.has(p)) out.add(p) } console.log([...out].join(" ")) })()') "$@"
erp=$1 pg=$2 api=$3 auth=$4 rest=$5 lauth=$6; shift 6

df= fhome=$work/home
if [ -n "$mlx" ]; then
  # MLX trust checks refuse world-writable ancestors (/tmp), so the MLX
  # fixture uses an explicit store under its private scratch HOME in ~/Library/Caches.
  fhome=$HOME/Library/Caches/obserp-hdg-fixture/$(basename "$work")
  df=$fhome/.data-factory
  mkdir -p "$df/mlx-models" && chmod 700 "$HOME/Library/Caches/obserp-hdg-fixture" "$fhome" "$df" "$df/mlx-models"
  for m in mlx-community--Qwen3-Embedding-4B-4bit-DWQ mlx-community--Qwen3.8-27B-4bit mlx-community--Qwen3-Reranker-0.6B-4bit \
    iapp--OpenThai2.2-Qwen4-35b-a3b-MLX-4bit nectec--Pathumma-stt-th-fastconformer-rnnt-large; do
    [ -d "$HOME/.data-factory/mlx-models/$m" ] || continue # each role is optional; a missing one stays unavailable
    [ -d "$df/mlx-models/$m" ] || cp -cR "$HOME/.data-factory/mlx-models/$m" "$df/mlx-models/$m"
  done
  # The OCR pull ships .py files and an auto_map, which trust-model refuses; use its weights-only clean copy.
  ocr=$HOME/.data-factory/mlx-clean/OpenThai2.2-OCR-Markdown-20261127
  [ ! -d "$ocr" ] || [ -d "$df/mlx-models/iapp--OpenThai2.2-OCR-Markdown-20261127" ] || cp -cR "$ocr" "$df/mlx-models/iapp--OpenThai2.2-OCR-Markdown-20261127"
  asr=$HOME/.data-factory/mlx-clean/OpenThai2.1-ASR-Edge-20261205-MLX # weights-only: the pull ships edge_mlx.py
  [ ! -d "$asr" ] || [ -d "$df/mlx-models/iapp--OpenThai2.1-ASR-Edge-20261205-MLX" ] || cp -cR "$asr" "$df/mlx-models/iapp--OpenThai2.1-ASR-Edge-20261205-MLX"
  # OpenThai2.2 (qwen4_exp) needs the newer mlx_lm runtime when the host has it.
  venv=$HOME/.data-factory/mlx-venv-qwen4; [ -d "$venv" ] || venv=$HOME/.data-factory/mlx-venv
  [ -d "$df/mlx-venv" ] || cp -cR "$venv" "$df/mlx-venv"
  DATA_FACTORY_HOME=$df "$work/bundle/obserp-cli" data-factory trust-runtime "$df/mlx-venv/bin/python"
  for m in "$df"/mlx-models/*; do DATA_FACTORY_HOME=$df "$work/bundle/obserp-cli" data-factory trust-model "$m"; done
fi

echo "[fixture] starting on 127.0.0.1:$erp (PostgreSQL $pg)"
env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME="$fhome" TMPDIR="${TMPDIR:-/tmp}" DATA_FACTORY_HOME="$df" \
  OBSERP_BUNDLE="$work/bundle" OBSERP_DATA="$work/pg" OBSERP_ERP_PORT="$erp" \
  OBSERP_PG_PORT="$pg" OBSERP_API_PORT="$api" OBSERP_AUTH_PORT="$auth" OBSERP_REST_PORT="$rest" \
  OBSERP_LOCAL_AUTH_PORT="$lauth" OBSERP_TAILSCALE_CLI=none OBSERP_LOCAL_MODELS=1 OLLAMA_NO_CLOUD=1 \
  "$work/bundle/obserp-cli" serve > "$work/serve.log" 2>&1 &
serve=$!
stop() { kill "$serve" 2>/dev/null || true; wait "$serve" 2>/dev/null || true; [ -z "$df" ] || rm -rf "$fhome"; }
[ -n "$keep" ] || trap stop EXIT INT TERM
origin=
for _ in $(seq 1 240); do
  origin=$(sed -n 's/^ready \(http[^ ]*\).*/\1/p' "$work/serve.log" | head -1)
  [ -n "$origin" ] && break
  kill -0 "$serve" 2>/dev/null || { cat "$work/serve.log" >&2; exit 1; }
  sleep 1
done
[ -n "$origin" ] || { echo "daemon did not report ready" >&2; cat "$work/serve.log" >&2; exit 1; }
origin=$(printf '%s' "$origin" | sed 's#//localhost:#//127.0.0.1:#')
echo "[fixture] ready at $origin, profile $work/pg"

node "$repo/scripts/seed/hospital-demo/load.mjs" --origin "$origin" --pg-port "$pg" --data "$work/pg" --signup --psql "$pg_tree/bin/psql" ${mlx:+--expect-vectors} > "$work/load.log"
cat "$work/load.log"
# The machine administrator's step on the demo: bind this Data Factory to the hospital workspace, so its owner
# and admins see the AI knowledge library (/data-factory); unbound, every Data Factory API answers 403.
org_id=$(tail -1 "$work/load.log" | node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>console.log(JSON.parse(s).org_id))')
HOME="$fhome" DATA_FACTORY_HOME="$df" "$work/bundle/obserp-cli" data-factory bind-workspace "$org_id"
# A second run must change nothing (idempotence).
node "$repo/scripts/seed/hospital-demo/load.mjs" --origin "$origin" --pg-port "$pg" --data "$work/pg" --signup --psql "$pg_tree/bin/psql" \
  | tail -1 | node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>{const r=JSON.parse(s);if(r.created||r.updated||r.published||r.archived){console.error("re-run changed articles",r);process.exit(1)}console.log("[fixture] re-run unchanged:",r.unchanged)})'
node "$repo/scripts/seed/hospital-demo/eval.mjs" --origin "$origin" --data "$work/pg" --serve-pid "$serve" --serve-log "$work/serve.log" --out "$work/eval" "$@"
if [ -n "$keep" ]; then echo "[fixture] kept running: origin $origin data $work/pg pid $serve"; fi
