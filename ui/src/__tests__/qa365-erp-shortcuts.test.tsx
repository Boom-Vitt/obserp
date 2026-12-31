import { readFileSync } from "node:fs";
import type { ReactNode } from "react";
import { expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { ErpHubPage } from "../routes/erp-hub";
import { fire } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async (original) => ({
  ...await original<typeof import("@tanstack/react-router")>(),
  useRouterState: () => "/erp",
  Link: ({ to, search, children, ...props }: { to: string; search?: Record<string, string>; children: ReactNode }) =>
    <a href={to + (search ? "?" + new URLSearchParams(search) : "")} {...props}>{children}</a>,
}));

function mountHub(locale: string) {
  const modules = {
    inventory: { expiring_lots: 123456789012345 },
    erp_suite: { expiring_lots: 987654321012345 },
  };
  return mountAiPage(
    <AuthContext.Provider value={{
      status: "authenticated", ready: true, landing: false, clearLanding: () => {}, signOut: async () => {},
      session: { authenticated: true, role: "member", hospital: true, permissions: ["inventory:access", "pharmacy_stock:access"] },
    }}>
      <ErpHubPage />
    </AuthContext.Provider>,
    url => url.endsWith("/erp/hub-summary") ? json({ modules }) : json({ items: [] }),
    () => localStorage.setItem("obserp:locale", locale),
  );
}

it.each(["th", "en"])("keeps %s link names, full alerts and tab targets on readable shortcuts", async locale => {
  const { get, find } = await mountHub(locale);
  const th = locale === "th";
  expect(get("erp-hub").getAttribute("class")).not.toContain("space-y-");
  expect(get("erp-hub-pulse").getAttribute("class")).toContain("is-compact");
  const shortcuts = [
    {
      id: "erp-tile-inventory", href: "/inventory",
      title: th ? "สินค้าคงคลัง" : "Inventory",
      badge: th ? "ใกล้หมดอายุ 123456789012345" : "123456789012345 expiring",
      description: th ? "ยอดคงเหลือ ล็อตวันหมดอายุ และจุดสั่งซื้อ" : "Stock on hand, FEFO lots & reorder",
    },
    {
      id: "erp-deeplink-suite-supply", href: "/erp-suite?tab=supply",
      title: th ? "ERP ซัพพลายเชนและ FEFO" : "ERP Supply Chain & FEFO",
      badge: th ? "ใกล้หมดอายุ 987654321012345" : "987654321012345 expiring",
      description: th ? "เบิกจ่ายตามวันหมดอายุ ตรวจสอบล็อต และ 3-way match" : "FEFO stock issue, lot recall trace & 3-way bill match",
    },
  ];
  for (const { id, href, title, badge, description } of shortcuts) {
    const link = get(id);
    expect(link.tagName).toBe("A");
    expect(link.getAttribute("href")).toBe(href);
    expect(link.getAttribute("class")).toContain("cl-erp-hub-link");
    expect(link.hasAttribute("aria-label") || link.hasAttribute("aria-labelledby")).toBe(false);
    expect(link.textContent).toBe(title + badge + description);
    const children = elements(link);
    expect(children.find(el => el.tagName === "SVG")?.getAttribute("aria-hidden")).toBe("true");
    expect([link, ...children].filter(el => el.textContent && el.getAttribute("aria-hidden") === "true")).toEqual([]);
    expect(children.find(el => el.getAttribute("data-alert") === "true")?.textContent).toBe(badge);
    expect(children.find(el => el.getAttribute("class") === "cl-erp-hub-title")?.textContent).toBe(title);
    expect(children.find(el => el.getAttribute("class") === "cl-erp-hub-description")?.textContent).toBe(description);
  }
  expect(get("erp-deeplink-hosp-pharmacy").getAttribute("href")).toBe("/hospital?tab=pharmacy");
  expect(find("erp-tile-finance")).toBeNull();
  expect(find("erp-deeplink-suite-accounting")).toBeNull();
  expect(find("erp-deeplink-hosp-vat")).toBeNull();
});

it("keeps permitted order and counts, temporarily opening collapsed matches until the filter clears", async () => {
  const { get, find, click } = await mountHub("en");
  const toggle = "erp-group-toggle-supply_ops";
  const links = () => elements(get("erp-group-supply_ops")).filter(el => el.tagName === "A").map(el => el.getAttribute("href"));
  const filter = (value: string) => fire(get("erp-hub-search"), "onChange", { target: { value } });
  expect(links()).toEqual(["/inventory", "/warehouse", "/erp-suite", "/erp-suite?tab=supply"]);
  expect(get(toggle).textContent).toBe("Supply & operations4");
  expect(get("metric-modules").textContent).toContain("Permitted modules6");
  await click(toggle);
  expect(links()).toEqual([]);
  await filter("ตรวจสอบล็อต");
  expect(links()).toEqual(["/erp-suite?tab=supply"]);
  expect(get(toggle).getAttribute("aria-expanded")).toBe("true");
  expect(get("metric-modules").textContent).toContain("Permitted modules1");
  await filter("stock on hand");
  expect(links()).toEqual(["/inventory"]);
  await filter("accounting");
  expect(find("erp-group-finance")).toBeNull();
  expect(get("erp-hub-empty").getAttribute("role")).toBe("status");
  await click(elements(get("erp-hub-search-wrap")).find(el => el.getAttribute("aria-label") === "Clear filter")!);
  expect(get(toggle).getAttribute("aria-expanded")).toBe("false");
  expect(get("metric-modules").textContent).toContain("Permitted modules6");
});

it("styles the link title, descriptions, keyboard focus and wrapping within the existing shortcut grid", () => {
  const css = readFileSync(new URL("../styles/cream-ledger.css", import.meta.url), "utf8");
  const rule = (suffix = "") => css.split(".cl-erp-hub-link" + suffix + " {")[1]?.split("}")[0] ?? "";
  expect.soft(rule()).toContain("overflow-wrap: anywhere");
  expect.soft(rule()).toContain("color: var(--ink)");
  expect.soft(rule()).toContain("border: 1px solid color-mix(");
  expect.soft(rule(" .cl-erp-hub-title")).toContain("text-decoration: underline");
  expect.soft(rule(" .cl-erp-hub-description")).toContain("font-size: 1.0625em");
  expect.soft(rule(" .cl-badge")).toContain("white-space: normal");
  expect.soft(rule(" .cl-badge")).toContain("overflow: visible");
  expect.soft(rule(":focus-visible")).toContain("outline: 3px solid var(--ring)");
});
