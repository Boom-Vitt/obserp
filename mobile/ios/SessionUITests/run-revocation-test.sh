#!/bin/bash
# The fixture command must revoke the test account's active server session and verify success.
set -eu
if [[ $# != 4 || ! -x "$3" ]]; then
  echo "Usage: $0 SIMULATOR_UDID FILE.xctestrun EXECUTABLE_FIXTURE_REVOKE_COMMAND RESULT.xcresult" >&2
  exit 2
fi
device=$1
runner=org.boombignose.bbnMobile.app.SessionUITests.xctrunner
runner_tmp() {
  local data
  data=$(xcrun simctl get_app_container "$device" "$runner" data 2>/dev/null) || return 1
  printf '%s/tmp' "$data"
}
old_request=
if tmp=$(runner_tmp) && [[ -f "$tmp/revoke-session" ]]; then
  old_request=$(cat "$tmp/revoke-session")
fi
xcodebuild test-without-building -xctestrun "$2" -destination "id=$device" \
  -resultBundlePath "$4" -parallel-testing-enabled NO -only-testing:SessionUITests/SessionUITests/testRevokedSessionReturnsToSignIn &
test_pid=$!
trap 'kill "$test_pid" 2>/dev/null || true' EXIT
while kill -0 "$test_pid" 2>/dev/null; do
  if tmp=$(runner_tmp) && [[ -s "$tmp/revoke-session" ]] && [[ "$(cat "$tmp/revoke-session")" != "$old_request" ]]; then
    "$3"
    mv "$tmp/revoke-session" "$tmp/session-revoked"
    break
  fi
  sleep 1
done
wait "$test_pid"
trap - EXIT
