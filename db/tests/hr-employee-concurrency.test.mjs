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
const org = randomUUID(), owner = randomUUID(), employee = randomUUID()
const actor = `select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal2","sub":"${owner}"}',true); set local role authenticated;`
function session(command) {
  const child = spawn(psql, args)
  let output = ""
  child.stdout.on("data", data => { output += data })
  child.stderr.on("data", data => { output += data })
  const done = new Promise((resolve, reject) => {
    child.on("error", reject)
    child.on("close", code => resolve({ code, output }))
  })
  child.stdin.write(`begin; set local statement_timeout='15s'; ${command}\n`)
  return { child, done }
}
async function waitFor(predicate, message) {
  for (let i = 0; i < 100; i++) {
    if (predicate()) return
    await new Promise(resolve => setTimeout(resolve, 50))
  }
  throw new Error(message)
}
let eraser, worker
try {
  sql(`insert into auth.users(id) values('${owner}');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic HR race','hr-race-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner');
    begin; ${actor}
    select public.hr_employee_command('${org}','profile','{"employee_id":"${employee}","employee_code":"FAKE-RACE","full_name":"Synthetic Race Employee","hire_date":"2020-01-01"}');
    select public.hr_employee_command('${org}','save',jsonb_build_object('employee_id','${employee}','position','Synthetic position','department','Synthetic department','probation_end',timezone('Asia/Bangkok',now())::date+1));
    select public.hr_employee_command('${org}','settings','{"enabled":true,"lead_days":30}'); commit;`)
  const request = sql(`begin; ${actor} select public.dsr_command('${org}','create','{"type":"erasure","receivedOn":"2026-01-01","channel":"Synthetic request","subject":{"name":"Synthetic Race Employee","employeeId":"${employee}"}}')->>'id'; commit;`).split("\n").at(-1)
  sql(`begin; ${actor} select public.dsr_command('${org}','verify','{"id":"${request}","method":"Synthetic verification","status":"verified"}'); commit;`)
  eraser = session(`${actor} select public.dsr_command('${org}','erase','{"id":"${request}","confirmed":true}'); select 'HR_ERASE_READY';`)
  let ready = false
  eraser.child.stdout.on("data", chunk => { if (String(chunk).includes("HR_ERASE_READY")) ready = true })
  await waitFor(() => ready, "Erasure did not acquire the employee lock")
  worker = session("set application_name='hr-reminder-race'; set local role service_role; select public.hr_process_employee_records();")
  worker.child.stdin.end("commit;\n")
  await waitFor(() => sql("select exists(select 1 from pg_stat_activity where application_name='hr-reminder-race' and wait_event_type='Lock')") === "t", "Reminder did not reach employee lock")
  eraser.child.stdin.end("commit;\n")
  assert.equal((await eraser.done).code, 0)
  const result = await worker.done
  assert.equal(result.code, 0, result.output)
  assert.equal(sql(`select count(*) from private.hr_employee_reminder_deliveries where org_id='${org}'`), "0")
  assert.equal(sql(`select count(*) from public.notifications where org_id='${org}' and event='hr_employee_due'`), "0")
  console.log("PASS a reminder waiting on rights erasure cannot restore erased deadlines or notify stale dates.")
} finally {
  if (eraser && !eraser.child.stdin.writableEnded) eraser.child.stdin.end("rollback;\n")
  if (worker && !worker.child.stdin.writableEnded) worker.child.stdin.end("rollback;\n")
  if (eraser) await eraser.done
  if (worker) await worker.done
  sql(`delete from public.dsr_events where org_id='${org}'; delete from public.dsr_requests where org_id='${org}';
    delete from private.hr_employee_reminder_deliveries where org_id='${org}'; delete from public.hr_employee_records where org_id='${org}';
    delete from public.hr_ssf_employees where org_id='${org}'; delete from public.organizations where id='${org}'; delete from auth.users where id='${owner}';`)
}
