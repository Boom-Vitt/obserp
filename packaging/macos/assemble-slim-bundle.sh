#!/bin/sh
# Assemble the slim darwin-arm64 obserp kernel bundle (~355 MB target, <=365 MiB):
#   obserpd (embedded Vite SPA + NativeAuth + OSJail) + PostgreSQL 16.15
# Explicitly excludes legacy node, Next.js erp/server.js, postgrest, and supabase auth binaries (-1,044 MB vs legacy),
# and Ollama: Apple silicon runs every AI path on direct MLX, so the bundled runtime would never start.
set -eu
root=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
cd "$root"

dist=$root/dist/slim-bundle
rm -rf "$dist"
mkdir -p "$dist"

pnpm --dir ui install --frozen-lockfile
pnpm --dir ui build

mkdir -p "$dist"
# cgo links CoreGraphics/ApplicationServices so darwinRemoteHost (/remote) is compiled in instead of stubRemoteHost.
# GOFLAGS="-tags=cas_sqlite" avoids tursogo's runtime-extracted unsigned .dylib rejected by macOS Hardened Runtime
# library validation, while preserving 100% format-compatible .xorb + SQLite/Turso index.db interop with obserp-cas.
(cd obserp && GOFLAGS="-tags=cas_sqlite" CGO_ENABLED=1 go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$dist/obserpd" ./cmd/obserpd)
chmod 755 "$dist/obserpd"

# Stage source-owned PostgreSQL 16.15 + static clients (no PostgREST).
sh packaging/postgres/assemble-server.sh "$dist/postgres"
cp packaging/postgres/prelude-after-auth.sql "$dist/postgres/prelude-after-auth.sql"
mkdir -p "$dist/postgres/migrations"
cp db/migrations/*.sql "$dist/postgres/migrations/"
pg_clients=$root/dist/postgres-clients
pg_static_prefix=$root/dist/postgres-static-prefix
# A client cache built by another recipe fails the notice audit; rebuild it instead.
pg_client_recipe_sha=$(shasum -a 256 packaging/postgres/assemble-clients.sh | cut -d ' ' -f 1)
if [ ! -s "$pg_clients/CLIENT_PROVENANCE" ] ||
   ! grep -Fq "postgres_clients_recipe_sha256=$pg_client_recipe_sha" "$pg_clients/CLIENT_PROVENANCE" ||
   [ ! -s "$pg_static_prefix/STATIC_PREFIX_MANIFEST.sha256" ]; then
  rm -rf "$pg_clients" "$pg_static_prefix"
  sh packaging/postgres/assemble-clients.sh "$pg_clients" "$pg_static_prefix"
fi
cp -a "$pg_clients/." "$dist/postgres/"

# Enforce zero legacy runtimes & <= 365 MiB (373,760 KB) slim budget.
for forbidden in node erp postgrest auth ollama; do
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
platform=darwin-arm64
obserpd=embedded-spa+nativeauth
omitted_runtimes=node,erp,postgrest,auth,ollama
postgres=16.15
postgres_provenance=postgres/SERVER_PROVENANCE.json
openssl=3.5.9
postgres_license=postgres/POSTGRESQL_LICENSE.txt and postgres/third-party-notices/index.json
max_bundle_mib=365
EOF

node packaging/collect-notices.mjs slim "$dist"
xattr -cr "$dist" || true
echo "wrote slim bundle ($bundle_kb KB): $dist"
