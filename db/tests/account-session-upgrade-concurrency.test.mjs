import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { randomUUID } from "node:crypto"
import { readFileSync, realpathSync } from "node:fs"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()), "Use this worktree's disposable test stack")
assert.ok(Number.isInteger(isolation.db) && isolation.db >= 55000 && isolation.db < 60000)
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", process.env.PGUSER || "postgres", "-d", "postgres"]
const sql = input => execFileSync(psql, args, { input, encoding: "utf8" }).trim()
assert.equal(sql("show port"), String(isolation.db))
const migration = readFileSync("db/migrations/20261201130000_account_device_alerts.sql", "utf8")
const prefix = migration.slice(0, migration.indexOf("create table private.native_session_accounts"))
assert.match(prefix, /begin;[\s\S]*lock table auth\.sessions in share row exclusive mode;/i)
const user = randomUUID(), session = randomUUID(), name = `native-upgrade-${randomUUID()}`
sql(`insert into auth.users(id) values('${user}');`)
const holder = spawn(psql, args)
let output = ""
const held = new Promise((resolve, reject) => {
  holder.stdout.on("data", chunk => { output += chunk; if (output.includes("UPGRADE_LOCKED")) resolve() })
  holder.on("error", reject)
  holder.on("close", code => reject(new Error(`Upgrade lock exited early (${code})`)))
})
const finished = new Promise((resolve, reject) => {
  holder.on("error", reject)
  holder.on("close", code => code === 0 ? resolve() : reject(new Error(`Upgrade lock failed (${code})`)))
})
holder.stdin.write(`${prefix}\nselect 'UPGRADE_LOCKED';\n`)
let writer
try {
  await held
  writer = spawn(psql, args)
  let diagnostic = ""
  writer.stderr.on("data", chunk => { diagnostic += chunk })
  const inserted = new Promise((resolve, reject) => {
    writer.on("error", reject)
    writer.on("close", code => code === 0 ? resolve() : reject(new Error(diagnostic)))
  })
  writer.stdin.end(`set statement_timeout='15s';set application_name='${name}';insert into auth.sessions(id,user_id,created_at) values('${session}','${user}',now());`)
  let blocked = false
  for (let attempt = 0; attempt < 100; attempt++) {
    if (sql(`select exists(select 1 from pg_stat_activity where application_name='${name}' and wait_event_type='Lock')`) === "t") { blocked = true; break }
    await new Promise(resolve => setTimeout(resolve, 50))
  }
  assert.ok(blocked, "A native sign-in must wait throughout the migration backfill window")
  holder.stdin.end("commit;\n")
  await finished
  await inserted
  assert.equal(sql(`select count(*) from private.native_session_accounts where user_id='${user}'`), "1")
  assert.equal(sql(`begin;set local role authenticated;select set_config('request.jwt.claims','{"sub":"${user}","role":"authenticated","session_id":"${session}","aal":"aal1"}',true);select revoked_count from public.revoke_my_sessions(null);commit;`).split("\n").at(-1), "1")
  assert.equal(sql(`begin;set local role authenticated;select set_config('request.jwt.claims','{"sub":"${user}","role":"authenticated","aal":"aal1"}',true);select private.session_assurance_allowed();rollback;`).split("\n").at(-1), "f", "Revocation cannot downgrade an overlapping sign-in to external-only access")
  console.log("PASS native sign-in waits for the migration lock, retains account history, and rejects sessionless access after revoke-all")
} finally {
  if (!holder.stdin.writableEnded) holder.stdin.end("rollback;\n")
  await finished.catch(() => {})
  if (writer && writer.exitCode === null) writer.kill()
  sql(`delete from auth.users where id='${user}';`)
}
