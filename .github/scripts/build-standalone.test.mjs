import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const builder = fileURLToPath(new URL('./build-standalone.sh', import.meta.url));

test('the shared standalone builds the embedded Vite SPA and archives uidist', () => {
  const root = mkdtempSync(join(tmpdir(), 'standalone-test-'));
  try {
    mkdirSync(join(root, 'bin'));
    const corepack = join(root, 'bin/corepack');
    writeFileSync(corepack, `#!/bin/sh
set -eu
printf '%s\\n' "$*" >> calls
if [ "$4" = build ]; then
  mkdir -p obserp/internal/kernel/uidist/assets
  printf '<!doctype html><title>obserp</title>' > obserp/internal/kernel/uidist/index.html
  printf 'console.log("spa");' > obserp/internal/kernel/uidist/assets/app.js
fi
`);
    chmodSync(corepack, 0o755);
    execFileSync('sh', [builder], { cwd: root, env: { ...process.env, PATH: `${join(root, 'bin')}:${process.env.PATH}` } });
    assert.deepEqual(readFileSync(join(root, 'calls'), 'utf8').trim().split('\n'), [
      'pnpm@10.33.4 --dir ui install --frozen-lockfile --ignore-scripts',
      'pnpm@10.33.4 --dir ui build',
    ]);
    mkdirSync(join(root, 'extracted'));
    execFileSync('tar', ['-xf', 'dist/erp-standalone.tar', '-C', 'extracted'], { cwd: root });
    assert.equal(readFileSync(join(root, 'extracted/uidist/index.html'), 'utf8'), '<!doctype html><title>obserp</title>');
    assert.equal(readFileSync(join(root, 'extracted/uidist/assets/app.js'), 'utf8'), 'console.log("spa");');
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
