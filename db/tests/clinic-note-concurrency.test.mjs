import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { readFileSync, realpathSync } from "node:fs"
import { randomUUID } from "node:crypto"

assert.equal(process.env.CI, "true", "Run this test only against the isolated CI stack")
const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-v", "VERBOSITY=verbose", "-U", "postgres", "-d", "postgres"]
const sql = command => execFileSync(psql, args, { input: command, encoding: "utf8" }).trim()
assert.equal(sql("show port"), String(isolation.db))
const org = randomUUID(), doctor = randomUUID(), chart = randomUUID(), patient = randomUUID()
const client = randomUUID(), service = randomUUID(), appointment = randomUUID()
const workerName = `soap-race-${randomUUID()}`
const visitDate = "((now() at time zone 'Asia/Bangkok')::date-1)"

function session(command, keepOpen = false) {
  const child = spawn(psql, args)
  const state = { output: "", closed: false }
  const done = new Promise((resolve, reject) => {
    child.stdout.on("data", data => { state.output += data })
    child.stderr.on("data", data => { state.output += data })
    child.on("error", reject)
    child.on("close", code => { state.closed = true; resolve({ code, output: state.output }) })
  })
  if (keepOpen) child.stdin.write(command)
  else child.stdin.end(command)
  return { child, state, done }
}

async function waitUntil(predicate) {
  const deadline = Date.now() + 10000
  while (!predicate()) {
    assert.ok(Date.now() < deadline, "Timed out waiting for the controlled SQL race")
    await new Promise(resolve => setTimeout(resolve, 50))
  }
}

let holder, worker
try {
  sql(`begin;
    insert into auth.users(id) values('${doctor}');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic SOAP race clinic','soap-race-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${doctor}','member');
    insert into public.user_roles(org_id,user_id,role_key) values('${org}','${doctor}','practitioner');
    insert into public.org_settings(org_id,business_type) values('${org}','clinic') on conflict(org_id) do update set business_type='clinic';
    insert into public.health_records(org_id,id,hn,display_name,summary) values('${org}','${chart}','HN-000331','Synthetic race patient','Synthetic chart');
    insert into public.health_care_team(org_id,record_id,user_id) values('${org}','${chart}','${doctor}');
    insert into public.clinic_patients(org_id,id,hn,profile_ciphertext,erase_after)
      values('${org}','${patient}',1,'p1.1.${"A".repeat(16)}.${"A".repeat(22)}.${"A".repeat(24)}',now()+interval '1 year');
    insert into public.clients(org_id,id,name) values('${org}','${client}','Synthetic race client');
    insert into public.clinic_services(org_id,id,name,slot_minutes) values('${org}','${service}','Synthetic consultation',30);
    insert into public.clinic_appointments(org_id,id,client_id,practitioner_id,service_id,starts_at,ends_at,status)
      values('${org}','${appointment}','${client}','${doctor}','${service}',
        (${visitDate}+time '09:00') at time zone 'Asia/Bangkok',(${visitDate}+time '09:30') at time zone 'Asia/Bangkok','completed');
    commit;`)
  holder = session(`begin; set local statement_timeout='15s';
    select 1 from public.clinic_appointments where org_id='${org}' and id='${appointment}' for update;
    select 'appointment-locked';
  `, true)
  await waitUntil(() => holder.state.output.includes("appointment-locked") || holder.state.closed)
  assert.equal(holder.state.closed, false, holder.state.output)
  worker = session(`set application_name='${workerName}'; begin; set local statement_timeout='10s';
    select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal1","sub":"${doctor}"}',true);
    set local role authenticated;
    select public.create_clinic_visit_note('${org}','${chart}',${visitDate},null,'general','Synthetic race note','','','','${appointment}');
    rollback;`)
  // Without the missing-link guard, creation waits on the appointment after finding no source row to lock.
  await waitUntil(() => worker.state.closed || sql(`select exists(select 1 from pg_stat_activity where application_name='${workerName}' and wait_event_type='Lock')`) === "t")
  sql(`insert into public.clinic_fhir_links(org_id,patient_id,record_id,client_id) values('${org}','${patient}','${chart}','${client}');`)
  holder.child.stdin.end("rollback;\n")
  assert.equal((await holder.done).code, 0, holder.state.output)
  const result = await worker.done
  assert.notEqual(result.code, 0, "A concurrently inserted link must not validate a note whose locking read found no link")
  assert.match(result.output, /22023: Appointment does not match this chart and visit/)
  assert.equal(sql(`select count(*) from public.clinic_visit_notes where org_id='${org}'`), "0")
  console.log("Concurrent source-link insertion cannot certify an unlocked appointment note")
} finally {
  if (holder && !holder.state.closed && !holder.child.stdin.writableEnded) holder.child.stdin.end("rollback;\n")
  await Promise.allSettled([holder?.done, worker?.done].filter(Boolean))
  sql(`begin; delete from public.clinic_fhir_links where org_id='${org}';
    delete from public.organizations where id='${org}'; delete from auth.users where id='${doctor}'; commit;`)
}
