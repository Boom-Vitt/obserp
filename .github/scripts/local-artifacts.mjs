// Artifact store on the self-hosted Mac. Every obserp-mac runner is on one host, so jobs of a run
// hand files to each other through $HOME/obserp-ci/artifacts/<run_id>/<run_attempt>/<name>/ instead
// of GitHub's artifact storage (refused since 2026-11-20: "Artifact storage quota has been hit").
// Used by .github/actions/store-artifact and .github/actions/fetch-artifact; hosted runners keep
// actions/upload-artifact and actions/download-artifact. See docs/ci/pr-pipeline.md.
//
//   node local-artifacts.mjs store   NAME, PATHS (one per line, * and ** globs), RETENTION_DAYS, IF_NO_FILES_FOUND, INCLUDE_HIDDEN
//   node local-artifacts.mjs fetch   NAME or PATTERN, DEST, MERGE_MULTIPLE; sets found=true|false
import { execFileSync } from 'node:child_process';
import {
  appendFileSync, chmodSync, constants, copyFileSync, existsSync, lstatSync, mkdirSync, readFileSync, readdirSync,
  readlinkSync, renameSync, rmSync, statSync, symlinkSync, utimesSync, writeFileSync,
} from 'node:fs';
import { homedir } from 'node:os';
import { dirname, isAbsolute, join, relative, resolve, sep } from 'node:path';
import { pathToFileURL } from 'node:url';

export const MAX_STORE_BYTES = 15 * 1024 ** 3;
const DAY = 24 * 60 * 60 * 1000;

export const storeRoot = env => resolve(env.OBSERP_ARTIFACT_STORE || join(env.HOME || homedir(), 'obserp-ci', 'artifacts'));

export function validName(name, { pattern = false } = {}) {
  const allowed = pattern ? /^[A-Za-z0-9*][A-Za-z0-9._*-]*$/ : /^[A-Za-z0-9][A-Za-z0-9._-]*$/;
  if (typeof name !== 'string' || name.length > 200 || !allowed.test(name) || name.includes('..')) {
    throw new Error(`Invalid artifact ${pattern ? 'pattern' : 'name'} ${JSON.stringify(name)}: use letters, digits, '.', '_' and '-'${pattern ? ' and *' : ''}`);
  }
  return name;
}

function positive(value, label) {
  if (!/^[1-9][0-9]{0,18}$/.test(String(value ?? ''))) throw new Error(`Invalid ${label} ${JSON.stringify(value)}`);
  return String(value);
}

export function globRegex(glob) {
  const parts = glob.split('/');
  const body = parts.map((part, i) => {
    if (part === '**') return i === parts.length - 1 ? '.*' : '(?:[^/]+/)*';
    return part.replace(/[.+^${}()|[\]\\?]/g, '\\$&').replace(/\*/g, '[^/]*') + (i === parts.length - 1 ? '' : '/');
  }).join('');
  return new RegExp(`^${body}$`);
}

function commonAncestor(paths) {
  const split = paths.map(path => path.split(sep));
  const common = [];
  for (let i = 0; i < split[0].length && split.every(parts => parts[i] === split[0][i]); i++) common.push(split[0][i]);
  return common.join(sep) || sep;
}

function walk(dir, base = dir, out = []) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    out.push(relative(base, path).split(sep).join('/'));
    if (entry.isDirectory()) walk(path, base, out);
  }
  return out;
}

// The same root rule as actions/upload-artifact: one directory keeps its contents at the top, one
// file sits at the top, several search paths are stored relative to their least common ancestor.
export function collect(paths, cwd, includeHidden = false) {
  const searches = paths.split('\n').map(line => line.trim()).filter(Boolean).map(line => {
    const absolute = resolve(cwd, line);
    const parts = absolute.split(sep);
    const first = parts.findIndex(part => part.includes('*'));
    return first < 0 ? { search: absolute } : { search: parts.slice(0, first).join(sep) || sep, glob: parts.slice(first).join('/') };
  });
  if (!searches.length) throw new Error('No path to store');
  let root = commonAncestor(searches.map(({ search }) => search));
  if (!(existsSync(root) && lstatSync(root).isDirectory())) root = dirname(root);
  const files = new Set();
  for (const { search, glob } of searches) {
    if (!existsSync(search)) continue;
    if (!glob) {
      if (lstatSync(search).isDirectory()) for (const path of walk(search)) files.add(join(search, path));
      else files.add(search);
      continue;
    }
    const match = globRegex(glob);
    for (const path of walk(search)) if (match.test(path) && !lstatSync(join(search, path)).isDirectory()) files.add(join(search, path));
  }
  return { root, files: [...files].map(path => relative(root, path)).filter(path => path && !path.startsWith('..') && !isAbsolute(path))
    .filter(path => includeHidden || !path.split(sep).some(part => part.startsWith('.'))).sort() };
}

function copyEntry(from, to) {
  const stat = lstatSync(from);
  mkdirSync(dirname(to), { recursive: true });
  if (stat.isSymbolicLink()) symlinkSync(readlinkSync(from), to);
  else if (stat.isDirectory()) mkdirSync(to, { recursive: true, mode: stat.mode & 0o7777 });
  else {
    copyFileSync(from, to, constants.COPYFILE_FICLONE);
    chmodSync(to, stat.mode & 0o7777);
    utimesSync(to, stat.atime, stat.mtime);
  }
}

function copyTree(from, to) {
  mkdirSync(to, { recursive: true });
  for (const path of walk(from)) {
    const target = join(to, path);
    if (lstatSync(join(from, path)).isDirectory()) mkdirSync(target, { recursive: true });
    else {
      rmSync(target, { force: true });
      copyEntry(join(from, path), target);
    }
  }
}

function runDir(root, runId) { return join(root, positive(runId, 'run id')); }

export function store({ root, runId, attempt, name, paths, cwd = process.cwd(), retentionDays = 3, ifNoFilesFound = 'warn', includeHidden = false, now = Date.now() }) {
  validName(name);
  positive(runId, 'run id');
  positive(attempt, 'run attempt');
  const { root: base, files } = collect(paths, cwd, includeHidden);
  if (!files.length) {
    if (ifNoFilesFound === 'error') throw new Error(`No files were found with the provided path: ${paths.trim()}. No artifacts will be stored.`);
    return { stored: false, warning: ifNoFilesFound === 'warn' ? `No files were found with the provided path: ${paths.trim()}. ${name} was not stored.` : null };
  }
  mkdirSync(root, { recursive: true, mode: 0o700 });
  chmodSync(root, 0o700);
  const run = runDir(root, runId);
  const target = join(run, positive(attempt, 'run attempt'), name);
  if (existsSync(target)) throw new Error(`${name} is already stored for run ${runId} attempt ${attempt} at ${target}`);
  const temp = join(run, positive(attempt, 'run attempt'), `.tmp-${name}-${process.pid}`);
  rmSync(temp, { recursive: true, force: true });
  mkdirSync(temp, { recursive: true });
  for (const file of files) copyEntry(join(base, file), join(temp, file));
  renameSync(temp, target);
  const expires = join(run, 'expires-at');
  const previous = existsSync(expires) ? Number(readFileSync(expires, 'utf8')) || 0 : 0;
  writeFileSync(expires, `${Math.max(previous, now + Math.min(Math.max(Number(retentionDays) || 3, 1), 30) * DAY)}\n`);
  return { stored: true, path: target, files: files.length };
}

const attemptsOf = run => (existsSync(run) ? readdirSync(run) : []).filter(entry => /^[1-9][0-9]*$/.test(entry)).map(Number).sort((a, b) => b - a);

// Newest attempt first, as later attempts of a run see the artifacts of earlier ones.
export function locate({ root, runId, attempt = Infinity, name, pattern }) {
  const run = runDir(root, runId);
  const match = pattern ? new RegExp(`^${validName(pattern, { pattern: true }).replace(/[.]/g, '\\.').replace(/\*/g, '.*')}$`) : null;
  if (!pattern) validName(name);
  const found = new Map();
  for (const a of attemptsOf(run).filter(a => a <= Number(attempt))) {
    for (const entry of readdirSync(join(run, String(a)))) {
      if (entry.startsWith('.') || found.has(entry) || !(match ? match.test(entry) : entry === name)) continue;
      found.set(entry, { name: entry, attempt: a, path: join(run, String(a), entry), created_at: statSync(join(run, String(a), entry)).mtime.toISOString() });
    }
  }
  return [...found.values()].sort((x, y) => x.name.localeCompare(y.name));
}

export function fetch({ root, runId, attempt, name, pattern, dest, mergeMultiple = false }) {
  const found = locate({ root, runId, attempt, name, pattern });
  for (const artifact of found) copyTree(artifact.path, pattern && !mergeMultiple ? join(dest, artifact.name) : dest);
  return found;
}

export const expiresAt = run => {
  try { return Number(readFileSync(join(run, 'expires-at'), 'utf8')) || 0; } catch { return statSync(run).mtimeMs + 3 * DAY; }
};
const sizeOf = path => Number(execFileSync('du', ['-sk', path], { encoding: 'utf8' }).split(/\s/)[0]) * 1024;

// Drops expired runs, then the oldest runs other than the current one until the store fits.
export function prune({ root, keep, now = Date.now(), maxBytes = MAX_STORE_BYTES, size = sizeOf }) {
  if (!existsSync(root)) return { removed: [], bytes: 0 };
  const removed = [];
  let runs = readdirSync(root).filter(entry => /^[1-9][0-9]*$/.test(entry)).map(entry => ({ id: entry, path: join(root, entry) }));
  for (const run of runs) if (run.id !== String(keep) && expiresAt(run.path) < now) { rmSync(run.path, { recursive: true, force: true }); removed.push(run.id); }
  runs = runs.filter(run => !removed.includes(run.id)).map(run => ({ ...run, bytes: size(run.path), expires: expiresAt(run.path) }));
  let bytes = runs.reduce((sum, run) => sum + run.bytes, 0);
  for (const run of runs.filter(run => run.id !== String(keep)).sort((a, b) => a.expires - b.expires || Number(a.id) - Number(b.id))) {
    if (bytes <= maxBytes) break;
    rmSync(run.path, { recursive: true, force: true });
    removed.push(run.id);
    bytes -= run.bytes;
  }
  return { removed, bytes };
}

const gib = bytes => `${(bytes / 1024 ** 3).toFixed(2)} GiB`;
const escape = value => String(value).replace(/%/g, '%25').replace(/\r/g, '%0D').replace(/\n/g, '%0A');

export function main(mode, env = process.env, log = line => process.stdout.write(`${line}\n`)) {
  const root = storeRoot(env);
  const common = { root, runId: env.GITHUB_RUN_ID, attempt: env.GITHUB_RUN_ATTEMPT };
  const summary = text => env.GITHUB_STEP_SUMMARY && appendFileSync(env.GITHUB_STEP_SUMMARY, `${text}\n`);
  if (mode === 'store') {
    const result = store({ ...common, name: env.NAME, paths: env.PATHS ?? '', cwd: env.GITHUB_WORKSPACE || process.cwd(),
      retentionDays: env.RETENTION_DAYS || 3, ifNoFilesFound: env.IF_NO_FILES_FOUND || 'warn', includeHidden: env.INCLUDE_HIDDEN === 'true' });
    if (result.warning) log(`::warning title=Artifact not stored::${escape(result.warning)}`);
    if (result.stored) {
      log(`${env.NAME} stored in ${result.path} (${result.files} files)`);
      summary(`Artifact \`${env.NAME}\` stored in \`${result.path}\` on this Mac.`);
    }
    const { removed, bytes } = prune({ root, keep: env.GITHUB_RUN_ID });
    log(`Artifact store ${root}: ${gib(bytes)}${removed.length ? `; removed runs ${removed.join(', ')}` : ''}`);
    return 0;
  }
  if (mode === 'fetch') {
    const pattern = env.PATTERN || undefined;
    const found = fetch({ ...common, name: pattern ? undefined : env.NAME, pattern, dest: resolve(env.GITHUB_WORKSPACE || process.cwd(), env.DEST || '.'), mergeMultiple: env.MERGE_MULTIPLE === 'true' });
    for (const artifact of found) log(`${artifact.name} read from ${artifact.path}`);
    if (!found.length) log(`${pattern || env.NAME} is not in ${join(root, String(env.GITHUB_RUN_ID))} for attempts up to ${env.GITHUB_RUN_ATTEMPT}; trying GitHub's artifact storage`);
    if (env.GITHUB_OUTPUT) appendFileSync(env.GITHUB_OUTPUT, `found=${found.length > 0}\n`);
    return 0;
  }
  throw new Error('usage: local-artifacts.mjs store|fetch');
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  try {
    process.exitCode = main(process.argv[2]);
  } catch (error) {
    process.stdout.write(`::error title=Artifact store::${escape(error.message)}\n`);
    process.exitCode = 1;
  }
}

