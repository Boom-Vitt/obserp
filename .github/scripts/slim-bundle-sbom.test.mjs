import assert from 'node:assert/strict';
import { createHash, generateKeyPairSync, sign, verify } from 'node:crypto';
import { cpSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { test } from 'node:test';
import { createSlimSbom, platforms } from './release-sbom.mjs';
import { collectSlimNotices } from '../../packaging/collect-notices.mjs';

const root = fileURLToPath(new URL('../..', import.meta.url));
const source = { sha: 'a'.repeat(40), tree: 'b'.repeat(40) };

test('slim SBOM excludes node/auth/postgrest (and Ollama on Apple silicon) and includes postgresql, Go, and embedded Vite SPA deps', () => {
  for (const installer of Object.keys(platforms)) {
    const bom = createSlimSbom({
      root,
      installer,
      installerSha256: 'c'.repeat(64),
      source,
      timestamp: '2026-11-25T00:00:00Z',
    });
    assert.equal(bom.bomFormat, 'CycloneDX');
    assert.equal(bom.specVersion, '1.6');
    const refs = new Set(bom.components.map(c => c['bom-ref']));
    for (const removed of ['runtime:node', 'runtime:supabase-auth', 'runtime:postgrest']) {
      assert.equal(refs.has(removed), false, `${installer} slim SBOM must exclude ${removed}`);
    }
    for (const kept of ['runtime:postgresql', 'runtime:openssl', 'runtime:zlib']) {
      assert.equal(refs.has(kept), true, `${installer} slim SBOM missing ${kept}`);
    }
    assert.equal(refs.has('runtime:pgvector'), platforms[installer] === 'darwin-arm64', `${installer} slim SBOM pgvector`);
    // Apple silicon serves every AI path on direct MLX, so its slim bundle ships no Ollama.
    assert.equal(refs.has('runtime:ollama'), platforms[installer] !== 'darwin-arm64', `${installer} slim SBOM Ollama`);
    assert.ok(bom.components.some(c => c.name === 'react' && c.version === '19.3.1'));
    assert.ok(bom.components.some(c => c.name === 'golang.org/x/crypto'));
  }
});

test('slim SHA256SUMS Ed25519 signature verifies valid manifest and rejects tampering', () => {
  const { publicKey, privateKey } = generateKeyPairSync('ed25519');
  const lines = Object.keys(platforms)
    .sort()
    .map(name => `${createHash('sha256').update(`payload:${name}`).digest('hex')}  ${name}\n`)
    .join('');
  const manifest = Buffer.from(lines, 'utf8');
  const signature = sign(null, manifest, privateKey);

  assert.equal(verify(null, manifest, publicKey, signature), true);
  const tampered = Buffer.from(lines.replace('payload:', 'tampered:').replace(/^./, 'f'), 'utf8');
  assert.equal(verify(null, tampered, publicKey, signature), false);
});

test('collectSlimNotices succeeds on clean slim tree and fails closed if legacy runtime is present', async t => {
  const dir = mkdtempSync(join(tmpdir(), 'slim-notices-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));

  mkdirSync(join(dir, 'postgres'), { recursive: true });
  mkdirSync(join(dir, 'ollama'), { recursive: true });
  writeFileSync(join(dir, 'obserpd'), 'binary');
  writeFileSync(join(dir, 'PROVENANCE'), 'layout=slim\nplatform=linux-amd64\n');
  writeFileSync(join(dir, 'postgres', 'POSTGRESQL_LICENSE.txt'), 'PostgreSQL License');
  cpSync(join(root, 'packaging', 'ollama', 'OLLAMA_LICENSE.txt'), join(dir, 'ollama', 'OLLAMA_LICENSE.txt'));

  // The real PostgreSQL collector needs the pinned source archives: without them it fails closed.
  await assert.rejects(collectSlimNotices(dir, root), /ENOENT.*SERVER_PROVENANCE\.json/);
  const index = { format: 1, platform: 'linux-x64', files: [] };
  const postgres = {
    async collectPostgresNotices(_input, destination) {
      mkdirSync(destination, { recursive: true });
      writeFileSync(join(destination, 'index.json'), JSON.stringify(index));
    },
    auditPostgresNotices: () => index,
  };
  const result = await collectSlimNotices(dir, root, postgres);
  assert.equal(result.layout, 'slim');
  assert.deepEqual(result.omittedRuntimes, ['node', 'erp', 'postgrest', 'auth']);
  const written = JSON.parse(readFileSync(join(dir, 'third-party-notices', 'index.json'), 'utf8'));
  assert.equal(written.layout, 'slim');

  writeFileSync(join(dir, 'node'), 'legacy-node');
  await assert.rejects(collectSlimNotices(dir, root, postgres), /legacy runtime/);
});
