import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import {
  MACOS_INSTALLER,
  REQUIRED_ALL_ASSETS,
  evaluateReleaseGate,
  hasAllTenAssets,
  main,
  normalizeReleasePlatforms,
  verifyMacosRelease,
} from './release-gate.mjs';

const targetSha = 'a'.repeat(40);
const movedSha = 'b'.repeat(40);
const dmgHash = createHash('sha256').update('obserp-macos-arm64.dmg').digest('hex');
const otherHash = 'f'.repeat(64);

function macosAssets(overrides = {}) {
  return [
    { name: MACOS_INSTALLER, digest: `sha256:${dmgHash}`, ...overrides.dmg },
    { name: 'SHA256SUMS', digest: `sha256:${'a'.repeat(64)}`, ...overrides.sums },
    { name: 'MACOS-SHA256SUMS', digest: `sha256:${'a'.repeat(64)}` },
  ];
}

function allTenAssets() {
  return REQUIRED_ALL_ASSETS.map(name => ({ name, digest: `sha256:${dmgHash}` }));
}

function extractDecideScript() {
  const workflow = readFileSync(new URL('../workflows/obserp-release.yml', import.meta.url), 'utf8');
  const match = workflow.match(/      - id: decide\n[\s\S]*?        run: \|\n([\s\S]*?)\n\n  reuse:/);
  assert.ok(match, 'Could not find decide step run block in obserp-release.yml');
  return match[1].replace(/^ {10}/gm, '');
}

function runDecideScript(t, { nodeScript, extraEnv = {} }) {
  const dir = mkdtempSync(join(tmpdir(), 'release-gate-shell-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const binDir = join(dir, 'bin');
  execFileSync('mkdir', ['-p', binDir]);
  const ghCallsPath = join(dir, 'gh-calls.log');
  const githubOutput = join(dir, 'github-output.txt');
  writeFileSync(githubOutput, '');
  writeFileSync(ghCallsPath, '');

  const nodeBin = join(binDir, 'node');
  writeFileSync(nodeBin, `#!/bin/sh\n${nodeScript}\n`);
  chmodSync(nodeBin, 0o755);

  const ghBin = join(binDir, 'gh');
  writeFileSync(ghBin, `#!/bin/sh\nprintf '%s\\n' "$*" >> "${ghCallsPath}"\nexit 0\n`);
  chmodSync(ghBin, 0o755);

  const scriptPath = join(dir, 'decide.sh');
  writeFileSync(scriptPath, extractDecideScript());

  const result = execFileSync('sh', [scriptPath], {
    encoding: 'utf8',
    env: {
      ...process.env,
      PATH: `${binDir}:${process.env.PATH}`,
      GITHUB_OUTPUT: githubOutput,
      GH_TOKEN: 'test-token',
      GH_REPO: 'Boom-Vitt/obserp',
      EVENT_NAME: 'release',
      EVENT_ACTION: 'published',
      RELEASE_TAG: 'boombignose-v1.5.18',
      DISPATCH_RELEASE_TAG: '',
      WORKFLOW_REF: 'refs/tags/boombignose-v1.5.18',
      EXPECTED_TARGET_SHA: targetSha,
      OBSERP_RELEASE_PLATFORMS: 'macos',
      ...extraEnv,
    },
  });
  return {
    stdout: result,
    ghCalls: readFileSync(ghCallsPath, 'utf8').trim().split('\n').filter(Boolean),
    githubOutput: readFileSync(githubOutput, 'utf8'),
  };
}

test('variable unset or empty defaults to "all"; invalid values fail closed', () => {
  assert.equal(normalizeReleasePlatforms(undefined), 'all');
  assert.equal(normalizeReleasePlatforms(''), 'all');
  assert.equal(normalizeReleasePlatforms('  '), 'all');
  assert.equal(normalizeReleasePlatforms('all'), 'all');
  assert.equal(normalizeReleasePlatforms('macos'), 'macos');
  for (const bad of ['windows', 'linux', 'all,macos', 'MACOS']) {
    assert.throws(() => normalizeReleasePlatforms(bad), /Unsupported OBSERP_RELEASE_PLATFORMS/);
  }
});

test('all ten present passes when variable is unset or "all", and fails when any asset is missing', async () => {
  for (const platforms of [undefined, '', 'all']) {
    let readSumsCalled = false;
    const result = await evaluateReleaseGate({
      action: 'published',
      platforms,
      assets: allTenAssets(),
      expectedSha: targetSha,
      readCommitSha: async () => targetSha,
      readSums: async () => { readSumsCalled = true; return ''; },
    });
    assert.deepEqual(result, {
      complete: true,
      mode: 'all',
      reason: 'all ten release assets and tag commit match',
    });
    assert.equal(readSumsCalled, false);
  }

  for (const missing of REQUIRED_ALL_ASSETS) {
    const partial = allTenAssets().filter(asset => asset.name !== missing);
    assert.equal(hasAllTenAssets(partial), false, `expected missing ${missing} to fail`);
    const result = await evaluateReleaseGate({
      action: 'published',
      platforms: undefined,
      assets: partial,
      expectedSha: targetSha,
      readCommitSha: async () => targetSha,
      readSums: async () => '',
    });
    assert.equal(result.complete, false, missing);
    assert.equal(result.mode, 'all');
  }
});

test('variable unset or "all" rejects a macOS-only asset set', async () => {
  for (const platforms of [undefined, 'all']) {
    const result = await evaluateReleaseGate({
      action: 'published',
      platforms,
      assets: macosAssets(),
      expectedSha: targetSha,
      readCommitSha: async () => targetSha,
      readSums: async () => `${dmgHash}  ${MACOS_INSTALLER}\n`,
    });
    assert.equal(result.complete, false);
    assert.equal(result.mode, 'all');
  }
});

test('macos mode with matching tag commit and SHA256SUMS gives complete=true', async () => {
  const sums = `${dmgHash}  ${MACOS_INSTALLER}\n`;
  const result = await evaluateReleaseGate({
    action: 'published',
    platforms: 'macos',
    assets: macosAssets(),
    expectedSha: targetSha,
    readCommitSha: async () => targetSha.toUpperCase(),
    readSums: async () => sums,
  });
  assert.equal(result.complete, true);
  assert.equal(result.mode, 'macos');

  // Case-insensitive hex and optional extra lines in SHA256SUMS are accepted.
  const upperSums = `${dmgHash.toUpperCase()}  ${MACOS_INSTALLER}\n${otherHash}  MACOS-SHA256SUMS\n`;
  assert.equal(verifyMacosRelease(macosAssets(), upperSums).ok, true);
});

test('macos and all modes give complete=false on tag commit mismatch without fetching SHA256SUMS', async () => {
  for (const [platforms, assets] of [['macos', macosAssets()], ['all', allTenAssets()]]) {
    let readSumsCalled = false;
    const mismatch = await evaluateReleaseGate({
      action: 'published',
      platforms,
      assets,
      expectedSha: targetSha,
      readCommitSha: async () => movedSha,
      readSums: async () => { readSumsCalled = true; return `${dmgHash}  ${MACOS_INSTALLER}\n`; },
    });
    assert.equal(mismatch.complete, false, platforms);
    assert.equal(mismatch.mode, platforms);
    assert.match(mismatch.reason, /live tag commit differs/);
    assert.equal(readSumsCalled, false);

    const missingCommit = await evaluateReleaseGate({
      action: 'published',
      platforms,
      assets,
      expectedSha: targetSha,
      readCommitSha: async () => '',
      readSums: async () => { readSumsCalled = true; return ''; },
    });
    assert.equal(missingCommit.complete, false, platforms);
    assert.equal(readSumsCalled, false);
  }
});

test('macos mode marks draft when dmg is missing without fetching SHA256SUMS or tag commit', async () => {
  let readSumsCalled = false;
  let readCommitCalled = false;
  const result = await evaluateReleaseGate({
    action: 'published',
    platforms: 'macos',
    assets: macosAssets().filter(asset => asset.name !== MACOS_INSTALLER),
    expectedSha: targetSha,
    readCommitSha: async () => { readCommitCalled = true; return targetSha; },
    readSums: async () => { readSumsCalled = true; return ''; },
  });
  assert.equal(result.complete, false);
  assert.equal(result.mode, 'macos');
  assert.match(result.reason, /obserp-macos-arm64\.dmg/);
  assert.equal(readSumsCalled, false);
  assert.equal(readCommitCalled, false);
});

test('macos mode marks draft when SHA256SUMS is missing without fetching SHA256SUMS or tag commit', async () => {
  let readSumsCalled = false;
  let readCommitCalled = false;
  const result = await evaluateReleaseGate({
    action: 'published',
    platforms: 'macos',
    assets: macosAssets().filter(asset => asset.name !== 'SHA256SUMS'),
    expectedSha: targetSha,
    readCommitSha: async () => { readCommitCalled = true; return targetSha; },
    readSums: async () => { readSumsCalled = true; return ''; },
  });
  assert.equal(result.complete, false);
  assert.equal(result.mode, 'macos');
  assert.match(result.reason, /SHA256SUMS/);
  assert.equal(readSumsCalled, false);
  assert.equal(readCommitCalled, false);
});

test('macos mode marks draft on digest mismatch, missing DMG digest, or malformed/missing DMG line', async () => {
  const mismatch = await evaluateReleaseGate({
    action: 'published',
    platforms: 'macos',
    assets: macosAssets(),
    expectedSha: targetSha,
    readCommitSha: async () => targetSha,
    readSums: async () => `${otherHash}  ${MACOS_INSTALLER}\n`,
  });
  assert.equal(mismatch.complete, false);
  assert.match(mismatch.reason, /digest mismatch/);

  for (const badDigest of [undefined, '', 'sha256:not-hex', 'sha512:' + dmgHash]) {
    const check = verifyMacosRelease(
      macosAssets({ dmg: { digest: badDigest } }),
      `${dmgHash}  ${MACOS_INSTALLER}\n`,
    );
    assert.equal(check.ok, false);
    assert.match(check.reason, /missing or invalid digest/);
  }

  for (const badSums of [
    '',
    `${dmgHash}  other-file.dmg\n`,
    `${dmgHash}  ${MACOS_INSTALLER}\n${dmgHash}  ${MACOS_INSTALLER}\n`,
    'not a valid checksum line\n',
  ]) {
    const check = verifyMacosRelease(macosAssets(), badSums);
    assert.equal(check.ok, false);
  }
});

test('created release event never skips build in either mode', async () => {
  for (const [platforms, assets] of [['all', allTenAssets()], ['macos', macosAssets()]]) {
    let readSumsCalled = false;
    const result = await evaluateReleaseGate({
      action: 'created',
      platforms,
      assets,
      expectedSha: targetSha,
      readCommitSha: async () => targetSha,
      readSums: async () => { readSumsCalled = true; return `${dmgHash}  ${MACOS_INSTALLER}\n`; },
    });
    assert.equal(result.complete, false);
    assert.equal(readSumsCalled, false);
  }
});

test('main wires env and asset/commit/sums readers for macos and unset modes', async () => {
  const originalWrite = process.stdout.write.bind(process.stdout);
  const captured = [];
  process.stdout.write = chunk => {
    captured.push(String(chunk));
    return true;
  };
  try {
    const macosResult = await main(
      {
        GH_REPO: 'Boom-Vitt/obserp',
        RELEASE_TAG: 'boombignose-v1.5.18',
        EVENT_ACTION: 'published',
        EXPECTED_TARGET_SHA: targetSha,
        OBSERP_RELEASE_PLATFORMS: 'macos',
      },
      {
        readAssets: async () => macosAssets(),
        readCommitSha: async () => targetSha,
        readSums: async () => `${dmgHash}  ${MACOS_INSTALLER}\n`,
      },
    );
    assert.equal(macosResult.complete, true);
    assert.equal(macosResult.mode, 'macos');

    const unsetResult = await main(
      {
        GH_REPO: 'Boom-Vitt/obserp',
        RELEASE_TAG: 'boombignose-v1.5.18',
        EVENT_ACTION: 'published',
        EXPECTED_TARGET_SHA: targetSha,
      },
      {
        readAssets: async () => macosAssets(),
        readCommitSha: async () => targetSha,
        readSums: async () => `${dmgHash}  ${MACOS_INSTALLER}\n`,
      },
    );
    assert.equal(unsetResult.complete, false);
    assert.equal(unsetResult.mode, 'all');
    assert.deepEqual(captured, ['macos true\n', 'all false\n']);
  } finally {
    process.stdout.write = originalWrite;
  }
});

test('workflow decide step fails closed to draft when release-gate errors or emits an unknown mode', t => {
  const onScriptError = runDecideScript(t, { nodeScript: 'exit 1' });
  assert.ok(onScriptError.ghCalls.includes('release edit boombignose-v1.5.18 --draft'));
  assert.match(onScriptError.githubOutput, /^build=true$/m);

  const onUnknownMode = runDecideScript(t, { nodeScript: 'printf "windows true\\n"' });
  assert.ok(onUnknownMode.ghCalls.includes('release edit boombignose-v1.5.18 --draft'));
  assert.match(onUnknownMode.githubOutput, /^build=true$/m);

  const onMacosPass = runDecideScript(t, { nodeScript: 'printf "macos true\\n"' });
  assert.deepEqual(onMacosPass.ghCalls, []);
  assert.match(onMacosPass.githubOutput, /^build=false$/m);
});
