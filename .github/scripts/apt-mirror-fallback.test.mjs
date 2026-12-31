import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { test } from 'node:test';

const script = fileURLToPath(new URL('./apt-mirror-fallback.sh', import.meta.url));

function fixture(t, { arch = 'amd64', codename = 'resolute', dnsStatus = 1, curlStatus = 0 } = {}) {
  const root = mkdtempSync(join(tmpdir(), 'apt-mirror-test-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const put = (path, value) => {
    mkdirSync(dirname(join(root, path)), { recursive: true });
    writeFileSync(join(root, path), value);
  };
  const archive = arch === 'arm64' ? 'http://ports.ubuntu.com/ubuntu-ports' : 'http://azure.archive.ubuntu.com/ubuntu';
  const files = {
    'etc/apt/sources.list.d/ubuntu.sources': `Types: deb\nURIs: ${archive} https://archive.ubuntu.com/ubuntu\nSuites: ${codename} ${codename}-updates\nComponents: main universe\nSigned-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg\n\nTypes: deb\nURIs: https://security.ubuntu.com/ubuntu\nSuites: ${codename}-security\nComponents: main universe\nSigned-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg\n\n`,
    'etc/apt/sources.list': `deb [signed-by=/usr/share/keyrings/ubuntu-archive-keyring.gpg] https://us.archive.ubuntu.com/ubuntu/ ${codename} main\ndeb https://packages.microsoft.com/repos/azure-cli ${codename} main\n`,
    'etc/apt/sources.list.d/microsoft.sources': `Types: deb\nURIs: https://packages.microsoft.com/repos/code\nSuites: stable\nComponents: main\nSigned-By: /usr/share/keyrings/microsoft.gpg\n`,
    'etc/apt/sources.list.d/other.list': 'deb https://archive.ubuntu.com.example.com/ubuntu stable main\ndeb https://example.com/path/http://archive.ubuntu.com/ubuntu stable main\n',
    'etc/apt/apt-mirrors.txt': `https://packages.microsoft.com/repos/code\nhttps://archive.ubuntu.com/ubuntu\n${archive}/`,
    'etc/apt/sources.list.d/mirrors.sources': `Types: deb\nURIs: mirror+file:/etc/apt/apt-mirrors.txt\nSuites: ${codename}\nComponents: main\nSigned-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg\n`,
  };
  put('etc/os-release', `ID=ubuntu\nVERSION_CODENAME=${codename}\n`);
  for (const [path, value] of Object.entries(files)) put(path, value);
  const mocks = {
    getent: 'printf "%s\\n" "$*" >> "$FIXTURE_ROOT/dns-calls"\nexit "$DNS_STATUS"\n',
    dpkg: 'printf "%s\\n" "$TEST_ARCH"\n',
    curl: 'printf "%s\\n" "$*" >> "$FIXTURE_ROOT/curl-calls"\nexit "$CURL_STATUS"\n',
    sudo: 'printf "%s\\n" "$*" >> "$FIXTURE_ROOT/write-calls"\nexec "$@"\n',
  };
  for (const [name, body] of Object.entries(mocks)) {
    put(`bin/${name}`, `#!/bin/sh\nset -eu\n${body}`);
    chmodSync(join(root, 'bin', name), 0o755);
  }
  const read = path => readFileSync(join(root, path), 'utf8');
  const snapshot = () => Object.fromEntries(Object.keys(files).map(path => [path, read(path)]));
  const run = () => spawnSync('sh', [script, root], {
    encoding: 'utf8',
    env: { ...process.env, PATH: `${root}/bin:${process.env.PATH}`, FIXTURE_ROOT: root, TEST_ARCH: arch, DNS_STATUS: String(dnsStatus), CURL_STATUS: String(curlStatus) },
  });
  return { root, files, read, snapshot, run };
}

test('healthy Ubuntu archive DNS leaves every apt file unchanged', t => {
  const f = fixture(t, { dnsStatus: 0 });
  const result = f.run();
  assert.equal(result.status, 0, result.stderr);
  assert.deepEqual(f.snapshot(), f.files);
  assert(!existsSync(join(f.root, 'curl-calls')));
  assert(!existsSync(join(f.root, 'write-calls')));
});

for (const [arch, codename, mirror] of [
  ['amd64', 'resolute', 'https://mirrors.mit.edu/ubuntu'],
  ['amd64v3', 'resolute', 'https://mirrors.mit.edu/ubuntu'],
  ['arm64', 'noble', 'https://mirrors.mit.edu/ubuntu-ports'],
]) test(`${arch} DNS failure selects the matching Ubuntu archive without changing trust or third-party entries`, t => {
  const f = fixture(t, { arch, codename });
  const result = f.run();
  assert.equal(result.status, 0, result.stderr);
  const actual = f.snapshot();
  for (const path of ['etc/apt/sources.list.d/ubuntu.sources', 'etc/apt/sources.list', 'etc/apt/apt-mirrors.txt']) {
    const expected = f.files[path]
      .replaceAll('http://azure.archive.ubuntu.com/ubuntu', mirror)
      .replaceAll('http://ports.ubuntu.com/ubuntu-ports', mirror)
      .replaceAll('https://security.ubuntu.com/ubuntu', mirror)
      .replaceAll('https://us.archive.ubuntu.com/ubuntu', mirror)
      .replaceAll('https://archive.ubuntu.com/ubuntu', mirror);
    assert.equal(actual[path], expected);
  }
  for (const path of ['etc/apt/sources.list.d/microsoft.sources', 'etc/apt/sources.list.d/other.list', 'etc/apt/sources.list.d/mirrors.sources']) {
    assert.equal(actual[path], f.files[path]);
  }
  const request = f.read('curl-calls').trim().split(/\s+/);
  assert.equal(request.at(-1), `${mirror}/dists/${codename}/InRelease`);
  assert(!request.includes('--insecure'));
  assert(!request.includes('-k'));
  const writes = f.read('write-calls');
  assert.equal(f.run().status, 0);
  assert.equal(f.read('write-calls'), writes, 'already switched sources require no further writes');
});

test('an unreachable mirror fails before changing any apt file', t => {
  const f = fixture(t, { curlStatus: 22 });
  const result = f.run();
  assert.notEqual(result.status, 0);
  assert.equal(f.read('curl-calls').trim().split(/\s+/).at(-1), 'https://mirrors.mit.edu/ubuntu/dists/resolute/InRelease');
  assert.deepEqual(f.snapshot(), f.files);
  assert(!existsSync(join(f.root, 'write-calls')));
});

test('an unsupported architecture fails before changing any apt file', t => {
  const f = fixture(t, { arch: 'riscv64' });
  const result = f.run();
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /[Uu]nsupported.*architecture/);
  assert.deepEqual(f.snapshot(), f.files);
  assert(!existsSync(join(f.root, 'curl-calls')));
  assert(!existsSync(join(f.root, 'write-calls')));
});
