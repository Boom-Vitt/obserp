# Assemble the slim windows-amd64 obserp kernel bundle (<=365 MiB):
#   obserpd.exe (embedded Vite SPA + NativeAuth + JobObject) + PostgreSQL 16.15 + thinned Ollama v0.40.18
# Explicitly excludes legacy node.exe, Next.js erp/, postgrest.exe, and auth.exe (-1,044 MB vs legacy).
$ErrorActionPreference = "Stop"
$PSNativeCommandUseErrorActionPreference = $true

$root = (Resolve-Path (Join-Path $PSScriptRoot "..\..")).Path
Set-Location $root

$dist = Join-Path $root "dist\slim-bundle"
if (Test-Path -LiteralPath $dist) { Remove-Item -LiteralPath $dist -Recurse -Force }
New-Item -ItemType Directory -Force -Path $dist | Out-Null

# CI passes SKIP_UI_BUILD=1 after placing the erp job's prebuilt uidist.
if ($env:SKIP_UI_BUILD -ne "1") {
  pnpm --dir ui install --frozen-lockfile
  pnpm --dir ui build
}

Push-Location (Join-Path $root "obserp")
try {
  $env:CGO_ENABLED = "0"
  go build -tags cas_sqlite -trimpath -buildvcs=false -ldflags "-s -w" -o (Join-Path $dist "obserpd.exe") ./cmd/obserpd
} finally {
  Pop-Location
}

$pgSource = Join-Path $root "dist\postgres-server"
if (-not (Test-Path -LiteralPath (Join-Path $pgSource "SERVER_PROVENANCE.json") -PathType Leaf)) {
  throw "source-owned PostgreSQL 16.15 missing"
}
$pgDest = Join-Path $dist "postgres"
Copy-Item -LiteralPath $pgSource -Destination $pgDest -Recurse
Copy-Item -LiteralPath (Join-Path $root "packaging\postgres\prelude-after-auth.sql") -Destination (Join-Path $pgDest "prelude-after-auth.sql")
$migrations = Join-Path $pgDest "migrations"
New-Item -ItemType Directory -Force -Path $migrations | Out-Null
Copy-Item -Path (Join-Path $root "db\migrations\*.sql") -Destination $migrations

$clients = Join-Path $root "dist\postgres-clients"
foreach ($name in @("psql.exe", "pg_dump.exe", "pg_restore.exe")) {
  Copy-Item -LiteralPath (Join-Path $clients "bin\$name") -Destination (Join-Path $pgDest "bin\$name")
}
# The notice audit binds the overlaid clients to their source-build hashes.
foreach ($name in @("CLIENT_PROVENANCE", "POSTGRESQL_CLIENT_LICENSE.txt", "ZLIB_LICENSE.txt")) {
  Copy-Item -LiteralPath (Join-Path $clients $name) -Destination (Join-Path $pgDest $name)
}

$ollamaVersion = "0.40.18"
$ollamaSha = "ca97292ac1e9acc77fcf473bb2741fa6acd12e3798f261b419680068b7cc4c16"
$ollamaUrl = "https://github.com/ollama/ollama/releases/download/v$ollamaVersion/ollama-windows-amd64.zip"
$license = Join-Path $root "packaging\ollama\OLLAMA_LICENSE.txt"
$tmp = Join-Path $env:TEMP ("bbn-slim-" + [guid]::NewGuid().ToString("n"))
New-Item -ItemType Directory -Force -Path $tmp | Out-Null
try {
  $ollamaZip = Join-Path $tmp "ollama.zip"
  curl.exe -fsSL --retry 5 --retry-all-errors --retry-delay 5 -o $ollamaZip $ollamaUrl
  $actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $ollamaZip).Hash.ToLower()
  if ($actual -ne $ollamaSha) { throw "ollama sha256 mismatch: $actual" }
  $ollamaSrc = Join-Path $tmp "ollama-src"
  New-Item -ItemType Directory -Force -Path $ollamaSrc | Out-Null
  & (Join-Path $env:SystemRoot "System32\tar.exe") -xf $ollamaZip -C $ollamaSrc
  python packaging/ollama/stage.py --target win32-x64 $ollamaSrc (Join-Path $dist "ollama") $license
} finally {
  Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
}

foreach ($forbidden in @("node.exe", "erp", "postgrest", "auth")) {
  if (Test-Path -LiteralPath (Join-Path $dist $forbidden)) { throw "forbidden legacy runtime present: $forbidden" }
}
$totalBytes = (Get-ChildItem -LiteralPath $dist -Recurse -File | Measure-Object -Property Length -Sum).Sum
if ($totalBytes -gt (365 * 1024 * 1024)) { throw "slim bundle exceeded 365 MiB: $totalBytes" }

@(
  "layout=slim"
  "platform=windows-amd64"
  "obserpd=embedded-spa+nativeauth"
  "omitted_runtimes=node,erp,postgrest,auth"
  "postgres=16.15"
  "postgres_provenance=postgres/SERVER_PROVENANCE.json"
  "openssl=3.5.9"
  "postgres_license=postgres/POSTGRESQL_LICENSE.txt and postgres/third-party-notices/index.json"
  "ollama=v$ollamaVersion"
  "ollama_url=$ollamaUrl"
  "ollama_sha256=$ollamaSha"
  "ollama_license=MIT (ollama/OLLAMA_LICENSE.txt)"
  "ollama_omitted=cuda_v12,cuda_v13,llama-quantize"
  "max_bundle_mib=365"
) | Set-Content -LiteralPath (Join-Path $dist "PROVENANCE") -Encoding ascii

node packaging/collect-notices.mjs slim $dist
Write-Host "wrote slim bundle ($totalBytes bytes): $dist"
