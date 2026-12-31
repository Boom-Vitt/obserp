import { expect, it } from "vitest";
import { groupAccessRoles } from "../lib/access-roles";

it("orders governance first and preserves custom workspace roles", () => {
  const roles = ["custom_care", "technology_ops", "admin", "owner"].map((key) => ({ key, en: key, th: key }));
  const groups = groupAccessRoles(roles);
  expect(groups.map((group) => group.items.map((role) => role.key))).toEqual([
    ["owner", "admin"], ["technology_ops"], ["custom_care"],
  ]);
});
