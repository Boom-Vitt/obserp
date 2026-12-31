// Plumbing for the demo seed loader (load.mjs) and its parts: the part context, SQL parameter binding and
// part ordering. Sign-in, psql and the port guard come from the hospital pack, which this builds on.
import { readdirSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath, pathToFileURL } from "node:url"
import { emailOf, signIn, sqlLit, stableId } from "../hospital-demo/lib.mjs"
import { claims } from "../hospital-demo/org-layer.mjs"

export const partsDir = join(dirname(fileURLToPath(import.meta.url)), "parts")

// $1..$n become SQL literals: strings quoted, numbers and booleans as is, objects and arrays as JSON text
// (read a list with jsonb_array_elements_text($n::jsonb)).
export function bind(text, params = []) {
  return text.replace(/\$(\d+)\b/g, (_, n) => {
    if (Number(n) < 1 || Number(n) > params.length) throw new Error(`sql: no value for $${n}`)
    const v = params[n - 1]
    if (v === null || v === undefined) return "null"
    if (typeof v === "number" || typeof v === "bigint" || typeof v === "boolean") return String(v)
    return sqlLit(typeof v === "string" ? v : JSON.stringify(v))
  })
}

// Every parts/*.mjs exports seed(ctx); `after` names parts it needs first. org runs before everything else.
export async function loadParts(dir = partsDir) {
  const parts = []
  for (const file of readdirSync(dir).filter((f) => f.endsWith(".mjs")).sort()) {
    const mod = await import(pathToFileURL(join(dir, file)).href)
    if (typeof mod.seed !== "function") throw new Error(`${file}: no seed(ctx) export`)
    parts.push({ name: file.slice(0, -4), seed: mod.seed, after: mod.after || [] })
  }
  return orderParts(parts)
}

export function orderParts(parts) {
  const byName = new Map(parts.map((p) => [p.name, p]))
  const done = new Set(), out = [], visiting = new Set()
  const visit = (p) => {
    if (done.has(p.name)) return
    if (visiting.has(p.name)) throw new Error(`parts: dependency cycle at ${p.name}`)
    visiting.add(p.name)
    const deps = [...p.after, ...(p.name === "org" ? [] : ["org"])]
    for (const d of deps) {
      if (!byName.has(d)) { if (d === "org") continue; throw new Error(`${p.name}: unknown part ${d} in after`) }
      visit(byName.get(d))
    }
    visiting.delete(p.name)
    done.add(p.name)
    out.push(p)
  }
  for (const p of [...parts].sort((a, b) => a.name.localeCompare(b.name))) visit(p)
  return out
}

// The context every part receives. api signs in once, on first use, as the hospital pack's KB admin
// (workspace admin): the demo owner's own password is never read. The hospital pack's account secrets are read
// on first use too (ctx.accounts or api), so a part that needs none runs without the secrets file.
export function makeContext({ run, origin, orgSlug, orgId, branches, org, readAccounts, dataDir }) {
  const sql = (text, params) => run(bind(text, params))
  let admin, accounts
  const loadAccounts = () => (accounts ??= readAccounts())
  return {
    orgSlug, orgId, branches, org, dataDir, sql, claims,
    get accounts() { return loadAccounts() },
    json: async (text, params) => { const out = await sql(text, params); return out ? JSON.parse(out) : null },
    api: async (method, path, body) => (await (admin ??= signIn(origin, emailOf(org, "kbadmin"), loadAccounts().password, loadAccounts().accounts.kbadmin.totp))).must(method, path, body),
    id: (...parts) => stableId(orgId, "demo-all", ...parts),
    people: {},
    log: () => {},
  }
}

// Seed people by key: the hospital pack's staff, the workspace owner and the QA employee.
export async function findPeople(ctx) {
  const emails = Object.fromEntries(ctx.org.staff.map((s) => [emailOf(ctx.org, s.key).toLowerCase(), s.key]))
  emails[qaEmail(ctx.org).toLowerCase()] = "qa"
  const rows = await ctx.json(`select coalesce(json_agg(json_build_object('email', lower(u.email), 'id', u.id, 'role', m.role)), '[]')
    from public.memberships m join auth.users u on u.id = m.user_id where m.org_id = $1`, [ctx.orgId])
  const people = {}
  for (const r of rows) if (emails[r.email]) people[emails[r.email]] = r.id
  people.owner = (await ctx.json(`select to_json(user_id) from public.memberships where org_id = $1 and role = 'owner' order by created_at, user_id limit 1`, [ctx.orgId])) ?? people.owner
  return people
}

export const qaEmail = (org) => `qa-employee@${org.email_domain}`
