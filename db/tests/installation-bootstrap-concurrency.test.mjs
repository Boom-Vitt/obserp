import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { randomUUID } from "node:crypto"
import { readFileSync, realpathSync } from "node:fs"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
const psql = ".local-stack/bin/psql"
const connection = user => ["-h", "127.0.0.1", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", user, "-d", "postgres"]
const args = connection("postgres")
const sql = (input, user = "postgres") => execFileSync(psql, connection(user), { input, encoding: "utf8" }).trim()
const original = JSON.parse(sql("select row_to_json(s) from private.installation_bootstrap s"))
const first = randomUUID(), second = randomUUID()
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
    if (Date.now() > deadline) throw new Error("First signup synchronization timed out")
    await new Promise(resolve => setTimeout(resolve, 25))
  }
}
const quotedUUID = value => {
  assert.match(value, /^[0-9a-f-]{36}$/)
  return `'${value}'::uuid`
}
try {
  sql("update private.installation_bootstrap set signup_closed=false,first_signup_user_id=null,operator_user_id=null")
  for (const id of [first, second]) {
    assert.equal(sql(`select public.installation_before_user_created('{"user":{"id":"${id}","app_metadata":{"provider":"email"}}}')`), "{}")
  }
  const one = session(`begin; set local statement_timeout='20s'; insert into auth.users(id) values('${first}'); select 'first-created';\n`)
  await waitUntil(() => one.output().includes("first-created"))
  const application = `installation-race-${randomUUID()}`
  const two = session(`begin; set local statement_timeout='20s'; set local application_name='${application}'; insert into auth.users(id) values('${second}'); commit;\n`)
  two.child.stdin.end()
  await waitUntil(() => sql(`select count(*) from pg_stat_activity where application_name='${application}' and wait_event_type='Lock'`) === "1")
  one.child.stdin.end("commit;\n")
  assert.equal((await one.done).code, 0)
  const rejected = await two.done
  assert.equal(rejected.code, 3)
  assert.match(rejected.output, /Public signup is closed/)
  assert.equal(sql(`select count(*) from auth.users where id in ('${first}','${second}')`), "1")
  assert.equal(sql("select operator_user_id::text from private.installation_bootstrap"), first)
  assert.equal(sql("select signup_closed::text from private.installation_bootstrap"), "true")
  console.log("PASS: concurrent public signups create exactly one account and one machine operator.")
} finally {
  for (const { child } of sessions) if (!child.stdin.writableEnded) child.stdin.end("rollback;\n")
  await Promise.all(sessions.map(item => item.done))
  sql(`begin;
    delete from auth.users where id in ('${first}','${second}');
    delete from private.installation_signup_candidates where user_id in ('${first}','${second}');
    update private.installation_bootstrap set signup_closed=${original.signup_closed === true},
      first_signup_user_id=${original.first_signup_user_id ? quotedUUID(original.first_signup_user_id) : "null"},
      operator_user_id=${original.operator_user_id ? quotedUUID(original.operator_user_id) : "null"};
    commit;`)
}
