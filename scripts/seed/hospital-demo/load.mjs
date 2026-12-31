#!/usr/bin/env node
// Loads the hospital demo pack into a running obserp daemon. Idempotent: a re-run updates what changed
// and never duplicates. See README.md.
//
//   node scripts/seed/hospital-demo/load.mjs --origin http://127.0.0.1:<port> --pg-port <port> --data <OBSERP_DATA>
//        [--signup | --org-slug <slug>] [--accounts <file>] [--psql <bin>] [--wait-index <seconds>] [--expect-vectors]
//
// Organisation layer (accounts, departments, seats, branches, role bindings): the kernel has no member or
// org-chart API for these, so they are written with the database admin role in one transaction. Every
// knowledge-base write goes through /api/v2/kb/manage as the seed author, a different approver and the KB admin.
import { parseArgs } from "node:util"
import { readFileSync } from "node:fs"
import { setTimeout as delay } from "node:timers/promises"
import { Session, codeTag, emailOf, footer, guardPort, loadAccounts, psqlRunner, saveAccounts, readPack, signIn, sqlArr, sqlJSON, sqlLit, totpCode } from "./lib.mjs"
import { orgLayer } from "./org-layer.mjs"

const { values: flags } = parseArgs({ options: {
  origin: { type: "string" }, "pg-port": { type: "string" }, data: { type: "string" },
  signup: { type: "boolean", default: false }, "org-slug": { type: "string" },
  accounts: { type: "string" }, psql: { type: "string", default: "/Applications/obserp.app/Contents/Resources/bundle/postgres/bin/psql" },
  "wait-index": { type: "string", default: "900" }, "expect-vectors": { type: "boolean", default: false }, "dry-run": { type: "boolean", default: false },
} })
if (!flags.origin || !flags["pg-port"] || !flags.data || (!flags.signup && !flags["org-slug"])) {
  console.error("usage: load.mjs --origin <url> --pg-port <port> --data <OBSERP_DATA> (--signup | --org-slug <slug>)")
  process.exit(2)
}
const origin = new URL(flags.origin).origin
if (new URL(origin).hostname !== "127.0.0.1" || !new URL(origin).port) throw new Error("isolated loopback fixture required")
guardPort(new URL(origin).port, "origin")
guardPort(flags["pg-port"], "database")
const sql = psqlRunner({ psql: flags.psql, port: flags["pg-port"], password: readFileSync(flags.data + ".secrets/admin.password", "utf8").trim() })
const { org, articles } = readPack()
const accountsFile = flags.accounts || flags.data + ".hospital-demo-accounts.json"
const accounts = loadAccounts(accountsFile, org)
const log = (...a) => console.log("[hospital-demo]", ...a)

// 1. The workspace: an existing one by slug, or (fixture) the first owner signs up through the app.
let orgId
if (flags.signup) {
  const owner = accounts.accounts.owner
  orgId = await sqlJSON(sql, `select to_json(m.org_id) from public.memberships m join auth.users u on u.id = m.user_id
    where lower(u.email) = lower(${sqlLit(owner.email)}) and m.role = 'owner' limit 1`)
  if (!orgId) {
    const s = new Session(origin, owner.email)
    const r = await s.call("POST", "/api/auth/signup", { email: owner.email, password: accounts.password, org_name: org.group.name, segment: "clinic" })
    if (r.status !== 403 || r.json?.error !== "mfa_required") throw new Error(`signup: HTTP ${r.status} ${JSON.stringify(r.json)}`)
    owner.totp = r.json.setup_key
    saveAccounts(accountsFile, accounts)
    const e = await s.call("POST", "/api/auth/mfa/totp/enroll", { code: totpCode(owner.totp) })
    if (e.status !== 200) throw new Error(`owner TOTP enrolment: HTTP ${e.status} ${JSON.stringify(e.json)}`)
    orgId = await sqlJSON(sql, `select to_json(m.org_id) from public.memberships m join auth.users u on u.id = m.user_id
      where lower(u.email) = lower(${sqlLit(owner.email)}) and m.role = 'owner' limit 1`)
    log("signed up the first owner; workspace", orgId)
  }
} else {
  orgId = await sqlJSON(sql, `select to_json(id) from public.organizations where slug = ${sqlLit(flags["org-slug"])}`)
  if (!orgId) throw new Error("no workspace with slug " + flags["org-slug"])
}

// 2. Organisation layer, one transaction (org-layer.mjs, shared with scripts/seed/demo-all).
const { staff, userId, deptId, text: orgText } = await orgLayer(sql, { org, orgId, accounts, signup: flags.signup })
if (flags["dry-run"]) { console.log(orgText); process.exit(0) }
await sql(orgText)
log(`organisation layer: ${org.branches.length} branches, ${org.departments.length} departments, ${staff.length} staff in workspace ${orgId}`)

// 3. Sign in the accounts the KB lifecycle needs.
const sessions = {}
const as = async (key) => (sessions[key] ??= await signIn(origin, emailOf(org, key), accounts.password, accounts.accounts[key].totp))
const admin = await as("kbadmin")
for (const s of staff.filter((x) => x.author_departments)) {
  await admin.must("PUT", `/api/v2/kb/manage/authors/${userId[s.key]}`, { department_ids: s.author_departments.map(deptId) })
}

// 4. Articles: compare with what the database holds, then save / submit / publish / archive through the API.
const existing = await sqlJSON(sql, `select coalesce(json_agg(json_build_object('id', id, 'tags', tags, 'status', status, 'title', title, 'body', body,
  'category', category, 'suggested_question', suggested_question, 'department_id', department_id, 'confidentiality', confidentiality,
  'audience_roles', audience_roles, 'audience_department_ids', audience_department_ids, 'audience_branch_codes', audience_branch_codes)), '[]')
  from public.kb_articles where org_id = ${sqlLit(orgId)} and tags && ${sqlArr(articles.map((a) => codeTag(a.code)))}`)
const byCode = new Map()
for (const row of existing) for (const t of row.tags) if (t.startsWith("HDG-")) byCode.set(t.slice(4), row)

const desired = (a) => ({
  title: a.title, body: a.body + footer(a.code), category: a.category, tags: [...a.tags, codeTag(a.code)], suggested_question: a.q || "",
  department_id: deptId(a.dept), confidentiality: a.conf,
  audience_roles: a.aud.roles || [], audience_department_ids: (a.aud.departments || []).map(deptId), audience_branch_codes: a.aud.branches || [],
})
const same = (row, want) => Object.entries(want).every(([k, v]) => JSON.stringify(Array.isArray(v) ? [...v].sort() : v ?? "") === JSON.stringify(Array.isArray(row[k]) ? [...row[k]].sort() : row[k] ?? ""))
const reason = "ปรับปรุงชุดข้อมูลสาธิตโรงพยาบาลสาธิต กรุ๊ป"
const counts = { created: 0, updated: 0, published: 0, archived: 0, unchanged: 0, skipped: 0 }

for (const a of articles) {
  const author = await as(a.author), approver = await as(a.approver)
  const want = desired(a)
  let row = byCode.get(a.code)
  const act = (who, action, body = {}) => who.must("POST", `/api/v2/kb/manage/articles/${row.id}/${action}`, body)
  if (!row) {
    row = await author.must("POST", "/api/v2/kb/manage/articles", want)
    counts.created++
  } else if (!same(row, want)) {
    if (row.status === "archived") { counts.skipped++; log(`${a.code}: archived articles cannot change; left as is`); continue }
    if (row.status === "published") row = await act(approver, "unpublish", { reason })
    if (row.status === "in_review") row = await act(approver, "send_back", { reason })
    row = await author.must("PUT", `/api/v2/kb/manage/articles/${row.id}`, want)
    counts.updated++
  } else if (row.status === a.status) { counts.unchanged++; continue }
  if (a.status === "draft") {
    if (row.status === "published") row = await act(approver, "unpublish", { reason })
    if (row.status === "in_review") row = await act(approver, "send_back", { reason })
    continue
  }
  if (row.status === "draft") row = await act(author, "submit", { reviewer_id: userId[a.approver] })
  if (row.status === "in_review") { row = await act(approver, "publish"); counts.published++ }
  if (a.status === "archived" && row.status !== "archived") { row = await act(approver, "archive", { reason: "ฉบับยกเลิก แทนที่ด้วยฉบับใหม่" }); counts.archived++ }
}
log("articles:", JSON.stringify(counts))

// 5. Wait for the background indexer: every published pack article has chunks (with vectors when an embedder
// is configured), and no draft or archived one has any.
const codes = (st) => articles.filter((a) => a.status === st).map((a) => codeTag(a.code))
const state = () => sqlJSON(sql, `select json_build_object(
  'published', (select count(*) from public.kb_articles a where a.org_id = ${sqlLit(orgId)} and a.status = 'published' and a.tags && ${sqlArr(codes("published"))}),
  'indexed', (select count(distinct a.id) from public.kb_articles a join public.knowledge_chunks c on c.source_kind = 'kb_article' and c.source_id = a.id
     where a.org_id = ${sqlLit(orgId)} and a.status = 'published' and a.tags && ${sqlArr(codes("published"))}),
  'vectors', (select count(distinct a.id) from public.kb_articles a join public.knowledge_chunks c on c.source_kind = 'kb_article' and c.source_id = a.id and c.embedding is not null
     where a.org_id = ${sqlLit(orgId)} and a.status = 'published' and a.tags && ${sqlArr(codes("published"))}),
  'unpublished_indexed', (select count(*) from public.knowledge_chunks c join public.kb_articles a on c.source_kind = 'kb_article' and c.source_id = a.id
     where a.org_id = ${sqlLit(orgId)} and a.status <> 'published'))`)
const deadline = Date.now() + Number(flags["wait-index"]) * 1000
let st = await state()
const vectorsDue = () => (flags["expect-vectors"] || st.vectors > 0) && st.vectors < st.published
while (Date.now() < deadline && (st.indexed < st.published || vectorsDue())) {
  await delay(5000)
  st = await state()
}
log("index:", JSON.stringify(st))
if (st.unpublished_indexed !== 0) throw new Error("a draft or archived article has chunks")
if (st.indexed < st.published) throw new Error(`only ${st.indexed}/${st.published} published articles were indexed in time`)
if (flags["expect-vectors"] && st.vectors < st.published) throw new Error(`only ${st.vectors}/${st.published} published articles have vectors`)
console.log(JSON.stringify({ org_id: orgId, ...counts, index: st }))
