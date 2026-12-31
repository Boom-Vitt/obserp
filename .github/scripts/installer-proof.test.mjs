import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { test } from 'node:test';
import { installerHashes, installers } from './installer-proof.mjs';

const producer = fileURLToPath(new URL('./installer-proof.mjs', import.meta.url));

test('the producer binds exact installer bytes to its checked-out source, run and smoke job', () => {
  const root = mkdtempSync(join(tmpdir(), 'installer-proof-test-'));
  try {
    execFileSync('git', ['init', '--quiet'], { cwd: root });
    writeFileSync(join(root, 'source.txt'), 'fake source');
    execFileSync('git', ['add', 'source.txt'], { cwd: root });
    execFileSync('git', ['-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid', 'commit', '--quiet', '-m', 'test fixture'], { cwd: root });
    mkdirSync(join(root, 'installers'));
    const bytes = Buffer.alloc(256 * 1024, 'fake installer bytes');
    for (const file of installers['linux-tarball'].files) writeFileSync(join(root, 'installers', file), bytes);
    execFileSync(process.execPath, [producer, 'linux-tarball', 'installers'], { cwd: root, env: { ...process.env,
      GITHUB_JOB: 'linux', GITHUB_RUN_ID: '101', GITHUB_RUN_ATTEMPT: '2',
    } });
    const proof = JSON.parse(readFileSync(join(root, 'dist/linux-tarball-proof.json'), 'utf8'));
    const git = ref => execFileSync('git', ['rev-parse', ref], { cwd: root, encoding: 'utf8' }).trim();
    assert.deepEqual(proof, { format: 1, artifact: 'linux-tarball', job: 'linux', sha: git('HEAD'), tree: git('HEAD^{tree}'), runId: 101, runAttempt: 2,
      files: Object.fromEntries(installers['linux-tarball'].files.map(file => [file, createHash('sha256').update(bytes).digest('hex')])) });
    assert.deepEqual(readdirSync(join(root, 'installers')).sort(), [...installers['linux-tarball'].files].sort());
    assert.deepEqual(readdirSync(join(root, 'dist')), ['linux-tarball-proof.json']);
    execFileSync(process.execPath, [producer, 'linux-tarball', 'installers'], { cwd: root, env: { ...process.env,
      GITHUB_JOB: 'linux', GITHUB_RUN_ID: '101', GITHUB_RUN_ATTEMPT: '2', REQUIRE_TRUSTED_SIGNING: '1',
    } });
    assert.deepEqual(JSON.parse(readFileSync(join(root, 'dist/linux-tarball-proof.json'), 'utf8')), { ...proof, trustedSigning: true });
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test('a proof cannot be produced by another platform job', () => {
  const result = spawnSync(process.execPath, [producer, 'macos-dmg', 'dist'], { encoding: 'utf8', env: { ...process.env, GITHUB_JOB: 'linux' } });
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /differs from its smoke job/);
});

test('hashing rejects empty installers and symbolic links', async () => {
  const root = mkdtempSync(join(tmpdir(), 'installer-hash-test-'));
  try {
    const file = join(root, installers['macos-dmg'].files[0]);
    writeFileSync(file, '');
    await assert.rejects(installerHashes('macos-dmg', root), /Invalid installer/);
    rmSync(file);
    writeFileSync(join(root, 'other'), 'fake installer');
    symlinkSync('other', file);
    await assert.rejects(installerHashes('macos-dmg', root), /Invalid installer/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
