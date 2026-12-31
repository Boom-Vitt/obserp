import assert from 'node:assert/strict';
import test from 'node:test';
import { median, timingSample } from './ci-timing.mjs';

const run = { created_at: '2099-01-01T00:00:00Z', status: 'completed', conclusion: 'success', run_attempt: 1 };
const job = { completed_at: '2099-01-01T00:10:00Z', conclusion: 'success' };

test('PR timing includes queue and reruns without counting skipped runner jobs', () => {
  assert.deepEqual(timingSample([{ ...run, run_attempt: 2 }], [job, { ...job, conclusion: 'skipped' }]), { minutes: 10, jobs: 1, unsuccessfulRuns: 0, attempts: 2 });
  assert.equal(timingSample([run], [{ ...job, completed_at: '2099-01-01T01:00:00Z' }]).minutes, 60);
  assert.equal(timingSample([{ ...run, conclusion: 'failure' }], [job]).unsuccessfulRuns, 1);
});

test('incomplete or absent CI cannot be presented as a speedup', () => {
  assert.throws(() => timingSample([], []));
  assert.throws(() => timingSample([{ ...run, status: 'in_progress' }], [job]));
  assert.throws(() => timingSample([run], []));
  assert.throws(() => timingSample([{ ...run, created_at: null }], [job]));
  assert.equal(median([9, 1, 3, 5, 7]), 5);
});
