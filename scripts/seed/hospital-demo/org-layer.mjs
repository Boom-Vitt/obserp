// The hospital pack's organisation layer, shared by load.mjs and scripts/seed/demo-all: branches, sites,
// departments, seats, seed accounts (bcrypt password, verified TOTP factor, display name), memberships,
// catalog roles, HR records (department and position), reporting lines, two-signature site role bindings, approvers and leave days. The kernel has no member, org-chart or
// role-binding API for these, so they are one admin-role transaction. Idempotent.
import { emailOf, sqlArr, sqlJSON, sqlLit, stableId } from "./lib.mjs"

// sql: a psqlRunner. signup: the fixture-only owner exists (it signed up through the app).
export async function orgLayer(sql, { org, orgId, accounts, signup = false }) {
  const deptId = (code) => stableId(orgId, "hospital-demo", "dept", code)
  const staff = org.staff.filter((s) => !(s.fixture_only && !signup))
  const existingUsers = await sqlJSON(sql, `select coalesce(json_object_agg(lower(email), id), '{}') from auth.users
    where lower(email) in (${staff.map((s) => sqlLit(emailOf(org, s.key).toLowerCase())).join(",")})`)
  const userId = Object.fromEntries(staff.map((s) => [s.key, existingUsers[emailOf(org, s.key).toLowerCase()] || stableId("hospital-demo", "user", emailOf(org, s.key))]))

  const out = ["begin;"]
  out.push(`insert into public.org_branches(org_id, branch_code, name, address, active) values ${org.branches.map((b) =>
    `(${sqlLit(orgId)}, ${sqlLit(b.code)}, ${sqlLit(b.name)}, ${sqlLit(b.address)}, true)`).join(",")}
    on conflict (org_id, branch_code) do update set name = excluded.name, address = excluded.address, active = true;`)
  out.push(`insert into public.org_sites(org_id, site_code, name) values ${org.branches.map((b) => `(${sqlLit(orgId)}, ${sqlLit(b.code)}, ${sqlLit(b.name)})`).join(",")}
    on conflict (org_id, site_code) do update set name = excluded.name;`)
  out.push(`insert into public.org_departments(id, org_id, name, name_th) values ${org.departments.map((d) =>
    `(${sqlLit(deptId(d.code))}, ${sqlLit(orgId)}, ${sqlLit(d.name)}, ${sqlLit(d.name_th)})`).join(",")}
    on conflict (id) do update set name = excluded.name, name_th = excluded.name_th;`)
  out.push(`insert into public.hospital_department_catalog(org_id, department_code, name) values ${org.departments.map((d) =>
    `(${sqlLit(orgId)}, ${sqlLit(d.code)}, ${sqlLit(d.name_th)})`).join(",")}
    on conflict (org_id, department_code) do update set name = excluded.name;`)
  // Vacant seats for every position; staff get their own seat below.
  out.push(`insert into public.org_positions(id, org_id, department_id, title, title_th) values ${org.departments.flatMap((d) => d.positions.map(([en, th]) =>
    `(${sqlLit(stableId(orgId, "hospital-demo", "pos", d.code, en))}, ${sqlLit(orgId)}, ${sqlLit(deptId(d.code))}, ${sqlLit(en)}, ${sqlLit(th)})`)).join(",")}
    on conflict (id) do update set department_id = excluded.department_id, title = excluded.title, title_th = excluded.title_th;`)
  staff.forEach((s, i) => {
    const id = userId[s.key], email = emailOf(org, s.key), acct = accounts.accounts[s.key]
    if (!(s.fixture_only && signup)) {
      out.push(`insert into auth.users(id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
        select ${sqlLit(id)}, ${sqlLit(email)}, crypt(${sqlLit(accounts.password)}, gen_salt('bf', 10)), now(), '{"segment":"clinic","hospital_demo":true}'::jsonb
        where not exists (select 1 from auth.users where lower(email) = lower(${sqlLit(email)}));`)
      out.push(`update auth.users set encrypted_password = crypt(${sqlLit(accounts.password)}, gen_salt('bf', 10))
        where id = ${sqlLit(id)} and encrypted_password is distinct from crypt(${sqlLit(accounts.password)}, encrypted_password);`)
      out.push(`insert into public.memberships(org_id, user_id, role) values (${sqlLit(orgId)}, ${sqlLit(id)}, ${sqlLit(s.role)}::public.role_enum)
        on conflict (user_id, org_id) do update set role = excluded.role where memberships.role is distinct from excluded.role;`)
      out.push(`update auth.mfa_factors set secret = ${sqlLit(acct.totp)}, updated_at = now() where user_id = ${sqlLit(id)} and friendly_name = 'hospital-demo seed' and secret is distinct from ${sqlLit(acct.totp)};
        insert into auth.mfa_factors(id, user_id, friendly_name, factor_type, status, secret, created_at, updated_at)
        select gen_random_uuid(), ${sqlLit(id)}, 'hospital-demo seed', 'totp', 'verified', ${sqlLit(acct.totp)}, now(), now()
        where not exists (select 1 from auth.mfa_factors where user_id = ${sqlLit(id)} and status = 'verified');`)
    }
    // Rosters, payslips and the org chart show the profile name; without it they show the e-mail address.
    out.push(`update public.profiles set full_name = ${sqlLit(s.name)} where id = ${sqlLit(id)} and full_name is distinct from ${sqlLit(s.name)};`)
    for (const role of s.roles) out.push(`insert into public.user_roles(org_id, user_id, role_key) values (${sqlLit(orgId)}, ${sqlLit(id)}, ${sqlLit(role)}) on conflict do nothing;`)
    const [title, titleTh] = s.position_title || org.departments.find((d) => d.code === s.dept).positions.find(([en]) => en === s.position)
    out.push(`insert into public.org_positions(id, org_id, department_id, title, title_th, user_id) values
      (${sqlLit(stableId(orgId, "hospital-demo", "seat", s.key))}, ${sqlLit(orgId)}, ${s.dept ? sqlLit(deptId(s.dept)) : "null"}, ${sqlLit(title)}, ${sqlLit(titleTh)}, ${sqlLit(id)})
      on conflict (id) do update set department_id = excluded.department_id, title = excluded.title, title_th = excluded.title_th, user_id = excluded.user_id;`)
    out.push(`insert into public.hr_ssf_employees(id, org_id, member_id, employee_code, full_name, hire_date, home_branch, hospital_note) values
      (${sqlLit(stableId(orgId, "hospital-demo", "employee", s.key))}, ${sqlLit(orgId)}, ${sqlLit(id)}, ${sqlLit("HDG-" + String(i + 1).padStart(3, "0"))}, ${sqlLit(s.name)}, date '2024-01-02', ${sqlLit(s.branch)}, 'บุคลากรสมมติ ชุดข้อมูลสาธิต')
      on conflict (id) do update set member_id = excluded.member_id, full_name = excluded.full_name, home_branch = excluded.home_branch;`)
    // The staff directory (/hr) reads department and position from the HR record; group and site executives have no department.
    const dept = org.departments.find((d) => d.code === s.dept)
    out.push(`insert into public.hr_employee_records(org_id, employee_id, department, position) values
      (${sqlLit(orgId)}, ${sqlLit(stableId(orgId, "hospital-demo", "employee", s.key))}, ${sqlLit(dept ? dept.name_th : "ฝ่ายบริหาร")}, ${sqlLit(titleTh)})
      on conflict (org_id, employee_id) do update set department = excluded.department, position = excluded.position, updated_at = now();`)
  })
  // Reporting lines: every other seat in a department reports to its head seat (the department's first position), held
  // or vacant, so the org chart can name each department's head.
  for (const d of org.departments) {
    const holder = staff.find((s) => s.dept === d.code && s.position === d.positions[0][0])
    const head = holder ? stableId(orgId, "hospital-demo", "seat", holder.key) : stableId(orgId, "hospital-demo", "pos", d.code, d.positions[0][0])
    out.push(`update public.org_positions set reports_to = null where id = ${sqlLit(head)} and reports_to is not null;
      update public.org_positions set reports_to = ${sqlLit(head)} where org_id = ${sqlLit(orgId)} and department_id = ${sqlLit(deptId(d.code))}
        and id <> ${sqlLit(head)} and reports_to is distinct from ${sqlLit(head)};`)
  }
  // Branch bindings need two signatures (private.check_binding_signatures): the KB admin proposes and the seed group
  // executive approves (the CFO approves the executive's own), so no real account in the workspace is named as a signer.
  // The group's executive and CFO lead every branch and the HR director looks after its people; everyone else works at their own.
  const bound = staff.filter((s) => s.roles.length)
  out.push(claims(userId.kbadmin))
  for (const s of bound) for (const role of s.roles) out.push(`insert into public.staff_role_bindings(org_id, user_id, role_key, site_codes, department_codes, requested_by)
    values (${sqlLit(orgId)}, ${sqlLit(userId[s.key])}, ${sqlLit(role)}, ${sqlArr(role.startsWith("grp_") || role === "hr_manager" ? org.branches.map((b) => b.code) : [s.branch])}, ${sqlArr(s.dept ? [s.dept] : [])}, ${sqlLit(userId.kbadmin)}) on conflict do nothing;`)
  for (const approver of ["exec", "cfo"]) {
    const signed = bound.filter((s) => (s.key === "exec") === (approver === "cfo"))
    out.push(claims(userId[approver]))
    out.push(`update public.staff_role_bindings set active = true, approved_by = ${sqlLit(userId[approver])}
      where org_id = ${sqlLit(orgId)} and not active and requested_by = ${sqlLit(userId.kbadmin)} and user_id in (${signed.map((s) => sqlLit(userId[s.key])).join(",")});`)
  }
  // Who approves each person's expenses and leave, set as the KB admin through the function the app uses. "owner" is the
  // workspace's own owner, who is not a seed account in an existing workspace. A leave quota set before stays as it is.
  const member = (key) => key === "owner"
    ? `(select user_id from public.memberships where org_id = ${sqlLit(orgId)} and role = 'owner' and deactivated_at is null order by created_at, user_id limit 1)`
    : `${sqlLit(userId[key])}::uuid`
  const year = "extract(year from now() at time zone 'Asia/Bangkok')::integer"
  // Nobody sets their own approver or leave days, so the owner sets the KB admin's.
  const asOwner = `select set_config('request.jwt.claim.sub', o.id::text, true), set_config('request.jwt.claims', json_build_object('sub', o.id, 'role', 'authenticated')::text, true) from (select ${member("owner")} as id) o;`
  for (const s of staff) out.push(s.key === "kbadmin" ? asOwner : claims(userId.kbadmin), `select public.hr_set_leave_allowance(${sqlLit(orgId)}, p.employee, ${year}, p.approver, null)
    from (select ${member(s.key)} as employee, ${member(s.approver)} as approver) p
    where not exists (select 1 from public.hr_leave_allowances a where a.org_id = ${sqlLit(orgId)} and a.employee_id = p.employee and a.year = ${year} and a.manager_id = p.approver);`)
  // This year's annual leave days and the kinds of leave everyone has, made up for the demo and only where none is set.
  for (const s of staff) {
    out.push(s.key === "kbadmin" ? asOwner : claims(userId.kbadmin), `select public.hr_set_leave_quota(${sqlLit(orgId)}, p.employee, ${year}, ${Number(s.leave_days)}) from (select ${member(s.key)} as employee) p
      where not exists (select 1 from public.hr_leave_allowances a where a.org_id = ${sqlLit(orgId)} and a.employee_id = p.employee and a.year = ${year} and not a.approver_only);`)
  }
  out.push(claims(userId.kbadmin))
  for (const t of org.leave_types) out.push(`select public.hr_set_leave_type(${sqlLit(orgId)}, ${sqlLit(t.name)}, ${Number(t.days)})
    where not exists (select 1 from public.hr_leave_types where org_id = ${sqlLit(orgId)} and name = ${sqlLit(t.name)});`)
  out.push(claims(null))
  out.push("commit;")
  return { staff, userId, deptId, text: out.join("\n") }
}

// Act as one account inside the admin transaction, so auth.uid() and the signature checks see it; null clears it.
export const claims = (id) => id
  ? `select set_config('request.jwt.claim.sub', ${sqlLit(id)}, true), set_config('request.jwt.claims', ${sqlLit(JSON.stringify({ sub: id, role: "authenticated" }))}, true);`
  : `select set_config('request.jwt.claim.sub', '', true), set_config('request.jwt.claims', '', true);`
