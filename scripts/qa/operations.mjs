import { execFileSync } from 'node:child_process';
import { pathToFileURL } from 'node:url';

const statuses = ['status:in-progress', 'status:blocked', 'status:needs-owner',
  'status:waiting-reporter', 'status:ready-to-fix', 'status:triage'];
const names = issue => issue.labels.map(label => typeof label === 'string' ? label : label.name);

export function github(env = process.env) {
  if (!/^[\w.-]+\/[\w.-]+$/.test(env.GITHUB_REPOSITORY ?? '')) throw new Error('Invalid repository');
  return async (path, data, method = data ? 'POST' : 'GET') => {
    const args = ['api', `repos/${env.GITHUB_REPOSITORY}${path}`, '--method', method];
    if (data) args.push('--input', '-');
    try {
      const result = execFileSync('gh', args, { encoding: 'utf8',
        input: data ? JSON.stringify(data) : undefined, stdio: ['pipe', 'pipe', 'pipe'], timeout: 30_000, env });
      return result.trim() ? JSON.parse(result) : null;
    } catch {
      throw new Error('GitHub request failed; inspect repository permissions and workflow configuration.');
    }
  };
}

export async function list(request, path) {
  const items = [];
  for (let page = 1; ; page++) {
    const batch = await request(`${path}${path.includes('?') ? '&' : '?'}per_page=100&page=${page}`);
    if (!Array.isArray(batch)) throw new Error('Invalid GitHub list');
    items.push(...batch);
    if (batch.length < 100) return items;
  }
}

export function currentStatus(issue) {
  const labels = names(issue);
  return statuses.find(status => labels.includes(status)) ?? 'status:triage';
}

export async function setStatus(request, number, status, { requireReady = false, reconcile = false } = {}) {
  const issue = await request(`/issues/${number}`);
  if (reconcile && issue.state !== 'open') return;
  if (issue.state !== 'open') throw new Error('Issue is no longer open');
  if (requireReady) pickClaim([issue], String(number));
  if (reconcile) {
    status = currentStatus(issue);
    if (names(issue).includes('status:in-progress') && names(issue).filter(name => name.startsWith('status:')).length > 1) {
      await request(`/issues/${number}/comments`, { body:
        'Status conflict included an active reservation. The monitor kept in-progress to avoid launching a replacement. Reconcile the owner and stop condition before releasing this slot.' });
    }
  }
  await request(`/issues/${number}/labels`, { labels: [status] });
  for (const name of names(issue).filter(name => name.startsWith('status:') && name !== status)) {
    await request(`/issues/${number}/labels/${encodeURIComponent(name)}`, undefined, 'DELETE');
  }
}

export function pickClaim(issues, selection) {
  const open = issues.filter(issue => !issue.pull_request && issue.state === 'open');
  if (open.filter(issue => names(issue).includes('status:in-progress')).length >= 3) {
    throw new Error('Fixer capacity reached; no reservation made.');
  }
  const ready = open.filter(issue => {
    const labels = names(issue);
    return labels.filter(name => name.startsWith('status:')).join() === 'status:ready-to-fix'
      && !labels.includes('security') && !labels.includes('needs-repro')
      && ['bug', 'feature', 'documentation', 'chore'].some(type => labels.includes(type))
      && labels.some(name => /^priority:p[0-3]$/.test(name))
      && labels.some(name => name.startsWith('area:'))
      && (!labels.includes('qa-auto') || labels.some(name => /^os:(windows|macos|linux|ios)$/.test(name)));
  });
  const priority = issue => Math.min(...names(issue).filter(name => /^priority:p[0-3]$/.test(name)).map(name => Number(name.at(-1))));
  ready.sort((a, b) => priority(a) - priority(b) || a.created_at.localeCompare(b.created_at) || a.number - b.number);
  const issue = selection === 'next' ? ready[0] : ready.find(issue => String(issue.number) === selection);
  if (!issue) throw new Error('No eligible ready issue; no reservation made.');
  return issue;
}

export function trackerBody(body, issues, day) {
  const open = issues.filter(issue => !issue.pull_request && issue.state === 'open');
  const active = open.filter(issue => names(issue).includes('status:in-progress'));
  const lines = ['<!-- qa-operations:start -->', '## QA operations snapshot', '',
    `Updated ${day} UTC. Open issues: ${open.length}. Active reservations: ${active.length}/3.`,
    active.length > 3 ? 'CAPACITY VIOLATION. Dispatch is paused. Reconcile existing owners before another claim.' : 'Capacity check passed.', '',
    '| Status | Issues |', '| --- | --- |'];
  for (const status of statuses) {
    const numbers = open.filter(issue => currentStatus(issue) === status).map(issue => `#${issue.number}`);
    lines.push(`| ${status} | ${numbers.join(', ') || 'None'} |`);
  }
  lines.push('', 'Closed QA issues require release evidence. See [the operations runbook](https://github.com/Boom-Vitt/obserp/blob/main/docs/qa/OPERATIONS.md) for pending coverage and manual checks.',
    '<!-- qa-operations:end -->');
  const section = lines.join('\n');
  const pattern = /<!-- qa-operations:start -->[\s\S]*?<!-- qa-operations:end -->/;
  return pattern.test(body) ? body.replace(pattern, section) : `${body.trimEnd()}\n\n${section}\n`;
}

export async function operate({ request, selection = '', apply = false, day = new Date().toISOString().slice(0, 10) }) {
  if (selection && selection !== 'next' && !/^[1-9]\d*$/.test(selection)) throw new Error('Invalid claim selection');
  let issues = (await list(request, '/issues?state=open')).filter(issue => !issue.pull_request);
  const repairs = issues.filter(issue => names(issue).filter(name => name.startsWith('status:')).join() !== currentStatus(issue));
  if (!apply) return { repairs: repairs.map(issue => ({ number: issue.number, status: currentStatus(issue) })),
    claim: selection ? pickClaim(issues, selection).number : null,
    active: issues.filter(issue => names(issue).includes('status:in-progress')).length };
  for (const issue of repairs) {
    await setStatus(request, issue.number, currentStatus(issue), { reconcile: true });
  }
  let claimed = null;
  if (selection) {
    issues = await list(request, '/issues?state=open');
    const issue = pickClaim(issues, selection);
    await setStatus(request, issue.number, 'status:in-progress', { requireReady: true });
    claimed = issue.number;
    await request(`/issues/${issue.number}/comments`, { body:
      `QA reservation granted. Use branch \`fix/issue-${issue.number}\` and one isolated worktree. Open one PR with \`Fixes #${issue.number}\`. Merge only after every check passes. Never force-push. Release the reservation if launch fails.` });
  }
  issues = await list(request, '/issues?state=open');
  const tracker = await request('/issues/210');
  const body = trackerBody(tracker.body ?? '', issues, day);
  if (body !== tracker.body) await request('/issues/210', { body }, 'PATCH');
  const active = issues.filter(issue => !issue.pull_request && names(issue).includes('status:in-progress')).length;
  if (active > 3) throw new Error('Existing capacity violation recorded in tracker; dispatch remains paused.');
  return { repaired: repairs.length, active, claimed };
}

export function publicationAllowed(env) {
  return env.GITHUB_REF === 'refs/heads/main'
    && ['schedule', 'workflow_dispatch'].includes(env.GITHUB_EVENT_NAME);
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const apply = process.argv.includes('--apply');
  Promise.resolve().then(() => {
    if (apply && !publicationAllowed(process.env)) throw new Error('Publication guard refused mutations.');
    return operate({ request: github(), apply, selection: process.env.QA_CLAIM ?? '' });
  }).then(result => console.log(JSON.stringify(result))).catch(error => {
    console.error(error.message);
    process.exitCode = 1;
  });
}
