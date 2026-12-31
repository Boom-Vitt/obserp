// Stages cross-host release artifacts as temporary `_stage-<run>-<attempt>-<name>.tar.gz`
// assets on an existing GitHub draft release instead of GitHub Actions artifact storage.
// Used by .github/actions/store-artifact and .github/actions/fetch-artifact when release-tag is set.
//
//   node release-stage.mjs store   RELEASE_TAG, GH_REPO, GITHUB_RUN_ID, GITHUB_RUN_ATTEMPT, NAME, PATHS
//   node release-stage.mjs fetch   RELEASE_TAG, GH_REPO, GITHUB_RUN_ID, GITHUB_RUN_ATTEMPT, NAME|PATTERN, DEST, MERGE_MULTIPLE, LOCAL_FOUND
import { execFileSync } from 'node:child_process';
import {
  appendFileSync, closeSync, existsSync, lstatSync, mkdirSync, mkdtempSync, openSync, readdirSync, readlinkSync, rmSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve, sep } from 'node:path';
import { pathToFileURL } from 'node:url';
import { collect, validName } from './local-artifacts.mjs';

export const STAGE_PREFIX = '_stage-';

export function validReleaseTag(tag) {
  if (typeof tag !== 'string' || !/^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/.test(tag) || tag.includes('..')) {
    throw new Error(`Invalid release tag ${JSON.stringify(tag)}`);
  }
  return tag;
}

function positive(value, label) {
  if (!/^[1-9][0-9]{0,18}$/.test(String(value ?? ''))) throw new Error(`Invalid ${label} ${JSON.stringify(value)}`);
  return String(value);
}

export function stageAssetName(runId, attempt, name) {
  return `${STAGE_PREFIX}${positive(runId, 'run id')}-${positive(attempt, 'run attempt')}-${validName(name)}.tar.gz`;
}

export function parseStageAssetName(assetName) {
  if (typeof assetName !== 'string') return null;
  const match = /^_stage-([1-9][0-9]{0,18})-([1-9][0-9]{0,18})-([A-Za-z0-9][A-Za-z0-9._-]*)\.tar\.gz$/.exec(assetName);
  if (!match) return null;
  try {
    validName(match[3]);
  } catch {
    return null;
  }
  return { runId: match[1], attempt: Number(match[2]), name: match[3], assetName };
}

function normalizeEntry(entry) {
  if (typeof entry !== 'string' || entry.includes('\0')) throw new Error(`Unsafe tar entry: ${JSON.stringify(entry)}`);
  const norm = entry.replace(/\\/g, '/');
  if (norm.startsWith('/') || /^[A-Za-z]:/.test(norm)) throw new Error(`Unsafe tar entry: ${JSON.stringify(entry)}`);
  const parts = norm.split('/').filter(Boolean);
  if (parts.includes('..')) throw new Error(`Unsafe tar entry: ${JSON.stringify(entry)}`);
  return norm;
}

export function validateTarEntries(entries, dest) {
  const destRoot = resolve(dest);
  for (const raw of entries) {
    if (!raw) continue;
    const norm = normalizeEntry(raw);
    const full = resolve(destRoot, norm);
    if (full !== destRoot && !full.startsWith(destRoot + sep)) {
      throw new Error(`Unsafe tar entry: ${JSON.stringify(raw)}`);
    }
  }
}

function validateLinkTarget(entryName, linkTarget, destRoot, kind) {
  if (typeof linkTarget !== 'string' || !linkTarget || linkTarget.includes('\0')) {
    throw new Error(`Unsafe ${kind} target in archive: ${JSON.stringify(entryName)}`);
  }
  const normTarget = linkTarget.replace(/\\/g, '/');
  if (normTarget.startsWith('/') || /^[A-Za-z]:/.test(normTarget)) {
    throw new Error(`Unsafe ${kind} target in archive: ${JSON.stringify(entryName)} -> ${JSON.stringify(linkTarget)}`);
  }
  const entryFull = resolve(destRoot, normalizeEntry(entryName));
  const resolved = kind === 'hardlink' ? resolve(destRoot, normTarget) : resolve(dirname(entryFull), normTarget);
  if (resolved !== destRoot && !resolved.startsWith(destRoot + sep)) {
    throw new Error(`Unsafe ${kind} target in archive: ${JSON.stringify(entryName)} -> ${JSON.stringify(linkTarget)}`);
  }
}

function validateVerboseTarListing(listing, entries, dest) {
  const destRoot = resolve(dest);
  const lines = listing.split(/\r?\n/).filter(Boolean);
  if (lines.length !== entries.length) {
    throw new Error(`Tar listing mismatch (${lines.length} verbose entries vs ${entries.length} paths)`);
  }
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const mode = line[0];
    if (mode === '-' || mode === 'd') continue;
    if (mode !== 'l' && mode !== 'h') {
      throw new Error(`Unsafe tar entry type ${JSON.stringify(mode)} in archive: ${JSON.stringify(line)}`);
    }
    const name = entries[i];
    if (mode === 'l') {
      const marker = `${name} -> `;
      const idx = line.indexOf(marker);
      if (idx < 0) throw new Error(`Unsafe link entry in archive: ${JSON.stringify(line)}`);
      validateLinkTarget(name, line.slice(idx + marker.length), destRoot, 'symlink');
      continue;
    }
    const marker = `${name} link to `;
    const idx = line.indexOf(marker);
    if (idx < 0) throw new Error(`Unsafe link entry in archive: ${JSON.stringify(line)}`);
    validateLinkTarget(name, line.slice(idx + marker.length), destRoot, 'hardlink');
  }
}

function runTarWithInputFd(args, archivePath, { cwd, captureStdout = false } = {}) {
  const fd = openSync(archivePath, 'r');
  try {
    return execFileSync('tar', args, {
      cwd,
      encoding: captureStdout ? 'utf8' : undefined,
      stdio: [fd, captureStdout ? 'pipe' : 'ignore', 'pipe'],
      maxBuffer: 16 * 1024 * 1024,
    });
  } finally {
    closeSync(fd);
  }
}

function collectPackable(paths, cwd, includeHidden) {
  const { root: base, files } = collect(paths, cwd, includeHidden);
  if (!files.length) return { base, files: [] };
  const posix = files.map(file => file.split(sep).join('/'));
  const toPack = posix.filter(entry => {
    const full = join(base, entry);
    if (!lstatSync(full).isDirectory()) return true;
    // Only pack genuinely empty directories; passing a dir containing excluded hidden files to tar would pack them recursively.
    return readdirSync(full).length === 0;
  });
  return { base, files: toPack };
}

export function packArchive({ paths, cwd = process.cwd(), includeHidden = false, archivePath }) {
  const { base, files: toPack } = collectPackable(paths, cwd, includeHidden);
  if (!toPack.length) return { base, files: [] };
  const fd = openSync(archivePath, 'w');
  try {
    // Stream through an OS fd so tar never sees Windows drive letters in -f and has no buffer cap.
    execFileSync('tar', ['-czf', '-', '--', ...toPack], { cwd: base, stdio: ['ignore', fd, 'pipe'] });
  } finally {
    closeSync(fd);
  }
  return { base, files: toPack };
}

export function extractArchive({ archivePath, dest }) {
  const destRoot = resolve(dest);
  const listing = runTarWithInputFd(['-tzf', '-'], archivePath, { captureStdout: true });
  const entries = listing.split(/\r?\n/).filter(Boolean);
  validateTarEntries(entries, destRoot);
  const verbose = runTarWithInputFd(['-tvzf', '-'], archivePath, { captureStdout: true });
  validateVerboseTarListing(verbose, entries, destRoot);

  mkdirSync(destRoot, { recursive: true });
  runTarWithInputFd(['-xzf', '-'], archivePath, { cwd: destRoot });

  for (const entry of entries) {
    const full = resolve(destRoot, normalizeEntry(entry));
    if (!existsSync(full)) continue;
    if (lstatSync(full).isSymbolicLink()) {
      const target = readlinkSync(full);
      try {
        validateLinkTarget(entry, target, destRoot, 'symlink');
      } catch (error) {
        rmSync(full, { force: true });
        throw error;
      }
    }
  }
  return entries;
}

const defaultGh = args => execFileSync('gh', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'] });
const repoFlags = repo => (repo ? ['--repo', repo] : []);

export function storeStage({
  releaseTag, repo = '', runId, attempt, name, paths, cwd = process.cwd(),
  ifNoFilesFound = 'warn', includeHidden = false, gh = defaultGh,
}) {
  validReleaseTag(releaseTag);
  const assetName = stageAssetName(runId, attempt, name);
  const { files } = collectPackable(paths, cwd, includeHidden);
  if (!files.length) {
    if (ifNoFilesFound === 'error') throw new Error(`No files were found with the provided path: ${paths.trim()}. No artifacts will be stored.`);
    return { stored: false, warning: ifNoFilesFound === 'warn' ? `No files were found with the provided path: ${paths.trim()}. ${name} was not stored.` : null };
  }

  const release = JSON.parse(gh(['release', 'view', releaseTag, ...repoFlags(repo), '--json', 'isDraft']));
  if (release?.isDraft !== true) {
    throw new Error(`Refusing to upload staging asset ${assetName} to non-draft release ${releaseTag}`);
  }

  const tempDir = mkdtempSync(join(tmpdir(), 'obserp-release-stage-store-'));
  try {
    const archivePath = join(tempDir, assetName);
    const packed = packArchive({ paths, cwd, includeHidden, archivePath });
    gh(['release', 'upload', releaseTag, ...repoFlags(repo), archivePath, '--clobber']);
    return { stored: true, assetName, files: packed.files.length };
  } finally {
    rmSync(tempDir, { recursive: true, force: true });
  }
}

export function fetchStage({
  releaseTag, repo = '', runId, attempt, name, pattern, dest,
  mergeMultiple = false, localFound = false, gh = defaultGh,
}) {
  validReleaseTag(releaseTag);
  const wantRun = positive(runId, 'run id');
  const maxAttempt = Number(positive(attempt, 'run attempt'));
  const matcher = pattern
    ? new RegExp(`^${validName(pattern, { pattern: true }).replace(/[.]/g, '\\.').replace(/\*/g, '.*')}$`)
    : null;
  if (!pattern) validName(name);

  const release = JSON.parse(gh(['release', 'view', releaseTag, ...repoFlags(repo), '--json', 'assets']));
  const assets = Array.isArray(release?.assets) ? release.assets : [];

  const chosen = new Map();
  for (const asset of assets) {
    const parsed = parseStageAssetName(asset?.name);
    if (!parsed || parsed.runId !== wantRun || parsed.attempt > maxAttempt) continue;
    if (!(matcher ? matcher.test(parsed.name) : parsed.name === name)) continue;
    const prev = chosen.get(parsed.name);
    if (!prev || parsed.attempt > prev.attempt) chosen.set(parsed.name, parsed);
  }

  const matched = [...chosen.values()].sort((a, b) => a.name.localeCompare(b.name));
  if (!matched.length) {
    if (localFound) return [];
    throw new Error(`No staged release artifact matching ${pattern || name} found on draft release ${releaseTag} for run ${wantRun} up to attempt ${maxAttempt}`);
  }

  const tempDir = mkdtempSync(join(tmpdir(), 'obserp-release-stage-fetch-'));
  try {
    for (const item of matched) {
      gh(['release', 'download', releaseTag, ...repoFlags(repo), '--pattern', item.assetName, '--dir', tempDir, '--clobber']);
      const archivePath = join(tempDir, item.assetName);
      const targetDir = pattern && !mergeMultiple ? join(dest, item.name) : dest;
      extractArchive({ archivePath, dest: targetDir });
    }
    return matched;
  } finally {
    rmSync(tempDir, { recursive: true, force: true });
  }
}

const escape = value => String(value).replace(/%/g, '%25').replace(/\r/g, '%0D').replace(/\n/g, '%0A');

export function main(mode, env = process.env, log = line => process.stdout.write(`${line}\n`)) {
  const common = {
    releaseTag: env.RELEASE_TAG || '',
    repo: env.GH_REPO || env.GITHUB_REPOSITORY || '',
    runId: env.GITHUB_RUN_ID,
    attempt: env.GITHUB_RUN_ATTEMPT,
  };
  const summary = text => env.GITHUB_STEP_SUMMARY && appendFileSync(env.GITHUB_STEP_SUMMARY, `${text}\n`);
  if (mode === 'store') {
    const result = storeStage({
      ...common,
      name: env.NAME,
      paths: env.PATHS ?? '',
      cwd: env.GITHUB_WORKSPACE || process.cwd(),
      ifNoFilesFound: env.IF_NO_FILES_FOUND || 'warn',
      includeHidden: env.INCLUDE_HIDDEN === 'true',
    });
    if (result.warning) log(`::warning title=Release stage skipped::${escape(result.warning)}`);
    if (result.stored) {
      log(`${env.NAME} staged on draft release ${common.releaseTag} as ${result.assetName} (${result.files} files)`);
      summary(`Artifact \`${env.NAME}\` staged on draft release \`${common.releaseTag}\` as \`${result.assetName}\`.`);
    }
    return 0;
  }
  if (mode === 'fetch') {
    const pattern = env.PATTERN || undefined;
    const found = fetchStage({
      ...common,
      name: pattern ? undefined : env.NAME,
      pattern,
      dest: resolve(env.GITHUB_WORKSPACE || process.cwd(), env.DEST || '.'),
      mergeMultiple: env.MERGE_MULTIPLE === 'true',
      localFound: env.LOCAL_FOUND === 'true',
    });
    for (const item of found) log(`${item.name} fetched from draft release ${common.releaseTag} (${item.assetName})`);
    return 0;
  }
  throw new Error('usage: release-stage.mjs store|fetch');
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  try {
    process.exitCode = main(process.argv[2]);
  } catch (error) {
    process.stdout.write(`::error title=Release stage::${escape(error.message)}\n`);
    process.exitCode = 1;
  }
}
