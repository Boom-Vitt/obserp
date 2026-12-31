import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import test from 'node:test';

const require = createRequire(import.meta.url);
const { safeHttpUrl } = require('./install.js');

test('safeHttpUrl keeps http(s) links and drops script URLs', () => {
  const release = 'https://example.com/releases/download/app/setup.exe';
  assert.equal(safeHttpUrl(release), release);
  assert.equal(safeHttpUrl('http://example.com/notes'), 'http://example.com/notes');
  assert.equal(safeHttpUrl('javascript:alert(1)'), '');
  assert.equal(safeHttpUrl('data:text/html,hi'), '');
  assert.equal(safeHttpUrl(''), '');
  assert.equal(safeHttpUrl(undefined), '');
});
