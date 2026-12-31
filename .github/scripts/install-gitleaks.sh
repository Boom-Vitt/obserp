#!/bin/sh
set -eu
case "$(uname -s):$(uname -m)" in
  Darwin:arm64) target=darwin_arm64; checksum=d942f3ad147250c9edbaab3fed9e482f98d3b59ba10ae97b8d75647e3ade492c ;;
  Linux:x86_64) target=linux_x64; checksum=a65b5253807a68ac0cafa4414031fd740aeb55f54fb7e55f386acb52e6a840eb ;;
  *) echo 'Unsupported secret-scanner host' >&2; exit 1 ;;
esac
mkdir -p "$RUNNER_TEMP/gitleaks"
curl -fsSL -o "$RUNNER_TEMP/gitleaks/archive.tar.gz" "https://github.com/gitleaks/gitleaks/releases/download/v8.28.0/gitleaks_8.28.0_${target}.tar.gz"
printf '%s  %s\n' "$checksum" "$RUNNER_TEMP/gitleaks/archive.tar.gz" | shasum -a 256 -c
tar -xzf "$RUNNER_TEMP/gitleaks/archive.tar.gz" -C "$RUNNER_TEMP/gitleaks" gitleaks
