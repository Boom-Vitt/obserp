import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { collectSlimNotices } from '../../packaging/collect-notices.mjs';

const repoRoot = fileURLToPath(new URL('../..', import.meta.url));

function slimBundle(platform = 'linux-amd64') {
  const bundle = mkdtempSync(join(tmpdir(), 'slim-notices-'));
  mkdirSync(join(bundle, 'postgres', 'bin'), { recursive: true });
  writeFileSync(join(bundle, 'postgres', 'POSTGRESQL_LICENSE.txt'), 'PostgreSQL License\n');
  writeFileSync(join(bundle, 'PROVENANCE'), `layout=slim\nplatform=${platform}\n`);
  return bundle;
}

// Stand-ins for packaging/postgres/collect-notices.mjs: real collection needs the pinned source archives.
function postgresStub({ platform = 'linux-x64', auditError } = {}) {
  const calls = { collect: [], audit: [] };
  return {
    calls,
    async collectPostgresNotices(input, destination) {
      calls.collect.push({ input, destination });
      mkdirSync(destination, { recursive: true });
      const index = { format: 1, platform, files: [{ path: 'payload.json' }], components: [{}], unresolved: [], sourceRequirements: [] };
      writeFileSync(join(destination, 'payload.json'), '[]\n');
      writeFileSync(join(destination, 'index.json'), `${JSON.stringify(index)}\n`);
      return index;
    },
    auditPostgresNotices(destination, runtimeRoot) {
      calls.audit.push({ destination, runtimeRoot });
      if (auditError) throw new Error(auditError);
      return JSON.parse(readFileSync(join(destination, 'index.json'), 'utf8'));
    },
  };
}

test('slim notices collect and audit postgres/third-party-notices/index.json against the shipped PostgreSQL', async () => {
  const bundle = slimBundle();
  try {
    const postgres = postgresStub();
    const manifest = await collectSlimNotices(bundle, undefined, postgres);
    const runtime = realpathSync(join(bundle, 'postgres'));
    const index = join(runtime, 'third-party-notices', 'index.json');
    assert(existsSync(index), 'postgres/third-party-notices/index.json not emitted');
    assert.equal(postgres.calls.collect.length, 1);
    assert.equal(postgres.calls.collect[0].input, runtime);
    assert(postgres.calls.audit.length >= 1, 'PostgreSQL payload hash audit skipped');
    assert(postgres.calls.audit.every((call) => call.runtimeRoot === runtime), 'audit must bind the actual shipped PostgreSQL runtime');
    assert.equal(manifest.postgresNotices.index, 'postgres/third-party-notices/index.json');
    assert.equal(manifest.postgresNotices.sha256, createHash('sha256').update(readFileSync(index)).digest('hex'));
    const written = JSON.parse(readFileSync(join(bundle, 'third-party-notices', 'index.json'), 'utf8'));
    assert.deepEqual(written.postgresNotices, manifest.postgresNotices);
  } finally {
    rmSync(bundle, { recursive: true, force: true });
  }
});

test('slim notices fail when a cached PostgreSQL client differs from its collected hash', async () => {
  const bundle = slimBundle();
  try {
    const postgres = postgresStub({ auditError: 'actual PostgreSQL native member differs from collection: bin/psql' });
    await assert.rejects(collectSlimNotices(bundle, undefined, postgres), /differs from collection: bin\/psql/);
    assert(!existsSync(join(bundle, 'postgres', 'third-party-notices', 'index.json')), 'unaudited PostgreSQL notices were left in the bundle');
    assert(!existsSync(join(bundle, 'third-party-notices', 'index.json')), 'slim index written despite a failed PostgreSQL audit');
  } finally {
    rmSync(bundle, { recursive: true, force: true });
  }
});

test('slim notices refuse PostgreSQL notices collected for another platform', async () => {
  const bundle = slimBundle('windows-amd64');
  try {
    await assert.rejects(collectSlimNotices(bundle, undefined, postgresStub({ platform: 'linux-x64' })), /another platform/);
  } finally {
    rmSync(bundle, { recursive: true, force: true });
  }
});

test('slim bundle recipes strip Go debug symbols and print size diagnostics on budget failure', () => {
  for (const rel of [
    'packaging/linux/assemble-slim-bundle.sh',
    'packaging/macos/assemble-slim-bundle.sh',
    'packaging/windows/assemble-slim-bundle.ps1',
  ]) {
    const script = readFileSync(join(repoRoot, rel), 'utf8');
    assert.match(script, /go build[^\n]*-ldflags[= ]"-s -w"/, `${rel} must strip Go symbols with -ldflags "-s -w"`);
  }
  for (const rel of ['packaging/linux/assemble-slim-bundle.sh', 'packaging/macos/assemble-slim-bundle.sh']) {
    const script = readFileSync(join(repoRoot, rel), 'utf8');
    assert.doesNotMatch(script, /^\s*test\s+"\$bundle_kb"\s+-le\s+373760\s*$/m, `${rel} must not fail silently on budget overflow`);
    assert.match(script, /du -sk "\$dist"\/\*/, `${rel} must print per-directory size diagnostics when over budget`);
  }
});

test('collectSlimNotices succeeds on a Linux-shaped slim fixture with Ollama RUNTIME_NOTICES.json and never fails silently', async () => {
  const bundle = slimBundle('linux-amd64');
  try {
    mkdirSync(join(bundle, 'ollama', 'bin'), { recursive: true });
    writeFileSync(join(bundle, 'obserpd'), 'elf-binary');
    writeFileSync(join(bundle, 'ollama', 'bin', 'ollama'), 'ollama-binary');
    const ollamaLicense = 'MIT License\n';
    writeFileSync(join(bundle, 'ollama', 'OLLAMA_LICENSE.txt'), ollamaLicense);
    const runtimeNotices = {
      format: 1,
      files: [{ path: 'OLLAMA_LICENSE.txt', bytes: Buffer.byteLength(ollamaLicense), sha256: createHash('sha256').update(ollamaLicense).digest('hex') }],
      required: ['OLLAMA_LICENSE.txt'],
    };
    writeFileSync(join(bundle, 'ollama', 'RUNTIME_NOTICES.json'), `${JSON.stringify(runtimeNotices, null, 2)}\n`);

    const manifest = await collectSlimNotices(bundle, repoRoot, postgresStub({ platform: 'linux-x64' }));
    assert.equal(manifest.layout, 'slim');
    assert.deepEqual(manifest.omittedRuntimes, ['node', 'erp', 'postgrest', 'auth']);
    assert.equal(manifest.ollamaNoticeFiles, 1);
    assert.equal(manifest.postgresNotices.platform, 'linux-x64');

    // Verify CLI invocation emits explicit stderr diagnostics instead of exiting 1 silently when provenance is absent.
    const cli = spawnSync(process.execPath, [join(repoRoot, 'packaging', 'collect-notices.mjs'), 'slim', bundle], { encoding: 'utf8' });
    assert.notEqual(cli.status, 0);
    assert.match(cli.stderr, /SERVER_PROVENANCE\.json/);
  } finally {
    rmSync(bundle, { recursive: true, force: true });
  }
});

test('Linux PostgreSQL packaging strips ELF payloads, shares libpq.so, and trims build-only files before provenance', () => {
  const server = readFileSync(join(repoRoot, 'packaging/postgres/assemble-server.sh'), 'utf8');
  assert.doesNotMatch(server, /libpq=\$work\/postgresql-16\.15\/src\/interfaces\/libpq\/libpq\.a/,
    'linux-x64 server build must link bin/* dynamically against libpq.so instead of duplicating static OpenSSL into every utility');
  assert.match(server, /rm -rf "\$destination\/lib\/pgxs\/src\/test"/, 'linux-x64 server build must drop nested PGXS test binaries');
  assert.match(server, /rm -f "\$destination"\/lib\/\*\.a/, 'linux-x64 server build must drop non-runtime static archives before provenance');
  const stripAt = server.indexOf('strip --strip-unneeded');
  const recordAt = server.indexOf('recordPostgresServerBuild');
  assert(stripAt > 0 && stripAt < recordAt, 'linux-x64 ELF stripping must happen before recordPostgresServerBuild');

  const clients = readFileSync(join(repoRoot, 'packaging/postgres/assemble-clients.sh'), 'utf8');
  const clientStripAt = clients.indexOf('strip --strip-unneeded');
  const clientProvAt = clients.indexOf('CLIENT_PROVENANCE');
  assert(clientStripAt > 0 && clientStripAt < clientProvAt, 'linux-x64 clients must be stripped before CLIENT_PROVENANCE digests');

  const slim = readFileSync(join(repoRoot, 'packaging/linux/assemble-slim-bundle.sh'), 'utf8');
  assert.match(slim, /rm -rf "\$dist\/postgres\/include"/, 'linux slim bundle must drop non-runtime C headers');
  assert.doesNotMatch(slim, /cp -a "\$pg_clients\/\." "\$dist\/postgres\/"/, 'linux slim bundle must copy only the 3 client binaries and client provenance/licenses');

  const installers = readFileSync(join(repoRoot, '.github/workflows/obserp-installers.yml'), 'utf8');
  assert.match(installers, /OBSERP_NATIVE_TEST_BUNDLE: \$\{\{ github\.workspace \}\}\\dist\\bundle\n\s+OBSERP_PG_BIN: \$\{\{ github\.workspace \}\}\\dist\\bundle\\postgres\\bin/,
    'Windows verify step must pass native backslash paths to cutover tests');
});
