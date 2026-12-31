import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { test } from 'node:test';
import { installers } from './installer-proof.mjs';

const publisher = fileURLToPath(new URL('./publish-installers.sh', import.meta.url));
const required = ['obserp-macos-arm64.dmg', 'obserp-linux-amd64.tar.gz', 'obserp-linux-amd64.AppImage'];
// Throwaway OpenSSH keys: one trusted by the test allowed_signers file, one not.
const keys = mkdtempSync(join(tmpdir(), 'publish-installers-keys-'));
process.on('exit', () => rmSync(keys, { recursive: true, force: true }));
for (const name of ['trusted', 'untrusted']) {
  const made = spawnSync('ssh-keygen', ['-q', '-t', 'ed25519', '-N', '', '-C', name, '-f', join(keys, name)], { encoding: 'utf8' });
  assert.equal(made.status, 0, made.stderr);
}
const signers = join(keys, 'allowed_signers');
writeFileSync(signers, `obserp-release namespaces="obserp-release" ${readFileSync(join(keys, 'trusted.pub'), 'utf8').split(' ').slice(0, 2).join(' ')}\n`);
const signing = { RELEASE_SIGNING_KEY: readFileSync(join(keys, 'trusted'), 'utf8'), RELEASE_ALLOWED_SIGNERS: signers };
const noSigners = join(keys, 'no_signers');
writeFileSync(noSigners, '# no key yet\n\n');
const fakeGh = `#!/usr/bin/env node
const fs = require('node:fs');
const path = require('node:path');
const args = process.argv.slice(2);
const release = process.env.FAKE_RELEASE;
fs.appendFileSync(path.join(release, 'calls'), JSON.stringify(args) + '\\n');
if (args[0] === 'api') {
  console.log(process.env.MOVED_TAG ? 'different-sha' : process.env.EXPECTED_TARGET_SHA);
} else if (args[1] === 'upload') {
  for (const file of args.slice(3).filter(arg => !arg.startsWith('--'))) fs.copyFileSync(file, path.join(release, path.basename(file)));
} else if (args[1] === 'download') {
  const dest = args[args.indexOf('--dir') + 1];
  for (const file of fs.readdirSync(release).filter(name => name !== 'calls')) fs.copyFileSync(path.join(release, file), path.join(dest, file));
  if (process.env.CORRUPT_DOWNLOAD) fs.writeFileSync(path.join(dest, 'obserp-macos-arm64.dmg'), 'corrupted');
} else if (args.includes('isDraft')) {
  console.log(process.env.PUBLISHED_RELEASE ? 'false' : 'true');
} else if (args.includes('assets')) {
  for (const file of fs.readdirSync(release).filter(name => name !== 'calls')) console.log(file + '\\thttps://assets.invalid/' + file);
}
`;

function exercise({ windows = false, missing = false, ...flags } = {}) {
  const root = mkdtempSync(join(tmpdir(), 'publish-installers-test-'));
  const release = join(root, 'release');
  const bin = join(root, 'bin');
  mkdirSync(join(root, 'dist'));
  mkdirSync(bin);
  mkdirSync(release);
  for (const file of required.filter((_, index) => !missing || index !== 0)) writeFileSync(join(root, 'dist', file), 'fake installer');
  if (windows) writeFileSync(join(root, 'dist/obserp-windows-x64-setup.exe'), 'fake Windows installer');
  if (flags.REQUIRE_TRUSTED_SIGNING === '1') for (const [kind, { job, files }] of Object.entries(installers)) {
    const proof = { format: 1, artifact: kind, job, sha: 'a'.repeat(40), tree: 'b'.repeat(40), runId: 101, runAttempt: 1, trustedSigning: true,
      files: Object.fromEntries(files.map(file => [file, createHash('sha256').update(file.includes('windows') ? 'fake Windows installer' : 'fake installer').digest('hex')])) };
    writeFileSync(join(root, 'dist', `${kind}-proof.json`), JSON.stringify(proof));
  }
  writeFileSync(join(bin, 'gh'), fakeGh);
  chmodSync(join(bin, 'gh'), 0o755);
  writeFileSync(join(bin, 'curl'), '#!/bin/sh\nprintf "%s" "${BAD_ASSET_URL:-200}"\n');
  chmodSync(join(bin, 'curl'), 0o755);
  try {
    const result = spawnSync('bash', [publisher], { cwd: root, encoding: 'utf8', env: { ...process.env,
      PATH: `${bin}:${process.env.PATH}`, FAKE_RELEASE: release, GH_REPO: 'example/repo', RELEASE_TAG: 'boombignose-v0.0.0', EXPECTED_TARGET_SHA: 'a'.repeat(40), EXPECTED_TARGET_TREE: 'b'.repeat(40), GH_TOKEN: '', ...signing, ...flags,
    } });
    const uploaded = readdirSync(release).filter(file => file !== 'calls');
    return { ...result, uploaded, published: Object.fromEntries(uploaded.map(file => [file, readFileSync(join(release, file), 'utf8')])),
      calls: existsSync(join(release, 'calls')) ? readFileSync(join(release, 'calls'), 'utf8').trim().split('\n').map(line => JSON.parse(line)) : [] };
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
}

test('shared publisher verifies checksums, draft and URLs with optional Windows absent', () => {
  const result = exercise();
  assert.equal(result.status, 0, result.stderr);
  assert.deepEqual(result.uploaded.sort(), [...required, ...required.map(file => `${file}.cdx.json`), 'SHA256SUMS', 'SHA256SUMS.sig'].sort());
  assert.match(result.stdout, /leaving it a draft/);
});

test('each uploaded SBOM describes its installer bytes and is covered by the signed SHA256SUMS', () => {
  const result = exercise({ windows: true });
  assert.equal(result.status, 0, result.stderr);
  const listed = result.published.SHA256SUMS.trim().split('\n').map(line => line.split('  ')[1]);
  const installers = ['obserp-windows-x64-setup.exe', ...required];
  assert.deepEqual(listed, [...installers, ...installers.map(file => `${file}.cdx.json`)]);
  for (const file of installers) {
    const sbom = JSON.parse(result.published[`${file}.cdx.json`]);
    const bytes = file.includes('windows') ? 'fake Windows installer' : 'fake installer';
    assert.equal(sbom.bomFormat, 'CycloneDX');
    assert.deepEqual(sbom.metadata.component.hashes, [{ alg: 'SHA-256', content: createHash('sha256').update(bytes).digest('hex') }]);
  }
  assert.match(result.published['SHA256SUMS.sig'], /^-----BEGIN SSH SIGNATURE-----/);
});

test('a release upload without a trusted signing key fails closed before upload', () => {
  for (const [flags, reason] of [[{ RELEASE_SIGNING_KEY: '' }, /RELEASE_SIGNING_KEY is not configured/],
    [{ RELEASE_SIGNING_KEY: readFileSync(join(keys, 'untrusted'), 'utf8') }, /does not verify against the trusted key/],
    [{ RELEASE_ALLOWED_SIGNERS: noSigners }, /no trusted release signing key/]]) {
    const result = exercise({ windows: true, ...flags });
    assert.notEqual(result.status, 0);
    assert.match(result.stderr, reason);
    assert.deepEqual(result.uploaded, []);
  }
});

test('the checked-in allowed_signers file trusts exactly one obserp-release ed25519 key', () => {
  const lines = readFileSync(fileURLToPath(new URL('../release-allowed-signers', import.meta.url)), 'utf8')
    .split('\n').filter(line => line.trim() && !line.trimStart().startsWith('#'));
  assert.equal(lines.length, 1);
  assert.match(lines[0], /^obserp-release namespaces="obserp-release" ssh-ed25519 AAAA[0-9A-Za-z+/]+={0,2}( .*)?$/);
});

test('shared publisher includes Windows when available', () => {
  const result = exercise({ windows: true });
  assert.equal(result.status, 0, result.stderr);
  assert(result.uploaded.includes('obserp-windows-x64-setup.exe'));
});

test('trusted publication requires Windows along with the other installers', () => {
  const missing = exercise({ REQUIRE_TRUSTED_SIGNING: '1' });
  assert.notEqual(missing.status, 0);
  assert.deepEqual(missing.uploaded, []);
  assert.equal(exercise({ windows: true, REQUIRE_TRUSTED_SIGNING: '1' }).status, 0);
});

test('missing mandatory installer prevents upload', () => {
  assert.equal(exercise({ missing: true }).status, 1);
});

test('moved tag prevents upload', () => {
  const result = exercise({ MOVED_TAG: '1' });
  assert.notEqual(result.status, 0);
  assert.deepEqual(result.uploaded, []);
});

test('corrupt release download fails checksum verification', () => {
  const result = exercise({ CORRUPT_DOWNLOAD: '1' });
  assert.notEqual(result.status, 0);
  assert.match(result.stdout, /FAILED/);
});

test('published release fails the draft gate', () => {
  const result = exercise({ PUBLISHED_RELEASE: '1' });
  assert.notEqual(result.status, 0);
  assert.deepEqual(result.uploaded, []);
});

test('unavailable asset URL fails publication checks', () => {
  assert.notEqual(exercise({ BAD_ASSET_URL: '404' }).status, 0);
});
