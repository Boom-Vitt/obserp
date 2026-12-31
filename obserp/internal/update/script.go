package update

// slimBundle checks the native Go layout: the obserpd kernel and its bundled
// PostgreSQL, with no Node runtime or erp/server.js. Shared by the macOS and
// tar scripts so one cannot accept a layout the other refuses.
const slimBundle = `slim_bundle() {
  for file in "$1/obserpd" "$1/postgres/bin/postgres"; do
    test -f "$file" && test -s "$file" && test -x "$file" || return 1
  done
}
`

// Used both before quitting the window and after copying the signed payload.
// A bundle without obserpd is only valid as the retired Node layout, which
// bundle.Discover still starts; a broken slim bundle never falls back to it.
const macAppLayout = slimBundle + `plain_app_root() {
  test -d "$1" && test ! -L "$1" &&
    test -d "$1/Contents" && test ! -L "$1/Contents" || return 1
  for entry in "$1"/* "$1"/.[!.]* "$1"/..?*; do
    test "$entry" = "$1/Contents" && continue
    test ! -e "$entry" && test ! -L "$entry" || return 1
  done
}
valid_app() {
  plain_app_root "$1" || return 1
  contents="$1/Contents"
  bundle="$contents/Resources/bundle"
  test -f "$contents/MacOS/obserp" && test -x "$contents/MacOS/obserp" || return 1
  if [ -e "$bundle/obserpd" ]; then
    slim_bundle "$bundle"
  else
    test -f "$bundle/node" && test -x "$bundle/node" &&
      test -f "$bundle/erp/server.js" && test -s "$bundle/erp/server.js"
  fi
}
`

// RelaunchScript exchanges signed Contents after the GUI exits. The installed
// .app directory keeps its file ID, including across a rollback.
// Paths arrive as arguments; the business-data directory is never named here.
const RelaunchScript = `#!/bin/sh
set -eu
` + macAppLayout + `pid=$1
app_src=$2
target=$3
root=${target%/*}
stage=${app_src%/*}
case "$root" in
  ""|/|/System|/System/*|/usr|/usr/*|/bin|/bin/*|/sbin|/sbin/*|/private|/private/*|/Library|/etc|/etc/*|/var|/var/*|/opt) exit 2 ;;
esac
case "$target" in
  /*.[aA][pP][pP]) ;;
  *) exit 2 ;;
esac
test "${stage%/*}" = "$root" && test "$app_src" = "$stage/obserp.app" || exit 2
case "${stage##*/}" in
  .obserp-update-?*) ;;
  *) exit 2 ;;
esac
while kill -0 "$pid" 2>/dev/null; do
  sleep 1
done
if plain_app_root "$target" && plain_app_root "$app_src" &&
   "$target/Contents/MacOS/obserp-cli" --swap-update-contents; then
  if codesign --verify --deep --strict "$target" && valid_app "$target" && open "$target"; then
    rm -rf "$stage"
    exit 0
  fi
  # The original trusted CLI is now in the staged tree. A failed swap leaves
  # both complete trees in place. Keep the old tree if rollback itself fails.
  "$app_src/Contents/MacOS/obserp-cli" --swap-update-contents || exit 1
fi
# The previous process has already quit. Reopen the recovered app with its profile.
open "$target"
rm -rf "$stage"
exit 1
`

// AppImageScript swaps a running AppImage for the staged copy once the app has
// exited. Paths arrive as arguments. $2 sits next to $3 so the final mv is an
// atomic rename. On any failure the old AppImage stays and is started again.
const AppImageScript = `#!/bin/sh
set -u
pid=$1
new=$2
target=$3
case "$new" in
  "$target".new) ;;
  *) exit 2 ;;
esac
i=0
while kill -0 "$pid" 2>/dev/null; do
  i=$((i + 1))
  if [ "$i" -gt 90 ]; then
    rm -f "$new"
    exit 1
  fi
  sleep 1
done
if [ -x "$new" ] && mv -f "$new" "$target"; then
  exec "$target"
fi
rm -f "$new"
exec "$target"
`

// TarScript replaces obserp, boombignose and bundle inside the install
// folder with the extracted tarball. Old entries go to .boombignose-previous
// first; any failure puts them back and starts the old app. Other files in the
// folder, and the data directory, are never touched.
const TarScript = `#!/bin/sh
set -u
` + slimBundle + `valid_bundle() {
  if [ -e "$1/obserpd" ]; then
    slim_bundle "$1"
  else
    test -x "$1/node"
  fi
}
pid=$1
payload=$2
root=$3
case "$root" in
  ""|/|/System|/System/*|/usr|/usr/*|/bin|/bin/*|/sbin|/sbin/*|/private|/private/*|/Library|/etc|/etc/*|/var|/var/*|/opt) exit 2 ;;
esac
if ! test -x "$payload/obserp" || ! valid_bundle "$payload/bundle"; then
  exit 2
fi
i=0
while kill -0 "$pid" 2>/dev/null; do
  i=$((i + 1))
  if [ "$i" -gt 90 ]; then
    exit 1
  fi
  sleep 1
done
prev="$root/.boombignose-previous"
rm -rf "$prev"
mkdir -p "$prev" || exec "$root/obserp"
installed=""
restore() {
  for n in $installed; do
    rm -rf "$root/$n"
    if [ -e "$prev/$n" ] || [ -L "$prev/$n" ]; then
      mv "$prev/$n" "$root/$n"
    fi
  done
  exec "$root/obserp"
}
for n in obserp boombignose bundle; do
  if ! [ -e "$payload/$n" ] && ! [ -L "$payload/$n" ]; then
    continue
  fi
  installed="$installed $n"
  if [ -e "$root/$n" ] || [ -L "$root/$n" ]; then
    mv "$root/$n" "$prev/$n" || restore
  fi
  mv "$payload/$n" "$root/$n" || restore
done
if ! test -x "$root/obserp" || ! valid_bundle "$root/bundle"; then
  restore
fi
"$root/obserp" </dev/null >/dev/null 2>&1 &
rm -rf "$prev"
exit 0
`

// WindowsScript runs in powershell.exe -EncodedCommand, so a machine
// execution policy for script files cannot block it. Values come from the
// BBN_UPD_* environment variables and are only ever read, never evaluated.
// /D= must be the last, unquoted installer argument (NSIS rule). ShellExecute
// lets Windows raise UAC if the installer ever asks for administrator rights.
// The installer is a per-user NSIS install: data lives outside the install
// folder and is not touched. Whatever happens, the installed app is started.
const WindowsScript = `$ErrorActionPreference = 'Stop'
$procId = [int]$env:BBN_UPD_PID
$installer = $env:BBN_UPD_INSTALLER
$dir = $env:BBN_UPD_DIR
$log = $env:BBN_UPD_LOG
function Write-Log($m) { try { Add-Content -LiteralPath $log -Value ((Get-Date -Format s) + ' ' + $m) } catch {} }
if ($dir -match '["\r\n]') { Write-Log 'bad install folder'; exit 2 }
$deadline = (Get-Date).AddSeconds(90)
while (Get-Process -Id $procId -ErrorAction SilentlyContinue) {
  if ((Get-Date) -gt $deadline) { Write-Log 'app did not exit'; exit 1 }
  Start-Sleep -Milliseconds 500
}
Start-Sleep -Seconds 2
try {
  $code = -1
  for ($i = 0; $i -lt 3 -and $code -ne 0; $i++) {
    $psi = New-Object System.Diagnostics.ProcessStartInfo
    $psi.FileName = $installer
    $psi.Arguments = '/S /D=' + $dir
    $psi.UseShellExecute = $true
    $p = [System.Diagnostics.Process]::Start($psi)
    $p.WaitForExit()
    $code = $p.ExitCode
    Write-Log ('installer exit ' + $code)
    if ($code -ne 0) { Start-Sleep -Seconds 3 }
  }
} catch {
  Write-Log ('update failed: ' + $_)
}
try {
  Start-Process -FilePath (Join-Path $dir 'obserp.exe') -WorkingDirectory $dir
} catch {
  Write-Log ('relaunch failed: ' + $_)
}
`
