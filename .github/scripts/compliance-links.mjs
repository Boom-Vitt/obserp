import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs'
import { dirname, join, relative, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'

/** GitHub-style heading slug. "3. Proposed ISMS scope" becomes "3-proposed-isms-scope". */
export function headingSlug(text) {
  const plain = text
    .replace(/`([^`]*)`/g, '$1')
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .trim()
    .toLowerCase()
  return plain
    .replace(/[^\p{L}\p{M}\p{N}\s-]/gu, '')
    .trim()
    .replace(/\s+/g, '-')
}

export function headingSlugs(markdown) {
  const counts = new Map()
  const slugs = new Set()
  for (const heading of headings(markdown)) {
    const base = headingSlug(heading)
    if (!base) continue
    const seen = counts.get(base) ?? 0
    counts.set(base, seen + 1)
    slugs.add(seen === 0 ? base : `${base}-${seen}`)
  }
  return slugs
}

function headings(markdown) {
  const found = []
  let fence = false
  for (const line of markdown.split('\n')) {
    if (/^\s*(```|~~~)/.test(line)) {
      fence = !fence
      continue
    }
    if (fence) continue
    const match = /^(#{1,6})\s+(.+?)\s*#*\s*$/.exec(line)
    if (match) found.push(match[2])
  }
  return found
}

/** Inline Markdown links and images, skipping fenced code. */
export function markdownLinks(markdown) {
  const links = []
  let fence = false
  const lines = markdown.split('\n')
  for (let index = 0; index < lines.length; index += 1) {
    const line = lines[index]
    if (/^\s*(```|~~~)/.test(line)) {
      fence = !fence
      continue
    }
    if (fence) continue
    const pattern = /!?\[(?:[^\]\\]|\\.)*?\]\(([^)]*)\)/g
    for (const match of line.matchAll(pattern)) {
      links.push({ line: index + 1, target: linkTarget(match[1]) })
    }
  }
  return links.filter((link) => link.target !== '')
}

function linkTarget(raw) {
  let target = raw.trim()
  if (target.startsWith('<')) {
    const end = target.indexOf('>')
    target = end === -1 ? target.slice(1) : target.slice(1, end)
  }
  const space = target.search(/\s/)
  if (space !== -1) target = target.slice(0, space)
  try {
    return decodeURIComponent(target)
  } catch {
    return target
  }
}

export function linkKind(target) {
  if (/^(https?:|mailto:|tel:)/i.test(target) || target.startsWith('//')) return 'external'
  if (/^#\d+$/.test(target)) return 'issue'
  return 'relative'
}

/**
 * @param {string} root repository root
 * @param {string} from absolute path of the markdown file
 * @param {{ line: number, target: string }} link
 * @returns {string | null} error text, or null when the link is acceptable
 */
export function brokenLink(root, from, link) {
  if (linkKind(link.target) !== 'relative') return null
  const hashAt = link.target.indexOf('#')
  const pathPart = hashAt === -1 ? link.target : link.target.slice(0, hashAt)
  const anchor = hashAt === -1 ? '' : link.target.slice(hashAt + 1)
  const base = resolve(root)
  const target = pathPart === '' ? from : resolve(dirname(from), pathPart)
  if (target !== base && !target.startsWith(base + sep)) return `escapes the repository: ${link.target}`
  if (pathPart !== '' && !existsSync(target)) return `missing ${link.target}`
  if (!anchor) return null
  if (!target.endsWith('.md') && !target.endsWith('.mdx')) return `anchor on a non-Markdown file: ${link.target}`
  const slugs = headingSlugs(readFileSync(target, 'utf8'))
  if (!slugs.has(anchor)) return `missing heading #${anchor}`
  return null
}

export function checkTree(root, directory = join(root, 'docs', 'compliance')) {
  const failures = []
  for (const file of markdownFiles(directory)) {
    const text = readFileSync(file, 'utf8')
    for (const link of markdownLinks(text)) {
      const problem = brokenLink(root, file, link)
      if (problem) failures.push({ file: relative(root, file), line: link.line, target: link.target, problem })
    }
  }
  return failures
}

function markdownFiles(directory) {
  if (!existsSync(directory)) return []
  const found = []
  for (const entry of readdirSync(directory)) {
    const path = join(directory, entry)
    const info = statSync(path)
    if (info.isDirectory()) found.push(...markdownFiles(path))
    else if (entry.endsWith('.md')) found.push(path)
  }
  return found
}

function main() {
  const root = resolve(process.argv[2] ?? process.cwd())
  const failures = checkTree(root)
  if (!failures.length) {
    console.log('Compliance evidence links resolve.')
    return
  }
  for (const failure of failures) {
    console.error(`${failure.file}:${failure.line}: ${failure.problem} (${failure.target})`)
  }
  process.exitCode = 1
}

if (process.argv[1] && resolve(process.argv[1]) === resolve(fileURLToPath(import.meta.url))) main()
