// Run with: node --test packaging/windows/hoist-pnpm.test.mjs
import assert from 'node:assert/strict';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { hoistPnpmStore } from './hoist-pnpm.mjs';

const pkg = (root, store, name, version) => {
  const dir = join(root, 'node_modules/.pnpm', store, 'node_modules', ...name.split('/'));
  mkdirSync(dir, { recursive: true });
  writeFileSync(join(dir, 'package.json'), JSON.stringify({ name, version }));
  return dir;
};

test('a pnpm store becomes one real copy per package and no links', () => {
  const erp = mkdtempSync(join(tmpdir(), 'hoist-'));
  pkg(erp, 'next@1', 'next', '1.0.0');
  pkg(erp, 'react@2', 'react', '2.0.0');
  pkg(erp, '@next+env@1', '@next/env', '1.0.0');
  // next depends on react through the store, and the top level links the entry packages
  symlinkSync('../../react@2/node_modules/react', join(erp, 'node_modules/.pnpm/next@1/node_modules/react'));
  symlinkSync('.pnpm/next@1/node_modules/next', join(erp, 'node_modules/next'));
  mkdirSync(join(erp, 'node_modules/@next'));
  symlinkSync('../.pnpm/@next+env@1/node_modules/@next/env', join(erp, 'node_modules/@next/env'));
  assert.equal(hoistPnpmStore(erp), 3);
  for (const name of ['next', 'react', '@next/env']) assert.ok(existsSync(join(erp, 'node_modules', name, 'package.json')), name);
  assert.equal(existsSync(join(erp, 'node_modules/.pnpm')), false);
  assert.equal(JSON.parse(readFileSync(join(erp, 'node_modules/react/package.json'), 'utf8')).version, '2.0.0');
});

test('two versions of one package are refused rather than guessed', () => {
  const erp = mkdtempSync(join(tmpdir(), 'hoist-'));
  pkg(erp, 'react@1', 'react', '1.0.0');
  pkg(erp, 'react@2', 'react', '2.0.0');
  assert.throws(() => hoistPnpmStore(erp), /cannot hoist react/);
});
