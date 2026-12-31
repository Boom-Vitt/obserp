import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { checkTree, headingSlug, markdownLinks } from './compliance-links.mjs'

test('Annex A matrix covers every control with applicability, evidence or a gap, owner, and status', () => {
  const matrix = readFileSync(new URL('../../docs/compliance/SOA.md', import.meta.url), 'utf8')
  const rows = matrix.split('\n').filter((line) => /^\| [5-8]\.\d+ \|/.test(line))
    .map((line) => line.split('|').slice(1, -1).map((cell) => cell.trim()))
  const expected = [37, 8, 14, 34].flatMap((count, index) =>
    Array.from({ length: count }, (_, control) => `${index + 5}.${control + 1}`))
  assert.deepEqual(rows.map(([id]) => id), expected)
  for (const row of rows) {
    assert.equal(row.length, 7, row[0])
    assert.ok(row.every(Boolean), row[0])
    const [id, , applicable, , evidence, owner, status] = row
    assert.match(applicable, /^(Y|N)$/, id)
    assert.match(status, /^(implemented|partial|planned|not applicable)$/, id)
    assert.equal(applicable === 'N', status === 'not applicable', id)
    assert.ok(markdownLinks(evidence).length > 0 || /gap:|proposed exclusion/i.test(evidence), id)
    if (id.startsWith('5.')) assert.equal(owner, 'human', id)
  }
  for (const issue of [188, 189, 202, 204]) assert.ok(matrix.includes(`#${issue}`), `#${issue}`)
})

test('heading slug matches the GitHub form used by the plan', () => {
  assert.equal(headingSlug('3. Proposed ISMS scope'), '3-proposed-isms-scope')
})

test('fake fixtures catch a missing file, a missing anchor, and skip network and issue links', () => {
  const root = mkdtempSync(join(tmpdir(), 'compliance-links-'))
  const docs = join(root, 'docs', 'compliance')
  mkdirSync(docs, { recursive: true })
  mkdirSync(join(root, 'evidence'), { recursive: true })
  writeFileSync(join(root, 'evidence', 'present.txt'), 'fake evidence')
  writeFileSync(join(docs, 'plan.md'), '# 3. Proposed ISMS scope\n\nBody only.\n')
  writeFileSync(join(docs, 'matrix.md'), [
    'See [plan](./plan.md#3-proposed-isms-scope) and [file](../../evidence/present.txt).',
    'Broken [file](../../evidence/missing.txt) and [anchor](./plan.md#no-such-heading).',
    'Skip [site](https://example.invalid/evidence) and [#249](#249).',
    '```',
    '[hidden](../../evidence/not-really-missing.txt)',
    '```',
  ].join('\n'))

  const failures = checkTree(root)
  assert.deepEqual(failures.map((failure) => [failure.line, failure.problem]), [
    [2, 'missing ../../evidence/missing.txt'],
    [2, 'missing heading #no-such-heading'],
  ])
})

test('a same-file issue number is not an evidence path', () => {
  const root = mkdtempSync(join(tmpdir(), 'compliance-issue-'))
  const docs = join(root, 'docs', 'compliance')
  mkdirSync(docs, { recursive: true })
  writeFileSync(join(docs, 'note.md'), 'Tracker [#249](#249).\n')
  assert.equal(checkTree(root).length, 0)
  assert.deepEqual(markdownLinks('[site](https://example.invalid/x) and [#249](#249)'), [
    { line: 1, target: 'https://example.invalid/x' },
    { line: 1, target: '#249' },
  ])
})
