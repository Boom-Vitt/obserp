import { appendFileSync, readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative, sep } from 'node:path'
import { pathToFileURL } from 'node:url'

const languages = ['javascript-typescript', 'go', 'actions']
const ignoredPrefixes = [
  'node_modules/', '.git/', 'dist/', '.next/', 'coverage/', 'out/',
  'mobile/build/', 'mobile/.dart_tool/', 'obserp/build/',
  'ui/node_modules/', 'ui/dist/', '.scratch/',
]

// The runner routing test (#708) evaluates this repository's own workflow runner expressions.
// It is the only file allowed to build code from text.
const dynamicCodeAllowed = new Set(['.github/scripts/runner-routing.test.mjs'])
// Runner routing (#708) compares the event name and the pull request's head repository with this
// repository to decide trust. Those comparisons neither trigger on pull_request_target nor check out the head.
const runnerRouting = /github\.event_name\s*[!=]=\s*'pull_request_target'|github\.event\.pull_request\.head\.repo\.full_name\s*==\s*github\.repository/g

export function scanJavascript(files) {
  const call = /(^|[^.\w])eval\s*\(|\bnew\s+Function\s*\(/
  return files.flatMap((file) => {
    const findings = []
    if (dynamicCodeAllowed.has(file.path)) return findings
    file.text.split(/\r?\n/).forEach((line, index) => {
      if (call.test(line)) findings.push({ path: file.path, line: index + 1, rule: 'dynamic-code' })
    })
    return findings
  })
}

export function scanGo(files) {
  const shell = /exec\.Command\(\s*"(?:\/bin\/(?:sh|bash)|sh|bash)"\s*,\s*"-c"\s*,\s*([^)]*)\)/
  return files.flatMap((file) => {
    const findings = []
    file.text.split(/\r?\n/).forEach((line, index) => {
      const match = shell.exec(line)
      if (!match) return
      const argument = match[1].trim()
      if (argument.startsWith('"') || argument.startsWith('`')) return
      findings.push({ path: file.path, line: index + 1, rule: 'shell-c-nonliteral' })
    })
    return findings
  })
}

export function scanActions(files) {
  return files.flatMap((file) => scanWorkflow(file.path, file.text))
}

export function scanWorkflow(path, text) {
  const findings = []
  const lines = text.split(/\r?\n/)
  const code = lines.filter((line) => !line.trim().startsWith('#')).map((line) => line.replace(runnerRouting, ''))
  const hasTarget = code.some((line) => /\bpull_request_target\b/.test(line))
  const checksOutHead = code.some((line) => /github\.event\.pull_request\.head\.(?:sha|ref|repo)/.test(line))
  if (hasTarget && checksOutHead) findings.push({ path, line: 1, rule: 'untrusted-checkout' })
  if (/^\s*permissions:\s*write-all\s*$/m.test(code.join('\n'))) findings.push({ path, line: 1, rule: 'write-all' })
  lines.forEach((line, index) => {
    if (line.trim().startsWith('#')) return
    const uses = /^\s*-\s*uses:\s*(\S+)/.exec(line) ?? /^\s*uses:\s*(\S+)/.exec(line)
    if (!uses) return
    const ref = uses[1].replace(/^['"]|['"]$/g, '').replace(/#.*$/, '')
    if (ref.startsWith('./')) return
    const at = ref.lastIndexOf('@')
    if (at <= 0) {
      findings.push({ path, line: index + 1, rule: 'unpinned-action' })
      return
    }
    if (/^(main|master|HEAD|trunk)$/.test(ref.slice(at + 1))) {
      findings.push({ path, line: index + 1, rule: 'floating-action' })
    }
  })
  return findings
}

function scanFiles(language, files) {
  switch (language) {
    case 'javascript-typescript':
      return scanJavascript(files)
    case 'go':
      return scanGo(files)
    case 'actions':
      return scanActions(files)
    default: {
      const unexpected = language
      throw new Error(`Unsupported source scan language: ${unexpected}`)
    }
  }
}

function extensionFor(language) {
  switch (language) {
    case 'javascript-typescript':
      return new Set(['.js', '.jsx', '.mjs', '.cjs', '.ts', '.tsx'])
    case 'go':
      return new Set(['.go'])
    case 'actions':
      return new Set(['.yml', '.yaml'])
    default: {
      const unexpected = language
      throw new Error(`Unsupported source scan language: ${unexpected}`)
    }
  }
}

function ignored(path) {
  const normalized = path.split(sep).join('/')
  return ignoredPrefixes.some((prefix) => normalized === prefix.slice(0, -1) || normalized.startsWith(prefix))
}

export function collectFiles(root, language) {
  if (!languages.includes(language)) throw new Error('Unsupported source scan language')
  const extensions = extensionFor(language)
  const files = []
  function walk(directory) {
    for (const name of readdirSync(directory)) {
      const path = join(directory, name)
      const rel = relative(root, path)
      if (ignored(rel)) continue
      const info = statSync(path)
      if (info.isDirectory()) {
        walk(path)
        continue
      }
      if (!info.isFile()) continue
      if (language === 'actions' && !rel.split(sep).join('/').startsWith('.github/workflows/')) continue
      const dot = name.lastIndexOf('.')
      if (dot === -1 || !extensions.has(name.slice(dot))) continue
      if (info.size > 5_000_000) throw new Error('Source file exceeds the scan limit')
      files.push({ path: rel.split(sep).join('/'), text: readFileSync(path, 'utf8') })
    }
  }
  walk(root)
  return files
}

export function scanWorkspace(root, language) {
  return scanFiles(language, collectFiles(root, language))
}

function main() {
  const language = process.argv[2]
  if (!languages.includes(language)) throw new Error('Expected javascript-typescript, go, or actions')
  const findings = scanWorkspace('.', language)
  const summary = [
    '## Local source and workflow scan',
    '',
    `Language: ${language}`,
    'This job does not run CodeQL. GitHub code scanning is turned on separately, in the repository settings.',
    'A green result only means these local rules found nothing. It is not a CodeQL result.',
    `Findings: ${findings.length}`,
    '',
  ].join('\n')
  if (process.env.GITHUB_STEP_SUMMARY) appendFileSync(process.env.GITHUB_STEP_SUMMARY, summary)
  else console.log(summary)
  for (const finding of findings) console.log(`${finding.rule} ${finding.path}:${finding.line}`)
  if (findings.length) process.exitCode = 1
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  try {
    main()
  } catch {
    console.error('Source scan failed. Raw diagnostics are withheld from public logs.')
    process.exitCode = 1
  }
}
