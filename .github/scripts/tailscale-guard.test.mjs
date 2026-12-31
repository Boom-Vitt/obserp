import assert from 'node:assert/strict';
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { spawnSync } from 'node:child_process';
import test from 'node:test';

const script = new URL('./tailscale-guard.sh', import.meta.url).pathname;

/** A stub CLI that records every call and prints a canned `status --json`. */
function stub(state) {
  const dir = mkdtempSync(join(tmpdir(), 'tailscale-guard-test-'));
  const cli = join(dir, 'tailscale');
  const log = join(dir, 'calls');
  const body = state === 'broken' ? 'exit 1' : `printf '{\\n  "Version": "1",\\n  "BackendState": "${state}",\\n  "Self": {}\\n}\\n'`;
  writeFileSync(cli, `#!/bin/sh\necho "$TAILSCALE_BE_CLI $*" >> '${log}'\n${body}\n`);
  chmodSync(cli, 0o755);
  return { dir, cli, calls: () => readFileSync(log, 'utf8').trim().split('\n') };
}
const run = (mode, cli) => spawnSync('sh', [script, mode], { encoding: 'utf8', env: { PATH: process.env.PATH, TAILSCALE_GUARD_CLIS: cli, OBSERP_TAILSCALE_CLI: 'none' } });

test('a running Tailscale passes, and only `status --json` is ever run', () => {
  const s = stub('Running');
  try {
    for (const mode of ['before', 'after']) {
      const result = run(mode, s.cli);
      assert.equal(result.status, 0, result.stderr);
      assert.match(result.stdout, /Tailscale is Running\./);
    }
    assert.deepEqual(s.calls(), ['1 status --json', '1 status --json']);
  } finally { rmSync(s.dir, { recursive: true, force: true }); }
});

test('a Tailscale that is stopped, logged out or unreachable only warns, before and after a job', () => {
  for (const state of ['Stopped', 'NeedsLogin', 'broken']) {
    const s = stub(state);
    try {
      for (const mode of ['before', 'after']) {
        const result = run(mode, s.cli);
        assert.equal(result.status, 0, `${state}/${mode}: a person may quit Tailscale during a run, so it never fails a job`);
        assert.match(result.stdout, new RegExp(`^::warning title=Tailscale not running ${mode} the job::Tailscale on this machine is not Running`, 'm'));
        assert.doesNotMatch(result.stdout, /::error/);
      }
      assert.deepEqual(s.calls(), ['1 status --json', '1 status --json']);
    } finally { rmSync(s.dir, { recursive: true, force: true }); }
  }
});

test('a machine without Tailscale passes, and an unknown mode is refused', () => {
  const result = run('after', '/nonexistent/tailscale');
  assert.equal(result.status, 0);
  assert.match(result.stdout, /not installed here/);
  assert.equal(run('restart', '/nonexistent/tailscale').status, 2);
});
