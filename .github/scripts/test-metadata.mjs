import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

function script(name) {
  const lines = readFileSync(new URL(`../workflows/${name}.yml`, import.meta.url), 'utf8').split('\n');
  const start = lines.findIndex(line => line.trim() === 'script: |') + 1;
  assert.ok(start, `Missing script in ${name}`);
  const body = [];
  for (const line of lines.slice(start)) {
    if (line && !line.startsWith('            ')) break;
    body.push(line.slice(12));
  }
  return new (Object.getPrototypeOf(async function () {}).constructor)('github', 'context', 'core', body.join('\n'));
}

function core() {
  const summary = {
    addHeading() { return this; },
    addRaw() { return this; },
    addTable(rows) { this.rows = rows; return this; },
    async write() {},
  };
  const outputs = {};
  return { summary, outputs, warning() {}, setOutput(key, value) { outputs[key] = value; } };
}

test('area summary covers public pages, server actions, renamed files, and fork labels safely', async () => {
  const files = ['app/login/page.tsx', 'app/globals.css', 'app/(app)/deals/actions.ts',
    'app/api/health/route.ts', 'db/migrations/example.sql', 'obserp/go.mod',
    'mobile/ios/Runner/AppDelegate.swift', '.github/workflows/test.yml'].map(filename => ({ filename }));
  files.push({ filename: 'docs/moved.md', previous_filename: 'components/old.tsx' });
  const labels = [];
  const github = {
    paginate: async () => files,
    rest: { pulls: { listFiles() {} }, issues: { async addLabels(args) { labels.push(args.labels); } } },
  };
  const context = { repo: { owner: 'owner', repo: 'repo' }, issue: { number: 1 },
    payload: { pull_request: { changed_files: files.length } } };
  const result = core();
  await script('pr-checks-summary')(github, { ...context, eventName: 'pull_request' }, result);
  assert.deepEqual(labels, []);
  assert.deepEqual(result.summary.rows.slice(1), [
    ['frontend', '4'], ['backend', '2'], ['database', '1'], ['desktop', '1'], ['mobile', '1'], ['ci', '1'],
  ]);
  await script('pr-checks-summary')(github, { ...context, eventName: 'pull_request_target' }, core());
  assert.deepEqual(labels, [['area:frontend', 'area:backend', 'area:database', 'area:desktop', 'area:mobile', 'area:ci']]);
});

test('areas is one trusted check and a cancelled duplicate cannot fail it', () => {
  const workflow = readFileSync(new URL('../workflows/pr-checks-summary.yml', import.meta.url), 'utf8');
  assert.match(workflow, /pull_request_target:/);
  assert.doesNotMatch(workflow, /\n {2}pull_request:\n/);
  assert.match(workflow, /cancel-in-progress: false/);
  assert.doesNotMatch(workflow, /actions\/checkout|uses: \.\/|run: /);
  const jobKeys = [];
  let inJobs = false;
  for (const line of workflow.split('\n')) {
    if (line === 'jobs:') {
      inJobs = true;
      continue;
    }
    if (inJobs && /^[a-z]/.test(line)) break;
    if (inJobs && /^ {2}[a-z0-9-]+:$/.test(line)) jobKeys.push(line.trim());
  }
  assert.deepEqual(jobKeys, ['areas:']);
});

test('cache cleanup deletes only caches older than 14 days and tolerates 404s', async () => {
  const old = new Date(Date.now() - 15 * 86400000).toISOString();
  const recent = new Date().toISOString();
  const caches = [
    { id: 1, ref: 'refs/pull/12/merge', created_at: recent },
    { id: 2, ref: 'refs/pull/123/merge', created_at: recent },
    { id: 3, ref: 'refs/heads/main', created_at: old },
    { id: 4, ref: 'refs/pull/12/head', created_at: old },
  ];
  const deleted = [];
  const github = {
    paginate: async () => caches,
    rest: {
      actions: {
        getActionsCacheList() {},
        async deleteActionsCacheById({ cache_id }) {
          if (cache_id === 4) throw Object.assign(new Error('Not Found'), { status: 404 });
          deleted.push(cache_id);
        },
      },
    },
  };
  for (const eventName of ['schedule', 'workflow_dispatch', 'pull_request_target']) {
    deleted.length = 0;
    await script('cleanup-pr-caches')(github, {
      repo: {}, payload: { pull_request: { number: 12 } }, eventName,
    }, core());
    assert.deepEqual(deleted, [3], eventName);
  }
});
