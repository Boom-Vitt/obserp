import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { readFileSync, realpathSync } from "node:fs"
import { randomUUID } from "node:crypto"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()), "Use this worktree's disposable test stack")
assert.ok(Number.isInteger(isolation.db) && isolation.db >= 55000 && isolation.db < 60000)
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", process.env.PGUSER || "postgres", "-d", "postgres"]
const sql = input => execFileSync(psql, args, { input, encoding: "utf8" }).trim()
assert.equal(sql("show port"), String(isolation.db))
const org = randomUUID(), owner = randomUUID(), full = randomUUID(), bare = randomUUID()
const actor = `select set_config('request.jwt.claim.sub','${owner}',true);select set_config('request.jwt.claims','{"role":"authenticated","sub":"${owner}","aal":"aal2"}',true);set local role authenticated;`
const groups = ["00000", "00001"].flatMap(branch => ["INV", "TX", "ABB"].map(type => ({ branch, type, drafts: Array.from({ length: 5 }, () => randomUUID()) })))
const invalid = Array.from({ length: 4 }, () => randomUUID())
const rolledBack = randomUUID()
sql(`begin;
  insert into auth.users(id) values('${owner}');
  insert into public.organizations(id,name,slug) values('${org}','Synthetic branch concurrency','branch-race-${org}');
  insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner');
  insert into public.clients(id,org_id,name,billing_address) values('${full}','${org}','Synthetic full buyer','Synthetic address'),('${bare}','${org}','Synthetic bare buyer',null);
  ${actor}
  select public.update_tax_business_profile('${org}','Synthetic seller','Synthetic seller address','1111111111119',true,700,true,'HQ');
  select public.save_org_branch('${org}','00000','Head office',null,null,true);
  select public.save_org_branch('${org}','00001','Synthetic branch',null,null,true);
  select public.set_branch_abb_eligibility('${org}','00000',true);
  select public.set_branch_abb_eligibility('${org}','00001',true);
  reset role;
  ${[...groups.flatMap(g => g.drafts), ...invalid, rolledBack].map(id => `insert into public.invoices(id,org_id,client_id,number,prices_include_vat) values('${id}','${org}','${invalid.includes(id) ? bare : full}','DRAFT-${id}',true);
  insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang,tax_rate_bps) values('${org}','${id}','Synthetic line',10000,700);`).join("\n")}
commit;`)
const versions = Object.fromEntries(sql(`select id||' '||version from public.invoices where org_id='${org}'`).split("\n").map(line => line.split(" ")))
const issue = (id, type, branch, key = randomUUID()) => type === "INV" ? `select public.issue_invoice('${org}','${id}',${versions[id]},'${key}','${branch}',null)` : `select public.issue_tax_invoice('${org}','${id}',${versions[id]},'${key}','${type}','${branch}')`
const session = (command, end = "commit", name = "branch-race") => new Promise((resolve, reject) => {
  const child = spawn(psql, args)
  let out = ""
  child.stdout.on("data", data => { out += data }); child.stderr.on("data", data => { out += data })
  child.on("error", reject)
  child.on("close", code => resolve({ code, out }))
  child.stdin.end(`begin;set local statement_timeout='15s';set local application_name='${name}';${actor}${command};${end};`)
})
const winner = spawn(psql, args)
const ready = new Promise((resolve, reject) => {
  let output = ""
  winner.stdout.on("data", chunk => { output += chunk; if (output.includes("COUNTER_READY")) resolve() })
  winner.on("error", reject)
  winner.on("close", code => reject(new Error(`Counter holder exited early (${code})`)))
})
const finished = new Promise((resolve, reject) => { winner.on("error", reject); winner.on("close", code => code === 0 ? resolve() : reject(new Error(`Counter holder failed (${code})`))) })
winner.stdin.write(`begin;${actor}${issue(rolledBack, "TX", "00000")};select 'COUNTER_READY';\n`)
try {
  await ready
  const key = randomUUID()
  const jobs = groups.flatMap(g => g.drafts.map((id, index) => session(issue(id, g.type, g.branch, g === groups[0] && index === 0 ? key : randomUUID()))))
  jobs.push(session(issue(groups[0].drafts[0], groups[0].type, "00000", key)))
  jobs.push(...invalid.map(id => session(issue(id, "TX", "00000"))))
  let blocked = false
  for (let attempt = 0; attempt < 100; attempt++) {
    if (sql("select exists(select 1 from pg_stat_activity where application_name='branch-race' and wait_event_type='Lock')") === "t") { blocked = true; break }
    await new Promise(resolve => setTimeout(resolve, 50))
  }
  assert.ok(blocked, "Competing issuance must actually overlap on a held counter lock")
  winner.stdin.end("rollback;\n")
  await finished
  const results = await Promise.all(jobs)
  const refused = results.filter(r => r.code !== 0)
  assert.equal(refused.length, invalid.length, JSON.stringify(refused))
  for (const r of refused) assert.match(r.out, /Buyer address required/)
  const yr = sql("select extract(year from (now() at time zone 'Asia/Bangkok'))::integer")
  const expected = groups.flatMap(g => g.drafts.map((_, index) => `${g.type}-${g.branch}-${yr}-${String(index + 1).padStart(6, "0")}`)).sort()
  assert.deepEqual(sql(`select number from public.invoice_snapshots where org_id='${org}' order by number`).split("\n"), expected)
  assert.equal(sql(`select count(*) from public.invoice_snapshots where invoice_id='${rolledBack}'`), "0")
  const walkIns = await Promise.all(Array.from({ length: 4 }, () => session(`select public.ensure_pos_walk_in_client('${org}')`, "commit", "walk-in-race")))
  assert.ok(walkIns.every(result => result.code === 0), JSON.stringify(walkIns))
  assert.equal(new Set(walkIns.map(result => result.out.trim().split("\n").at(-1))).size, 1)
  assert.equal(sql(`select count(*) from public.clients where org_id='${org}' and source='POS'`), "1")
  sql(`begin;${actor}select public.save_tax_invoice_template('${org}','{"branch_code":""}');commit;`)
  const profileHolder = spawn(psql, args)
  let profileOutput = ""
  profileHolder.stdout.on("data", chunk => { profileOutput += chunk })
  profileHolder.stderr.on("data", chunk => { profileOutput += chunk })
  const profileFinished = new Promise((resolve, reject) => { profileHolder.on("error", reject); profileHolder.on("close", code => resolve(code)) })
  const profileReady = new Promise((resolve, reject) => {
    profileHolder.stdout.on("data", () => { if (profileOutput.includes("PROFILE_READY")) resolve() })
    profileHolder.on("error", reject)
    profileHolder.on("close", code => reject(new Error(`Profile holder exited early (${code}): ${profileOutput}`)))
  })
  profileHolder.stdin.write(`begin;select 1 from public.org_settings where org_id='${org}' for share;${actor}select 'PROFILE_READY';\n`)
  try {
    await profileReady
    const update = session(`select public.save_org_branch('${org}','00000','Changed head office',null,null,true)`, "commit", "branch-save-race")
    let waiting = false
    for (let attempt = 0; attempt < 100; attempt++) {
      if (sql("select exists(select 1 from pg_stat_activity where application_name='branch-save-race' and wait_event_type='Lock')") === "t") { waiting = true; break }
      await new Promise(resolve => setTimeout(resolve, 50))
    }
    assert.ok(waiting, "Branch save must overlap a held seller-profile lock")
    profileHolder.stdin.end(`${issue(rolledBack, "TX", "00000")};commit;\n`)
    assert.equal(await profileFinished, 0, `Issuance and branch saving must not deadlock: ${profileOutput}`)
    const updated = await update
    assert.equal(updated.code, 0, updated.out)
    assert.equal(sql(`select snapshot->'seller'->>'branchLabel' from public.invoice_snapshots where invoice_id='${rolledBack}'`), "Head office")
  } finally {
    profileHolder.stdin.end("rollback;\n")
    await profileFinished.catch(() => {})
  }
  console.log("PASS two branches × INV/TX/ABB: consecutive committed numbers, overlapping counter locks, rollback, refusals, retry and concurrent walk-in creation")
  console.log("PASS concurrent branch save and explicit-branch issuance with a blank default avoid deadlocks and freeze the issued metadata")
} finally {
  winner.stdin.end("rollback;\n")
  await finished.catch(() => {})
  sql(`begin;delete from public.organizations where id='${org}';delete from auth.users where id='${owner}';commit;`)
  assert.equal(sql(`select count(*) from public.organizations where id='${org}'`), "0")
  assert.equal(sql(`select count(*) from auth.users where id='${owner}'`), "0")
}
