#!/bin/sh
# Run all Go tests under obserp/, sharding the heavyweight ./cmd/obserpd package across parallel
# test-binary processes on multi-core self-hosted runners while compiling its test binary once.
set -eu
shards=${GO_TEST_SHARDS:-4}
cd obserp
if [ "$shards" -le 1 ]; then
  exec go test ./...
fi

tmp=$(mktemp -d "${TMPDIR:-/tmp}/go-test-fast.XXXXXX")
other_pid=
pids=""
cleanup() {
  if [ -n "${other_pid:-}" ]; then
    kill "$other_pid" 2>/dev/null || true
    wait "$other_pid" 2>/dev/null || true
    other_pid=
  fi
  if [ -n "${pids:-}" ]; then
    for entry in $pids; do
      pid=${entry%:*}
      kill "$pid" 2>/dev/null || true
    done
    for entry in $pids; do
      pid=${entry%:*}
      wait "$pid" 2>/dev/null || true
    done
    pids=""
  fi
  rm -rf "$tmp"
}
trap 'cleanup; exit 130' INT
trap 'cleanup; exit 143' TERM
trap cleanup EXIT

# 1. Resolve packages first so `go list` errors abort immediately under POSIX sh (no pipefail).
all_pkgs=$(go list ./...)
other_pkgs=$(printf '%s\n' "$all_pkgs" | grep -v '/cmd/obserpd$' || true)
if [ -n "$other_pkgs" ]; then
  # shellcheck disable=SC2086
  go test $other_pkgs > "$tmp/other.log" 2>&1 &
  other_pid=$!
fi

# 2. Compile ./cmd/obserpd test binary once, then partition every Test*/Example*/Fuzz* across shards.
go test -c -o "$tmp/obserpd.test" ./cmd/obserpd
(cd cmd/obserpd && "$tmp/obserpd.test" -test.list '^(Test|Example|Fuzz)') > "$tmp/tests.raw"
grep -E '^(Test|Example|Fuzz)' "$tmp/tests.raw" > "$tmp/tests.txt"

# Isolate TestSiteTurnAllBranchAskOnEveryChannel (~90s) in shard 0; round-robin the rest.
awk -v shards="$shards" -v out="$tmp" '
  BEGIN { heavy = "TestSiteTurnAllBranchAskOnEveryChannel"; n = 0; h = 0 }
  $0 == heavy { print > (out "/shard-0.list"); h++; next }
  {
    idx = (shards > 1) ? (1 + (n % (shards - 1))) : 0
    print > (out "/shard-" idx ".list")
    n++
  }
  END {
    if (h == 0 && n == 0) exit 2
  }
' "$tmp/tests.txt"

# Fail closed if partitioning ever dropped or duplicated a test.
expected=$(wc -l < "$tmp/tests.txt" | tr -d ' ')
actual=$(cat "$tmp"/shard-*.list | wc -l | tr -d ' ')
[ "$expected" -eq "$actual" ] || { echo "go-test-fast: shard mismatch ($actual != $expected)" >&2; exit 1; }

i=0
while [ "$i" -lt "$shards" ]; do
  if [ -s "$tmp/shard-$i.list" ]; then
    pat="^($(paste -sd '|' "$tmp/shard-$i.list"))$"
    (cd cmd/obserpd && exec "$tmp/obserpd.test" -test.timeout 10m -test.run "$pat") > "$tmp/shard-$i.log" 2>&1 &
    pids="$pids $!:$i"
  fi
  i=$((i + 1))
done

status=0
if [ -n "$other_pid" ]; then
  if ! wait "$other_pid"; then
    status=1
  fi
  other_pid=
  cat "$tmp/other.log"
fi
for entry in $pids; do
  pid=${entry%:*}
  idx=${entry#*:}
  if ! wait "$pid"; then
    status=1
    echo "=== cmd/obserpd shard $idx FAILED ===" >&2
    cat "$tmp/shard-$idx.log" >&2
  else
    tail -n 1 "$tmp/shard-$idx.log"
  fi
done
pids=""
exit "$status"
