# Boot the slim Windows bundle (obserpd + PostgreSQL + Ollama) and require GET http://127.0.0.1:3100/api/health.
# This uses the harness serve command, not a click of the installer.
$ErrorActionPreference = "Stop"
$PSNativeCommandUseErrorActionPreference = $true

$root = (Resolve-Path (Join-Path $PSScriptRoot "..\..")).Path
Set-Location $root

$bundle = $env:OBSERP_SMOKE_BUNDLE
if (-not $bundle) { $bundle = Join-Path $root "dist\bundle" }
foreach ($rel in @(
  "obserpd.exe",
  "postgres\bin\postgres.exe",
  "postgres\prelude-after-auth.sql",
  "ollama\ollama.exe",
  "ollama\OLLAMA_LICENSE.txt"
)) {
  $path = Join-Path $bundle $rel
  if (-not (Test-Path -LiteralPath $path)) {
    throw "missing $path"
  }
}
foreach ($forbidden in @("node.exe", "erp", "postgrest", "auth")) {
  if (Test-Path -LiteralPath (Join-Path $bundle $forbidden)) {
    throw "slim smoke refused legacy runtime: $forbidden"
  }
}
foreach ($cuda in @("cuda_v12", "cuda_v13")) {
  if (Test-Path -LiteralPath (Join-Path $bundle "ollama\lib\ollama\$cuda")) {
    throw "cuda runner was packed"
  }
}
foreach ($tool in @("psql", "pg_dump", "pg_restore")) {
  $client = Join-Path $bundle "postgres\bin\$tool.exe"
  if (-not (Test-Path -LiteralPath $client -PathType Leaf)) { throw "shipped client missing: $client" }
  $version = & $client --version
  if ($LASTEXITCODE -ne 0 -or $version -notmatch '\(PostgreSQL\) 16\.15(?:\s|$)') {
    throw "matching shipped PostgreSQL client failed: $tool"
  }
}

function Assert-PortFree([int]$Port) {
  $listener = [System.Net.Sockets.TcpListener]::new([System.Net.IPAddress]::Loopback, $Port)
  try {
    $listener.Start()
  } catch {
    throw "127.0.0.1:${Port} is already in use"
  } finally {
    $listener.Stop()
  }
}

function Test-PortClosed([int]$Port) {
  $client = [System.Net.Sockets.TcpClient]::new()
  try {
    $iar = $client.BeginConnect("127.0.0.1", $Port, $null, $null)
    $ok = $iar.AsyncWaitHandle.WaitOne(200)
    if (-not $ok) { return $true }
    $client.EndConnect($iar)
    return $false
  } catch {
    return $true
  } finally {
    $client.Close()
  }
}

Assert-PortFree 3100
$pgPort = 54329
Assert-PortFree $pgPort

$data = Join-Path "C:\" ("bbn-smoke-" + [guid]::NewGuid().ToString("n"))
if ($data -match " ") { throw "data path contains a space: $data" }
$pgdata = Join-Path $data "pg"
New-Item -ItemType Directory -Force -Path $data | Out-Null

foreach ($name in @(
  "OPENROUTER_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY",
  "RESEND_API_KEY", "OPENROUTER_MODEL", "LD_LIBRARY_PATH"
)) {
  Remove-Item "Env:$name" -ErrorAction SilentlyContinue
}
$env:OBSERP_BUNDLE = $bundle
$env:OBSERP_DATA = $pgdata
$env:OBSERP_PG_PORT = "$pgPort"
$env:OBSERP_ERP_URL = "http://127.0.0.1:3100"
$env:OBSERP_ALLOW_SIGNUP = "1"
Remove-Item Env:OBSERP_PUBLIC_ORIGIN -ErrorAction SilentlyContinue

$exe = Join-Path $data "obserp-cli.exe"
Push-Location (Join-Path $root "obserp")
try {
  go build -o $exe ./cmd/obserp-cli
} finally {
  Pop-Location
}

$stdout = Join-Path $data "serve.log"
$stderr = Join-Path $data "serve.err"
$proc = Start-Process -FilePath $exe -ArgumentList "serve" -WorkingDirectory $data `
  -RedirectStandardOutput $stdout -RedirectStandardError $stderr -PassThru -WindowStyle Hidden

function Show-Logs {
  foreach ($log in @($stdout, $stderr)) {
    if (Test-Path -LiteralPath $log) {
      Write-Host "----- $log -----"
      Get-Content -LiteralPath $log -ErrorAction SilentlyContinue
    }
  }
}

try {
  $ok = $false
  for ($i = 0; $i -lt 150; $i++) {
    if ($proc.HasExited) {
      Show-Logs
      throw "serve exited before the health check"
    }
    try {
      $resp = Invoke-WebRequest -Uri "http://127.0.0.1:3100/api/health" -UseBasicParsing -TimeoutSec 2
      if ($resp.Content -match '"ok"\s*:\s*true') {
        $ok = $true
        break
      }
    } catch {
    }
    Start-Sleep -Seconds 2
  }
  if (-not $ok) {
    Show-Logs
    throw "health check failed"
  }
  if (-not (Test-Path -LiteralPath (Join-Path $pgdata "PG_VERSION"))) {
    Show-Logs
    throw "PG_VERSION missing"
  }
  Write-Host "health ok"
  $serveText = ""
  foreach ($log in @($stdout, $stderr)) {
    if (Test-Path -LiteralPath $log) { $serveText += Get-Content -LiteralPath $log -Raw -ErrorAction SilentlyContinue }
  }
  if ($serveText -match "pull qwen2.5") { throw "serve pulled a model" }
  $spa = Invoke-WebRequest -Uri "http://127.0.0.1:3100/dashboard" -Headers @{
    "Sec-Fetch-Site" = "none"
    "Sec-Fetch-Mode" = "navigate"
    "Sec-Fetch-Dest" = "document"
  } -UseBasicParsing -TimeoutSec 10
  if ($spa.StatusCode -ne 200 -or $spa.Content -notmatch "obserp") {
    Show-Logs
    throw "spa /dashboard check failed"
  }
  foreach ($protected in @("/api/auth/session", "/api/v2/commercial/clients")) {
    $status = 0
    try {
      $r = Invoke-WebRequest -Uri "http://127.0.0.1:3100$protected" -UseBasicParsing -TimeoutSec 10
      $status = $r.StatusCode
    } catch {
      if ($_.Exception.Response) { $status = [int]$_.Exception.Response.StatusCode }
    }
    if ($status -ne 401) {
      Show-Logs
      throw "expected 401 for $protected, got $status"
    }
  }
  Write-Host "slim obserpd spa & fail-closed auth ok"

  $PSNativeCommandUseErrorActionPreference = $false
  & $exe stop
  $stopCode = $LASTEXITCODE
  $PSNativeCommandUseErrorActionPreference = $true
  if ($stopCode -ne 0) {
    Write-Host "obserp-cli stop exit $stopCode"
  }
  $closed = $false
  for ($i = 0; $i -lt 30; $i++) {
    if (Test-PortClosed $pgPort) {
      $closed = $true
      break
    }
    Start-Sleep -Seconds 1
  }
  if (-not $closed) {
    Show-Logs
    throw "postgres stayed up on 127.0.0.1:$pgPort"
  }
  Write-Host "postgres stopped"
} finally {
  if ($proc -and -not $proc.HasExited) {
    Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue
    $proc.WaitForExit(15000) | Out-Null
  }
  Remove-Item -LiteralPath $data -Recurse -Force -ErrorAction SilentlyContinue
}
