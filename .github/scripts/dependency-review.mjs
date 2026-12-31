import { spawnSync } from 'node:child_process'
import { appendFileSync } from 'node:fs'
import { pathToFileURL } from 'node:url'

const ecosystems = ['npm', 'Go', 'Pub']
const blocking = new Set(['high', 'critical', 'unknown'])
const idPattern = /^[A-Za-z0-9][A-Za-z0-9._:-]{4,80}$/

function severity(value) {
  const level = String(value ?? '').toLowerCase().replace('moderate', 'medium')
  if (['info', 'low', 'medium', 'high', 'critical', 'unknown'].includes(level)) return level
  return 'unknown'
}

export function parsePnpmLock(text) {
  const lines = text.split(/\r?\n/)
  if (!lines.some((line) => line === 'lockfileVersion: \'9.0\'' || line === 'lockfileVersion: "9.0"')) {
    throw new Error('Invalid pnpm lockfile')
  }
  const packages = new Map()
  let inPackages = false
  for (const line of lines) {
    if (line === 'packages:') {
      inPackages = true
      continue
    }
    if (!inPackages) continue
    if (line && !line.startsWith(' ')) break
    if (!line.startsWith('  ') || line.startsWith('   ')) continue
    let key = line.slice(2).replace(/:$/, '')
    if ((key.startsWith("'") && key.endsWith("'")) || (key.startsWith('"') && key.endsWith('"'))) key = key.slice(1, -1)
    const bare = key.split('(')[0]
    const match = /^(@?[^@]+)@([^@]+)$/.exec(bare)
    if (!match) throw new Error('Invalid pnpm package entry')
    packages.set(`${match[1]}@${match[2]}`, { name: match[1], version: match[2] })
  }
  if (!inPackages || !packages.size) throw new Error('Invalid pnpm lockfile')
  return [...packages.values()]
}

export function parseGoSum(text) {
  const packages = new Map()
  for (const line of text.split(/\r?\n/)) {
    if (!line.trim()) continue
    const parts = line.split(' ')
    if (parts.length !== 3 || !parts[1].startsWith('v') || !parts[2].startsWith('h1:')) throw new Error('Invalid go.sum')
    if (parts[1].endsWith('/go.mod')) continue
    packages.set(`${parts[0]}@${parts[1]}`, { name: parts[0], version: parts[1] })
  }
  if (!packages.size) throw new Error('Invalid go.sum')
  return [...packages.values()]
}

export function parsePubspecLock(text) {
  const lines = text.split(/\r?\n/)
  if (!lines.includes('packages:')) throw new Error('Invalid pubspec.lock')
  const found = []
  let current = null
  function finish() {
    if (!current) return
    if (current.source === 'hosted') {
      if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(current.name) || !/^\d+\.\d+\.\d+(?:[-+][A-Za-z0-9.+-]+)?$/.test(current.version)) {
        throw new Error('Invalid hosted Pub package')
      }
      found.push({ name: current.name, version: current.version })
    } else if (!['sdk', 'path', 'git'].includes(current.source)) throw new Error('Invalid pubspec.lock')
    current = null
  }
  let inPackages = false
  for (const line of lines) {
    if (line === 'packages:') {
      inPackages = true
      continue
    }
    if (!inPackages) continue
    if (line && !line.startsWith(' ')) break
    if (/^  \S[^:]*:$/.test(line)) {
      finish()
      current = { source: '', version: '', name: '' }
      continue
    }
    if (!current) continue
    const source = /^    source: ([A-Za-z]+)$/.exec(line)
    if (source) current.source = source[1]
    const version = /^    version: "([^"]+)"$/.exec(line)
    if (version) current.version = version[1]
    const name = /^      name: (\S+)$/.exec(line)
    if (name) current.name = name[1]
  }
  finish()
  if (!found.length) throw new Error('Invalid pubspec.lock')
  return found
}

function manifestKind(path) {
  if (path === 'pnpm-lock.yaml' || path.endsWith('/pnpm-lock.yaml')) return 'npm'
  if (path.endsWith('/go.sum') || path === 'go.sum') return 'Go'
  if (path.endsWith('/pubspec.lock') || path === 'pubspec.lock') return 'Pub'
  return null
}

function parseManifest(path, text) {
  const kind = manifestKind(path)
  switch (kind) {
    case 'npm':
      return parsePnpmLock(text)
    case 'Go':
      return parseGoSum(text)
    case 'Pub':
      return parsePubspecLock(text)
    default: {
      const unexpected = kind
      throw new Error(`Unsupported manifest: ${unexpected}`)
    }
  }
}

export function manifestsFrom(files) {
  const grouped = { npm: [], Go: [], Pub: [] }
  for (const file of files) {
    const kind = manifestKind(file.path)
    if (!kind) continue
    grouped[kind].push(...parseManifest(file.path, file.text))
  }
  return grouped
}

function rating(record) {
  if (!record || typeof record !== 'object' || typeof record.id !== 'string' || !idPattern.test(record.id)) {
    throw new Error('Malformed advisory response')
  }
  if (record.withdrawn) return null
  const specific = record.database_specific?.severity
  if (specific) return { id: record.id, severity: severity(specific) }
  if (record.severity === undefined) return { id: record.id, severity: 'unknown' }
  if (!Array.isArray(record.severity)) throw new Error('Malformed advisory response')
  let best = null
  for (const item of record.severity) {
    const score = item?.score
    if (typeof score === 'number' && Number.isFinite(score)) best = Math.max(best ?? score, score)
    else if (typeof score === 'string' && /^\d+(?:\.\d+)?$/.test(score)) best = Math.max(best ?? Number(score), Number(score))
  }
  if (best === null) return { id: record.id, severity: 'unknown' }
  if (best >= 9) return { id: record.id, severity: 'critical' }
  if (best >= 7) return { id: record.id, severity: 'high' }
  if (best >= 4) return { id: record.id, severity: 'medium' }
  if (best > 0) return { id: record.id, severity: 'low' }
  return { id: record.id, severity: 'unknown' }
}

async function resolveRating(record, request, cache) {
  const rated = rating(record)
  if (!rated || rated.severity !== 'unknown') return rated
  if (cache.has(record.id)) return { id: record.id, severity: cache.get(record.id) }
  let full
  try {
    full = await request(`https://api.osv.dev/v1/vulns/${encodeURIComponent(record.id)}`, { signal: AbortSignal.timeout(30_000) })
  } catch {
    throw new Error('Advisory service unavailable')
  }
  const again = rating(full)
  const level = again?.severity ?? 'unknown'
  cache.set(record.id, level)
  return { id: record.id, severity: level }
}

async function advisoryMap(packages, request) {
  const unique = [...new Map(packages.map((item) => [`${item.ecosystem}\0${item.name}\0${item.version}`, item])).values()]
  const found = new Map()
  const cache = new Map()
  for (let offset = 0; offset < unique.length; offset += 100) {
    const chunk = unique.slice(offset, offset + 100)
    let response
    try {
      response = await request('https://api.osv.dev/v1/querybatch', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
        body: JSON.stringify({
          queries: chunk.map((item) => ({ package: { name: item.name, ecosystem: item.ecosystem }, version: item.version })),
        }),
        signal: AbortSignal.timeout(30_000),
      })
    } catch {
      throw new Error('Advisory service unavailable')
    }
    if (!response || !Array.isArray(response.results) || response.results.length !== chunk.length) {
      throw new Error('Incomplete advisory response')
    }
    for (let index = 0; index < chunk.length; index += 1) {
      const result = response.results[index]
      if (!result || typeof result !== 'object' || (result.vulns !== undefined && !Array.isArray(result.vulns))) {
        throw new Error('Malformed advisory response')
      }
      const advisories = []
      for (const record of result.vulns ?? []) {
        const rated = await resolveRating(record, request, cache)
        if (rated) advisories.push(rated)
      }
      const item = chunk[index]
      found.set(`${item.ecosystem}\0${item.name}\0${item.version}`, advisories)
    }
  }
  return found
}

export async function introducedAdvisories(base, head, request) {
  for (const ecosystem of ecosystems) {
    if (!Array.isArray(base[ecosystem]) || !Array.isArray(head[ecosystem])) throw new Error('Invalid dependency set')
  }
  const queries = []
  const added = []
  for (const ecosystem of ecosystems) {
    const before = new Map(base[ecosystem].map((item) => [`${item.name}@${item.version}`, item]))
    const after = new Map(head[ecosystem].map((item) => [`${item.name}@${item.version}`, item]))
    const changedNames = new Set()
    for (const [key, item] of after) {
      if (before.has(key)) continue
      changedNames.add(item.name)
      added.push({ ecosystem, ...item })
      queries.push({ ecosystem, name: item.name, version: item.version })
    }
    for (const item of before.values()) {
      if (!changedNames.has(item.name)) continue
      queries.push({ ecosystem, name: item.name, version: item.version })
    }
  }
  const advisories = queries.length ? await advisoryMap(queries, request) : new Map()
  const introduced = []
  for (const item of added) {
    const current = advisories.get(`${item.ecosystem}\0${item.name}\0${item.version}`)
    if (!current) throw new Error('Incomplete advisory response')
    const previousIds = new Set()
    for (const prior of base[item.ecosystem]) {
      if (prior.name !== item.name) continue
      const priorAdvisories = advisories.get(`${item.ecosystem}\0${prior.name}\0${prior.version}`)
      if (!priorAdvisories) throw new Error('Incomplete advisory response')
      for (const advisory of priorAdvisories) previousIds.add(advisory.id)
    }
    for (const advisory of current) {
      if (previousIds.has(advisory.id) || !blocking.has(advisory.severity)) continue
      introduced.push({ id: advisory.id, severity: advisory.severity, ecosystem: item.ecosystem, name: item.name, version: item.version })
    }
  }
  introduced.sort((a, b) => a.id.localeCompare(b.id) || a.name.localeCompare(b.name) || a.version.localeCompare(b.version))
  return introduced
}

function git(args) {
  const env = { ...process.env }
  delete env.GITHUB_TOKEN
  delete env.GH_TOKEN
  const result = spawnSync('git', args, { encoding: 'utf8', maxBuffer: 64 * 1024 * 1024, env })
  return result
}

export function readRevisionFile(rev, filePath) {
  if (!/^[0-9a-f]{40}$/.test(rev) || !filePath || filePath.startsWith('/') || filePath.split('/').includes('..')) {
    throw new Error('Invalid comparison commit')
  }
  const shown = git(['show', `${rev}:${filePath}`])
  if (shown.status === 0) return shown.stdout
  if (shown.status === 128 && /does not exist|not in /.test(shown.stderr ?? '')) return null
  throw new Error('Unable to read a dependency manifest')
}

function filesAt(rev) {
  const listed = git(['ls-tree', '-r', '--name-only', rev])
  if (listed.status !== 0) throw new Error('Unable to read the comparison commit')
  const files = []
  for (const path of listed.stdout.split('\n')) {
    if (!manifestKind(path)) continue
    const text = readRevisionFile(rev, path)
    if (text === null) throw new Error('Unable to read a dependency manifest')
    files.push({ path, text })
  }
  return files
}

function summary(introduced) {
  return [
    '## Dependency review',
    '',
    'Compares resolved npm, Go, and Pub lockfiles and queries public OSV metadata for changed versions.',
    'This is not GitHub dependency review. Source and ERP data are not sent.',
    'High, critical, and unrated advisories that are new for a changed package fail the job.',
    'A scanner, parser, or advisory-service failure is a failed check, not a clean result.',
    `New blocking advisories: ${introduced.length}`,
    ...introduced.map((item) => `- ${item.id} ${item.severity} ${item.ecosystem} ${item.name}@${item.version}`),
    '',
    'Coverage limits: docs/compliance/LOCAL-SECURITY-GATES.md',
    '',
  ].join('\n')
}

async function main() {
  const base = process.env.PR_BASE_SHA
  const head = process.env.PR_HEAD_SHA
  if (!/^[0-9a-f]{40}$/.test(base ?? '') || !/^[0-9a-f]{40}$/.test(head ?? '')) throw new Error('Missing comparison commits')
  const introduced = await introducedAdvisories(
    manifestsFrom(filesAt(base)),
    manifestsFrom(filesAt(head)),
    async (url, options) => {
      const response = await fetch(url, options)
      if (!response.ok) throw new Error('Advisory service unavailable')
      return response.json()
    },
  )
  const text = summary(introduced)
  if (process.env.GITHUB_STEP_SUMMARY) appendFileSync(process.env.GITHUB_STEP_SUMMARY, text)
  else console.log(text)
  if (introduced.length) process.exitCode = 1
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main().catch(() => {
    if (process.env.GITHUB_STEP_SUMMARY) {
      appendFileSync(process.env.GITHUB_STEP_SUMMARY, '\nDependency review INCOMPLETE. No clean result is established.\n')
    }
    console.error('Dependency review failed. Raw diagnostics are withheld from public logs.')
    process.exitCode = 1
  })
}
