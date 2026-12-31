import { readFile } from 'node:fs/promises';
import { pathToFileURL } from 'node:url';
import { github, list, publicationAllowed, setStatus } from './operations.mjs';
import { browserIssue, normalizeCheck } from './report-issues.mjs';

export function verificationPlan(report, env, release, issues) {
  if (!['windows', 'macos', 'linux'].includes(env.QA_OS)
    || !/^boombignose-v\d[\w.+-]{0,100}$/.test(env.QA_TAG ?? '')
    || release.tag_name !== env.QA_TAG || release.draft || !Number.isFinite(Date.parse(release.published_at))) {
    throw new Error('Invalid release verification metadata');
  }
  const results = new Map();
  const regressions = new Set();
  const addResult = (key, outcome) => {
    const previous = results.get(key);
    results.set(key, outcome === 'regression' || previous === 'regression' ? 'regression'
      : outcome === 'verified' && (!previous || previous === 'verified') ? 'verified' : 'pending');
  };
  const visit = (suite, parents = [], depth = 0) => {
    const titles = suite.title && !(depth === 0 && suite.file) ? [...parents, suite.title] : parents;
    for (const spec of suite.specs ?? []) {
      const title = [...titles, spec.title].filter(Boolean).join(' › ');
      const tests = spec.tests ?? [];
      const failures = tests.filter(test => test.expectedStatus === 'passed'
        && ['failed', 'timedOut', 'interrupted'].includes(test.results?.at(-1)?.status));
      const failed = failures.length > 0;
      const passed = tests.length > 0 && tests.every(test => test.expectedStatus === 'passed'
        && test.results?.at(-1)?.status === 'passed' && ['expected', 'flaky'].includes(test.status));
      const outcome = failed ? 'regression' : passed ? 'verified' : 'pending';
      addResult(`[BUG] ${env.QA_OS}: ${title}`, outcome);
      addResult(`[BUG] QA: ${normalizeCheck(title)}`, outcome);
      if (failed) regressions.add(browserIssue(title, failures.flatMap(test => {
        const result = test.results.at(-1);
        return result.errors ?? [result.error];
      })).title);
    }
    for (const child of suite.suites ?? []) visit(child, titles, depth + 1);
  };
  try {
    for (const suite of report?.suites ?? []) visit(suite);
  } catch {
    results.clear();
    regressions.clear();
  }
  const plan = [];
  for (const issue of issues) {
    const labels = issue.labels.map(label => typeof label === 'string' ? label : label.name);
    if (issue.pull_request || issue.state !== 'closed' || !labels.includes('qa-auto')
      || !labels.includes(`os:${env.QA_OS}`)
      || (!issue.title.startsWith(`[BUG] ${env.QA_OS}: `) && !issue.title.startsWith('[BUG] QA: '))
      || !(Date.parse(release.published_at) > Date.parse(issue.closed_at))) continue;
    const normalized = issue.title.replace(/ \((?:HTTP 5xx response|pageerror|console error|heading overflow|timeout|assertion failure)\)$/, '');
    const groupedResult = normalized !== issue.title ? results.get(normalized) : undefined;
    const observed = (issue.verificationBodies ?? [issue.body ?? '']).flatMap(body =>
      body.split('Automated cross-OS QA failure.').filter(section => section.includes(`Platform: ${env.QA_OS}\n`))
        .flatMap(section => (section.match(/\nObserved checks:\n((?:- [^\n]+\n?)+)/)?.[1] ?? '')
          .split('\n').filter(line => line.startsWith('- ')).map(line => line.slice(2))))
      .filter(title => `[BUG] QA: ${normalizeCheck(title)}` === normalized);
    const covered = observed.length > 0 && observed.every(title => results.get(`[BUG] ${env.QA_OS}: ${title}`) === 'verified');
    let outcome = regressions.has(issue.title) ? 'regression' : results.get(issue.title)
      ?? (groupedResult === 'verified' && covered ? 'verified' : 'pending');
    if (/^\[BUG\] (windows|macos|linux): install\/launch of boombignose-v[\w.+-]+ failed$/.test(issue.title)) {
      outcome = env.QA_TESTS_OUTCOME === 'success' ? 'verified'
        : ['install', 'launch', 'health'].includes(env.QA_STAGE) ? 'regression' : 'pending';
    }
    if (outcome === 'verified' && (report?.errors?.length || env.QA_TESTS_OUTCOME !== 'success')) outcome = 'pending';
    plan.push({ number: issue.number, closedAt: issue.closed_at, outcome });
  }
  return plan;
}

export async function verifyClosures({ request, env, report, apply = false }) {
  if (apply && !publicationAllowed(env)) throw new Error('Publication guard refused verification.');
  if (!/^[\w.-]+\/[\w.-]+$/.test(env.GITHUB_REPOSITORY ?? '') || !/^\d+$/.test(env.GITHUB_RUN_ID ?? '')) {
    throw new Error('Invalid run evidence metadata');
  }
  const release = await request(`/releases/tags/${encodeURIComponent(env.QA_TAG ?? '')}`);
  const issues = await list(request, '/issues?state=closed&labels=qa-auto');
  const evidence = new Map();
  for (const issue of issues) {
    if (!verificationPlan(report, env, release, [issue]).length) continue;
    const comments = await list(request, `/issues/${issue.number}/comments`);
    evidence.set(issue.number, comments);
    issue.verificationBodies = [issue.body ?? '', ...comments.map(comment => comment.body ?? '')];
  }
  const plan = verificationPlan(report, env, release, issues);
  if (!apply) return plan;
  const run = `https://github.com/${env.GITHUB_REPOSITORY}/actions/runs/${env.GITHUB_RUN_ID}`;
  for (const item of plan) {
    const issue = await request(`/issues/${item.number}`);
    if (issue.state !== 'closed' || issue.closed_at !== item.closedAt) continue;
    const marker = `<!-- qa-verification:${env.QA_OS}:${env.QA_TAG}:${item.closedAt}:${item.outcome} -->`;
    const comments = evidence.get(item.number);
    if (!comments.some(comment => comment.body?.includes(marker))) {
      const message = {
        verified: 'The matching installed-release check passed. This verifies only the check named by this issue.',
        regression: 'The matching installed-release check failed again. Reopening for triage.',
        pending: 'No complete matching installed-release check is available. Manual reproduction on this release is pending. Missing or skipped coverage is not a pass.',
      }[item.outcome];
      await request(`/issues/${item.number}/comments`, { body: `${marker}\nRelease \`${env.QA_TAG}\`, platform ${env.QA_OS}. ${message}\n\nEvidence: ${run}` });
    }
    if (item.outcome === 'regression') {
      await request(`/issues/${item.number}`, { state: 'open' }, 'PATCH');
      await setStatus(request, item.number, 'status:triage');
    }
  }
  return plan;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  Promise.resolve().then(async () => {
    if (!publicationAllowed(process.env)) throw new Error('Publication guard refused verification.');
    let report = null;
    try { report = JSON.parse(await readFile(process.env.QA_REPORT_PATH || 'qa-results.json', 'utf8')); } catch {}
    return verifyClosures({ request: github(), env: process.env, report, apply: process.argv.includes('--apply') });
  }).then(plan => console.log(JSON.stringify(plan))).catch(() => {
    console.error('Release verification failed. Inspect metadata, coverage, and GitHub access.');
    process.exitCode = 1;
  });
}
