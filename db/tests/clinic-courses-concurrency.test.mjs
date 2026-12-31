import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { readFileSync, realpathSync } from "node:fs"
import { randomUUID } from "node:crypto"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"]
const sql = input => execFileSync(psql, args, { input, encoding: "utf8" }).trim()
assert.equal(sql("show port"), String(isolation.db))
const org = randomUUID(), user = randomUUID(), patient = randomUUID(), course = randomUUID()
const actor = `select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal2","sub":"${user}"}',true); set local role authenticated;`
const command = (operation, data) => `select public.clinic_course_command('${org}','${patient}','${operation}','${JSON.stringify(data)}')`
const session = input => new Promise((resolve, reject) => {
  const child = spawn(psql, args)
  let output = ""
  child.stdout.on("data", data => { output += data })
  child.stderr.on("data", data => { output += data })
  child.on("error", reject)
  child.on("close", code => resolve({ code, output }))
  child.stdin.end(`begin; set local statement_timeout='20s'; ${actor} ${input}; select pg_sleep(0.1); commit;`)
})
try {
  sql(`begin;
    insert into auth.users(id) values('${user}');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic course race','course-race-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${user}','owner');
    insert into public.user_roles(org_id,user_id,role_key) values('${org}','${user}','clinic_staff');
    insert into public.org_settings(org_id,business_type) values('${org}','clinic') on conflict(org_id) do update set business_type='clinic';
    insert into public.privacy_retention(org_id,purpose,days,health_reviewed,review_ref,approved_by) values('${org}','clinic_care',365,true,'synthetic-policy','${user}');
    ${actor}
    select public.install_thai_sme_chart('${org}');
    select public.clinic_patient_command('${org}','create',jsonb_build_object('id','${patient}','explicitConsent',true,'noticeRef','synthetic-notice',
      'profileCiphertext','p1.1.'||repeat('A',16)||'.'||repeat('A',22)||'.'||repeat('A',24)));
    select public.clinic_course_command('${org}','${patient}','sell',jsonb_build_object('id','${course}','name','Synthetic single session','sessions',1,
      'totalSatang',101,'expiresOn',(now() at time zone 'Asia/Bangkok')::date,'transferable',true,'paymentAccount','1120'));
    select public.update_finance_lock_date('${org}',(now() at time zone 'Asia/Bangkok')::date);
    commit;`)
  const results = await Promise.all(Array.from({ length: 6 }, () => session(command("consume", { id: course, requestId: randomUUID() }))))
  assert.equal(results.filter(result => result.code === 0).length, 1, JSON.stringify(results))
  for (const result of results.filter(result => result.code !== 0)) assert.match(result.output, /No usable sessions/)
  assert.equal(sql(`select used from public.clinic_course_packages where org_id='${org}' and id='${course}'`), "1")
  const requestId = sql(`select id from public.clinic_course_events where org_id='${org}' and package_id='${course}' and session_no=1`)
  const retries = await Promise.all(Array.from({ length: 6 }, () => session(command("consume", { id: course, requestId }))))
  assert.ok(retries.every(result => result.code === 0), JSON.stringify(retries))
  assert.equal(sql(`select count(*) from public.clinic_course_events where org_id='${org}'`), "2", "replays do not consume or recognize again")
  for (const eventId of [course, requestId]) {
    const posts = await Promise.all(Array.from({ length: 6 }, () => session(command("post", { id: course, eventId }))))
    assert.ok(posts.every(result => result.code === 0), JSON.stringify(posts))
  }
  assert.equal(sql(`select count(*) from public.journal_entries where org_id='${org}'`), "2", "one deferral and one recognition journal")
  assert.equal(sql(`select sum(credit_satang-debit_satang) from public.journal_lines where org_id='${org}' and account_code='2120'`), "0")
  console.log("Concurrent final-session use, retries and journal posting preserve balances and exactly-once recognition")
} finally {
  sql(`begin; delete from public.clinic_course_events where org_id='${org}'; delete from public.clinic_course_packages where org_id='${org}';
    delete from public.journal_entries where org_id='${org}'; delete from public.gl_accounts where org_id='${org}';
    delete from public.organizations where id='${org}'; delete from auth.users where id='${user}'; commit;`)
}
