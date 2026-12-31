import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';

const script = new URL('../../packaging/linux/smoke-bundle.sh', import.meta.url).pathname;

test('Linux smoke refuses a mixed slim and legacy tree before any legacy step', () => {
  const bundle = mkdtempSync(join(tmpdir(), 'smoke-mixed-'));
  try {
    mkdirSync(join(bundle, 'erp'));
    for (const [rel, body] of [['obserpd', '#!/bin/sh\n'], ['node', '#!/bin/sh\nexit 0\n'], ['erp/server.js', 'x\n']]) {
      writeFileSync(join(bundle, rel), body);
      chmodSync(join(bundle, rel), 0o755);
    }
    const run = spawnSync('sh', [script], { env: { ...process.env, OBSERP_SMOKE_BUNDLE: bundle }, encoding: 'utf8' });
    assert.notEqual(run.status, 0);
    assert.match(run.stderr, /slim smoke refused legacy runtime: node/);
    assert.doesNotMatch(run.stderr, /not executable/);
  } finally {
    rmSync(bundle, { recursive: true, force: true });
  }
});

test('Linux smoke does not wait for an Ollama daemon that serve never starts', () => {
  const body = readFileSync(script, 'utf8');
  // serve manages llama.cpp only when configured (inference.go startModelRuntimes); it never starts Ollama.
  assert.doesNotMatch(body, /until curl[^\n]*\/api\/tags/);
  assert.doesNotMatch(body, /^\s*test -s "\$pgdata\/ollama\.pid"/m);
  assert.doesNotMatch(body, /Darwin:arm64 \]; then\n\s+# Apple silicon runs every AI path on direct MLX: serve must never start/);
  assert.match(body, /if \[ -s "\$pgdata\/ollama\.pid" \] \|\| curl -fsS --max-time 2 "http:\/\/\$ollama_host\/api\/tags"/);
  // The shipped Ollama binary itself still runs: a client-only version call against the verified-free OLLAMA_HOST.
  const version = body.indexOf('"$ollama_bin" --version 2>&1 | grep -F "$ollama_version"');
  assert(version > body.indexOf('export OLLAMA_HOST="$ollama_host"'), 'Ollama version check must use the smoke OLLAMA_HOST');
  assert(version < body.indexOf('"$data/obserp-cli" serve'), 'Ollama version check must run before serve');
  assert.match(body, /ollama_version=\$\(sed -n 's\/\^ollama=v\/\/p' "\$bundle\/PROVENANCE"\)\n\s+test -n "\$ollama_version"/);
});
