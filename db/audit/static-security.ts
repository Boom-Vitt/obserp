// A deliberately limited SQL lexer for source audits, not a PostgreSQL interpreter.
// Strings and dollar bodies are single tokens, so comments/data cannot supply DDL.
type Token = { kind: string; raw: string; value: string }
function tokens(sql: string): Token[] {
  const result: Token[] = []
  for (let i = 0; i < sql.length;) {
    const rest = sql.slice(i)
    const simple = /^(\s+|--[^\n]*)/.exec(rest)
    if (simple) {
      result.push({ kind: simple[0].startsWith('--') ? 'comment' : 'space', raw: simple[0], value: simple[0] })
      i += simple[0].length
      continue
    }
    if (rest.startsWith('/*')) {
      let end = i + 2, depth = 1
      while (end < sql.length && depth) {
        if (sql.startsWith('/*', end)) { depth++; end += 2 }
        else if (sql.startsWith('*/', end)) { depth--; end += 2 }
        else end++
      }
      if (depth) throw new Error('Unterminated SQL comment')
      result.push({ kind: 'comment', raw: sql.slice(i, end), value: '' })
      i = end
      continue
    }
    const dollar = /^\$(?:[a-z_][\w]*)?\$/i.exec(rest)?.[0]
    if (dollar) {
      const end = sql.indexOf(dollar, i + dollar.length)
      if (end < 0) throw new Error('Unterminated SQL dollar body')
      result.push({ kind: 'body', raw: sql.slice(i, end + dollar.length), value: sql.slice(i + dollar.length, end) })
      i = end + dollar.length
      continue
    }
    const quote = sql[i]
    if (quote === "'" || quote === '"') {
      let end = i + 1, value = '', closed = false
      while (end < sql.length) {
        if (sql[end] === quote) {
          if (sql[end + 1] === quote) { value += quote; end += 2; continue }
          end++; closed = true; break
        }
        value += sql[end++]
      }
      if (!closed) throw new Error('Unterminated SQL quote')
      result.push({ kind: quote === "'" ? 'string' : 'identifier', raw: sql.slice(i, end), value })
      i = end
      continue
    }
    const word = /^[a-z_][\w$]*/i.exec(rest)?.[0]
    const raw = word ?? sql[i]
    result.push({ kind: word ? 'word' : 'punct', raw, value: word ? raw.toLowerCase() : raw })
    i += raw.length
  }
  return result
}
export const stripComments = (sql: string) => tokens(sql).map(t => t.kind === 'comment' ? ' ' : t.raw).join('')
export function statements(sql: string) {
  const result: Token[][] = []
  let current: Token[] = []
  for (const token of tokens(sql).filter(t => !['comment', 'space'].includes(t.kind))) {
    if (token.raw === ';') { if (current.length) result.push(current); current = [] }
    else current.push(token)
  }
  if (current.length) result.push(current)
  return result
}
const is = (t: Token | undefined, word: string) => t?.kind === 'word' && t.value === word
const identifier = (t: Token | undefined) => t && ['word', 'identifier'].includes(t.kind)
function relation(ts: Token[], start: number): string | undefined {
  if (!identifier(ts[start])) return undefined
  return ts[start + 1]?.raw === '.' && identifier(ts[start + 2])
    ? `${ts[start].value}.${ts[start + 2].value}` : `public.${ts[start].value}`
}
export function functions(sql: string) {
  return statements(sql).flatMap(ts => {
    let i = 1
    if (!is(ts[0], 'create')) return []
    if (is(ts[i], 'or') && is(ts[i + 1], 'replace')) i += 2
    if (!is(ts[i], 'function') && !is(ts[i], 'procedure')) return []
    const name = relation(ts, i + 1)
    const as = ts.findIndex((t, index) => index > i && is(t, 'as') && ['body', 'string'].includes(ts[index + 1]?.kind))
    if (!name || as < 0) throw new Error('Unrecognized function definition')
    const args = ts.findIndex((t, index) => index > i && t.raw === '(')
    let endArgs = args + 1, depth = 1
    for (; endArgs < ts.length && depth; endArgs++) {
      if (ts[endArgs].raw === '(') depth++
      if (ts[endArgs].raw === ')') depth--
    }
    if (args < 0 || depth) throw new Error('Unrecognized function signature')
    const headerTokens = ts.filter((_, index) => index >= endArgs && index !== as && index !== as + 1)
    return [{ name, header: headerTokens.map(t => t.raw).join(' '), headerTokens, body: stripComments(ts[as + 1].value) }]
  })
}
export function unsafeDefiner(fn: ReturnType<typeof functions>[number]) {
  const ts = fn.headerTokens
  if (!ts.some((t, i) => is(t, 'security') && is(ts[i + 1], 'definer'))) return false
  const paths = ts.flatMap((t, i) => is(t, 'set') && ts[i + 1]?.value === 'search_path' ? [i] : [])
  return paths.length !== 1 || paths.some(i =>
    !(ts[i + 2]?.raw === '=' || is(ts[i + 2], 'to')) ||
    ts[i + 3]?.kind !== 'string' || ts[i + 3]?.value !== '' || ts[i + 4]?.raw === ',')
}
function tableDDL(sql: string, operation: 'create' | 'alter') {
  return statements(sql).flatMap(ts => {
    if (!is(ts[0], operation)) return []
    let i = 1
    if (operation === 'create' && is(ts[i], 'unlogged')) i++
    if (!is(ts[i++], 'table')) return []
    if (is(ts[i], 'only')) i++
    if (is(ts[i], 'if') && is(ts[i + 1], 'not') && is(ts[i + 2], 'exists')) i += 3
    if (is(ts[i], 'if') && is(ts[i + 1], 'exists')) i += 2
    const name = relation(ts, i)
    return name ? [{ name, command: ts.slice(i + (ts[i + 1]?.raw === '.' ? 3 : 1)).map(t => t.value).join(' ') }] : []
  })
}
export const createdTables = (sql: string) => tableDDL(sql, 'create').map(t => t.name).filter(name => name.startsWith('public.'))
export function rlsTables(sql: string) {
  const enabled = new Set(tableDDL(sql, 'alter').filter(t => t.name.startsWith('public.') && /^enable row level security\b/.test(t.command)).map(t => t.name.slice('public.'.length)))
  // Recognize only bounded DO loops; a function/string containing DDL is not execution.
  for (const ts of statements(sql).filter(ts => is(ts[0], 'do'))) {
    for (const token of ts.filter(t => t.kind === 'body')) {
      const body = tokens(token.value).filter(t => !['comment', 'space'].includes(t.kind))
      for (let i = 0; i < body.length; i++) {
        if (!is(body[i], 'foreach') || !identifier(body[i + 1]) ||
            !is(body[i + 2], 'in') || !is(body[i + 3], 'array') || !is(body[i + 4], 'array') || body[i + 5]?.raw !== '[') continue
        const end = body.findIndex((t, index) => index > i + 5 && t.raw === ']')
        if (end < 0 || !is(body[end + 1], 'loop')) continue
        const names = body.slice(i + 6, end)
        if (names.some(t => t.kind !== 'string' && t.raw !== ',')) continue
        for (let j = end + 2; j < body.length && !is(body[j], 'end'); j++) {
          if (is(body[j], 'execute') && is(body[j + 1], 'format') && body[j + 2]?.raw === '(' &&
              body[j + 3]?.kind === 'string' && /^alter table public\.%I enable row level security$/i.test(body[j + 3].value) &&
              body[j + 4]?.raw === ',' && body[j + 5]?.value === body[i + 1].value && body[j + 6]?.raw === ')') {
            for (const name of names.filter(t => t.kind === 'string')) enabled.add(name.value)
          }
        }
      }
    }
  }
  return enabled
}
export const disabledRls = (sql: string) => tableDDL(sql, 'alter').filter(t => /^disable row level security\b/.test(t.command)).map(t => t.name)
type Grant = { text: string; privileges: string[]; target: string; roles: string[] }
export function dangerousGrants(sql: string): Grant[] {
  return statements(sql).flatMap(ts => {
    // Also inspect executable statements inside DO blocks.
    if (is(ts[0], 'do')) return ts.filter(t => t.kind === 'body').flatMap(t => {
      const body = statements(t.value)
      return body.flatMap(inner => {
        const grant = inner.findIndex(t => is(t, 'grant'))
        const direct = grant < 0 ? [] : dangerousGrants(inner.slice(grant).map(t => t.raw).join(' '))
        const dynamic = inner.flatMap((t, i) => t.kind === 'string' &&
          (is(inner[i - 1], 'execute') || (inner[i - 1]?.raw === '(' && is(inner[i - 2], 'format') && is(inner[i - 3], 'execute')))
          ? dangerousGrants(t.value) : [])
        return [...direct, ...dynamic]
      })
    })
    if (!is(ts[0], 'grant') && !(is(ts[0], 'alter') && is(ts[1], 'default'))) return []
    const grant = ts.findIndex(t => is(t, 'grant'))
    const on = ts.findIndex((t, i) => i > grant && is(t, 'on'))
    const to = ts.findIndex((t, i) => i > grant && is(t, 'to'))
    if (grant < 0 || to < 0) return []
    const roles = ts.slice(to + 1).filter(identifier).map(t => t.value)
    if (!roles.some(role => role === 'public' || role === 'anon')) return []
    return [{ text: ts.map(t => t.raw).join(' '), privileges: ts.slice(grant + 1, on < 0 ? to : on).map(t => t.value), target: on < 0 ? '' : ts.slice(on + 1, to).map(t => t.raw).join(' '), roles }]
  })
}

// ALTER can remove a CREATE-time guard without introducing a new function body.
export function unsafeFunctionChanges(sql: string) {
  return statements(sql).filter(ts => is(ts[0], 'alter') && (is(ts[1], 'function') || is(ts[1], 'procedure')) &&
    ts.some((t, i) =>
      (is(t, 'reset') && (ts[i + 1]?.value === 'search_path' || is(ts[i + 1], 'all'))) ||
      (is(t, 'set') && ts[i + 1]?.value === 'search_path' &&
        (!(ts[i + 2]?.raw === '=' || is(ts[i + 2], 'to')) || ts[i + 3]?.kind !== 'string' || ts[i + 3]?.value !== '' || ts[i + 4]?.raw === ',')) ||
      (is(t, 'security') && is(ts[i + 1], 'definer')))).map(ts => ts.map(t => t.raw).join(' '))
}
