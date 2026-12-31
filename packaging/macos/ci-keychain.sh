#!/bin/sh
# CI only: import the Developer ID certificate and the notary API key from
# secrets into a temporary keychain, then export the settings sign.sh reads.
# No secrets (forks, pull requests): do nothing, so the build stays ad-hoc.
# Some but not all secrets: fail, rather than publish a half-signed image.
# REQUIRE_TRUSTED_SIGNING=1 also rejects the no-secrets fallback for releases.
set -eu
present=0
missing=
for name in MACOS_CERT_P12_BASE64 MACOS_CERT_PASSWORD APPLE_API_KEY_P8_BASE64 \
  APPLE_API_KEY_ID APPLE_API_ISSUER_ID APPLE_TEAM_ID; do
  eval "value=\${$name:-}"
  if [ -n "$value" ]; then
    present=$((present + 1))
  else
    missing="$missing $name"
  fi
done
if [ "$present" -eq 0 ] && [ "${REQUIRE_TRUSTED_SIGNING:-0}" != 1 ]; then
  echo "No signing secrets: the disk image stays ad-hoc signed."
  exit 0
fi
if [ -n "$missing" ]; then
  echo "Signing secrets are incomplete; missing:$missing" >&2
  exit 1
fi

keychain=$RUNNER_TEMP/signing.keychain-db
cert=$RUNNER_TEMP/developer-id.p12
key=$RUNNER_TEMP/notary-key.p8
keychain_password=$(openssl rand -hex 24)
umask 077
printf '%s' "$MACOS_CERT_P12_BASE64" | base64 --decode > "$cert"
printf '%s' "$APPLE_API_KEY_P8_BASE64" | base64 --decode > "$key"
security create-keychain -p "$keychain_password" "$keychain"
security set-keychain-settings -lut 21600 "$keychain"
security unlock-keychain -p "$keychain_password" "$keychain"
security import "$cert" -f pkcs12 -P "$MACOS_CERT_PASSWORD" -k "$keychain" -T /usr/bin/codesign
rm -f "$cert"
security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$keychain_password" "$keychain" > /dev/null
# codesign builds the certificate chain from the search list.
# shellcheck disable=SC2046
security list-keychains -d user -s "$keychain" $(security list-keychains -d user | tr -d '"')
# The listing names the certificate holder; keep it out of the public log.
if ! security find-identity -v -p codesigning "$keychain" | grep -q 'Developer ID Application'; then
  echo "MACOS_CERT_P12_BASE64 holds no Developer ID Application identity" >&2
  exit 1
fi
{
  echo "MACOS_SIGN_IDENTITY=Developer ID Application"
  echo "MACOS_SIGN_KEYCHAIN=$keychain"
  echo "APPLE_API_KEY_PATH=$key"
} >> "$GITHUB_ENV"
echo "Developer ID signing and notarization are configured."
