import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { generateKeyPairSync } from 'node:crypto';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, isAbsolute, join, normalize } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
  CATEGORIES, DOC_PATH, INSTALLER_PATHS, ITEMS, PREREQUISITES, SIGNERS_PATH,
  checkReleaseSigner, main, testKind, verifyReleaseReadiness,
} from './release-readiness.mjs';

const repoRoot = fileURLToPath(new URL('../..', import.meta.url));
const script = fileURLToPath(new URL('./release-readiness.mjs', import.meta.url));

const expectedItems = {
  'desktop-macos': [668, 700, 703, 586, 619, 751, 698],
  mobile: [624, 646, 656, 602, 688],
  notifications: [562, 613, 626, 627, 636, 597, 557, 553],
  'thai-tax-payroll-banking': [547, 606, 603, 554, 617],
  identity: [663],
  'windows-linux': [694, 696, 198],
};

function sshLength(value) {
  const length = Buffer.alloc(4);
  length.writeUInt32BE(value);
  return length;
}

// Builds an allowed_signers key from a freshly generated key so no key material is checked in.
function generatedSignerKey() {
  const raw = Buffer.from(generateKeyPairSync('ed25519').publicKey.export({ format: 'jwk' }).x, 'base64url');
  const type = Buffer.from('ssh-ed25519');
  return Buffer.concat([sshLength(type.length), type, sshLength(raw.length), raw]).toString('base64');
}

function signerLine(key, { principal = 'obserp-release', options = 'namespaces="obserp-release"', type = 'ssh-ed25519' } = {}) {
  return `${principal} ${options} ${type} ${key} obserp release signing\n`;
}

function fixtureRoot() {
  const root = mkdtempSync(join(tmpdir(), 'release-readiness-'));
  const paths = [...PREREQUISITES, ...ITEMS].flatMap(entry => [...entry.sources, ...entry.tests]);
  for (const path of [...paths, ...INSTALLER_PATHS]) {
    mkdirSync(dirname(join(root, path)), { recursive: true });
    writeFileSync(join(root, path), '');
  }
  writeFileSync(join(root, SIGNERS_PATH), `# fixture\n${signerLine(generatedSignerKey())}`);
  mkdirSync(dirname(join(root, DOC_PATH)), { recursive: true });
  writeFileSync(join(root, DOC_PATH), [...PREREQUISITES, ...ITEMS].map(entry => `- #${entry.issue}`).join('\n'));
  return root;
}

function withFixture(run) {
  const root = fixtureRoot();
  try { return run(root); } finally { rmSync(root, { recursive: true, force: true }); }
}

test('the checked-out repository passes all 3 prerequisites and all 29 verification items', () => {
  const report = verifyReleaseReadiness(repoRoot);
  assert.deepEqual(report.failures, []);
  assert.equal(report.ok, true);
  assert.deepEqual(report.prerequisites.map(entry => [entry.issue, entry.ok]), [[752, true], [470, true], [753, true]]);
  assert.equal(report.items.length, 29);
  assert.ok(report.items.every(item => item.ok));
  for (const [category, issues] of Object.entries(expectedItems)) {
    assert.deepEqual(report.items.filter(item => item.category === category).map(item => item.issue), issues, category);
  }
  assert.equal(report.summary.prerequisites, '3/3');
  assert.equal(report.summary.items, '29/29');
  assert.equal(report.signer.ok, true);
  assert.equal(report.signer.type, 'ssh-ed25519');
  assert.match(report.signer.fingerprint, /^SHA256:[A-Za-z0-9+/]{43}$/);
  assert.deepEqual(report.installers, INSTALLER_PATHS.map(path => ({ path, ok: true })));
  assert.equal(report.documentation.ok, true);
  for (const kind of ['vitest', 'go', 'xctest', 'node', 'powershell', 'python']) assert.ok(report.summary.testFiles[kind] > 0, kind);
});

test('the matrix is well formed: unique issues, known categories, blockers are prerequisites, safe relative paths', () => {
  const issues = ITEMS.map(item => item.issue);
  assert.equal(new Set(issues).size, issues.length);
  const categories = new Set(CATEGORIES.map(([key]) => key));
  const prerequisites = new Set(PREREQUISITES.map(entry => entry.issue));
  for (const entry of [...PREREQUISITES, ...ITEMS]) {
    assert.ok(entry.title && entry.sources.length > 0 && entry.tests.length > 0, `#${entry.issue}`);
    for (const path of [...entry.sources, ...entry.tests]) {
      assert.ok(!isAbsolute(path) && normalize(path) === path && !path.startsWith('..'), path);
    }
    for (const path of entry.tests) assert.ok(testKind(path), `#${entry.issue} ${path}`);
  }
  for (const item of ITEMS) {
    assert.ok(categories.has(item.category), item.category);
    assert.ok(item.owner, `#${item.issue} owner check`);
    for (const blocker of item.blockedBy ?? []) assert.ok(prerequisites.has(blocker), `#${item.issue} -> #${blocker}`);
  }
  assert.ok(ITEMS.filter(item => item.category === 'notifications').every(item => item.blockedBy?.includes(752)));
  assert.ok(ITEMS.filter(item => item.category === 'windows-linux').every(item => item.blockedBy?.includes(470)));
});

test('classifies automated test files and rejects plain sources', () => {
  assert.equal(testKind('ui/src/__tests__/spa.test.ts'), 'vitest');
  assert.equal(testKind('obserp/internal/bundle/cron_test.go'), 'go');
  assert.equal(testKind('mobile/ios/RunnerTests/RunnerTests.swift'), 'xctest');
  assert.equal(testKind('db/tests/workspace_oidc.sql'), 'pgtap');
  assert.equal(testKind('.github/scripts/release-trust.test.mjs'), 'node');
  assert.equal(testKind('packaging/brand/test_render.py'), 'python');
  assert.equal(testKind('packaging/windows/verify-signature.test.ps1'), 'powershell');
  for (const path of ['ui/src/router.tsx', 'mobile/ios/Runner/AppDelegate.swift', 'db/migrations/x.sql', 'docs/drive.md']) {
    assert.equal(testKind(path), null, path);
  }
});

test('a complete fixture passes, and each missing source, test or installer script fails by name', () => {
  withFixture(root => {
    assert.deepEqual(verifyReleaseReadiness(root).failures, []);
    const removed = ['obserp/internal/modules/workspace/handler_test.go', 'obserp/internal/update/feed.go', 'db/tests/approval_decisions.sql',
      'packaging/windows/obserp.nsi', 'packaging/macos/make-dmg.sh'];
    for (const path of removed) rmSync(join(root, path));
    const report = verifyReleaseReadiness(root);
    assert.equal(report.ok, false);
    assert.deepEqual(report.failures, [
      'prerequisite #753: missing obserp/internal/update/feed.go',
      'item #668: missing packaging/macos/make-dmg.sh',
      'item #586: missing obserp/internal/modules/workspace/handler_test.go',
      'item #624: missing db/tests/approval_decisions.sql',
      'item #694: missing packaging/windows/obserp.nsi',
      'item #696: missing packaging/windows/obserp.nsi',
      'installer: missing packaging/windows/obserp.nsi',
      'installer: missing packaging/macos/make-dmg.sh',
    ]);
    assert.equal(report.summary.prerequisites, '2/3');
    assert.equal(report.summary.items, '24/29');
    assert.deepEqual(report.prerequisites.find(entry => entry.issue === 753).missing, ['obserp/internal/update/feed.go']);
  });
});

test('a missing, mis-scoped or malformed release signer fails', () => {
  const key = generatedSignerKey();
  assert.equal(checkReleaseSigner(signerLine(key)).ok, true);
  assert.equal(checkReleaseSigner(signerLine(key, { options: 'namespaces="file",valid-after="20261118"' })).ok, false);
  assert.equal(checkReleaseSigner(signerLine(key, { options: 'valid-after="20261118",namespaces="git,obserp-release"' })).ok, true);
  assert.equal(checkReleaseSigner(signerLine(key, { principal: 'someone-else' })).ok, false);
  assert.equal(checkReleaseSigner(signerLine(key, { options: 'cert-authority,namespaces="obserp-release"' })).ok, false);
  assert.equal(checkReleaseSigner(signerLine(key, { type: 'ssh-rsa' })).ok, false);
  assert.equal(checkReleaseSigner(signerLine(key.slice(0, -8))).ok, false);
  assert.equal(checkReleaseSigner(`# ${signerLine(key)}`).ok, false);
  assert.equal(checkReleaseSigner('').ok, false);

  withFixture(root => {
    writeFileSync(join(root, SIGNERS_PATH), signerLine(key, { options: 'namespaces="file"' }));
    assert.match(verifyReleaseReadiness(root).failures.join('\n'), /^signer \.github\/release-allowed-signers: no valid obserp-release ssh-ed25519 signer/m);
    rmSync(join(root, SIGNERS_PATH));
    const failures = verifyReleaseReadiness(root).failures;
    assert.ok(failures.includes('prerequisite #470: missing .github/release-allowed-signers'));
    assert.ok(failures.includes('signer .github/release-allowed-signers: file is missing or unreadable'));
  });
});

test('the verification document must exist and list every prerequisite and item', () => {
  withFixture(root => {
    writeFileSync(join(root, DOC_PATH), [...PREREQUISITES, ...ITEMS].filter(entry => entry.issue !== 663).map(entry => `#${entry.issue}`).join(' #6630 '));
    assert.deepEqual(verifyReleaseReadiness(root).failures, [`documentation: ${DOC_PATH} does not list #663`]);
    rmSync(join(root, DOC_PATH));
    assert.deepEqual(verifyReleaseReadiness(root).failures, [`documentation: missing ${DOC_PATH}`]);
  });
});

test('CLI: --check --json passes on the repository; --check fails on a broken tree; unknown flags are refused', () => {
  const result = spawnSync(process.execPath, [script, '--check', '--json'], { cwd: tmpdir(), encoding: 'utf8' });
  assert.equal(result.status, 0, result.stderr);
  const report = JSON.parse(result.stdout);
  assert.equal(report.ok, true);
  assert.equal(report.items.length, 29);

  withFixture(root => {
    rmSync(join(root, 'obserp/internal/nativeauth/nativeauth_test.go'));
    const output = [];
    const stdout = { write: text => output.push(text) };
    assert.equal(main(['--check'], { root, stdout }), 1);
    assert.match(output.join(''), /Result: FAIL \(1\)\n- item #751: missing obserp\/internal\/nativeauth\/nativeauth_test\.go/);
    assert.match(output.join(''), /- \[ \] #562 Team chat notifications on physical devices \[needs #752\]/);
    assert.equal(main([], { root, stdout }), 0);
    const errors = [];
    assert.equal(main(['--apply'], { root, stdout, stderr: { write: text => errors.push(text) } }), 2);
    assert.match(errors.join(''), /Unknown argument: --apply/);
  });
});
