import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { readFileSync, realpathSync } from "node:fs"
import { randomUUID } from "node:crypto"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
const org = randomUUID(), owner = randomUUID()
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"]
const sql = input => execFileSync(psql, args, { input, encoding: "utf8" }).trim()
assert.equal(sql("show port"), String(isolation.db))
const actor = `select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"${owner}"}',true);set local role authenticated;`
const session = command => new Promise((resolve, reject) => {
  const child = spawn(psql, args)
  let output = ""
  child.stdout.on("data", data => { output += data })
  child.stderr.on("data", data => { output += data })
  child.on("error", reject)
  child.on("close", code => resolve({ code, output }))
  child.stdin.end(`begin;set local statement_timeout='10s';${actor}${command};select pg_sleep(0.2);commit;`)
})
try {
  sql(`begin;insert into auth.users(id) values('${owner}');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic asset concurrency','asset-race-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner');
    ${actor}select public.install_thai_sme_chart('${org}');
    select public.update_finance_lock_date('${org}','2020-12-31');
    select public.register_fixed_asset('${org}','{"code":"RACE-1","name":"Synthetic machine","category":"Equipment","location":"A","cost_satang":120000,"salvage_satang":0,"acquired_on":"2020-01-01","useful_life_months":12,"method":"straight_line"}');commit;`)
  const asset = sql(`select id from public.fixed_assets where org_id='${org}'`)
  assert.match(asset, /^[0-9a-f-]{36}$/)
  const run = period => `select public.run_asset_depreciation('${org}','${period}')`
  const runs = await Promise.all([session(run("2020-01-01")), session(run("2020-01-01"))])
  assert.deepEqual(runs.map(row => row.code), [0, 0], JSON.stringify(runs))
  assert.equal(sql(`select count(*) from public.journal_entries where org_id='${org}'`), "1")
  assert.equal(sql(`select count(*) from public.fixed_asset_postings where org_id='${org}'`), "1")
  console.log("PASS concurrent monthly runs produce one posting and journal")
  const disposal = `select public.dispose_fixed_asset('${org}','${asset}','2020-02-15',115000)`
  const competing = await Promise.all([session(run("2020-02-01")), session(disposal)])
  assert.equal(competing[0].code, 0, JSON.stringify(competing))
  if (competing[1].code === 0) {
    assert.equal(sql(`select count(*) from public.fixed_asset_postings where asset_id='${asset}' and kind='depreciation' and period='2020-02-01'`), "0")
    const retries = await Promise.all([session(disposal), session(disposal)])
    assert.deepEqual(retries.map(row => row.code), [0, 0])
    assert.equal(sql(`select count(*) from public.fixed_asset_postings where asset_id='${asset}' and kind='disposal'`), "1")
  } else {
    assert.match(competing[1].output, /Dispose before running depreciation/)
    const march = disposal.replace("2020-02-15", "2020-03-15")
    const retries = await Promise.all([session(march), session(march)])
    assert.deepEqual(retries.map(row => row.code), [0, 0], JSON.stringify(retries))
    assert.equal(sql(`select count(*) from public.fixed_asset_postings where asset_id='${asset}' and kind='disposal'`), "1")
  }
  assert.equal(sql(`select sum(debit_satang)-sum(credit_satang) from public.journal_lines where org_id='${org}'`), "0")
  console.log("PASS racing run and disposal serialize; concurrent disposal retries return one balanced journal")
} finally {
  sql(`begin;delete from public.fixed_asset_postings where org_id='${org}';delete from public.journal_entries where org_id='${org}';delete from public.gl_accounts where org_id='${org}';delete from public.organizations where id='${org}';delete from auth.users where id='${owner}';commit;`)
}
