// Grants practitioner clinic access and synthetic chart care-team seats strictly to the single owner-role test account
// by user ID, on the 20 synthetic demo health records (HN-000101..HN-000120) only. No credential files read.
import { homedir, tmpdir } from "node:os"
import { join, resolve } from "node:path"

export const after = ["org", "clinic"]

export const OWNER_TEST_ACCOUNT_ID = "c236f7ac-1bbf-4445-a552-6dc4bf4f0ca4"
export const DEMO_SYNTHETIC_HNS = Array.from({ length: 20 }, (_, i) => `HN-${String(101 + i).padStart(6, "0")}`)

const FORBIDDEN_PORTS = new Set(["3100", "3200", "54329", "54429"])

function isInsideOrEqual(target, root) {
  const t = resolve(target), r = resolve(root)
  return t === r || t.startsWith(r + "/")
}

function assertDemoProfile({ dataDir = "", dbPort = null, env = process.env } = {}) {
  if (dbPort !== null && FORBIDDEN_PORTS.has(String(dbPort))) {
    throw new Error(`owner-test-clinic: refusing shared prod/dev port ${dbPort}`)
  }
  const home = homedir()
  if (dataDir && (isInsideOrEqual(dataDir, join(home, ".local/share/boombignose")) || isInsideOrEqual(dataDir, join(home, ".data-factory")))) {
    throw new Error(`owner-test-clinic: refusing production/dev data directory ${dataDir}`)
  }
  if (env.DEMO_SEED_ALLOW_TEST_PROFILE === "1") {
    const allowedTmp = [tmpdir(), "/tmp", "/private/tmp"]
    if (!dataDir || !allowedTmp.some((root) => isInsideOrEqual(dataDir, root))) {
      throw new Error(`owner-test-clinic: test profile dataDir must live under temp dir, got ${dataDir}`)
    }
    return
  }
  throw new Error("owner-test-clinic requires an isolated test profile")
}

const aal2Claims = (userId) => userId
  ? `select set_config('request.jwt.claim.sub', '${userId}', true), set_config('request.jwt.claims', '${JSON.stringify({ sub: userId, role: "authenticated", aal: "aal2" })}', true);`
  : `select set_config('request.jwt.claim.sub', '', true), set_config('request.jwt.claims', '', true);`

export async function grantOwnerTestClinicAccess(ctx, actingOwner) {
  const membership = await ctx.json(`select json_build_object(
    'user_id', m.user_id,
    'roles', coalesce((select array_agg(ur.role_key order by ur.role_key) from public.user_roles ur where ur.org_id = m.org_id and ur.user_id = m.user_id), '{}'::text[])
  )
  from public.memberships m
  where m.org_id = $1 and m.user_id = $2::uuid and m.role = 'owner' and m.deactivated_at is null`, [ctx.orgId, OWNER_TEST_ACCOUNT_ID])

  if (!membership?.user_id || !actingOwner) {
    return { target_user_id: OWNER_TEST_ACCOUNT_ID, present: false, granted_role: 0, care_team_added: 0 }
  }

  let grantedRole = 0
  if (!membership.roles.includes("practitioner")) {
    const nextRoles = [...new Set(["owner", ...membership.roles, "practitioner"])]
    await ctx.sql(`begin; ${aal2Claims(actingOwner)}
      select public.set_member_roles($1, $2::uuid, array(select jsonb_array_elements_text($3::jsonb)));
      ${aal2Claims(null)} commit;`, [ctx.orgId, OWNER_TEST_ACCOUNT_ID, nextRoles])
    grantedRole = 1
  }

  const missingRecords = (await ctx.json(`select coalesce(json_agg(hr.id order by hr.hn), '[]')
    from public.health_records hr
    where hr.org_id = $1
      and hr.hn = any(array(select jsonb_array_elements_text($2::jsonb)))
      and exists (select 1 from public.user_roles ur where ur.org_id = $1 and ur.user_id = $3::uuid and ur.role_key = 'practitioner')
      and not exists (select 1 from public.health_care_team t where t.org_id = $1 and t.record_id = hr.id and t.user_id = $3::uuid)`,
  [ctx.orgId, DEMO_SYNTHETIC_HNS, OWNER_TEST_ACCOUNT_ID])) || []

  if (missingRecords.length > 0) {
    await ctx.sql(`begin; ${aal2Claims(actingOwner)}
      select public.set_health_care_team($1, r::uuid, $2::uuid, true)
      from jsonb_array_elements_text($3::jsonb) r;
      ${aal2Claims(null)} commit;`, [ctx.orgId, OWNER_TEST_ACCOUNT_ID, missingRecords])
  }

  return { target_user_id: OWNER_TEST_ACCOUNT_ID, present: true, granted_role: grantedRole, care_team_added: missingRecords.length }
}

export async function seed(ctx) {
  process.umask(0o077)
  const dbPort = await ctx.json(`select to_json(inet_server_port())`)
  assertDemoProfile({ dataDir: ctx.dataDir, dbPort })
  const actingOwner = ctx.people.owner ?? OWNER_TEST_ACCOUNT_ID
  await grantOwnerTestClinicAccess(ctx, actingOwner)
  return ctx.json(`select json_build_object(
    'target_user_id', $2::text,
    'has_practitioner', exists(select 1 from public.user_roles where org_id = $1 and user_id = $2::uuid and role_key = 'practitioner'),
    'synthetic_care_team_seats', (
      select count(*) from public.health_care_team t
      join public.health_records r on r.org_id = t.org_id and r.id = t.record_id
      where t.org_id = $1 and t.user_id = $2::uuid and r.hn = any(array(select jsonb_array_elements_text($3::jsonb)))
    )
  )`, [ctx.orgId, OWNER_TEST_ACCOUNT_ID, DEMO_SYNTHETIC_HNS])
}
