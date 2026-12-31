import { act, useState, type ReactNode } from "react";
import { expect, it, vi } from "vitest";
import { AiApprovalQueue } from "../components/ai/ApprovalCard";
import { AuthContext } from "../components/AuthGate";
import { ErpHubPage } from "../routes/erp-hub";
import RemindersPage from "../routes/workspace/RemindersPage";
import { settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async (original) => ({
  ...await original<typeof import("@tanstack/react-router")>(),
  useRouterState: () => "/erp",
  Link: ({ to, children, ...props }: { to: string; children: ReactNode }) => <a href={to} {...props}>{children}</a>,
}));

const path = "/api/v2/ai/reminders";
const hubKey = ["erp", "hub-summary", "org", "me"];
const listKey = ["reminders", "org", "me"];
const approvals = "/api/v2/ai/approvals";
const proposal = {
  id: "apr-test", action_type: "create_reminder", proposed_by_user_id: "me", status: "PENDING_APPROVAL",
  payload: { text: "Task", remind_at: "2026-12-20T02:00:00Z" },
};
const approved = { ...proposal, status: "APPROVED", executed_record_ref: "test" };
const items = ["pending", "sent", "missed", "not_sent", "cancelled"].map((status, i) => ({
  id: String(i), text: `Task ${i}`, status, remind_at: "2026-12-08T02:00:00Z",
}));

function member(page: ReactNode, permissions = ["assistant:access"], identity = { org_id: "org", user_id: "me" }, role = "member") {
  return (
    <AuthContext.Provider value={{
      status: "authenticated", ready: true, landing: false, clearLanding: () => {}, signOut: async () => {},
      session: { authenticated: true, ...identity, role, permissions },
    }}>
      {page}
    </AuthContext.Provider>
  );
}

it.each([
  ["th", "รอเตือน 2", "ของคุณ"],
  ["en", "2 pending", "Your reminders"],
])("labels the personal pending count in the %s ERP tile", async (lang, badge, scope) => {
  const page = await mountAiPage(member(<ErpHubPage />), url =>
    url.endsWith("/erp/hub-summary") ? json({ modules: { reminders: { pending: 2 } } }) : json({ items: [] }),
  () => localStorage.setItem("obserp:locale", lang));
  expect(page.get("erp-badge-reminders").textContent).toBe(badge);
  expect(page.get("erp-tile-reminders").textContent).toContain(scope);
});

it.each([{ reminders: { pending: 0 } }, { reminders: {} }, {}])("keeps a zero or unavailable count off the tile (%j)", async modules => {
  const page = await mountAiPage(member(<ErpHubPage />), () => json({ modules, items: [] }));
  expect(page.find("erp-tile-reminders")).toBeTruthy();
  expect(page.find("erp-badge-reminders")).toBeNull();
});

it("rechecks the badge on return even when the server changed within 30 seconds", async () => {
  function Visit() {
    const [open, setOpen] = useState(true);
    return <><button data-testid="toggle" onClick={() => setOpen(!open)}>Hub</button>{open && <ErpHubPage />}</>;
  }
  let pending = 2;
  const page = await mountAiPage(member(<Visit />), url =>
    url.endsWith("/erp/hub-summary") ? json({ modules: { reminders: { pending } } }) : json({ items: [] }));
  expect(page.get("erp-badge-reminders").textContent).toBe("รอเตือน 2");
  await page.click("toggle");
  pending = 0;
  await page.click("toggle");
  expect(page.get("erp-tile-reminders")).toBeTruthy();
  expect(page.find("erp-badge-reminders")?.textContent).toBeUndefined();
  expect(page.fetcher.mock.calls.filter(([url]) => url.endsWith("/erp/hub-summary"))).toHaveLength(2);
});

it("refreshes the active badge from the server and invalidates only the maker's list after confirmation", async () => {
  let saved = false;
  const untouched = [
    [...hubKey, "child"], [...listKey, "child"], ["erp", "hub-summary", "org", "other"], ["reminders", "other", "me"],
  ];
  const page = await mountAiPage(member(<><AiApprovalQueue /><ErpHubPage /></>), url => {
    if (url === approvals) return json({ items: [saved ? approved : proposal] });
    if (url === approvals + "/apr-test/decide") {
      saved = true;
      return json({ ok: true, item: approved });
    }
    if (url.endsWith("/erp/hub-summary")) return json({ modules: { reminders: { pending: saved ? 4 : 1 } } });
    return json({ items: [] });
  }, client => {
    client.setQueryData(listKey, []);
    client.setQueryData(["ai-harness", "status"], {});
    for (const key of untouched) client.setQueryData(key, {});
  });
  expect(page.get("erp-badge-reminders").textContent).toBe("รอเตือน 1");
  await page.click("approve-action-apr-test");
  expect(page.get("erp-badge-reminders").textContent).toBe("รอเตือน 4");
  expect(page.client.getQueryData(hubKey)).toEqual({ modules: { reminders: { pending: 4 } } });
  expect(page.client.getQueryState(listKey)?.isInvalidated).toBe(true);
  expect(page.client.getQueryState(["ai-harness", "status"])?.isInvalidated).toBe(true);
  expect(page.get("approval-empty-waiting")).toBeTruthy();
  for (const key of untouched) expect(page.client.getQueryState(key)?.isInvalidated).toBe(false);
  expect(page.fetcher.mock.calls.some(([url]) => url === path)).toBe(false);
});

it.each([
  ["declined", "reject", { ...proposal, status: "REJECTED" }, 200],
  ["unconfirmed", "approve", proposal, 200],
  ["failed", "approve", approved, 409],
  ["unrelated", "approve", { ...approved, action_type: "create_expense_claim" }, 200],
  ["different maker", "approve", { ...approved, proposed_by_user_id: "other" }, 200],
  ["different proposal", "approve", { ...approved, id: "apr-other" }, 200],
] as const)("leaves personal queries untouched for %s decisions", async (_, decision, item, code) => {
  const draft = { ...proposal, action_type: item.action_type };
  const page = await mountAiPage(member(<AiApprovalQueue />, ["assistant:access", "expenses:access", "expenses:create"]), url =>
    url === approvals ? json({ items: [draft] }) : json({ item }, code),
  client => {
    client.setQueryData(listKey, []);
    client.setQueryData(hubKey, {});
  });
  await page.click(decision + "-action-apr-test");
  expect(page.fetcher).toHaveBeenCalledWith(approvals + "/apr-test/decide", expect.objectContaining({ method: "POST" }));
  expect(page.client.getQueryState(listKey)?.isInvalidated).toBe(false);
  expect(page.client.getQueryState(hubKey)?.isInvalidated).toBe(false);
});

it("keeps a maker's reject action when the receipt is no longer visible", async () => {
  const claim = { ...proposal, action_type: "create_expense_claim", payload: {}, source_unavailable: true };
  const page = await mountAiPage(member(<AiApprovalQueue />, ["assistant:access", "expenses:access", "expenses:create"]),
    () => json({ items: [claim] }), () => localStorage.setItem("obserp:locale", "th"));
  expect(page.find("approve-action-apr-test")).toBeFalsy();
  expect(page.get("reject-action-apr-test")).toBeTruthy();
  expect(page.container.textContent).toContain("เปิดหลักฐานไม่ได้");
});

// obserpd authorizeJournalApproval: a write-off over the approver's limit is refused however often they retry.
it.each([["th", "วงเงิน", "ลองกดอีกครั้ง"], ["en", "approval limit", "Try again"]])("says who can approve after a 403 in %s", async (lang, reason, retry) => {
  const draft = { ...proposal, action_type: "draft_journal_entry", proposed_by_user_id: "other", payload: {} };
  const page = await mountAiPage(member(<AiApprovalQueue />, undefined, undefined, "admin"), url => url === approvals ? json({ items: [draft] }) : json({ error: "forbidden" }, 403),
    () => localStorage.setItem("obserp:locale", lang));
  await page.click("approve-action-apr-test");
  expect(page.container.textContent).toContain(reason);
  expect(page.container.textContent).not.toContain(retry);
});

it.each([
  ["confirmation", "org", "other"],
  ["confirmation", "other", "me"],
  ["cancellation", "other", "me"],
])("keeps a late %s out of %s/%s", async (action, org_id, user_id) => {
  const confirming = action === "confirmation";
  let finish!: (response: Response) => void;
  let pending = 1;
  function SwitchMember() {
    const [changed, setChanged] = useState(false);
    return member(<>
      <button data-testid="switch" onClick={() => setChanged(true)}>Switch</button>
      {confirming ? <AiApprovalQueue /> : <RemindersPage />}
      <ErpHubPage />
    </>, undefined, changed ? { org_id, user_id } : undefined);
  }
  const nextList = ["reminders", org_id, user_id];
  const nextHub = ["erp", "hub-summary", org_id, user_id];
  const page = await mountAiPage(<SwitchMember />, url => {
    if (url === approvals) return json({ items: [proposal] });
    if (url.endsWith("/decide") || url.endsWith("/cancel")) return new Promise<Response>(resolve => { finish = resolve; });
    if (url === path) return json({ items });
    return json({ modules: { reminders: { pending } }, items: [] });
  }, client => {
    client.setQueryData(listKey, []);
    client.setQueryData(nextList, []);
  });
  expect(page.get("erp-badge-reminders").textContent).toBe("รอเตือน 1");
  await page.click(confirming ? "approve-action-apr-test" : elements(page.get("reminder-0")).find(el => el.tagName === "BUTTON")!);
  pending = 3;
  await page.click("switch");
  expect(page.get("erp-badge-reminders").textContent).toBe("รอเตือน 3");
  await act(async () => finish(json(confirming ? { item: approved } : {})));
  await settle();
  expect(page.client.getQueryState(hubKey)?.isInvalidated).toBe(true);
  expect(page.client.getQueryState(listKey)?.isInvalidated).toBe(true);
  expect(page.client.getQueryState(nextHub)?.isInvalidated).toBe(false);
  expect(page.client.getQueryState(nextList)?.isInvalidated).toBe(false);
  expect(page.fetcher.mock.calls.filter(([url]) => url.endsWith("/erp/hub-summary"))).toHaveLength(2);
  expect(page.fetcher.mock.calls.filter(([url]) => url === path)).toHaveLength(confirming ? 0 : 2);
});

it("distinguishes loading from an empty list", async () => {
  const page = await mountAiPage(member(<RemindersPage />), () => new Promise<Response>(() => {}));
  expect(elements(page.container).some(el => el.getAttribute("role") === "status" && el.textContent.includes("กำลังโหลด"))).toBe(true);
  expect(page.container.textContent).not.toContain("ยังไม่มี");
});

it("reports a list failure without showing an empty result or a count", async () => {
  const page = await mountAiPage(member(<RemindersPage />), () => json({}, 503),
    () => localStorage.setItem("obserp:locale", "en"));
  const alert = elements(page.container).find(el => el.getAttribute("role") === "alert");
  expect(alert?.textContent).toMatch(/could not load/i);
  expect(page.container.textContent).not.toMatch(/no reminders|0 pending/i);
});

it("explains the empty personal list and links to AI without sending anything", async () => {
  const page = await mountAiPage(member(<RemindersPage />), () => json({ items: [] }));
  expect(page.container.textContent).toContain("ยังไม่มีการเตือน");
  expect(page.container.textContent).toContain("แชททีม");
  expect(page.container.textContent).toContain("ในแอป");
  expect(page.container.textContent).toContain("ยืนยัน");
  const link = elements(page.container).find(el => el.tagName === "A");
  expect(link?.getAttribute("href")).toBe("/ai");
  expect(link?.textContent).toContain("แชท AI");
  expect(page.fetcher.mock.calls.map(([url, init]) => [url, init?.method ?? "GET"])).toEqual([[path, "GET"]]);
});

it("does not offer reminder creation to a knowledge-only reader", async () => {
  const page = await mountAiPage(member(<RemindersPage />, ["kb:ask"]), () => json({ items: [] }));
  expect(elements(page.container).some(el => el.getAttribute("href") === "/ai")).toBe(false);
  expect(page.container.textContent).not.toContain("แชท AI");
});

it("keeps the pending item and reports a failed cancellation in Thai", async () => {
  const page = await mountAiPage(member(<RemindersPage />), url =>
    url === path + "/cancel" ? json({}, 409) : json({ items }),
  client => client.setQueryData(hubKey, { modules: { reminders: { pending: 1 } } }));
  const button = elements(page.get("reminder-0")).find(el => el.tagName === "BUTTON")!;
  expect(button.getAttribute("aria-label")).toBe("ยกเลิกการเตือน Task 0");
  expect(page.get("reminder-2").textContent).toContain("เกิน 2 นาที");
  await page.click(button);
  expect(elements(page.container).find(el => el.getAttribute("role") === "alert")?.textContent).toContain("ยกเลิกไม่สำเร็จ");
  expect(page.container.textContent).toContain("รอเตือน 1 รายการ");
  expect(page.client.getQueryState(hubKey)?.isInvalidated).toBe(false);
});

it("shows each status, cancels only pending and refreshes only the matching list and hub", async () => {
  let cancelled = false;
  const page = await mountAiPage(member(<RemindersPage />), (url) => {
    if (url === path + "/cancel") {
      cancelled = true;
      return json({});
    }
    return json({ items: cancelled ? [{ ...items[0], status: "cancelled" }, ...items.slice(1)] : items });
  }, client => {
    localStorage.setItem("obserp:locale", "en");
    client.setQueryData(hubKey, { modules: { reminders: { pending: 1 } } });
    client.setQueryData([...hubKey, "other"], {});
    client.setQueryData([...listKey, "other"], []);
  });
  expect(page.container.textContent).toContain("1 pending");
  expect(page.container.textContent).toContain("200");
  expect(page.container.textContent).toContain("in-app");
  expect(page.container.textContent).toContain("Team chat");
  expect(page.container.textContent).toContain("09:00");
  for (const [i, label] of ["Pending", "Sent", "Sent late", "Not sent", "Cancelled"].entries()) {
    expect(page.get(`reminder-${i}`).textContent).toContain(label);
  }
  const buttons = elements(page.get("reminders-list")).filter(el => el.tagName === "BUTTON");
  expect(buttons).toHaveLength(1);
  expect(buttons[0].getAttribute("aria-label")).toBe("Cancel reminder Task 0");
  await page.click(buttons[0]);
  expect(page.fetcher.mock.calls.map(([url, init]) => [url, init?.method ?? "GET", init?.body])).toEqual([
    [path, "GET", undefined], [path + "/cancel", "POST", JSON.stringify({ id: "0" })], [path, "GET", undefined],
  ]);
  expect(page.container.textContent).toContain("0 pending");
  expect(page.get("reminder-0").textContent).toContain("Cancelled");
  expect(page.client.getQueryState(hubKey)?.isInvalidated).toBe(true);
  expect(page.client.getQueryState([...hubKey, "other"])?.isInvalidated).toBe(false);
  expect(page.client.getQueryState([...listKey, "other"])?.isInvalidated).toBe(false);
});
