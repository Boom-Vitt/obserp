import assert from 'node:assert/strict';
import test from 'node:test';
import { verificationPlan, verifyClosures } from './verify-closures.mjs';

const env = { QA_OS: 'linux', QA_TAG: 'boombignose-v1.2.3', QA_STAGE: 'tests', QA_TESTS_OUTCOME: 'success',
  GITHUB_REPOSITORY: 'example/repo', GITHUB_RUN_ID: '123', GITHUB_EVENT_NAME: 'schedule', GITHUB_REF: 'refs/heads/main' };
const release = { tag_name: env.QA_TAG, published_at: '2026-11-13T00:00:00Z', draft: false };
const closed = (extra = {}) => ({ number: 1, state: 'closed', title: '[BUG] linux: Routes › Dashboard',
  labels: [{ name: 'qa-auto' }, { name: 'os:linux' }], closed_at: '2026-11-12T00:00:00Z', ...extra });
const report = (status = 'passed', extra = {}) => ({ suites: [{ title: 'routes.spec.ts', file: 'routes.spec.ts',
  suites: [{ title: 'Routes', specs: [{ title: 'Dashboard', tests: [{ expectedStatus: 'passed',
    status: status === 'passed' ? 'expected' : 'unexpected', results: [{ status }], ...extra }] }] }] }] });
const observations = (os, title) => `Automated cross-OS QA failure.\nPlatform: ${os}\n\nObserved checks:\n- ${title}`;

test('only an actual matching pass verifies the closed issue on a later published release', () => {
  assert.equal(verificationPlan(report(), env, release, [closed()])[0].outcome, 'verified');
  for (const input of [null, {}, { suites: [null] }, report('skipped'), report('failed', { expectedStatus: 'failed', status: 'expected' }),
    { ...report(), errors: [{ message: 'arbitrary private error' }] }]) {
    assert.equal(verificationPlan(input, env, release, [closed()])[0].outcome, 'pending');
  }
  assert.equal(verificationPlan(report(), env, release, [closed({ title: '[BUG] linux: Renamed' })])[0].outcome, 'pending');
  for (const item of [closed({ pull_request: {} }), closed({ state: 'open' }), closed({ closed_at: release.published_at }),
    closed({ closed_at: '2026-11-14' }), closed({ labels: [] }), closed({ title: '[BUG] macos: Routes › Dashboard' })]) {
    assert.deepEqual(verificationPlan(report(), env, release, [item]), []);
  }
  assert.throws(() => verificationPlan(report(), env, { ...release, draft: true }, [closed()]), /Invalid/);
});

test('failure on one test project reopens even when another passes; partial or skipped projects never pass', () => {
  const fixture = report();
  const spec = fixture.suites[0].suites[0].specs[0];
  spec.tests.push({ expectedStatus: 'passed', status: 'unexpected', results: [{ status: 'failed' }] });
  assert.equal(verificationPlan(fixture, { ...env, QA_TESTS_OUTCOME: 'failure' }, release, [closed()])[0].outcome, 'regression');
  spec.tests[1].results[0].status = 'skipped';
  assert.equal(verificationPlan(fixture, env, release, [closed()])[0].outcome, 'pending');
});

test('lifecycle failures match across release tags but setup failures require manual reproduction', () => {
  const issue = closed({ title: '[BUG] linux: install/launch of boombignose-v1.0.0 failed' });
  assert.equal(verificationPlan(report(), env, release, [issue])[0].outcome, 'verified');
  for (const stage of ['install', 'launch', 'health']) {
    assert.equal(verificationPlan(null, { ...env, QA_STAGE: stage, QA_TESTS_OUTCOME: 'skipped' }, release, [issue])[0].outcome, 'regression');
  }
  assert.equal(verificationPlan(report(), env, release, [closed({ title: '[BUG] linux: QA tests/report failed' })])[0].outcome, 'pending');
});

test('verification dry run performs reads only; non-main live events are refused', async () => {
  const request = async (path, data) => { assert.equal(data, undefined); return path.startsWith('/releases') ? release : [closed()]; };
  const plan = await verifyClosures({ request, env, report: report() });
  assert.equal(plan[0].outcome, 'verified');
  await assert.rejects(verifyClosures({ request: () => assert.fail('guard made a request'),
    env: { ...env, GITHUB_EVENT_NAME: 'pull_request' }, apply: true }), /guard/);
});

test('regression reopens original issue with evidence and one status, preserving unrelated labels', async () => {
  const issue = closed();
  issue.labels.push({ name: 'status:in-progress' }, { name: 'area:frontend' });
  const calls = [];
  const request = async (path, data, method) => {
    calls.push({ path, data, method });
    if (path.startsWith('/releases')) return release;
    if (path.startsWith('/issues?')) return [structuredClone(issue)];
    if (path === '/issues/1' && !data) return structuredClone(issue);
    if (path.includes('/comments')) return [];
    if (data?.state) issue.state = data.state;
    return {};
  };
  await verifyClosures({ request, env: { ...env, QA_TESTS_OUTCOME: 'failure' }, report: report('failed'), apply: true });
  assert.equal(issue.state, 'open');
  assert.match(calls.find(call => call.data?.body).data.body, /actions\/runs\/123/);
  assert.ok(!calls.some(call => JSON.stringify(call).includes('private')));
  assert.deepEqual(calls.filter(call => call.path.endsWith('/labels')).map(call => call.data.labels), [['status:triage']]);
  assert.ok(calls.some(call => call.method === 'DELETE' && call.path.endsWith('status%3Ain-progress')));
});

test('retries do not duplicate release evidence and changed closures are not mutated', async () => {
  const original = closed();
  const marker = `<!-- qa-verification:${env.QA_OS}:${env.QA_TAG}:${original.closed_at}:verified -->`;
  for (const changed of [false, true]) {
    const calls = [];
    const request = async (path, data) => {
      calls.push({ path, data });
      if (path.startsWith('/releases')) return release;
      if (path.startsWith('/issues?')) return [original];
      if (path === '/issues/1') return changed ? { ...original, closed_at: '2026-11-13T01:00:00Z' } : original;
      return [{ body: marker }];
    };
    await verifyClosures({ request, env, report: report(), apply: true });
    assert.equal(calls.filter(call => call.data).length, 0);
  }
});

test('successful browser checks do not verify a lifecycle issue when teardown fails', () => {
  const issue = closed({ title: '[BUG] linux: install/launch of boombignose-v1.0.0 failed' });
  const plan = verificationPlan(report(), { ...env, QA_TESTS_OUTCOME: 'failure', QA_STAGE: 'launch' }, release, [issue]);
  assert.equal(plan[0].outcome, 'regression');
});

test('grouped cross-OS failures use shared reporter identity and retain per-platform verification evidence', async () => {
  const issue = closed({ title: '[BUG] QA: Routes › Dashboard (assertion failure)',
    labels: [{ name: 'qa-auto' }, { name: 'os:linux' }, { name: 'os:macos' }],
    body: observations('linux', 'Routes › Dashboard') + '\n\n' + observations('macos', 'Routes › Dashboard') });
  assert.equal(verificationPlan(report(), env, release, [issue])[0].outcome, 'verified');
  assert.equal(verificationPlan(report('failed'), { ...env, QA_TESTS_OUTCOME: 'failure' }, release, [issue])[0].outcome, 'regression');
  const differentFailure = report('failed');
  differentFailure.suites[0].suites[0].specs[0].tests[0].results[0].errors = [{ message: 'HTTP 503 response' }];
  assert.equal(verificationPlan(differentFailure, { ...env, QA_TESTS_OUTCOME: 'failure' }, release, [issue])[0].outcome, 'pending');
  const bodies = [];
  const request = async (path, data) => {
    if (path.startsWith('/releases')) return release;
    if (path.startsWith('/issues?')) return [issue];
    if (path === '/issues/1' && !data) return issue;
    if (path.includes('/comments') && !data) return bodies.map(body => ({ body }));
    if (data?.body) bodies.push(data.body);
    return {};
  };
  for (const QA_OS of ['linux', 'macos']) await verifyClosures({ request, env: { ...env, QA_OS }, report: report(), apply: true });
  assert.equal(bodies.length, 2);
  assert.match(bodies[0], /platform linux/);
  assert.match(bodies[1], /platform macos/);
});

test('a normalized grouped check verifies only when every viewport and mode passes; shared contracts stay pending', () => {
  const fixture = report();
  const specs = fixture.suites[0].suites[0].specs;
  specs[0].title = 'Dashboard at 1280px in 2d';
  specs.push({ ...structuredClone(specs[0]), title: 'Dashboard at 390px in 3d' });
  const issue = closed({ title: '[BUG] QA: Routes › Dashboard (assertion failure)',
    body: observations('linux', 'Routes › Dashboard at 390px in 3d') });
  assert.equal(verificationPlan(fixture, env, release, [issue])[0].outcome, 'verified');
  const removed = structuredClone(fixture);
  removed.suites[0].suites[0].specs.pop();
  assert.equal(verificationPlan(removed, env, release, [issue])[0].outcome, 'pending');
  assert.equal(verificationPlan(fixture, env, release, [{ ...issue, body: '' }])[0].outcome, 'pending');
  specs[1].tests[0].results[0].status = 'skipped';
  assert.equal(verificationPlan(fixture, env, release, [issue])[0].outcome, 'pending');
  for (const title of ['[BUG] QA: ambiguous main landmark', '[BUG] QA: published navigation contract']) {
    assert.equal(verificationPlan(report(), env, release, [closed({ title })])[0].outcome, 'pending');
  }
});

test('later comment observations must also execute before a grouped closure can pass', async () => {
  const issue = closed({ title: '[BUG] QA: Routes › Dashboard (assertion failure)', body: observations('linux', 'Routes › Dashboard') });
  const request = async path => {
    if (path.startsWith('/releases')) return release;
    if (path.startsWith('/issues?')) return [issue];
    return [{ body: observations('linux', 'Routes › Dashboard at 390px in 3d') }];
  };
  const plan = await verifyClosures({ request, env, report: report() });
  assert.equal(plan[0].outcome, 'pending');
});
