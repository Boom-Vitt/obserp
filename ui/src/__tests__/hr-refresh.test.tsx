import { useState } from "react";
import { expect, it, vi } from "vitest";
import { AuthContext, useAuthSession } from "../components/AuthGate";
import { HrPage } from "../routes/ops";
import { fire, settle, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const hr = "/api/v2/ops/hr";
const staff = { id: "01", name: "Mali", branch: "A", own: false };
const roster = () => json({ items: [{ id: "01", full_name: "Employee" }] });
const approvers = (name: string | null) => json({
  people: [{ ...staff, approver_id: name, approver_name: name }], approvers: [{ id: "Ben", name: "Ben" }],
});
const quotas = (days: number, used: number, year = 2026, approver = true) => json({
  year, years: [2026, 2027].map(year => ({ year, missing: 0 })), types: [], can_set_types: false,
  people: [{ ...staff, quota_days: days, used_days: used, extra_days: 0, previous_days: null, approver }],
});
const button = (root: FakeNode, text: string) => elements(root).find(e => e.tagName === "BUTTON" && e.textContent === text)!;
const panel = (root: FakeNode, id: string) => elements(root).find(e => e.getAttribute("id") === id)!;
const chooseStaff = (root: FakeNode) => fire(elements(root).find(e => e.tagName === "INPUT" && !e.getAttribute("id"))!, "onChange", { target: { checked: true } });
const english = () => localStorage.setItem("obserp:locale", "en");

it("refreshes both panels, the selected year and its used days without granting leave", async () => {
  let changed = false;
  const ui = await mountAiPage(<HrPage />, url => {
    if (url === hr) return roster();
    if (url.endsWith("/approvers")) return approvers(changed ? "Ben" : "Ann");
    if (url.endsWith("?year=2027")) return changed ? quotas(13, 1, 2027) : quotas(10, 0, 2027);
    return quotas(8, 0);
  }, english);
  // The first mount loads both HR panels lazily, then each fetches its own data.
  await vi.waitFor(async () => {
    await settle();
    expect(panel(ui.container, "leave-quotas")?.textContent).toContain("8 days · 0 used");
    expect(ui.container.textContent).toContain("Approver: Ann");
  }, { timeout: 2500 });
  const leave = panel(ui.container, "leave-quotas");
  await fire(elements(leave).find(e => e.tagName === "SELECT")!, "onChange", { target: { value: "2027" } });
  expect(leave.textContent).toContain("10 days · 0 used");
  expect(ui.container.textContent).toContain("Approver: Ann");
  await chooseStaff(leave);
  expect(leave.textContent).toContain("Save 2027 for 1 person");
  changed = true;
  await ui.click(button(ui.container, "Refresh"));
  expect(leave.textContent).toContain("13 days · 1 used");
  expect(leave.textContent).not.toContain("Save 2027 for 1 person");
  expect(ui.container.textContent).toContain("Approver: Ben");
  expect(ui.fetcher.mock.calls.every(([, init]) => !init?.method || init.method === "GET")).toBe(true);
  expect(ui.fetcher.mock.calls.filter(([url]) => url.endsWith("?year=2027"))).toHaveLength(2);
});

it("gets a new snapshot even if the first quota read is still pending", async () => {
  let respond!: (value: Response) => void;
  const old = new Promise<Response>(resolve => { respond = resolve; });
  let reads = 0;
  const ui = await mountAiPage(<HrPage />, url => {
    if (url === hr) return roster();
    if (url.endsWith("/approvers")) return approvers("Ann");
    return ++reads === 1 ? old : quotas(13, 1);
  }, english);
  await ui.click(button(ui.container, "Refresh"));
  respond(quotas(10, 0));
  await settle();
  expect(ui.container.textContent).toContain("13 days · 1 used");
});

it("hides stale people and grants on failed panel reads and allows a fresh retry", async () => {
  let fail = false;
  const ui = await mountAiPage(<HrPage />, url => {
    if (url === hr) return roster();
    if (fail) return json({}, 403);
    return url.endsWith("/approvers") ? approvers("Ann") : quotas(10, 0);
  }, english);
  expect(ui.container.textContent).toContain("Mali");
  await chooseStaff(panel(ui.container, "leave-quotas"));
  await chooseStaff(panel(ui.container, "approvers"));
  fail = true;
  await ui.click(button(ui.container, "Refresh"));
  expect(ui.container.textContent).not.toMatch(/Mali|Approver: Ann|10 days|refreshed/);
  expect(elements(ui.container).filter(e => e.getAttribute("role") === "alert")).toHaveLength(2);
  fail = false;
  await ui.click(button(ui.container, "Refresh"));
  expect(ui.container.textContent).toContain("10 days · 0 used");
  expect(ui.container.textContent).not.toMatch(/Save (2026 )?for 1 person/);
});

it("does not transfer choices or late responses to a new team with matching employee IDs", async () => {
  let respond!: (value: Response) => void;
  const old = new Promise<Response>(resolve => { respond = resolve; });
  let reads = 0;
  function Teams() {
    const auth = useAuthSession();
    const [site, change] = useState("A");
    return <AuthContext.Provider value={{ ...auth, session: { ...auth.session!, allowed_sites: [site] } }}>
      <button data-testid="team" onClick={() => change("B")}>Switch</button>
      <HrPage />
    </AuthContext.Provider>;
  }
  const ui = await mountAiPage(<Teams />, url => {
    if (url === hr) return roster();
    if (url.endsWith("/approvers")) return approvers(null);
    return ++reads === 2 ? old : quotas(reads === 1 ? 10 : 7, 0);
  }, english);
  await ui.click(button(ui.container, "Select those without an approver (1)"));
  const leave = panel(ui.container, "leave-quotas");
  await chooseStaff(leave);
  expect(leave.textContent).toContain("Save 2026 for 1 person");
  await ui.click(button(ui.container, "Refresh"));
  expect(ui.container.textContent).not.toMatch(/10 days|refreshed/);
  await ui.click("team");
  respond(quotas(13, 1));
  await settle();
  expect(ui.container.textContent).toContain("7 days · 0 used");
  expect(ui.container.textContent).not.toMatch(/Save (2026 )?for 1 person|13 days/);
});

it("rechecks leave eligibility after assigning an approver in the same page", async () => {
  let assigned = false;
  const ui = await mountAiPage(<HrPage />, (url, init) => {
    if (url === hr) return roster();
    if (url.endsWith("/approvers")) {
      if (init?.method === "POST") assigned = true;
      return approvers(assigned ? "Ben" : null);
    }
    return quotas(10, 0, 2026, assigned);
  }, english);
  expect(ui.container.textContent).toContain("Set this person's approver first.");
  await ui.click(button(ui.container, "Select those without an approver (1)"));
  const panelA = panel(ui.container, "approvers");
  await fire(elements(panelA).find(e => e.tagName === "SELECT")!, "onChange", { target: { value: "Ben" } });
  await ui.click(button(panelA, "Save for 1 person"));
  expect(panelA.textContent).toContain("Approver: Ben");
  expect(ui.container.textContent).not.toContain("Set this person's approver first.");
});
