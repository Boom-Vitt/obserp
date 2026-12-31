// Whether the Linux and Windows installer jobs run. They are slow, so pull requests, merge groups, pushes
// and schedules skip them: PR CI cross-compiles both platforms instead. A release tag, a release event, a
// release-tag dispatch (RELEASE_RUN=true) or a manual workflow_dispatch runs them, so a release has every installer.
//
//   node hosted-runners.mjs "Windows bundle=windows" "Linux bundle=linux" ...
// writes run-windows and run-linux (true|false) to GITHUB_OUTPUT and a summary line per lane not run.
import { appendFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

export function isReleaseRun(env) {
  return env.GITHUB_EVENT_NAME === 'release' || (env.GITHUB_REF ?? '').startsWith('refs/tags/') || env.RELEASE_RUN === 'true';
}

export function hostedPlan(env) {
  const run = isReleaseRun(env) || env.GITHUB_EVENT_NAME === 'workflow_dispatch';
  return { windows: run, linux: run };
}

export const notRunLine = label => `${label} not run: the Linux and Windows installers build on a release.`;

export function notRun(plan, lanes) {
  return lanes.filter(({ os }) => !plan[os]).map(({ label }) => notRunLine(label));
}

export function main(env, args) {
  const lanes = args.map(arg => {
    const at = arg.lastIndexOf('=');
    const os = arg.slice(at + 1);
    if (at < 1 || !['windows', 'linux'].includes(os)) throw new Error(`Expected "Label=windows|linux", got ${JSON.stringify(arg)}`);
    return { label: arg.slice(0, at), os };
  });
  const plan = hostedPlan(env);
  if (env.GITHUB_OUTPUT) appendFileSync(env.GITHUB_OUTPUT, `run-windows=${plan.windows}\nrun-linux=${plan.linux}\n`);
  const lines = notRun(plan, lanes);
  for (const line of lines) process.stdout.write(`::notice title=Installer skipped::${line}\n`);
  if (env.GITHUB_STEP_SUMMARY && lines.length) appendFileSync(env.GITHUB_STEP_SUMMARY, `${lines.map(line => `- ${line}`).join('\n')}\n`);
  return plan;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) main(process.env, process.argv.slice(2));
