import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { test } from 'node:test';
import { installers, sbomName } from './installer-proof.mjs';
import { createTrust, verifyTrust } from './release-trust.mjs';

const sha = 'a'.repeat(40);
const tree = 'b'.repeat(40);
const equivalentSha = 'c'.repeat(40);
const changedTree = 'd'.repeat(40);
const cli = fileURLToPath(new URL('./release-trust.mjs', import.meta.url));
const installerFiles = ['obserp-windows-x64-setup.exe', 'obserp-macos-arm64.dmg',
  'obserp-linux-amd64.tar.gz', 'obserp-linux-amd64.AppImage'];
const checksumFiles = [...installerFiles, ...installerFiles.map(sbomName)];

function fixture() {
  const hashes = {};
  const bytes = {};
  const proofs = {};
  for (const [kind, installer] of Object.entries(installers)) {
    for (const file of installer.files) {
      bytes[file] = `smoke-tested installer: ${file}`;
      hashes[file] = createHash('sha256').update(bytes[file]).digest('hex');
    }
    proofs[kind] = { format: 1, artifact: kind, job: installer.job, sha, tree,
      runId: 101, runAttempt: 2, files: Object.fromEntries(installer.files.map(file => [file, hashes[file]])),
      ...(kind !== 'linux-tarball' && { trustedSigning: true }) };
  }
  for (const file of installerFiles) {
    bytes[sbomName(file)] = `{"bomFormat":"CycloneDX","installer":"${file}"}`;
    hashes[sbomName(file)] = createHash('sha256').update(bytes[sbomName(file)]).digest('hex');
  }
  bytes.SHA256SUMS = checksumFiles.map(file => `${hashes[file]}  ${file}\n`).join('');
  const checksumsSha256 = createHash('sha256').update(bytes.SHA256SUMS).digest('hex');
  return { proofs, hashes, bytes, checksumsSha256,
    release: { assets: [...Object.entries(hashes).map(([name, hash]) => ({ name, digest: `sha256:${hash}` })),
      { name: 'SHA256SUMS', digest: `sha256:${checksumsSha256}` }] } };
}

test('trusted platform proofs bind all four installers to the release SHA and GitHub digests', () => {
  const f = fixture();
  const trust = createTrust(f.proofs, sha, tree, f.hashes);
  const sboms = Object.fromEntries(installerFiles.map(file => [sbomName(file), f.hashes[sbomName(file)]]));
  assert.deepEqual(trust, { format: 2, sha, tree, proofs: f.proofs, sboms, checksumsSha256: f.checksumsSha256 });
  assert.equal(verifyTrust(f.release, trust, sha), true);
  assert.equal(trust.proofs['linux-tarball'].trustedSigning, undefined);
});

test('equivalent-tree reuse binds the target release SHA separately from the smoke source commit', () => {
  const f = fixture();
  for (const proof of Object.values(f.proofs)) proof.sha = equivalentSha;
  const trust = createTrust(f.proofs, sha, tree, f.hashes);
  assert.equal(trust.sha, sha);
  assert.equal(verifyTrust(f.release, trust, sha), true);
});

test('legacy manifests and any missing platform proof fail closed', () => {
  const f = fixture();
  assert.throws(() => verifyTrust(f.release, {}, sha), /manifest differs/);
  const { sboms, ...legacy } = createTrust(f.proofs, sha, tree, f.hashes);
  assert.ok(sboms);
  assert.throws(() => verifyTrust(f.release, { ...legacy, format: 1 }, sha), /manifest differs/);
  assert.throws(() => verifyTrust(f.release, legacy, sha), /no SBOM for every installer/);
  for (const kind of Object.keys(installers)) {
    const proofs = { ...f.proofs };
    delete proofs[kind];
    assert.throws(() => createTrust(proofs, sha, tree, f.hashes), /All three/);
    assert.throws(() => verifyTrust(f.release, { format: 2, sha, tree, proofs }, sha), /All three/);
  }
});

test('macOS and Windows require explicit verified publisher signing', () => {
  for (const kind of ['macos-dmg', 'windows-setup']) {
    for (const trustedSigning of [undefined, false, 'true', 1]) {
      const f = fixture();
      f.proofs[kind].trustedSigning = trustedSigning;
      assert.throws(() => createTrust(f.proofs, sha, tree, f.hashes), /no verified publisher signing/);
      assert.throws(() => verifyTrust(f.release, { format: 2, sha, tree, proofs: f.proofs }, sha), /no verified publisher signing/);
    }
  }
});

test('proof kind, platform job, source identity, and workflow identity must match their contracts', () => {
  for (const change of [
    p => { p.format = 2; },
    p => { p.artifact = 'linux-tarball'; },
    p => { p.job = 'linux'; },
    p => { p.sha = 'invalid'; },
    p => { p.sha = [sha]; },
    p => { p.tree = changedTree; },
    p => { p.runId = 0; },
    p => { p.runId = '101'; },
    p => { p.runAttempt = 1.5; },
  ]) {
    const f = fixture();
    change(f.proofs['macos-dmg']);
    assert.throws(() => createTrust(f.proofs, sha, tree, f.hashes));
    assert.throws(() => verifyTrust(f.release, { format: 2, sha, tree, proofs: f.proofs }, sha));
  }
});

test('proof file sets and hashes must match the exact installer bytes', () => {
  for (const change of [
    files => { files.extra = 'f'.repeat(64); },
    files => { delete files['obserp-macos-arm64.dmg']; },
    files => { files['obserp-macos-arm64.dmg'] = 'not-a-hash'; },
    files => { files['obserp-macos-arm64.dmg'] = 'f'.repeat(64); },
  ]) {
    const f = fixture();
    change(f.proofs['macos-dmg'].files);
    assert.throws(() => createTrust(f.proofs, sha, tree, f.hashes));
  }
});

test('a moved release SHA or changed proof tree cannot retain trusted provenance', () => {
  const f = fixture();
  const trust = createTrust(f.proofs, sha, tree, f.hashes);
  assert.throws(() => verifyTrust(f.release, trust, equivalentSha), /manifest differs/);
  trust.tree = changedTree;
  assert.throws(() => verifyTrust(f.release, trust, sha), /source tree differs/);
  assert.throws(() => createTrust(f.proofs, sha, changedTree, f.hashes), /source tree differs/);
  assert.throws(() => createTrust(f.proofs, 'bad-sha', tree, f.hashes), /Invalid release source/);
  assert.throws(() => createTrust(f.proofs, sha, [tree], f.hashes), /Invalid release source/);
});

test('remote assets need one exact SHA-256 digest for every proven installer', () => {
  for (const change of [
    assets => { assets[0].digest = `sha256:${'f'.repeat(64)}`; },
    assets => { delete assets[0].digest; },
    assets => { assets.splice(1, 1); },
    assets => { assets.push({ ...assets[0] }); },
  ]) {
    const f = fixture();
    const trust = createTrust(f.proofs, sha, tree, f.hashes);
    change(f.release.assets);
    assert.throws(() => verifyTrust(f.release, trust, sha), /Published installer digest differs/);
  }
});

test('every installer SBOM needs one remote digest matching the trust manifest and SHA256SUMS', () => {
  for (const change of [
    assets => { assets.find(asset => asset.name.endsWith('.cdx.json')).digest = `sha256:${'f'.repeat(64)}`; },
    assets => { assets.splice(assets.findIndex(asset => asset.name.endsWith('.cdx.json')), 1); },
    assets => { assets.push({ ...assets.find(asset => asset.name.endsWith('.cdx.json')) }); },
  ]) {
    const f = fixture();
    const trust = createTrust(f.proofs, sha, tree, f.hashes);
    change(f.release.assets);
    assert.throws(() => verifyTrust(f.release, trust, sha), /Published SBOM digest differs/);
  }
  const f = fixture();
  const trust = createTrust(f.proofs, sha, tree, f.hashes);
  trust.sboms[sbomName('obserp-macos-arm64.dmg')] = 'f'.repeat(64);
  assert.throws(() => verifyTrust(f.release, trust, sha), /SHA256SUMS trust digest differs/);
  const partial = { ...f.hashes };
  delete partial[sbomName('obserp-linux-amd64.AppImage')];
  assert.throws(() => createTrust(f.proofs, sha, tree, partial), /Invalid release installer or SBOM hashes/);
});

test('SHA256SUMS needs a unique remote digest matching the canonical installer checksums', () => {
  for (const change of [
    assets => { assets.find(asset => asset.name === 'SHA256SUMS').digest = `sha256:${'f'.repeat(64)}`; },
    assets => { delete assets.find(asset => asset.name === 'SHA256SUMS').digest; },
    assets => { assets.pop(); },
    assets => { assets.push({ ...assets.at(-1) }); },
  ]) {
    const f = fixture();
    const trust = createTrust(f.proofs, sha, tree, f.hashes);
    change(f.release.assets);
    assert.throws(() => verifyTrust(f.release, trust, sha), /Published SHA256SUMS digest differs/);
  }
  for (const checksumsSha256 of [undefined, 'invalid', 'f'.repeat(64)]) {
    const f = fixture();
    const trust = { ...createTrust(f.proofs, sha, tree, f.hashes), checksumsSha256 };
    assert.throws(() => verifyTrust(f.release, trust, sha), /SHA256SUMS trust digest differs/);
  }
});

function cliFixture(t) {
  const root = mkdtempSync(join(tmpdir(), 'release-trust-test-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const f = fixture();
  for (const [file, bytes] of Object.entries(f.bytes)) writeFileSync(join(root, file), bytes);
  for (const [kind, proof] of Object.entries(f.proofs)) writeFileSync(join(root, `${kind}-proof.json`), JSON.stringify(proof));
  const run = (...args) => spawnSync(process.execPath, [cli, ...args], { encoding: 'utf8' });
  return { ...f, root, run };
}

test('CLI creates the manifest from actual installer files and verifies GitHub release JSON', t => {
  const f = cliFixture(t);
  const created = f.run('create', f.root, sha, tree);
  assert.equal(created.status, 0, created.stderr);
  const manifestPath = join(f.root, 'INSTALLER-TRUST.json');
  assert.deepEqual(JSON.parse(readFileSync(manifestPath, 'utf8')), createTrust(f.proofs, sha, tree, f.hashes));
  const releasePath = join(f.root, 'release.json');
  writeFileSync(releasePath, JSON.stringify(f.release));
  const verified = f.run('verify', releasePath, manifestPath, sha);
  assert.equal(verified.status, 0, verified.stderr);
  assert.match(verified.stdout, /digests match/);
});

test('CLI rejects missing or oversized proofs and an installer changed after its smoke test', t => {
  const f = cliFixture(t);
  const proofPath = join(f.root, 'macos-dmg-proof.json');
  writeFileSync(proofPath, ' '.repeat(8193));
  assert.notEqual(f.run('create', f.root, sha, tree).status, 0);
  rmSync(proofPath);
  assert.notEqual(f.run('create', f.root, sha, tree).status, 0);
  writeFileSync(proofPath, JSON.stringify(f.proofs['macos-dmg']));
  writeFileSync(join(f.root, 'obserp-windows-x64-setup.exe'), 'unsigned replacement');
  const changed = f.run('create', f.root, sha, tree);
  assert.notEqual(changed.status, 0);
  assert.match(changed.stderr, /bytes differ from the smoke proof/);
});

test('CLI refuses a release directory without every installer SBOM', t => {
  const f = cliFixture(t);
  rmSync(join(f.root, sbomName('obserp-windows-x64-setup.exe')));
  assert.notEqual(f.run('create', f.root, sha, tree).status, 0);
});

test('CLI rejects missing or altered SHA256SUMS, including a different line order', t => {
  const f = cliFixture(t);
  const checksumPath = join(f.root, 'SHA256SUMS');
  rmSync(checksumPath);
  assert.notEqual(f.run('create', f.root, sha, tree).status, 0);
  for (const text of ['corrupted checksum file', f.bytes.SHA256SUMS.trimEnd().split('\n').reverse().join('\n') + '\n']) {
    writeFileSync(checksumPath, text);
    const result = f.run('create', f.root, sha, tree);
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, /SHA256SUMS bytes differ/);
  }
});
