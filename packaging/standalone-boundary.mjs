import assert from 'node:assert/strict';
import { existsSync, lstatSync, readdirSync, realpathSync, rmSync } from 'node:fs';
import { join } from 'node:path';

export function assertGeneratedStandalone(checkout, erp) {
  const next = join(realpathSync(checkout), '.next');
  const generated = join(next, 'standalone');
  for (const directory of [next, generated]) {
    const stat = lstatSync(directory);
    assert(stat.isDirectory() && !stat.isSymbolicLink(), 'generated Next output must not be symlinked');
  }
  assert.equal(realpathSync(generated), generated, 'generated Next output escaped the physical checkout');
  assert.equal(realpathSync(erp), generated, 'workspace pruning is restricted to generated Next standalone output');
}

// Source is compiled into .next; profile data is never a build input.
// Notices/provenance are generated separately after this boundary is applied.
function runtimeEntries(imageHelperName, incomingSharedERP) {
  return {
    '': ['.next', 'node_modules', 'public', 'package.json', 'server.js', 'obserp', 'packaging', 'native-dependencies.json', 'third-party-notices'],
    '.next': ['BUILD_ID', 'app-path-routes-manifest.json', 'build-manifest.json', 'package.json', 'prerender-manifest.json', 'required-server-files.json', 'routes-manifest.json', 'server', 'static'],
    '.next/server': ['app', 'app-paths-manifest.json', 'assets', 'chunks', 'edge', 'functions-config-manifest.json', 'instrumentation', 'instrumentation.js', 'instrumentation.js.map', 'instrumentation.js.nft.json', 'interception-route-rewrite-manifest.js', 'middleware', 'middleware-build-manifest.js', 'middleware-manifest.json', 'middleware.js', 'middleware.js.map', 'middleware.js.nft.json', 'next-font-manifest.js', 'next-font-manifest.json', 'pages', 'pages-manifest.json', 'prefetch-hints.json', 'preview-props.json', 'server-reference-manifest.js', 'server-reference-manifest.json'],
    obserp: ['bin'],
    'obserp/bin': incomingSharedERP ? ['obserp-image', 'obserp-image.exe'] : [imageHelperName],
    packaging: ['fonts', 'native-auth-ingress.cjs', 'runtime-cache'],
    'packaging/fonts': ['IBMPlexSansThai-Regular.ttf', 'ibmplexsansthai-OFL.txt', 'README.md'],
    'packaging/runtime-cache': ['handler.cjs'],
  };
}

// Apply only to Next's disposable generated output, never a hydrated bundle.
// Source exclusions in Next's native tracer can also remove generated action
// chunks and their dependencies, so preserve its dependency closure first.
export function pruneStandaloneWorkspace(erp, imageHelperName) {
  let removed = 0;
  for (const [directory, allowed] of Object.entries(runtimeEntries(imageHelperName, false))) {
    const path = join(erp, directory);
    if (!existsSync(path)) continue;
    assert(lstatSync(path).isDirectory() && !lstatSync(path).isSymbolicLink(), `generated workspace boundary is not a real directory: ${directory}`);
    for (const entry of readdirSync(path)) {
      if (allowed.includes(entry)) continue;
      rmSync(join(path, entry), { recursive: true });
      removed++;
    }
  }
  const server = join(erp, '.next', 'server');
  if (existsSync(server)) {
    // Build-only traces can reveal names of removed private workspace files.
    for (const entry of readdirSync(server, { recursive: true, withFileTypes: true })) {
      if (entry.isFile() && entry.name.endsWith('.nft.json')) {
        rmSync(join(entry.parentPath, entry.name));
        removed++;
      }
    }
  }
  return removed;
}

export function auditStandaloneBoundary(erp, imageHelperName, incomingSharedERP = false) {
  for (const [directory, allowed] of Object.entries(runtimeEntries(imageHelperName, incomingSharedERP))) {
    const path = join(erp, directory);
    if (!existsSync(path)) continue;
    for (const entry of readdirSync(path)) {
      assert(allowed.includes(entry), `unexpected workspace file in standalone ERP: ${join(directory, entry)}`);
    }
  }
  const server = join(erp, '.next', 'server');
  if (existsSync(server)) {
    for (const entry of readdirSync(server, { recursive: true, withFileTypes: true })) {
      assert(!entry.name.endsWith('.nft.json'), 'build-only NFT trace remains in standalone ERP');
    }
  }
}
