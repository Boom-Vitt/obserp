import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

export const MACOS_INSTALLER = 'obserp-macos-arm64.dmg';

export const ALL_INSTALLERS = [
  'obserp-windows-x64-setup.exe',
  MACOS_INSTALLER,
  'obserp-linux-amd64.tar.gz',
  'obserp-linux-amd64.AppImage',
];

export const REQUIRED_ALL_ASSETS = [
  ...ALL_INSTALLERS,
  ...ALL_INSTALLERS.map(name => `${name}.cdx.json`),
  'SHA256SUMS',
  'SHA256SUMS.sig',
];

const SHA_RE = /^[0-9a-f]{40}$/i;

/** Normalize OBSERP_RELEASE_PLATFORMS (unset/empty defaults to "all"). */
export function normalizeReleasePlatforms(value) {
  const normalized = String(value ?? '').trim();
  if (normalized === '' || normalized === 'all') return 'all';
  if (normalized === 'macos') return 'macos';
  throw new Error(`Unsupported OBSERP_RELEASE_PLATFORMS: ${JSON.stringify(value)} (expected "all" or "macos")`);
}

const isStageAsset = asset => String(asset?.name ?? '').startsWith('_stage-');

/** Check whether every expected installer, SBOM, SHA256SUMS and signature asset is present. */
export function hasAllTenAssets(assets) {
  if (!Array.isArray(assets)) return false;
  const names = new Set(assets.filter(asset => !isStageAsset(asset)).map(asset => asset?.name).filter(Boolean));
  return REQUIRED_ALL_ASSETS.every(name => names.has(name));
}

/** Verify the macOS-only release asset set and match the DMG GitHub digest to SHA256SUMS. */
export function verifyMacosRelease(assets, sha256sumsText) {
  if (!Array.isArray(assets)) return { ok: false, reason: 'release assets are missing' };
  const releaseAssets = assets.filter(asset => !isStageAsset(asset));
  const dmgAssets = releaseAssets.filter(asset => asset?.name === MACOS_INSTALLER);
  if (dmgAssets.length !== 1) return { ok: false, reason: `missing ${MACOS_INSTALLER}` };

  const digestMatch = typeof dmgAssets[0].digest === 'string'
    ? /^sha256:([0-9a-f]{64})$/i.exec(dmgAssets[0].digest.trim())
    : null;
  if (!digestMatch) return { ok: false, reason: `missing or invalid digest for ${MACOS_INSTALLER}` };
  const expectedHash = digestMatch[1].toLowerCase();

  const sumsAssets = releaseAssets.filter(asset => asset?.name === 'SHA256SUMS');
  if (sumsAssets.length !== 1) return { ok: false, reason: 'missing SHA256SUMS' };
  if (typeof sha256sumsText !== 'string' || sha256sumsText.trim() === '') {
    return { ok: false, reason: 'empty SHA256SUMS' };
  }

  const dmgHashes = [];
  for (const line of sha256sumsText.split(/\r?\n/)) {
    if (line.trim() === '') continue;
    const match = /^([0-9a-f]{64}) [ *](.+)$/i.exec(line);
    if (!match) return { ok: false, reason: 'invalid SHA256SUMS entry' };
    if (match[2] === MACOS_INSTALLER) dmgHashes.push(match[1].toLowerCase());
  }
  if (dmgHashes.length === 0) return { ok: false, reason: `SHA256SUMS is missing ${MACOS_INSTALLER}` };
  if (dmgHashes.length > 1) return { ok: false, reason: `SHA256SUMS lists ${MACOS_INSTALLER} more than once` };
  if (dmgHashes[0] !== expectedHash) {
    return { ok: false, reason: `SHA256SUMS digest mismatch for ${MACOS_INSTALLER}` };
  }
  return { ok: true, reason: 'macOS installer, SHA256SUMS, and tag commit match' };
}

async function verifyTagCommit(expectedSha, readCommitSha) {
  if (typeof expectedSha !== 'string' || !SHA_RE.test(expectedSha.trim())) {
    return { ok: false, reason: 'missing or invalid EXPECTED_TARGET_SHA' };
  }
  if (typeof readCommitSha !== 'function') {
    return { ok: false, reason: 'missing tag commit reader' };
  }
  const liveSha = await readCommitSha();
  if (typeof liveSha !== 'string' || !SHA_RE.test(liveSha.trim())) {
    return { ok: false, reason: 'missing or invalid live tag commit SHA' };
  }
  if (liveSha.trim().toLowerCase() !== expectedSha.trim().toLowerCase()) {
    return { ok: false, reason: 'live tag commit differs from EXPECTED_TARGET_SHA' };
  }
  return { ok: true };
}

/** Decide whether the published release already satisfies the configured platform completeness rule. */
export async function evaluateReleaseGate({ action, platforms, assets, expectedSha, readCommitSha, readSums }) {
  const mode = normalizeReleasePlatforms(platforms);
  if (action !== 'published') {
    return { complete: false, mode, reason: 'release action is not published' };
  }
  if (mode === 'all') {
    if (!hasAllTenAssets(assets)) {
      return { complete: false, mode, reason: 'missing one or more of the ten required release assets' };
    }
    const commitCheck = await verifyTagCommit(expectedSha, readCommitSha);
    if (!commitCheck.ok) {
      return { complete: false, mode, reason: commitCheck.reason };
    }
    return { complete: true, mode, reason: 'all ten release assets and tag commit match' };
  }

  const hasDmg = Array.isArray(assets) && assets.filter(asset => asset?.name === MACOS_INSTALLER).length === 1;
  if (!hasDmg) return { complete: false, mode, reason: `missing ${MACOS_INSTALLER}` };
  const hasSums = Array.isArray(assets) && assets.filter(asset => asset?.name === 'SHA256SUMS').length === 1;
  if (!hasSums) return { complete: false, mode, reason: 'missing SHA256SUMS' };

  const commitCheck = await verifyTagCommit(expectedSha, readCommitSha);
  if (!commitCheck.ok) {
    return { complete: false, mode, reason: commitCheck.reason };
  }

  const sumsText = await readSums();
  const check = verifyMacosRelease(assets, sumsText);
  return { complete: check.ok, mode, reason: check.reason };
}

export async function main(env = process.env, deps = {}) {
  const mode = normalizeReleasePlatforms(env.OBSERP_RELEASE_PLATFORMS);
  const tag = env.RELEASE_TAG ?? '';
  const repo = env.GH_REPO ?? '';
  const expectedSha = env.EXPECTED_TARGET_SHA ?? '';
  assert(tag, 'RELEASE_TAG is required');
  assert(repo, 'GH_REPO is required');

  const gh = (args, pipeStderr = 'inherit') => execFileSync('gh', args, {
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', pipeStderr],
  });

  const readAssets = deps.readAssets ?? (() => {
    const raw = gh(['release', 'view', tag, '--repo', repo, '--json', 'assets']);
    return JSON.parse(raw).assets ?? [];
  });
  const readCommitSha = deps.readCommitSha ?? (() => gh([
    'api', `repos/${repo}/commits/${encodeURIComponent(`refs/tags/${tag}`)}`, '--jq', '.sha',
  ]).trim());
  const readSums = deps.readSums ?? (() => gh([
    'release', 'download', tag, '--repo', repo, '--pattern', 'SHA256SUMS', '--output', '-',
  ]));

  const assets = await readAssets();
  const result = await evaluateReleaseGate({
    action: env.EVENT_ACTION,
    platforms: mode,
    assets,
    expectedSha,
    readCommitSha,
    readSums,
  });
  process.stderr.write(`release-gate (${result.mode}): ${result.reason}\n`);
  process.stdout.write(`${result.mode} ${result.complete}\n`);
  return result;
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  await main();
}
