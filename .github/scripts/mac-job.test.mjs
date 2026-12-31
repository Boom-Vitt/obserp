import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';

import { prepare, cleanup, ownedImages, ownedProcesses, stopOwnedProcesses } from '../actions/mac-job/main.mjs';
const entries = file => Object.fromEntries(readFileSync(file, 'utf8').trim().split('\n').map(line => {
  const at = line.indexOf('='); return [line.slice(0, at), line.slice(at + 1)];
}));
function fixture() {
  const root = mkdtempSync(join(tmpdir(), 'mac-job-test-'));
  const workspace = join(root, '_work', 'fixture', 'fixture');
  const temp = join(root, '_work', '_temp');
  mkdirSync(workspace, { recursive: true }); mkdirSync(temp);
  const env = { RUNNER_ENVIRONMENT: 'self-hosted', GITHUB_REPOSITORY: 'fixture/fixture', GITHUB_WORKSPACE: workspace,
    RUNNER_TEMP: temp, GITHUB_ENV: join(temp, 'env'), GITHUB_STATE: join(temp, 'state') };
  return { root, workspace, temp, env };
}

test('Mac jobs isolate profiles, reserve distinct ports and remove only their own files', async () => {
  const f = fixture();
  try {
    writeFileSync(join(f.root, 'keep'), 'sentinel');
    writeFileSync(join(f.workspace, 'checkout'), 'fixture');
    await prepare(f.env, 'darwin');
    const values = entries(f.env.GITHUB_ENV);
    const state = entries(f.env.GITHUB_STATE);
    assert.ok(values.OBSERP_DATA.startsWith(state.root));
    assert.ok(values.RUNNER_TOOL_CACHE.startsWith(state.root));
    assert.equal(values.AGENT_TOOLSDIRECTORY, values.RUNNER_TOOL_CACHE);
    assert.equal(existsSync(values.AGENT_TOOLSDIRECTORY), true);
    assert.equal(values.OLLAMA_HOST, '127.0.0.1:1');
    assert.equal(new Set([new URL(values.OBSERP_ERP_URL).port, ...['API', 'AUTH', 'REST', 'PG'].map(key => values[`OBSERP_${key}_PORT`]), values.SMOKE_PORT]).size, 6);
    for (const value of [new URL(values.OBSERP_ERP_URL).port, ...['API', 'AUTH', 'REST', 'PG'].map(key => values[`OBSERP_${key}_PORT`]), values.SMOKE_PORT]) {
      assert.ok(![3100, 3210, 5432, 11434, 54321, 54323, 54324, 54325, 54329].includes(Number(value)));
    }
    assert.equal(values.HOME, undefined);
    cleanup({ ...f.env, STATE_root: state.root, STATE_workspace: state.workspace });
    assert.equal(existsSync(state.root), false);
    assert.equal(existsSync(join(f.workspace, 'checkout')), false);
    assert.equal(readFileSync(join(f.root, 'keep'), 'utf8'), 'sentinel');
  } finally { rmSync(f.root, { recursive: true, force: true }); }
});

test('host, mismatched checkout and symlink cleanup guards fail before deleting anything', async () => {
  const f = fixture();
  try {
    await assert.rejects(prepare({ ...f.env, RUNNER_ENVIRONMENT: 'github-hosted' }, 'darwin'));
    await assert.rejects(prepare(f.env, 'linux'));
    writeFileSync(join(f.workspace, 'keep'), 'sentinel');
    const outside = join(f.temp, 'outside'); mkdirSync(outside);
    const linked = join(f.temp, 'mac-job-link'); symlinkSync(outside, linked);
    for (const state of [
      { STATE_root: outside, STATE_workspace: f.workspace },
      { STATE_root: linked, STATE_workspace: f.workspace },
      { STATE_root: join(f.temp, 'mac-job-fake'), STATE_workspace: f.root },
    ]) assert.throws(() => cleanup({ ...f.env, ...state }));
    assert.equal(readFileSync(join(f.workspace, 'keep'), 'utf8'), 'sentinel');
    assert.equal(existsSync(outside), true);
    cleanup(f.env);
  } finally { rmSync(f.root, { recursive: true, force: true }); }
});

test('left-over processes are found by this job\'s folders and their descendants, never by name', () => {
  const root = '/runner/_work/_temp/mac-job-abc';
  const workspace = '/runner/_work/obserp/obserp';
  const listing = [
    ' 10     1 /sbin/launchd',
    ` 20    10 ${workspace}/dist/bundle/postgres/bin/postgres -D /elsewhere`,
    ` 21    20 postgres: checkpointer`,
    ` 30     1 /usr/bin/ssh -p ${root}x`,
    ` 40     1 node ${root}/tmp/serve --port 1`,
    ` 41    40 /Applications/Ollama.app/Contents/Resources/ollama serve`,
    ' 50     1 tail -f /runner/_work/obserp/obserp/dist/serve.log',
    ' 60     1 /Applications/Ollama.app/Contents/Resources/ollama serve',
    ` 70     1 node ${workspace}/.github/actions/mac-job/post.mjs`,
    ' 71     1 /Applications/Ollama.app/Contents/MacOS/Ollama',
  ].join('\n');
  assert.deepEqual(ownedProcesses(listing, { root, workspace }, 70).sort((a, b) => a - b), [20, 21, 40, 41]);
});

test('disk images are detached only when their file is inside this job\'s folders', () => {
  const root = '/runner/_work/_temp/mac-job-abc';
  const workspace = '/runner/_work/obserp/obserp';
  const image = (file, ...entries) => ({ 'image-path': file, 'system-entities': entries });
  const info = { images: [
    image(`${workspace}/dist/obserp-macos-arm64.dmg`, { 'dev-entry': '/dev/disk7' }, { 'dev-entry': '/dev/disk7s1', 'mount-point': '/Volumes/obserp 1' }),
    image(`${root}/tmp/tmp.x/copy.dmg`, { 'mount-point': '/Volumes/other' }),
    image('/Users/owner/Downloads/obserp-macos-arm64.dmg', { 'dev-entry': '/dev/disk9s1', 'mount-point': '/Volumes/obserp' }),
    image(`${workspace}x/dist/obserp.dmg`, { 'dev-entry': '/dev/disk8' }),
  ] };
  assert.deepEqual(ownedImages(info, [root, workspace]).map(({ file, disk, mounts }) => ({ file, disk, mounts })), [
    { file: `${workspace}/dist/obserp-macos-arm64.dmg`, disk: '/dev/disk7', mounts: ['/Volumes/obserp 1'] },
    { file: `${root}/tmp/tmp.x/copy.dmg`, disk: undefined, mounts: ['/Volumes/other'] },
  ]);
});

test('cleanup stops a process the job left running and leaves an unrelated one alone', async () => {
  const f = fixture();
  const sleeper = (...args) => spawn(process.execPath, ['-e', 'setTimeout(() => {}, 60000)', ...args], { stdio: 'ignore' });
  const owned = sleeper(join(f.root, '_work', '_temp', 'mac-job-left', 'serve'));
  const other = sleeper(join(f.root, 'not-this-job'));
  const exited = new Promise(done => owned.once('exit', done));
  try {
    await new Promise(done => setTimeout(done, 300));
    const stopped = stopOwnedProcesses([join(f.root, '_work', '_temp', 'mac-job-left'), f.workspace]);
    assert.deepEqual(stopped, [owned.pid]);
    await exited;
    assert.doesNotThrow(() => process.kill(other.pid, 0));
  } finally { owned.kill('SIGKILL'); other.kill('SIGKILL'); rmSync(f.root, { recursive: true, force: true }); }
});
