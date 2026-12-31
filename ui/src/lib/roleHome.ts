// What each role opens on, and its places in the phone bar (docs/plans/phases.md, phase 1).
// This only tidies. A page the person may not open is left out, and everything else they may open stays under "All".

const STAFF_BAR = ["/my-work", "/ocr", "/self-service", "/ai"];
/** The roles that public.workflow_today answers. */
export const LEADERS = ["owner", "admin", "grp_exec", "grp_cfo", "site_exec"];

export interface RoleHome {
  roles: readonly string[];
  home: string;
  /** At most four; "All" comes after them. */
  bar: readonly string[];
  /** My work shows late and stuck work before their own. */
  lateFirst?: boolean;
}

/** The more responsible row comes first: someone with several roles gets the first one that matches. */
export const ROLE_HOMES: readonly RoleHome[] = [
  // President, executives, owner, admin
  { roles: LEADERS, home: "/today", bar: ["/today", "/my-work", "/self-service", "/ai"] },
  // HR: the staff directory, where approvers are assigned
  { roles: ["hr_manager", "hr"], home: "/hr", bar: STAFF_BAR },
  // Accounting manager, ward head, pharmacy head
  { roles: ["acct_manager", "ward_head", "pharmacy_head"], home: "/my-work", bar: STAFF_BAR, lateFirst: true },
  // Nurse, doctor, pharmacist, inpatient billing, cashier, claims officer, accountant, IT
  { roles: ["ward_nurse", "practitioner", "pharmacist", "ipd_billing", "cashier", "ar_claims_acct", "accountant", "technology_ops"], home: "/my-work", bar: STAFF_BAR },
];

/** The first row for these roles whose home they may open, with only the places they may open. */
export function roleHome(roles: readonly string[], canPath: (path: string) => boolean): RoleHome | undefined {
  const row = ROLE_HOMES.find((r) => r.roles.some((role) => roles.includes(role)) && canPath(r.home));
  return row && { ...row, bar: row.bar.filter(canPath) };
}
