# Linked-server session regression

Use a dedicated simulator, a disposable HTTPS server and a single synthetic workspace. Trust the fixture CA on the simulator and build the Release `SessionUITests` scheme with `OBSERP_MOBILE_SERVER_ORIGIN` set to the fixture URL. The installed app must reach that URL from its icon without launch arguments. Set `SESSION_FIXTURE_EMAIL`, `SESSION_FIXTURE_PASSWORD` and `SESSION_FIXTURE_WORKSPACE` in the UI test runner's `EnvironmentVariables` in a private copy of the generated xctestrun file next to the original.

Run one device at a time. Start the healthy case at Sign-In. Have the fixture log the method, path, upstream status and presence of its vault cookie for each request, e.g. `request GET /api/auth/session 200 session_cookie=true`. Exclude cookie values, credentials and response bodies.

```sh
tests=mobile/ios/SessionUITests
offset=$(wc -l < "$REQUEST_LOG")
xcodebuild test-without-building -xctestrun "$TEST_RUN" -destination "id=$SIMULATOR" \
  -parallel-testing-enabled NO -resultBundlePath "$RESULT_DIR/healthy.xcresult" \
  -only-testing:SessionUITests/SessionUITests/testSignedInWorkspaceSurvivesColdLaunch
python3 "$tests/check-requests.py" "$REQUEST_LOG" "$offset" healthy

offset=$(wc -l < "$REQUEST_LOG")
"$tests/run-revocation-test.sh" "$SIMULATOR" "$TEST_RUN" "$FIXTURE_REVOKER" "$RESULT_DIR/revoked.xcresult"
python3 "$tests/check-requests.py" "$REQUEST_LOG" "$offset" revoked
```

The revocation helper waits for the test to verify its workspace and terminate the app. Supply an executable fixture command that revokes exactly that server session and returns success after verifying the change. The helper then acknowledges the pending test request so XCTest can tap the icon again. Keep the request log exclusive to this run.
