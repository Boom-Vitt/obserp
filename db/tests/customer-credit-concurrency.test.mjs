import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { randomUUID } from "node:crypto"
import { readFileSync } from "node:fs"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"]
const sql = input => execFileSync(psql, args, { input, encoding: "utf8" }).trim()
const org = randomUUID(), owner = randomUUID(), client = randomUUID()
const first = randomUUID(), second = randomUUID()
const actor = `select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal2","sub":"${owner}"}',true); set local role authenticated;`
const sessions = []
function session(input) {
  const child = spawn(psql, args)
  let output = ""
  child.stdout.on("data", data => { output += data })
  child.stderr.on("data", data => { output += data })
  const done = new Promise(resolve => child.on("close", code => resolve({ code, output })))
  child.stdin.write(input)
  const result = { child, done, output: () => output }
  sessions.push(result)
  return result
}
async function waitUntil(check) {
  const deadline = Date.now() + 15000
  while (!check()) {
    if (Date.now() > deadline) throw new Error("Credit issuance synchronization timed out")
    await new Promise(resolve => setTimeout(resolve, 25))
  }
}
try {
  sql(`begin;
    insert into auth.users(id) values('${owner}');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic credit race','synthetic-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner');
    insert into public.clients(id,org_id,name,credit_limit_satang,credit_policy) values('${client}','${org}','Synthetic buyer',100000,'block');
    ${actor}
    select public.update_business_profile('${org}','Synthetic seller','Synthetic address',null,'not_registered');
    insert into public.invoices(id,org_id,client_id,number) values('${first}','${org}','${client}','SYNTHETIC-A'),('${second}','${org}','${client}','SYNTHETIC-B');
    insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang) values('${org}','${first}','Synthetic service',60000),('${org}','${second}','Synthetic service',60000);
    commit;`)
  const issue = id => `select public.issue_invoice('${org}','${id}',(select version from public.invoices where id='${id}'),gen_random_uuid());`
  const one = session(`begin; set local statement_timeout='20s'; ${actor} ${issue(first)} select 'first-issued';\n`)
  await waitUntil(() => one.output().includes("first-issued"))
  const application = `credit-race-${randomUUID()}`
  const two = session(`begin; set local statement_timeout='20s'; set local application_name='${application}'; ${actor} ${issue(second)} commit;\n`)
  two.child.stdin.end()
  await waitUntil(() => sql(`select count(*) from pg_stat_activity where application_name='${application}' and wait_event_type='Lock'`) === "1")
  one.child.stdin.end("commit;\n")
  assert.equal((await one.done).code, 0)
  const rejected = await two.done
  assert.equal(rejected.code, 3)
  assert.match(rejected.output, /Customer is on credit hold/)
  assert.equal(sql(`select count(*) from public.invoices where org_id='${org}' and issued_snapshot_id is not null`), "1")
  assert.equal(sql(`select status from public.invoices where id='${second}'`), "draft")
  assert.equal(sql(`select sum(outstanding_satang) from public.invoice_balances where org_id='${org}' and status<>'draft'`), "60000")
  console.log("PASS: a waiting issuance sees committed credit exposure and retains the rejected draft.")
} finally {
  for (const { child } of sessions) if (!child.stdin.writableEnded) child.stdin.end("rollback;\n")
  await Promise.all(sessions.map(s => s.done))
  sql(`begin; delete from public.organizations where id='${org}'; delete from auth.users where id='${owner}'; commit;`)
}
