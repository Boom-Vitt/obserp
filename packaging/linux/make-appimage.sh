#!/bin/sh
# Wrap the Linux desktop binary in an AppImage.
# The image still needs the system WebKitGTK 4.1 libraries.
# When dist/bundle exists, it is copied next to the binary so the window
# finds bundle/obserpd. The Postgres data directory stays in the home directory.
set -eu
root=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
bin=$root/dist/obserp
test -s "$bin"
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
app=$stage/obserp.AppDir
mkdir -p "$app/usr/bin"
cp "$bin" "$app/usr/bin/obserp"
chmod 755 "$app/usr/bin/obserp"
test -s "$root/dist/obserp-cli"
cp "$root/dist/obserp-cli" "$app/usr/bin/obserp-cli"
chmod 755 "$app/usr/bin/obserp-cli"
# Deprecated alias for one release: same binary, detected by its argv[0] name.
cp "$root/dist/obserp-cli" "$app/usr/bin/boombignose"
chmod 755 "$app/usr/bin/boombignose"
if [ -d "$root/dist/bundle" ]; then
  cp -a "$root/dist/bundle" "$app/usr/bin/bundle"
fi
cat > "$app/AppRun" << 'EOF'
#!/bin/sh
HERE=$(dirname "$(readlink -f "$0")")
exec "$HERE/usr/bin/obserp"
EOF
chmod 755 "$app/AppRun"
cat > "$app/obserp.desktop" << 'EOF'
[Desktop Entry]
Name=obserp
Exec=obserp
Icon=obserp
Type=Application
Categories=Office;
EOF
cp "$root/packaging/linux/obserp.png" "$app/obserp.png"
tool=$stage/appimagetool
curl -fsSL --retry 5 --retry-all-errors --retry-delay 5 -o "$tool" -L https://github.com/AppImage/appimagetool/releases/download/continuous/appimagetool-x86_64.AppImage
chmod 755 "$tool"
ARCH=x86_64 APPIMAGE_EXTRACT_AND_RUN=1 "$tool" "$app" "$root/dist/obserp-linux-amd64.AppImage"
test -s "$root/dist/obserp-linux-amd64.AppImage"
echo "wrote $root/dist/obserp-linux-amd64.AppImage"
