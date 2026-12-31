import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { chmodSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { test } from 'node:test';
import * as postgres from '../../packaging/postgres/collect-notices.mjs';

const versionNeeds = (...names) => `Version needs section '.gnu.version_r' contains 1 entry:
  0x0000: Version: 1 File: libc.so.6 Cnt: ${names.length}
${names.map(name => `  0x0010: Name: ${name} Flags: none Version: 2`).join('\n')}`;

test('Linux accepts glibc requirements supported by Ubuntu 24.04 and Debian 13', () => {
  assert.doesNotThrow(() => postgres.assertLinuxGlibcFloor(versionNeeds('GLIBC_2.2.5', 'GLIBC_2.9', 'GLIBC_2.34', 'GLIBC_ABI_DT_RELR', 'GLIBC_2.39'), 'bin/postgres'));
  assert.doesNotThrow(() => postgres.assertLinuxGlibcFloor('No version information found in this file.', 'lib/example.so'));
});

for (const name of ['GLIBC_2.40', 'GLIBC_2.41', 'GLIBC_2.43', 'GLIBC_2.39.1', 'GLIBC_3.0']) {
  test(`Linux rejects requirements newer than its supported floor (${name})`, () => {
    assert.throws(() => postgres.assertLinuxGlibcFloor(versionNeeds('GLIBC_2.2.5', name), 'bin/postgres'), /exceeds.*2\.39.*bin\/postgres/);
  });
}

for (const name of ['GLIBC_PRIVATE', 'GLIBC_ABI_UNKNOWN', 'GLIBC_2.39.0.1']) {
  test(`Linux rejects unsupported glibc ABI ${name}`, () => {
    assert.throws(() => postgres.assertLinuxGlibcFloor(versionNeeds(name), 'lib/example.so'), /unsupported glibc ABI/);
  });
}

test('exported version definitions are not imported glibc requirements', () => {
  const definitions = "Version definition section '.gnu.version_d' contains 1 entry:\n  0x001c: Rev: 1 Flags: none Index: 2 Cnt: 1 Name: GLIBC_2.43";
  assert.doesNotThrow(() => postgres.assertLinuxGlibcFloor(`${definitions}\n${versionNeeds('GLIBC_2.39')}`, 'bin/postgres'));
  assert.doesNotThrow(() => postgres.assertLinuxGlibcFloor(`${versionNeeds('GLIBC_2.39')}\n${definitions}`, 'bin/postgres'));
});

test('unreadable version information cannot silently pass the floor check', () => {
  assert.throws(() => postgres.assertLinuxGlibcFloor('', 'bin/postgres'), /unrecognized ELF version information/);
});

test('actual Linux symbol versions accept a baseline binary and reject a future ABI', { skip: process.platform !== 'linux' }, () => {
  const root = mkdtempSync(join(tmpdir(), 'linux-runtime-floor-native-'));
  const run = (binary, args) => execFileSync(binary, args, { cwd: root, encoding: 'utf8', env: { ...process.env, LC_ALL: 'C' } });
  try {
    writeFileSync(join(root, 'baseline.c'), 'int main(void) { return 0; }\n');
    run('cc', ['baseline.c', '-o', 'baseline']);
    assert.doesNotThrow(() => postgres.assertLinuxGlibcFloor(run('readelf', ['--wide', '--version-info', 'baseline']), 'baseline'));

    writeFileSync(join(root, 'future.c'), 'int future(void) { return 0; }\n');
    writeFileSync(join(root, 'future.map'), 'GLIBC_2.43 { global: future; local: *; };\n');
    run('cc', ['-shared', '-fPIC', 'future.c', '-Wl,--version-script=future.map', '-o', 'libfuture.so']);
    writeFileSync(join(root, 'consumer.c'), 'int future(void); int main(void) { return future(); }\n');
    run('cc', ['consumer.c', '-L.', '-lfuture', '-o', 'consumer']);
    assert.throws(() => postgres.assertLinuxGlibcFloor(run('readelf', ['--wide', '--version-info', 'consumer']), 'consumer'), /GLIBC_2\.43.*2\.39/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

const members = ['bin/postgres', 'bin/initdb', 'bin/psql', 'bin/pg_dump', 'bin/pg_restore', 'lib/pgcrypto.so'];
for (const member of [...members, null]) {
  test(member ? `PostgreSQL packaging rejects GLIBC_2.43 in ${member}` : 'PostgreSQL packaging stops when readelf cannot inspect symbol versions', () => {
    const root = mkdtempSync(join(tmpdir(), 'linux-runtime-floor-'));
    const originalPath = process.env.PATH;
    const put = (path, bytes) => {
      const target = join(root, path);
      mkdirSync(dirname(target), { recursive: true });
      writeFileSync(target, bytes);
      return target;
    };
    try {
      const elf = Buffer.alloc(20);
      elf.set([0x7f, 0x45, 0x4c, 0x46, 2, 1]);
      elf.writeUInt16LE(62, 18);
      put('runtime/bin/postgres', elf);
      if (member) put(`runtime/${member}`, elf);
      mkdirSync(join(root, 'runtime/lib'), { recursive: true });
      const readelf = put('tools/readelf', `#!/bin/sh
case "$2" in
  --dynamic) printf '%s\\n' ' 0x0000000000000001 (NEEDED) Shared library: [libc.so.6]' ;;
  --version-info)
    ${member ? '' : 'echo "version inspection failed" >&2; exit 1'}
    case "$3" in
      */${member}) version=GLIBC_2.43 ;;
      *) version=GLIBC_2.39 ;;
    esac
    printf '%s\\n' "Version needs section '.gnu.version_r' contains 1 entry:" "  0x0000: Version: 1 File: libc.so.6 Cnt: 1" "  0x0010: Name: $version Flags: none Version: 2"
    ;;
  *) exit 1 ;;
esac
`);
      chmodSync(readelf, 0o755);
      process.env.PATH = `${dirname(readelf)}:${originalPath}`;
      assert.throws(() => postgres.recordPostgresServerBuild(join(root, 'runtime'), 'linux-x64'), member ? /GLIBC_2\.43.*2\.39/ : /readelf failed:.*version inspection failed/);
    } finally {
      process.env.PATH = originalPath;
      rmSync(root, { recursive: true, force: true });
    }
  });
}
