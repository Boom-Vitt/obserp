#!/bin/sh
# Assemble the slim linux-amd64 obserp kernel bundle (<=365 MiB):
#   obserpd (embedded Vite SPA + NativeAuth + Landlock) + PostgreSQL 16.15 + thinned Ollama v0.40.18
# Explicitly excludes legacy node, Next.js erp/server.js, postgrest, and supabase auth binaries.
set -eu
. "$(dirname "$0")/../lib/fetch-release.sh"
root=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
cd "$root"

dist=$root/dist/slim-bundle
rm -rf "$dist"
mkdir -p "$dist"

# CI passes SKIP_UI_BUILD=1 after placing the erp job's prebuilt uidist.
if [ "${SKIP_UI_BUILD:-0}" != "1" ]; then
  pnpm --dir ui install --frozen-lockfile
  pnpm --dir ui build
fi

(cd obserp && CGO_ENABLED=0 go build -tags cas_sqlite -trimpath -buildvcs=false -ldflags="-s -w" -o "$dist/obserpd" ./cmd/obserpd)
chmod 755 "$dist/obserpd"

# Reuse a cached CI server build when present; otherwise build it here.
pg_server=$root/dist/postgres-server
if [ -s "$pg_server/SERVER_PROVENANCE.json" ] && [ -x "$pg_server/bin/initdb" ]; then
  mkdir -p "$dist/postgres"
  cp -a "$pg_server/." "$dist/postgres/"
else
  sh packaging/postgres/assemble-server.sh "$dist/postgres"
fi
rm -rf "$dist/postgres/include" "$dist/postgres/share/doc" "$dist/postgres/share/man"
cp packaging/postgres/prelude-after-auth.sql "$dist/postgres/prelude-after-auth.sql"
mkdir -p "$dist/postgres/migrations"
cp db/migrations/*.sql "$dist/postgres/migrations/"
pg_clients=$root/dist/postgres-clients
pg_static_prefix=$root/dist/postgres-static-prefix
# A client cache built by another recipe fails the notice audit; rebuild it instead.
pg_client_recipe_sha=$(sha256sum packaging/postgres/assemble-clients.sh | cut -d ' ' -f 1)
if [ ! -s "$pg_clients/CLIENT_PROVENANCE" ] ||
   ! grep -Fq "postgres_clients_recipe_sha256=$pg_client_recipe_sha" "$pg_clients/CLIENT_PROVENANCE" ||
   [ ! -s "$pg_static_prefix/STATIC_PREFIX_MANIFEST.sha256" ]; then
  rm -rf "$pg_clients" "$pg_static_prefix"
  sh packaging/postgres/assemble-clients.sh "$pg_clients" "$pg_static_prefix"
fi
for name in psql pg_dump pg_restore; do
  cp -a "$pg_clients/bin/$name" "$dist/postgres/bin/$name"
done
for name in CLIENT_PROVENANCE POSTGRESQL_CLIENT_LICENSE.txt ZLIB_LICENSE.txt; do
  cp "$pg_clients/$name" "$dist/postgres/$name"
done

OLLAMA_VERSION=0.40.18
OLLAMA_SHA=b82649006cb5b54ed1237fa2d1a26a7f939a4fd03150033759acbff7ff315adf
OLLAMA_URL="https://github.com/ollama/ollama/releases/download/v${OLLAMA_VERSION}/ollama-linux-amd64.tar.zst"
OLLAMA_LICENSE_SHA=5934ed2ce0d15154bcdb9c85203210abac0da4314af34081e36df4599f90b226
echo "$OLLAMA_LICENSE_SHA  packaging/ollama/OLLAMA_LICENSE.txt" | sha256sum -c -

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fetch_release "$OLLAMA_URL" "$tmp/ollama.tar.zst"
echo "$OLLAMA_SHA  $tmp/ollama.tar.zst" | sha256sum -c -
mkdir -p "$tmp/ollama-src"
tar --zstd -xf "$tmp/ollama.tar.zst" -C "$tmp/ollama-src"
python3 packaging/ollama/stage.py --target linux-x64 "$tmp/ollama-src" "$dist/ollama" packaging/ollama/OLLAMA_LICENSE.txt

for forbidden in node erp postgrest auth; do
  if [ -e "$dist/$forbidden" ]; then
    echo "forbidden legacy runtime present: $dist/$forbidden" >&2
    exit 1
  fi
done
bundle_kb=$(du -sk "$dist" | awk '{print $1}')
if [ "$bundle_kb" -gt 373760 ]; then
  echo "slim bundle exceeded 365 MiB budget: ${bundle_kb} KB > 373760 KB" >&2
  du -sk "$dist"/* >&2 || true
  exit 1
fi

cat > "$dist/PROVENANCE" << EOF
layout=slim
platform=linux-amd64
obserpd=embedded-spa+nativeauth
omitted_runtimes=node,erp,postgrest,auth
postgres=16.15
postgres_provenance=postgres/SERVER_PROVENANCE.json
openssl=3.5.9
postgres_license=postgres/POSTGRESQL_LICENSE.txt and postgres/third-party-notices/index.json
ollama=v${OLLAMA_VERSION}
ollama_url=${OLLAMA_URL}
ollama_sha256=${OLLAMA_SHA}
ollama_license=MIT (ollama/OLLAMA_LICENSE.txt)
ollama_omitted=cuda_v12,cuda_v13,llama-quantize
max_bundle_mib=365
EOF

node packaging/collect-notices.mjs slim "$dist"
echo "wrote slim bundle ($bundle_kb KB): $dist"
