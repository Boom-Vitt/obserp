import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import { allocatePorts } from '../../../scripts/qa/isolation.mjs';
import os from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

function workspacePaths(env) {
  if (env.RUNNER_ENVIRONMENT !== 'self-hosted') throw new Error('Self-hosted runner required');
  const workspace = fs.realpathSync(env.GITHUB_WORKSPACE);
  const temp = fs.realpathSync(env.RUNNER_TEMP);
  const repo = env.GITHUB_REPOSITORY?.split('/')[1];
  const work = path.dirname(path.dirname(workspace));
  if (!repo || path.basename(workspace) !== repo || path.basename(path.dirname(workspace)) !== repo
      || path.basename(work) !== '_work' || path.dirname(temp) !== work
      || workspace.startsWith('/Applications/') || workspace.startsWith(path.join(os.homedir(), '.local', 'share', 'boombignose') + path.sep)) {
    throw new Error('Refusing a workspace outside the owned runner checkout');
  }
  return { workspace, temp };
}

export async function prepare(env = process.env, platform = os.platform()) {
  if (platform !== 'darwin') throw new Error('Mac isolation requires macOS');
  const { workspace, temp } = workspacePaths(env);
  const root = fs.mkdtempSync(path.join(temp, 'mac-job-'));
  fs.chmodSync(root, 0o700);
  fs.appendFileSync(env.GITHUB_STATE, `root=${root}\nworkspace=${workspace}\n`);
  const values = {
    TMPDIR: path.join(root, 'tmp'),
    XDG_DATA_HOME: path.join(root, 'data'),
    XDG_CONFIG_HOME: path.join(root, 'config'),
    OBSERP_DATA: path.join(root, 'profile'),
    // Tool installers (setup-go) cache per job, not in the runner's shared cache.
    RUNNER_TOOL_CACHE: path.join(root, 'toolcache'),
    AGENT_TOOLSDIRECTORY: path.join(root, 'toolcache'),
  };
  for (const value of Object.values(values)) fs.mkdirSync(value, { recursive: true, mode: 0o700 });
  const ports = await allocatePorts();
  Object.assign(values, {
    OBSERP_ERP_URL: `http://127.0.0.1:${ports.erp}`,
    OBSERP_API_PORT: ports.api, OBSERP_AUTH_PORT: ports.auth,
    OBSERP_REST_PORT: ports.rest, OBSERP_PG_PORT: ports.pg, SMOKE_PORT: ports.model,
    OLLAMA_HOST: '127.0.0.1:1',
  });
  fs.appendFileSync(env.GITHUB_ENV, Object.entries(values).map(([key, value]) => `${key}=${value}\n`).join(''));
}

/** Disk images whose backing file lies inside one of this job's folders (hdiutil info as JSON). */
export function ownedImages(info, dirs) {
  return (info.images ?? []).filter(image => dirs.some(dir => typeof image['image-path'] === 'string' && image['image-path'].startsWith(dir + path.sep)))
    .map(image => {
      const entries = image['system-entities'] ?? [];
      return { file: image['image-path'], disk: entries.map(entry => entry['dev-entry']?.match(/^\/dev\/disk\d+/)?.[0]).find(Boolean),
        mounts: entries.map(entry => entry['mount-point']).filter(Boolean) };
    });
}

/**
 * Process ids this job started, and everything they started: a command line that names the job's own temporary
 * folder anywhere, or that runs a program from the checkout (an owner's `tail` of a file there is not ours).
 */
export function ownedProcesses(listing, { root, workspace }, self = process.pid) {
  const rows = listing.split('\n').map(line => line.match(/^\s*(\d+)\s+(\d+)\s+(.*)$/)).filter(Boolean)
    .map(([, pid, ppid, command]) => ({ pid: Number(pid), ppid: Number(ppid), command }));
  const owned = new Set(rows.filter(row => row.pid !== self && (row.command.includes(root + path.sep) || row.command.startsWith(workspace + path.sep))).map(row => row.pid));
  for (let grew = true; grew;) {
    grew = false;
    for (const row of rows) if (row.pid !== self && !owned.has(row.pid) && owned.has(row.ppid)) { owned.add(row.pid); grew = true; }
  }
  return [...owned];
}

const gone = pid => { try { process.kill(pid, 0); return false; } catch (error) { return error.code === 'ESRCH'; } };
const pause = ms => Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, ms);

/** Stop what this job left running, by process id and only from its own folders: a cancelled or killed step can orphan servers. */
export function stopOwnedProcesses(dirs) {
  const listing = execFileSync('ps', ['-axww', '-o', 'pid=,ppid=,command='], { encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 });
  const pids = ownedProcesses(listing, { root: dirs[0], workspace: dirs[1] });
  for (const signal of ['SIGTERM', 'SIGKILL']) {
    for (const pid of pids) if (!gone(pid)) try { process.kill(pid, signal); } catch { /* exited meanwhile */ }
    for (let waited = 0; signal === 'SIGTERM' && waited < 50 && !pids.every(gone); waited++) pause(100);
  }
  return pids;
}

/** Detach disk images the job mounted from its own folders; a volume it did not mount is never touched. */
export function detachOwnedImages(dirs) {
  const info = JSON.parse(execFileSync('plutil', ['-convert', 'json', '-o', '-', '-'], {
    input: execFileSync('hdiutil', ['info', '-plist'], { maxBuffer: 64 * 1024 * 1024 }), encoding: 'utf8' }));
  const images = ownedImages(info, dirs);
  for (const image of images) {
    for (const target of image.disk ? [image.disk] : image.mounts) {
      try { execFileSync('hdiutil', ['detach', target, '-force'], { stdio: 'ignore' }); } catch { /* already detached */ }
    }
  }
  return images;
}

export function cleanup(env = process.env, platform = os.platform()) {
  if (!env.STATE_root || !env.STATE_workspace) return;
  const { workspace, temp } = workspacePaths(env);
  const root = path.resolve(env.STATE_root);
  if (workspace !== env.STATE_workspace || path.dirname(root) !== temp || !path.basename(root).startsWith('mac-job-')
      || fs.existsSync(root) && fs.realpathSync(root) !== root) throw new Error('Refusing cleanup of an unowned job');
  if (platform === 'darwin') {
    for (const [what, sweep] of [['processes', stopOwnedProcesses], ['disk images', detachOwnedImages]]) {
      try {
        const found = sweep([root, workspace]);
        if (found.length) console.log(`mac-job: cleaned up ${found.length} left-over ${what}`);
      } catch (error) { console.error(`mac-job: could not check for left-over ${what}: ${error.message}`); }
    }
  }
  fs.rmSync(root, { recursive: true, force: true });
  for (const entry of fs.readdirSync(workspace)) fs.rmSync(path.join(workspace, entry), { recursive: true, force: true });
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) prepare().catch(error => { console.error(error.message); process.exitCode = 1; });
