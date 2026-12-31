import { readFile, readdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';

const lifecycleStages = new Set(['install', 'launch', 'health']);
const stages = new Set([...lifecycleStages, 'seed', 'tests', 'dependencies']);
const failedStatuses = new Set(['failed', 'timedOut', 'interrupted']);
const issueKey = title => title.replace(/^(\[BUG\] (?:windows|macos|linux): install\/launch of )boombignose-v\d[\w.+-]{0,100}( failed)$/, '$1<release>$2');

function diagnostic(errors) {
  const text = errors.map(error => error?.message ?? '').join('\n').toLowerCase();
  if (/\b5\d\d\b/.test(text)) return 'HTTP 5xx response';
  if (/pageerror|page error|uncaught/.test(text)) return 'pageerror';
  if (/console/.test(text)) return 'console error';
  if (/overflow/.test(text)) return 'heading overflow';
  if (/timeout|timed out/.test(text)) return 'timeout';
  return 'assertion failure';
}

function area(file = '') {
  return ['database', 'backend', 'desktop', 'mobile'].find(name =>
    new RegExp(`(^|[/\\\\._-])${name}([/\\\\._-]|$)`).test(file.toLowerCase()),
  ) ?? 'frontend';
}

function runLink(env) {
  if (!env.GITHUB_REPOSITORY || !env.GITHUB_RUN_ID) return 'Unavailable in local dry run';
  if (!/^[\w.-]+\/[\w.-]+$/.test(env.GITHUB_REPOSITORY) || !/^\d+$/.test(env.GITHUB_RUN_ID)) {
    throw new Error('Invalid GitHub run metadata');
  }
  const server = env.GITHUB_SERVER_URL ?? 'https://github.com';
  if (server !== 'https://github.com') throw new Error('Expected public GitHub server');
  return `${server}/${env.GITHUB_REPOSITORY}/actions/runs/${env.GITHUB_RUN_ID}`;
}

export const normalizeCheck = title => title.replace(/ at \d+px(?: in (?:2d|3d))?$/, '');

export function browserIssue(title, errors) {
  const ambiguousMain = errors.some(error => /strict mode violation: locator\(['"]main['"]\) resolved/.test(error?.message ?? ''));
  const navigationMismatch = errors.some(error => /Main page response must succeed|Published navigation route must succeed/.test(error?.message ?? ''))
    && diagnostic(errors) !== 'HTTP 5xx response';
  const shared = ambiguousMain ? 'ambiguous main landmark' : navigationMismatch ? 'published navigation contract' : null;
  const category = shared ?? diagnostic(errors);
  return { title: `[BUG] QA: ${shared ?? `${normalizeCheck(title)} (${category})`}`, category };
}

export function collectCandidates(report, env) {
  if (!['windows', 'macos', 'linux'].includes(env.QA_OS)) throw new Error('QA_OS must be windows, macos, or linux');
  const stage = env.QA_STAGE || 'tests';
  if (!stages.has(stage)) throw new Error('Invalid QA_STAGE');
  const run = runLink(env);
  const tag = /^boombignose-v\d[\w.+-]{0,100}$/.test(env.QA_TAG ?? '') ? env.QA_TAG : 'unknown release';
  const candidates = new Map();
  const add = (title, issueArea, category, priority = 'p2', observation) => {
    const candidate = {
      title,
      labels: ['bug', 'qa-auto', 'status:triage', `os:${env.QA_OS}`, 'needs-repro', `area:${issueArea}`, `priority:${priority}`],
      body: `Automated cross-OS QA failure.\n\nRun: ${run}\nPlatform: ${env.QA_OS}\nRelease: ${tag}\nStage: ${stage}\nDiagnostic: ${category}.\n\nReproduce using the same QA workflow and fake seed data. Inspect the run's scrubbed QA artifacts for details. Raw errors are omitted to protect secrets and customer data.`,
    };
    const previous = candidates.get(title);
    if (observation) candidate.body += `\n\nObserved checks:\n- ${observation}`;
    candidates.set(title, previous ? {
      ...previous,
      labels: [...new Set([...previous.labels, ...candidate.labels])],
      body: observation ? `${previous.body}\n- ${observation}` : previous.body,
    } : candidate);
  };
  if (lifecycleStages.has(stage)) {
    add(`[BUG] ${env.QA_OS}: install/launch of ${tag} failed`, 'desktop', `${stage} failure`, 'p1');
    return [...candidates.values()];
  }
  if (stage !== 'tests') {
    add(`[BUG] ${env.QA_OS}: QA ${stage} failed`, stage === 'seed' ? 'database' : 'frontend', 'setup failure');
    return [...candidates.values()];
  }
  const visit = (suite, parents = [], file = '', depth = 0) => {
    const titles = suite.title && !(depth === 0 && suite.file) ? [...parents, suite.title] : parents;
    file = suite.file || file;
    for (const spec of suite.specs ?? []) {
      const failures = (spec.tests ?? []).filter(test => {
        const last = test.results?.at(-1);
        return last && failedStatuses.has(last.status) && test.status !== 'expected'
          && last.status !== test.expectedStatus;
      });
      if (!failures.length) continue;
      const title = [...titles, spec.title].filter(Boolean).join(' › ');
      if (!title) continue;
      const errors = failures.flatMap(test => {
        const result = test.results.at(-1);
        return result.errors ?? [result.error];
      });
      const grouped = browserIssue(title, errors);
      add(grouped.title, area(spec.file || file), grouped.category, 'p2', title);
    }
    for (const child of suite.suites ?? []) visit(child, titles, file, depth + 1);
  };
  try {
    if (Array.isArray(report?.suites)) for (const suite of report.suites) visit(suite);
  } catch {
    add(`[BUG] ${env.QA_OS}: QA tests/report failed`, 'frontend', 'invalid test report structure');
  }
  if (report?.errors?.length) add(`[BUG] ${env.QA_OS}: QA tests setup failed`, 'frontend', 'setup failure');
  if (!candidates.size) {
    add(`[BUG] ${env.QA_OS}: QA tests/report failed`, 'frontend', 'report unavailable or failure outside a completed test');
  }
  return [...candidates.values()];
}

export function mergeCandidates(groups) {
  const merged = new Map();
  for (const candidates of groups) {
    if (!Array.isArray(candidates)) throw new Error('Invalid sanitized QA candidates');
    for (const candidate of candidates) {
      if (!candidate || typeof candidate.title !== 'string' || typeof candidate.body !== 'string'
        || !Array.isArray(candidate.labels) || !candidate.labels.every(label => typeof label === 'string')) {
        throw new Error('Invalid sanitized QA candidate');
      }
      const previous = merged.get(candidate.title);
      merged.set(candidate.title, previous ? {
        title: candidate.title,
        labels: [...new Set([...previous.labels, ...candidate.labels])],
        body: previous.body === candidate.body ? previous.body : `${previous.body}\n\n${candidate.body}`,
      } : { title: candidate.title, labels: [...candidate.labels], body: candidate.body });
    }
  }
  return [...merged.values()];
}

/** Append a sanitized server log to install/launch/health reports. The log must already be scrubbed. */
export function attachSafeDiagnostic(candidates, stage, safeLog) {
  const text = typeof safeLog === "string" ? safeLog.trim() : ""
  if (!text || !lifecycleStages.has(stage)) return candidates
  const block = `Safe diagnostic (secrets removed):\n${text}`
  return candidates.map((candidate) => ({ ...candidate, body: `${candidate.body}\n\n${block}` }))
}

function passedTitles(report, os) {
  if (!Array.isArray(report?.suites) || report.errors?.length) return new Set();
  const observed = new Map();
  const visit = (suite, parents = [], depth = 0) => {
    const titles = suite.title && !(depth === 0 && suite.file) ? [...parents, suite.title] : parents;
    for (const spec of suite.specs ?? []) {
      const title = [...titles, spec.title].filter(Boolean).join(' › ');
      const normalized = normalizeCheck(title);
      const passed = spec.tests?.length > 0 && spec.tests.every(test =>
        test.expectedStatus === 'passed' && ['expected', 'flaky'].includes(test.status)
        && test.results?.at(-1)?.status === 'passed');
      const keys = [`[BUG] ${os}: ${title}`, ...[
        'HTTP 5xx response', 'pageerror', 'console error', 'heading overflow', 'timeout', 'assertion failure',
      ].map(category => `[BUG] QA: ${normalized} (${category})`)];
      for (const key of keys) observed.set(key, passed && observed.get(key) !== false);
    }
    for (const child of suite.suites ?? []) visit(child, titles, depth + 1);
  };
  try {
    for (const suite of report.suites) visit(suite);
  } catch {
    return new Set();
  }
  return new Set([...observed].filter(([, passed]) => passed).map(([title]) => title));
}

export async function reportIssues({ env = process.env, report, candidates, fetchImpl = fetch, log = console.log } = {}) {
  const success = env.QA_SUCCESS === '1';
  const dryRun = env.QA_DRY_RUN === '1';
  if (!dryRun && ((success ? env.QA_FAILURE === '1' || (env.QA_STAGE || 'tests') !== 'tests'
    || !/^boombignose-v\d[\w.+-]{0,100}$/.test(env.QA_TAG ?? '') : env.QA_FAILURE !== '1') || !['schedule', 'workflow_dispatch'].includes(env.GITHUB_EVENT_NAME)
    || env.GITHUB_REF !== 'refs/heads/main')) {
    log('QA issue reporting skipped by publication guard.');
    return { skipped: true, created: 0, commented: 0, capped: 0 };
  }
  if (candidates === undefined && env.QA_CANDIDATES_DIR) {
    const files = (await readdir(env.QA_CANDIDATES_DIR)).filter(name => name.endsWith('.json')).sort();
    if (!files.length) throw new Error('Sanitized QA candidates are missing');
    candidates = mergeCandidates(await Promise.all(files.map(async name =>
      JSON.parse(await readFile(join(env.QA_CANDIDATES_DIR, name), 'utf8')))));
  }
  if (candidates === undefined && report === undefined && (env.QA_STAGE || 'tests') === 'tests') {
    try {
      report = JSON.parse(await readFile(env.QA_REPORT_PATH || 'qa-results.json', 'utf8'));
    } catch {
      report = null;
    }
  }
  try {
    candidates = success ? [] : candidates === undefined ? collectCandidates(report, env) : mergeCandidates([candidates]);
  } catch {
    throw new Error('Invalid QA report or configuration; inspect QA_OS, QA_STAGE, and GitHub run metadata.');
  }
  let safeLog = "";
  try {
    safeLog = await readFile("qa-logs/server.log", "utf8");
  } catch { /* Health may have failed before a log existed. */ }
  candidates = attachSafeDiagnostic(candidates, env.QA_STAGE || "tests", safeLog);
  const recoveries = [];
  if (success && ['windows', 'macos', 'linux'].includes(env.QA_OS)
    && /^boombignose-v\d[\w.+-]{0,100}$/.test(env.QA_TAG ?? '')) {
    recoveries.push({ os: env.QA_OS, tag: env.QA_TAG, titles: [...passedTitles(report, env.QA_OS)] });
  }
  if (dryRun && env.QA_RECOVERY_PATH) {
    await writeFile(env.QA_RECOVERY_PATH, JSON.stringify(recoveries));
  }
  if (env.QA_RECOVERIES_DIR) {
    for (const name of (await readdir(env.QA_RECOVERIES_DIR)).filter(name => name.endsWith('.json')).sort()) {
      const records = JSON.parse(await readFile(join(env.QA_RECOVERIES_DIR, name), 'utf8'));
      if (!Array.isArray(records) || records.some(record => !['windows', 'macos', 'linux'].includes(record?.os)
        || !/^boombignose-v\d[\w.+-]{0,100}$/.test(record?.tag ?? '')
        || !Array.isArray(record.titles) || !record.titles.every(title => typeof title === 'string'))) {
        throw new Error('Invalid sanitized QA recovery evidence');
      }
      recoveries.push(...records);
    }
  }
  if (dryRun) {
    log(JSON.stringify(candidates, null, 2));
    return { dryRun: true, candidates };
  }
  if (!env.GITHUB_TOKEN) throw new Error('GITHUB_TOKEN is required for QA issue reporting');
  if (!/^[\w.-]+\/[\w.-]+$/.test(env.GITHUB_REPOSITORY ?? '')) throw new Error('GITHUB_REPOSITORY is required');
  if (!/^\d+$/.test(env.GITHUB_RUN_ID ?? '')) throw new Error('GITHUB_RUN_ID is required');
  const base = `https://api.github.com/repos/${env.GITHUB_REPOSITORY}`;
  const request = async (path, data) => {
    let response;
    try {
      response = await fetchImpl(`${base}${path}`, {
        method: data ? 'POST' : 'GET',
        headers: {
          Accept: 'application/vnd.github+json',
          Authorization: `Bearer ${env.GITHUB_TOKEN}`,
          'X-GitHub-Api-Version': '2022-11-28',
          ...(data ? { 'Content-Type': 'application/json' } : {}),
        },
        ...(data ? { body: JSON.stringify(data) } : {}),
        signal: AbortSignal.timeout(30_000),
      });
    } catch {
      throw new Error('GitHub API request failed (network error)');
    }
    if (!response.ok) throw new Error(`GitHub API request failed (HTTP ${response.status})`);
    return response;
  };
  const existing = new Map();
  const recoveredIssues = new Map();
  const closed = new Map();
  const checkClosed = env.QA_CHECK_CLOSED === '1';
  for (let page = 1; ; page++) {
    const response = await request(`/issues?state=${checkClosed ? 'all' : 'open'}&per_page=100&page=${page}`);
    let issues;
    try {
      issues = await response.json();
    } catch {
      throw new Error('GitHub API returned an invalid issue list');
    }
    if (!Array.isArray(issues)) throw new Error('GitHub API returned an invalid issue list');
    for (const issue of issues) {
      if (!issue.pull_request && issue.state === 'open' && Number.isSafeInteger(issue.number)) {
        existing.set(issueKey(issue.title), issue);
        for (const record of recoveries) {
          if (record.titles.includes(issue.title) && ['qa-auto', `os:${record.os}`].every(label =>
            issue.labels?.some(item => item.name === label))) {
            recoveredIssues.set(`${issue.number}:${record.os}:${record.tag}`, { number: issue.number, os: record.os, tag: record.tag });
          }
        }
      } else if (checkClosed && !issue.pull_request && issue.state === 'closed'
        && Number.isSafeInteger(issue.number) && issue.labels?.some(label => label.name === 'qa-auto')) {
        closed.set(issueKey(issue.title), issue);
      }
    }
    if (!issues.length || (!/rel="next"/.test(response.headers.get('link') ?? '') && issues.length < 100)) break;
  }
  const result = { created: 0, commented: 0, capped: 0 };
  for (const candidate of candidates) {
    const matched = existing.get(issueKey(candidate.title)) ?? closed.get(issueKey(candidate.title));
    const number = matched?.number;
    if (number) {
      if (matched.labels?.some(label => label.name === 'qa-auto')) {
        const platforms = candidate.labels.filter(label => /^os:(windows|macos|linux|ios)$/.test(label)
          && !matched.labels.some(current => current.name === label));
        if (platforms.length) await request(`/issues/${number}/labels`, { labels: platforms });
      }
      const pending = !existing.has(issueKey(candidate.title));
      await request(`/issues/${number}/comments`, { body: pending
        ? `This closed issue still needs release verification. Review this failure and its release before reopening.\n\n${candidate.body}` : candidate.body });
      result.commented++;
    } else if (result.created < 10) {
      await request('/issues', candidate);
      result.created++;
    } else {
      result.capped++;
    }
  }
  for (const { number, os, tag } of recoveredIssues.values()) {
    const marker = `<!-- qa-recovery:${os}:${tag} -->`;
    let alreadyReported = false;
    for (let page = 1; ; page++) {
      const response = await request(`/issues/${number}/comments?per_page=100&page=${page}`);
      let comments;
      try {
        comments = await response.json();
      } catch {
        throw new Error('GitHub API returned an invalid comment list');
      }
      if (!Array.isArray(comments)) throw new Error('GitHub API returned an invalid comment list');
      alreadyReported = comments.some(comment => comment.body?.includes(marker));
      if (alreadyReported || (!/rel="next"/.test(response.headers.get('link') ?? '') && comments.length < 100)) break;
    }
    if (alreadyReported) continue;
    await request(`/issues/${number}/comments`, {
      body: `${marker}\nAutomated QA recheck.\n\nPlatform: ${os}\nRelease: ${tag}\nRun: ${runLink(env)}\n\nThis exact-title test passed in all observed projects and is no longer reproduced in this run. The issue remains open for triage.`,
    });
    result.commented++;
  }
  log(`QA issues: ${result.created} created, ${result.commented} commented, ${result.capped} capped.`);
  return result;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  reportIssues().catch(() => {
    console.error('QA issue reporting failed. Check reporter configuration, report structure, and GitHub API access. Raw diagnostics are suppressed.');
    process.exitCode = 1;
  });
}
