import { describe, expect, it } from "vitest";
import { NAV_SECTIONS } from "../components/AppShell";
import { buildAccess, ERP_HUB_GROUPS } from "../lib/access";
import { MENU_CATEGORIES, menuEntries, pinnedEntries, searchMenu } from "../lib/menu";

const keys = (entries: { key: string }[]) => entries.map((e) => e.key);

describe("phone เมนู page", () => {
  it("lists every sidebar entry once, in sidebar order, with the ERP hub's pages where the hub entry sits", () => {
    const hub = ERP_HUB_GROUPS.flatMap((g) => g.paths.map((p) => p.slice(1)));
    const sidebar = NAV_SECTIONS.flatMap((s) => (s.link === "erp" ? hub : s.link ? [s.link] : s.items) as string[]);
    const owner = keys(menuEntries("owner"));
    expect(new Set(owner).size).toBe(owner.length);
    expect(owner).toEqual([...new Set(sidebar)]);
    expect(owner.slice(0, 3)).toEqual(["ai", "dashboard", "data-factory"]);
    expect(owner).not.toContain("erp");
    expect(owner).toEqual(expect.arrayContaining(["hospital", "erp-suite", "close", "payroll"]));
  });

  it("files every entry under one of the eight phone categories", () => {
    expect(MENU_CATEGORIES.map((c) => c.th)).toEqual([
      "AI และโรงงานข้อมูล",
      "ขาย",
      "บัญชีและการเงิน",
      "จัดซื้อและคลัง",
      "บุคคล",
      "โปรเจกต์และงาน",
      "ทีมงาน",
      "ตั้งค่า · ภาษา",
    ]);
    const categoryKeys = MENU_CATEGORIES.map((c) => c.key);
    for (const entry of menuEntries("owner")) expect(categoryKeys).toContain(entry.category);
    for (const category of MENU_CATEGORIES) {
      expect(menuEntries("owner").some((e) => e.category === category.key)).toBe(true);
    }
  });

  it("hides entries whose kernel capability the role lacks, failing closed while the role is unknown", () => {
    expect(keys(menuEntries("member"))).not.toEqual(expect.arrayContaining(["acl"]));
    expect(keys(menuEntries("member"))).not.toContain("hospital");
    expect(keys(menuEntries("accountant"))).toContain("hospital");
    expect(keys(menuEntries("accountant"))).not.toContain("acl");
    expect(keys(menuEntries("admin"))).toContain("acl");
    expect(keys(menuEntries(undefined))).not.toContain("acl");
    expect(keys(menuEntries(undefined))).toContain("finance");
  });

  it("searches Thai and English labels and never surfaces a hidden entry", () => {
    expect(keys(searchMenu(menuEntries("owner"), "เงินเดือน"))).toEqual(["payroll"]);
    expect(keys(searchMenu(menuEntries("owner"), "  PAYROLL "))).toEqual(["payroll"]);
    expect(keys(searchMenu(menuEntries("owner"), "สิทธิ์"))).toEqual(["acl"]);
    expect(searchMenu(menuEntries("member"), "สิทธิ์")).toEqual([]);
    expect(searchMenu(menuEntries("owner"), "")).toEqual([]);
  });

  it("shows pins in sidebar order and drops pins the role may not open", () => {
    const owner = menuEntries("owner");
    expect(keys(pinnedEntries(owner, ["clients", "dashboard", "acl", "nope"]))).toEqual(["dashboard", "clients", "acl"]);
    expect(keys(pinnedEntries(menuEntries("member"), ["clients", "acl"]))).toEqual(["clients"]);
  });

  it("filters mobile menu entries by session access and keeps data-factory away from ordinary staff", () => {
    const memberAccess = buildAccess({ role: "member", permissions: ["dashboard:access", "kb:ask"] });
    const memberKeys = keys(menuEntries("member", memberAccess));
    expect(memberAccess.canPath("/menu")).toBe(true);
    expect(memberKeys).not.toContain("data-factory");
    expect(memberKeys).not.toContain("finance");
    expect(memberKeys).not.toContain("purchases");
    expect(memberKeys).not.toContain("quotes");
    expect(memberKeys).toEqual(expect.arrayContaining(["dashboard", "ai"]));
  });

  it("requires confirmed session access before showing Data Factory to IT", () => {
    expect(keys(menuEntries("owner"))).toContain("data-factory");
    expect(keys(menuEntries("admin"))).toContain("data-factory");
    const techOpsKeys = keys(menuEntries("technology_ops"));
    expect(techOpsKeys).not.toContain("data-factory");
    expect(techOpsKeys).toEqual(expect.arrayContaining(["settings", "studio"]));
    const techOpsAccess = buildAccess({ role: "member", roles: ["technology_ops"], permissions: [] });
    expect(techOpsAccess.canPath("/data-factory")).toBe(true);
    expect(keys(menuEntries("technology_ops", techOpsAccess))).toContain("data-factory");
  });
});
