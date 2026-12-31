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
const org = randomUUID(), owner = randomUUID(), buyer = randomUUID(), product = randomUUID()
const actor = `select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"${owner}"}',true); set local role authenticated;`
function session(command, hold = false) {
  const child = spawn(psql, args)
  let output = "", ready
  const locked = new Promise(resolve => { ready = resolve })
  const done = new Promise((resolve, reject) => {
    child.stdout.on("data", data => { output += data; if (output.includes("SHIFT_LOCKED")) ready() })
    child.stderr.on("data", data => { output += data })
    child.on("error", reject)
    child.on("close", code => { ready(); resolve({ code, output }) })
  })
  child.stdin.end(`begin; set local statement_timeout='8s'; ${actor} ${command};\n\\echo SHIFT_LOCKED\n${hold ? "select pg_sleep(0.5);" : ""} commit;`)
  return { locked, done }
}
const open = (shift, register) => sql(`begin; ${actor} select public.open_pos_shift('${org}','${shift}','${register}',1000); commit;`)
const sale = (shift, key) => `select public.checkout_pos('${org}','${key}','${buyer}','[{"product_id":"${product}","quantity":1}]',0,100,200,'${shift}')`
const close = shift => `select public.close_pos_shift('${org}','${shift}',1100)`
try {
  sql(`begin;
    insert into auth.users(id) values('${owner}');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic shift race','shift-race-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner');
    insert into public.clients(id,org_id,name) values('${buyer}','${org}','Synthetic shift buyer');
    insert into public.products(id,org_id,name,type,list_price_satang,tax_rate_bps,is_stockable) values('${product}','${org}','Synthetic shift service','service',100,0,false);
    insert into public.org_settings(org_id,legal_name,business_address,tax_status) values('${org}','Synthetic shift seller','Synthetic shop','not_registered')
      on conflict(org_id) do update set legal_name=excluded.legal_name,business_address=excluded.business_address,tax_status='not_registered';
    ${actor} select public.install_thai_sme_chart('${org}'); commit;`)
  const first = randomUUID(), firstKey = randomUUID()
  open(first, "synthetic sale first")
  const checkout = session(sale(first, firstKey), true)
  await checkout.locked
  const closing = session(close(first))
  assert.equal((await checkout.done).code, 0)
  assert.equal((await closing.done).code, 0)
  assert.equal(sql(`select z_report->>'expectedSatang' from public.pos_shifts where id='${first}'`), "1100")
  assert.equal(sql(`select z_report->>'salesCount' from public.pos_shifts where id='${first}'`), "1")
  assert.equal((await session(sale(first, firstKey)).done).code, 0)
  console.log("Close waits for committed checkout and includes net cash once; completed retry replays")

  const second = randomUUID()
  open(second, "synthetic close first")
  const closed = session(close(second), true)
  await closed.locked
  const late = session(sale(second, randomUUID()))
  assert.equal((await closed.done).code, 0)
  const rejected = await late.done
  assert.notEqual(rejected.code, 0)
  assert.match(rejected.output, /Shift is closed/)
  assert.equal(sql(`select count(*) from public.pos_checkout_requests where shift_id='${second}'`), "0")
  console.log("Checkout waiting behind close is rejected without an unshifted sale")

  const third = randomUUID(), movement = randomUUID()
  open(third, "synthetic movement retries")
  const cash = `select public.add_pos_cash('${org}','${third}','${movement}','in',200,'Synthetic retry')`
  const retries = await Promise.all([session(cash, true).done, session(cash).done])
  assert.deepEqual(retries.map(result => result.code), [0, 0], JSON.stringify(retries))
  assert.equal(sql(`select count(*)||'/'||sum(amount_satang) from public.pos_cash_movements where shift_id='${third}'`), "1/200")
  const move = session(`select public.add_pos_cash('${org}','${third}','${randomUUID()}','out',50,'Synthetic removal')`, true)
  await move.locked
  const finish = session(close(third))
  assert.equal((await move.done).code, 0)
  assert.equal((await finish.done).code, 0)
  assert.equal(sql(`select z_report->>'expectedSatang' from public.pos_shifts where id='${third}'`), "1150")
  console.log("Concurrent movement retries record once; close includes committed cash movement")
} finally {
  sql(`begin; delete from public.pos_checkout_requests where org_id='${org}'; delete from public.pos_cash_movements where org_id='${org}';
    delete from public.pos_shifts where org_id='${org}'; delete from public.journal_entries where org_id='${org}'; delete from public.gl_accounts where org_id='${org}'; delete from public.organizations where id='${org}'; delete from auth.users where id='${owner}'; commit;`)
}
