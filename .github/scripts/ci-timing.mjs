import { execFileSync } from 'node:child_process';
import { pathToFileURL } from 'node:url';

export function timingSample(runs, jobs) {
  if (!runs.length || runs.some(run => run.status !== 'completed')) throw new Error('A complete PR head is required');
  const completed = jobs.filter(job => job.completed_at && job.conclusion !== 'skipped');
  if (!completed.length) throw new Error('No executed jobs found');
  const start = Math.min(...runs.map(run => Date.parse(run.created_at)));
  const end = Math.max(...completed.map(job => Date.parse(job.completed_at)));
  if (!Number.isFinite(start) || !Number.isFinite(end) || end < start) throw new Error('Invalid job timestamps');
  return {
    minutes: Number(((end - start) / 60000).toFixed(2)),
    jobs: completed.length,
    unsuccessfulRuns: runs.filter(run => run.conclusion !== 'success').length,
    attempts: Math.max(...runs.map(run => run.run_attempt)),
  };
}

export function median(values) {
  const sorted = [...values].sort((a, b) => a - b);
  const middle = Math.floor(sorted.length / 2);
  return sorted.length % 2 ? sorted[middle] : (sorted[middle - 1] + sorted[middle]) / 2;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const [repo, ...numbers] = process.argv.slice(2);
  if (!/^[\w.-]+\/[\w.-]+$/.test(repo ?? '') || numbers.length !== 5 || numbers.some(number => !/^\d+$/.test(number))) throw new Error('Usage: node .github/scripts/ci-timing.mjs OWNER/REPO PR1 PR2 PR3 PR4 PR5');
  const api = (path) => JSON.parse(execFileSync('gh', ['api', path], { encoding: 'utf8', maxBuffer: 16 * 1024 * 1024 }));
  const pages = (path) => JSON.parse(execFileSync('gh', ['api', '--paginate', '--slurp', path], { encoding: 'utf8', maxBuffer: 32 * 1024 * 1024 }));
  const samples = [];
  for (const number of numbers) {
    const pr = api(`repos/${repo}/pulls/${number}`);
    const runs = pages(`repos/${repo}/actions/runs?head_sha=${pr.head.sha}&event=pull_request&per_page=100`).flatMap(page => page.workflow_runs);
    const jobs = runs.flatMap(run => pages(`repos/${repo}/actions/runs/${run.id}/jobs?filter=all&per_page=100`).flatMap(page => page.jobs));
    samples.push({ pr: Number(number), sha: pr.head.sha, ...timingSample(runs, jobs) });
  }
  console.log(JSON.stringify({ metric: 'First PR-head workflow created to last executed job completed, including queue and rerun delays; pull_request events only', samples, medianMinutes: median(samples.map(sample => sample.minutes)), rangeMinutes: [Math.min(...samples.map(sample => sample.minutes)), Math.max(...samples.map(sample => sample.minutes))] }, null, 2));
}
