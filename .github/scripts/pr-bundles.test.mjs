import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const reusable = readFileSync(new URL('../workflows/obserp-installers.yml', import.meta.url), 'utf8');
const prBundles = readFileSync(new URL('../workflows/obserp-pr-bundles.yml', import.meta.url), 'utf8');
const callers = [readFileSync(new URL('../workflows/pr-ci.yml', import.meta.url), 'utf8')];

function job(name, source = reusable) {
  const start = source.indexOf(`\n  ${name}:\n`);
  assert.ok(start >= 0, `Missing job ${name}`);
  return source.slice(start + 1).split(/\n  [a-z][a-z-]*:\n/)[0];
}

test('PR bundle checks cannot enter installer signing or use signing secrets', () => {
  for (const caller of callers) {
    assert.match(caller, /\n  pull_request:\n/);
    assert.doesNotMatch(caller, /^  pull_request_target:|secrets:|environment:/m);
    assert.match(caller, /\n      bundles-only: true\n/);
    // macOS-only CI: no Linux or Windows bundle on a pull request.
    for (const input of ['include-linux', 'require-windows']) assert.match(caller, new RegExp(`\\n      ${input}: false\\n`));
  }
  assert.doesNotMatch(prBundles, /contents: write|secrets\.|environment:|\n  (windows|macos|linux):/);
  for (const name of ['macos-bundle', 'macos-smoke', 'slim-kernel-verify']) {
    assert.match(job(name, prBundles), /\n    permissions:\n      contents: read\n/, name);
  }
  assert.match(job('macos-bundle', prBundles), /MigrationsOnPortablePostgres/);
  assert.match(reusable, /bundles-only:\n(?:.*\n)*?        default: false/);
  for (const name of ['windows', 'macos', 'linux']) {
    assert.match(job(name), /\n    if:.*!inputs\.bundles-only.*\n/);
  }
  for (const name of ['windows-bundle', 'macos-bundle', 'linux-bundle']) {
    assert.doesNotMatch(job(name), /inputs\.bundles-only|secrets\.|environment:/);
    assert.match(job(name), /MigrationsOnPortablePostgres/);
  }
});

test('Mac bundle consumes the planned SPA or builds it directly on a cache miss', () => {
  const bundle = job('macos-bundle', prBundles);
  assert.doesNotMatch(prBundles, /\n  erp:|name: erp-standalone|dist\/erp-artifact/);
  assert.match(bundle, /id: pr-build[\s\S]*?pr-ci\.mjs restore[\s\S]*?if: steps\.pr-build\.outputs\.ready != 'true'\n        run: sh \.github\/scripts\/build-standalone\.sh/);
  assert.match(bundle, /cp "\$OBSERPD_E2E_BIN" dist\/bundle\/obserpd[\s\S]*?else[\s\S]*?go build .*\.\/cmd\/obserpd/);
  assert.match(job('macos-smoke', prBundles), /needs: macos-bundle/);
});
