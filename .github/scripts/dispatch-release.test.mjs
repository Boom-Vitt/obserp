import assert from 'node:assert/strict';
import { test } from 'node:test';
import { dispatchReleaseTag } from './dispatch-release.mjs';

const tag = 'boombignose-v1.2.3';
const sha = 'a'.repeat(40);
function fixture(overrides = {}) {
  const calls = [];
  return { calls, options: { tag, ref: `refs/tags/${tag}`, sha,
    readCommit: async ref => { calls.push(['commit', ref]); return { sha }; },
    readRelease: async tag => { calls.push(['release', tag]); return { tagName: tag, isDraft: true }; },
    ...overrides,
  } };
}

test('empty manual dispatch remains a test build without reading or mutating releases', async () => {
  const { calls, options } = fixture({ tag: '', ref: 'refs/heads/main' });
  assert.equal(await dispatchReleaseTag(options), '');
  assert.deepEqual(calls, []);
});

test('existing draft and live tag commit authorize the exact dispatched source', async () => {
  const { calls, options } = fixture();
  assert.equal(await dispatchReleaseTag(options), tag);
  assert.deepEqual(calls, [['commit', `refs/tags/${tag}`], ['release', tag]]);
});

test('branch dispatch, another tag and malformed release input fail before remote reads', async () => {
  for (const override of [
    { ref: 'refs/heads/main' }, { ref: `refs/heads/${tag}` }, { ref: 'refs/tags/boombignose-v9.9.9' },
    { tag: 'v1.2.3' }, { tag: `${tag}\nrelease-tag=other` }, { tag: 'boombignose-v01.2.3' }, { sha: '' },
  ]) {
    const { calls, options } = fixture(override);
    await assert.rejects(dispatchReleaseTag(options));
    assert.deepEqual(calls, []);
  }
});

test('moved, absent or unreadable tags cannot authorize draft uploads', async () => {
  for (const readCommit of [async () => ({ sha: 'b'.repeat(40) }), async () => undefined, async () => { throw new Error('tag not found'); }]) {
    const { calls, options } = fixture({ readCommit });
    await assert.rejects(dispatchReleaseTag(options));
    assert.deepEqual(calls, [], 'release lookup must not run after a rejected tag');
  }
});

test('published, mismatched, missing and inaccessible releases remain blocked', async () => {
  for (const readRelease of [
    async () => ({ tagName: tag, isDraft: false }), async () => ({ tagName: 'boombignose-v9.9.9', isDraft: true }),
    async () => undefined, async () => ({ tagName: tag }), async () => { throw new Error('release not found'); },
  ]) await assert.rejects(dispatchReleaseTag(fixture({ readRelease }).options));
});
