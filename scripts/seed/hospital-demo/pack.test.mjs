// Integrity of the hospital demo pack: the loader's lifecycle can run (authors may write in the article's
// department, approvers differ from authors and sit in a confidential article's audience), every eval gold
// exists, the audience model matches the eval's intent, and nothing looks like patient data.
import assert from "node:assert/strict"
import { mkdtempSync, readFileSync, rmSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import test from "node:test"
import { canRead, guardPort, loadAccounts, packDir, readPack, stableId } from "./lib.mjs"

const { org, articles } = readPack()
const evalSet = JSON.parse(readFileSync(join(packDir, "eval.json"), "utf8"))
const staff = new Map(org.staff.map((s) => [s.key, s]))
const depts = new Set(org.departments.map((d) => d.code))
const branches = new Set(org.branches.map((b) => b.code))
const read = canRead(articles)

test("pack size and mix", () => {
  const published = articles.filter((a) => a.status === "published")
  assert.ok(published.length >= 110, `published ${published.length}`)
  assert.ok(published.filter((a) => a.conf === "internal").length >= 18)
  assert.ok(published.filter((a) => a.conf === "confidential").length >= 8)
  assert.ok(articles.some((a) => a.status === "draft") && articles.some((a) => a.status === "archived"))
  assert.ok(org.staff.length >= 40 && org.branches.length >= 4 && depts.size >= 19)
})

test("codes and titles are unique (the loader keys on codes, the eval on titles)", () => {
  assert.equal(new Set(articles.map((a) => a.code)).size, articles.length)
  assert.equal(new Set(articles.map((a) => a.title)).size, articles.length)
})

test("every article can go through the lifecycle", () => {
  for (const a of articles) {
    const author = staff.get(a.author), approver = staff.get(a.approver)
    assert.ok(depts.has(a.dept), `${a.code} department ${a.dept}`)
    assert.ok(author?.roles.includes("knowledge_author") && author.author_departments.includes(a.dept), `${a.code}: ${a.author} may not write in ${a.dept}`)
    assert.ok(approver && (approver.roles.includes("knowledge_approver") || ["owner", "admin"].includes(approver.role)), `${a.code}: ${a.approver} may not publish`)
    assert.notEqual(a.author, a.approver, a.code)
    for (const d of a.aud.departments || []) assert.ok(depts.has(d), `${a.code} audience department ${d}`)
    for (const b of a.aud.branches || []) assert.ok(branches.has(b), `${a.code} audience branch ${b}`)
    const restricted = (a.aud.departments || []).length + (a.aud.branches || []).length + (a.aud.roles || []).length
    if (a.conf === "general") assert.equal(restricted, 0, `${a.code}: a general article targets everyone`)
    else assert.ok(restricted > 0, `${a.code}: ${a.conf} needs an explicit audience`)
    // After publishing, only the audience may act on a confidential article, so a re-run's unpublish needs the approver in it.
    if (a.conf === "confidential") assert.ok(read(approver, a.code), `${a.code}: approver ${a.approver} is outside the audience`)
  }
})

test("no patient data: no HN, national id or phone-number shapes in any article", () => {
  for (const a of articles) {
    const text = a.title + " " + a.body
    assert.doesNotMatch(text, /\b\d{13}\b|\bHN\s*\d|\b0\d{1,2}-?\d{3}-?\d{4}\b/, a.code)
    assert.doesNotMatch(text, /DGH|Parkside|พาร์คไซด์|เมืองตัวอย่าง/i, a.code)
  }
})

test("eval golds exist and the audience model separates the askers", () => {
  const codes = new Set(articles.map((a) => a.code))
  assert.ok(evalSet.cases.length >= 60)
  assert.equal(evalSet.cases.filter((c) => c.type === "outside").length, 10)
  for (const c of evalSet.cases) for (const code of [...(c.expect.cite || []), ...(c.expect.hop || [])]) assert.ok(codes.has(code), `${c.id} ${code}`)
  const [hr, nurse, employee] = ["hrdirector", "nurseb1", "employee"].map((k) => staff.get(k))
  assert.ok(read(hr, "HR-C01") && !read(nurse, "HR-C01") && !read(employee, "HR-C01"))
  assert.ok(read(nurse, "CL-001") && !read(employee, "CL-001"))
  assert.ok(read(employee, "BR3-003") && !read(nurse, "BR3-003") && read(nurse, "BR1-003"))
  assert.ok(!read(employee, "HR-020"), "drafts are never readable")
})

test("stable ids match Postgres md5(text)::uuid layout", () => {
  assert.match(stableId("a", "b"), /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/)
  assert.equal(stableId("x"), "9dd4e461-268c-8034-f5c8-564e155c67a6")
})

test("a new seed password always passes the kernel's signup rule (upper, lower, digit, symbol)", () => {
  const dir = mkdtempSync(join(tmpdir(), "hdg-accounts-"))
  try {
    for (let i = 0; i < 200; i++) {
      const { password } = loadAccounts(join(dir, `a${i}.json`), { staff: [], email_domain: "example.test" })
      for (const cls of [/[A-Z]/, /[a-z]/, /[0-9]/, /[^A-Za-z0-9]/]) assert.match(password, cls)
    }
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})

// The discharge steps and their escalations, read from the workflow template itself, so a new role there fails here too.
test("every discharge role has a bound holder at สาขา 1, and สาขา 2 has one ward nurse", async () => {
  const sql = readFileSync(new URL("../../../db/migrations/20261231100516_workflow_engine.sql", import.meta.url), "utf8")
  const steps = JSON.parse(sql.match(/\('discharge',[^{]*'(\{.*?\})'::jsonb/s)[1]).steps
  const roles = new Set(steps.flatMap((s) => [s.role, s.escalate_role]).filter(Boolean))
  assert.ok(roles.size >= 9, [...roles].join())
  const { orgLayer } = await import("./org-layer.mjs")
  const orgId = "00000000-0000-4000-8000-000000000001"
  const accounts = { password: "x", accounts: Object.fromEntries(org.staff.map((s) => [s.key, { totp: "x" }])) }
  // An existing workspace gets no fixture-only account, so those do not count as holders.
  const { staff: seeded, userId, text } = await orgLayer(async () => "{}", { org, orgId, accounts })
  const holders = (role, site) => seeded.filter((s) => s.roles.includes(role) &&
    text.includes(`values ('${orgId}', '${userId[s.key]}', '${role}', array['${site}']::text[]`))
  for (const role of roles) assert.ok(holders(role, "00001").length, `nobody holds ${role} at 00001`)
  assert.deepEqual(holders("ward_nurse", "00002").map((s) => s.key), ["wardnurseb2"])
  assert.ok(readFileSync(new URL("../../../obserp/cmd/obserpd/fixture_hospital_org.json", import.meta.url))
    .equals(readFileSync(join(packDir, "org.json"))), "the kernel's copy of org.json has drifted")
})

// Either of the two edits a workflow; the KB admin, who does not hold the IT role, publishes it.
test("the IT and AI team can edit a workflow, and someone else publishes it", async () => {
  const team = ["itmanager", "helpdesk"].map((k) => staff.get(k))
  for (const s of team) assert.ok(s.dept === "IT" && s.role === "member" && s.roles.includes("technology_ops"), s.key)
  assert.deepEqual([staff.get("kbadmin").role, staff.get("kbadmin").roles], ["admin", []])
  const { orgLayer } = await import("./org-layer.mjs")
  const orgId = "00000000-0000-4000-8000-000000000001"
  const accounts = { password: "x", accounts: Object.fromEntries(org.staff.map((s) => [s.key, { totp: "x" }])) }
  const { userId, text } = await orgLayer(async () => "{}", { org, orgId, accounts })
  for (const s of team) assert.ok(text.includes(`values ('${orgId}', '${userId[s.key]}', 'technology_ops', array['00000']::text[]`), s.key)
})

test("everyone has an approver who is someone else, and the loader sets them all", async () => {
  for (const s of org.staff) assert.ok(staff.has(s.approver) && s.approver !== s.key, `${s.key}: ${s.approver}`)
  assert.deepEqual(["nurseb1", "pharmacistb1", "billingb1", "claimsb1", "cashierb1", "wardheadb1", "pharmb1", "finleadb1"].map((k) => staff.get(k).approver),
    ["wardheadb1", "pharmb1", "finleadb1", "finleadb1", "finleadb1", "owner", "owner", "owner"])
  const { orgLayer } = await import("./org-layer.mjs")
  const orgId = "00000000-0000-4000-8000-000000000001"
  const accounts = { password: "x", accounts: Object.fromEntries(org.staff.map((s) => [s.key, { totp: "x" }])) }
  for (const signup of [true, false]) {
    const { staff: seeded, userId, text } = await orgLayer(async () => "{}", { org, orgId, accounts, signup })
    assert.equal((text.match(/hr_set_leave_allowance\(/g) ?? []).length, seeded.length)
    assert.ok(text.includes(`select '${userId.nurseb1}'::uuid as employee, '${userId.wardheadb1}'::uuid as approver`))
    // Nobody chooses their own approver: the line before the KB admin's acts as the workspace owner.
    const lines = text.split("\n")
    assert.ok(lines[lines.findIndex((l) => l.includes(`from (select '${userId.kbadmin}'::uuid as employee`)) - 2].includes("role = 'owner'"))
  }
})

test("everyone has made-up leave days, set by someone else, and there are other kinds of leave", async () => {
  for (const s of org.staff) assert.ok(Number.isInteger(s.leave_days) && s.leave_days > 0, s.key)
  assert.deepEqual(org.leave_types.map((t) => t.name), ["ลาป่วย", "ลากิจ"])
  const { orgLayer } = await import("./org-layer.mjs")
  const orgId = "00000000-0000-4000-8000-000000000001"
  const accounts = { password: "x", accounts: Object.fromEntries(org.staff.map((s) => [s.key, { totp: "x" }])) }
  for (const signup of [true, false]) {
    const { staff: seeded, userId, text } = await orgLayer(async () => "{}", { org, orgId, accounts, signup })
    assert.equal((text.match(/hr_set_leave_quota\(/g) ?? []).length, seeded.length)
    assert.equal((text.match(/hr_set_leave_type\(/g) ?? []).length, org.leave_types.length)
    // The line before the KB admin's own days acts as the workspace owner, the line after as the KB admin again.
    const lines = text.split("\n")
    const own = lines.findIndex((l) => l.includes("hr_set_leave_quota(") && l.includes(`select '${userId.kbadmin}'::uuid as employee`))
    assert.ok(lines[own - 1].includes("role = 'owner'") && lines[own + 2].includes(`'${userId.kbadmin}'`))
  }
})

// /hr and /org-chart read what the org layer writes: an HR record (Thai department and position) for every staff
// member, and every other seat in a department reporting to its head seat.
test("org layer writes HR records and reporting lines", async () => {
  const { orgLayer } = await import("./org-layer.mjs")
  const orgId = "00000000-0000-4000-8000-000000000001"
  const accounts = { password: "x", accounts: Object.fromEntries(org.staff.map((s) => [s.key, { totp: "x" }])) }
  const { staff: seeded, text } = await orgLayer(async () => "{}", { org, orgId, accounts, signup: true })
  const records = text.match(/insert into public\.hr_employee_records/g) ?? []
  assert.equal(records.length, seeded.length)
  for (const d of org.departments) assert.ok(text.includes(`'${d.name_th}'`), d.code)
  assert.equal((text.match(/update public\.org_positions set reports_to = '/g) ?? []).length, org.departments.length)
  // The ER head nurse is seated, so the ER's seats report to her seat, not the vacant one.
  const erHead = stableId(orgId, "hospital-demo", "seat", org.staff.find((s) => s.dept === "ER" && s.position === "ER Head Nurse").key)
  assert.ok(text.includes(`set reports_to = '${erHead}' where org_id`))
})

test("QA loaders refuse former demonstration services", () => {
  for (const port of [3210, 3447, 10000, 54331, 54339, "054339"]) {
    assert.throws(() => guardPort(port, "fixture"))
  }
})
