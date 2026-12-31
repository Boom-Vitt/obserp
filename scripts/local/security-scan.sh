#!/bin/sh
# Runs the repository's local security gates on this machine, with no GitHub
# code scanning or secret scanning needed. Nothing here uploads source: the
# source scan and gitleaks read local files, and the audits send only public
# package names and versions to their advisory services.
#
# Usage: scripts/local/security-scan.sh [git-ref]   (default: HEAD)
# Set SKIP_AUDITS=1 to skip the pnpm, npm and govulncheck dependency audits.
# Details and limits: docs/compliance/LOCAL-SECURITY-GATES.md
set -u

ref=${1:-HEAD}
root=$(git rev-parse --show-toplevel) || exit 2
cd "$root" || exit 2
git rev-parse --verify --quiet "$ref^{commit}" >/dev/null || { echo "Unknown git ref: $ref" >&2; exit 2; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
failed=""

step() { # step <name> <command...>
  name=$1; shift
  printf '\n== %s\n' "$name"
  if "$@"; then printf -- '-- %s: ok\n' "$name"; else printf -- '-- %s: FAILED\n' "$name"; failed="$failed\n  - $name"; fi
}

# CI scans a clean checkout. Untracked folders (.scratch, test-results, build
# output) make source-scan.mjs abort, so scan an export of the ref instead.
mkdir "$work/tree" "$work/tmp"
git archive "$ref" | tar -x -C "$work/tree" || exit 2

for language in javascript-typescript go actions; do
  step "source scan: $language" sh -c 'cd "$1" && node .github/scripts/source-scan.mjs "$2"' _ "$work/tree" "$language"
done

# Same pinned, checksum-verified gitleaks and config as the Secret scan workflow.
step "install pinned gitleaks" env RUNNER_TEMP="$work/tmp" sh .github/scripts/install-gitleaks.sh
step "secret scan: history of $ref" "$work/tmp/gitleaks/gitleaks" detect --source . --log-opts="$ref" --config .gitleaks.toml --redact --no-banner

if [ "${SKIP_AUDITS:-0}" != 1 ]; then
  step "pnpm audit --prod" pnpm audit --prod
  [ -f obserp/go.mod ] && step "govulncheck (obserp)" sh -c 'cd obserp && go run golang.org/x/vuln/cmd/govulncheck@latest ./...'
fi

if [ -n "$failed" ]; then
  printf '\nSecurity scan found problems in:%b\n' "$failed"
  exit 1
fi
printf '\nSecurity scan: all steps passed for %s.\n' "$ref"
