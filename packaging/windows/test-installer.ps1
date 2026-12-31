$ErrorActionPreference = 'Stop'
if ($env:CI -ne 'true' -or -not $env:RUNNER_TEMP) { throw 'Run only on a disposable CI runner' }

Add-Type @'
using System;
using System.Runtime.InteropServices;
using System.Text;
public static class InstallerWindow {
  [DllImport("user32.dll")] public static extern IntPtr GetDlgItem(IntPtr window, int id);
  [DllImport("user32.dll")] public static extern bool IsWindowEnabled(IntPtr window);
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] public static extern int GetWindowText(IntPtr window, StringBuilder text, int length);
  [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr window, uint message, IntPtr w, IntPtr l);
}
'@

$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$setup = Join-Path $PSScriptRoot 'obserp-windows-x64-setup.exe'
$dest = Join-Path $env:LOCALAPPDATA 'BoomBigNose'
$private = Join-Path $env:RUNNER_TEMP 'obserp-installed-qa'
$data = Join-Path $private 'Fake User/pg'
New-Item -ItemType Directory -Force -Path $private, (Join-Path $root 'qa-logs') | Out-Null
$report = [ordered]@{
  signature = (Get-AuthenticodeSignature $setup).Status.ToString()
  visualRuntimePresent = Test-Path (Join-Path $env:WINDIR 'System32/vcruntime140.dll')
  renamedFolderPresent = Test-Path (Join-Path $env:LOCALAPPDATA 'obserp')
  occupiedPorts = @(Get-NetTCPConnection -LocalPort (43100..43105) -State Listen -ErrorAction SilentlyContinue | Select-Object -ExpandProperty LocalPort -Unique)
}
try {
  $protection = Get-MpComputerStatus
  $report.antivirusEnabled = $protection.AntivirusEnabled
  $report.realtimeProtectionEnabled = $protection.RealTimeProtectionEnabled
  $report.detectedThreatCount = @(Get-MpThreatDetection).Count
} catch { $report.securityStatus = 'unavailable' }
$cli = Join-Path $dest 'obserp-cli.exe'
$proc = $null

function Wait-Health($Process) {
  for ($i = 0; $i -lt 150; $i++) {
    $Process.Refresh()
    if ($Process.HasExited) { throw 'installed app exited before health' }
    try {
      $health = Invoke-RestMethod 'http://127.0.0.1:43100/api/health' -TimeoutSec 2
      if ($health.ok -eq $true -and $health.app -eq 'boombignose-erp') { return }
    } catch { }
    Start-Sleep -Seconds 2
  }
  throw 'installed app health timed out'
}

try {
  if ($report.occupiedPorts.Count) { throw 'private test ports are already occupied' }
  if (Test-Path $dest) { throw 'runner already has an installation; refusing to overwrite it' }
  $silent = Start-Process $setup -ArgumentList '/S' -Wait -PassThru
  $report.silentExit = $silent.ExitCode
  if ($silent.ExitCode -ne 0) { throw 'silent installer failed' }
  if (-not (Test-Path $cli)) { throw 'default install directory has no shipped CLI' }

  $programs = [Environment]::GetFolderPath('Programs')
  Set-Content (Join-Path $dest 'BoomBigNose.exe') 'synthetic old executable'
  Set-Content (Join-Path $dest 'preserved-fixture.txt') 'synthetic retained file'
  foreach ($name in @('BoomBigNose.lnk', 'oserp.lnk')) { Set-Content (Join-Path $programs $name) 'synthetic old shortcut' }
  $wizard = Start-Process $setup -PassThru
  foreach ($label in @('Install', 'Close')) {
    $clicked = $false
    for ($i = 0; $i -lt 300; $i++) {
      $wizard.Refresh()
      if ($wizard.HasExited) { throw 'installer wizard exited before completing its pages' }
      $button = [InstallerWindow]::GetDlgItem($wizard.MainWindowHandle, 1)
      $text = [Text.StringBuilder]::new(100)
      [void][InstallerWindow]::GetWindowText($button, $text, $text.Capacity)
      if ($text.ToString().Replace('&', '') -eq $label -and [InstallerWindow]::IsWindowEnabled($button)) {
        [void][InstallerWindow]::PostMessage($button, 0x00F5, [IntPtr]::Zero, [IntPtr]::Zero)
        $clicked = $true
        break
      }
      Start-Sleep -Milliseconds 500
    }
    if (-not $clicked) { throw 'expected installer wizard page unavailable' }
  }
  if (-not $wizard.WaitForExit(30000)) { throw 'installer wizard did not close' }
  $report.wizardExit = $wizard.ExitCode
  if ($wizard.ExitCode -ne 0) { throw 'wizard installer failed' }
  foreach ($path in @((Join-Path $dest 'BoomBigNose.exe'), (Join-Path $programs 'BoomBigNose.lnk'), (Join-Path $programs 'oserp.lnk'))) {
    if (Test-Path $path) { throw 'upgrade left an old executable or shortcut' }
  }
  if (-not (Test-Path (Join-Path $dest 'preserved-fixture.txt'))) { throw 'upgrade deleted unrelated files' }
  $shortcut = (New-Object -ComObject WScript.Shell).CreateShortcut((Join-Path $programs 'obserp.lnk'))
  if ($shortcut.TargetPath -ne (Join-Path $dest 'obserp.exe')) { throw 'Start menu shortcut targets the wrong executable' }
  $report.files = @(Get-ChildItem $dest -File -Recurse | ForEach-Object { [IO.Path]::GetRelativePath($dest, $_.FullName) })

  $env:OBSERP_DATA = $data
  $env:OBSERP_ERP_URL = 'http://127.0.0.1:43100'
  $env:OBSERP_API_PORT = '43101'
  $env:OBSERP_AUTH_PORT = '43102'
  $env:OBSERP_REST_PORT = '43103'
  $env:OBSERP_PG_PORT = '43104'
  $env:OLLAMA_HOST = '127.0.0.1:43105'
  $env:OLLAMA_MODELS = Join-Path $private 'models'
  $env:OBSERP_PUBLIC_ORIGIN = ''
  $env:OBSERP_BUNDLE = ''
  $stdout = Join-Path $private 'app.raw.log'
  $stderr = Join-Path $private 'app.raw.err'
  $proc = Start-Process $cli -ArgumentList 'serve' -RedirectStandardOutput $stdout -RedirectStandardError $stderr -PassThru
  Wait-Health $proc
  $report.cliHealth = $true
  & $cli stop *> $null
  if ($LASTEXITCODE -ne 0) { throw 'shipped CLI failed to stop its profile' }
  if (Get-NetTCPConnection -LocalPort 43104 -State Listen -ErrorAction SilentlyContinue) { throw 'shipped CLI left its database running' }
  # stop shuts down services; serve waits for an OS signal until its launcher is terminated.
  if (-not $proc.HasExited) { Stop-Process -Id $proc.Id -Force }
  if (-not $proc.WaitForExit(15000)) { throw 'shipped CLI launcher did not exit' }
  $proc = Start-Process (Join-Path $dest 'obserp.exe') -PassThru
  Wait-Health $proc
  $report.desktopHealth = $true
  [void]$proc.CloseMainWindow()
  if (-not $proc.WaitForExit(90000)) { throw 'desktop did not close' }
  if (Get-NetTCPConnection -LocalPort 43104 -State Listen -ErrorAction SilentlyContinue) { throw 'database remained up after desktop close' }
  $uninstall = Start-Process (Join-Path $dest 'uninstall.exe') -ArgumentList '/S' -Wait -PassThru
  $report.uninstallExit = $uninstall.ExitCode
  if ($uninstall.ExitCode -ne 0 -or (Test-Path (Join-Path $dest 'bundle'))) { throw 'uninstall failed' }
  if (-not (Test-Path (Join-Path $data 'PG_VERSION'))) { throw 'uninstall removed the private data' }
  Write-Host 'silent install, wizard upgrade, shipped CLI and desktop health, shutdown and data-preserving uninstall passed'
} finally {
  if ($proc -and -not $proc.HasExited) {
    & $cli stop *> $null
    if (-not $proc.WaitForExit(15000)) { Stop-Process -Id $proc.Id -Force }
  }
  if ($wizard -and -not $wizard.HasExited) { Stop-Process -Id $wizard.Id -Force }
  $report | ConvertTo-Json -Depth 3 | Set-Content (Join-Path $root 'qa-logs/installer.json')
  node --input-type=module -e '
    import {readFileSync,writeFileSync,existsSync} from "node:fs";
    import {join} from "node:path";
    import {publicLogTail} from "./scripts/qa/installed-app.mjs";
    const root=process.argv[1];
    const logs=["app.raw.log","app.raw.err","Fake User/pg/server.log"];
    writeFileSync("qa-logs/server.log",logs.map(p=>existsSync(join(root,p))?publicLogTail(readFileSync(join(root,p),"utf8")):"No service log available\n").join("\n"));
  ' $private
}
