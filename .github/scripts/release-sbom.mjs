#!/usr/bin/env node
// CycloneDX 1.6 SBOM for each obserp installer, read only from checked-in pins:
// the ui/ pnpm lockfile's production closure, obserp/go.mod, and the runtimes
// that packaging/*/assemble-slim-bundle.* write into the bundle PROVENANCE file.
// Pure Node; it neither installs nor downloads anything.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { createReadStream, lstatSync, readFileSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { installers, sbomName } from './installer-proof.mjs';

const ROOT = fileURLToPath(new URL('../..', import.meta.url));
const read = (root, path) => readFileSync(join(root, path), 'utf8').replace(/\r\n/g, '\n');
const sha256 = text => createHash('sha256').update(text).digest('hex');

export const platforms = {
  'obserp-windows-x64-setup.exe': 'windows-amd64',
  'obserp-macos-arm64.dmg': 'darwin-arm64',
  'obserp-linux-amd64.tar.gz': 'linux-amd64',
  'obserp-linux-amd64.AppImage': 'linux-amd64',
};
assert.deepEqual(Object.keys(platforms).sort(), Object.values(installers).flatMap(i => i.files).sort());
const slimRecipes = {
  'linux-amd64': 'packaging/linux/assemble-slim-bundle.sh',
  'darwin-arm64': 'packaging/macos/assemble-slim-bundle.sh',
  'windows-amd64': 'packaging/windows/assemble-slim-bundle.ps1',
};

const unquote = key => /^'.*'$|^".*"$/.test(key) ? key.slice(1, -1) : key;
function splitKey(key) {
  const bare = key.split('(')[0];
  const at = bare.lastIndexOf('@');
  assert(at > 0 && at < bare.length - 1, `Invalid pnpm package key: ${key}`);
  return { name: bare.slice(0, at), version: bare.slice(at + 1) };
}
// A dependency value is a version (with peer suffix) or, for an alias, name@version.
const depKey = (name, value) => /^@?[^@(]+@/.test(value) ? value : `${name}@${value}`;

/**
 * Production dependency closure of a pnpm v9 lockfile. devDependencies are not
 * shipped; peer edges are skipped because an ancestor provides the peer, so a
 * shipped peer is reached through that ancestor's own dependencies.
 */
export function npmClosure(text) {
  const lines = text.split(/\r?\n/);
  assert.equal(lines[0], "lockfileVersion: '9.0'", 'Unsupported pnpm lockfile');
  const roots = [];
  const integrity = new Map();
  const snapshots = new Map();
  const peers = new Map();
  let section = '';
  let entry = '';
  let group = '';
  let pending = '';
  for (const line of lines) {
    if (!line.trim()) continue;
    if (!line.startsWith(' ')) {
      section = line.replace(/:.*$/, '');
      continue;
    }
    if (!['importers', 'packages', 'snapshots'].includes(section)) continue;
    const indent = line.length - line.trimStart().length;
    const body = line.trim();
    if (indent === 2) {
      const match = /^('(?:[^']|'')*'|"[^"]*"|[^'"].*?):( \{\})?$/.exec(body);
      assert(match, `Invalid pnpm lockfile line: ${body}`);
      entry = unquote(match[1]);
      group = '';
      if (section === 'snapshots') snapshots.set(entry, { deps: [], optional: false });
      if (section === 'packages') peers.set(entry, new Set());
    } else if (indent === 4) {
      group = body.replace(/:.*$/, '');
      if (section === 'packages' && group === 'resolution') {
        const found = /integrity: (sha(?:1|256|384|512))-([A-Za-z0-9+/=]+)/.exec(body);
        assert(found, `Package without integrity: ${entry}`);
        integrity.set(entry, { alg: found[1], digest: found[2] });
      }
      if (section === 'snapshots' && body === 'optional: true') snapshots.get(entry).optional = true;
    } else if (section === 'importers' && ['dependencies', 'optionalDependencies'].includes(group)) {
      if (indent === 6) pending = unquote(body.replace(/:$/, ''));
      else if (indent === 8 && body.startsWith('version: ') && !body.includes('link:')) {
        roots.push(depKey(pending, body.slice('version: '.length)));
      }
    } else if (section === 'packages' && indent === 6 && group === 'peerDependencies') {
      peers.get(entry).add(unquote(/^('(?:[^']|'')*'|"[^"]*"|[^'":]+):/.exec(body)[1]));
    } else if (section === 'snapshots' && indent === 6 && ['dependencies', 'optionalDependencies'].includes(group)) {
      const match = /^('(?:[^']|'')*'|"[^"]*"|[^'":]+): (.+)$/.exec(body);
      assert(match, `Invalid snapshot dependency: ${body}`);
      const name = unquote(match[1]);
      snapshots.get(entry).deps.push({ name, key: depKey(name, unquote(match[2])) });
    }
  }
  assert(roots.length && snapshots.size && integrity.size, 'Invalid pnpm lockfile');
  const packages = new Map();
  const ref = key => {
    const { name, version } = splitKey(key);
    return `${name}@${version}`;
  };
  const queue = [...roots];
  const seen = new Set();
  while (queue.length) {
    const key = queue.pop();
    if (seen.has(key)) continue;
    seen.add(key);
    const snapshot = snapshots.get(key);
    assert(snapshot, `Lockfile snapshot is missing: ${key}`);
    const id = ref(key);
    const item = packages.get(id) ?? { ...splitKey(key), deps: new Set(), optional: true, integrity: integrity.get(id) };
    assert(item.integrity, `Lockfile package is missing: ${id}`);
    item.optional &&= snapshot.optional;
    for (const dep of snapshot.deps) {
      if (peers.get(id)?.has(dep.name)) continue;
      item.deps.add(ref(dep.key));
      queue.push(dep.key);
    }
    packages.set(id, item);
  }
  return { roots: [...new Set(roots.map(ref))], packages: [...packages.values()] };
}

/** Modules from go.mod; replace directives would change shipped code, so they fail closed. */
export function goModules(text) {
  assert(!/^\s*replace\b/m.test(text), 'go.mod replace directives are not described by this SBOM');
  const go = /^go (\d+\.\d+(?:\.\d+)?)$/m.exec(text)?.[1];
  assert(go, 'go.mod has no go version');
  const modules = [];
  let block = false;
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim();
    if (line === 'require (') block = true;
    else if (block && line === ')') block = false;
    const match = /^(?:require )?(\S+) (v\S+)( \/\/ indirect)?$/.exec(line);
    if (match && (block || line.startsWith('require '))) modules.push({ path: match[1], version: match[2], direct: !match[3] });
  }
  assert(modules.length, 'go.mod has no requirements');
  return { go, modules };
}

function expand(value, vars, depth = 0) {
  assert(depth < 5, 'Recursive packaging variable');
  return value.replace(/\$\{(\w+)\}|\$(\w+)/g, (_, braced, bare) => {
    const name = braced ?? bare;
    assert(name in vars, `Unknown packaging variable: ${name}`);
    return expand(vars[name], vars, depth + 1);
  });
}

function parseRecipeProvenance(root, recipePath, platform) {
  const text = read(root, recipePath);
  let vars;
  let lines;
  if (platform === 'windows-amd64') {
    vars = Object.fromEntries([...text.matchAll(/^\s*\$(\w+) = "([^"$]*(?:\$\w+[^"$]*)*)"$/gm)].map(m => [m[1], m[2]]));
    const block = /@\(\n(\s*"(?:layout=slim"\n\s*")?platform=[\s\S]*?)\n\s*\) \| Set-Content -LiteralPath \(Join-Path \$dist "PROVENANCE"\)/.exec(text);
    assert(block, `No PROVENANCE block in ${recipePath}`);
    lines = block[1].split('\n').map(line => /^\s*"(.*)"$/.exec(line)?.[1]);
  } else {
    vars = Object.fromEntries([...text.matchAll(/^([A-Z][A-Z0-9_]*)=("?)([^"\n]*)\2$/gm)].map(m => [m[1], m[3]]));
    const block = /cat > "\$dist\/PROVENANCE" << EOF\n([\s\S]*?)\nEOF\n/.exec(text);
    assert(block, `No PROVENANCE block in ${recipePath}`);
    lines = block[1].split('\n');
  }
  const record = {};
  for (const line of lines) {
    const match = /^([a-z][a-z0-9_]*)=(.*)$/.exec(line ?? '');
    assert(match, `Invalid PROVENANCE line in ${recipePath}`);
    record[match[1]] = expand(match[2], vars);
  }
  assert.equal(record.platform, platform, `${recipePath} describes another platform`);
  return record;
}

/** key=value lines that the slim assembler writes to slim-bundle/PROVENANCE. */
export function bundleSlimProvenance(root, platform) {
  return parseRecipeProvenance(root, slimRecipes[platform], platform);
}

const hash = digest => [{ alg: 'SHA-256', content: digest }];
const cpe = (vendor, product, version) => `cpe:2.3:a:${vendor}:${product}:${version}:*:*:*:*:*:*:*`;
function runtime(ref, name, version, license, extra) {
  return { type: ref === 'openssl' || ref === 'zlib' ? 'library' : 'application', 'bom-ref': `runtime:${ref}`, name, version,
    licenses: [{ license: { id: license } }],
    purl: `pkg:generic/${ref}@${encodeURIComponent(version)}`, ...extra };
}
const archive = (type, url, digest) => ({ type, url, hashes: hash(digest) });

function readPostgresClosure(root, p) {
  const server = read(root, 'packaging/postgres/assemble-server.sh');
  const source = name => {
    const match = new RegExp(`^fetch ${name}-([0-9.]+)\\.tar\\.[a-z0-9]+ (https://\\S+) ([0-9a-f]{64})`, 'm').exec(server);
    assert(match, `assemble-server.sh has no ${name} source pin`);
    return { version: match[1], url: match[2], sha256: match[3] };
  };
  const [postgres, openssl, zlib, pgvector] = ['postgresql', 'openssl', 'zlib', 'pgvector'].map(source);
  assert.equal(p.postgres, postgres.version, 'PostgreSQL version differs between assemblers');
  assert.equal(p.openssl, openssl.version, 'OpenSSL version differs between assemblers');
  return { postgres, openssl, zlib, pgvector };
}

// assemble-server.sh builds pgvector only for darwin-arm64.
const pgvectorComponents = (platform, pgvector) => platform !== 'darwin-arm64' ? [] : [
  runtime('pgvector', 'pgvector', pgvector.version, 'PostgreSQL', { externalReferences: [archive('source-distribution', pgvector.url, pgvector.sha256)] }),
];

/** Slim native kernel bundle runtimes: PostgreSQL (+ static OpenSSL/zlib) and, except on Apple silicon (direct MLX), Ollama. */
export function slimRuntimeComponents(root, platform) {
  const p = bundleSlimProvenance(root, platform);
  assert.equal(p.layout, 'slim', 'slim provenance layout mismatch');
  const withoutOllama = p.omitted_runtimes === 'node,erp,postgrest,auth,ollama';
  assert(withoutOllama || p.omitted_runtimes === 'node,erp,postgrest,auth', 'slim provenance must omit node,erp,postgrest,auth');
  const { postgres, openssl, zlib, pgvector } = readPostgresClosure(root, p);
  if (withoutOllama) {
    assert(!p.ollama, 'slim PROVENANCE omits ollama yet names a version');
  } else {
    for (const key of ['ollama', 'ollama_url', 'ollama_sha256']) assert(p[key], `slim PROVENANCE has no ${key}`);
  }
  return [
    runtime('postgresql', 'PostgreSQL', postgres.version, 'PostgreSQL', { cpe: cpe('postgresql', 'postgresql', postgres.version),
      externalReferences: [archive('source-distribution', postgres.url, postgres.sha256)] }),
    runtime('openssl', 'OpenSSL', openssl.version, 'Apache-2.0', { cpe: cpe('openssl', 'openssl', openssl.version),
      externalReferences: [archive('source-distribution', openssl.url, openssl.sha256)] }),
    runtime('zlib', 'zlib', zlib.version, 'Zlib', { cpe: cpe('zlib', 'zlib', zlib.version),
      externalReferences: [archive('source-distribution', zlib.url, zlib.sha256)] }),
    ...pgvectorComponents(platform, pgvector),
    ...(withoutOllama ? [] : [runtime('ollama', 'Ollama', p.ollama.replace(/^v/, ''), 'MIT', { cpe: cpe('ollama', 'ollama', p.ollama.replace(/^v/, '')),
      externalReferences: [archive('distribution', p.ollama_url, p.ollama_sha256)] })]),
  ];
}

const npmPurl = (name, version) => `pkg:npm/${name.split('/').map(encodeURIComponent).join('/')}@${encodeURIComponent(version)}`;
const goPurl = (path, version) => `pkg:golang/${path.split('/').map(encodeURIComponent).join('/')}@${encodeURIComponent(version)}`;
const cdxAlg = { sha1: 'SHA-1', sha256: 'SHA-256', sha384: 'SHA-384', sha512: 'SHA-512' };

/** Deterministic CycloneDX document for the slim kernel installer (zero Node/Next/PostgREST/GoTrue). */
export function createSlimSbom({ root = ROOT, installer, installerSha256, source, timestamp }) {
  return buildSbomDocument({
    root,
    installer,
    installerSha256,
    source,
    timestamp,
    lockfilePath: 'ui/pnpm-lock.yaml',
    runtimes: platform => slimRuntimeComponents(root, platform),
    npmScope: 'ui/pnpm-lock.yaml production closure bundled directly inside obserpd uidist; zero node/postgrest/auth runtime',
  });
}

function buildSbomDocument({ root = ROOT, installer, installerSha256, source, timestamp, lockfilePath, runtimes: getRuntimes, npmScope }) {
  const platform = platforms[installer];
  assert(platform, `Unknown installer: ${installer}`);
  assert(/^[a-f0-9]{64}$/.test(installerSha256), 'Invalid installer hash');
  assert(/^[a-f0-9]{40}$/.test(source?.sha ?? '') && /^[a-f0-9]{40}$/.test(source?.tree ?? ''), 'Invalid source identity');
  const version = /const AppVersion\s*=\s*"([^"]+)"/.exec(read(root, 'obserp/internal/update/version.go'))?.[1];
  assert(version, 'AppVersion is missing');
  const npm = npmClosure(read(root, lockfilePath));
  const go = goModules(read(root, 'obserp/go.mod'));
  const runtimes = getRuntimes(platform);
  const npmRef = id => {
    const { name, version: v } = splitKey(id);
    return npmPurl(name, v);
  };
  const components = [
    ...runtimes,
    ...npm.packages.map(item => {
      const slash = item.name.startsWith('@') ? item.name.indexOf('/') : -1;
      const alg = cdxAlg[item.integrity.alg];
      return { type: 'library', 'bom-ref': npmPurl(item.name, item.version),
        ...(slash > 0 && { group: item.name.slice(0, slash) }), name: slash > 0 ? item.name.slice(slash + 1) : item.name,
        version: item.version, scope: item.optional ? 'optional' : 'required', purl: npmPurl(item.name, item.version),
        hashes: [{ alg, content: Buffer.from(item.integrity.digest, 'base64').toString('hex') }] };
    }),
    { type: 'library', 'bom-ref': goPurl('stdlib', `v${go.go}`), name: 'stdlib', group: 'golang', version: `v${go.go}`,
      scope: 'required', purl: goPurl('stdlib', `v${go.go}`) },
    ...go.modules.map(module => ({ type: 'library', 'bom-ref': goPurl(module.path, module.version), name: module.path,
      version: module.version, scope: 'required', purl: goPurl(module.path, module.version) })),
  ].sort((a, b) => a['bom-ref'].localeCompare(b['bom-ref']));
  const refs = new Set(components.map(component => component['bom-ref']));
  assert.equal(refs.size, components.length, 'Duplicate SBOM component');
  const top = 'obserp-installer';
  const dependencies = [
    { ref: top, dependsOn: [...runtimes.filter(r => !['runtime:openssl', 'runtime:zlib'].includes(r['bom-ref'])).map(r => r['bom-ref']),
      ...npm.roots.map(npmRef), goPurl('stdlib', `v${go.go}`), ...go.modules.filter(m => m.direct).map(m => goPurl(m.path, m.version))].sort() },
    { ref: 'runtime:postgresql', dependsOn: ['runtime:openssl', 'runtime:zlib'] },
    ...npm.packages.filter(item => item.deps.size).map(item => ({ ref: npmPurl(item.name, item.version),
      dependsOn: [...item.deps].map(npmRef).sort() })),
  ].sort((a, b) => a.ref === top ? -1 : b.ref === top ? 1 : a.ref.localeCompare(b.ref));
  for (const { dependsOn } of dependencies) for (const ref of dependsOn) assert(refs.has(ref), `Dependency is not a component: ${ref}`);
  const id = sha256(`${installer}\0${installerSha256}\0${source.tree}`).slice(0, 32);
  const uuid = `${id.slice(0, 8)}-${id.slice(8, 12)}-5${id.slice(13, 16)}-${(8 | (parseInt(id[16], 16) & 3)).toString(16)}${id.slice(17, 20)}-${id.slice(20, 32)}`;
  return {
    bomFormat: 'CycloneDX',
    specVersion: '1.6',
    serialNumber: `urn:uuid:${uuid}`,
    version: 1,
    metadata: {
      timestamp,
      lifecycles: [{ phase: 'build' }],
      tools: { components: [{ type: 'application', name: 'release-sbom.mjs', group: 'obserp' }] },
      component: { type: 'application', 'bom-ref': top, name: 'obserp', version, hashes: hash(installerSha256),
        externalReferences: [{ type: 'vcs', url: 'https://github.com/Boom-Vitt/obserp', comment: `Source commit ${source.sha}` }],
        properties: [
          { name: 'obserp:installer', value: installer },
          { name: 'obserp:platform', value: platform },
          { name: 'obserp:source-sha', value: source.sha },
          { name: 'obserp:source-tree', value: source.tree },
          { name: 'obserp:npm-scope', value: npmScope },
        ] },
    },
    components,
    dependencies,
  };
}

async function fileSha256(path) {
  const stat = lstatSync(path);
  assert(stat.isFile() && stat.size > 0, `Invalid installer ${path}`);
  const digest = createHash('sha256');
  for await (const chunk of createReadStream(path)) digest.update(chunk);
  return digest.digest('hex');
}

export async function main(args = process.argv.slice(2), root = ROOT) {
  assert(args.length >= 2, 'Usage: release-sbom.mjs DIST INSTALLER...');
  const [dist, ...files] = args;
  const git = (...argv) => execFileSync('git', ['-C', root, ...argv], { encoding: 'utf8' }).trim();
  const source = { sha: git('rev-parse', 'HEAD'), tree: git('rev-parse', 'HEAD^{tree}') };
  const epoch = process.env.SOURCE_DATE_EPOCH ?? git('log', '-1', '--format=%ct', 'HEAD');
  assert(/^[0-9]+$/.test(epoch), 'Invalid SOURCE_DATE_EPOCH');
  const timestamp = new Date(Number(epoch) * 1000).toISOString().replace('.000Z', 'Z');
  for (const installer of files) {
    const sbom = createSlimSbom({ root, installer, installerSha256: await fileSha256(join(dist, installer)), source, timestamp });
    writeFileSync(join(dist, sbomName(installer)), `${JSON.stringify(sbom, null, 2)}\n`);
    console.log(`${sbomName(installer)}: ${sbom.components.length} components`);
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) await main();
