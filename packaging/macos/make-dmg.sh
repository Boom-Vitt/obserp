#!/bin/sh
# Build a disk image of the obserp window and dist/bundle.
# Runtime assets live under Contents/Resources/bundle, outside the signed
# Contents/MacOS executable directory. Sign nested Mach-Os, then the main
# executable and outer application; verify the completed immutable payload.
# Signing is ad-hoc unless MACOS_SIGN_IDENTITY names a Developer ID identity;
# then the app gets the hardened runtime and the image is signed, notarized
# and stapled when notary credentials are present. See sign.sh.
#
# The DMG Finder window shows obserp.app beside an Applications symlink
# and a Thai+EN drag hint. Layout needs a read-write image
# (AppleScript + Finder), then conversion to UDZO.
#
# Run on a macOS arm64 runner after `go build` produces ./dist/obserp.
# The mounted check looks for files and verifies the signature. The smoke
# copies the application off the image and verifies that immutable copy before
# booting its bundled services. It does not pull a model.
set -eu
root=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
. "$root/packaging/macos/sign.sh"
bin=$root/dist/obserp
bundle=$root/dist/bundle
bg=$root/packaging/macos/dmg-background.tiff
test -s "$bin"
test -s "$root/dist/obserp-cli"
slim=0
if [ -s "$bundle/obserpd" ] && [ ! -e "$bundle/node" ]; then
  slim=1
  # Apple silicon serves AI on direct MLX only: a bundled Ollama would ship unused.
  for forbidden in node node.exe erp postgrest auth ollama; do
    if [ -e "$bundle/$forbidden" ]; then
      echo "slim bundle must not contain legacy runtime: $forbidden" >&2
      exit 1
    fi
  done
  test -s "$bundle/obserpd"
  test -s "$bundle/postgres/bin/postgres"
  bundle_kb=$(du -sk "$bundle" | awk '{print $1}')
  test "$bundle_kb" -le 373760
else
  test -s "$bundle/node"
  test -s "$bundle/erp/server.js"
  test -s "$bundle/erp/obserp/bin/obserp-image"
  test -s "$bundle/postgres/bin/postgres"
  test -d "$bundle/erp/.next/static"
  test -s "$bundle/auth/auth"
  test -s "$bundle/postgrest/postgrest"
  test -s "$bundle/ollama/ollama"
  test -s "$bundle/ollama/OLLAMA_LICENSE.txt"
fi
test -s "$bg"
# A self-hosted runner is a shared Mac that is not ours alone: leave volumes this
# job did not mount, and the owner's Finder, alone. Hosted Macs are disposable.
shared_mac=0
if [ "${RUNNER_ENVIRONMENT:-}" = self-hosted ]; then
  shared_mac=1
fi
stage=$(mktemp -d)
copy=
rw_dmg=
rw_mount=
final_mount=
# Detach only the mount points this script made, whichever way it ends.
cleanup() {
  for mounted in "$rw_mount" "$final_mount"; do
    if [ -n "$mounted" ]; then
      hdiutil detach "$mounted" >/dev/null 2>&1 || hdiutil detach -force "$mounted" >/dev/null 2>&1 || true
    fi
  done
  rm -rf "$stage"
  if [ -n "$copy" ]; then
    rm -rf "$copy"
  fi
  if [ -n "$rw_dmg" ]; then
    rm -f "$rw_dmg"
  fi
}
# A cancelled job signals the step: leave through EXIT so nothing stays mounted.
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
trap cleanup EXIT
icon=$root/packaging/macos/icon.icns
test -s "$icon"
app="$stage/obserp.app/Contents"
mkdir -p "$app/MacOS" "$app/Resources" "$stage/.background"
cp "$bin" "$app/MacOS/obserp"
chmod 755 "$app/MacOS/obserp"
cp "$root/dist/obserp-cli" "$app/MacOS/obserp-cli"
chmod 755 "$app/MacOS/obserp-cli"
# Deprecated alias for one release: the same binary, detected by its argv[0] name.
cp "$root/dist/obserp-cli" "$app/MacOS/boombignose-cli"
chmod 755 "$app/MacOS/boombignose-cli"
# macOS volumes are case-insensitive: a CLI named boombignose would overwrite obserp.
cmp -s "$bin" "$app/MacOS/obserp"
# All executable permissions and payload copies must precede final signing.
cp "$icon" "$app/Resources/icon.icns"
cp "$icon" "$stage/icon.icns"
cp "$icon" "$stage/.VolumeIcon.icns"
cp "$bg" "$stage/.background/background.tiff"
# Famous-app installer affordance: drag the .app onto Applications.
ln -s /Applications "$stage/Applications"
cat > "$app/Info.plist" << 'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>obserp</string>
  <key>CFBundleDisplayName</key><string>obserp</string>
  <key>CFBundleExecutable</key><string>obserp</string>
  <key>CFBundleIdentifier</key><string>ai.boombignose.harness</string>
  <key>CFBundleIconFile</key><string>icon</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>2.4.1</string>
  <key>CFBundleVersion</key><string>2.4.1</string>
  <key>LSMinimumSystemVersion</key><string>12.0</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSMicrophoneUsageDescription</key><string>obserp ใช้ไมโครโฟนสำหรับฮัดเดิลและการประชุมที่คุณเข้าร่วม · obserp uses the microphone for huddles and meetings you join</string>
  <key>NSCameraUsageDescription</key><string>obserp ใช้กล้องสำหรับการประชุมวิดีโอที่คุณเข้าร่วม · obserp uses the camera for video meetings you join</string>
</dict>
</plist>
PLIST
if command -v SetFile >/dev/null 2>&1; then
  SetFile -a C "$stage" || true
  SetFile -a V "$stage/icon.icns" || true
  SetFile -a V "$stage/.background" || true
fi
cp -a "$bundle" "$app/Resources/bundle"
if [ "$slim" = 1 ]; then
  chmod 755 \
    "$app/Resources/bundle/obserpd" \
    "$app/Resources/bundle/postgres/bin/initdb" \
    "$app/Resources/bundle/postgres/bin/pg_ctl" \
    "$app/Resources/bundle/postgres/bin/postgres" \
    "$app/Resources/bundle/postgres/bin/psql" \
    "$app/Resources/bundle/postgres/bin/pg_dump" \
    "$app/Resources/bundle/postgres/bin/pg_restore"
  for opt_bin in "$app/Resources/bundle/audio/"*; do
    if [ -f "$opt_bin" ]; then
      chmod 755 "$opt_bin"
    fi
  done
else
  chmod 755 \
    "$app/Resources/bundle/node" \
    "$app/Resources/bundle/erp/obserp/bin/obserp-image" \
    "$app/Resources/bundle/postgres/bin/initdb" \
    "$app/Resources/bundle/postgres/bin/pg_ctl" \
    "$app/Resources/bundle/postgres/bin/postgres" \
    "$app/Resources/bundle/auth/auth" \
    "$app/Resources/bundle/postgrest/postgrest" \
    "$app/Resources/bundle/ollama/ollama" \
    "$app/Resources/bundle/ollama/llama-server" \
    "$app/Resources/bundle/ollama/llama-quantize"
fi
# DMG mounts can drop +x; ensure llama helpers stay runnable for Local AI.
sign_app "$stage/obserp.app"

dmg=$root/dist/obserp-macos-arm64.dmg
mkdir -p "$root/dist"
rw_dmg=$root/dist/obserp-macos-arm64.rw.dmg
rm -f "$rw_dmg" "$dmg"
# Clear stale mounts so the volume name stays "obserp" for Finder layout. Never on
# a shared Mac: a volume called obserp there may be the owner's, and a second
# mount of the same name just becomes "obserp 1".
if [ "$shared_mac" = 0 ]; then
  for stale in /Volumes/obserp*; do
    if [ -d "$stale" ]; then
      hdiutil detach "$stale" >/dev/null 2>&1 || hdiutil detach -force "$stale" >/dev/null 2>&1 || true
    fi
  done
fi

# Read-write image so Finder can set icon positions + background; then UDZO.
dmg_size_mb=$(du -sm "$stage" | awk '{
  margin = int(($1 + 4) / 5)
  if (margin < 200) margin = 200
  print $1 + margin
}')
attempt=1
while [ "$attempt" -le 3 ]; do
  if hdiutil create \
    -volname "obserp" \
    -size "${dmg_size_mb}m" \
    -srcfolder "$stage" \
    -ov \
    -format UDRW \
    -fs HFS+ \
    "$rw_dmg"
  then
    break
  fi
  echo "hdiutil create (UDRW) failed on attempt $attempt" >&2
  df -h "$root/dist" "${TMPDIR:-/tmp}" >&2 || true
  hdiutil detach "/Volumes/obserp" >/dev/null 2>&1 || true
  if [ "$attempt" -eq 3 ]; then
    exit 1
  fi
  sleep $((attempt * 5))
  attempt=$((attempt + 1))
done

# Grow a little so Finder metadata writes do not fill the volume.
hdiutil resize -size "$((dmg_size_mb + 50))m" "$rw_dmg" 2>/dev/null || true

attempt=1
attach_status=1
attach=""
while [ "$attempt" -le 3 ]; do
  set +e
  attach=$(hdiutil attach -nobrowse -owners on "$rw_dmg" 2>&1)
  attach_status=$?
  set -e
  printf '%s\n' "$attach"
  if [ "$attach_status" -eq 0 ]; then
    break
  fi
  echo "hdiutil attach (RW) failed on attempt $attempt" >&2
  hdiutil detach "/Volumes/obserp" >/dev/null 2>&1 || true
  if [ "$attempt" -eq 3 ]; then
    exit 1
  fi
  sleep $((attempt * 5))
  attempt=$((attempt + 1))
done
rw_mount=$(printf '%s\n' "$attach" | sed -n 's/^.*\(\/Volumes\/.*\)$/\1/p' | head -1 | sed 's/[[:space:]]*$//')
if [ -z "$rw_mount" ] || [ ! -d "$rw_mount" ]; then
  echo "RW dmg did not mount" >&2
  exit 1
fi
echo "mounted RW $rw_mount"

# Volume icon attribute on the mounted root (custom icon bit).
if command -v SetFile >/dev/null 2>&1; then
  SetFile -a C "$rw_mount" || true
  SetFile -a V "$rw_mount/icon.icns" 2>/dev/null || true
  SetFile -a V "$rw_mount/.background" 2>/dev/null || true
fi

# Finder window: app left, Applications right, background drag hint.
# Soft-fail: a headless runner without Finder still yields a usable DMG
# (Applications symlink remains even if icon positions stay default).
# A shared Mac gets the default layout instead: Finder scripting opens windows on
# its screen and may wait for a permission nobody is there to grant.
vol_name=$(basename "$rw_mount")
if [ "$shared_mac" = 0 ] && command -v osascript >/dev/null 2>&1; then
  set +e
  VOL_NAME="$vol_name" osascript << 'APPLESCRIPT'
set volName to system attribute "VOL_NAME"
tell application "Finder"
  tell disk volName
    open
    set current view of container window to icon view
    set toolbar visible of container window to false
    set statusbar visible of container window to false
    set the bounds of container window to {120, 120, 760, 552}
    set viewOptions to the icon view options of container window
    set arrangement of viewOptions to not arranged
    set icon size of viewOptions to 128
    try
      set background picture of viewOptions to file ".background:background.tiff"
    end try
    try
      set position of item "obserp.app" of container window to {160, 220}
    end try
    try
      set position of item "Applications" of container window to {480, 220}
    end try
    update without registering applications
    delay 1
    close
  end tell
end tell
APPLESCRIPT
  as_status=$?
  set -e
  if [ "$as_status" -ne 0 ]; then
    echo "Finder DMG layout AppleScript failed (continuing; Applications symlink still present)" >&2
  fi
  # Flush .DS_Store before detach.
  sync || true
  sleep 1
fi

hdiutil detach "$rw_mount" >/dev/null 2>&1 || hdiutil detach -force "$rw_mount" >/dev/null 2>&1 || true
rw_mount=

attempt=1
while [ "$attempt" -le 3 ]; do
  if hdiutil convert "$rw_dmg" -format UDZO -imagekey zlib-level=9 -o "$dmg"; then
    break
  fi
  echo "hdiutil convert (UDZO) failed on attempt $attempt" >&2
  if [ "$attempt" -eq 3 ]; then
    exit 1
  fi
  sleep $((attempt * 5))
  attempt=$((attempt + 1))
done
rm -f "$rw_dmg"
seal_dmg "$dmg"

attempt=1
attach_status=1
attach=""
while [ "$attempt" -le 3 ]; do
  set +e
  attach=$(hdiutil attach -nobrowse -readonly "$dmg" 2>&1)
  attach_status=$?
  set -e
  printf '%s\n' "$attach"
  if [ "$attach_status" -eq 0 ]; then
    break
  fi
  echo "hdiutil attach failed on attempt $attempt" >&2
  hdiutil detach "/Volumes/obserp" >/dev/null 2>&1 || true
  if [ "$attempt" -eq 3 ]; then
    exit 1
  fi
  sleep $((attempt * 5))
  attempt=$((attempt + 1))
done
mount=$(printf '%s\n' "$attach" | sed -n 's/^.*\(\/Volumes\/.*\)$/\1/p' | head -1 | sed 's/[[:space:]]*$//')
if [ -z "$mount" ] || [ ! -d "$mount" ]; then
  echo "dmg did not mount" >&2
  exit 1
fi
echo "mounted $mount"
final_mount=$mount
inapp=obserp.app/Contents/Resources/bundle
if [ "$slim" = 1 ]; then
  ls -la "$mount" "$mount/$inapp/obserpd"
else
  ls -la "$mount" "$mount/$inapp/node" "$mount/$inapp/ollama/ollama"
fi
if [ ! -L "$mount/Applications" ]; then
  echo "mounted image missing Applications symlink" >&2
  exit 1
fi
apps_target=$(readlink "$mount/Applications" || true)
case "$apps_target" in
  /Applications|/Applications/) ;;
  *)
    echo "Applications symlink target is '$apps_target', expected /Applications" >&2
    exit 1
    ;;
esac
if [ ! -s "$mount/.background/background.tiff" ]; then
  echo "mounted image missing .background/background.tiff" >&2
  exit 1
fi
copy=$(mktemp -d)
if [ "$slim" = 1 ]; then
  for rel in \
    icon.icns \
    obserp.app/Contents/MacOS/obserp \
    obserp.app/Contents/MacOS/obserp-cli \
    obserp.app/Contents/Resources/icon.icns \
    obserp.app/Contents/Resources/bundle/obserpd \
    obserp.app/Contents/Resources/bundle/postgres/bin/postgres
  do
    if [ ! -s "$mount/$rel" ]; then
      echo "mounted slim image missing $rel" >&2
      find "$mount" -name obserpd | head >&2 || true
      exit 1
    fi
  done
  for forbidden in node node.exe erp postgrest auth ollama; do
    if [ -e "$mount/$inapp/$forbidden" ]; then
      echo "mounted slim image must not contain $forbidden" >&2
      exit 1
    fi
  done
else
  for rel in \
    icon.icns \
    obserp.app/Contents/MacOS/obserp \
    obserp.app/Contents/Resources/icon.icns \
    obserp.app/Contents/Resources/bundle/node \
    obserp.app/Contents/Resources/bundle/erp/server.js \
    obserp.app/Contents/Resources/bundle/postgres/bin/postgres \
    obserp.app/Contents/Resources/bundle/auth/auth \
    obserp.app/Contents/Resources/bundle/postgrest/postgrest \
    obserp.app/Contents/Resources/bundle/ollama/ollama \
    obserp.app/Contents/Resources/bundle/ollama/OLLAMA_LICENSE.txt
  do
    if [ ! -s "$mount/$rel" ]; then
      echo "mounted image missing $rel" >&2
      find "$mount" -name ollama -o -name 'OLLAMA_LICENSE.txt' -o -name node | head >&2 || true
      exit 1
    fi
  done
  if [ ! -d "$mount/$inapp/erp/.next/static" ]; then
    echo "mounted image missing $inapp/erp/.next/static" >&2
    exit 1
  fi
fi
if [ -d "$mount/$inapp/ollama/lib/ollama/cuda_v12" ] || [ -d "$mount/$inapp/ollama/lib/ollama/cuda_v13" ]; then
  echo "cuda runner was packed" >&2
  exit 1
fi
codesign --verify --deep --strict "$mount/obserp.app"
if [ -n "$macos_notarized" ]; then
  gatekeeper_accepts "$mount/obserp.app"
fi
cp -a "$mount/." "$copy/"
codesign --verify --deep --strict "$copy/obserp.app"
OBSERP_SMOKE_BUNDLE="$copy/$inapp" sh "$root/packaging/linux/smoke-bundle.sh"
# Runtime routes must not write caches into the sealed application resources.
codesign --verify --deep --strict "$copy/obserp.app"
echo "wrote $dmg"
