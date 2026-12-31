import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { execFileSync } from 'node:child_process'
import { introducedAdvisories, parseGoSum, parsePnpmLock, parsePubspecLock, readRevisionFile } from './dependency-review.mjs'

const id = 'GHSA-xxxx-xxxx-xxxx'
const other = 'GHSA-yyyy-yyyy-yyyy'
const critical = (advisory = id) => ({ id: advisory, database_specific: { severity: 'CRITICAL' } })
const sets = (npm = [], go = [], pub = []) => ({ npm, Go: go, Pub: pub })

function responder(records) {
  return async (url, options) => {
    if (url.endsWith('/querybatch')) {
      const body = JSON.parse(options.body)
      if (!Array.isArray(body.queries)) throw new Error('bad request')
      return { results: body.queries.map((query) => ({ vulns: records[`${query.package.ecosystem}:${query.package.name}@${query.version}`] ?? [] })) }
    }
    throw new Error('unexpected advisory request')
  }
}

test('parses the committed lockfiles', () => {
  const npm = parsePnpmLock(readFileSync('pnpm-lock.yaml', 'utf8'))
  const npmVersion = /^\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.+-]+)?$/
  assert.match(npm.find((item) => item.name === 'age-encryption')?.version ?? '', npmVersion)
  assert.match(npm.find((item) => item.name === '@types/node')?.version ?? '', npmVersion)
  const go = parseGoSum(readFileSync('obserp/go.sum', 'utf8'))
  const ageVersion = readFileSync('obserp/go.mod', 'utf8').match(/^\s*filippo\.io\/age\s+(v\S+)/m)[1]
  assert.ok(go.some((item) => item.name === 'filippo.io/age' && item.version === ageVersion))
})

test('reports a new critical advisory and ignores an advisory already on the previous version', async () => {
  const request = responder({
    'npm:added@2.0.0': [critical()],
    'npm:kept@1.0.0': [critical(other)],
    'npm:kept@2.0.0': [critical(other)],
  })
  const found = await introducedAdvisories(
    sets([{ name: 'kept', version: '1.0.0' }]),
    sets([{ name: 'kept', version: '2.0.0' }, { name: 'added', version: '2.0.0' }]),
    request,
  )
  assert.deepEqual(found, [{ id, severity: 'critical', ecosystem: 'npm', name: 'added', version: '2.0.0' }])
})

test('does not call the advisory service when resolved versions are unchanged', async () => {
  let called = false
  const request = async () => {
    called = true
    throw new Error('should not query')
  }
  const packages = sets([{ name: 'kept', version: '1.0.0' }])
  assert.deepEqual(await introducedAdvisories(packages, packages, request), [])
  assert.equal(called, false)
})

test('fails closed on an unrated advisory', async () => {
  const request = async (url, options) => {
    if (url.endsWith('/querybatch')) {
      const body = JSON.parse(options.body)
      return { results: body.queries.map(() => ({ vulns: [{ id }] })) }
    }
    if (url.endsWith(`/vulns/${id}`)) return { id }
    throw new Error('unexpected advisory request')
  }
  const found = await introducedAdvisories(sets(), sets([{ name: 'added', version: '1.0.0' }]), request)
  assert.equal(found[0].severity, 'unknown')
})

test('ignores a withdrawn advisory and a medium advisory', async () => {
  const request = responder({
    'npm:added@1.0.0': [
      { id, withdrawn: '2026-01-01T00:00:00Z', database_specific: { severity: 'CRITICAL' } },
      { id: other, database_specific: { severity: 'MEDIUM' } },
    ],
  })
  assert.deepEqual(await introducedAdvisories(sets(), sets([{ name: 'added', version: '1.0.0' }]), request), [])
})

test('a malformed advisory response is not a clean result', async () => {
  const request = async () => ({ results: [{ vulns: 'nope' }] })
  await assert.rejects(introducedAdvisories(sets(), sets([{ name: 'added', version: '1.0.0' }]), request))
})

test('an unavailable advisory service is not a clean result', async () => {
  const request = async () => {
    throw new Error('offline')
  }
  await assert.rejects(introducedAdvisories(sets(), sets([{ name: 'added', version: '1.0.0' }]), request), /Advisory service unavailable/)
})

test('reads a manifest from git and treats a missing path as absent', () => {
  const sha = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
  assert.match(readRevisionFile(sha, 'pnpm-lock.yaml'), /lockfileVersion:/)
  assert.equal(readRevisionFile(sha, 'missing/pnpm-lock.yaml'), null)
  assert.throws(() => readRevisionFile('not-a-commit', 'pnpm-lock.yaml'))
})

test('rejects malformed lockfiles', () => {
  assert.throws(() => parsePnpmLock('lockfileVersion: \'9.0\'\npackages:\n  not-a-package:\n'))
  assert.throws(() => parseGoSum('module v1.2.3 not-a-hash\n'))
  assert.throws(() => parsePubspecLock('packages:\n  demo:\n    source: hosted\n    version: "1"\n      name: demo\n'))
})
