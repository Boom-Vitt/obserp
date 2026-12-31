// Organisation, branches and people: the hospital pack's organisation layer (4 branches, 20 departments, 41
// seed staff with catalog roles and site bindings), plus one synthetic general employee for QA sign-in.
// The QA employee's password and TOTP seed are created once and kept only in the profile's secret store,
// <data>.secrets/qa-employee.json (mode 0600), never in the repository or a report.
import { randomBytes } from "node:crypto"
import { existsSync, readFileSync, writeFileSync } from "node:fs"
import { base32 } from "../../hospital-demo/lib.mjs"
import { orgLayer } from "../../hospital-demo/org-layer.mjs"
import { qaEmail } from "../lib.mjs"

// A housekeeping clerk at สาขา 1 with only the self-service catalog role (leave, expenses, requisitions, tickets).
const QA = { name: "คุณมานพ ใช้งานดี (QA)", branch: "00001", dept: "HK", role: "dept_requester", title: ["Housekeeping Clerk", "เจ้าหน้าที่ธุรการแม่บ้าน"] }

export async function seed(ctx) {
  const layer = await orgLayer(ctx.sql, { org: ctx.org, orgId: ctx.orgId, accounts: ctx.accounts })
  await ctx.sql(layer.text)

  const file = ctx.dataDir + ".secrets/qa-employee.json"
  const secret = existsSync(file) ? JSON.parse(readFileSync(file, "utf8"))
    : { email: qaEmail(ctx.org), password: "Qa!" + randomBytes(18).toString("base64url"), totp: base32(randomBytes(20)), org_slug: ctx.orgSlug }
  if (!existsSync(file)) writeFileSync(file, JSON.stringify(secret, null, 2) + "\n", { mode: 0o600 })
  const qa = (await ctx.json(`select to_json(id) from auth.users where lower(email) = lower($1)`, [secret.email])) ?? ctx.id("user", secret.email)
  const { kbadmin, exec } = layer.userId
  await ctx.sql(`begin;
    insert into auth.users(id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
      select $1, $2, crypt($3, gen_salt('bf', 10)), now(), '{"segment":"clinic","demo_all_qa":true}'::jsonb
      where not exists (select 1 from auth.users where lower(email) = lower($2));
    update auth.users set encrypted_password = crypt($3, gen_salt('bf', 10)) where id = $1 and encrypted_password is distinct from crypt($3, encrypted_password);
    update auth.mfa_factors set secret = $4, updated_at = now() where user_id = $1 and friendly_name = 'demo-all qa' and secret is distinct from $4;
    insert into auth.mfa_factors(id, user_id, friendly_name, factor_type, status, secret, created_at, updated_at)
      select gen_random_uuid(), $1, 'demo-all qa', 'totp', 'verified', $4, now(), now()
      where not exists (select 1 from auth.mfa_factors where user_id = $1 and status = 'verified');
    insert into public.memberships(org_id, user_id, role) values ($5, $1, 'member') on conflict (user_id, org_id) do nothing;
    update public.profiles set full_name = $6 where id = $1 and full_name is distinct from $6;
    insert into public.user_roles(org_id, user_id, role_key) values ($5, $1, $7) on conflict do nothing;
    insert into public.org_positions(id, org_id, department_id, title, title_th, user_id) values ($8, $5, $9, $10, $11, $1)
      on conflict (id) do update set department_id = excluded.department_id, title = excluded.title, title_th = excluded.title_th, user_id = excluded.user_id;
    insert into public.hr_ssf_employees(id, org_id, member_id, employee_code, full_name, hire_date, home_branch, hospital_note)
      values ($12, $5, $1, 'QA-001', $6, date '2025-03-03', $13, 'บัญชีทดสอบ QA สมมติ ชุดข้อมูลสาธิต')
      on conflict (id) do update set member_id = excluded.member_id, full_name = excluded.full_name, home_branch = excluded.home_branch;
    ${ctx.claims(kbadmin)}
    insert into public.staff_role_bindings(org_id, user_id, role_key, site_codes, department_codes, requested_by)
      values ($5, $1, $7, array[$13], array[$14], $15) on conflict do nothing;
    ${ctx.claims(exec)}
    update public.staff_role_bindings set active = true, approved_by = $16 where org_id = $5 and user_id = $1 and role_key = $7 and not active;
    ${ctx.claims(null)}
    commit;`, [qa, secret.email, secret.password, secret.totp, ctx.orgId, QA.name, QA.role,
    ctx.id("seat", "qa"), layer.deptId(QA.dept), QA.title[0], QA.title[1], ctx.id("employee", "qa"), QA.branch, QA.dept, kbadmin, exec])
  ctx.log(`QA employee ${secret.email}; secret in ${file}`)

  return ctx.json(`select json_build_object('branches', (select count(*) from public.org_branches where org_id = $1),
    'members', (select count(*) from public.memberships where org_id = $1),
    'hr_employees', (select count(*) from public.hr_ssf_employees where org_id = $1),
    'qa_employee', (select count(*) from public.staff_role_bindings where org_id = $1 and user_id = $2 and active))`, [ctx.orgId, qa])
}
