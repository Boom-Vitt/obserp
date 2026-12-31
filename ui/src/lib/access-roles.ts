export interface AccessRole {
  key: string;
  en: string;
  th: string;
}

const sections = [
  { en: "Workspace governance", th: "เจ้าของและผู้ดูแลบริษัท", keys: ["owner", "admin"] },
  { en: "Technology & operations", th: "เทคโนโลยีและปฏิบัติการ", keys: ["technology_ops", "hr", "warehouse", "member"] },
  { en: "Finance & sales", th: "การเงินและงานขาย", keys: ["accountant", "ipd_billing", "cashier", "sales", "telesale"] },
  { en: "Clinical services", th: "บริการคลินิก", keys: ["clinic_staff", "practitioner", "ward_nurse", "ward_head", "pharmacist", "pharmacy_head"] },
];

export function groupAccessRoles(roles: AccessRole[]) {
  const remaining = new Map(roles.map((role) => [role.key, role]));
  const groups = sections.map(({ en, th, keys }) => {
    const items: AccessRole[] = [];
    for (const key of keys) {
      const role = remaining.get(key);
      if (role) {
        items.push(role);
        remaining.delete(key);
      }
    }
    return { en, th, items };
  });
  groups.push({ en: "Other workspace roles", th: "บทบาทอื่นของบริษัท", items: [...remaining.values()] });
  return groups.filter((group) => group.items.length > 0);
}

// The server still calls technology_ops "Technology operations"; the product names it the IT / AI admin seat.
export const withItLabel = <R extends AccessRole>(role: R): R =>
  role.key === "technology_ops" ? { ...role, en: "IT Operations", th: "ฝ่ายปฏิบัติการ IT" } : role;

const tags: Record<string, [string, string, string]> = {
  owner: ["OWNER", "เจ้าของระบบ", "Workspace owner"],
  technology_ops: ["IT ADMIN", "ฝ่าย IT", "IT & AI"],
  admin: ["ADMIN", "ผู้ดูแลระบบ", "Administrator"],
};

/** The large role tag for the signed-in user, e.g. "OWNER · เจ้าของระบบ"; other roles use their plain label. */
export function roleTag(key: string, th: boolean, label?: string) {
  const tag = tags[key];
  return tag ? `${tag[0]} · ${th ? tag[1] : tag[2]}` : (label ?? "");
}

/** Text and border colour for a role chip; every token clears 4.5:1 on the card in light and dark. */
export function roleTone(key: string) {
  if (key === "owner") return "text-[var(--ring)] border-[var(--ring)]";
  if (key === "technology_ops") return "text-[var(--ok)] border-[var(--ok)]";
  if (key === "admin") return "text-[var(--danger)] border-[var(--danger)]";
  return "text-[var(--muted-ink)] border-[var(--border)]";
}

const governance = new Set(["owner", "admin", "technology_ops"]);
/** Roles a creator may hand out: only the owner can grant owner, admin or IT seats. */
export const assignableRoles = <R extends AccessRole>(roles: R[], isOwner: boolean) =>
  isOwner ? roles : roles.filter((role) => !governance.has(role.key));
