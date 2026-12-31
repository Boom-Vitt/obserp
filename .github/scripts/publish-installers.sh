#!/usr/bin/env bash
set -euo pipefail
scripts=$(cd "$(dirname "$0")" && pwd)
cd dist
test -s obserp-macos-arm64.dmg
test -s obserp-linux-amd64.tar.gz
test -s obserp-linux-amd64.AppImage
if [ "${REQUIRE_TRUSTED_SIGNING:-0}" = 1 ]; then
  test -s obserp-windows-x64-setup.exe
fi
# Ordinary test callers may still omit Windows; trusted releases require it.
assets=(obserp-macos-arm64.dmg obserp-linux-amd64.tar.gz obserp-linux-amd64.AppImage)
if [ -s obserp-windows-x64-setup.exe ]; then assets=(obserp-windows-x64-setup.exe "${assets[@]}"); fi
# One CycloneDX SBOM per installer, listed after the installers in SHA256SUMS.
sboms=()
for file in "${assets[@]}"; do sboms+=("$file.cdx.json"); done
node "$scripts/release-sbom.mjs" . "${assets[@]}"
shasum -a 256 "${assets[@]}" "${sboms[@]}" > SHA256SUMS
cat SHA256SUMS
cd ..
if [ "${REQUIRE_TRUSTED_SIGNING:-0}" = 1 ]; then
  node "$scripts/release-trust.mjs" create dist "$EXPECTED_TARGET_SHA" "$EXPECTED_TARGET_TREE"
fi
set -euo pipefail
tag="${RELEASE_TAG:-}"
if [ -z "$tag" ]; then
  echo "no release tag; leaving releases unchanged"
  exit 0
fi
case "$tag" in
  boombignose-v*) ;;
  *)
    echo "tag $tag is not a window installer release; leaving its assets unchanged"
    exit 0
    ;;
esac
if ! gh release view "$tag" >/dev/null 2>&1; then
  echo "release $tag does not exist yet"
  exit 1
fi
if [ "$(gh release view "$tag" --json isDraft --jq .isDraft)" != true ]; then
  echo "refusing to replace assets on a published release" >&2
  exit 1
fi
# Every release upload carries a detached signature from the trusted key.
bash "$scripts/release-signature.sh" sign dist/SHA256SUMS
files=()
for file in "${assets[@]}" "${sboms[@]}" SHA256SUMS.sig; do files+=("dist/$file"); done
if [ "${REQUIRE_TRUSTED_SIGNING:-0}" = 1 ]; then files+=(dist/INSTALLER-TRUST.json); fi
expected=$(( ${#files[@]} + 1 ))
actual_sha=$(gh api "repos/$GH_REPO/commits/$(node -p 'encodeURIComponent(process.env.RELEASE_TAG)')" --jq .sha)
if [ "$actual_sha" != "$EXPECTED_TARGET_SHA" ]; then
  echo "release tag changed after installer selection" >&2
  exit 1
fi
gh release upload "$tag" "${files[@]}" dist/SHA256SUMS --clobber
# Remove temporary draft-release staging archives now that final release assets are uploaded.
stage_assets=$(gh release view "$tag" --json assets --jq '.assets[] | select(.name | startswith("_stage-")) | .name')
while IFS="$(printf '\t')" read -r stage_asset _; do
  case "$stage_asset" in
    _stage-*) gh release delete-asset "$tag" "$stage_asset" --yes ;;
  esac
done <<EOF
$stage_assets
EOF
check=$(mktemp -d)
gh release download "$tag" --dir "$check" --clobber
( cd "$check" && shasum -a 256 -c SHA256SUMS )
bash "$scripts/release-signature.sh" verify "$check/SHA256SUMS"
draft=$(gh release view "$tag" --json isDraft --jq .isDraft)
if [ "$draft" != "true" ]; then
  echo "upload left the release published" >&2
  exit 1
fi
gh release view "$tag" --json assets --jq '.assets[] | [.name, .url] | @tsv' > "$check/assets.tsv"
seen=0
while IFS="$(printf '\t')" read -r name url; do
  case "$name" in
    SHA256SUMS|SHA256SUMS.sig|INSTALLER-TRUST.json|obserp-windows-x64-setup.exe|obserp-macos-arm64.dmg|obserp-linux-amd64.tar.gz|obserp-linux-amd64.AppImage) ;;
    obserp-windows-x64-setup.exe.cdx.json|obserp-macos-arm64.dmg.cdx.json|obserp-linux-amd64.tar.gz.cdx.json|obserp-linux-amd64.AppImage.cdx.json) ;;
    *) continue ;;
  esac
  code=$(curl -sS -o /dev/null -w '%{http_code}' -L --range 0-0 \
    -H "Authorization: Bearer ${GH_TOKEN}" \
    -H "Accept: application/octet-stream" \
    -H "User-Agent: obserp-release-check" \
    "$url")
  case "$code" in
    200|206) echo "$name asset URL $code" ;;
    *) echo "$name asset URL $code" >&2; exit 1 ;;
  esac
  seen=$((seen + 1))
done < "$check/assets.tsv"
if [ "$seen" -ne "$expected" ]; then
  echo "checked $seen asset URLs" >&2
  exit 1
fi
echo "uploaded $tag and checked SHA256SUMS, its signature and the SBOMs; leaving it a draft"
