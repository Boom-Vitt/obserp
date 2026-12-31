import assert from 'node:assert/strict';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { hostedPlan, isReleaseRun, main, notRun } from './hosted-runners.mjs';

const pr = { GITHUB_EVENT_NAME: 'pull_request', GITHUB_REF: 'refs/pull/866/merge' };

test('pull requests, merge groups, pushes and schedules never run the Linux and Windows jobs', () => {
  for (const env of [pr, { GITHUB_EVENT_NAME: 'merge_group', GITHUB_REF: 'refs/heads/gh-readonly-queue/main/x' }, { GITHUB_EVENT_NAME: 'push', GITHUB_REF: 'refs/heads/main' },
    { GITHUB_EVENT_NAME: 'schedule', GITHUB_REF: 'refs/heads/main' }]) {
    assert.deepEqual(hostedPlan(env), { windows: false, linux: false }, env.GITHUB_EVENT_NAME);
  }
  assert.deepEqual(notRun({ windows: false, linux: true }, [{ label: 'Windows bundle', os: 'windows' }, { label: 'Linux bundle', os: 'linux' }]),
    ['Windows bundle not run: the Linux and Windows installers build on a release.']);
});

test('release runs and manual dispatches run the Linux and Windows jobs', () => {
  for (const env of [{ GITHUB_EVENT_NAME: 'release', GITHUB_REF: 'refs/heads/main' }, { GITHUB_EVENT_NAME: 'push', GITHUB_REF: 'refs/tags/boombignose-v1.6.0' },
    { GITHUB_EVENT_NAME: 'workflow_dispatch', GITHUB_REF: 'refs/heads/main', RELEASE_RUN: 'true' }]) {
    assert.equal(isReleaseRun(env), true);
    assert.deepEqual(hostedPlan(env), { windows: true, linux: true });
  }
  assert.deepEqual(hostedPlan({ GITHUB_EVENT_NAME: 'workflow_dispatch', GITHUB_REF: 'refs/heads/main' }), { windows: true, linux: true });
  assert.equal(isReleaseRun({ ...pr, RELEASE_RUN: 'false' }), false);
});

test('the step writes outputs, a notice and one summary line per lane not run', t => {
  const dir = mkdtempSync(join(tmpdir(), 'hosted-runners-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const env = { ...pr, GITHUB_OUTPUT: join(dir, 'output'), GITHUB_STEP_SUMMARY: join(dir, 'summary') };
  writeFileSync(env.GITHUB_OUTPUT, '');
  writeFileSync(env.GITHUB_STEP_SUMMARY, '');
  main(env, ['Windows bundle and installer=windows', 'Linux bundle and installer=linux']);
  assert.equal(readFileSync(env.GITHUB_OUTPUT, 'utf8'), 'run-windows=false\nrun-linux=false\n');
  assert.equal(readFileSync(env.GITHUB_STEP_SUMMARY, 'utf8'), '- Windows bundle and installer not run: the Linux and Windows installers build on a release.\n- Linux bundle and installer not run: the Linux and Windows installers build on a release.\n');
  assert.throws(() => main(env, ['Mac=macos']), /Expected/);
});
