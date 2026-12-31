#!/usr/bin/env node
// Turn the Linux-built ERP tree's pnpm virtual store into a plain hoisted node_modules for Windows.
// pnpm keeps one real copy of each package under node_modules/.pnpm/<id>/node_modules/<name> and reaches it through
// directory links. Windows cannot carry those links through tar extraction (links to directories come out as file
// links that no program can open) or through NSIS (it would follow them and duplicate packages, which breaks module
// identity for react). One real copy per package name at node_modules/<name> resolves every dependency by Node's normal
// upward lookup. Two different versions of one name cannot be hoisted; that is an error, not a silent pick.
import assert from 'node:assert/strict';
import { cpSync, existsSync, mkdirSync, readFileSync, readdirSync, rmSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const entries = (directory) => readdirSync(directory, { withFileTypes: true });

// Real (not linked) package directories directly inside one store entry's node_modules.
function realPackages(base) {
  const found = [];
  for (const entry of entries(base)) {
    if (entry.name.startsWith('.') || entry.isSymbolicLink() || !entry.isDirectory()) continue;
    const path = join(base, entry.name);
    if (!entry.name.startsWith('@')) { found.push({ name: entry.name, path }); continue; }
    for (const inner of entries(path)) {
      if (inner.isDirectory() && !inner.isSymbolicLink()) found.push({ name: `${entry.name}/${inner.name}`, path: join(path, inner.name) });
    }
  }
  return found;
}

function remainingLinks(directory, found = []) {
  for (const entry of entries(directory)) {
    const path = join(directory, entry.name);
    if (entry.isSymbolicLink()) found.push(path);
    else if (entry.isDirectory()) remainingLinks(path, found);
  }
  return found;
}

export function hoistPnpmStore(erpDirectory) {
  const erp = resolve(erpDirectory);
  const modules = join(erp, 'node_modules');
  const store = join(modules, '.pnpm');
  if (!existsSync(store)) {
    assert.equal(remainingLinks(erp).length, 0, 'symbolic links outside a pnpm store cannot be shipped to Windows');
    return 0;
  }
  const packages = new Map();
  for (const entry of entries(store)) {
    if (!entry.isDirectory() || entry.isSymbolicLink() || entry.name === 'node_modules') continue;
    const base = join(store, entry.name, 'node_modules');
    if (!existsSync(base)) continue;
    for (const pkg of realPackages(base)) {
      const manifest = join(pkg.path, 'package.json');
      assert(existsSync(manifest), `store package without package.json: ${pkg.path}`);
      const version = JSON.parse(readFileSync(manifest, 'utf8')).version;
      const known = packages.get(pkg.name);
      assert(!known || known.version === version, `cannot hoist ${pkg.name}: versions ${known?.version} and ${version}`);
      if (!known) packages.set(pkg.name, { ...pkg, version });
    }
  }
  assert(packages.size > 0, 'pnpm store holds no real packages');
  // The top level only holds links to the store (and scope folders that hold such links).
  for (const entry of entries(modules)) {
    if (entry.name === '.pnpm') continue;
    const path = join(modules, entry.name);
    if (entry.isSymbolicLink()) rmSync(path, { force: true });
    else if (entry.isDirectory() && entry.name.startsWith('@')) {
      for (const inner of entries(path)) if (inner.isSymbolicLink()) rmSync(join(path, inner.name), { force: true });
    }
  }
  for (const pkg of packages.values()) {
    const destination = join(modules, ...pkg.name.split('/'));
    assert(!existsSync(destination), `top-level package already present, not a link: ${pkg.name}`);
    mkdirSync(dirname(destination), { recursive: true });
    cpSync(pkg.path, destination, { recursive: true });
  }
  rmSync(store, { recursive: true, force: true });
  assert.equal(remainingLinks(erp).length, 0, `symbolic links remain: ${remainingLinks(erp).join(', ')}`);
  return packages.size;
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  assert(process.argv[2], 'usage: hoist-pnpm.mjs ERP_DIRECTORY');
  console.log(`hoisted ${hoistPnpmStore(process.argv[2])} packages under ${resolve(process.argv[2])}`);
}
