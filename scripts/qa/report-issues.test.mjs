import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import test from 'node:test';
import { attachSafeDiagnostic, collectCandidates, mergeCandidates, reportIssues } from './report-issues.mjs';

const env = {
  QA_OS: 'linux', QA_STAGE: 'tests', QA_FAILURE: '1', QA_TAG: 'boombignose-v1.2.3',
  GITHUB_EVENT_NAME: 'schedule', GITHUB_REF: 'refs/heads/main',
  GITHUB_REPOSITORY: 'example/repo', GITHUB_RUN_ID: '123',
  GITHUB_SERVER_URL: 'https://github.com', GITHUB_TOKEN: 'private-test-token',
};
const quiet = () => {};
const failed = (title, results = [{ status: 'failed', errors: [{ message: 'assertion failed' }] }]) => ({
  title, tests: [{ expectedStatus: 'passed', status: 'unexpected', results }],
});
const report = (...specs) => ({ suites: [{ title: 'smoke.spec.ts', file: 'e2e/qa/smoke.spec.ts', specs }] });
const response = (data, link = '') => ({ ok: true, status: 200, headers: new Headers({ link }), json: async () => data });

test('nested suites produce full titles, infer areas, and deduplicate test projects', () => {
  const spec = failed('Thai heading');
  spec.tests.push(spec.tests[0]);
  const candidates = collectCandidates({ suites: [{
    title: 'backend.spec.ts', file: 'e2e/backend/routes.spec.ts', suites: [{
      title: 'Invoices', suites: [{ title: 'Details', specs: [spec] }],
    }],
  }] }, env);
  assert.equal(candidates.length, 1);
  assert.equal(candidates[0].title, '[BUG] QA: Invoices › Details › Thai heading (assertion failure)');
  assert.deepEqual(candidates[0].labels, ['bug', 'qa-auto', 'status:triage', 'os:linux', 'needs-repro', 'area:backend', 'priority:p2']);
  assert.match(candidates[0].body, /https:\/\/github.com\/example\/repo\/actions\/runs\/123/);
});

test('only final failed results count; recovered retries and expected failures do not', () => {
  const recovered = failed('Recovered', [{ status: 'failed' }, { status: 'passed' }]);
  recovered.tests[0].status = 'flaky';
  const expected = failed('Known failure');
  expected.tests[0].expectedStatus = 'failed';
  expected.tests[0].status = 'expected';
  const skipped = failed('Skipped', [{ status: 'skipped' }]);
  const timedOut = failed('Timeout', [{ status: 'timedOut' }]);
  const interrupted = failed('Interrupted', [{ status: 'interrupted' }]);
  const candidates = collectCandidates(report(recovered, expected, skipped, timedOut, interrupted), env);
  assert.deepEqual(candidates.map(item => item.title), ['[BUG] QA: Timeout (assertion failure)', '[BUG] QA: Interrupted (assertion failure)']);
});

test('public diagnostics never include arbitrary errors, stacks, attachments, or output', () => {
  const secret = 'password=customer-secret token=private-token alice@example.invalid';
  const categories = [
    ['HTTP 503 ' + secret, 'HTTP 5xx response'],
    ['pageerror ' + secret, 'pageerror'],
    ['console ' + secret, 'console error'],
    ['heading overflow ' + secret, 'heading overflow'],
    ['timed out ' + secret, 'timeout'],
    [secret, 'assertion failure'],
  ];
  for (const [message, category] of categories) {
    const fixture = report(failed('Repo-authored title', [{
      status: 'failed', errors: [{ message, stack: secret }], stdout: [secret],
      attachments: [{ path: secret }],
    }]));
    fixture.errors = [{ message: secret }];
    const candidates = collectCandidates(fixture, env);
    assert.match(candidates[0].body, new RegExp(category));
    assert.ok(!JSON.stringify(candidates).includes(secret));
    assert.ok(!JSON.stringify(candidates).includes(env.GITHUB_TOKEN));
    assert.equal(candidates[1].title, '[BUG] linux: QA tests setup failed');
  }
});

test('lifecycle failures use desktop and p1 while other setup failures use p2', () => {
  for (const stage of ['install', 'launch', 'health']) {
    const [candidate] = collectCandidates(null, { ...env, QA_OS: 'windows', QA_STAGE: stage });
    assert.equal(candidate.title, '[BUG] windows: install/launch of boombignose-v1.2.3 failed');
    assert.ok(candidate.labels.includes('priority:p1'));
    assert.ok(candidate.labels.includes('area:desktop'));
    assert.match(candidate.body, new RegExp(`Diagnostic: ${stage} failure`));
  }
  for (const stage of ['seed', 'dependencies']) {
    const [candidate] = collectCandidates(null, { ...env, QA_STAGE: stage });
    assert.equal(candidate.title, `[BUG] linux: QA ${stage} failed`);
    assert.ok(candidate.labels.includes('priority:p2'));
    assert.match(candidate.body, /setup failure/);
  }
});

test('unavailable reports, no final failure, and global errors have actionable fallbacks', () => {
  for (const fixture of [null, {}, { suites: [] }, { suites: [null] }, { suites: [{ specs: {} }] }, report(failed('Recovered', [{ status: 'passed' }]))]) {
    const candidates = collectCandidates(fixture, env);
    assert.equal(candidates.length, 1);
    assert.equal(candidates[0].title, '[BUG] linux: QA tests/report failed');
    assert.match(candidates[0].body, /Inspect the run's scrubbed QA artifacts/);
  }
  const candidates = collectCandidates({ errors: [{ message: 'private' }] }, env);
  assert.equal(candidates[0].title, '[BUG] linux: QA tests setup failed');
  assert.throws(() => collectCandidates(null, { ...env, QA_OS: 'unknown' }), /QA_OS/);
  assert.throws(() => collectCandidates(null, { ...env, QA_STAGE: 'unknown' }), /QA_STAGE/);
});

test('publication guard permits only failed schedule or dispatch runs on main', async () => {
  const blocked = [
    { QA_FAILURE: '0' }, { QA_FAILURE: undefined }, { GITHUB_EVENT_NAME: 'pull_request' },
    { GITHUB_EVENT_NAME: 'push' }, { GITHUB_REF: 'refs/heads/feature' },
    { GITHUB_REF: 'refs/tags/boombignose-v1' },
  ];
  for (const override of blocked) {
    const result = await reportIssues({ env: { ...env, ...override }, log: quiet, fetchImpl: () => assert.fail('guard made a request') });
    assert.equal(result.skipped, true);
  }
  for (const event of ['schedule', 'workflow_dispatch']) {
    const calls = [];
    const result = await reportIssues({
      env: { ...env, GITHUB_EVENT_NAME: event }, report: report(failed('Failure')), log: quiet,
      fetchImpl: async (url, options) => { calls.push(options.method); return response([]); },
    });
    assert.equal(result.created, 1);
    assert.deepEqual(calls, ['GET', 'POST']);
  }
});

test('pagination matches only exact open issue titles and excludes pull requests', async () => {
  const calls = [];
  const title = '[BUG] QA: Failure (assertion failure)';
  const result = await reportIssues({
    env, report: report(failed('Failure')), log: quiet,
    fetchImpl: async (url, options) => {
      calls.push({ url, ...options });
      if (url.endsWith('page=1')) return response([
        { title: title + ' extended', state: 'open', number: 1 },
        { title, state: 'open', number: 2, pull_request: {} },
        { title, state: 'closed', number: 3 },
      ], '<https://api.github.com/next>; rel="next"');
      if (url.endsWith('page=2')) return response([{ title, state: 'open', number: 42 }]);
      return response({});
    },
  });
  assert.deepEqual(result, { created: 0, commented: 1, capped: 0 });
  assert.equal(calls.length, 3);
  assert.ok(calls[2].url.endsWith('/issues/42/comments'));
  assert.match(JSON.parse(calls[2].body).body, /Diagnostic: assertion failure/);
  assert.equal(calls[0].headers.Authorization, `Bearer ${env.GITHUB_TOKEN}`);
});

test('only 10 new issues are created and existing matches after the cap still get comments', async () => {
  const calls = [];
  const specs = Array.from({ length: 13 }, (_, index) => failed(`Failure ${index}`));
  const result = await reportIssues({
    env, report: report(...specs), log: quiet,
    fetchImpl: async (url, options) => {
      calls.push({ url, ...options });
      return response(options.method === 'GET' ? [{ title: '[BUG] QA: Failure 12 (assertion failure)', state: 'open', number: 99 }] : {});
    },
  });
  assert.deepEqual(result, { created: 10, commented: 1, capped: 2 });
  assert.ok(calls.at(-1).url.endsWith('/issues/99/comments'));
});

test('dry run on any ref needs no token, prints candidates, and never accesses GitHub', async () => {
  const output = [];
  const result = await reportIssues({
    env: { ...env, QA_DRY_RUN: '1', QA_FAILURE: '0', GITHUB_TOKEN: '', GITHUB_REF: 'refs/heads/feature' },
    report: report(failed('Failure')), log: line => output.push(line),
    fetchImpl: () => assert.fail('dry run made a request'),
  });
  assert.equal(result.dryRun, true);
  assert.equal(JSON.parse(output[0])[0].title, '[BUG] QA: Failure (assertion failure)');
  assert.ok(!output.join('').includes(env.GITHUB_TOKEN));
});

test('API and network errors are safe and fail instead of reporting success', async () => {
  for (const fetchImpl of [
    async () => ({ ok: false, status: 403, text: async () => env.GITHUB_TOKEN }),
    async () => { throw new Error(env.GITHUB_TOKEN); },
    async () => response({ secret: env.GITHUB_TOKEN }),
  ]) {
    await assert.rejects(reportIssues({ env, report: report(failed('Failure')), log: quiet, fetchImpl }), error => {
      assert.ok(!error.message.includes(env.GITHUB_TOKEN));
      return /GitHub API/.test(error.message);
    });
  }
  await assert.rejects(reportIssues({ env: { ...env, GITHUB_TOKEN: '' }, report: null, log: quiet }), /GITHUB_TOKEN is required/);
});

test('CLI reads QA_REPORT_PATH, defaults to qa-results.json, and handles missing or invalid files', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'qa-reporter-'));
  const script = fileURLToPath(new URL('./report-issues.mjs', import.meta.url));
  const run = extra => spawnSync(process.execPath, [script], {
    cwd: dir, encoding: 'utf8', env: { PATH: process.env.PATH, QA_OS: 'macos', QA_DRY_RUN: '1', ...extra },
  });
  try {
    await writeFile(join(dir, 'qa-results.json'), JSON.stringify(report(failed('Default report'))));
    let result = run({});
    assert.equal(result.status, 0, result.stderr);
    assert.equal(JSON.parse(result.stdout)[0].title, '[BUG] QA: Default report (assertion failure)');
    assert.ok(JSON.parse(result.stdout)[0].labels.includes('qa-auto'));
    assert.ok(JSON.parse(result.stdout)[0].labels.includes('os:macos'));
    await writeFile(join(dir, 'custom.json'), '{invalid json private-password');
    for (const path of ['custom.json', 'missing.json']) {
      result = run({ QA_REPORT_PATH: path });
      assert.equal(result.status, 0, result.stderr);
      assert.equal(JSON.parse(result.stdout)[0].title, '[BUG] macos: QA tests/report failed');
      assert.ok(!result.stdout.includes('private-password'));
    }
    result = run({ QA_DRY_RUN: '0', QA_FAILURE: '1', GITHUB_EVENT_NAME: 'pull_request', GITHUB_REF: 'refs/heads/main' });
    assert.equal(result.status, 0);
    assert.match(result.stdout, /skipped by publication guard/);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});

test('health reports include the sanitized log and test reports do not', () => {
  const health = attachSafeDiagnostic(collectCandidates(null, { ...env, QA_OS: 'windows', QA_STAGE: 'health' }), 'health', 'Bundled runtime needs a newer glibc than this operating system\n');
  assert.match(health[0].body, /newer glibc/);
  assert.match(health[0].body, /health failure/);
  const tests = attachSafeDiagnostic(collectCandidates(report(failed('/dashboard renders in Thai at 1280px')), env), 'tests', 'should not be attached');
  assert.ok(!tests[0].body.includes('should not be attached'));
});

test('viewports, display modes, and OS observations share one issue for the same failure', () => {
  const fixture = report(...[1280, 390].flatMap(width => ['2d', '3d'].map(mode =>
    failed(`/dashboard renders in Thai at ${width}px in ${mode}`))));
  const groups = ['windows', 'macos'].map(QA_OS => collectCandidates(fixture, { ...env, QA_OS }));
  const merged = mergeCandidates(groups);
  assert.equal(merged.length, 1);
  assert.equal(merged[0].title, '[BUG] QA: /dashboard renders in Thai (assertion failure)');
  assert.ok(merged[0].labels.includes('os:windows'));
  assert.ok(merged[0].labels.includes('os:macos'));
  for (const width of [1280, 390]) assert.match(merged[0].body, new RegExp(`${width}px`));
  for (const os of ['windows', 'macos']) assert.match(merged[0].body, new RegExp(`Platform: ${os}`));
});

test('the known ambiguous main locator is shared across pages without leaking errors', () => {
  const message = "Error: strict mode violation: locator('main') resolved to 2 elements: private-value";
  const fixture = report(...['/telesale', '/dashboard'].map(route =>
    failed(`${route} renders in Thai at 1280px`, [{ status: 'failed', errors: [{ message }] }])));
  const candidates = collectCandidates(fixture, env);
  assert.equal(candidates.length, 1);
  assert.equal(candidates[0].title, '[BUG] QA: ambiguous main landmark');
  assert.match(candidates[0].body, /telesale/);
  assert.match(candidates[0].body, /dashboard/);
  assert.ok(!JSON.stringify(candidates).includes('private-value'));
});

test('unrelated routes and diagnostic mechanisms stay separate', () => {
  const candidates = collectCandidates(report(
    failed('/dashboard renders in Thai at 1280px'),
    failed('/clients renders in Thai at 390px'),
    failed('/dashboard renders in Thai at 390px', [{ status: 'failed', errors: [{ message: 'HTTP 503' }] }]),
  ), env);
  assert.equal(candidates.length, 3);
});

test('missing published navigation shares a contract issue but server failures retain their route', () => {
  const specs = ['/crm/inbox', '/tickets', '/pos', '/payroll'].map(route =>
    failed(`${route} renders in Thai at 1280px`, [{ status: 'failed', errors: [{ message: 'Main page response must succeed' }] }]));
  specs.push(failed('/clients renders in Thai at 390px', [
    { status: 'failed', errors: [{ message: 'Published navigation route must succeed (HTTP 404)' }] },
  ]));
  specs.push(failed('/finance renders in Thai at 390px', [
    { status: 'failed', errors: [{ message: 'Published navigation route must succeed (HTTP 503)' }] },
  ]));
  const candidates = collectCandidates(report(...specs), env);
  assert.equal(candidates.length, 2);
  assert.equal(candidates[0].title, '[BUG] QA: published navigation contract');
  for (const route of ['/crm/inbox', '/tickets', '/pos', '/payroll', '/clients']) assert.ok(candidates[0].body.includes(route));
  assert.equal(candidates[1].title, '[BUG] QA: /finance renders in Thai (HTTP 5xx response)');
});

test('real browser assertions group by the received failure instead of assertion prose', () => {
  for (const [failure, category] of [
    ['Browser console error', 'console error'],
    ['Browser page error', 'pageerror'],
    ['HTTP 503 response', 'HTTP 5xx response'],
  ]) {
    const message = `Error: Browser runtime must be healthy\n\nExpected: []\nReceived: [${JSON.stringify(failure)}]`;
    assert.ok(message);
    const [candidate] = collectCandidates(report(failed('/dashboard renders in Thai at 1280px', [
      { status: 'failed', errors: [{ message }] },
    ])), env);
    assert.equal(candidate.title, `[BUG] QA: /dashboard renders in Thai (${category})`);
  }
});

test('aggregate publication creates one issue with all observed platforms', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'qa-aggregate-'));
  const calls = [];
  try {
    for (const QA_OS of ['windows', 'macos']) {
      await writeFile(join(dir, `${QA_OS}.json`), JSON.stringify(collectCandidates(
        report(failed('/dashboard renders in Thai at 1280px')), { ...env, QA_OS })));
    }
    const result = await reportIssues({ env: { ...env, QA_OS: undefined, QA_CANDIDATES_DIR: dir }, log: quiet,
      fetchImpl: async (url, options) => { calls.push({ url, ...options }); return response([]); },
    });
    assert.deepEqual(result, { created: 1, commented: 0, capped: 0 });
    assert.equal(calls.length, 2);
    const issue = JSON.parse(calls[1].body);
    assert.ok(issue.labels.includes('os:windows'));
    assert.ok(issue.labels.includes('os:macos'));
  } finally { await rm(dir, { recursive: true, force: true }); }
});

test('aggregate publication refuses missing and malformed candidate artifacts', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'qa-aggregate-'));
  const options = { env: { ...env, QA_CANDIDATES_DIR: dir }, log: quiet,
    fetchImpl: () => assert.fail('invalid aggregate made a request') };
  try {
    await assert.rejects(reportIssues(options), /candidates are missing/);
    await writeFile(join(dir, 'linux.json'), JSON.stringify([{ title: 'Incomplete' }]));
    await assert.rejects(reportIssues(options), /Invalid sanitized QA candidate/);
    assert.throws(() => mergeCandidates([{}]), /Invalid sanitized QA candidates/);
  } finally { await rm(dir, { recursive: true, force: true }); }
});

test('a reopened lifecycle regression receives a comment instead of a duplicate on a newer tag', async () => {
  const calls = [];
  const result = await reportIssues({ env: { ...env, QA_STAGE: 'health' }, log: quiet,
    fetchImpl: async (url, options) => {
      calls.push({ url, ...options });
      return response(options.method === 'GET' ? [{ title: '[BUG] linux: install/launch of boombignose-v1.0.0 failed', state: 'open', number: 42 }] : {});
    },
  });
  assert.equal(result.created, 0);
  assert.equal(result.commented, 1);
  assert.ok(calls.at(-1).url.endsWith('/issues/42/comments'));
});

test('verification failure still reports new failures and comments on known closed issues without reopening', async () => {
  const calls = [];
  const result = await reportIssues({ env: { ...env, QA_CHECK_CLOSED: '1' },
    report: report(failed('Closed failure'), failed('New failure')), log: quiet,
    fetchImpl: async (url, options) => {
      calls.push({ url, ...options });
      return response(options.method === 'GET' ? [{ title: '[BUG] QA: Closed failure (assertion failure)', state: 'closed', number: 42, labels: [{ name: 'qa-auto' }] }] : {});
    },
  });
  assert.equal(result.created, 1);
  assert.equal(result.commented, 1);
  assert.match(calls[0].url, /state=all/);
  assert.ok(calls.some(call => call.url.endsWith('/issues/42/comments') && /Review this failure/.test(JSON.parse(call.body).body)));
  assert.equal(calls.filter(call => call.method === 'PATCH').length, 0);
});

test('a grouped issue retains newly observed platforms across runs without replacing its status', async () => {
  for (const state of ['open', 'closed']) {
    const calls = [];
    const result = await reportIssues({ env: { ...env, QA_OS: 'windows', QA_CHECK_CLOSED: '1' },
      report: report(failed('Cross-platform failure')), log: quiet,
      fetchImpl: async (url, options) => {
        calls.push({ url, ...options });
        return response(options.method === 'GET' ? [{ number: 42, state,
          title: '[BUG] QA: Cross-platform failure (assertion failure)',
          labels: [{ name: 'qa-auto' }, { name: 'os:linux' }, { name: 'status:in-progress' }] }] : {});
      },
    });
    assert.equal(result.created, 0);
    assert.equal(result.commented, 1);
    const labelWrite = calls.find(call => call.url.endsWith('/issues/42/labels'));
    assert.deepEqual(JSON.parse(labelWrite.body).labels, ['os:windows']);
  }
});

const successEnv = { ...env, QA_FAILURE: '0', QA_SUCCESS: '1' };
const passed = title => ({
  title, tests: [{ expectedStatus: 'passed', status: 'expected', results: [{ status: 'passed' }] }],
});
const openQa = (title, number = 42) => ({
  title: `[BUG] linux: ${title}`, number, state: 'open', labels: [{ name: 'qa-auto' }, { name: 'os:linux' }],
});

test('successful scheduled rechecks comment only on exact open QA titles for the same OS', async () => {
  const calls = [];
  const result = await reportIssues({
    env: { ...successEnv, QA_CHECK_CLOSED: '1' }, report: report(passed('Recovered')), log: quiet,
    fetchImpl: async (url, options) => {
      calls.push({ url, ...options });
      if (url.includes('/issues?')) return response([
        openQa('Recovered'), openQa('Recovered extended', 43),
        { ...openQa('Removed', 44) },
        { ...openQa('Recovered', 45), labels: [{ name: 'os:linux' }] },
        { ...openQa('Recovered', 46), labels: [{ name: 'qa-auto' }, { name: 'os:windows' }] },
        { ...openQa('Recovered', 47), state: 'closed' },
        { ...openQa('Recovered', 48), pull_request: {} },
      ]);
      return response([]);
    },
  });
  assert.deepEqual(result, { created: 0, commented: 1, capped: 0 });
  const writes = calls.filter(call => call.method !== 'GET');
  assert.equal(writes.length, 1);
  assert.ok(writes[0].url.endsWith('/issues/42/comments'));
  const body = JSON.parse(writes[0].body).body;
  assert.match(body, /boombignose-v1\.2\.3/);
  assert.match(body, /https:\/\/github.com\/example\/repo\/actions\/runs\/123/);
  assert.match(body, /no longer reproduced in this run/);
});

test('recovery requires executed passing results in every project and duplicate title', async () => {
  for (const fixture of [
    null, {}, { suites: [] }, { suites: [null] }, { suites: [{ specs: {} }] },
    { ...report(passed('Recovered')), errors: [{ message: 'setup failed' }] },
    report(passed('Recovered'), failed('Recovered')),
    report({ title: 'Recovered', tests: [] }),
    ...['skipped', 'failed', 'interrupted', 'timedOut', undefined].map(status => {
      const spec = passed('Recovered');
      spec.tests.push({ expectedStatus: 'passed', status: 'expected', results: status ? [{ status }] : [] });
      return report(spec);
    }),
    report({ title: 'Recovered', tests: [{ expectedStatus: 'failed', status: 'unexpected', results: [{ status: 'passed' }] }] }),
  ]) {
    const writes = [];
    await reportIssues({
      env: successEnv, report: fixture, log: quiet,
      fetchImpl: async (url, options) => {
        if (options.method !== 'GET') writes.push(url);
        return response(url.includes('/issues?') ? [openQa('Recovered')] : []);
      },
    });
    assert.deepEqual(writes, [], JSON.stringify(fixture));
  }
});

test('recovery comments are deduplicated per release across comment pages', async () => {
  const writes = [];
  await reportIssues({
    env: successEnv, report: report(passed('Recovered')), log: quiet,
    fetchImpl: async (url, options) => {
      if (options.method !== 'GET') writes.push(url);
      if (url.includes('/issues?')) return response([openQa('Recovered')]);
      if (url.endsWith('page=1')) return response([{ body: 'Earlier triage' }], '<https://api.github.com/next>; rel="next"');
      return response([{ body: '<!-- qa-recovery:linux:boombignose-v1.2.3 -->' }]);
    },
  });
  assert.deepEqual(writes, []);
});

test('manual rechecks use full nested titles and keep recovery evidence specific to the tested release', async () => {
  const spec = passed('Recovered');
  spec.tests[0].status = 'flaky';
  spec.tests[0].results.unshift({ status: 'failed' });
  const writes = [];
  await reportIssues({
    env: { ...successEnv, GITHUB_EVENT_NAME: 'workflow_dispatch', QA_TAG: 'boombignose-v1.0.0' },
    report: { suites: [{ title: 'smoke.spec.ts', file: 'smoke.spec.ts', suites: [{ title: 'Invoices', specs: [spec] }] }] },
    log: quiet,
    fetchImpl: async (url, options) => {
      if (options.method === 'POST') writes.push(JSON.parse(options.body).body);
      if (url.includes('/issues?')) return response([openQa('Invoices › Recovered')]);
      return response([{ body: '<!-- qa-recovery:linux:boombignose-v1.2.3 -->' }]);
    },
  });
  assert.equal(writes.length, 1);
  assert.match(writes[0], /Release: boombignose-v1\.0\.0/);
  assert.match(writes[0], /issue remains open for triage/);
});

test('recovery fails safely on invalid comment responses or a failed comment write', async () => {
  for (const comments of [
    response({}),
    { ok: true, json: async () => { throw new Error('private runtime text'); } },
    { ok: false, status: 403 },
  ]) {
    await assert.rejects(reportIssues({
      env: successEnv, report: report(passed('Recovered')), log: quiet,
      fetchImpl: async url => url.includes('/issues?') ? response([openQa('Recovered')]) : comments,
    }), error => /GitHub API/.test(error.message) && !error.message.includes('private runtime text'));
  }
  await assert.rejects(reportIssues({
    env: successEnv, report: report(passed('Recovered')), log: quiet,
    fetchImpl: async (url, options) => {
      if (url.includes('/issues?')) return response([openQa('Recovered')]);
      return options.method === 'POST' ? { ok: false, status: 403 } : response([]);
    },
  }), /HTTP 403/);
});

test('successful rechecks preserve publication guards and need a valid release', async () => {
  for (const override of [
    { GITHUB_EVENT_NAME: 'pull_request' }, { GITHUB_EVENT_NAME: 'push' },
    { GITHUB_REF: 'refs/heads/feature' }, { QA_STAGE: 'health' },
    { QA_FAILURE: '1' }, { QA_TAG: 'invalid release' }, { QA_TAG: undefined },
  ]) {
    await reportIssues({
      env: { ...successEnv, ...override }, report: report(passed('Recovered')), log: quiet,
      fetchImpl: () => assert.fail('invalid recovery made a request'),
    });
  }
  const result = await reportIssues({
    env: { ...successEnv, QA_DRY_RUN: '1', GITHUB_TOKEN: '' }, report: report(passed('Recovered')), log: quiet,
    fetchImpl: () => assert.fail('dry run made a request'),
  });
  assert.equal(result.dryRun, true);
});

test('sanitized recovery artifacts round-trip through the single matrix publisher', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'qa-recovery-'));
  const calls = [];
  try {
    const candidatesDir = join(dir, 'candidates');
    const recoveriesDir = join(dir, 'recoveries');
    await mkdir(candidatesDir);
    await mkdir(recoveriesDir);
    for (const QA_OS of ['linux', 'windows']) {
      const output = [];
      await reportIssues({
        env: { ...successEnv, QA_OS, QA_DRY_RUN: '1', QA_RECOVERY_PATH: join(recoveriesDir, `${QA_OS}.json`) },
        report: report(passed('/dashboard renders in Thai at 1280px'), passed('/dashboard renders in Thai at 390px')),
        log: line => output.push(line), fetchImpl: () => assert.fail('dry run made a request'),
      });
      const evidence = JSON.parse(await readFile(join(recoveriesDir, `${QA_OS}.json`), 'utf8'));
      evidence[0].number = 999;
      await writeFile(join(recoveriesDir, `${QA_OS}.json`), JSON.stringify(evidence));
      await writeFile(join(candidatesDir, `${QA_OS}.json`), output[0]);
    }
    const title = '[BUG] QA: /dashboard renders in Thai (console error)';
    const result = await reportIssues({
      env: { ...env, QA_OS: undefined, QA_CANDIDATES_DIR: candidatesDir, QA_RECOVERIES_DIR: recoveriesDir }, log: quiet,
      fetchImpl: async (url, options) => {
        calls.push({ url, ...options });
        return response(url.includes('/issues?') ? [{ ...openQa('unused'), title }] : []);
      },
    });
    assert.deepEqual(result, { created: 0, commented: 1, capped: 0 });
    const writes = calls.filter(call => call.method === 'POST');
    assert.equal(writes.length, 1);
    assert.ok(writes[0].url.endsWith('/issues/42/comments'));
    assert.match(JSON.parse(writes[0].body).body, /Platform: linux/);
  } finally { await rm(dir, { recursive: true, force: true }); }
});

test('grouped route recovery requires all viewport and mode observations to pass', async () => {
  const writes = [];
  await reportIssues({
    env: successEnv, log: quiet,
    report: report(passed('/dashboard renders in Thai at 1280px in 2d'), failed('/dashboard renders in Thai at 390px in 3d')),
    fetchImpl: async (url, options) => {
      if (options.method === 'POST') writes.push(url);
      return response([{ ...openQa('unused'), title: '[BUG] QA: /dashboard renders in Thai (console error)' }]);
    },
  });
  assert.deepEqual(writes, []);
});

test('the matrix publisher rejects malformed recovery artifacts before GitHub access', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'qa-recovery-'));
  try {
    for (const record of [{}, [{ os: 'unknown', tag: env.QA_TAG, titles: [] }], [{ os: 'linux', tag: env.QA_TAG, titles: [null] }]]) {
      await writeFile(join(dir, 'linux.json'), JSON.stringify(record));
      await assert.rejects(reportIssues({
        env: { ...env, QA_RECOVERIES_DIR: dir }, candidates: [], log: quiet,
        fetchImpl: () => assert.fail('invalid evidence made a request'),
      }), /Invalid sanitized QA recovery evidence/);
    }
  } finally { await rm(dir, { recursive: true, force: true }); }
});
