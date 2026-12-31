import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { randomUUID } from "node:crypto"
import { readFileSync, realpathSync } from "node:fs"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"]
const sql = input => execFileSync(psql, args, { input, encoding: "utf8" }).trim()
assert.equal(sql("show port"), String(isolation.db))
const org = randomUUID(), user = randomUUID(), event = randomUUID()
const claims = JSON.stringify({ role: "authenticated", sub: user, aal: "aal1" })
const repair = `begin;set local statement_timeout='10s';set local role authenticated;set local request.jwt.claims='${claims}';select public.retry_ops_queue_job('${org}','${event}','outbound');commit;`
function session(input, onOutput = () => {}) {
  return new Promise((resolve, reject) => {
    const child = spawn(psql, args)
    let output = ""
    child.stdout.on("data", data => { output += data; onOutput(output) })
    child.stderr.on("data", data => { output += data })
    child.on("error", reject)
    child.on("close", code => code === 0 ? resolve(output.trim()) : reject(new Error(output)))
    child.stdin.end(input)
  })
}
try {
  sql(`insert into auth.users(id) values('${user}');
    insert into public.organizations(id,name,slug) values('${org}','Synthetic ops race','ops-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${user}','owner');
    insert into public.outbound_events(id,org_id,event_type,status,attempts,next_attempt_at) values('${event}','${org}','synthetic.race','failed',2,now()-interval '20 minutes');`)
  const results = await Promise.all(Array.from({ length: 4 }, () => session(repair)))
  assert.equal(results.filter(result => result === "t").length, 1)
  assert.equal(results.filter(result => result === "f").length, 3)
  assert.equal(sql(`select count(*) from public.audit_log where org_id='${org}' and entity_id='${event}' and action='retry_queued'`), "1")
  sql(`update public.outbound_events set status='failed',next_attempt_at=now()-interval '20 minutes' where id='${event}';`)
  let ready
  const workerReady = new Promise(resolve => { ready = resolve })
  const worker = session(`begin;set local statement_timeout='10s';set local role service_role;set local request.jwt.claims='{"role":"service_role"}';
    select public.claim_outbound_events(10,120);select 'worker-claimed';select pg_sleep(1);commit;`, output => { if (output.includes("worker-claimed")) ready() })
  await Promise.race([workerReady, worker.then(() => { throw new Error("Worker finished without acquiring its lease") })])
  const refused = await session(repair)
  await worker
  assert.equal(refused, "f")
  assert.equal(sql(`select (attempts=3 and lease_token is not null and lease_expires_at>now())::text from public.outbound_events where id='${event}'`), "true")
  assert.equal(sql(`select count(*) from public.audit_log where org_id='${org}' and entity_id='${event}' and action='retry_queued'`), "1")
  console.log("PASS concurrent repairs queue once; a worker lease wins without losing attempts or adding repair audits")
} finally {
  sql(`delete from public.organizations where id='${org}';delete from auth.users where id='${user}';`)
}
