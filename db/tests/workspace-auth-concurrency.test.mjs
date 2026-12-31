import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { randomUUID } from "node:crypto"
import { readFileSync, realpathSync } from "node:fs"

assert.equal(process.env.GITHUB_ACTIONS, "true")
const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
assert.ok(isolation.db >= 55000 && isolation.db < 60000)
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"]
const sql = input => execFileSync(psql, args, { input, encoding: "utf8" }).trim()
assert.equal(sql("show port"), String(isolation.db))
const org = randomUUID(), owner = randomUUID(), successor = randomUUID()
const name = `Synthetic authentication race ${org}`
const actor = `set local role authenticated;set local request.jwt.claims='${JSON.stringify({ sub: owner, role: "authenticated", aal: "aal2" })}';`
const sessions = []

function session(command, label, hold = false) {
  const child = spawn(psql, args)
  let output = "", ready
  const locked = new Promise(resolve => { ready = resolve })
  const run = { child, closed: false, locked }
  run.done = new Promise((resolve, reject) => {
    child.on("error", reject)
    child.stdout.on("data", data => { output += data; if (output.includes("TEST_READY")) ready(true) })
    child.stderr.on("data", data => { output += data })
    child.on("close", code => { run.closed = true; ready(false); resolve({ code, output }) })
  })
  sessions.push(run)
  child.stdin.write(`begin;set local statement_timeout='12s';set local application_name='${label}';${command};select 'TEST_READY';\n`)
  if (!hold) child.stdin.end("commit;\n")
  return run
}

async function waitForLock(run, label) {
  for (let attempt = 0; attempt < 120; attempt++) {
    assert.equal(run.closed, false, `${label} completed before serialization`)
    if (sql(`select exists(select 1 from pg_stat_activity where application_name='${label}' and wait_event_type='Lock')`) === "t") return
    await new Promise(resolve => setTimeout(resolve, 25))
  }
  assert.fail(`${label} did not wait for its concurrent transaction`)
}

try {
  sql(`begin;
    insert into auth.users(id) values('${owner}'),('${successor}');
    insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
      values('${randomUUID()}','${owner}','totp','verified',now(),now());
    insert into public.organizations(id,name,slug) values('${org}','${name}','auth-race-${org}');
    insert into public.memberships(org_id,user_id,role) values('${org}','${owner}','owner'),('${org}','${successor}','member');
    ${actor}
    select public.set_workspace_sso_policy('${org}',false,false,false,'sales');commit;`)

  const holder = session(`select 1 from public.workspace_sso where org_id='${org}' for update`, `policy-holder-${org}`, true)
  assert.equal(await holder.locked, true)
  const policyName = `policy-change-${org}`
  const policy = session(`${actor}select public.set_workspace_sso_policy('${org}',false,true,false,'sales')`, policyName)
  await waitForLock(policy, policyName)
  const transferName = `owner-transfer-${org}`
  const transfer = session(`${actor}select public.transfer_workspace_ownership('${org}','${successor}','${name}')`, transferName)
  await waitForLock(transfer, transferName)
  holder.child.stdin.end("commit;\n")
  for (const run of [holder, policy, transfer]) {
    const result = await run.done
    assert.equal(result.code, 0, result.output)
  }
  assert.equal(sql(`select role from public.memberships where org_id='${org}' and user_id='${owner}'`), "admin")
  assert.equal(sql(`select jit_enabled from public.workspace_sso where org_id='${org}'`), "t")
  assert.throws(() => sql(`begin;${actor}select public.set_workspace_sso_policy('${org}',false,false,false,'sales');commit;`), /Only a verified workspace owner can configure SSO/)
  console.log("PASS policy change holds ownership until commit; transfer waits and the former owner cannot change authentication policy")
} finally {
  for (const run of sessions) if (!run.child.stdin.writableEnded) run.child.stdin.end("rollback;\n")
  await Promise.allSettled(sessions.map(run => run.done))
  sql(`delete from public.organizations where id='${org}';delete from auth.users where id in('${owner}','${successor}');`)
}
