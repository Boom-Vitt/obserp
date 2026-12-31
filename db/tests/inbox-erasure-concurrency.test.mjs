import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { randomUUID } from "node:crypto"

const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"]
const sql = input => execFileSync(psql, args, { input, encoding: "utf8" }).trim()
const org = randomUUID(), owner = randomUUID(), client = randomUUID(), contact = randomUUID(), deal = randomUUID()
const sessions = []
function session(input) {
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
async function waitUntil(check) {
  const deadline = Date.now() + 15000
  while (!check()) {
    if (Date.now() > deadline) throw new Error("Inbox erasure synchronization timed out")
    await new Promise(resolve => setTimeout(resolve, 25))
  }
}
try {
  sql(`begin;
    insert into auth.users(id) values('${owner}');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic inbox erasure race','synthetic-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner');
    insert into public.clients(id,org_id,name,updated_at) values('${client}','${org}','Synthetic expired lead',now()-interval '400 days');
    insert into public.contacts(id,org_id,client_id,name,updated_at) values('${contact}','${org}','${client}','Synthetic expired contact',now()-interval '400 days');
    insert into public.deals(id,org_id,client_id,title,stage,updated_at) values('${deal}','${org}','${client}','Synthetic expired deal','lead',now()-interval '400 days');
    insert into public.personal_data_retention(org_id,category,retain_days) values('${org}','leads',365);
    commit;`)
  const commands = [
    `select set_config('request.jwt.claims','{"role":"service_role"}',true); set local role service_role; select public.purge_personal_data(200,false);`,
    `select set_config('request.jwt.claims','{"role":"authenticated","aal":"aal2","sub":"${owner}"}',true); set local role authenticated; select public.run_personal_data_retention('${org}',false);`,
  ]
  for (const command of commands) {
    const holder = session(`begin; set local statement_timeout='20s'; select id from public.organizations where id='${org}' for update; select 'org-locked';\n`)
    await waitUntil(() => holder.output().includes("org-locked"))
    const application = `inbox-erasure-race-${randomUUID()}`
    const worker = session(`begin; set local statement_timeout='20s'; set local application_name='${application}'; ${command} rollback;\n`)
    worker.child.stdin.end()
    await waitUntil(() => sql(`select count(*) from pg_stat_activity where application_name='${application}' and wait_event_type='Lock'`) === "1")
    assert.equal(sql(`begin; select id from public.clients where id='${client}' for update nowait; rollback;`), client)
    holder.child.stdin.end("rollback;\n")
    assert.equal((await holder.done).code, 0)
    const result = await worker.done
    assert.equal(result.code, 0, result.output)
  }
  console.log("PASS: manual and actorless scheduled retention wait for the organization before locking a client.")
} finally {
  for (const { child } of sessions) if (!child.stdin.writableEnded) child.stdin.end("rollback;\n")
  await Promise.all(sessions.map(s => s.done))
  sql(`begin; delete from public.organizations where id='${org}'; delete from auth.users where id='${owner}'; commit;`)
}
