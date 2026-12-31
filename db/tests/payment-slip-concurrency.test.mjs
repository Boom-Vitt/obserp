import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { randomUUID } from "node:crypto"
import { readFileSync } from "node:fs"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.notEqual(isolation.db, 54329)
assert.ok(![3100, 3210].includes(isolation.app))
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"]
const sql = input => execFileSync(psql, args, { input, encoding: "utf8" }).trim()
const org = randomUUID(), owner = randomUUID(), first = randomUUID(), second = randomUUID()
const actor = `select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal2","sub":"${owner}"}',true);set local role authenticated;`
const sessions = []
function session(input) {
  const child = spawn(psql, args)
  const result = { child, output: "", settled: false }
  child.stdout.on("data", data => { result.output += data })
  child.stderr.on("data", data => { result.output += data })
  result.done = new Promise((resolve, reject) => {
    child.on("error", reject)
    child.on("close", code => { result.settled = true; resolve({ code, output: result.output }) })
  })
  sessions.push(result)
  child.stdin.write(input)
  return result
}
async function waitUntil(check) {
  const deadline = Date.now() + 15000
  while (!check()) {
    assert.ok(Date.now() < deadline, "Slip race synchronization timed out")
    await new Promise(resolve => setTimeout(resolve, 25))
  }
}
const insert = (id, reference, amount = 10000) => `insert into public.payment_slips(id,org_id,created_by,review_key,source_sha256,raster_sha256,amount_satang,transferred_on,reference) values('${id}','${org}','${owner}',gen_random_uuid(),repeat('a',64),'${id.replaceAll("-", "").padStart(64, "0")}',${amount},date '2026-11-13','${reference}');`
const correct = (id, revision, reference) => `select public.correct_payment_slip('${org}','${id}',${revision},11000,date '2026-11-13','${reference}','Synthetic concurrent correction');`
async function race(a, b, error, differentDateStyles = false) {
  const one = session(`begin;set local statement_timeout='25s';set local DateStyle='ISO, MDY';${actor}${a}select 'SLIP_LOCK_HELD';\n`)
  await waitUntil(() => { assert.ok(!one.settled, one.output); return one.output.includes("SLIP_LOCK_HELD") })
  const application = `slip-race-${randomUUID()}`
  const two = session(`begin;set local statement_timeout='25s';set local application_name='${application}';set local DateStyle='${differentDateStyles ? "SQL, DMY" : "ISO, MDY"}';${actor}${b}commit;\n`)
  two.child.stdin.end()
  await waitUntil(() => { assert.ok(!two.settled, `Second transaction must wait: ${two.output}`); return sql(`select count(*) from pg_stat_activity where application_name='${application}' and wait_event_type='Lock'`) === "1" })
  one.child.stdin.end("commit;\n")
  assert.equal((await one.done).code, 0, one.output)
  const rejected = await two.done
  assert.equal(rejected.code, 3, rejected.output)
  assert.match(rejected.output, error)
}
try {
  sql(`begin;insert into auth.users(id) values('${owner}');insert into public.organizations(id,name,slug) values('${org}','Synthetic slip race','synthetic-${org}');insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner');${actor}${insert(first, "FAKE-RACE-A")}${insert(second, "FAKE-RACE-B")}commit;`)
  await race(correct(first, 0, "FAKE-RACE-C"), correct(first, 0, "FAKE-RACE-D"), /Slip changed/)
  await race(correct(first, 1, "FAKE-RACE-SAME"), correct(second, 0, "FAKE-RACE-SAME"), /Duplicate slip identity/)
  await race(correct(first, 2, "FAKE-RACE-INSERT"), insert(randomUUID(), "FAKE-RACE-INSERT", 11000), /Duplicate slip identity/)
  await race(correct(first, 3, "FAKE-RACE-DATESTYLE"), correct(second, 0, "FAKE-RACE-DATESTYLE"), /Duplicate slip identity/, true)
  assert.equal(sql(`select count(*) from public.payment_slip_corrections where org_id='${org}'`), "4")
  for (const table of ["payments", "payment_allocations", "journal_entries"]) assert.equal(sql(`select count(*) from public.${table} where org_id='${org}'`), "0")
  console.log("PASS: stale corrections, concurrent identities, insert/correction races and mixed DateStyle sessions serialize without financial posting.")
} finally {
  for (const { child } of sessions) if (!child.stdin.writableEnded) child.stdin.end("rollback;\n")
  await Promise.all(sessions.map(session => session.done))
  sql(`delete from public.organizations where id='${org}';delete from auth.users where id='${owner}';`)
}
