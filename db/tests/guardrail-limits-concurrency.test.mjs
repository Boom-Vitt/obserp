import assert from "node:assert/strict"
import { execFileSync, spawn } from "node:child_process"
import { readFileSync, realpathSync } from "node:fs"
import { randomBytes } from "node:crypto"

const isolation = JSON.parse(readFileSync(".local-stack/isolation.json", "utf8"))
assert.equal(isolation.root, realpathSync(process.cwd()))
const psql = ".local-stack/bin/psql"
const args = ["-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "postgres"]
const key = randomBytes(32).toString("hex")
const sql = input => execFileSync(psql, args, { input, encoding: "utf8" }).trim()
assert.equal(sql("show port"), String(isolation.db))
const session = () => new Promise((resolve, reject) => {
  const child = spawn(psql, args)
  let output = ""
  child.stdout.on("data", data => { output += data })
  child.stderr.on("data", data => { output += data })
  child.on("error", reject)
  child.on("close", code => code === 0 ? resolve(JSON.parse(output.trim())) : reject(new Error(output)))
  child.stdin.end(`begin;set local statement_timeout='10s';set local role service_role;select public.consume_guardrail_limit('pairing','${key}');commit;`)
})
try {
  const decisions = (await Promise.all(Array.from({ length: 4 }, async () => {
    const output = []
    for (let i = 0; i < 10; i++) output.push(await session())
    return output
  }))).flat()
  assert.equal(decisions.filter(result => result.ok).length, 30)
  assert.equal(decisions.filter(result => !result.ok).length, 10)
  assert.equal(decisions.filter(result => !result.ok && result.first).length, 1)
  assert.equal(sql(`select requests from private.guardrail_limits where scope='pairing' and key_hash='${key}'`), "32")
  console.log("PASS separate app sessions share one atomic limit and one first-refusal decision")
} finally {
  sql(`delete from private.guardrail_limits where scope='pairing' and key_hash='${key}'`)
}
