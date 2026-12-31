import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { readFileSync, realpathSync } from "node:fs"
import { randomUUID } from "node:crypto"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", process.env.PGUSER || "postgres", "-d", "postgres"]
const sql = input => execFileSync(psql, args, { input, encoding: "utf8" }).trim()
assert.equal(sql("show port"), String(isolation.db))
const org = randomUUID(), owner = randomUUID(), buyer = randomUUID(), invoice = randomUUID(), cost = randomUUID()
const actor = `select set_config('request.jwt.claims','{"role":"authenticated","sub":"${owner}","aal":"aal2"}',true); set local role authenticated;`
const sessions = []
function session(command, name, hold = false) {
  const child = spawn(psql, args)
  let out = "", ready
  const locked = new Promise(resolve => { ready = resolve })
  const done = new Promise((resolve, reject) => {
    child.on("error", reject)
    child.stdout.on("data", data => { out += data; if (out.includes("TEST_READY")) ready(true) })
    child.stderr.on("data", data => { out += data })
    child.on("close", code => { ready(false); resolve({ code, out }) })
  })
  child.stdin.write(`begin; set local statement_timeout='12s'; set local application_name='${name}'; ${command}; select 'TEST_READY';\n`)
  if (!hold) child.stdin.end("commit;\n")
  const run = { child, locked, done }
  sessions.push(run)
  return run
}
async function waitForLock(name) {
  for (let attempt = 0; attempt < 120; attempt++) {
    if (sql(`select exists(select 1 from pg_stat_activity where application_name='${name}' and wait_event_type='Lock')`) === "t") return
    await new Promise(resolve => setTimeout(resolve, 25))
  }
  assert.fail(`${name} never overlapped on the held lock`)
}
try {
  sql(`begin;
    insert into auth.users(id) values('${owner}');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic document race','document-race-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner');
    insert into public.clients(id,org_id,name,billing_address) values('${buyer}','${org}','Synthetic buyer','Synthetic address');
    insert into public.costs(id,org_id,category,amount_satang,incurred_on,vendor) values('${cost}','${org}','other',10000,current_date,'Synthetic supplier');
    ${actor}
    select public.update_tax_business_profile('${org}','Synthetic seller','Synthetic address','1111111111119',true,700,true,'Head office');
    select public.save_org_branch('${org}','00000','Head office',null,null,true);
    select public.save_org_branch('${org}','00001','Synthetic branch',null,null,true);
    select public.set_branch_abb_eligibility('${org}','00000',true);
    reset role;
    insert into public.invoices(id,org_id,client_id,number,prices_include_vat) values('${invoice}','${org}','${buyer}','DRAFT-${invoice}',true);
    insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang,tax_rate_bps) values('${org}','${invoice}','Synthetic line',10700,700);
    ${actor}
    select public.issue_tax_invoice('${org}','${invoice}',(select version from public.invoices where id='${invoice}'),'${randomUUID()}','ABB','00000');
    commit;`)
  for (const kind of ["INV", "TX", "ABB", "QUO", "PO", "EXP", "CN", "GRN", "DO", "WHT50", "PAYRUN"]) {
    const allocate = branch => `select private.allocate_branch_document_number('${org}','${kind}',2097,'${branch}')`
    const holder = session(allocate("00000"), "series-holder", true)
    assert.ok(await holder.locked, JSON.stringify(await Promise.race([holder.done, Promise.resolve("Holder must reach its lock marker")])) )
    const jobs = ["00000", "00000", "00001", "00001"].map(branch => session(allocate(branch), "series-race"))
    await waitForLock("series-race")
    holder.child.stdin.end("rollback;\n")
    assert.equal((await holder.done).code, 0)
    for (const job of jobs) { const result = await job.done; assert.equal(result.code, 0, result.out) }
    assert.deepEqual(sql(`select kind||':'||value from public.document_counters where org_id='${org}' and year=2097 and kind like '${kind}-%' order by kind`).split("\n"), [`${kind}-00000:2`, `${kind}-00001:2`])
  }
  const snapshot = sql(`select issued_snapshot_id from public.invoices where id='${invoice}'`)
  const key = randomUUID()
  const replace = `${actor}select public.replace_abbreviated_tax_invoice('${org}','${invoice}','${snapshot}','${key}','Synthetic full buyer','Synthetic full address',true,null,null)`
  const holder = session(replace, "replacement-holder", true)
  assert.ok(await holder.locked, JSON.stringify(await Promise.race([holder.done, Promise.resolve("Holder must reach its lock marker")])) )
  const retries = [session(replace, "replacement-race"), session(replace, "replacement-race")]
  await waitForLock("replacement-race")
  holder.child.stdin.end("rollback;\n")
  assert.equal((await holder.done).code, 0)
  for (const job of retries) { const result = await job.done; assert.equal(result.code, 0, result.out) }
  assert.equal(sql(`select count(*) from public.invoice_tax_replacements where org_id='${org}'`), "1")
  assert.equal(sql(`select value from public.document_counters where org_id='${org}' and kind='TX-00000' and year=extract(year from now() at time zone 'Asia/Bangkok')`), "1")
  assert.equal(sql(`select count(*) from public.invoices where org_id='${org}'`), "1")

  const branchHolder = session(`select 1 from public.org_branches where org_id='${org}' and branch_code='00000' for update`, "eligibility-holder", true)
  assert.ok(await branchHolder.locked, "Branch holder failed before its lock marker")
  const withholding = session(`${actor}select public.record_purchase_withholding('${org}','${cost}',current_date,'pnd53','service_40_8',300)`, "withholding-branch-race")
  await waitForLock("withholding-branch-race")
  branchHolder.child.stdin.end(`${actor}select public.set_branch_abb_eligibility('${org}','00000',false);commit;\n`)
  const branchResult = await branchHolder.done
  assert.equal(branchResult.code, 0, branchResult.out)
  const whtResult = await withholding.done
  assert.equal(whtResult.code, 0, whtResult.out)
  console.log("PASS all 11 series: two independent branches, overlapping allocation, rollback without gaps")
  console.log("PASS concurrent full replacement retries: one TX document, one sale, no consumed rollback number")
  console.log("PASS eligibility changes and purchase withholding avoid branch/organization lock inversion")
} finally {
  for (const run of sessions) {
    if (!run.child.stdin.destroyed && !run.child.stdin.writableEnded) run.child.stdin.end("rollback;\n")
  }
  await Promise.allSettled(sessions.map(run => run.done))
  sql(`begin;delete from public.organizations where id='${org}';delete from auth.users where id='${owner}';commit;`)
  assert.equal(sql(`select count(*) from public.organizations where id='${org}'`), "0")
}
