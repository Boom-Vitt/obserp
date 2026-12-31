// Owner-role test account clinic access seed tests: single-ID target check, synthetic HN bounds,
// zero-write idempotence, and (with DEMO_ALL_TEST_PG_PORT + DEMO_ALL_TEST_DATA) run-twice Postgres check.
import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { createServer } from "node:net"
import { join } from "node:path"
import test from "node:test"
import { partsDir } from "./lib.mjs"
import { DEMO_SYNTHETIC_HNS, grantOwnerTestClinicAccess, OWNER_TEST_ACCOUNT_ID } from "./parts/owner-test-clinic.mjs"

const FORBIDDEN = new Set([3100, 3200, 3210, 54329, 54339, 54429])
async function closedPort() {
  for (;;) {
    const port = await new Promise((ok, fail) => {
      const srv = createServer()
      srv.once("error", fail)
      srv.listen(0, "127.0.0.1", () => {
        const p = srv.address().port
        srv.close((err) => (err ? fail(err) : ok(p)))
      })
    })
    if (!FORBIDDEN.has(port)) return port
  }
}

test("targets only the owner-role test account ID and the 20 synthetic demo HNs", () => {
  assert.equal(OWNER_TEST_ACCOUNT_ID, "c236f7ac-1bbf-4445-a552-6dc4bf4f0ca4")
  assert.equal(DEMO_SYNTHETIC_HNS.length, 20)
  assert.equal(DEMO_SYNTHETIC_HNS[0], "HN-000101")
  assert.equal(DEMO_SYNTHETIC_HNS[19], "HN-000120")
})

test("skips when owner-role test account is absent, grants once when missing, and stays a no-op on rerun", async () => {
  const orgId = "a0000000-0000-0000-0000-000000000001"
  const actingOwner = "b0000000-0000-0000-0000-000000000001"
  const syntheticRecordIds = DEMO_SYNTHETIC_HNS.map((_, i) => `10000000-0000-4000-8000-${String(i + 101).padStart(12, "0")}`)

  // 1. Absent test account -> 0 writes (never widens to other owner accounts).
  const absentWrites = []
  const absentCtx = {
    orgId,
    json: async () => null,
    sql: async (text, params) => { absentWrites.push({ text, params }) },
  }
  assert.deepEqual(await grantOwnerTestClinicAccess(absentCtx, actingOwner), {
    target_user_id: OWNER_TEST_ACCOUNT_ID,
    present: false,
    granted_role: 0,
    care_team_added: 0,
  })
  assert.equal(absentWrites.length, 0)

  // 2. Present test account missing practitioner and care team -> grants role + 20 synthetic charts only.
  let roles = ["owner"]
  const seats = new Set()
  const writes = []
  const makeCtx = () => ({
    orgId,
    json: async (text, params) => {
      if (text.includes("from public.memberships m")) {
        assert.equal(params[1], OWNER_TEST_ACCOUNT_ID)
        return { user_id: OWNER_TEST_ACCOUNT_ID, roles: [...roles] }
      }
      if (text.includes("from public.health_records hr")) {
        assert.deepEqual(params[1], DEMO_SYNTHETIC_HNS)
        assert.equal(params[2], OWNER_TEST_ACCOUNT_ID)
        return roles.includes("practitioner") ? syntheticRecordIds.filter((id) => !seats.has(id)) : []
      }
      return null
    },
    sql: async (text, params) => {
      writes.push({ text, params })
      if (text.includes("set_member_roles")) {
        assert.equal(params[1], OWNER_TEST_ACCOUNT_ID)
        roles = [...params[2]]
      } else if (text.includes("set_health_care_team")) {
        assert.equal(params[1], OWNER_TEST_ACCOUNT_ID)
        for (const id of params[2]) seats.add(id)
      }
    },
  })

  assert.deepEqual(await grantOwnerTestClinicAccess(makeCtx(), actingOwner), {
    target_user_id: OWNER_TEST_ACCOUNT_ID,
    present: true,
    granted_role: 1,
    care_team_added: 20,
  })
  assert.equal(writes.length, 2)
  assert.deepEqual(roles, ["owner", "practitioner"])
  assert.equal(seats.size, 20)

  // 3. Rerun writes nothing.
  assert.deepEqual(await grantOwnerTestClinicAccess(makeCtx(), actingOwner), {
    target_user_id: OWNER_TEST_ACCOUNT_ID,
    present: true,
    granted_role: 0,
    care_team_added: 0,
  })
  assert.equal(writes.length, 2)
})

test("run-twice Postgres idempotence check", { skip: !process.env.DEMO_ALL_TEST_PG_PORT && "set DEMO_ALL_TEST_PG_PORT and DEMO_ALL_TEST_DATA" }, async () => {
  const port = process.env.DEMO_ALL_TEST_PG_PORT, data = process.env.DEMO_ALL_TEST_DATA
  const psql = "/Applications/obserp.app/Contents/Resources/bundle/postgres/bin/psql"
  const origin = process.env.DEMO_ALL_TEST_ORIGIN ?? `http://127.0.0.1:${await closedPort()}`
  const audit = () => execFileSync(psql, ["-X", "-At", "-h", "127.0.0.1", "-p", port, "-U", "boombignose", "-d", "boombignose", "-c", "select count(*) from public.audit_log"], { encoding: "utf8" }).trim()
  const load = () => JSON.parse(execFileSync("node", [join(partsDir, "..", "load.mjs"), "--origin", origin, "--pg-port", port, "--org-slug", "nose-demo", "--data", data, "--only", "owner-test-clinic"], {
    encoding: "utf8",
    stdio: ["ignore", "pipe", "ignore"],
    env: { ...process.env, DEMO_SEED_ALLOW_TEST_PROFILE: "1" },
  }))
  const first = load(), before = audit()
  assert.deepEqual(load(), first)
  assert.equal(audit(), before)
})
