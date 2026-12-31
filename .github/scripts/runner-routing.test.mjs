import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFileSync, readdirSync } from 'node:fs';
import test from 'node:test';

const workflows = new URL('../workflows/', import.meta.url);
const read = name => readFileSync(new URL(name, workflows), 'utf8');
const jobs = source => [...source.slice(source.indexOf('\njobs:')).matchAll(/^  ([\w-]+):\n([\s\S]*?)(?=^  [\w-]+:\n|(?![\s\S]))/gm)];

const hosted = /^(ubuntu-latest|ubuntu-24\.04|macos-15|macos-latest|windows-latest)$/;

test('every job names a GitHub-hosted runner, and no repository variable can change it', () => {
  // A public repository runs strangers' pull requests: a self-hosted machine must never pick one up.
  let count = 0;
  for (const name of readdirSync(workflows)) {
    for (const [, job, body] of jobs(read(name))) {
      const line = body.match(/^    runs-on: (.+)$/m)?.[1];
      if (!line) { assert.match(body, /^    uses: \.\//m, `${name}/${job} calls a reusable workflow`); continue; }
      count++;
      if (line === '${{ matrix.runner }}') {
        const labels = [...body.matchAll(/^\s+(?:- )?runner: (.+)$/gm)].map(([, label]) => label);
        assert.ok(labels.length > 0, `${name}/${job}`);
        for (const label of labels) assert.match(label, hosted, `${name}/${job}`);
      } else assert.match(line, hosted, `${name}/${job}`);
      if (body.includes('uses: actions/checkout@')) assert.match(body, /persist-credentials: false/, `${name}/${job}`);
    }
  }
  assert.ok(count >= 40, `all jobs are inventoried (${count})`);
});

test('installer jobs wait for the macOS smoke and use their own PostgreSQL', () => {
  const installers = read('obserp-installers.yml');
  assert.match(installers, /needs.macos-smoke.result == 'success'/);
  assert.doesNotMatch(installers, /OBSERP_PG_BIN="\$GITHUB_WORKSPACE/);
  assert.match(installers, /OBSERP_PG_BIN: \$\{\{ github.workspace \}\}\/dist\/bundle\/postgres\/bin/);
});

test('ERP core flows use a native per-job stack and always clean up', () => {
  const entries = new Map(jobs(read('erp-e2e.yml')).map(([, job, body]) => [job, body]));
  for (const job of ['oidc-flow', 'core-flows']) {
    const body = entries.get(job);
    assert.ok(body, job);
    assert.match(body, /runs-on: ubuntu-24\.04\n/);
    assert.match(body, /- name: Prepare an isolated (OIDC )?stack\n\s+run: [|\s]*sh \.github\/scripts\/pg-stack\.sh prepare/);
    assert.match(body, /- name: Stop the (isolated|local) stack\n\s+if: always\(\)\n\s+run: sh \.github\/scripts\/pg-stack\.sh stop\n/);
    assert.doesNotMatch(body, /stop --all|setup-cli|prune|pkill|killall|\bsudo\b(?![\s\S]{0,40}tee \/etc\/apt)/);
  }
  // The desktop database differs from Supabase's (owner role, no extensions schema); this test builds that shape inside the job's own stack.
  assert.match(entries.get('core-flows'), /- name: Test issuing vendor withholding certificates as the desktop database owner\n\s+run: node db\/tests\/vendor-certificate-desktop-owner\.test\.mjs\n/);
  // pgTAP runs as postgres; the quote guard must also accept the desktop owner that owns the conversion command.
  assert.match(entries.get('core-flows'), /- name: Test converting quotes as the desktop database owner\n\s+run: node db\/tests\/quote-conversion-desktop-owner\.test\.mjs\n/);
  assert.match(entries.get('core-flows'), /- name: Set apt retries\n\s+if: runner\.os == 'Linux'/);
  // The quote list view is read-only and its grants are the only thing that keeps `anon` out; this file is the gate on them.
  assert.match(entries.get('core-flows'), /- name: Test the quote list view[^\n]*\n\s+run: sh \.github\/scripts\/pgtap\.sh "\$PWD\/db\/tests\/quote_list_view\.sql"\n/);
  // The script that runs on the shared Mac listens on loopback only, on a free port none of the owner's installs use,
  // and deletes its own checkout's cluster and nothing else.
  const stack = readFileSync(new URL('./pg-stack.sh', import.meta.url), 'utf8');
  assert.match(stack, /freePort\(55000, 60000, /);
  assert.match(stack, /-c listen_addresses=127\.0\.0\.1 -c port=\$port -c unix_socket_directories= /);
  assert.match(stack, /rm -rf "\$data" "\$state\/pgpass" "\$state\/pg\.password" "\$state\/bin\/psql" "\$state\/isolation\.json"\n/);
  assert.doesNotMatch(stack, /stop --all|prune|pkill|killall|pg_ctl[^\n]*kill/);
});

test('macOS installer smoke and DMG jobs run on hosted Macs and keep the signing steps', () => {
  const entries = new Map(jobs(read('obserp-installers.yml')).map(([, job, text]) => [job, text]));
  for (const job of ['macos-smoke', 'macos']) {
    const body = entries.get(job);
    assert.match(body, /runs-on: macos-15\n/, job);
    assert.match(body, /- uses: \.\/\.github\/actions\/mac-job\n\s+if: runner\.environment == 'self-hosted'/, job);
    assert.match(body, /cache: \$\{\{ runner\.environment == 'github-hosted' \}\}/, job);
    assert.doesNotMatch(body, /\bsudo\b[\s\S]*Applications|pkill|killall|hdiutil detach|ollama (stop|serve)/, job);
  }
  // The signing steps are as they were: the environment, the certificate import and notarization inside make-dmg.sh.
  assert.match(entries.get('macos'), /environment: macos-signing\n/);
  assert.match(entries.get('macos'), /run: sh packaging\/macos\/ci-keychain\.sh/);
  assert.match(entries.get('macos'), /run: sh packaging\/macos\/make-dmg\.sh/);
});

test('the native smoke runs only on ports and folders of its own on a shared Mac', () => {
  const source = readFileSync(new URL('../../packaging/linux/smoke-bundle.sh', import.meta.url), 'utf8');
  const resolver = source.match(/<<'JS'\n([\s\S]*?)\nJS\n/)[1];
  const resolve = env => execFileSync(process.execPath, ['-'], { input: resolver, env: { PATH: process.env.PATH, ...env }, encoding: 'utf8', stdio: ['pipe', 'pipe', 'pipe'] }).trim();
  const refused = env => assert.throws(() => resolve(env), /must not use its owner's ports/);
  // Hosted and local runs keep the old defaults.
  assert.equal(resolve({}), 'http://127.0.0.1:3100 3100 54321 54323 54324 54329 11434 127.0.0.1:11434');
  // mac-job gives a self-hosted job free ports and points OLLAMA_HOST at a dead one; the smoke serves its model daemon on SMOKE_PORT.
  const job = { RUNNER_ENVIRONMENT: 'self-hosted', OBSERP_ERP_URL: 'http://127.0.0.1:61001', OBSERP_API_PORT: '61002', OBSERP_AUTH_PORT: '61003',
    OBSERP_REST_PORT: '61004', OBSERP_PG_PORT: '61005', OLLAMA_HOST: '127.0.0.1:1', SMOKE_PORT: '61006' };
  assert.equal(resolve(job), 'http://127.0.0.1:61001 61001 61002 61003 61004 61005 61006 127.0.0.1:61006');
  // The owner's Ollama and installed app ports are refused, never adopted.
  refused({ ...job, SMOKE_PORT: '11434' });
  refused({ ...job, SMOKE_PORT: undefined, OLLAMA_HOST: '127.0.0.1:11434' });
  refused({ ...job, SMOKE_PORT: undefined, OLLAMA_HOST: undefined });
  refused({ ...job, OBSERP_ERP_URL: 'http://127.0.0.1:3100' });
  refused({ ...job, OBSERP_PG_PORT: '5432' });
  // Whatever happens, the services and the data folder go: a cancel signal leaves through the EXIT trap.
  assert.match(source, /trap 'exit 143' TERM/);
  assert.match(source, /trap 'cleanup; rm -rf "\$data"' EXIT/);
  assert.match(source, /"\$data\/obserp-cli" stop/);
  const dmg = readFileSync(new URL('../../packaging/macos/make-dmg.sh', import.meta.url), 'utf8');
  // A shared Mac keeps the owner's volumes and Finder alone; this script detaches only what it mounted.
  assert.match(dmg, /if \[ "\$shared_mac" = 0 \]; then\n  for stale in \/Volumes\/obserp\*/);
  assert.match(dmg, /if \[ "\$shared_mac" = 0 \] && command -v osascript/);
  assert.match(dmg, /trap 'exit 143' TERM/);
  assert.match(dmg, /for mounted in "\$rw_mount" "\$final_mount"/);
});

test('browser and installer jobs on the shared Mac are told Tailscale is not installed and report whether it keeps running', () => {
  for (const [file, names] of [['erp-e2e.yml', ['oidc-flow', 'core-flows']], ['obserp-installers.yml', ['macos-smoke', 'macos']]]) {
    const entries = new Map(jobs(read(file)).map(([, job, body]) => [job, body]));
    for (const job of names) {
      const body = entries.get(job);
      assert.match(body, /\n    env:\n(?:      .*\n)*?      OBSERP_TAILSCALE_CLI: none\n/, `${file}/${job} hides the machine's Tailscale from the app`);
      // Before the first job step that could start anything: right after the isolation action.
      assert.match(body, /- uses: \.\/\.github\/actions\/mac-job\n\s+if: runner\.environment == 'self-hosted'\n\s+- name: Report whether this Mac's Tailscale is running before the job\n\s+if: runner\.environment == 'self-hosted'\n\s+timeout-minutes: 2\n\s+run: sh \.github\/scripts\/tailscale-guard\.sh before\n/, `${file}/${job}`);
      // And last, whatever failed or was cancelled before it; it only reports, so a person quitting Tailscale mid-run does not fail the job.
      assert.match(body, /- name: Report whether this Mac's Tailscale is still running\n\s+if: always\(\) && runner\.environment == 'self-hosted'\n\s+timeout-minutes: 2\n\s+run: sh \.github\/scripts\/tailscale-guard\.sh after\n\s*$/, `${file}/${job} ends with the guard`);
    }
  }
});

test('secret scanner installer pins both supported archive checksums', () => {
  const source = readFileSync(new URL('./install-gitleaks.sh', import.meta.url), 'utf8');
  assert.match(source, /Darwin:arm64\) target=darwin_arm64; checksum=d942f3ad147250c9edbaab3fed9e482f98d3b59ba10ae97b8d75647e3ade492c/);
  assert.match(source, /Linux:x86_64\) target=linux_x64; checksum=a65b5253807a68ac0cafa4414031fd740aeb55f54fb7e55f386acb52e6a840eb/);
  assert.match(source, /shasum -a 256 -c/);
});

test('Pages uses a portable tar artifact without requiring GNU tar on Mac', () => {
  assert.match(read('pages.yml'), /cp -RL site\/\./);
  assert.match(read('pages.yml'), /name: github-pages/);
  assert.doesNotMatch(read('pages.yml'), /upload-pages-artifact|gtar|hard-dereference/);
});
