import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const workflow = readFileSync(new URL('../../.github/workflows/qa-matrix.yml', import.meta.url), 'utf8');

test('installed-release QA runs only by hand on a hosted runner (macOS-only CI, 2026-11-24)', () => {
  const triggers = workflow.split('\npermissions:')[0];
  assert.doesNotMatch(triggers, /schedule:/);
  assert.match(triggers, /workflow_dispatch:/);
  assert.doesNotMatch(triggers, /pull_request|push:/);
  assert.match(workflow, /os: linux\s+runner: ubuntu-[\w.-]+/);
  assert.doesNotMatch(workflow, /self-hosted/);
});

test('manual installed QA checks health once and reports recovery only after cleanup', () => {
  const evidence = workflow.split('- name: Prepare sanitized failure and recovery evidence')[1]?.split('- name: Upload')[0];
  const reporter = workflow.split('\n  report:')[1];
  assert.ok(evidence);
  assert.match(evidence, /!cancelled\(\)/);
  assert.equal(workflow.match(/run: node scripts\/qa\/installed-app\.mjs health/g)?.length, 1);
  assert.doesNotMatch(workflow, /steps\.tests\.outcome|QA_FEATURE_SMOKE|inputs\.features|^\s+features:/m);
  assert.match(evidence, /steps\.health\.outcome == 'success'/);
  assert.match(reporter, /github\.ref == 'refs\/heads\/main'/);
  assert.match(reporter, /github\.event_name == 'workflow_dispatch'/);
  assert.match(evidence, /QA_SUCCESS:.*steps\.health\.outcome == 'success' && steps\.stop\.outcome == 'success' && steps\.cleanup\.outcome == 'success' && '1' \|\| '0'/);
  assert.match(reporter, /needs\.qa\.result == 'success'/);
  assert.match(reporter, /QA_RECOVERIES_DIR: .audit\/qa-evidence\/qa-recoveries/);
  assert.match(workflow, /Stop only this job's private profile\s+id: stop\s+if: always\(\)/);
  assert.match(workflow, /retention-days: 3/);
});
