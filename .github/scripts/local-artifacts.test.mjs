import assert from 'node:assert/strict';
import { chmodSync, existsSync, lstatSync, mkdirSync, mkdtempSync, readFileSync, readlinkSync, readdirSync, rmSync, statSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { collect, fetch, globRegex, locate, main, prune, store, storeRoot, validName } from './local-artifacts.mjs';

function sandbox(t) {
  const dir = mkdtempSync(join(tmpdir(), 'local-artifacts-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const root = join(dir, 'store');
  const work = join(dir, 'work');
  mkdirSync(work);
  const file = (path, text = path, mode = 0o644) => {
    mkdirSync(join(work, path, '..'), { recursive: true });
    writeFileSync(join(work, path), text);
    chmodSync(join(work, path), mode);
  };
  return { dir, root, work, file };
}

test('names and patterns cannot leave the store', () => {
  for (const name of ['erp-standalone', 'windows-setup-proof-2', 'linux.bundle_1']) assert.equal(validName(name), name);
  for (const name of ['', '../x', 'a/b', 'a\\b', '.hidden', 'a..b', 'x y', 'a*', '~root', `a${'b'.repeat(200)}`, undefined]) {
    assert.throws(() => validName(name), /Invalid artifact name/, String(name));
  }
  assert.equal(validName('*-proof-*', { pattern: true }), '*-proof-*');
  assert.throws(() => validName('../*', { pattern: true }), /Invalid artifact pattern/);
  assert.throws(() => store({ root: '/tmp/x', runId: '1/../2', attempt: 1, name: 'a', paths: 'a' }), /Invalid run id/);
  assert.equal(storeRoot({ HOME: '/Users/ci' }), '/Users/ci/obserp-ci/artifacts');
  assert.equal(storeRoot({ HOME: '/Users/ci', OBSERP_ARTIFACT_STORE: '/tmp/store' }), '/tmp/store');
});

test('a directory round trip keeps file modes, symlinks and hidden files only when asked', t => {
  const { root, work, file } = sandbox(t);
  file('dist/bundle/bin/postgres', '#!/bin/sh\n', 0o755);
  file('dist/bundle/share/readme.txt', 'readme', 0o600);
  file('dist/bundle/.env', 'hidden');
  symlinkSync('bin/postgres', join(work, 'dist/bundle/postgres-link'));
  const stored = store({ root, runId: 42, attempt: 1, name: 'macos-bundle', paths: 'dist/bundle', cwd: work, includeHidden: false });
  assert.equal(stored.path, join(root, '42/1/macos-bundle'));
  assert.equal(existsSync(join(stored.path, '.env')), false);
  assert.equal(statSync(root).mode & 0o777, 0o700);
  const dest = join(work, 'restored');
  assert.deepEqual(fetch({ root, runId: 42, attempt: 1, name: 'macos-bundle', dest }).map(a => a.name), ['macos-bundle']);
  assert.equal(statSync(join(dest, 'bin/postgres')).mode & 0o777, 0o755);
  assert.equal(statSync(join(dest, 'share/readme.txt')).mode & 0o777, 0o600);
  assert.equal(readFileSync(join(dest, 'bin/postgres'), 'utf8'), '#!/bin/sh\n');
  assert.ok(lstatSync(join(dest, 'postgres-link')).isSymbolicLink());
  assert.equal(readlinkSync(join(dest, 'postgres-link')), 'bin/postgres');
  store({ root, runId: 42, attempt: 1, name: 'windows-bundle', paths: 'dist/bundle', cwd: work, includeHidden: true });
  assert.equal(readFileSync(join(root, '42/1/windows-bundle/.env'), 'utf8'), 'hidden');
  assert.throws(() => store({ root, runId: 42, attempt: 1, name: 'windows-bundle', paths: 'dist/bundle', cwd: work }), /already stored for run 42 attempt 1/);
});

test('files and globs are stored relative to their common directory, as actions/upload-artifact does', t => {
  const { root, work, file } = sandbox(t);
  file('dist/erp-standalone.tar');
  file('dist/obserp-linux-amd64.tar.gz');
  file('dist/obserp-linux-amd64.AppImage');
  file('test-results/a/ui-diagnostics.json');
  file('test-results/b/c/ui-route-coverage.json');
  file('test-results/b/c/trace.zip');
  assert.deepEqual(collect('dist/erp-standalone.tar', work).files, ['erp-standalone.tar']);
  assert.deepEqual(collect('dist/obserp-linux-amd64.tar.gz\ndist/obserp-linux-amd64.AppImage\n', work).files, ['obserp-linux-amd64.AppImage', 'obserp-linux-amd64.tar.gz']);
  assert.deepEqual(collect('test-results/**/ui-diagnostics.json\ntest-results/**/ui-route-coverage.json', work),
    { root: join(work, 'test-results'), files: ['a/ui-diagnostics.json', 'b/c/ui-route-coverage.json'] });
  assert.ok(globRegex('**/x.json').test('x.json') && globRegex('a/*.zip').test('a/t.zip') && !globRegex('a/*.zip').test('a/b/t.zip'));
  assert.deepEqual(store({ root, runId: 7, attempt: 1, name: 'x', paths: 'nothing-here', cwd: work }).warning, 'No files were found with the provided path: nothing-here. x was not stored.');
  assert.equal(store({ root, runId: 7, attempt: 1, name: 'x', paths: 'nothing-here', cwd: work, ifNoFilesFound: 'ignore' }).warning, null);
  assert.throws(() => store({ root, runId: 7, attempt: 1, name: 'x', paths: 'nothing-here', cwd: work, ifNoFilesFound: 'error' }), /No files were found/);
});

test('later attempts read earlier attempts, patterns merge, and a missing artifact is reported', t => {
  const { root, work, file } = sandbox(t);
  file('dist/macos-dmg-proof.json', 'one');
  store({ root, runId: 9, attempt: 1, name: 'macos-dmg-proof-1', paths: 'dist/macos-dmg-proof.json', cwd: work });
  file('dist/macos-dmg-proof.json', 'two');
  store({ root, runId: 9, attempt: 2, name: 'macos-dmg-proof-2', paths: 'dist/macos-dmg-proof.json', cwd: work });
  store({ root, runId: 9, attempt: 2, name: 'macos-dmg', paths: 'dist/macos-dmg-proof.json', cwd: work });
  assert.deepEqual(locate({ root, runId: 9, attempt: 2, pattern: '*-proof-*' }).map(a => [a.name, a.attempt]), [['macos-dmg-proof-1', 1], ['macos-dmg-proof-2', 2]]);
  assert.deepEqual(locate({ root, runId: 9, attempt: 1, pattern: '*' }).map(a => a.name), ['macos-dmg-proof-1']);
  fetch({ root, runId: 9, attempt: 2, pattern: '*-proof-*', dest: join(work, 'split') });
  assert.deepEqual(readdirSync(join(work, 'split')).sort(), ['macos-dmg-proof-1', 'macos-dmg-proof-2']);
  fetch({ root, runId: 9, attempt: 3, name: 'macos-dmg-proof-1', dest: join(work, 'one') });
  assert.equal(readFileSync(join(work, 'one/macos-dmg-proof.json'), 'utf8'), 'one');
  assert.deepEqual(fetch({ root, runId: 9, attempt: 2, name: 'windows-setup', dest: join(work, 'none') }), []);
  assert.deepEqual(fetch({ root, runId: 10, attempt: 1, name: 'windows-setup', dest: join(work, 'none') }), []);
  const lines = [];
  const output = join(work, 'output');
  writeFileSync(output, '');
  main('fetch', { OBSERP_ARTIFACT_STORE: root, GITHUB_RUN_ID: '9', GITHUB_RUN_ATTEMPT: '2', NAME: 'windows-setup', DEST: 'none', GITHUB_WORKSPACE: work, GITHUB_OUTPUT: output }, line => lines.push(line));
  assert.equal(readFileSync(output, 'utf8'), 'found=false\n');
  assert.match(lines[0], new RegExp(`^windows-setup is not in ${join(root, '9')} for attempts up to 2`));
});

test('the store step reports where it stored the artifact and the store size', t => {
  const { root, work, file } = sandbox(t);
  file('dist/erp-standalone.tar', 'tar');
  const summary = join(work, 'summary');
  writeFileSync(summary, '');
  const lines = [];
  main('store', { OBSERP_ARTIFACT_STORE: root, GITHUB_RUN_ID: '5', GITHUB_RUN_ATTEMPT: '1', NAME: 'erp-standalone', PATHS: 'dist/erp-standalone.tar', IF_NO_FILES_FOUND: 'error', GITHUB_WORKSPACE: work, GITHUB_STEP_SUMMARY: summary }, line => lines.push(line));
  assert.equal(lines[0], `erp-standalone stored in ${join(root, '5/1/erp-standalone')} (1 files)`);
  assert.match(lines[1], new RegExp(`^Artifact store ${root}: \\d+\\.\\d\\d GiB$`));
  assert.equal(readFileSync(summary, 'utf8'), `Artifact \`erp-standalone\` stored in \`${join(root, '5/1/erp-standalone')}\` on this Mac.\n`);
  assert.ok(Number(readFileSync(join(root, '5/expires-at'), 'utf8')) > Date.now() + 2.9 * 86400e3);
});

test('pruning drops expired runs, then the oldest until the store fits, never the current run', t => {
  const { root, work, file } = sandbox(t);
  file('a.txt');
  const day = 86400e3;
  const now = Date.now();
  store({ root, runId: 1, attempt: 1, name: 'a', paths: 'a.txt', cwd: work, retentionDays: 1, now: now - 2 * day });
  store({ root, runId: 2, attempt: 1, name: 'a', paths: 'a.txt', cwd: work, retentionDays: 3, now: now - 2 * day });
  store({ root, runId: 3, attempt: 1, name: 'a', paths: 'a.txt', cwd: work, retentionDays: 14, now: now - 2 * day });
  store({ root, runId: 4, attempt: 1, name: 'a', paths: 'a.txt', cwd: work, retentionDays: 3, now });
  store({ root, runId: 5, attempt: 1, name: 'a', paths: 'a.txt', cwd: work, retentionDays: 1, now: now - 5 * day });
  const size = () => 10;
  assert.deepEqual(prune({ root, keep: 5, now, maxBytes: 100, size }), { removed: ['1'], bytes: 40 });
  assert.deepEqual(prune({ root, keep: 5, now, maxBytes: 25, size }), { removed: ['2', '4'], bytes: 20 });
  assert.deepEqual(readdirSync(root).sort(), ['3', '5']);
  assert.deepEqual(prune({ root: join(work, 'absent'), keep: 1 }), { removed: [], bytes: 0 });
});
