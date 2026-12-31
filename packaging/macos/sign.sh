#!/bin/sh
# Code signing for the macOS app and disk image. Sourced by make-dmg.sh, which
# sets $root.
#
# MACOS_SIGN_IDENTITY unset or "-": ad-hoc signatures (forks, pull requests,
#   local builds). Nothing is sent to Apple and Gatekeeper warns on download.
# MACOS_SIGN_IDENTITY="Developer ID Application": hardened runtime and a secure
#   timestamp on every Mach-O, the app and the disk image.
#   MACOS_SIGN_KEYCHAIN  keychain that holds the identity (CI), optional.
#   APPLE_TEAM_ID        the signed app must carry this team, optional.
# Notarization and stapling then need one of:
#   MACOS_NOTARY_PROFILE  a `notarytool store-credentials` keychain profile
#   APPLE_API_KEY_PATH + APPLE_API_KEY_ID (+ APPLE_API_ISSUER_ID for team keys)
# With neither, the image is Developer ID signed but not notarized.
# REQUIRE_TRUSTED_SIGNING=1 rejects either fallback before signing the app.

macos_identity=${MACOS_SIGN_IDENTITY:--}
macos_notarized=

if [ "${REQUIRE_TRUSTED_SIGNING:-0}" = 1 ]; then
  if [ "$macos_identity" = - ]; then
    echo "Trusted signing requires MACOS_SIGN_IDENTITY; ad-hoc signing is not allowed." >&2
    exit 1
  fi
  if [ -z "${MACOS_NOTARY_PROFILE:-}" ] &&
    { [ -z "${APPLE_API_KEY_PATH:-}" ] || [ -z "${APPLE_API_KEY_ID:-}" ]; }; then
    echo "Trusted signing requires a notary profile or APPLE_API_KEY_PATH and APPLE_API_KEY_ID." >&2
    exit 1
  fi
fi

# sign_code FILE [codesign option...]; the options apply to Developer ID only.
sign_code() {
  sign_code_file=$1
  shift
  if [ "$macos_identity" = - ]; then
    codesign --force --sign - "$sign_code_file"
  else
    codesign --force --sign "$macos_identity" \
      ${MACOS_SIGN_KEYCHAIN:+--keychain "$MACOS_SIGN_KEYCHAIN"} \
      --timestamp "$@" "$sign_code_file"
  fi
}

# Inside-out: nested Mach-Os, then Contents/MacOS, then the application seal.
# Fail closed if any of them cannot be signed; never mutate the app afterward.
sign_app() {
  sign_app_dir=$1
  # Notarization rejects any unsigned Mach-O, so classify every file rather
  # than only the executable bit. Universal binaries repeat per architecture.
  find "$sign_app_dir/Contents/Resources/bundle" -type f -exec file {} + |
    awk '/\(for architecture /{next} /:[ \t]+Mach-O/{sub(/:[ \t]+Mach-O.*/, ""); print}' |
    while IFS= read -r sign_app_file; do
      case "$sign_app_file" in
        # V8 needs MAP_JIT pages under the hardened runtime.
        "$sign_app_dir/Contents/Resources/bundle/node")
          sign_code "$sign_app_file" --options runtime --entitlements "$root/packaging/macos/node.entitlements" ;;
        *) sign_code "$sign_app_file" --options runtime ;;
      esac
    done
  # Huddles and meetings capture audio and video in the window's webview. Only
  # the window executable and the app seal that re-signs it carry app.entitlements;
  # the CLIs beside it and every bundled helper stay without device access.
  for sign_app_file in "$sign_app_dir"/Contents/MacOS/*; do
    case "$sign_app_file" in
      "$sign_app_dir/Contents/MacOS/obserp")
        sign_code "$sign_app_file" --options runtime --entitlements "$root/packaging/macos/app.entitlements" ;;
      *) sign_code "$sign_app_file" --options runtime ;;
    esac
  done
  sign_code "$sign_app_dir" --options runtime --entitlements "$root/packaging/macos/app.entitlements"
  codesign --verify --deep --strict "$sign_app_dir"
  if [ "$macos_identity" != - ] && [ -n "${APPLE_TEAM_ID:-}" ]; then
    if ! codesign -dv "$sign_app_dir" 2>&1 | grep -qx "TeamIdentifier=$APPLE_TEAM_ID"; then
      echo "signed app does not carry the APPLE_TEAM_ID team" >&2
      exit 1
    fi
  fi
}

# spctl prints the signing identity; keep it out of public build logs.
gatekeeper_accepts() {
  gatekeeper_status=0
  gatekeeper_verdict=$(spctl -a -vvv "$@" 2>&1) || gatekeeper_status=$?
  printf '%s\n' "$gatekeeper_verdict" | grep -v '^origin=' || true
  if [ "$gatekeeper_status" -ne 0 ] ||
    ! printf '%s\n' "$gatekeeper_verdict" | grep -q 'source=Notarized Developer ID'; then
    echo "Gatekeeper did not accept this as Notarized Developer ID" >&2
    exit 1
  fi
}

# Sign the finished image, notarize it, staple the ticket and ask Gatekeeper.
seal_dmg() {
  seal_dmg_file=$1
  if [ "$macos_identity" = - ]; then
    return 0
  fi
  sign_code "$seal_dmg_file"
  if [ -n "${MACOS_NOTARY_PROFILE:-}" ]; then
    set -- --keychain-profile "$MACOS_NOTARY_PROFILE"
  elif [ -n "${APPLE_API_KEY_PATH:-}" ] && [ -n "${APPLE_API_KEY_ID:-}" ]; then
    set -- --key "$APPLE_API_KEY_PATH" --key-id "$APPLE_API_KEY_ID" \
      ${APPLE_API_ISSUER_ID:+--issuer "$APPLE_API_ISSUER_ID"}
  else
    echo "Developer ID signed, NOT notarized: no notary credentials. Gatekeeper still warns." >&2
    return 0
  fi
  # A rejected submission can still exit 0; the status line decides.
  seal_dmg_out=$(xcrun notarytool submit "$seal_dmg_file" "$@" --wait --timeout 45m 2>&1) || true
  printf '%s\n' "$seal_dmg_out"
  if ! printf '%s\n' "$seal_dmg_out" | grep -q 'status: Accepted'; then
    seal_dmg_id=$(printf '%s\n' "$seal_dmg_out" | awk '$1 == "id:" { print $2; exit }')
    if [ -n "$seal_dmg_id" ]; then
      xcrun notarytool log "$seal_dmg_id" "$@" >&2 || true
    fi
    echo "notarization was not accepted" >&2
    exit 1
  fi
  xcrun stapler staple "$seal_dmg_file"
  xcrun stapler validate "$seal_dmg_file"
  gatekeeper_accepts -t open --context context:primary-signature "$seal_dmg_file"
  macos_notarized=1
}
