import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { readFileSync } from "node:fs"
import { randomUUID } from "node:crypto"
import { test } from "node:test"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.notEqual(isolation.db, 54329)
assert.ok(![3100, 3210].includes(isolation.app))
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"]
const sql = input => execFileSync(psql, args, { input, encoding: "utf8" }).trim()
assert.equal(sql("show port"), String(isolation.db))
const org = randomUUID(), owner = randomUUID(), clinician = randomUUID()
const actor = id => `set local role authenticated;select set_config('request.jwt.claims','{"role":"authenticated","sub":"${id}","aal":"aal1"}',true);`
const session = () => {
  const child = spawn(psql, args)
  let output = ""
  let locked
  const ready = new Promise(resolve => { locked = resolve })
  child.stdout.on("data", data => { output += data; if (output.includes("ROLE_LOCK_HELD")) locked() })
  child.stderr.on("data", data => { output += data })
  const done = new Promise((resolve, reject) => {
    child.on("error", reject)
    child.on("close", code => { locked(); resolve({ code, output }) })
  })
  return { child, ready, done }
}
const create = id => `select public.clinic_patient_command('${org}','create',jsonb_build_object('id','${id}','explicitConsent',true,'noticeRef','synthetic-concurrency-notice','profileCiphertext','p1.1.'||repeat('A',16)||'.'||repeat('A',22)||'.'||repeat('A',24)));`

test("HN allocation and role changes serialize without stale access or deadlock", { timeout: 25000 }, async () => {
  try {
    sql(`begin;
      insert into auth.users(id) values('${owner}'),('${clinician}');
      insert into public.organizations(id,name,slug) values('${org}','Synthetic Concurrent Clinic','synthetic-${org}');
      insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner'),('${org}','${clinician}','member');
      delete from public.user_roles where org_id='${org}' and user_id='${clinician}';
      insert into public.user_roles(org_id,user_id,role_key) values('${org}','${clinician}','practitioner');
      insert into public.org_settings(org_id,business_type) values('${org}','clinic') on conflict(org_id) do update set business_type='clinic';
      insert into public.privacy_retention(org_id,purpose,days,health_reviewed,review_ref,approved_by) values('${org}','clinic_care',365,true,'synthetic-policy','${owner}');commit;`)
    const results = await Promise.all(Array.from({ length: 3 }, async () => {
      const run = session()
      run.child.stdin.end(`begin;set local statement_timeout='8s';${actor(clinician)}${create(randomUUID())}commit;`)
      return run.done
    }))
    for (const result of results) assert.equal(result.code, 0, result.output)
    assert.equal(sql(`select string_agg(hn::text,',' order by hn) from public.clinic_patients where org_id='${org}'`), "1,2,3")

    const roles = session()
    roles.child.stdin.write(`begin;set local statement_timeout='8s';select id from public.memberships where org_id='${org}' order by id for update;select 'ROLE_LOCK_HELD';\n`)
    await roles.ready
    const read = session()
    const application = `clinic-race-${randomUUID()}`
    read.child.stdin.end(`begin;set local statement_timeout='8s';set application_name='${application}';${actor(clinician)}select public.clinic_patient_command('${org}','access');commit;`)
    try {
      let waiting = false
      for (let attempt = 0; attempt < 50; attempt++) {
        if (sql(`select count(*) from pg_stat_activity where application_name='${application}' and wait_event_type='Lock'`) === "1") { waiting = true; break }
        await new Promise(resolve => setTimeout(resolve, 50))
      }
      assert.ok(waiting, "Clinic command must wait for the held membership lock")
    } finally {
      roles.child.stdin.end(`${actor(owner)}select public.set_member_roles('${org}','${clinician}',array['clinic_staff']);commit;`)
    }
    const [roleResult, readResult] = await Promise.all([roles.done, read.done])
    assert.equal(roleResult.code, 0, roleResult.output)
    assert.equal(readResult.code, 0, readResult.output)
    assert.match(readResult.output, /"healthAccess": false/)
  } finally {
    sql(`delete from public.organizations where id='${org}';delete from auth.users where id in ('${owner}','${clinician}');`)
  }
})
