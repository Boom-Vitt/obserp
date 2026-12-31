import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdtempSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { findTestedInstallers } from './find-tested-installers.mjs';
import { installers } from './installer-proof.mjs';

const fixture = JSON.parse(readFileSync(new URL('./fixtures/tested-installers.json', import.meta.url)));


async function exercise(options = {}) {
  const root = mkdtempSync(join(tmpdir(), 'reuse-test-'));
  const destination = join(root, 'dist');
  let run = { ...fixture.run, ...options.run };
  let clock = 0;
  const downloads = [];
  const calls = [];
  const api = async endpoint => {
    calls.push(endpoint);
    const url = new URL(`https://api.invalid/${endpoint}`);
    if (url.pathname.includes('/commits/')) {
      const ref = decodeURIComponent(url.pathname.split('/commits/')[1]);
      return options.commits?.[ref] ?? fixture.commits[ref];
    }
    if (url.pathname.endsWith('/workflows/obserp-release.yml/runs')) {
      return { workflow_runs: [run, ...(options.extraRuns ?? [])].filter(item => item.event === url.searchParams.get('event')) };
    }
    if (url.pathname.endsWith('/artifacts')) {
      const artifacts = structuredClone(options.artifacts ?? fixture.artifacts);
      if (options.witness) artifacts.push({ name: `installer-source-${run.run_attempt}`, expired: false });
      for (const attempt of Object.keys(options.witnesses ?? {})) artifacts.push({ name: `installer-source-${attempt}`, expired: false });
      for (const name of Object.keys(options.proofs ?? {})) artifacts.push({ name, expired: false });
      return { artifacts: artifacts.map(item => ({ ...item, expired: item.name === options.expire || item.expired })).slice((Number(url.searchParams.get('page')) - 1) * 100, Number(url.searchParams.get('page')) * 100) };
    }
    if (url.pathname.endsWith('/jobs')) return { jobs: (options.jobs ?? fixture.jobs).slice((Number(url.searchParams.get('page')) - 1) * 100, Number(url.searchParams.get('page')) * 100) };
    if (url.pathname.endsWith(`/runs/${run.id}`)) return run = { ...run, ...options.completion };
    throw new Error(`Unexpected API endpoint ${endpoint}`);
  };
  try {
    const result = await findTestedInstallers({ repo: fixture.repo, release: fixture.release, destination, api,
      requireTrustedSigning: options.requireTrustedSigning ?? false,
      now: () => clock, sleep: async ms => { clock += ms; }, waitMs: options.waitMs ?? 120_000,
      download: async (id, name, folder) => {
        downloads.push({ id, name });
        mkdirSync(folder, { recursive: true });
        if (name.startsWith('installer-source-')) writeFileSync(join(folder, 'source.json'), JSON.stringify(options.witnesses?.[name.slice('installer-source-'.length)] ?? options.witness));
        else if (options.proofs?.[name]) writeFileSync(join(folder, `${name.split('-proof-')[0]}-proof.json`), JSON.stringify(options.proofs[name]));
        else for (const file of installers[name].files) writeFileSync(join(folder, file), options.installerBytes?.[file] ?? 'fake installer bytes');
        if (name === options.downloadFailure) throw new Error('Fake expired download');
      },
    });
    return { ...result, files: result.reused ? readdirSync(destination) : [], waited: clock > 0, clock, downloads, calls };
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
}

for (const scenario of fixture.cases) test(scenario.name, async () => {
  const result = await exercise(scenario);
  for (const [key, value] of Object.entries(scenario.expected)) assert.equal(result[key], value);
  if (result.reused) assert.equal(result.files.length, 4);
});

test('PR reuse proves the checked-out merge tree instead of trusting the PR head', async () => {
  const result = await exercise({ run: { event: 'pull_request', head_sha: 'dddddddddddddddddddddddddddddddddddddddd' },
    witness: { sha: 'cccccccccccccccccccccccccccccccccccccccc', tree: 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', runAttempt: 1 } });
  assert.equal(result.reused, true);
  assert.equal(result.match, 'tree');
});

test('a different checked-out tree rejects an apparently matching PR head', async () => {
  const result = await exercise({ run: { event: 'pull_request' },
    witness: { sha: 'dddddddddddddddddddddddddddddddddddddddd', tree: 'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee', runAttempt: 1 } });
  assert.equal(result.reused, false);
});

test('old PR runs without source proof fall back', async () => {
  assert.equal((await exercise({ run: { event: 'pull_request' } })).reused, false);
});

test('partial reruns without installer proofs fall back', async () => {
  assert.equal((await exercise({ run: { run_attempt: 2 }, witnesses: { 1: { sha: fixture.run.head_sha, tree: fixture.commits.main.commit.tree.sha, runAttempt: 1 } } })).reused, false);
});

test('fork runs cannot supply release installers', async () => {
  assert.equal((await exercise({ run: { head_repository: { full_name: 'fork/repo' } } })).reused, false);
});

test('missing mandatory smoke jobs fall back', async () => {
  const result = await exercise({ jobs: fixture.jobs.filter(job => !job.name.endsWith('linux')) });
  assert.equal(result.reused, false);
});

test('a download that expires after discovery falls back without forwarding partial installers', async () => {
  const result = await exercise({ downloadFailure: 'linux-tarball' });
  assert.equal(result.reused, false);
  assert.deepEqual(result.files, []);
});

test('Windows failure omits only the optional installer', async () => {
  const result = await exercise({ downloadFailure: 'windows-setup' });
  assert.equal(result.reused, true);
  assert.equal(result.files.length, 3);
});

test('the immutable release tag wins when target_commitish has moved', async () => {
  const result = await exercise({ commits: { main: fixture.commits.dddddddddddddddddddddddddddddddddddddddd } });
  assert.equal(result.reused, true);
  assert.equal(result.targetMoved, true);
  assert.equal(result.targetSha, fixture.run.head_sha);
});

test('waiting stops at the shared deadline', async () => {
  const result = await exercise({ run: { status: 'in_progress', conclusion: null }, waitMs: 90_000 });
  assert.equal(result.reused, false);
  assert.equal(result.clock, 90_000);
});

test('a completed green run is preferred to waiting on an active run', async () => {
  const result = await exercise({ extraRuns: [{ ...fixture.run, id: 102, status: 'in_progress', conclusion: null }] });
  assert.equal(result.runId, 101);
  assert.equal(result.waited, false);
});

test('unproven successful jobs from earlier attempts cannot authorize reuse', async () => {
  assert.equal((await exercise({ run: { run_attempt: 2 }, witness: { sha: fixture.run.head_sha, tree: fixture.commits.main.commit.tree.sha, runAttempt: 2 } })).reused, false);
});

test('unproven legacy artifacts predating the run fall back', async () => {
  const result = await exercise({ run: { run_started_at: '2026-01-02T00:00:00Z' },
    artifacts: fixture.artifacts.map(artifact => ({ ...artifact, created_at: '2026-01-01T00:00:00Z' })) });
  assert.equal(result.reused, false);
});

test('a changed attempt without proofs while waiting falls back', async () => {
  const result = await exercise({ run: { status: 'in_progress', conclusion: null }, completion: { status: 'completed', conclusion: 'success', run_attempt: 2 } });
  assert.equal(result.reused, false);
});

test('smoke job pagination reaches required jobs beyond the first page', async () => {
  const jobs = [...Array.from({ length: 100 }, (_, index) => ({ name: `other-${index}`, conclusion: 'success', run_attempt: 1 })), ...fixture.jobs];
  const result = await exercise({ jobs });
  assert.equal(result.reused, true);
  assert(result.calls.some(call => call.includes('/jobs?filter=all&per_page=100&page=2')));
});

const checkedOut = { sha: 'cccccccccccccccccccccccccccccccccccccccc', tree: fixture.commits.main.commit.tree.sha, runAttempt: 1 };
function proof(kind, attempt) {
  return { format: 1, artifact: kind, job: installers[kind].job, sha: checkedOut.sha, tree: checkedOut.tree,
    runId: fixture.run.id, runAttempt: attempt,
    files: Object.fromEntries(installers[kind].files.map(file => [file, createHash('sha256').update('fake installer bytes').digest('hex')])) };
}
function partialRun(attempts = { macos: 1, linux: 1, windows: 2 }) {
  return { run: { event: 'pull_request', run_attempt: 2, head_sha: 'dddddddddddddddddddddddddddddddddddddddd' },
    witnesses: { 1: checkedOut },
    jobs: Object.entries(attempts).map(([name, run_attempt], index) => ({ id: index + 1, name: `build / ${name}`, run_attempt, conclusion: 'success' })),
    proofs: Object.fromEntries(Object.entries(installers).map(([kind, { job }]) => [`${kind}-proof-${attempts[job]}`, proof(kind, attempts[job])])) };
}

test('a successful Windows retry reuses original macOS and Linux installers', async () => {
  const result = await exercise(partialRun());
  assert.equal(result.reused, true);
  assert.equal(result.files.length, 4);
  assert.equal(result.sourceSha, checkedOut.sha);
  assert(result.downloads.some(item => item.name === 'installer-source-1'));
  assert(!result.downloads.some(item => item.name === 'installer-source-2'));
});

test('a successful macOS retry can reuse a proven older Linux job', async () => {
  const result = await exercise(partialRun({ macos: 2, linux: 1, windows: 1 }));
  assert.equal(result.reused, true);
  assert.equal(result.files.length, 4);
});

for (const [field, value] of Object.entries({ sha: fixture.run.head_sha, tree: 'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee', runId: 999, job: 'windows', runAttempt: 2 })) {
  test(`a mandatory proof with the wrong ${field} falls back`, async () => {
    const options = partialRun();
    options.proofs['macos-dmg-proof-1'][field] = value;
    assert.equal((await exercise(options)).reused, false);
  });
}

test('stale installer bytes cannot match a newer smoke proof', async () => {
  const options = partialRun({ macos: 2, linux: 1, windows: 1 });
  options.installerBytes = { 'obserp-macos-arm64.dmg': 'earlier artifact bytes' };
  assert.equal((await exercise(options)).reused, false);
});

test('a missing mandatory partial-rerun proof falls back', async () => {
  const options = partialRun();
  delete options.proofs['linux-tarball-proof-1'];
  assert.equal((await exercise(options)).reused, false);
});

test('an invalid optional Windows proof omits only Windows', async () => {
  const options = partialRun();
  options.proofs['windows-setup-proof-2'].runId = 999;
  const result = await exercise(options);
  assert.equal(result.reused, true);
  assert.equal(result.files.length, 3);
});

test('a failed latest job cannot be rescued by an older successful job or proof', async () => {
  const options = partialRun();
  options.jobs.push({ id: 99, name: 'build / macos', run_attempt: 2, conclusion: 'failure' });
  assert.equal((await exercise(options)).reused, false);
});

test('a base artifact upload collision cannot be hidden by an older proof', async () => {
  const options = partialRun({ macos: 2, linux: 1, windows: 1 });
  options.jobs.find(job => job.name.endsWith('macos')).conclusion = 'failure';
  options.proofs['macos-dmg-proof-1'] = proof('macos-dmg', 1);
  delete options.proofs['macos-dmg-proof-2'];
  assert.equal((await exercise(options)).reused, false);
});

test('a partial run finishing during the wait retains the original checked-out witness', async () => {
  const options = partialRun();
  options.run.status = 'in_progress';
  options.run.conclusion = null;
  options.completion = { status: 'completed', conclusion: 'success' };
  const result = await exercise(options);
  assert.equal(result.reused, true);
  assert.equal(result.waited, true);
});

test('first-attempt proofs also verify the unchanged artifact contract', async () => {
  const options = partialRun({ macos: 1, linux: 1, windows: 1 });
  options.run.run_attempt = 1;
  const result = await exercise(options);
  assert.equal(result.reused, true);
  assert.equal(result.files.length, 4);
});

test('trusted releases reject legacy installers and unsigned smoke proofs', async () => {
  assert.equal((await exercise({ requireTrustedSigning: true })).reused, false);
  assert.equal((await exercise({ ...partialRun(), requireTrustedSigning: true })).reused, false);
});

test('trusted releases require verified Windows and macOS proofs for the exact bytes', async () => {
  const options = { ...partialRun(), requireTrustedSigning: true };
  options.proofs['macos-dmg-proof-1'].trustedSigning = true;
  assert.equal((await exercise(options)).reused, false);
  options.proofs['windows-setup-proof-2'].trustedSigning = true;
  assert.equal((await exercise(options)).reused, true);
  options.installerBytes = { 'obserp-windows-x64-setup.exe': 'changed signed bytes' };
  assert.equal((await exercise(options)).reused, false);
});

test('on the Mac, earlier runs\' artifacts in the local store are listed and read before GitHub', async t => {
  const { withLocalStore } = await import('./find-tested-installers.mjs');
  const { store } = await import('./local-artifacts.mjs');
  const { mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } = await import('node:fs');
  const { tmpdir } = await import('node:os');
  const { join } = await import('node:path');
  const dir = mkdtempSync(join(tmpdir(), 'tested-local-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const root = join(dir, 'store');
  mkdirSync(join(dir, 'dist'));
  writeFileSync(join(dir, 'dist/obserp-macos-arm64.dmg'), 'dmg bytes');
  store({ root, runId: 101, attempt: 1, name: 'macos-dmg', paths: 'dist/obserp-macos-arm64.dmg', cwd: dir });
  const downloads = [];
  const sources = withLocalStore({ root,
    api: async path => ({ artifacts: path.includes('/runs/101/') ? [{ name: 'linux-tarball', expired: false }] : [] }),
    download: async (run, name) => { downloads.push(`${run}/${name}`); } });
  const listed = await sources.api('repos/o/r/actions/runs/101/artifacts?per_page=100&page=1');
  assert.deepEqual(listed.artifacts.map(artifact => artifact.name), ['linux-tarball', 'macos-dmg']);
  assert.ok(Date.parse(listed.artifacts[1].expires_at) > Date.now());
  assert.deepEqual((await sources.api('repos/o/r/actions/runs/101/artifacts?per_page=100&page=2')).artifacts.map(a => a.name), ['linux-tarball']);
  await sources.download(101, 'macos-dmg', join(dir, 'out'));
  assert.equal(readFileSync(join(dir, 'out/obserp-macos-arm64.dmg'), 'utf8'), 'dmg bytes');
  await sources.download(101, 'linux-tarball', join(dir, 'out2'));
  assert.deepEqual(downloads, ['101/linux-tarball']);
});
