import assert from 'node:assert/strict';
import test from 'node:test';
import { currentStatus, list, operate, pickClaim, publicationAllowed, setStatus, trackerBody } from './operations.mjs';

const issue = (number, labels = ['status:ready-to-fix'], extra = {}) => ({ number, state: 'open',
  labels: [...labels, 'bug', 'area:frontend', 'priority:p2'].map(name => ({ name })),
  created_at: '2026-01-01T00:00:00Z', ...extra });

test('all open issue types get exactly one status, with blocked and owner decisions preserved', () => {
  assert.equal(currentStatus(issue(1, [])), 'status:triage');
  assert.equal(currentStatus(issue(1, ['qa-auto'])), 'status:triage');
  assert.equal(currentStatus(issue(1, ['status:in-progress', 'status:blocked'])), 'status:in-progress');
  assert.equal(currentStatus(issue(1, ['status:triage', 'status:needs-owner'])), 'status:needs-owner');
});

test('status repair never releases a conflicting active reservation', async () => {
  const issues = [issue(1, ['status:in-progress', 'status:blocked']),
    issue(2, ['status:in-progress']), issue(3, ['status:in-progress']), issue(4)];
  const comments = [];
  const request = async (path, data, method) => {
    if (path.startsWith('/issues?')) return structuredClone(issues);
    if (path === '/issues/1' && !data) return structuredClone(issues[0]);
    if (path === '/issues/1/labels' && data) issues[0].labels.push({ name: data.labels[0] });
    if (method === 'DELETE') issues[0].labels = issues[0].labels.filter(label => label.name !== decodeURIComponent(path.split('/').at(-1)));
    if (path.endsWith('/comments')) comments.push(data.body);
    return {};
  };
  await assert.rejects(operate({ request, apply: true, selection: '4' }), /capacity/);
  assert.equal(currentStatus(issues[0]), 'status:in-progress');
  assert.ok(comments.some(body => body.includes('stop condition')));
});

test('fresh claim validation refuses a newly blocked, closed, or needs-repro issue without writes', async () => {
  for (const changed of [issue(1, ['status:blocked']), issue(1, ['status:ready-to-fix', 'needs-repro']),
    issue(1, ['status:in-progress']), issue(1, undefined, { state: 'closed' })]) {
    const writes = [];
    await assert.rejects(setStatus(async (path, data, method) => {
      if (data || method) writes.push({ path, data, method });
      return changed;
    }, 1, 'status:in-progress', { requireReady: true }), /No eligible|no longer/);
    assert.deepEqual(writes, []);
  }
});

test('reconciliation recomputes status from its final read and skips an issue closed since the list', async () => {
  const writes = [];
  const fresh = issue(1, ['status:in-progress']);
  const request = async (path, data, method) => {
    if (data || method) writes.push({ path, data, method });
    return fresh;
  };
  await setStatus(request, 1, 'status:blocked', { reconcile: true });
  assert.deepEqual(writes[0].data.labels, ['status:in-progress']);
  fresh.state = 'closed';
  writes.length = 0;
  await setStatus(request, 1, 'status:triage', { reconcile: true });
  assert.equal(writes.length, 0);
});

test('claims sort priority then age and require actionable triage, excluding security and PRs', () => {
  const oldest = issue(2, ['status:ready-to-fix'], { created_at: '2025-01-01' });
  assert.equal(pickClaim([issue(1), oldest], 'next').number, 2);
  assert.equal(pickClaim([oldest, issue(3, ['status:ready-to-fix', 'priority:p0'])], 'next').number, 3);
  for (const labels of [['status:blocked'], ['status:ready-to-fix', 'security'],
    ['status:ready-to-fix', 'needs-repro'], ['status:ready-to-fix', 'status:triage'], ['status:ready-to-fix', 'qa-auto']]) {
    assert.throws(() => pickClaim([issue(1, labels)], '1'), /No eligible/);
  }
  assert.throws(() => pickClaim([issue(1, undefined, { pull_request: {} })], 'next'), /No eligible/);
});

test('third reservation fits; fourth and over-cap reservations fail closed without demoting owners', () => {
  const active = [1, 2, 3].map(number => issue(number, ['status:in-progress']));
  assert.equal(pickClaim([...active.slice(0, 2), issue(4)], 'next').number, 4);
  assert.throws(() => pickClaim([...active, issue(4)], 'next'), /capacity/);
  assert.throws(() => pickClaim([...active, issue(4, ['status:in-progress']), issue(5)], '5'), /capacity/);
});

test('pagination includes all issues and rejects malformed API results', async () => {
  const result = await list(async path => path.endsWith('page=1') ? Array.from({ length: 100 }, (_, i) => issue(i + 1)) : [issue(101)], '/issues?state=open');
  assert.equal(result.length, 101);
  await assert.rejects(list(async () => ({}), '/issues'), /Invalid/);
});

test('daily tracker replaces only generated section, excludes PRs and arbitrary issue content', () => {
  const body = 'Authored checklist\n- [ ] #197\n';
  const issues = [issue(1, ['status:in-progress'], { title: 'private arbitrary text' }), issue(2, undefined, { pull_request: {} })];
  const updated = trackerBody(body, issues, '2026-11-13');
  assert.ok(updated.startsWith(body));
  assert.match(updated, /Open issues: 1. Active reservations: 1\/3/);
  assert.ok(!updated.includes('private arbitrary text'));
  assert.equal(trackerBody(updated, issues, '2026-11-13'), updated);
  assert.equal(trackerBody(updated, issues, '2026-11-14').match(/QA operations snapshot/g).length, 1);
});

test('dry run is read-only and live publication is restricted to main schedule or dispatch', async () => {
  const calls = [];
  const result = await operate({ request: async (path, data) => { calls.push(path); assert.equal(data, undefined); return [issue(1, [])]; } });
  assert.equal(result.repairs[0].status, 'status:triage');
  assert.equal(calls.length, 1);
  for (const event of ['pull_request', 'push', 'issues']) assert.equal(publicationAllowed({ GITHUB_REF: 'refs/heads/main', GITHUB_EVENT_NAME: event }), false);
  assert.equal(publicationAllowed({ GITHUB_REF: 'refs/heads/other', GITHUB_EVENT_NAME: 'workflow_dispatch' }), false);
  assert.equal(publicationAllowed({ GITHUB_REF: 'refs/heads/main', GITHUB_EVENT_NAME: 'schedule' }), true);
});

test('monitor repairs labels, preserves authored tracker and raises existing over-cap after recording it', async () => {
  const calls = [];
  const issues = [issue(1, []), ...[2, 3, 4, 5].map(n => issue(n, ['status:in-progress']))];
  const request = async (path, data, method) => {
    calls.push({ path, data, method });
    if (path.startsWith('/issues?')) return issues;
    if (path === '/issues/210' && !data) return { body: 'Keep this checklist' };
    if (path === '/issues/1' && !data) return issues[0];
    if (path === '/issues/1/labels' && data) issues[0].labels.push({ name: data.labels[0] });
    return {};
  };
  await assert.rejects(operate({ request, apply: true }), /Existing capacity violation/);
  const update = calls.find(call => call.method === 'PATCH');
  assert.match(update.data.body, /^Keep this checklist/);
  assert.match(update.data.body, /CAPACITY VIOLATION/);
  assert.equal(calls.filter(call => /labels/.test(call.path)).length, 1);
});

test('claim rereads capacity, grants one reservation and rejects retry of an already active issue', async () => {
  const issues = [issue(1)];
  const calls = [];
  const request = async (path, data, method) => {
    calls.push({ path, data, method });
    if (path.startsWith('/issues?')) return issues;
    if (path === '/issues/1' && !data) return structuredClone(issues[0]);
    if (path === '/issues/1/labels' && data) issues[0].labels.push({ name: data.labels[0] });
    if (method === 'DELETE') issues[0].labels = issues[0].labels.filter(label => label.name !== 'status:ready-to-fix');
    if (path === '/issues/210' && !data) return { body: 'Tracker' };
    return {};
  };
  const result = await operate({ request, apply: true, selection: '1' });
  assert.equal(result.claimed, 1);
  assert.equal(currentStatus(issues[0]), 'status:in-progress');
  assert.match(calls.find(call => call.path.endsWith('/comments')).data.body, /fix\/issue-1/);
  await assert.rejects(operate({ request, apply: true, selection: '1' }), /No eligible/);
});
