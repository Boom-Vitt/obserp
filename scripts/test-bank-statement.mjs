import assert from "node:assert/strict"
import { execFile } from "node:child_process"
import { randomUUID } from "node:crypto"
import { readFile, realpath } from "node:fs/promises"
import { promisify } from "node:util"

const exec = promisify(execFile)
const isolation = JSON.parse(await readFile(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, await realpath(process.cwd()), "Use this worktree's isolated test stack")
assert.ok(Number.isInteger(isolation.db) && isolation.db >= 55000 && isolation.db < 60000, "Use an isolated test DB port")
const org = randomUUID(), owner = randomUUID(), client = randomUUID()
const quote = value => `'${String(value).replaceAll("'", "''")}'`
async function sql(statement) {
  return (await exec(".local-stack/bin/psql", ["-X", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres", "-Atq", "-c", statement], { timeout: 30_000, maxBuffer: 1024 * 1024 })).stdout.trim()
}
assert.equal(await sql("show port"), String(isolation.db), "The test database must match isolation metadata")
const actor = statement => `set role authenticated; set request.jwt.claims=${quote(JSON.stringify({ sub: owner, role: "authenticated", aal: "aal2" }))}; ${statement}`
const line = reference => ({ booked_on: "2026-01-15", amount_satang: 10000, reference })
const importStatement = (label, lines) => actor(`select public.import_bank_statement('${org}',${quote(label)},'Synthetic concurrent statement',3,${quote(JSON.stringify(lines))}::jsonb)`)
async function receipt(reference) {
  const id = randomUUID()
  await sql(`insert into public.payments(id,org_id,client_id,amount_satang,paid_at,verification_state,verification_reference,verified_by,command_key)
    values('${id}','${org}','${client}',10000,'2026-01-15 00:00:00+00','verified',${quote(reference)},'${owner}','${randomUUID()}')`)
  return id
}
async function singleWinner(commands) {
  const results = await Promise.allSettled(commands.map(sql))
  assert.equal(results.filter(result => result.status === "fulfilled").length, 1)
  for (const result of results) if (result.status === "rejected") assert.match(result.reason.stderr, /already matched/)
}

await sql(`begin; insert into auth.users(id,raw_user_meta_data) values('${owner}','{"full_name":"Synthetic bank concurrency owner"}');
  insert into public.organizations(id,name,slug) values('${org}','Synthetic bank concurrency','synthetic-bank-${org}');
  insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner');
  insert into public.clients(id,org_id,name) values('${client}','${org}','Synthetic buyer'); commit;`)
try {
  const firstReceipt = await receipt("SYNTHETIC-CONCURRENT-IMPORT")
  const statements = await Promise.all([
    sql(importStatement("Synthetic account A", [line("SYNTHETIC-CONCURRENT-IMPORT")])),
    sql(importStatement("Synthetic account B", [line("SYNTHETIC-CONCURRENT-IMPORT")])),
  ])
  assert.notEqual(statements[0], statements[1])
  assert.equal(await sql(`select count(*) from public.bank_lines where org_id='${org}' and matched_payment_id='${firstReceipt}'`), "1")
  const retries = await Promise.all([
    sql(importStatement("Synthetic retry account", [line("SYNTHETIC-RETRY")])),
    sql(importStatement("Synthetic retry account", [line("SYNTHETIC-RETRY")])),
  ])
  assert.equal(retries[0], retries[1])
  assert.equal(await sql(`select count(*) from public.bank_lines where org_id='${org}' and statement_id='${retries[0]}'`), "1")

  const duplicateStatement = await sql(importStatement("Synthetic duplicate account", [line("SYNTHETIC-DUPLICATE"), line("SYNTHETIC-DUPLICATE")]))
  const manualReceipt = await receipt("SYNTHETIC-DUPLICATE")
  const lines = (await sql(`select id from public.bank_lines where org_id='${org}' and statement_id='${duplicateStatement}' order by id`)).split("\n")
  await singleWinner(lines.map(id => actor(`select public.match_bank_line('${org}','${id}','${manualReceipt}')`)))
  assert.equal(await sql(`select count(*) from public.bank_lines where org_id='${org}' and matched_payment_id='${manualReceipt}'`), "1")

  const sameLineStatement = await sql(importStatement("Synthetic same line account", [line("SYNTHETIC-SAME-LINE")]))
  const sameLineReceipt = await receipt("SYNTHETIC-SAME-LINE")
  const sameLine = await sql(`select id from public.bank_lines where org_id='${org}' and statement_id='${sameLineStatement}'`)
  const command = actor(`select public.match_bank_line('${org}','${sameLine}','${sameLineReceipt}')`)
  await singleWinner([command, command])
  const splitReceipts = [await receipt("SYNTHETIC-SPLIT-A"), await receipt("SYNTHETIC-SPLIT-B")]
  const splitStatement = await sql(importStatement("Synthetic split race", [
    { ...line("SYNTHETIC-COMBINED-A"), amount_satang: 20000 },
    { ...line("SYNTHETIC-COMBINED-B"), amount_satang: 20000 },
  ]))
  const splitLines = (await sql(`select id from public.bank_lines where org_id='${org}' and statement_id='${splitStatement}' order by id`)).split("\n")
  const splitTargets = JSON.stringify(splitReceipts.map(id => ({ kind: "receipt", id })))
  await singleWinner(splitLines.map(id => actor(`select public.reconcile_bank_line('${org}','${id}',${quote(splitTargets)}::jsonb)`)))
  assert.equal(await sql(`select count(*) from public.bank_line_allocations where org_id='${org}' and payment_id in (${splitReceipts.map(quote).join(",")})`), "2")
  assert.equal(await sql(`select count(*) from public.bank_lines where org_id='${org}' and statement_id='${splitStatement}' and reconciled_at is not null`), "1")
  const vendorRun = randomUUID()
  await sql(`insert into public.vendor_payment_runs(id,org_id,request_key,run_year,run_seq,run_no,paid_on,bill_count,gross_satang,wht_satang,net_satang)
    values('${vendorRun}','${org}','${randomUUID()}',2026,1,'SYNTHETIC-PAY-RACE','2026-01-15',1,10000,0,10000)`)
  const outgoingStatement = await sql(importStatement("Synthetic outgoing race", [
    { ...line("SYNTHETIC-OUT-A"), amount_satang: -10000 }, { ...line("SYNTHETIC-OUT-B"), amount_satang: -10000 },
  ]))
  const outgoingLines = (await sql(`select id from public.bank_lines where org_id='${org}' and statement_id='${outgoingStatement}' order by id`)).split("\n")
  await singleWinner(outgoingLines.map(id => actor(`select public.reconcile_bank_line('${org}','${id}',${quote(JSON.stringify([{ kind: "vendor_run", id: vendorRun }]))}::jsonb)`)))
  assert.equal(await sql(`select count(*) from public.bank_line_allocations where org_id='${org}' and vendor_run_id='${vendorRun}'`), "1")
  console.log("PASS bank statement concurrency: split allocations and outgoing runs; competing imports, identical retries, two lines sharing a receipt, and same-line matches.")
} finally {
  await sql(`begin; delete from public.bank_line_allocations where org_id='${org}'; delete from public.bank_lines where org_id='${org}'; delete from public.bank_statements where org_id='${org}'; delete from public.bank_accounts where org_id='${org}'; commit;`)
  // Payment evidence is append-only. Retain the isolated synthetic workspace with its receipts.
}
