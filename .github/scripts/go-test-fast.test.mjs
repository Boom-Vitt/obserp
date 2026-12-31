import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync, mkdirSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const script = fileURLToPath(new URL('./go-test-fast.sh', import.meta.url));

test('go-test-fast shards cmd/obserpd across workers with zero dropped tests and runs all other packages', (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'go-test-fast-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  mkdirSync(join(dir, 'obserp/cmd/obserpd'), { recursive: true });
  const log = join(dir, 'calls.log');

  // Fake `go` handles `list ./...`, `test -c -o <bin> ./cmd/obserpd`, and `test <other pkgs>`.
  writeFileSync(join(dir, 'go'), `#!/bin/sh
set -eu
echo "go $*" >> "$LOG"
if [ "$1" = "list" ]; then
  if [ "\${FAIL_LIST:-}" = "1" ]; then
    echo "go list failed" >&2
    exit 11
  fi
  printf '%s\n' \
    github.com/Boom-Vitt/obserp/cmd/obserpd \
    github.com/Boom-Vitt/obserp/internal/kernel \
    github.com/Boom-Vitt/obserp/internal/money
  exit 0
fi
if [ "$1" = "test" ] && [ "$2" = "-c" ]; then
  if [ "\${FAIL_COMPILE:-}" = "1" ]; then
    # Give the concurrent other-packages job time to start before failing.
    sleep 0.2
    echo "compile failed" >&2
    exit 12
  fi
  out="$4"
  cat > "$out" <<'BIN'
#!/bin/sh
if [ "$1" = "-test.list" ]; then
  echo "list $2" >> "$LOG"
  printf '%s\n' \
    TestSiteTurnAllBranchAskOnEveryChannel \
    TestAlpha TestBeta TestGamma TestDelta TestEpsilon TestZeta \
    ExampleDemo FuzzParse BenchmarkIgnored
  exit 0
fi
echo "shard $*" >> "$LOG"
if [ -n "\${FAIL_TEST:-}" ] && printf '%s' "$*" | grep -q "$FAIL_TEST"; then
  echo "--- FAIL: $FAIL_TEST"
  exit 1
fi
echo "PASS"
BIN
  chmod +x "$out"
  exit 0
fi
if [ -n "\${OTHER_PID_FILE:-}" ]; then
  echo "$$" > "$OTHER_PID_FILE"
  exec sleep 30
fi
if [ "\${FAIL_OTHER:-}" = "1" ]; then
  exit 9
fi
`, { mode: 0o755 });

  const run = (extraEnv = {}) => {
    writeFileSync(log, '');
    return spawnSync('sh', [script], {
      cwd: dir,
      encoding: 'utf8',
      env: { ...process.env, PATH: `${dir}:${process.env.PATH}`, LOG: log, GO_TEST_SHARDS: '4', ...extraEnv },
    });
  };

  // Happy path: all Test*, Example*, Fuzz* covered exactly once across 4 shards with -test.timeout 10m, plus other packages tested.
  const ok = run();
  assert.equal(ok.status, 0, ok.stdout + ok.stderr);
  const lines = readFileSync(log, 'utf8').trim().split('\n');
  assert.ok(lines.some(l => l === 'go test github.com/Boom-Vitt/obserp/internal/kernel github.com/Boom-Vitt/obserp/internal/money'), lines.join('\n'));
  assert.ok(lines.includes('list ^(Test|Example|Fuzz)'), lines.join('\n'));
  const shardRuns = lines.filter(l => l.startsWith('shard '));
  assert.equal(shardRuns.length, 4, shardRuns.join('\n'));
  const seen = [];
  for (const line of shardRuns) {
    const match = /^shard -test\.timeout 10m -test\.run \^(\([^)]+\))\$$/.exec(line);
    assert.ok(match, line);
    seen.push(...match[1].slice(1, -1).split('|'));
  }
  assert.deepEqual(seen.sort(), [
    'ExampleDemo', 'FuzzParse', 'TestAlpha', 'TestBeta', 'TestDelta', 'TestEpsilon',
    'TestGamma', 'TestSiteTurnAllBranchAskOnEveryChannel', 'TestZeta',
  ]);
  // Heavyweight test gets its own isolated shard.
  assert.ok(shardRuns.includes('shard -test.timeout 10m -test.run ^(TestSiteTurnAllBranchAskOnEveryChannel)$'), shardRuns.join('\n'));

  // Failure in a shard fails the whole script.
  const shardFail = run({ FAIL_TEST: 'TestGamma' });
  assert.notEqual(shardFail.status, 0);

  // Failure in other packages fails the whole script.
  const otherFail = run({ FAIL_OTHER: '1' });
  assert.notEqual(otherFail.status, 0);

  // Failure in `go list ./...` must not be swallowed by a POSIX pipeline.
  const listFail = run({ FAIL_LIST: '1' });
  assert.notEqual(listFail.status, 0, 'go list failure must abort non-zero');

  // Early compile failure must terminate the background other-packages worker so no orphan process leaks.
  const pidFile = join(dir, 'other.pid');
  const compileFail = run({ FAIL_COMPILE: '1', OTHER_PID_FILE: pidFile });
  assert.notEqual(compileFail.status, 0);
  const otherPid = Number(readFileSync(pidFile, 'utf8').trim());
  assert.ok(Number.isInteger(otherPid) && otherPid > 1, `expected valid pid, got ${otherPid}`);
  assert.throws(() => process.kill(otherPid, 0), { code: 'ESRCH' }, 'background other_pid must not outlive early failure');

  // GO_TEST_SHARDS=1 falls back to plain `go test ./...`.
  const single = run({ GO_TEST_SHARDS: '1' });
  assert.equal(single.status, 0, single.stdout + single.stderr);
  assert.equal(readFileSync(log, 'utf8').trim(), 'go test ./...');
});
