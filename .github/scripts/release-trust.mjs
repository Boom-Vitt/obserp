#!/usr/bin/env node
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { lstatSync, readFileSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import { installerHashes, installers, sbomName, validSha } from './installer-proof.mjs';

const kinds = Object.keys(installers);
const files = Object.values(installers).flatMap(installer => installer.files);
const installerOrder = ['windows-setup', 'macos-dmg', 'linux-tarball'].flatMap(kind => installers[kind].files);
const sboms = installerOrder.map(sbomName);
// SHA256SUMS lists the installers, then one CycloneDX SBOM per installer.
const checksumFiles = [...installerOrder, ...sboms];
const checksumsHash = hashes => createHash('sha256')
  .update(checksumFiles.map(file => `${hashes[file]}  ${file}\n`).join('')).digest('hex');
const validSource = value => typeof value === 'string' && validSha(value);
const validHash = value => typeof value === 'string' && /^[a-f0-9]{64}$/.test(value);
const sameKeys = (object, expected) => object !== null && typeof object === 'object' && !Array.isArray(object) &&
  Object.keys(object).sort().join('\0') === [...expected].sort().join('\0');

function validateProofs(proofs, tree) {
  assert(sameKeys(proofs, kinds), 'All three installer smoke proofs are required');
  for (const [kind, installer] of Object.entries(installers)) {
    const proof = proofs[kind];
    assert(proof?.format === 1 && proof.artifact === kind && proof.job === installer.job,
      `Invalid installer smoke proof: ${kind}`);
    assert(validSource(proof.sha) && validSource(proof.tree) && proof.tree === tree,
      `Installer proof source tree differs from the release: ${kind}`);
    assert(Number.isSafeInteger(proof.runId) && proof.runId > 0 &&
      Number.isSafeInteger(proof.runAttempt) && proof.runAttempt > 0,
    `Invalid workflow run identity: ${kind}`);
    assert(sameKeys(proof.files, installer.files) && Object.values(proof.files).every(validHash),
      `Invalid installer proof file hashes: ${kind}`);
    if (kind !== 'linux-tarball') {
      assert(proof.trustedSigning === true, `Installer has no verified publisher signing: ${kind}`);
    }
  }
}

/** Proofs may come from an equivalent source commit; the release SHA is bound separately. */
export function createTrust(proofs, expectedSha, expectedTree, hashes) {
  assert(validSource(expectedSha) && validSource(expectedTree), 'Invalid release source SHA or tree');
  validateProofs(proofs, expectedTree);
  assert(sameKeys(hashes, [...files, ...sboms]) && Object.values(hashes).every(validHash), 'Invalid release installer or SBOM hashes');
  for (const proof of Object.values(proofs)) {
    for (const [file, hash] of Object.entries(proof.files)) {
      assert(hashes[file] === hash, `Installer bytes differ from the smoke proof: ${file}`);
    }
  }
  return { format: 2, sha: expectedSha, tree: expectedTree, proofs: structuredClone(proofs),
    sboms: Object.fromEntries(sboms.map(file => [file, hashes[file]])), checksumsSha256: checksumsHash(hashes) };
}

/** GitHub's asset digests bind the remote bytes to the platform smoke/signing proofs. */
export function verifyTrust(release, trust, expectedSha) {
  assert(validSource(expectedSha) && trust?.format === 2 && trust.sha === expectedSha && validSource(trust.tree),
    'Release trust manifest differs from the release source');
  validateProofs(trust.proofs, trust.tree);
  assert(sameKeys(trust.sboms, sboms) && Object.values(trust.sboms).every(validHash),
    'Release trust manifest has no SBOM for every installer');
  const hashes = Object.assign({}, ...Object.values(trust.proofs).map(proof => proof.files), trust.sboms);
  assert(validHash(trust.checksumsSha256) && trust.checksumsSha256 === checksumsHash(hashes),
    'SHA256SUMS trust digest differs from the installer proofs');
  assert(Array.isArray(release?.assets), 'Release assets are missing');
  const releaseAssets = release.assets.filter(asset => !String(asset?.name ?? '').startsWith('_stage-'));
  for (const proof of Object.values(trust.proofs)) {
    for (const [file, hash] of Object.entries(proof.files)) {
      const matches = releaseAssets.filter(asset => asset?.name === file);
      assert(matches.length === 1 && matches[0].digest === `sha256:${hash}`,
        `Published installer digest differs from the smoke proof: ${file}`);
    }
  }
  for (const [file, hash] of Object.entries(trust.sboms)) {
    const matches = releaseAssets.filter(asset => asset?.name === file);
    assert(matches.length === 1 && matches[0].digest === `sha256:${hash}`, `Published SBOM digest differs from the trust manifest: ${file}`);
  }
  const checksums = releaseAssets.filter(asset => asset?.name === 'SHA256SUMS');
  assert(checksums.length === 1 && checksums[0].digest === `sha256:${trust.checksumsSha256}`,
    'Published SHA256SUMS digest differs from the installer proofs');
  return true;
}

function readMetadata(path, maxBytes) {
  const stat = lstatSync(path);
  assert(stat.isFile() && stat.size > 0 && stat.size <= maxBytes, 'Invalid release metadata file');
  return readFileSync(path);
}
const readJson = (path, maxBytes) => JSON.parse(readMetadata(path, maxBytes).toString('utf8'));

export async function main(args = process.argv.slice(2)) {
  assert(args.length === 4, 'Usage: release-trust.mjs create ROOT SHA TREE | verify RELEASE_JSON TRUST_JSON SHA');
  const [mode, first, second, third] = args;
  if (mode === 'create') {
    const proofs = Object.fromEntries(kinds.map(kind => [kind, readJson(join(first, `${kind}-proof.json`), 8192)]));
    const hashes = Object.assign({}, ...await Promise.all(kinds.map(kind => installerHashes(kind, first))),
      ...sboms.map(file => ({ [file]: createHash('sha256').update(readMetadata(join(first, file), 32 * 1024 * 1024)).digest('hex') })));
    const trust = createTrust(proofs, second, third, hashes);
    const actualChecksums = createHash('sha256').update(readMetadata(join(first, 'SHA256SUMS'), 8192)).digest('hex');
    assert(actualChecksums === trust.checksumsSha256, 'SHA256SUMS bytes differ from the installer proofs');
    writeFileSync(join(first, 'INSTALLER-TRUST.json'), `${JSON.stringify(trust)}\n`);
  } else {
    assert(mode === 'verify', 'Unknown release trust operation');
    verifyTrust(readJson(first, 2 * 1024 * 1024), readJson(second, 32 * 1024), third);
    console.log('Published installer digests match the trusted platform smoke proofs.');
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) await main();
