#!/usr/bin/env bash
# Sign or verify a detached OpenSSH signature (FILE.sig) for SHA256SUMS.
# The private key comes only from RELEASE_SIGNING_KEY; the trusted public key
# comes only from .github/release-allowed-signers. Both fail closed.
set -euo pipefail
usage() { echo "Usage: release-signature.sh sign|verify FILE" >&2; exit 2; }
[ "$#" -eq 2 ] || usage
mode=$1
file=$2
signers="${RELEASE_ALLOWED_SIGNERS:-$(cd "$(dirname "$0")/.." && pwd)/release-allowed-signers}"
identity=obserp-release
namespace=obserp-release
test -s "$file"
if ! grep -Eqv '^[[:space:]]*(#|$)' "$signers"; then
  echo "no trusted release signing key in $signers; refusing an unsigned release" >&2
  exit 1
fi
case "$mode" in
  sign)
    if [ -z "${RELEASE_SIGNING_KEY:-}" ]; then
      echo "RELEASE_SIGNING_KEY is not configured; refusing an unsigned release" >&2
      exit 1
    fi
    key_dir=$(mktemp -d)
    trap 'rm -rf "$key_dir"' EXIT
    (umask 077 && printf '%s\n' "$RELEASE_SIGNING_KEY" > "$key_dir/key")
    rm -f "$file.sig"
    ssh-keygen -q -Y sign -f "$key_dir/key" -n "$namespace" "$file" < /dev/null
    ;;
  verify) ;;
  *) usage ;;
esac
if ! ssh-keygen -Y verify -f "$signers" -I "$identity" -n "$namespace" -s "$file.sig" < "$file"; then
  echo "$file.sig does not verify against the trusted key in $signers" >&2
  exit 1
fi
