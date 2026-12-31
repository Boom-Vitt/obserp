import { execFileSync } from 'node:child_process';
import { accessSync, appendFileSync, constants, existsSync, mkdirSync, mkdtempSync, readdirSync, renameSync, rmSync, statSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fetch, prune, store, storeRoot } from './local-artifacts.mjs';
import { setTimeout } from 'node:timers/promises';
import { pathToFileURL } from 'node:url';

export function classifyPaths(paths) {
  const plan = { checks: false, bundles: false, browser: false, desktop: false, artwork: false, oidc: false };
  for (const path of paths) {
    if (/\.(md|mdx)$/.test(path) || /^(docs|site|mobile|compliance)\//.test(path)) continue;
    const test = /(^|\/)(__tests__|tests?|testing|fixtures|e2e)(\/|$)|(^|\/)(test_[^/]+\.py|[^/]+_test\.(go|py)|test-[^/]+\.[^/]+)$|\.(test|spec)\.[^/]+$|^scripts\/(qa|smoke)\/|^(eslint|vitest)\./.test(path);
    const ui = /^ui\//.test(path);
    const web = /^(app|components|lib|ee|public|assets|patches|packaging\/fonts)\//.test(path)
      || /^[^/]+\.(?:[cm]?[jt]sx?|json)$/.test(path)
      || /^(package\.json|pnpm-lock\.yaml|pnpm-workspace\.yaml|\.npmrc|next\.config\.[^/]+|tsconfig\.json|postcss\.config\.[^/]+|components\.json)$/.test(path);
    const desktop = /^(obserp|packaging)\//.test(path);
    const database = /^db\//.test(path);
    const scripts = /^scripts\//.test(path);
    const pipeline = /^\.github\/workflows\/(pr-ci|obserp-installers|obserp-pr-bundles|obserp|erp-e2e)\.yml$|^\.github\/scripts\/(pr-ci\.mjs|local-artifacts\.mjs|release-stage\.mjs|hosted-runners\.mjs|build-standalone\.sh|windows-config\.site|apt-install\.sh|apt-mirror-fallback\.sh)$|^\.github\/actions\/(store|fetch)-artifact\//.test(path);
    plan.checks ||= ui || web || desktop || database || scripts || test || pipeline || /^\.github\//.test(path) || /^(eslint|vitest)\.config\./.test(path);
    plan.bundles ||= !test && (web || /^packaging\//.test(path) || /^obserp\/internal\/bundle\//.test(path) || /^db\/migrations\//.test(path) || scripts || pipeline);
    plan.browser ||= web && !test || database || /^e2e\/|^tests\/theme\/|^scripts\/testing\/|^scripts\/test-[^/]+\.mjs$|^scripts\/(smoke|local\/)|^\.github\/scripts\/(pg-stack|pgtap|apt-install|apt-mirror-fallback)\.sh$|^\.github\/workflows\/(pr-ci|erp-e2e)\.yml$/.test(path);
    plan.desktop ||= desktop || database || scripts || /^\.github\/workflows\/obserp\.yml$/.test(path);
    plan.artwork ||= path === 'lib/branding.test.ts' || /^packaging\/(macos|brand|fonts)\//.test(path);
    plan.oidc ||= /^ee\/(sso\/|edition\.tsx$)|^app\/(login\/sso\/|auth\/sso\/|\(app\)\/settings\/sso\/)|^lib\/(auth|supabase|edition\/|permissions|rbac\/|http\/rate-limit)|^obserp\/internal\/(erpcore|erpwire|nativeauth)\/|^obserp\/internal\/kernel\/(cookie_vault|session_expiry_writer)(_test)?\.go$|^obserp\/cmd\/obserpd\/(auth_handlers|pg_auth_store|owner_enrollment|second_step)(_test)?\.go$|^obserp\/internal\/bundle\/slim_auth\.sql$|^packaging\/(build-erp\.mjs$|erp-dependencies\.mjs$)|^patches\/|^db\/|^scripts\/(test-oidc-sso|qa\/isolation)\.mjs$|^\.github\/workflows\/(pr-ci|erp-e2e)\.yml$|^\.github\/scripts\/(pg-stack\.sh|pg-shape\.sql|pgtap\.sh|fetch-pinned\.mjs|apt-install\.sh|apt-mirror-fallback\.sh|pr-ci\.mjs)$/.test(path) || web && !path.includes('/');
  }
  plan.browser ||= plan.oidc;
  return plan;
}

// Native Windows and Linux installer jobs are outside PR CI (see hosted-runners.mjs).
export function assertResults(plan, results) {
  for (const lane of ['plan', 'fast', 'bundles', 'browser', 'desktop', 'artwork']) {
    const required = lane === 'plan' || plan[lane === 'fast' ? 'checks' : lane] !== false;
    const expected = required ? 'success' : 'skipped';
    if (results[lane] !== expected) throw new Error(`${lane}: expected ${expected}, received ${results[lane]}`);
  }
}

// The Mac action owns the checkout, ports, profiles and tool installers. Only these
// build caches persist. Release jobs never consume the PR cache or PR binaries.
function macCache(env) {
  if (env.RUNNER_ENVIRONMENT !== 'self-hosted' || env.RUNNER_OS !== 'macOS'
      || env.GITHUB_EVENT_NAME !== 'pull_request' || !/^[0-9]+$/.test(env.GITHUB_REPOSITORY_ID)) {
    throw new Error('Expected an isolated self-hosted Mac PR job');
  }
  return join(env.HOME, 'obserp-ci', 'cache-v1', env.GITHUB_REPOSITORY_ID, process.arch);
}

function configureCache(env) {
  const root = macCache(env);
  const dirs = {
    GOCACHE: join(root, 'go-build'), GOMODCACHE: join(root, 'go-mod'),
    PNPM_HOME: join(root, 'pnpm'), npm_config_store_dir: join(root, 'pnpm/store'),
  };
  for (const dir of Object.values(dirs)) mkdirSync(dir, { recursive: true, mode: 0o700 });
  appendFileSync(env.GITHUB_ENV, Object.entries(dirs).map(([key, dir]) => `${key}=${dir}\n`).join(''));
}

function tree(ref) {
  return execFileSync('git', ['rev-parse', '--verify', ref], { encoding: 'utf8' }).trim();
}

// Share only within this run (including partial reruns), even for identical trees.
// A rerun after eviction, or a runner on another machine, builds from source.
function shareBuild(mode, env) {
  macCache(env);
  const artifact = { root: storeRoot(env), runId: env.GITHUB_RUN_ID, attempt: env.GITHUB_RUN_ATTEMPT,
    name: `pr-build-${tree('HEAD^{tree}')}-${process.arch}` };
  if (mode === 'publish') {
    accessSync('dist/erp-standalone.tar');
    accessSync('dist/obserpd', constants.X_OK);
    store({ ...artifact, paths: 'dist/erp-standalone.tar\ndist/obserpd', ifNoFilesFound: 'error' });
    prune({ root: artifact.root, keep: artifact.runId });
  } else if (fetch({ ...artifact, dest: 'dist' }).length) {
    rmSync('obserp/internal/kernel/uidist', { recursive: true, force: true });
    execFileSync('tar', ['-xf', 'dist/erp-standalone.tar', '-C', 'obserp/internal/kernel']);
    accessSync('dist/obserpd', constants.X_OK);
    accessSync('obserp/internal/kernel/uidist/index.html');
    appendFileSync(env.GITHUB_OUTPUT, 'ready=true\n');
    appendFileSync(env.GITHUB_ENV, `OBSERPD_E2E_BIN=${resolve('dist/obserpd')}\n`);
  }
}

// Cache only immutable build products. A job extracts its own copy before
// installing pgTAP or running migrations. A cancelled writer cannot publish
// a partial archive or block a subsequent run indefinitely.
async function postgresCache(kind, env) {
  const server = kind === 'postgres';
  const paths = server ? ['postgres-server'] : ['postgres-clients', 'postgres-static-prefix'];
  const root = join(macCache(env), kind);
  const key = tree('HEAD:packaging/postgres');
  const archive = join(root, key + '.tar');
  mkdirSync(root, { recursive: true, mode: 0o700 });
  mkdirSync('dist', { recursive: true });
  const complete = () => {
    const nonempty = path => statSync('dist/' + path, { throwIfNoEntry: false })?.size > 0;
    if (!server) return nonempty('postgres-clients/CLIENT_PROVENANCE') && nonempty('postgres-static-prefix/STATIC_PREFIX_MANIFEST.sha256');
    return nonempty('postgres-server/SERVER_PROVENANCE.json') && (statSync('dist/postgres-server/bin/initdb', { throwIfNoEntry: false })?.mode & 0o111);
  };
  // Give a concurrent cold build time to finish, then fall back to our own.
  for (let i = 0; i < 90 && !existsSync(archive); i++) {
    if (!readdirSync(root).some(file => file.startsWith(key + '.stage-') &&
        statSync(join(root, file), { throwIfNoEntry: false })?.mtimeMs > Date.now() - 180000)) break;
    await setTimeout(2000);
  }
  if (existsSync(archive)) {
    try {
      execFileSync('tar', ['-C', 'dist', '-xf', archive, ...paths]);
      if (complete()) {
        console.log(`Restored PostgreSQL ${kind} ${key}`);
        return;
      }
    } catch (error) {
      console.warn('Rebuilding unreadable PostgreSQL cache:', error.message);
    }
  }
  const stage = mkdtempSync(join(root, key + '.stage-'));
  try {
    for (const path of paths) rmSync(join('dist', path), { recursive: true, force: true });
    const script = server ? 'assemble-server.sh' : 'assemble-clients.sh';
    execFileSync('sh', ['packaging/postgres/' + script, ...paths.map(path => 'dist/' + path)], { stdio: 'inherit' });
    if (!complete()) throw new Error('Incomplete PostgreSQL build');
    execFileSync('tar', ['-C', 'dist', '-cf', join(stage, 'cache.tar'), ...paths]);
    renameSync(join(stage, 'cache.tar'), archive);
  } finally {
    rmSync(stage, { recursive: true, force: true });
  }
  for (const file of readdirSync(root)) {
    if (!/^[a-f0-9]{40}\.(tar|stage-\w{6})$/.test(file)) continue;
    const path = join(root, file);
    const stat = statSync(path, { throwIfNoEntry: false });
    if (stat && Date.now() - stat.mtimeMs > 14 * 86400000) rmSync(path, { recursive: true, force: true });
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const [, , mode] = process.argv;
  if (mode === 'mac-cache') configureCache(process.env);
  else if (mode === 'publish' || mode === 'restore') shareBuild(mode, process.env);
  else if (mode === 'postgres' || mode === 'clients') await postgresCache(mode, process.env);
  else if (mode === 'summary') {
    const needs = JSON.parse(process.env.CI_NEEDS);
    const plan = JSON.parse(needs.plan.outputs.plan);
    assertResults(plan, Object.fromEntries(Object.entries(needs).map(([lane, job]) => [lane, job.result])));
    appendFileSync(process.env.GITHUB_STEP_SUMMARY, 'All required CI lanes passed or were skipped by the path plan.\n');
  } else {
    if (!/^[a-f0-9]{40}$/.test(process.env.BASE_SHA ?? '')) throw new Error('A full base SHA is required');
    const paths = execFileSync('git', ['diff', '--name-only', '--no-renames', '-z', process.env.BASE_SHA, 'HEAD'], { maxBuffer: 16 * 1024 * 1024 }).toString().split('\0').filter(Boolean);
    const plan = classifyPaths(paths);
    appendFileSync(process.env.GITHUB_OUTPUT, `plan=${JSON.stringify(plan)}\n` + Object.entries(plan).map(([key, value]) => `${key}=${value}\n`).join(''));
    appendFileSync(process.env.GITHUB_STEP_SUMMARY, '## PR CI path plan\n\n| Lane | Decision |\n| --- | --- |\n' + Object.entries(plan).map(([lane, run]) => `| ${lane} | ${run ? 'Run after planning' : 'Skip by design (no relevant changes)'} |\n`).join('') + '\nDocs, mobile and test-only changes do not rebuild portable bundles. Windows and Linux cross-builds run in the fast checks. Native installer jobs follow the release workflow policy.\n');
  }
}
