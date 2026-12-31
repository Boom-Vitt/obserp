import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { test } from 'node:test';

const site = fileURLToPath(new URL('./windows-config.site', import.meta.url));
const raw = String.raw`D:\a\other\other\dist\postgres-static-prefix\lib\pkgconfig`;
const forward = raw.replaceAll('\\', '/');
const variables = ['PKG_CONFIG_LIBDIR', 'ac_env_PKG_CONFIG_LIBDIR_set', 'ac_env_PKG_CONFIG_LIBDIR_value',
  'ac_cv_env_PKG_CONFIG_LIBDIR_set', 'ac_cv_env_PKG_CONFIG_LIBDIR_value'];

function configure({ useSite = true, values = [raw, 'set', raw, 'set', raw] } = {}) {
  const env = { ...process.env };
  for (const [index, variable] of variables.entries()) {
    delete env[variable];
    if (values[index] !== undefined) env[variable] = values[index];
  }
  const script = `${useSite ? 'if [ -r "$1" ]; then . "$1"; fi' : ''}
printf '%s\\0' ${variables.map(variable => `"\${${variable}+x}" "\${${variable}-}"`).join(' ')}
`;
  const result = spawnSync('sh', ['-c', script, 'configure-fixture', site], { encoding: 'utf8', env });
  assert.equal(result.status, 0, result.stderr);
  const fields = result.stdout.split('\0');
  return Object.fromEntries(variables.map((variable, index) => [variable, { set: fields[index * 2] === 'x', value: fields[index * 2 + 1] }]));
}

function compile(savedValue) {
  const source = `#define CONFIGURE_ARGS " PKG_CONFIG_LIBDIR=${savedValue}"\nconst char *configured = CONFIGURE_ARGS;\n`;
  const result = spawnSync('cc', ['-Werror', '-x', 'c', '-fsyntax-only', '-'], { encoding: 'utf8', input: source });
  assert.equal(result.error, undefined);
  return result;
}

test('raw Windows configure metadata reproduces the compiler escape error', () => {
  const before = configure({ useSite: false });
  const result = compile(before.ac_env_PKG_CONFIG_LIBDIR_value.value);
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /escape/);
});

test('the site hook keeps actual and saved configure paths equal and compilable', () => {
  const after = configure();
  for (const variable of ['PKG_CONFIG_LIBDIR', 'ac_env_PKG_CONFIG_LIBDIR_value', 'ac_cv_env_PKG_CONFIG_LIBDIR_value']) {
    assert.equal(after[variable].value, forward);
  }
  const result = compile(after.ac_env_PKG_CONFIG_LIBDIR_value.value);
  assert.equal(result.status, 0, result.stderr);
});

test('an unset configure value and its snapshots stay unset', () => {
  for (const value of Object.values(configure({ values: [] }))) assert.equal(value.set, false);
});

test('an explicitly empty configure value and its snapshots stay set and empty', () => {
  const after = configure({ values: ['', 'set', '', 'set', ''] });
  for (const value of Object.values(after)) assert.equal(value.set, true);
  assert.equal(after.PKG_CONFIG_LIBDIR.value, '');
  assert.equal(after.ac_env_PKG_CONFIG_LIBDIR_set.value, 'set');
  assert.equal(after.ac_cv_env_PKG_CONFIG_LIBDIR_set.value, 'set');
});

test('a different cached directory stays different so the configure cache guard can reject it', () => {
  const cached = String.raw`E:\cache\other\lib\pkgconfig`;
  const after = configure({ values: [raw, 'set', raw, 'set', cached] });
  assert.equal(after.ac_env_PKG_CONFIG_LIBDIR_value.value, forward);
  assert.equal(after.ac_cv_env_PKG_CONFIG_LIBDIR_value.value, cached.replaceAll('\\', '/'));
  assert.notEqual(after.ac_env_PKG_CONFIG_LIBDIR_value.value, after.ac_cv_env_PKG_CONFIG_LIBDIR_value.value);
});
