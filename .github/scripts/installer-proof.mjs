#!/usr/bin/env node
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { createReadStream, lstatSync, mkdirSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

export const installers = {
  'macos-dmg': { job: 'macos', files: ['obserp-macos-arm64.dmg'] },
  'linux-tarball': { job: 'linux', files: ['obserp-linux-amd64.tar.gz', 'obserp-linux-amd64.AppImage'] },
  'windows-setup': { job: 'windows', files: ['obserp-windows-x64-setup.exe'] },
};
/** CycloneDX SBOM published beside each installer and listed in SHA256SUMS. */
export const sbomName = file => `${file}.cdx.json`;
export const validSha = value => /^[a-f0-9]{40}$/.test(value ?? '');

export async function installerHashes(kind, root) {
  assert(installers[kind], 'Unknown installer artifact');
  const hashes = {};
  for (const file of installers[kind].files) {
    const path = join(root, file);
    const stat = lstatSync(path);
    assert(stat.isFile() && stat.size > 0, `Invalid installer ${file}`);
    const hash = createHash('sha256');
    for await (const chunk of createReadStream(path)) hash.update(chunk);
    hashes[file] = hash.digest('hex');
  }
  return hashes;
}

export async function writeProof(kind, root, env = process.env) {
  assert(installers[kind] && env.GITHUB_JOB === installers[kind].job, 'Installer proof job differs from its smoke job');
  const git = ref => execFileSync('git', ['rev-parse', ref], { encoding: 'utf8' }).trim();
  const proof = { format: 1, artifact: kind, job: env.GITHUB_JOB, sha: git('HEAD'), tree: git('HEAD^{tree}'),
    runId: Number(env.GITHUB_RUN_ID), runAttempt: Number(env.GITHUB_RUN_ATTEMPT), files: await installerHashes(kind, root) };
  // Written only after the platform job's required publisher/notarization checks.
  if (env.REQUIRE_TRUSTED_SIGNING === '1') proof.trustedSigning = true;
  assert(validSha(proof.sha) && validSha(proof.tree), 'Invalid checked-out source');
  assert(Number.isSafeInteger(proof.runId) && proof.runId > 0 && Number.isSafeInteger(proof.runAttempt) && proof.runAttempt > 0, 'Invalid workflow run identity');
  mkdirSync('dist', { recursive: true });
  writeFileSync(`dist/${kind}-proof.json`, `${JSON.stringify(proof)}\n`);
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  assert.equal(process.argv.length, 4, 'Usage: installer-proof.mjs ARTIFACT ROOT');
  await writeProof(process.argv[2], process.argv[3]);
}
