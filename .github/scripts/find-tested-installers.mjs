#!/usr/bin/env node
import { execFileSync } from 'node:child_process';
import { appendFileSync, copyFileSync, lstatSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import { installerHashes, installers, validSha } from './installer-proof.mjs';
import { expiresAt, fetch as fetchLocal, locate, storeRoot } from './local-artifacts.mjs';

function readMetadata(path) {
  const stat = lstatSync(path);
  if (!stat.isFile() || stat.size > 8192) throw new Error('Invalid installer metadata');
  return JSON.parse(readFileSync(path, 'utf8'));
}

function latestJob(jobs, name) {
  return jobs.filter(job => job.name.split(' / ').at(-1) === name)
    .sort((a, b) => b.run_attempt - a.run_attempt || (b.id ?? 0) - (a.id ?? 0))[0];
}

export async function findTestedInstallers({ repo, release, api, download, destination = 'dist', requireTrustedSigning = false, now = Date.now, sleep = ms => new Promise(resolve => setTimeout(resolve, ms)), waitMs = 90 * 60_000 }) {
  const base = `repos/${repo}`;
  const commit = async ref => {
    const data = await api(`${base}/commits/${encodeURIComponent(ref)}`);
    if (!validSha(data.sha) || !validSha(data.commit?.tree?.sha)) throw new Error('Invalid commit response');
    return { sha: data.sha, tree: data.commit.tree.sha };
  };
  const list = async (endpoint, field) => {
    const items = [];
    for (let page = 1; ; page++) {
      const data = await api(`${endpoint}${endpoint.includes('?') ? '&' : '?'}per_page=100&page=${page}`);
      if (!Array.isArray(data[field])) throw new Error(`Invalid ${field} response`);
      items.push(...data[field]);
      if (data[field].length < 100) return items;
    }
  };
  const targetCommitish = await commit(release.target_commitish);
  const target = await commit(release.tag_name);
  const deadline = now() + Math.min(waitMs, 90 * 60_000);
  const runs = [];
  for (const event of ['push', 'pull_request']) {
    // shortcut: search the latest 100 runs per event; expand if release cadence exceeds retention.
    const data = await api(`${base}/actions/workflows/obserp-release.yml/runs?event=${event}&per_page=100`);
    if (!Array.isArray(data.workflow_runs)) throw new Error('Invalid workflow runs response');
    runs.push(...data.workflow_runs.filter(run => run.event === event && run.head_repository?.full_name === repo &&
      (run.status !== 'completed' || run.conclusion === 'success')));
  }
  runs.sort((a, b) => Number(b.status === 'completed') - Number(a.status === 'completed') || b.id - a.id);
  for (let run of runs) {
    const scratch = mkdtempSync(join(tmpdir(), 'tested-installers-'));
    try {
      let artifacts = await list(`${base}/actions/runs/${run.id}/artifacts`, 'artifacts');
      const available = name => artifacts.find(artifact => artifact.name === name && !artifact.expired &&
        (!artifact.expires_at || Date.parse(artifact.expires_at) > now()));
      const sourceForRun = async () => {
        const witnesses = artifacts.filter(artifact => /^installer-source-[1-9][0-9]*$/.test(artifact.name) &&
          Number(artifact.name.slice('installer-source-'.length)) <= run.run_attempt && available(artifact.name));
        witnesses.sort((a, b) => Number(b.name.slice('installer-source-'.length)) - Number(a.name.slice('installer-source-'.length)));
        const witness = witnesses[0];
        if (witness) {
          const folder = mkdtempSync(join(scratch, 'source-'));
          await download(run.id, witness.name, folder);
          const source = readMetadata(join(folder, 'source.json'));
          if (!validSha(source.sha) || !validSha(source.tree) || !Number.isSafeInteger(source.runAttempt) || source.runAttempt < 1 ||
              `installer-source-${source.runAttempt}` !== witness.name ||
              (await commit(source.sha)).tree !== source.tree) throw new Error('Invalid checked-out source witness');
          return source;
        }
        if ((run.event === 'push' && run.run_attempt === 1) || run.status !== 'completed') return commit(run.head_sha);
        return null;
      };
      const provisional = await sourceForRun();
      if (!provisional || (provisional.sha !== target.sha && provisional.tree !== target.tree)) continue;
      while (run.status !== 'completed' && now() < deadline) {
        await sleep(Math.min(60_000, deadline - now()));
        run = await api(`${base}/actions/runs/${run.id}`);
      }
      if (run.status !== 'completed' || run.conclusion !== 'success') continue;
      artifacts = await list(`${base}/actions/runs/${run.id}/artifacts`, 'artifacts');
      const source = await sourceForRun();
      if (!source || source.tree !== target.tree) continue;
      const match = source.sha === target.sha ? 'SHA' : 'tree';
      const jobs = await list(`${base}/actions/runs/${run.id}/jobs?filter=all`, 'jobs');
      const proofRequired = requireTrustedSigning || run.run_attempt > 1 || artifacts.some(artifact => Object.keys(installers).some(kind => artifact.name.startsWith(`${kind}-proof-`)));
      const staged = join(scratch, 'installers');
      mkdirSync(staged);
      for (const [name, installer] of Object.entries(installers)) {
        const optional = name === 'windows-setup' && !requireTrustedSigning;
        try {
          const job = latestJob(jobs, installer.job);
          if (!job || job.conclusion !== 'success' || !Number.isSafeInteger(job.run_attempt) || job.run_attempt < 1 || job.run_attempt > run.run_attempt || !available(name)) {
            throw new Error(`Missing successful installer smoke: ${installer.job}`);
          }
          const proofName = `${name}-proof-${job.run_attempt}`;
          let proof;
          if (available(proofName)) {
            const folder = join(scratch, proofName);
            await download(run.id, proofName, folder);
            proof = readMetadata(join(folder, `${name}-proof.json`));
            if (proof.format !== 1 || proof.artifact !== name || proof.job !== installer.job || proof.runId !== run.id ||
                proof.runAttempt !== job.run_attempt || proof.sha !== source.sha || proof.tree !== source.tree ||
                Object.keys(proof.files ?? {}).sort().join('\0') !== [...installer.files].sort().join('\0')) {
              throw new Error(`Installer proof differs from its smoke job: ${name}`);
            }
            if (requireTrustedSigning && name !== 'linux-tarball' && proof.trustedSigning !== true) {
              throw new Error(`Installer has no verified publisher signing: ${name}`);
            }
          } else if (proofRequired || job.run_attempt !== 1 || (run.run_started_at &&
              !(Date.parse(available(name).created_at) >= Date.parse(run.run_started_at)))) {
            throw new Error(`Missing installer proof: ${name}`);
          }
          const folder = join(scratch, name);
          await download(run.id, name, folder);
          const hashes = await installerHashes(name, folder);
          if (proof && installer.files.some(file => hashes[file] !== proof.files[file])) throw new Error(`Installer bytes differ from smoke proof: ${name}`);
          for (const file of installer.files) copyFileSync(join(folder, file), join(staged, file));
          if (requireTrustedSigning) writeFileSync(join(staged, `${name}-proof.json`), JSON.stringify(proof));
        } catch (error) {
          if (!optional) throw error;
        }
      }
      const currentTag = await commit(release.tag_name);
      if (currentTag.sha !== target.sha) throw new Error('Release tag moved during artifact download');
      mkdirSync(destination, { recursive: true });
      for (const { files } of Object.values(installers)) for (const file of files) {
        try { copyFileSync(join(staged, file), join(destination, file)); } catch (error) {
          if (error.code !== 'ENOENT' || file !== installers['windows-setup'].files[0]) throw error;
        }
      }
      if (requireTrustedSigning) for (const name of Object.keys(installers)) {
        copyFileSync(join(staged, `${name}-proof.json`), join(destination, `${name}-proof.json`));
      }
      return { reused: true, runId: run.id, sourceSha: source.sha, targetSha: target.sha, targetTree: target.tree, match,
        targetMoved: targetCommitish.sha !== target.sha };
    } catch {
      continue;
    } finally {
      rmSync(scratch, { recursive: true, force: true });
    }
  }
  return { reused: false };
}

// On the self-hosted Mac, earlier runs' Mac artifacts are in its local store, not GitHub's storage
// (see local-artifacts.mjs). They are listed beside the API's artifacts and read from the store first;
// the proof and byte checks above apply to them unchanged.
export function withLocalStore({ api, download, root }) {
  return {
    api: async path => {
      const data = await api(path);
      const run = path.match(/\/actions\/runs\/([1-9][0-9]*)\/artifacts\?(?:[^#]*&)?page=1(?:&|$)/)?.[1];
      if (!run || !Array.isArray(data.artifacts)) return data;
      const names = new Set(data.artifacts.map(artifact => artifact.name));
      const expires = new Date(expiresAt(join(root, run))).toISOString();
      const local = locate({ root, runId: run, pattern: '*' }).filter(artifact => !names.has(artifact.name))
        .map(artifact => ({ name: artifact.name, expired: false, created_at: artifact.created_at, expires_at: expires }));
      return { ...data, artifacts: [...data.artifacts, ...local] };
    },
    download: async (run, name, folder) => {
      if (!fetchLocal({ root, runId: run, name, dest: folder }).length) await download(run, name, folder);
    },
  };
}

export async function main(env = process.env) {
  const repo = env.GH_REPO;
  const event = JSON.parse(readFileSync(env.GITHUB_EVENT_PATH, 'utf8'));
  const gh = args => execFileSync('gh', args, { encoding: 'utf8', timeout: 120_000, maxBuffer: 16 * 1024 * 1024 });
  let result = { reused: false };
  try {
    let sources = {
      api: async path => JSON.parse(gh(['api', path])),
      download: async (run, name, folder) => { gh(['run', 'download', String(run), '--repo', repo, '--name', name, '--dir', folder]); },
    };
    if (env.ARTIFACT_STORE === 'local') sources = withLocalStore({ ...sources, root: storeRoot(env) });
    result = await findTestedInstallers({ repo, release: event.release,
      requireTrustedSigning: env.REQUIRE_TRUSTED_SIGNING === '1', ...sources });
  } catch {
    result = { reused: false };
  }
  appendFileSync(env.GITHUB_OUTPUT, `reused=${result.reused}\nrun-id=${result.runId ?? ''}\nmatch=${result.match ?? ''}\ntarget-sha=${result.targetSha ?? ''}\ntarget-tree=${result.targetTree ?? ''}\n`);
  const summary = result.reused
    ? `Reused [run ${result.runId}](https://github.com/${repo}/actions/runs/${result.runId}), ${result.match} match, tested source ${result.sourceSha}.${result.targetMoved ? ' The release tag, rather than the moved target branch, selected the source.' : ''}`
    : 'No matching successful run with available, smoke-tested installers. Building normally.';
  appendFileSync(env.GITHUB_STEP_SUMMARY, `${summary}\n`);
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) await main();
