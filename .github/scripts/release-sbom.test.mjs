import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { test } from 'node:test';
import { sbomName } from './installer-proof.mjs';
import { bundleSlimProvenance, createSlimSbom, goModules, npmClosure, platforms } from './release-sbom.mjs';

const root = fileURLToPath(new URL('../..', import.meta.url));
const cli = fileURLToPath(new URL('./release-sbom.mjs', import.meta.url));
const source = { sha: 'a'.repeat(40), tree: 'b'.repeat(40) };
const sbom = (installer, extra = {}) => createSlimSbom({ installer, installerSha256: 'c'.repeat(64), source,
  timestamp: '2026-11-18T00:00:00Z', ...extra });
const component = (bom, ref) => bom.components.find(item => item['bom-ref'] === ref);
const fullName = item => item.group && !item.purl.startsWith('pkg:golang') ? `${item.group}/${item.name}` : item.name;

const lockfile = `lockfileVersion: '9.0'

settings:
  autoInstallPeers: true

importers:

  .:
    dependencies:
      app-lib:
        specifier: ^1.0.0
        version: 1.0.0(peer-lib@2.0.0)
      aliased:
        specifier: npm:real-lib@^3.0.0
        version: real-lib@3.0.0
    devDependencies:
      peer-lib:
        specifier: ^2.0.0
        version: 2.0.0
      test-runner:
        specifier: ^9.0.0
        version: 9.0.0

packages:

  '@scope/inner@1.1.0':
    resolution: {integrity: sha512-AAAA}

  app-lib@1.0.0:
    resolution: {integrity: sha512-BBBB}
    peerDependencies:
      peer-lib: ^2.0.0

  native-x64@1.0.0:
    resolution: {integrity: sha512-CCCC}
    cpu: [x64]

  peer-lib@2.0.0:
    resolution: {integrity: sha512-DDDD}

  real-lib@3.0.0:
    resolution: {integrity: sha1-EEEE}

  test-runner@9.0.0:
    resolution: {integrity: sha512-FFFF}

snapshots:

  '@scope/inner@1.1.0': {}

  app-lib@1.0.0(peer-lib@2.0.0):
    dependencies:
      '@scope/inner': 1.1.0
      peer-lib: 2.0.0
    optionalDependencies:
      native-x64: 1.0.0

  native-x64@1.0.0:
    optional: true

  peer-lib@2.0.0: {}

  real-lib@3.0.0: {}

  test-runner@9.0.0:
    dependencies:
      '@scope/inner': 1.1.0
`;

test('npm closure keeps production and optional packages, skipping devDependencies and peer edges', () => {
  const { roots, packages } = npmClosure(lockfile);
  assert.deepEqual(roots.sort(), ['app-lib@1.0.0', 'real-lib@3.0.0']);
  const byName = Object.fromEntries(packages.map(item => [item.name, item]));
  assert.deepEqual(Object.keys(byName).sort(), ['@scope/inner', 'app-lib', 'native-x64', 'real-lib']);
  assert.deepEqual([...byName['app-lib'].deps].sort(), ['@scope/inner@1.1.0', 'native-x64@1.0.0']);
  assert.equal(byName['native-x64'].optional, true);
  assert.equal(byName['app-lib'].optional, false);
  assert.deepEqual(byName['real-lib'].integrity, { alg: 'sha1', digest: 'EEEE' });
  assert.throws(() => npmClosure(lockfile.replace("  native-x64@1.0.0:\n    optional: true\n", '')), /snapshot is missing: native-x64@1.0.0/);
  assert.throws(() => npmClosure(lockfile.replace("lockfileVersion: '9.0'", "lockfileVersion: '6.0'")), /Unsupported pnpm lockfile/);
});

test('go.mod requirements are read and replace directives fail closed', () => {
  const text = 'module example.com/app\n\ngo 1.27.4\n\nrequire example.com/one v1.0.0\n\nrequire (\n\texample.com/two v0.2.0\n\texample.com/three v3.0.0 // indirect\n)\n';
  assert.deepEqual(goModules(text), { go: '1.27.4', modules: [
    { path: 'example.com/one', version: 'v1.0.0', direct: true },
    { path: 'example.com/two', version: 'v0.2.0', direct: true },
    { path: 'example.com/three', version: 'v3.0.0', direct: false },
  ] });
  assert.throws(() => goModules(`${text}replace example.com/one => ../one\n`), /replace directives/);
});

test('each installer SBOM records its slim platform runtimes as pinned in packaging and BUNDLE.md', () => {
  const bundle = readFileSync(join(root, 'docs/obserp/BUNDLE.md'), 'utf8');
  for (const installer of Object.keys(platforms)) {
    const bom = sbom(installer);
    const record = bundleSlimProvenance(root, platforms[installer]);
    for (const ref of ['runtime:node', 'runtime:supabase-auth', 'runtime:postgrest']) assert.equal(component(bom, ref), undefined, `${installer} ships ${ref}`);
    assert.ok(bundle.includes(`PostgreSQL ${component(bom, 'runtime:postgresql').version}`), 'BUNDLE.md lacks the PostgreSQL pin');
    for (const ref of ['runtime:openssl', 'runtime:zlib']) assert.ok(component(bom, ref)?.externalReferences[0].hashes[0].content);
    const ollama = component(bom, 'runtime:ollama');
    if (platforms[installer] === 'darwin-arm64') { assert.equal(ollama, undefined); continue; }
    assert.equal(ollama.externalReferences[0].hashes[0].content, record.ollama_sha256);
    assert.ok(bundle.includes(`Ollama v${ollama.version}`), `BUNDLE.md lacks Ollama v${ollama.version}`);
  }
});

test('the SBOM describes one installer deterministically with npm, Go and runtime components', () => {
  const bom = sbom('obserp-linux-amd64.AppImage');
  assert.deepEqual(sbom('obserp-linux-amd64.AppImage'), bom);
  assert.equal(bom.bomFormat, 'CycloneDX');
  assert.equal(bom.specVersion, '1.6');
  assert.match(bom.serialNumber, /^urn:uuid:[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
  assert.notEqual(sbom('obserp-linux-amd64.tar.gz').serialNumber, bom.serialNumber);
  assert.deepEqual(bom.metadata.component.hashes, [{ alg: 'SHA-256', content: 'c'.repeat(64) }]);
  assert.ok(bom.metadata.component.properties.some(p => p.name === 'obserp:source-tree' && p.value === source.tree));
  const names = new Set(bom.components.map(fullName));
  const pkg = JSON.parse(readFileSync(join(root, 'ui/package.json'), 'utf8'));
  for (const name of Object.keys(pkg.dependencies)) assert.ok(names.has(name), `missing production dependency ${name}`);
  for (const name of ['vitest', 'vite', 'typescript']) assert.ok(!names.has(name), `devDependency ${name} is not shipped`);
  assert.ok(names.has('github.com/wailsapp/wails/v2') && names.has('stdlib'));
  assert.ok(bom.components.every(item => item.purl && item['bom-ref']));
  assert.equal(bom.dependencies[0].ref, 'obserp-installer');
  assert.ok(bom.dependencies[0].dependsOn.includes('runtime:postgresql'));
  assert.throws(() => sbom('obserp-linux-arm64.tar.gz'), /Unknown installer/);
  assert.throws(() => sbom('obserp-linux-amd64.AppImage', { installerSha256: 'not-a-hash' }), /Invalid installer hash/);
});

test('packaging pins that drift between recipes fail instead of producing a wrong SBOM', t => {
  const copy = mkdtempSync(join(tmpdir(), 'release-sbom-root-'));
  t.after(() => rmSync(copy, { recursive: true, force: true }));
  for (const path of ['obserp/internal/update/version.go', 'ui/pnpm-lock.yaml', 'obserp/go.mod', 'packaging/postgres/assemble-server.sh',
    'packaging/linux/assemble-slim-bundle.sh', 'packaging/macos/assemble-slim-bundle.sh', 'packaging/windows/assemble-slim-bundle.ps1']) {
    mkdirSync(dirname(join(copy, path)), { recursive: true });
    cpSync(join(root, path), join(copy, path));
  }
  const make = () => createSlimSbom({ root: copy, installer: 'obserp-linux-amd64.tar.gz', installerSha256: 'c'.repeat(64), source, timestamp: '2026-11-18T00:00:00Z' });
  make();
  const recipe = join(copy, 'packaging/linux/assemble-slim-bundle.sh');
  const original = readFileSync(recipe, 'utf8');
  writeFileSync(recipe, original.replace(/^postgres=.*$/m, 'postgres=99.0'));
  assert.throws(make, /PostgreSQL version differs/);
  writeFileSync(recipe, original.replace('ollama_sha256=${OLLAMA_SHA}', 'ollama_sha256=${OLLAMA_CHECKSUM}'));
  assert.throws(make, /Unknown packaging variable: OLLAMA_CHECKSUM/);
});

test('CLI writes one SBOM beside each installer and refuses unknown or missing installers', t => {
  const dist = mkdtempSync(join(tmpdir(), 'release-sbom-dist-'));
  t.after(() => rmSync(dist, { recursive: true, force: true }));
  const files = Object.keys(platforms);
  for (const file of files) writeFileSync(join(dist, file), `installer bytes ${file}`);
  const run = (...args) => spawnSync(process.execPath, [cli, ...args], { encoding: 'utf8', env: { ...process.env, SOURCE_DATE_EPOCH: '1800000000' } });
  const made = run(dist, ...files);
  assert.equal(made.status, 0, made.stderr);
  for (const file of files) {
    const bom = JSON.parse(readFileSync(join(dist, sbomName(file)), 'utf8'));
    assert.equal(bom.metadata.timestamp, '2027-01-15T08:00:00Z');
    assert.ok(bom.metadata.component.properties.some(p => p.name === 'obserp:installer' && p.value === file));
  }
  writeFileSync(join(dist, 'other.zip'), 'x');
  assert.notEqual(run(dist, 'other.zip').status, 0);
  assert.ok(!existsSync(join(dist, sbomName('other.zip'))));
  rmSync(join(dist, files[0]));
  assert.notEqual(run(dist, files[0]).status, 0);
});
