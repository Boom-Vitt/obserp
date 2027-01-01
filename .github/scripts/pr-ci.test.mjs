import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { classifyPaths, assertResults } from './pr-ci.mjs';

for (const path of ['README.md', 'docs/testing/ci.md', 'mobile/ios/Runner/AppDelegate.swift', 'obserp/README.md']) {
  test(`${path} skips ERP builds`, () => {
    const plan = classifyPaths([path]);
    assert.equal(plan.bundles, false);
    assert.equal(plan.checks, false);
    assert.equal(plan.browser, false);
  });
}
for (const path of ['lib/finance/example.test.ts', 'db/tests/example.sql', 'e2e/example.spec.ts', 'scripts/qa/example.mjs', 'obserp/internal/bundle/example_test.go', 'packaging/brand/test_render.py', 'packaging/brand/render_test.py', 'scripts/test-bank-statement.mjs']) {
  test(`${path} runs checks without portable builds`, () => {
    const plan = classifyPaths([path]);
    assert.equal(plan.bundles, false);
    assert.equal(plan.checks, true);
  });
}
for (const path of ['app/(app)/pos/page.tsx', 'lib/fhir/r4-mapper.ts', 'components/button.tsx', 'ee/portal/page.tsx', 'public/logo.png', 'packaging/fonts/example.ttf', 'public/robots.txt', 'obserp/internal/bundle/example.go', 'packaging/postgres/build.sh', 'db/migrations/20990101000000_example.sql', 'package.json', 'pnpm-lock.yaml', 'next.config.ts', 'proxy.ts', 'instrumentation.ts', 'tsconfig.pro.json', 'patches/example.patch', '.github/scripts/build-standalone.sh', '.github/workflows/pr-ci.yml']) {
  test(`${path} requires all portable bundles`, () => {
    assert.equal(classifyPaths([path]).bundles, true);
  });
}

test('packaged fonts run artwork and browser checks', () => {
  const plan = classifyPaths(['packaging/fonts/IBMPlexSansThai-Regular.ttf']);
  assert.equal(plan.artwork, true);
  assert.equal(plan.browser, true);
});

test('complete diff sees deletions and both sides of renames', () => {
  const dir = mkdtempSync(join(tmpdir(), 'pr-ci-'));
  const git = (...args) => execFileSync('git', args, { cwd: dir, encoding: 'utf8' });
  try {
    git('init', '-q');
    writeFileSync(join(dir, 'package.json'), '{}');
    git('add', '.');
    const base = git('write-tree').trim();
    git('mv', 'package.json', 'README.md');
    const files = git('diff', '--name-only', '--no-renames', '-z', '--cached', base).split('\0').filter(Boolean);
    assert.equal(classifyPaths(files).bundles, true);
    assert.equal(classifyPaths([...Array.from({ length: 350 }, (_, i) => `docs/${i}.md`), ...files]).bundles, true);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('runtime/artwork and desktop lanes keep their distinct coverage', () => {
  assert.equal(classifyPaths(['packaging/macos/render-background.swift']).artwork, true);
  assert.equal(classifyPaths(['lib/branding.test.ts']).artwork, true);
  assert.equal(classifyPaths(['obserp/main.go']).desktop, true);
  assert.equal(classifyPaths(['lib/example.ts']).desktop, false);
  assert.equal(classifyPaths(['lib/example.ts']).browser, true);
  assert.equal(classifyPaths(['e2e/example.spec.ts']).browser, true);
  assert.equal(classifyPaths(['tests/theme/example.spec.ts']).browser, true);
  assert.equal(classifyPaths(['scripts/testing/theme-web.mjs']).browser, true);
  assert.equal(classifyPaths(['scripts/testing/theme-web.mjs']).bundles, false);
  for (const script of ['pg-stack', 'pgtap', 'apt-install', 'apt-mirror-fallback']) {
    assert.equal(classifyPaths([`.github/scripts/${script}.sh`]).browser, true);
  }
  // They shape the native test database and fetch the pinned binaries the browser suites run against.
  for (const path of ['.github/scripts/pg-shape.sql', '.github/scripts/fetch-pinned.mjs', 'scripts/qa/isolation.mjs']) {
    assert.equal(classifyPaths([path]).browser, true, path);
  }
  assert.equal(classifyPaths(['db/tests/example.sql']).browser, true);
  assert.equal(classifyPaths(['lib/example.test.ts']).browser, false);
  for (const script of ['oidc-sso', 'bank-statement']) {
    assert.equal(classifyPaths([`scripts/test-${script}.mjs`]).browser, true);
    assert.equal(classifyPaths([`scripts/test-${script}.mjs`]).bundles, false);
  }
  assert.equal(classifyPaths(['scripts/test-oidc-sso.mjs']).oidc, true);
  assert.equal(classifyPaths(['lib/auth.ts']).oidc, true);
  assert.equal(classifyPaths(['obserp/internal/erpcore/auth.go']).browser, true);
  assert.equal(classifyPaths(['lib/finance/example.ts']).oidc, false);
});

test('aggregate accepts only planned skips and propagates failures or cancellations', () => {
  const plan = classifyPaths(['docs/example.md']);
  const results = { plan: 'success', fast: 'skipped', bundles: 'skipped', browser: 'skipped', desktop: 'skipped', artwork: 'skipped' };
  assert.doesNotThrow(() => assertResults(plan, results));
  assert.throws(() => assertResults({ ...plan, checks: undefined }, results));
  const ui = classifyPaths(['ui/src/main.tsx']);
  assert.doesNotThrow(() => assertResults(ui, { ...results, fast: 'success' }));
  assert.throws(() => assertResults(plan, { ...results, fast: 'failure' }));
  assert.throws(() => assertResults(plan, { ...results, fast: 'cancelled' }));
  for (const status of ['failure', 'cancelled', 'skipped']) {
    assert.throws(() => assertResults(plan, { ...results, plan: status }));
    assert.throws(() => assertResults(ui, { ...results, fast: status }));
    const all = classifyPaths(['packaging/fonts/example.ttf']);
    const green = Object.fromEntries(Object.keys(results).map(lane => [lane, 'success']));
    assert.doesNotThrow(() => assertResults(all, green));
    for (const lane of Object.keys(green)) assert.throws(() => assertResults(all, { ...green, [lane]: status }));
  }
  assert.throws(() => assertResults(classifyPaths(['lib/example.ts']), results));
  assert.throws(() => assertResults(plan, { ...results, bundles: 'failure' }));
});

test('PR CI has no Linux or Windows installer lane, and the reusable jobs skip theirs outside a release', () => {
  const ci = workflow('pr-ci');
  for (const lane of ['privacy', 'debian', 'installed']) assert.doesNotMatch(ci, new RegExp(`\\n  ${lane}:\\n`), lane);
  assert.doesNotMatch(ci, /run-windows|run-linux|OBSERP_HOSTED_RUNNERS|windows-latest|ubuntu-24\.04"\]'\) \|\| '\["ubuntu|container:/);
  for (const key of ['privacy', 'debian', 'installed']) assert.equal(key in classifyPaths(['lib/privacy/encryption.ts', 'packaging/postgres/build.sh', 'packaging/windows/obserp.nsi']), false, key);
  const installers = workflow('obserp-installers');
  assert.equal((installers.match(/node .github\/scripts\/hosted-runners.mjs/g) ?? []).length, 1);
  assert.match(installers, /RELEASE_RUN: \$\{\{ inputs.require-trusted-signing \}\}/);
  assert.doesNotMatch(installers, /OBSERP_HOSTED_RUNNERS/);
  assert.match(installers, /\n  windows-bundle:\n(?:    .*\n)*?    if: .*needs.erp.outputs.run-windows == 'true' \}\}\n/);
  assert.match(installers, /\n  linux-bundle:\n(?:    .*\n)*?    if: .*needs.erp.outputs.run-linux == 'true' \}\}\n/);
  assert.doesNotMatch(installers, /\n  auth-windows:\n/);
  assert.match(installers, /name: erp-standalone\n.*\n.*\n.*\n          github-copy: \$\{\{ inputs\.release-tag == '' && \(steps\.hosted\.outputs\.run-windows == 'true' \|\| \(inputs\.include-linux && steps\.hosted\.outputs\.run-linux == 'true'\)\) \}\}/);
  assert.match(workflow('obserp-release'), /require-trusted-signing: \$\{\{ github.event_name == 'release' \|\| needs.gate.outputs.release-tag != '' \}\}/);
  const desktop = workflow('obserp');
  for (const job of ['linux', 'linux-arm64', 'windows']) assert.doesNotMatch(desktop, new RegExp(`\\n  ${job}:\\n`), job);
  for (const name of ['obserp-installers', 'obserp-pr-bundles', 'obserp-release', 'obserp', 'erp-e2e']) {
    assert.doesNotMatch(workflow(name), /actions\/(upload|download)-artifact@/, name);
  }
  for (const name of ['linux-ci', 'mobile-ios', 'mobile-check', 'windows-installed-qa', 'erp-ui-sweep']) assert.equal(existsSync(new URL(`../workflows/${name}.yml`, import.meta.url)), false, name);
  assert.equal(classifyPaths(['.github/actions/store-artifact/action.yml']).bundles, true);
  assert.equal(classifyPaths(['.github/scripts/local-artifacts.mjs']).bundles, true);
  assert.equal(classifyPaths(['.github/scripts/release-stage.mjs']).bundles, true);
  assert.equal(classifyPaths(['.github/workflows/obserp-pr-bundles.yml']).bundles, true);
  assert.equal(classifyPaths(['.github/scripts/hosted-runners.mjs']).bundles, true);
});

const workflow = (name) => readFileSync(new URL(`../workflows/${name}.yml`, import.meta.url), 'utf8');

test('Windows and Linux installers build the slim bundle: no auth-windows, PostgREST or Node step', () => {
  const installers = workflow('obserp-installers');
  assert.doesNotMatch(installers, /\n  auth-windows:\n|needs\.auth-windows|packaging\/(auth|postgrest|node)\/|assemble-(cached-)?bundle\.(mjs|sh|ps1)/);
  for (const job of ['windows-bundle', 'windows', 'linux-bundle', 'linux']) {
    const block = new RegExp(`\\n  ${job}:\\n((?:(?:    .*)?\\n)*)`).exec(installers)?.[1];
    assert(block, job);
    assert.doesNotMatch(block, /postgrest-build|postgrest[\\/]postgrest|auth[\\/]auth|bundle[\\/]node\b|\$candidate\/node|erp[\\/]server\.js|hoist-pnpm|node-22/, job);
  }
  assert.match(installers, /\n  windows-bundle:\n(?:(?:    .*)?\n)*?.*packaging[\\/]windows[\\/]assemble-slim-bundle\.ps1/);
  assert.match(installers, /\n  linux-bundle:\n(?:(?:    .*)?\n)*?.*packaging\/linux\/assemble-slim-bundle\.sh/);
});

test('Windows trusted-signing gate verifies every shipped first-party binary, including bundle\\obserpd.exe', () => {
  const windows = /\n  windows:\n((?:(?:    .*)?\n)*)/.exec(workflow('obserp-installers'))?.[1];
  assert(windows, 'windows job');
  const owned = /if \(\$env:REQUIRE_TRUSTED_SIGNING -eq '1'\) \{\n\s+\$owned = @\(([^)]*)\)[^\n]*\n\s+& "[^"]*verify-signature\.ps1" -FilePath \$owned/.exec(windows)?.[1];
  assert(owned, 'trusted publisher verification of installed binaries missing');
  const files = owned.split(',').map((name) => name.trim().replace(/^'|'$/g, ''));
  for (const name of ['obserp.exe', 'obserp-cli.exe', 'boombignose-cli.exe', 'uninstall.exe', 'bundle\\obserpd.exe']) {
    assert(files.includes(name), `trusted gate skips ${name}`);
  }
});

test('slim Windows bundle assembles under MINGW64 so the PostgreSQL notice audit finds objdump', () => {
  const installers = workflow('obserp-installers');
  const start = installers.indexOf('- name: Assemble slim Windows obserpd bundle');
  assert(start > 0);
  const step = installers.slice(start, installers.indexOf('\n      - name:', start + 1));
  assert.match(step, /shell: msys2 \{0\}/);
  assert.match(step, /pwsh -NoProfile -File packaging\/windows\/assemble-slim-bundle\.ps1 \|\| exit 1/);
  assert.match(readFileSync(new URL('../../packaging/windows/assemble-slim-bundle.ps1', import.meta.url), 'utf8'),
    /foreach \(\$name in @\("CLIENT_PROVENANCE", "POSTGRESQL_CLIENT_LICENSE\.txt", "ZLIB_LICENSE\.txt"\)\)/);
});

test('Windows PostgreSQL build allowlists SHORT_ROOT before any recursive delete', () => {
  const installers = workflow('obserp-installers');
  const start = installers.indexOf('- name: Build source-owned Windows PostgreSQL server and clients');
  assert(start > 0);
  const step = installers.slice(start, installers.indexOf('\n      - name:', start + 1));
  const guard = /case "\$SHORT_ROOT" in\n\s+\/c\/b\|\/d\/b\) ;;\n\s+\*\) echo "unexpected short build directory" >&2; exit 1 ;;\n\s+esac/.exec(step);
  assert(guard, 'SHORT_ROOT allowlist missing');
  const firstDelete = step.indexOf('rm -rf "$SHORT_ROOT');
  assert(firstDelete > 0);
  assert(guard.index < firstDelete, 'SHORT_ROOT must be validated before it is deleted under');
});

test('cross-builds run in the fast job, and the native macOS checks in the desktop lane', () => {
  const ci = workflow('pr-ci');
  assert.match(ci, /on:\n  pull_request:\n  merge_group:/);
  assert.match(ci, /BASE_SHA: \$\{\{ github.event.pull_request.base.sha \|\| github.event.merge_group.base_sha \}\}/);
  const fast = ci.slice(ci.indexOf('\n  fast:\n'), ci.indexOf('\n  bundles:\n'));
  assert.match(fast, /runs-on: ubuntu-24\.04\n/);
  assert.match(fast, /- name: Cross-build Windows and Linux binaries\n        working-directory: obserp\n        run: sh \.\.\/\.github\/scripts\/pr-cross-build\.sh "\$RUNNER_TEMP\/pr-cross-build"/);
  // The checks that need the packaged macOS PostgreSQL run in the desktop lane.
  const native = workflow('obserp').split('\n  native-stores:\n')[1];
  assert.match(native, /runs-on: macos-15\n/);
  assert.match(native, /TestPGCompatStoreOnMigratedPostgres\|TestInboxMetaPostgresHTTPProof\|TestOwnerBranchesNative/);
  assert.match(native, /fixture\.sh --pg-tree .* -- --gate/);
  for (const path of ['obserp/go.mod', 'db/migrations/example.sql', 'scripts/seed/example.mjs']) assert.equal(classifyPaths([path]).desktop, true, path);

  assert.equal(classifyPaths(['obserp/README.md', 'obserp/notes.mdx']).checks, false);
  for (const path of ['obserp/README.MD', 'obserp/README.markdown', 'obserp/go.mod', '.github/scripts/pr-cross-build.sh']) {
    assert.equal(classifyPaths([path]).checks, true, path);
  }
});

test('cross-builds use all seven product recipes and stop on any compiler failure', () => {
  const dir = mkdtempSync(join(tmpdir(), 'pr-cross-build-'));
  const script = fileURLToPath(new URL('./pr-cross-build.sh', import.meta.url));
  const out = join(dir, 'build output');
  const windows = join(out, 'windows-amd64');
  const linux = join(out, 'linux-amd64');
  const expected = [
    ['windows', 'build', '-tags', 'desktop production', '-ldflags', '-H windowsgui', '-o', join(windows, 'obserp.exe'), './cmd/obserp'],
    ['windows', 'build', '-trimpath', '-buildvcs=false', '-o', join(windows, 'obserp-cli.exe'), './cmd/obserp-cli'],
    ['windows', 'build', '-trimpath', '-buildvcs=false', '-o', join(windows, 'obserpd.exe'), './cmd/obserpd'],
    ['windows', 'build', '-mod=readonly', '-trimpath', '-buildvcs=false', '-o', join(windows, 'obserp-image.exe'), './cmd/obserp-image'],
    ['linux', 'build', '-trimpath', '-buildvcs=false', '-o', join(linux, 'obserp-cli'), './cmd/obserp-cli'],
    ['linux', 'build', '-trimpath', '-buildvcs=false', '-o', join(linux, 'obserpd'), './cmd/obserpd'],
    ['linux', 'build', '-mod=readonly', '-trimpath', '-buildvcs=false', '-o', join(linux, 'obserp-image'), './cmd/obserp-image'],
  ].map(([goos, ...args]) => [goos, 'amd64', '0', 'v1', 'local', ...args]);
  try {
    writeFileSync(join(dir, 'go'), `#!/bin/sh
{
  printf '%s\\000' "$GOOS" "$GOARCH" "$CGO_ENABLED" "$GOAMD64" "$GOTOOLCHAIN" "$@"
  printf '\\n'
} >> "$LOG"
if [ "$(wc -l < "$LOG")" -eq "$FAIL_AT" ]; then exit 42; fi
`, { mode: 0o755 });
    const log = join(dir, 'go.log');
    for (let failAt = 0; failAt <= expected.length; failAt += 1) {
      const shouldFail = failAt > 0;
      const scenario = shouldFail ? `failure at build ${failAt}` : 'successful run';
      writeFileSync(log, '');
      const run = spawnSync('sh', [script, out], {
        encoding: 'utf8',
        env: {
          ...process.env, PATH: `${dir}:${process.env.PATH}`, LOG: log, FAIL_AT: String(failAt),
          GOOS: 'darwin', GOARCH: 'arm64', CGO_ENABLED: '1', GOAMD64: 'v3', GOTOOLCHAIN: 'auto',
        },
      });
      assert.equal(run.status, shouldFail ? 42 : 0, run.stderr || scenario);
      const calls = readFileSync(log, 'utf8').trimEnd().split('\n').map(line => line.split('\0').slice(0, -1));
      assert.deepEqual(calls, expected.slice(0, shouldFail ? failAt : expected.length), scenario);
    }
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test('one portable caller fans out after planning and requires all selected jobs', () => {
  const ci = workflow('pr-ci');
  const callers = readdirSync(new URL('../workflows/', import.meta.url)).filter(name => {
    const text = workflow(name.slice(0, -4));
    return /^  pull_request:/m.test(text) && /bundles-only: true/.test(text);
  });
  assert.deepEqual(callers, ['pr-ci.yml']);
  assert.match(ci, /on:\n  pull_request:\n  merge_group:/);
  for (const lane of ['bundles', 'browser', 'desktop', 'artwork']) {
    assert.match(ci, new RegExp(`\\n  ${lane}:\\n    needs: plan\\n    if: needs.plan.outputs.${lane} == 'true'`));
  }
  assert.match(ci, /\n  fast:\n    needs: plan\n    if: needs.plan.outputs.checks == 'true'\n/);
  assert.match(ci, /run-tests: false/);
  assert.match(workflow('obserp-installers'), /run-tests:\n(?:.*\n)*?        default: true/);
  assert.match(workflow('obserp-installers'), /  test:\n    if: inputs.run-tests/);
  assert.ok(ci.includes('name: PR CI summary\n    if: ${{ !cancelled() }}'));
  assert.doesNotMatch(ci, /if: always\(\)/);
  assert.match(ci, /needs: \[plan, fast, bundles, browser, desktop, artwork\]/);
  for (const name of ['secret-scan', 'erp-e2e', 'obserp']) {
    assert.doesNotMatch(workflow(name), /\n  pull_request:/);
  }
  for (const name of ['qa-operations', 'nightly-dev-build', 'compliance-links', 'ci-config']) {
    assert.equal(existsSync(new URL(`../workflows/${name}.yml`, import.meta.url)), false, name);
  }
  assert.match(ci, /ruby \.github\/scripts\/action-policy\.rb/);
  // GitHub blocks this event on public repositories by default, so the run ends before any job starts.
  for (const name of readdirSync(new URL('../workflows/', import.meta.url))) {
    assert.doesNotMatch(workflow(name.slice(0, -4)), /\n  pull_request_target:/, name);
  }
});

test('Mac PR caches isolate runs, git trees, recipes and mutable PostgreSQL copies', t => {
  const root = mkdtempSync(join(tmpdir(), 'ci-cache-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const env = { ...process.env, HOME: root, RUNNER_ENVIRONMENT: 'self-hosted', RUNNER_OS: 'macOS',
    GITHUB_EVENT_NAME: 'pull_request', GITHUB_REPOSITORY_ID: '123', GITHUB_ENV: join(root, 'env'), GITHUB_OUTPUT: join(root, 'output'),
    GITHUB_RUN_ID: '42', GITHUB_RUN_ATTEMPT: '1', OBSERP_ARTIFACT_STORE: join(root, 'artifacts') };
  const run = (cmd, ...args) => execFileSync(cmd, args, { cwd: root, env, stdio: 'pipe', encoding: 'utf8' });
  const ci = mode => run(process.execPath, fileURLToPath(new URL('pr-ci.mjs', import.meta.url)), mode);
  const commit = () => {
    run('git', 'add', 'packaging');
    run('git', '-c', 'user.name=Fixture', '-c', 'user.email=test@example.invalid', 'commit', '-qm', 'recipe');
  };
  run('git', 'init', '-q');
  mkdirSync(join(root, 'packaging/postgres'), { recursive: true });
  writeFileSync(join(root, 'packaging/postgres/assemble-server.sh'), `set -eu
echo build >> calls
mkdir -p "$1/bin"
echo init > "$1/bin/initdb"
chmod +x "$1/bin/initdb"
echo provenance > "$1/SERVER_PROVENANCE.json"
`);
  writeFileSync(join(root, 'packaging/postgres/assemble-clients.sh'), `set -eu
echo clients >> calls
mkdir -p "$1" "$2"
echo client > "$1/CLIENT_PROVENANCE"
echo static > "$2/STATIC_PREFIX_MANIFEST.sha256"
`);
  commit();
  env.RUNNER_ENVIRONMENT = 'github-hosted';
  assert.throws(() => ci('mac-cache'), /isolated self-hosted/);
  env.RUNNER_ENVIRONMENT = 'self-hosted';
  env.GITHUB_EVENT_NAME = 'release';
  assert.throws(() => ci('restore'), /isolated self-hosted/);
  env.GITHUB_EVENT_NAME = 'pull_request';
  ci('mac-cache');
  const vars = () => readFileSync(env.GITHUB_ENV, 'utf8');
  for (const key of ['GOCACHE', 'GOMODCACHE', 'PNPM_HOME', 'npm_config_store_dir']) {
    const dir = new RegExp(`^${key}=(.+)$`, 'm').exec(vars())[1];
    assert.ok(dir.startsWith(join(root, 'obserp-ci/')) && existsSync(dir), key);
  }

  ci('postgres');
  ci('clients');
  const check = name => readFileSync(join(root, name), 'utf8').trim();
  writeFileSync(join(root, 'dist/postgres-server/bin/initdb'), 'mutated');
  rmSync(join(root, 'dist'), { recursive: true });
  ci('postgres');
  ci('clients');
  assert.equal(check('calls'), 'build\nclients');
  assert.equal(check('dist/postgres-server/bin/initdb'), 'init');
  assert.equal(check('dist/postgres-static-prefix/STATIC_PREFIX_MANIFEST.sha256'), 'static');

  const ui = join(root, 'obserp/internal/kernel/uidist');
  mkdirSync(ui, { recursive: true });
  writeFileSync(join(ui, 'index.html'), 'built');
  writeFileSync(join(root, 'dist/obserpd'), 'binary', { mode: 0o755 });
  run('tar', '-C', 'obserp/internal/kernel', '-cf', 'dist/erp-standalone.tar', 'uidist');
  ci('publish');
  rmSync(ui, { recursive: true });
  rmSync(join(root, 'dist'), { recursive: true });
  env.GITHUB_RUN_ID = '43';
  ci('restore');
  assert.doesNotMatch(vars(), /OBSERPD_E2E_BIN/);
  env.GITHUB_RUN_ID = '42';
  env.GITHUB_RUN_ATTEMPT = '2';
  ci('restore');
  assert.match(vars(), /OBSERPD_E2E_BIN=.*dist\/obserpd/);
  assert.equal(check('output'), 'ready=true');
  assert.equal(check('dist/obserpd'), 'binary');
  assert.equal(check('obserp/internal/kernel/uidist/index.html'), 'built');

  writeFileSync(join(root, 'packaging/postgres/source-closure.json'), '{}');
  commit();
  rmSync(join(root, 'dist'), { recursive: true });
  ci('restore');
  assert.equal(existsSync(join(root, 'dist/obserpd')), false);
  ci('postgres');
  assert.equal(check('calls'), 'build\nclients\nbuild');
});

function assertFastConcurrentGroups(t, { runnerEnvironment, goCmd, unexpectedGoCmd }) {
  const dir = mkdtempSync(join(tmpdir(), 'fast-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  mkdirSync(join(dir, 'obserp'));
  const step = workflow('pr-ci').split('      - name: Run Go, hospital fixture')[1].split('        run: |\n')[1].split('      - name:')[0];
  for (const command of ['go', 'pnpm', 'node', 'python3', 'sh']) {
    writeFileSync(join(dir, command), `#!/bin/sh
echo "${command} $1" >> "$LOG"
if [ "$FAIL" = "${command} $1" ]; then exit 7; fi
`, { mode: 0o755 });
  }
  const log = join(dir, 'log');
  for (const fail of ['', goCmd, 'pnpm test', 'pnpm lint', 'node --test', 'sh scripts/seed/hospital-demo/fixture.sh']) {
    writeFileSync(log, '');
    // The real hospital fixture can be running concurrently in the parent job's TMPDIR.
    const stale = join(dir, 'hdg-fixture');
    mkdirSync(stale);
    writeFileSync(join(stale, 'stale'), 'previous run');
    const result = spawnSync('bash', ['-eo', 'pipefail', '-c', step], { cwd: dir, encoding: 'utf8',
      env: { ...process.env, TMPDIR: dir, PATH: dir + ':' + process.env.PATH, LOG: log, FAIL: fail, RUNNER_OS: 'macOS', RUNNER_ENVIRONMENT: runnerEnvironment } });
    assert.equal(result.status, fail ? 1 : 0, fail + result.stderr);
    assert.equal(existsSync(stale), false, 'stale fixture must be removed');
    const calls = readFileSync(log, 'utf8');
    for (const command of [goCmd, 'pnpm test', 'pnpm lint', 'sh scripts/seed/hospital-demo/fixture.sh']) assert.ok(calls.includes(command), calls);
    assert.equal(calls.includes(unexpectedGoCmd), false, calls);
    if (!fail) assert.match(calls, /python3 -m/);
  }
  assert.match(step, /sh \.github\/scripts\/go-test-fast\.sh/);
  assert.match(step, /node --test --test-concurrency=4 /);
}

test('fast waits for all concurrent groups and fails on any error, including a non-final check', t => {
  assertFastConcurrentGroups(t, {
    runnerEnvironment: 'github-hosted',
    goCmd: 'go test',
    unexpectedGoCmd: 'sh .github/scripts/go-test-fast.sh',
  });
});

test('fast uses go-test-fast.sh on self-hosted runners and aggregates failures across concurrent groups', t => {
  assertFastConcurrentGroups(t, {
    runnerEnvironment: 'self-hosted',
    goCmd: 'sh .github/scripts/go-test-fast.sh',
    unexpectedGoCmd: 'go test',
  });
});

test('plan checks the pgTAP list before building, and is the only desktop path filter', () => {
  const ci = workflow('pr-ci');
  const plan = ci.slice(ci.indexOf('\n  plan:\n'), ci.indexOf('\n  fast:\n'));
  const coverage = plan.indexOf('Require every pgTAP file');
  assert.ok(coverage > 0 && coverage < plan.indexOf('build-standalone.sh'));
  assert.match(plan, /Require every pgTAP file[^\n]*\n        if: steps\.plan\.outputs\.checks == 'true'/);
  assert.match(plan, /db\/tests\/known-stale\.txt/);
  const desktop = workflow('obserp');
  assert.doesNotMatch(desktop, /bundle-changes|git diff|fetch-depth: 0/);
  assert.match(desktop, /needs: test\n    if: .*needs\.test\.result == 'success'.*needs\.test\.result == 'skipped'/);
});

test('Mac jobs share the planned build and parallelize RLS/pgTAP database workers', () => {
  assert.match(workflow('pr-ci'), /build-standalone\.sh[\s\S]*go build -trimpath -buildvcs=false -o \.\.\/dist\/obserpd[\s\S]*pr-ci\.mjs publish/);
  for (const name of ['pr-ci', 'erp-e2e', 'obserp-installers', 'obserp-pr-bundles']) {
    const source = workflow(name);
    assert.match(source, /pr-ci\.mjs restore/);
    for (const step of source.split('\n      - ').filter(text => /run: node \.github\/scripts\/pr-ci\.mjs (mac-cache|restore)/.test(text))) {
      assert.match(step, /if: runner.environment == 'self-hosted' && github.event_name == 'pull_request'/);
    }
  }
  const core = workflow('erp-e2e');
  assert.match(core, /CREATE DATABASE ci_rls TEMPLATE postgres/);
  for (const db of ['ci_rls_matrix', 'ci_pgtap_1', 'ci_pgtap_2', 'ci_pgtap_3']) {
    assert.ok(core.includes(db), `missing parallel DB clone ${db}`);
  }
  assert.match(core, /wait "\$rls" \|\| status=1[\s\S]*wait "\$rls_matrix" \|\| status=1[\s\S]*wait "\$pgtap1" \|\| status=1[\s\S]*wait "\$pgtap2" \|\| status=1[\s\S]*wait "\$pgtap3" \|\| status=1[\s\S]*wait "\$business" \|\| status=1[\s\S]*exit "\$status"/);
});

test('PR workflows cancel superseded runs without cancelling callers from reusable jobs', () => {
  for (const name of readdirSync(new URL('../workflows/', import.meta.url))) {
    const text = workflow(name.slice(0, -4));
    if (!/^  pull_request(?:_target)?:/m.test(text)) continue;
    assert.match(text, /concurrency:\n  group:.*(?:github\.ref|github\.event\.pull_request\.number)/, name);
    // #711: a cancelled `areas` check reads as a failure, so that one API call is allowed to finish.
    if (name === 'pr-checks-summary.yml') continue;
    assert.match(text, /cancel-in-progress: (?:true|\$\{\{ github.event_name == 'pull_request' \}\})/, name);
  }
  for (const name of ['erp-e2e', 'obserp']) {
    assert.ok(workflow(name).includes(`\${{ github.workflow }}-${name}-`));
  }
});

test('consolidation retains browser, QA, security, and platform checks', () => {
  const ci = workflow('pr-ci');
  for (const command of ['pnpm lint', 'pnpm typecheck', 'pnpm --dir ui build', 'pnpm test', 'pnpm test:qa', 'pnpm test:backup-interop', 'go test ./...', 'gitleaks" detect --source .', 'compliance-links.mjs']) assert.ok(ci.includes(command), command);
  assert.match(ci, /\n  desktop:\n(?:.*\n)*?    with:\n      run-tests: false\n/);
  assert.match(workflow('obserp'), /\n  test:\n    if: inputs\.run-tests\n/);
  assert.match(workflow('erp-e2e'), /pnpm test:smoke/);
  assert.match(workflow('erp-e2e'), /run-oidc:\n\s+type: boolean\n\s+default: true/);
  assert.match(workflow('erp-e2e'), /if:.*github.event_name == 'push'.*github.event_name == 'workflow_dispatch'.*inputs.run-oidc/);
  assert.ok(ci.includes("run-oidc: ${{ needs.plan.outputs.oidc == 'true' }}"));
  assert.match(ci, /render-background.swift/);
  assert.match(ci, /unittest discover -s packaging\/brand/);
  assert.ok(workflow('obserp').includes('\n  macos:'));
});

test('ERP core flows run every recovered pgTAP file', () => {
  const { jobs } = JSON.parse(execFileSync('ruby', ['-ryaml', '-rjson', '-e',
    'puts JSON.generate(YAML.safe_load(STDIN.read))'], { input: workflow('erp-e2e'), encoding: 'utf8' }));
  const core = jobs['core-flows'];
  assert.ok(core, 'missing core-flows job');
  assert.ok(!Object.hasOwn(core, 'if'), 'core-flows must run whenever the workflow is called');

  const groups = [
    ['Test database authorization and business regressions', '', `
      activity_completion ai_bots_harness ai_personal_inbox ai_team client_balances close_activity_export close_chain company_games_ranking
      credit_quantity_rounding crm document_content_identity draft_close_acceptance draft_journal
      finance_issue_evidence finance_lock_reopen g20_wave2_datafactory_benchmark_roi_csat
      g21_custom_roles_bot_only g22_w1a_governance_parity governance_it_accounts_bot_acl
      inventory_extras_approval inventory_extras_documents
      inventory_extras_noop inventory_extras_paging inventory_extras_replenishment inventory_extras_rfq
      inventory_extras_tolerance inventory_extras_transfers labour_privacy library_graph_links line_grid mixed_deposits
      payment_allocation payment_reversal payment_review_policy payment_rollback procure_stock
      procure_stock_fixes procurement_products products public_document_refs purchasing_fixes
      quote_metadata_cancellation quotes_subscriptions research_export role_grants_vs_policies
      service_expiry service_rollback staff_approvers stock_branch_visibility support_pack_review tenant_catalog
      tenant_fkey_swap ticket_board time_metrics time_metrics_fixes vat_status vat_wht_fixes
      vendor_credit_allocations workflow_cancel workflow_handover workflow_lists workflow_mobile_push
      workflow_recheck workflow_today workspace_roles
    `],
    ['Test database concurrency with dblink', 'PGTAP_USER="$PG_SUPERUSER" ', `
      inventory_extras_concurrency inventory_extras_scheduled_concurrency quote_conversion_concurrency vendor_credit_concurrency workspace_bootstrap_concurrency
    `],
  ];
  for (const [name, login, files] of groups) {
    const steps = core.steps.filter(step => step.name === name);
    assert.equal(steps.length, 1, `expected one step named ${name}`);
    const [step] = steps;
    assert.ok(!Object.hasOwn(step, 'if'), `${name} must have no step-level condition`);

    // Read only the direct command and its literal file arguments. Never run workflow text.
    const command = (step.run ?? '').replaceAll('\\\n', '').trim();
    const prefix = `${login}sh .github/scripts/pgtap.sh `;
    assert.ok(command.startsWith(prefix), `${name} must invoke pgTAP directly`);
    const args = command.slice(prefix.length).trim().split(/[ \t]+/).sort();
    const expected = files.trim().split(/\s+/).map(file => `"$PWD/db/tests/${file}.sql"`).sort();
    assert.deepEqual(args, expected, `${name} must pass the expected SQL files`);
  }
});


test('Playwright workflows and dependencies are absent from CI and package manifests', () => {
  const ci = workflow('pr-ci');
  assert.equal('sweep' in classifyPaths(['ui/src/router.tsx']), false);
  assert.equal('sweep3d' in classifyPaths(['ui/src/components/three/OfficeScene.tsx']), false);
  assert.equal(classifyPaths(['ui/src/router.tsx']).checks, true);
  assert.equal(classifyPaths(['ui/src/router.tsx']).bundles, false);
  assert.doesNotMatch(ci, /sweep/);
  for (const name of readdirSync(new URL('../workflows/', import.meta.url))) {
    assert.doesNotMatch(workflow(name.slice(0, -4)), /play\x77right/i, name);
  }
  assert.doesNotMatch(readFileSync(new URL('../../package.json', import.meta.url), 'utf8'), /play\x77right/i);
});

test('SSO wrappers, authorization dependencies and build harness select the OIDC browser lane', () => {
  for (const path of [
    'app/login/sso/page.tsx', 'app/auth/sso/confirm/route.ts', 'app/(app)/settings/sso/page.tsx',
    'ee/edition.tsx', 'lib/edition/config.ts', 'lib/permissions.ts', 'lib/rbac/roles.ts',
    'lib/http/rate-limit.ts', '.github/scripts/pr-ci.mjs', '.github/scripts/pgtap.sh',
    '.github/scripts/pg-shape.sql', '.github/scripts/fetch-pinned.mjs', 'scripts/qa/isolation.mjs',
    'patches/example.patch', 'packaging/build-erp.mjs', 'packaging/erp-dependencies.mjs',
    'obserp/internal/erpcore/auth.go', 'lib/auth/mfa-context.test.ts',
    'obserp/internal/bundle/slim_auth.sql',
    'obserp/internal/nativeauth/oidc.go', 'obserp/internal/nativeauth/service.go',
    'obserp/internal/nativeauth/google_desktop_oidc.go',
    'obserp/cmd/obserpd/auth_handlers.go', 'obserp/cmd/obserpd/pg_auth_store.go',
    'obserp/cmd/obserpd/owner_enrollment.go', 'obserp/cmd/obserpd/second_step.go',
    'obserp/internal/kernel/cookie_vault.go', 'obserp/internal/kernel/session_expiry_writer.go',
  ]) {
    const plan = classifyPaths([path]);
    assert.equal(plan.oidc, true, path);
    assert.equal(plan.browser, true, path);
  }
  for (const path of [
    'app/(app)/finance/page.tsx',
    'obserp/cmd/obserpd/brand_handlers.go',
    'obserp/internal/modules/finance/handler.go',
    'obserp/internal/bundle/hardware.go',
  ]) {
    assert.equal(classifyPaths([path]).oidc, false, path);
  }
});


test('PR secret scan covers its complete HEAD history', () => {
  assert.match(workflow('pr-ci'), /detect --source \. --log-opts=HEAD --config \.gitleaks\.toml --redact/);
});

test('no workflow, script or test calls the Supabase stack or imports Supabase client packages', () => {
  // The needles are split so this file does not match itself.
  const needles = ['supabase' + '-stack', 'supabase' + '-shape', '@supabase/' + 'supabase-js', '@supabase/' + 'ssr', 'supabase' + '_db_'];
  const files = execFileSync('git', ['ls-files', '.github/workflows', '.github/scripts', '.github/actions', 'scripts', 'db', 'package.json', 'pnpm-lock.yaml'], { encoding: 'utf8' }).split('\n').filter(Boolean);
  const hits = files.filter((file) => existsSync(file)).flatMap((file) => {
    const text = readFileSync(file, 'utf8');
    return needles.filter((needle) => text.includes(needle)).map((needle) => `${file}: ${needle}`);
  });
  assert.deepEqual(hits, []);
});

test('no tracked file anywhere in the repository references the removed container prefix', () => {
  const needle = Buffer.from('supabase' + '_db_');
  const files = execFileSync('git', ['ls-files'], { encoding: 'utf8' }).split('\n').filter(Boolean);
  const hits = files.filter((file) => existsSync(file) && readFileSync(file).includes(needle));
  assert.deepEqual(hits, []);
});
