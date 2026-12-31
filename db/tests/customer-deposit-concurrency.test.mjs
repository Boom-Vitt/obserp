import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { readFileSync } from "node:fs"
import { randomUUID } from "node:crypto"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"]
const sql = input => execFileSync(psql, args, { input, encoding: "utf8" }).trim()
const org = randomUUID(), owner = randomUUID(), client = randomUUID()
const first = randomUUID(), second = randomUUID(), payment = randomUUID()
const a = randomUUID(), b = randomUUID()
const actor = `select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal2","sub":"${owner}"}',true); set local role authenticated;`
const sessions = []
const session = input => {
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
const waitUntil = async check => {
  const deadline = Date.now() + 10000
  while (!check()) {
    if (Date.now() > deadline) throw new Error("Database synchronization timed out")
    await new Promise(resolve => setTimeout(resolve, 25))
  }
}
try {
  sql(`begin; insert into auth.users(id) values('${owner}');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic deposit race','synthetic-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner');
    insert into public.clients(id,org_id,name) values('${client}','${org}','Synthetic buyer');
    ${actor} select public.update_business_profile('${org}','Synthetic seller','Synthetic address',null,'not_registered');
    select public.install_thai_sme_chart('${org}');
    insert into public.invoices(id,org_id,client_id,number) values('${first}','${org}','${client}','SYNTHETIC-1'),('${second}','${org}','${client}','SYNTHETIC-2');
    insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang) values('${org}','${first}','Synthetic service',10000),('${org}','${second}','Synthetic service',10000);
    select public.issue_invoice(org_id,id,version,gen_random_uuid()) from public.invoices where org_id='${org}';
    reset role;
    insert into public.payments(id,org_id,client_id,amount_satang,paid_at,method,verification_state,verified_by,verification_reference,command_key)
      values('${payment}','${org}','${client}',20000,now(),'transfer','verified','${owner}','Synthetic bank evidence',gen_random_uuid());
    insert into public.payment_allocations(id,org_id,payment_id,invoice_id,amount_satang) values('${a}','${org}','${payment}','${first}',6000),('${b}','${org}','${payment}','${second}',6000);
    ${actor} select public.update_finance_lock_date('${org}',(now() at time zone 'Asia/Bangkok')::date);
    select public.post_issued_sales_invoice('${org}',id) from public.invoices where org_id='${org}';
    select public.post_customer_deposit_receipt('${org}','${payment}'); commit;`)
  const post = allocation => `begin; set local statement_timeout='10s'; ${actor} select public.post_deposit_application('${org}','${allocation}'); commit;`
  const one = session(post(a)); one.child.stdin.end()
  const two = session(post(a)); two.child.stdin.end()
  const duplicates = await Promise.all([one.done, two.done])
  assert.deepEqual(duplicates.map(r => r.code).sort(), [0, 3])
  assert.match(duplicates.find(r => r.code !== 0).output, /already posted/)

  const release = session(`begin; set local statement_timeout='10s'; select id from public.clients where id='${client}' for update;
    insert into public.payment_allocations(org_id,payment_id,invoice_id,amount_satang) values('${org}','${payment}','${second}',-6000); select 'release-ready';\n`)
  await waitUntil(() => release.output().includes("release-ready"))
  const apply = session(`set application_name='deposit-application-race'; ${post(b)}`); apply.child.stdin.end()
  await waitUntil(() => sql("select count(*) from pg_stat_activity where application_name='deposit-application-race' and wait_event_type='Lock'") === "1")
  release.child.stdin.end("commit;\n")
  assert.equal((await release.done).code, 0)
  const result = await apply.done
  assert.equal(result.code, 3)
  assert.match(result.output, /no longer active/)
  assert.equal(sql(`select count(*) from public.journal_entries where org_id='${org}' and source_allocation_id is not null`), "1")
  assert.equal(sql(`select sum(debit_satang-credit_satang) from public.journal_lines where org_id='${org}'`), "0")
  sql(`begin; ${actor} select public.propose_finance_lock('${org}',(now() at time zone 'Asia/Bangkok')::date-1,'Synthetic correction race'); commit;`)
  const refundKey = randomUUID()
  const refund = key => `begin; set local statement_timeout='10s'; ${actor} select public.refund_customer_credit('${org}','${payment}',10000,'Synthetic refund race',(now() at time zone 'Asia/Bangkok')::date,'transfer','${key}'); commit;`
  const r1 = session(refund(refundKey)); r1.child.stdin.end()
  const r2 = session(refund(randomUUID())); r2.child.stdin.end()
  const refunds = await Promise.all([r1.done, r2.done])
  assert.deepEqual(refunds.map(r => r.code).sort(), [0, 3])
  assert.match(refunds.find(r => r.code !== 0).output, /Refund exceeds available customer credit/)
  assert.equal(sql(`select available_satang from public.customer_receipt_balances where payment_id='${payment}'`), "4000")
  const refundId = sql(`select id from public.payments where org_id='${org}' and refund_of='${payment}'`)
  assert.equal(sql(`select count(*) from public.journal_entries where source_payment_id='${refundId}'`), "1")
  const refundReversalKey = randomUUID()
  const reverse = (id, key) => `begin; set local statement_timeout='10s'; ${actor} select public.reverse_payment('${org}','${id}','Synthetic reversal race',(now() at time zone 'Asia/Bangkok')::date,'${key}'); commit;`
  const rr1 = session(reverse(refundId, refundReversalKey)); rr1.child.stdin.end()
  const rr2 = session(reverse(refundId, refundReversalKey)); rr2.child.stdin.end()
  assert.deepEqual((await Promise.all([rr1.done, rr2.done])).map(r => r.code), [0, 0])
  assert.equal(sql(`select count(*) from public.payments where org_id='${org}' and reversal_of='${refundId}'`), "1")
  const pr1 = session(reverse(payment, randomUUID())); pr1.child.stdin.end()
  const pr2 = session(reverse(payment, randomUUID())); pr2.child.stdin.end()
  const reversed = await Promise.all([pr1.done, pr2.done])
  assert.deepEqual(reversed.map(r => r.code).sort(), [0, 3])
  assert.match(reversed.find(r => r.code !== 0).output, /Unreversed verified receipt required/)
  assert.equal(sql(`select sum(credit_satang-debit_satang) from public.journal_lines where org_id='${org}' and account_code='2120'`), "0")
  assert.equal(sql(`select count(*) from (select entry_id from public.journal_lines where org_id='${org}' group by entry_id having sum(debit_satang)<>sum(credit_satang)) j`), "0")
  console.log("PASS: posting/release, concurrent refund limits, idempotent refund reversal and duplicate deposit reversal preserve balances.")
} finally {
  for (const { child } of sessions) if (!child.stdin.writableEnded) child.stdin.end("rollback;\n")
  await Promise.all(sessions.map(s => s.done))
  sql(`begin; delete from public.journal_entries where org_id='${org}'; delete from public.gl_accounts where org_id='${org}'; delete from public.organizations where id='${org}'; delete from auth.users where id='${owner}'; commit;`)
}
