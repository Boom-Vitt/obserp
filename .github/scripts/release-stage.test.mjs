import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import {
  chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, symlinkSync, writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { gzipSync } from 'node:zlib';
import test from 'node:test';
import { installers } from './installer-proof.mjs';
import { evaluateReleaseGate, hasAllTenAssets, MACOS_INSTALLER, REQUIRED_ALL_ASSETS, verifyMacosRelease } from './release-gate.mjs';
import { verifyTrust } from './release-trust.mjs';
import {
  extractArchive,
  fetchStage,
  packArchive,
  parseStageAssetName,
  stageAssetName,
  storeStage,
  validReleaseTag,
  validateTarEntries,
} from './release-stage.mjs';

function makeTarGzWithEntries(entries) {
  const blocks = [];
  for (const { name, content = '', typeflag = '0', linkname = '' } of entries) {
    const data = Buffer.from(content, 'utf8');
    const header = Buffer.alloc(512, 0);
    Buffer.from(name, 'utf8').copy(header, 0, 0, 100);
    Buffer.from('0000644\0', 'ascii').copy(header, 100);
    Buffer.from('0000000\0', 'ascii').copy(header, 108);
    Buffer.from('0000000\0', 'ascii').copy(header, 116);
    Buffer.from(`${data.length.toString(8).padStart(11, '0')}\0`, 'ascii').copy(header, 124);
    Buffer.from('00000000000\0', 'ascii').copy(header, 136);
    header.fill(0x20, 148, 156);
    header[156] = typeflag.charCodeAt(0);
    if (linkname) Buffer.from(linkname, 'utf8').copy(header, 157, 0, 100);
    Buffer.from('ustar\0', 'ascii').copy(header, 257);
    Buffer.from('00', 'ascii').copy(header, 263);
    let sum = 0;
    for (let i = 0; i < 512; i++) sum += header[i];
    Buffer.from(`${sum.toString(8).padStart(6, '0')}\0 `, 'ascii').copy(header, 148);
    blocks.push(header);
    if (data.length > 0) {
      const padded = Buffer.alloc(Math.ceil(data.length / 512) * 512, 0);
      data.copy(padded);
      blocks.push(padded);
    }
  }
  blocks.push(Buffer.alloc(1024, 0));
  return gzipSync(Buffer.concat(blocks));
}

function makeFakeGh(releaseDir, { isDraft = true } = {}) {
  const calls = [];
  const gh = args => {
    calls.push(args);
    if (args[0] === 'release' && args[1] === 'view') {
      if (args.includes('isDraft')) return JSON.stringify({ isDraft });
      if (args.includes('assets')) {
        const assets = readdirSync(releaseDir).sort().map(name => ({ name }));
        return JSON.stringify({ assets });
      }
    }
    if (args[0] === 'release' && args[1] === 'upload') {
      const file = args.find(arg => arg.endsWith('.tar.gz'));
      assert.ok(file, `upload missing archive path: ${JSON.stringify(args)}`);
      const target = join(releaseDir, file.split(/[\\/]/).pop());
      writeFileSync(target, readFileSync(file));
      return '';
    }
    if (args[0] === 'release' && args[1] === 'download') {
      const pattern = args[args.indexOf('--pattern') + 1];
      const dir = args[args.indexOf('--dir') + 1];
      const src = join(releaseDir, pattern);
      assert.ok(existsSync(src), `fake gh missing asset ${pattern}`);
      writeFileSync(join(dir, pattern), readFileSync(src));
      return '';
    }
    throw new Error(`Unexpected fake gh args: ${JSON.stringify(args)}`);
  };
  return { gh, calls };
}

test('stage asset names and release tags validate strictly', () => {
  assert.equal(validReleaseTag('boombignose-v2.2.3'), 'boombignose-v2.2.3');
  for (const bad of ['', '../v1', 'v1/v2', '-v1', 'v1..2', 'v1 v2', 'v1;rm']) {
    assert.throws(() => validReleaseTag(bad), /Invalid release tag/, String(bad));
  }
  assert.equal(stageAssetName(999, 1, 'windows-bundle'), '_stage-999-1-windows-bundle.tar.gz');
  assert.deepEqual(parseStageAssetName('_stage-999-2-windows-setup-proof-2.tar.gz'), {
    runId: '999',
    attempt: 2,
    name: 'windows-setup-proof-2',
    assetName: '_stage-999-2-windows-setup-proof-2.tar.gz',
  });
  for (const other of ['obserp-macos-arm64.dmg', '_stage-abc-1-x.tar.gz', '_stage-1-0-x.tar.gz', '_stage-1-1-../x.tar.gz']) {
    assert.equal(parseStageAssetName(other), null, other);
  }
  for (const badName of ['', '../evil', 'a/b', '.hidden', 'a..b', 'a*b', 'x y']) {
    assert.throws(() => stageAssetName(1, 1, badName), /Invalid artifact name/, String(badName));
  }
});

test('storeStage packs and fetchStage restores exact names, globs, and newest attempts', t => {
  const dir = mkdtempSync(join(tmpdir(), 'release-stage-rt-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const work = join(dir, 'work');
  const releaseDir = join(dir, 'release');
  mkdirSync(join(work, 'dist'), { recursive: true });
  mkdirSync(releaseDir, { recursive: true });

  writeFileSync(join(work, 'dist/windows-bundle.tar'), 'bundle-v1');
  writeFileSync(join(work, 'dist/windows-setup-proof.json'), '{"kind":"win","v":1}');
  writeFileSync(join(work, 'dist/linux-tarball-proof.json'), '{"kind":"linux","v":1}');

  const { gh } = makeFakeGh(releaseDir, { isDraft: true });
  const stored = storeStage({
    releaseTag: 'boombignose-v2.2.3',
    repo: 'Boom-Vitt/obserp',
    runId: '5001',
    attempt: '1',
    name: 'windows-bundle',
    paths: 'dist/windows-bundle.tar',
    cwd: work,
    ifNoFilesFound: 'error',
    gh,
  });
  assert.equal(stored.stored, true);
  assert.equal(stored.assetName, '_stage-5001-1-windows-bundle.tar.gz');
  assert.ok(existsSync(join(releaseDir, '_stage-5001-1-windows-bundle.tar.gz')));

  // Attempt 2 overwrites windows-bundle; attempt 1 proofs remain visible to attempt 2.
  writeFileSync(join(work, 'dist/windows-bundle.tar'), 'bundle-v2');
  storeStage({
    releaseTag: 'boombignose-v2.2.3',
    repo: 'Boom-Vitt/obserp',
    runId: '5001',
    attempt: '2',
    name: 'windows-bundle',
    paths: 'dist/windows-bundle.tar',
    cwd: work,
    ifNoFilesFound: 'error',
    gh,
  });
  storeStage({
    releaseTag: 'boombignose-v2.2.3',
    repo: 'Boom-Vitt/obserp',
    runId: '5001',
    attempt: '1',
    name: 'windows-setup-proof-1',
    paths: 'dist/windows-setup-proof.json',
    cwd: work,
    ifNoFilesFound: 'error',
    gh,
  });
  storeStage({
    releaseTag: 'boombignose-v2.2.3',
    repo: 'Boom-Vitt/obserp',
    runId: '5001',
    attempt: '2',
    name: 'linux-tarball-proof-2',
    paths: 'dist/linux-tarball-proof.json',
    cwd: work,
    ifNoFilesFound: 'error',
    gh,
  });
  // Another run's asset must never be picked up.
  writeFileSync(join(releaseDir, '_stage-9999-1-windows-bundle.tar.gz'), 'foreign');

  const exactDest = join(dir, 'exact');
  const exact = fetchStage({
    releaseTag: 'boombignose-v2.2.3',
    repo: 'Boom-Vitt/obserp',
    runId: '5001',
    attempt: '2',
    name: 'windows-bundle',
    dest: exactDest,
    gh,
  });
  assert.deepEqual(exact.map(a => [a.name, a.attempt]), [['windows-bundle', 2]]);
  assert.equal(readFileSync(join(exactDest, 'windows-bundle.tar'), 'utf8'), 'bundle-v2');

  const mergedDest = join(dir, 'merged');
  const proofs = fetchStage({
    releaseTag: 'boombignose-v2.2.3',
    repo: 'Boom-Vitt/obserp',
    runId: '5001',
    attempt: '2',
    pattern: '*-proof-*',
    dest: mergedDest,
    mergeMultiple: true,
    gh,
  });
  assert.deepEqual(proofs.map(a => a.name), ['linux-tarball-proof-2', 'windows-setup-proof-1']);
  assert.equal(readFileSync(join(mergedDest, 'windows-setup-proof.json'), 'utf8'), '{"kind":"win","v":1}');
  assert.equal(readFileSync(join(mergedDest, 'linux-tarball-proof.json'), 'utf8'), '{"kind":"linux","v":1}');

  const splitDest = join(dir, 'split');
  fetchStage({
    releaseTag: 'boombignose-v2.2.3',
    repo: 'Boom-Vitt/obserp',
    runId: '5001',
    attempt: '2',
    pattern: '*-proof-*',
    dest: splitDest,
    mergeMultiple: false,
    gh,
  });
  assert.deepEqual(readdirSync(splitDest).sort(), ['linux-tarball-proof-2', 'windows-setup-proof-1']);

  // localFound=true allows zero remote matches without throwing.
  assert.deepEqual(fetchStage({
    releaseTag: 'boombignose-v2.2.3',
    repo: 'Boom-Vitt/obserp',
    runId: '5001',
    attempt: '2',
    pattern: 'nonexistent-*',
    dest: splitDest,
    localFound: true,
    gh,
  }), []);
  assert.throws(() => fetchStage({
    releaseTag: 'boombignose-v2.2.3',
    repo: 'Boom-Vitt/obserp',
    runId: '5001',
    attempt: '2',
    name: 'missing-artifact',
    dest: splitDest,
    localFound: false,
    gh,
  }), /No staged release artifact/);
});

test('storeStage refuses to upload to a published (non-draft) release', t => {
  const dir = mkdtempSync(join(tmpdir(), 'release-stage-draft-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const work = join(dir, 'work');
  const releaseDir = join(dir, 'release');
  mkdirSync(work, { recursive: true });
  mkdirSync(releaseDir, { recursive: true });
  writeFileSync(join(work, 'installer.exe'), 'payload');

  const { gh, calls } = makeFakeGh(releaseDir, { isDraft: false });
  assert.throws(() => storeStage({
    releaseTag: 'boombignose-v2.2.3',
    repo: 'Boom-Vitt/obserp',
    runId: '5002',
    attempt: '1',
    name: 'windows-setup',
    paths: 'installer.exe',
    cwd: work,
    ifNoFilesFound: 'error',
    gh,
  }), /non-draft/i);
  assert.equal(calls.some(args => args[1] === 'upload'), false);
  assert.deepEqual(readdirSync(releaseDir), []);
});

test('extractArchive rejects path traversal, absolute paths, drive letters, and escaping symlinks', t => {
  const dir = mkdtempSync(join(tmpdir(), 'release-stage-sec-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const dest = join(dir, 'dest');
  mkdirSync(dest, { recursive: true });

  for (const bad of ['../escape.txt', 'a/../../escape.txt', '/etc/passwd', '\\windows\\sys', 'C:/evil.txt', 'good\0bad']) {
    assert.throws(() => validateTarEntries([bad], dest), /Unsafe tar entry/, bad);
  }
  validateTarEntries(['./ok.txt', 'sub/file.bin'], dest);

  // Real crafted tar.gz containing ../escape.txt must be blocked before extraction.
  const traversalArchive = join(dir, 'traversal.tar.gz');
  writeFileSync(traversalArchive, makeTarGzWithEntries([{ name: '../escaped.txt', content: 'pwned' }]));
  assert.throws(() => extractArchive({ archivePath: traversalArchive, dest }), /Unsafe tar entry/);
  assert.equal(existsSync(join(dir, 'escaped.txt')), false);

  // Real crafted tar.gz containing a symlink escaping dest must be rejected.
  const symlinkArchive = join(dir, 'symlink.tar.gz');
  writeFileSync(symlinkArchive, makeTarGzWithEntries([{ name: 'link', typeflag: '2', linkname: '../../outside' }]));
  assert.throws(() => extractArchive({ archivePath: symlinkArchive, dest }), /Unsafe symlink/);

  // Real crafted tar.gz containing FIFO ('6' -> 'p') or char device ('3' -> 'c') must be rejected.
  const fifoArchive = join(dir, 'fifo.tar.gz');
  writeFileSync(fifoArchive, makeTarGzWithEntries([{ name: 'pipe', typeflag: '6' }]));
  assert.throws(() => extractArchive({ archivePath: fifoArchive, dest }), /Unsafe tar entry type/);
  assert.equal(existsSync(join(dest, 'pipe')), false);

  const devArchive = join(dir, 'dev.tar.gz');
  writeFileSync(devArchive, makeTarGzWithEntries([{ name: 'tty', typeflag: '3' }]));
  assert.throws(() => extractArchive({ archivePath: devArchive, dest }), /Unsafe tar entry type/);

  // Directory packing via packArchive round-trips without duplicating nested files,
  // prunes leaf directories whose only files were excluded hidden files, and supports leading '-' filenames.
  const src = join(dir, 'src');
  mkdirSync(join(src, 'nested/secret-only'), { recursive: true });
  writeFileSync(join(src, 'nested/a.txt'), 'hello');
  writeFileSync(join(src, 'nested/-flag.txt'), 'dash-safe');
  writeFileSync(join(src, 'nested/secret-only/.env'), 'SECRET=1');
  symlinkSync('a.txt', join(src, 'nested/same-dir-link'));
  const goodArchive = join(dir, 'good.tar.gz');
  packArchive({ paths: 'nested', cwd: src, includeHidden: false, archivePath: goodArchive });
  const goodDest = join(dir, 'good-dest');
  extractArchive({ archivePath: goodArchive, dest: goodDest });
  assert.equal(readFileSync(join(goodDest, 'a.txt'), 'utf8'), 'hello');
  assert.equal(readFileSync(join(goodDest, '-flag.txt'), 'utf8'), 'dash-safe');
  assert.equal(existsSync(join(goodDest, 'secret-only/.env')), false, 'hidden file in leaf dir must never be packed');

  // A directory containing only hidden files produces zero packable files when includeHidden=false.
  const hiddenOnlyArchive = join(dir, 'hidden-only.tar.gz');
  const hiddenPacked = packArchive({ paths: 'nested/secret-only', cwd: src, includeHidden: false, archivePath: hiddenOnlyArchive });
  assert.deepEqual(hiddenPacked.files, []);
  const releaseDir = join(dir, 'release');
  mkdirSync(releaseDir, { recursive: true });
  const { gh } = makeFakeGh(releaseDir, { isDraft: true });
  assert.throws(() => storeStage({
    releaseTag: 'boombignose-v2.2.3',
    repo: 'Boom-Vitt/obserp',
    runId: '5003',
    attempt: '1',
    name: 'hidden-only',
    paths: 'nested/secret-only',
    cwd: src,
    ifNoFilesFound: 'error',
    includeHidden: false,
    gh,
  }), /No files were found/);
});

test('publish-installers.sh deletes all _stage-* assets after uploading final release assets', t => {
  const root = mkdtempSync(join(tmpdir(), 'publish-stage-cleanup-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const release = join(root, 'release');
  const bin = join(root, 'bin');
  const keys = join(root, 'keys');
  mkdirSync(join(root, 'dist'));
  mkdirSync(release);
  mkdirSync(bin);
  mkdirSync(keys);

  const keygen = spawnSync('ssh-keygen', ['-q', '-t', 'ed25519', '-N', '', '-C', 'trusted', '-f', join(keys, 'trusted')], { encoding: 'utf8' });
  assert.equal(keygen.status, 0, keygen.stderr);
  const signers = join(keys, 'allowed_signers');
  writeFileSync(signers, `obserp-release namespaces="obserp-release" ${readFileSync(join(keys, 'trusted.pub'), 'utf8').split(' ').slice(0, 2).join(' ')}\n`);

  const files = {
    'obserp-windows-x64-setup.exe': 'fake Windows installer',
    'obserp-macos-arm64.dmg': 'fake macOS installer',
    'obserp-linux-amd64.tar.gz': 'fake Linux tarball',
    'obserp-linux-amd64.AppImage': 'fake Linux AppImage',
  };
  for (const [name, body] of Object.entries(files)) writeFileSync(join(root, 'dist', name), body);
  for (const [kind, { job, files: kindFiles }] of Object.entries(installers)) {
    const proof = {
      format: 1,
      artifact: kind,
      job,
      sha: 'a'.repeat(40),
      tree: 'b'.repeat(40),
      runId: 101,
      runAttempt: 1,
      trustedSigning: true,
      files: Object.fromEntries(kindFiles.map(f => [f, createHash('sha256').update(files[f]).digest('hex')])),
    };
    writeFileSync(join(root, 'dist', `${kind}-proof.json`), JSON.stringify(proof));
  }

  // Pre-seed temporary staging assets on the draft release.
  const staged = [
    '_stage-101-1-windows-bundle.tar.gz',
    '_stage-101-1-windows-setup.tar.gz',
    '_stage-101-1-macos-bundle.tar.gz',
    '_stage-101-1-linux-tarball-proof-1.tar.gz',
  ];
  for (const name of staged) writeFileSync(join(release, name), 'temp-stage');

  const fakeGh = `#!/usr/bin/env node
const fs = require('node:fs');
const path = require('node:path');
const args = process.argv.slice(2);
const release = process.env.FAKE_RELEASE;
if (args[0] === 'api') {
  console.log(process.env.EXPECTED_TARGET_SHA);
} else if (args[1] === 'upload') {
  for (const file of args.slice(3).filter(arg => !arg.startsWith('--'))) fs.copyFileSync(file, path.join(release, path.basename(file)));
} else if (args[1] === 'delete-asset') {
  const target = path.join(release, args[3]);
  if (!fs.existsSync(target)) process.exit(1);
  fs.unlinkSync(target);
} else if (args[1] === 'download') {
  const dest = args[args.indexOf('--dir') + 1];
  for (const file of fs.readdirSync(release)) fs.copyFileSync(path.join(release, file), path.join(dest, file));
} else if (args.includes('isDraft')) {
  console.log('true');
} else if (args.includes('assets')) {
  for (const file of fs.readdirSync(release).sort()) {
    if (args.some(a => a.includes('startswith("_stage-")'))) {
      if (file.startsWith('_stage-')) console.log(file);
    } else {
      console.log(file + '\\thttps://assets.invalid/' + file);
    }
  }
}
`;
  writeFileSync(join(bin, 'gh'), fakeGh);
  chmodSync(join(bin, 'gh'), 0o755);
  writeFileSync(join(bin, 'curl'), '#!/bin/sh\nprintf "200"\n');
  chmodSync(join(bin, 'curl'), 0o755);

  const publisher = fileURLToPath(new URL('./publish-installers.sh', import.meta.url));
  const result = spawnSync('bash', [publisher], {
    cwd: root,
    encoding: 'utf8',
    env: {
      ...process.env,
      PATH: `${bin}:${process.env.PATH}`,
      FAKE_RELEASE: release,
      GH_REPO: 'example/repo',
      RELEASE_TAG: 'boombignose-v2.2.3',
      EXPECTED_TARGET_SHA: 'a'.repeat(40),
      EXPECTED_TARGET_TREE: 'b'.repeat(40),
      REQUIRE_TRUSTED_SIGNING: '1',
      GH_TOKEN: '',
      RELEASE_SIGNING_KEY: readFileSync(join(keys, 'trusted'), 'utf8'),
      RELEASE_ALLOWED_SIGNERS: signers,
    },
  });
  assert.equal(result.status, 0, result.stderr);
  const remaining = readdirSync(release);
  assert.deepEqual(remaining.filter(name => name.startsWith('_stage-')), [], 'all _stage-* assets must be deleted');
  assert.ok(remaining.includes('SHA256SUMS'));
  assert.ok(remaining.includes('SHA256SUMS.sig'));
  assert.ok(remaining.includes('INSTALLER-TRUST.json'));
});

test('release-gate and release-trust ignore _stage-* assets if present mid-run', async () => {
  const sha = 'a'.repeat(40);
  const tree = 'b'.repeat(40);
  const dmgHash = createHash('sha256').update('dmg').digest('hex');
  const stageNoise = { name: '_stage-999-1-windows-setup.tar.gz', digest: `sha256:${'c'.repeat(64)}` };

  const tenAssets = [...REQUIRED_ALL_ASSETS.map(name => ({ name, digest: `sha256:${dmgHash}` })), stageNoise];
  assert.equal(hasAllTenAssets(tenAssets), true);
  const gateAll = await evaluateReleaseGate({
    action: 'published',
    platforms: 'all',
    assets: tenAssets,
    expectedSha: sha,
    readCommitSha: async () => sha,
    readSums: async () => '',
  });
  assert.equal(gateAll.complete, true);

  const macCheck = verifyMacosRelease([
    { name: MACOS_INSTALLER, digest: `sha256:${dmgHash}` },
    { name: 'SHA256SUMS', digest: `sha256:${'d'.repeat(64)}` },
    stageNoise,
  ], `${dmgHash}  ${MACOS_INSTALLER}\n`);
  assert.equal(macCheck.ok, true);

  const hashes = {};
  const proofs = {};
  for (const [kind, { job, files }] of Object.entries(installers)) {
    const fileHashes = {};
    for (const f of files) {
      const h = createHash('sha256').update(f).digest('hex');
      fileHashes[f] = h;
      hashes[f] = h;
    }
    proofs[kind] = { format: 1, artifact: kind, job, sha, tree, runId: 10, runAttempt: 1, trustedSigning: true, files: fileHashes };
  }
  const installerOrder = ['windows-setup', 'macos-dmg', 'linux-tarball'].flatMap(kind => installers[kind].files);
  const sboms = Object.fromEntries(installerOrder.map(f => [`${f}.cdx.json`, createHash('sha256').update(`${f}.cdx.json`).digest('hex')]));
  const allHashes = { ...hashes, ...sboms };
  const checksumsSha256 = createHash('sha256')
    .update([...installerOrder, ...Object.keys(sboms)].map(f => `${allHashes[f]}  ${f}\n`).join(''))
    .digest('hex');
  const trust = { format: 2, sha, tree, proofs, sboms, checksumsSha256 };
  const release = {
    assets: [
      ...Object.entries(allHashes).map(([name, h]) => ({ name, digest: `sha256:${h}` })),
      { name: 'SHA256SUMS', digest: `sha256:${checksumsSha256}` },
      stageNoise,
    ],
  };
  assert.equal(verifyTrust(release, trust, sha), true);
});

test('workflow contracts: zero GitHub Actions artifact storage on release runs and read-only PR bundles', t => {
  const read = rel => readFileSync(new URL(rel, import.meta.url), 'utf8');
  const storeAction = read('../actions/store-artifact/action.yml');
  const fetchAction = read('../actions/fetch-artifact/action.yml');
  const releaseWf = read('../workflows/obserp-release.yml');
  const installersWf = read('../workflows/obserp-installers.yml');
  const prCiWf = read('../workflows/pr-ci.yml');
  const prBundlesWf = read('../workflows/obserp-pr-bundles.yml');

  // Every actions/upload-artifact step in store-artifact must be gated on inputs.release-tag == ''.
  const uploadSteps = storeAction.split('\n    - ').slice(1).filter(s => s.includes('actions/upload-artifact@'));
  assert.ok(uploadSteps.length >= 2);
  for (const step of uploadSteps) assert.match(step, /inputs\.release-tag == ''/);
  assert.match(storeAction, /release-stage\.mjs" store/);

  // Every actions/download-artifact step in fetch-artifact must be gated on inputs.release-tag == ''.
  const downloadSteps = fetchAction.split('\n    - ').slice(1).filter(s => s.includes('actions/download-artifact@'));
  assert.equal(downloadSteps.length, 1);
  assert.match(downloadSteps[0], /inputs\.release-tag == ''/);
  assert.match(fetchAction, /release-stage\.mjs" fetch/);

  // obserp-release.yml: push tag creates draft release and emits release-tag; build passes release-tag with contents: write; publish passes release-tag.
  const decideMatch = releaseWf.match(/      - id: decide\n[\s\S]*?        run: \|\n([\s\S]*?)\n\n  reuse:/);
  assert.ok(decideMatch, 'decide script missing');
  const decideScript = decideMatch[1].replace(/^ {10}/gm, '');

  const dir = mkdtempSync(join(tmpdir(), 'release-decide-push-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const binDir = join(dir, 'bin');
  mkdirSync(binDir, { recursive: true });
  const ghLog = join(dir, 'gh.log');
  const outFile = join(dir, 'out.txt');
  writeFileSync(ghLog, '');
  writeFileSync(outFile, '');
  writeFileSync(join(binDir, 'gh'), `#!/bin/sh
printf '%s\\n' "$*" >> "${ghLog}"
if [ "$1" = "release" ] && [ "$2" = "view" ]; then
  if [ "\${RELEASE_API_ERR:-0}" = "1" ]; then
    echo "HTTP 502: Bad Gateway" >&2
    exit 1
  fi
  if [ "\${RELEASE_EXISTS:-0}" = "1" ]; then
    if echo "$*" | grep -q isDraft; then
      printf '%s\\n' "\${RELEASE_IS_DRAFT:-true}"
    fi
    exit 0
  fi
  echo "release not found" >&2
  exit 1
fi
exit 0
`);
  chmodSync(join(binDir, 'gh'), 0o755);
  const scriptPath = join(dir, 'decide.sh');
  writeFileSync(scriptPath, decideScript);

  const runDecide = extraEnv => {
    writeFileSync(ghLog, '');
    writeFileSync(outFile, '');
    const res = spawnSync('sh', [scriptPath], {
      encoding: 'utf8',
      env: {
        ...process.env,
        PATH: `${binDir}:${process.env.PATH}`,
        GITHUB_OUTPUT: outFile,
        GH_TOKEN: 't',
        GH_REPO: 'Boom-Vitt/obserp',
        EVENT_NAME: 'push',
        EVENT_ACTION: '',
        RELEASE_TAG: '',
        DISPATCH_RELEASE_TAG: '',
        WORKFLOW_REF: 'refs/tags/boombignose-v2.2.3',
        EXPECTED_TARGET_SHA: 'a'.repeat(40),
        OBSERP_RELEASE_PLATFORMS: 'all',
        RELEASE_EXISTS: '0',
        ...extraEnv,
      },
    });
    return {
      ...res,
      ghCalls: readFileSync(ghLog, 'utf8').trim().split('\n').filter(Boolean),
      output: readFileSync(outFile, 'utf8'),
    };
  };

  // Case 1: tag push when release does not exist (404 / release not found) -> creates draft release and outputs release-tag.
  const created = runDecide({ RELEASE_EXISTS: '0' });
  assert.equal(created.status, 0, created.stderr);
  assert.ok(created.ghCalls.some(line => line.startsWith('release create boombignose-v2.2.3 --draft --target ' + 'a'.repeat(40))));
  assert.match(created.output, /^release-tag=boombignose-v2\.2\.3$/m);

  // Case 1b: semver prerelease tag is accepted.
  const prerelease = runDecide({ WORKFLOW_REF: 'refs/tags/boombignose-v2.2.3-rc.1', RELEASE_EXISTS: '0' });
  assert.equal(prerelease.status, 0, prerelease.stderr);
  assert.match(prerelease.output, /^release-tag=boombignose-v2\.2\.3-rc\.1$/m);

  // Case 2: tag push when published release already exists -> fails closed.
  const publishedRes = runDecide({ RELEASE_EXISTS: '1', RELEASE_IS_DRAFT: 'false' });
  assert.notEqual(publishedRes.status, 0);
  assert.equal(publishedRes.ghCalls.some(line => line.startsWith('release create ')), false);

  // Case 3: invalid non-semver boombignose-v* tag -> fails closed without creating a draft.
  const badTag = runDecide({ WORKFLOW_REF: 'refs/tags/boombignose-vnotsemver' });
  assert.notEqual(badTag.status, 0);
  assert.deepEqual(badTag.ghCalls, []);

  // Case 4: transient API error (502) from gh release view -> fails closed, never creates a duplicate draft.
  const apiErr = runDecide({ RELEASE_API_ERR: '1' });
  assert.notEqual(apiErr.status, 0);
  assert.equal(apiErr.ghCalls.some(line => line.startsWith('release create ')), false);

  // Case 5: non-boombignose-v* release event emits empty release-tag so build/publish never upload _stage-* to v* releases.
  const nonDesktopRelease = runDecide({
    EVENT_NAME: 'release',
    EVENT_ACTION: 'created',
    RELEASE_TAG: 'v2.2.3',
    WORKFLOW_REF: 'refs/tags/v2.2.3',
  });
  assert.equal(nonDesktopRelease.status, 0, nonDesktopRelease.stderr);
  assert.match(nonDesktopRelease.output, /^build=true$/m);
  assert.match(nonDesktopRelease.output, /^release-tag=$/m);
  assert.deepEqual(nonDesktopRelease.ghCalls, []);

  // Case 6: normalized concurrency group shares one key across push, release, and workflow_dispatch for the same tag.
  assert.match(
    releaseWf,
    /^concurrency:\n  group: release-assets-\$\{\{ inputs\.release-tag \|\| github\.event\.release\.tag_name \|\| github\.ref_name \}\}\n  cancel-in-progress: false$/m,
  );

  // build and publish wiring in obserp-release.yml: must use needs.gate.outputs.release-tag directly (no fallback to raw event tag_name).
  const buildJob = releaseWf.slice(releaseWf.indexOf('\n  build:\n'), releaseWf.indexOf('\n  publish:\n'));
  assert.match(buildJob, /contents: write/);
  assert.match(buildJob, /release-tag: \$\{\{ needs\.gate\.outputs\.release-tag \}\}/);
  assert.doesNotMatch(buildJob, /github\.event\.release\.tag_name/);
  const publishJob = releaseWf.slice(releaseWf.indexOf('\n  publish:\n'));
  const publishFetches = publishJob.split('\n      - uses: ./.github/actions/fetch-artifact').slice(1);
  assert.equal(publishFetches.length, 4);
  for (const block of publishFetches) {
    assert.match(block, /release-tag: \$\{\{ needs\.gate\.outputs\.release-tag \}\}/);
  }
  assert.doesNotMatch(publishJob, /github\.event\.release\.tag_name/);

  // obserp-installers.yml: erp disables github-copy when release-tag != ''; windows-bundle & linux-bundle build locally.
  const jobBlock = (src, name) => {
    const start = src.indexOf(`\n  ${name}:\n`);
    assert.ok(start >= 0, `missing job ${name}`);
    return src.slice(start + 1).split(/\n  [a-z][a-z-]*:\n/)[0];
  };
  assert.match(jobBlock(installersWf, 'erp'), /github-copy: \$\{\{ inputs\.release-tag == '' && /);
  for (const job of ['windows-bundle', 'linux-bundle']) {
    const body = jobBlock(installersWf, job);
    assert.match(body, /if: inputs\.release-tag != ''[\s\S]*?sh \.github\/scripts\/build-standalone\.sh/);
    assert.match(body, /uses: \.\/\.github\/actions\/fetch-artifact\n\s+if: inputs\.release-tag == ''/);
    assert.match(body, /permissions:\n\s+contents: write/);
    assert.match(body, /release-tag: \$\{\{ inputs\.release-tag \}\}/);
  }
  assert.match(jobBlock(installersWf, 'macos-bundle'), /stage-to-release: \$\{\{ inputs\.release-tag != '' && inputs\.require-trusted-signing \}\}/);
  for (const job of ['windows-bundle', 'windows', 'macos-bundle', 'macos', 'linux-bundle', 'linux']) {
    assert.match(jobBlock(installersWf, job), /permissions:\n\s+contents: write/, job);
  }
  for (const job of ['erp', 'test', 'macos-smoke', 'slim-kernel-verify']) {
    assert.match(jobBlock(installersWf, job), /permissions:\n\s+contents: read/, job);
  }

  // pr-ci.yml stays strictly contents: read via obserp-pr-bundles.yml.
  const bundlesCaller = prCiWf.slice(prCiWf.indexOf('\n  bundles:\n'), prCiWf.indexOf('\n  browser:\n'));
  assert.match(bundlesCaller, /contents: read/);
  assert.match(bundlesCaller, /uses: \.\/\.github\/workflows\/obserp-pr-bundles\.yml/);
  assert.doesNotMatch(prBundlesWf, /contents: write|secrets\.|environment:/);
});
