import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { readFileSync, realpathSync } from "node:fs"
import { randomUUID } from "node:crypto"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"]
const sql = command => execFileSync(psql, args, { input: command, encoding: "utf8" }).trim()
assert.equal(sql("show port"), String(isolation.db))
const org = randomUUID(), owner = randomUUID(), vendor = randomUUID(), bills = [randomUUID(), randomUUID()]
const actor = `select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"${owner}"}',true); set local role authenticated;`
const payment = (key, bill, rate = false) => `select public.run_vendor_payment('${org}','${key}',(now() at time zone 'Asia/Bangkok')::date,'${JSON.stringify([{ cost_id: bill, ...(rate ? { rate_bps: 300, form: "pnd53", income_type: "service_40_8" } : {}) }])}')`
const session = command => new Promise((resolve, reject) => {
  const child = spawn(psql, args)
  let output = ""
  child.stdout.on("data", data => { output += data })
  child.stderr.on("data", data => { output += data })
  child.on("error", reject)
  child.on("close", code => resolve({ code, output }))
  child.stdin.end(`begin; set local statement_timeout='8s'; ${actor} ${command}; select pg_sleep(0.3); commit;`)
})

try {
  sql(`begin;
    insert into auth.users(id) values('${owner}');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic payment race','payment-race-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner');
    insert into public.vendors(id,org_id,name) values('${vendor}','${org}','Synthetic race supplier');
    insert into public.costs(id,org_id,category,amount_satang,input_vat_satang,input_vat_rate,incurred_on,vendor_id,purchase_cost_kind)
      values('${bills[0]}','${org}','other',107000,7000,7,current_date,'${vendor}','bill'),
            ('${bills[1]}','${org}','other',10000,0,0,current_date,'${vendor}','bill'); commit;`)
  const key = randomUUID()
  const replay = await Promise.all([session(payment(key, bills[0], true)), session(payment(key, bills[0], true))])
  assert.deepEqual(replay.map(result => result.code), [0, 0], JSON.stringify(replay))
  assert.equal(sql(`select count(*)||'/'||sum(gross_satang)||'/'||sum(wht_satang)||'/'||sum(net_satang) from public.vendor_payment_runs where org_id='${org}'`), "1/107000/3000/104000")
  assert.equal(sql(`select count(*) from public.purchase_withholdings where org_id='${org}'`), "1")
  console.log("Same-key concurrent retries create one payment run and one withholding record")

  const competing = await Promise.all([session(payment(randomUUID(), bills[1], true)), session(payment(randomUUID(), bills[1], true))])
  assert.deepEqual(competing.map(result => result.code).sort(), [0, 3], JSON.stringify(competing))
  assert.match(competing.find(result => result.code !== 0).output, /already paid/)
  assert.equal(sql(`select count(*)||'/'||sum(gross_satang)||'/'||sum(wht_satang)||'/'||sum(net_satang) from public.vendor_payment_runs where org_id='${org}'`), "2/117000/3300/113700")
  assert.equal(sql(`select count(*) from public.vendor_payment_run_items where org_id='${org}'`), "2")
  assert.equal(sql(`select count(*) from public.purchase_withholdings where org_id='${org}'`), "2")
  assert.equal(sql(`select value from public.document_counters where org_id='${org}' and kind='PAYRUN-00000'`), "2")
  console.log("Competing request keys pay each bill once without duplicate withholding or run numbers")
} finally {
  sql(`begin; delete from public.vendor_payment_run_items where org_id='${org}';
    delete from public.vendor_payment_runs where org_id='${org}';
    delete from public.purchase_withholdings where org_id='${org}';
    delete from public.costs where org_id='${org}';
    delete from public.organizations where id='${org}'; delete from auth.users where id='${owner}'; commit;`)
}
