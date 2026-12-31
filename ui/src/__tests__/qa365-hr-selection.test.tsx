import { createMemoryHistory } from "@tanstack/react-router";
import { act, useState } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { AuthContext, useAuthSession } from "../components/AuthGate";
import { HrPage } from "../routes/ops";
import { SharedDomainPage } from "../routes/SharedDomainPage";
import { fire, settle, type FakeElement, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

let history: ReturnType<typeof createMemoryHistory>;
vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  useRouter: () => ({ history }),
}));
// The approver and leave day panels have their own tests (hr-approvers, hr-leave-quotas) and their own requests.
vi.mock("../routes/ops/Approvers", () => ({ default: () => null }));
vi.mock("../routes/ops/LeaveQuotas", () => ({ default: () => null }));
beforeEach(() => { history = createMemoryHistory({ initialEntries: ["/hr"] }); });

const endpoint = "/api/v2/ops/hr";
const queryKey = ["module", endpoint];
const items = Array.from({ length: 42 }, (_, i) => ({
  id: "private-key-" + i, employee_code: "EX-" + i, full_name: "Example " + i, home_branch: "East",
  department: "Testing", title: "Reviewer", hire_date: "2026-01-12", bank_account: "private-bank", tax_id: "private-tax",
}));
const tags = (root: FakeNode, tag: string) => elements(root).filter(el => el.nodeName === tag);
const texts = (root: FakeNode, tag: string) => tags(root, tag).map(el => el.textContent);
const rows = (root: FakeNode) => tags(root, "TR").filter(el => el.hasAttribute("data-opens"));
const button = (root: FakeNode, label: string) => tags(root, "BUTTON").find(el => el.textContent === label)!;
const check = (box: FakeElement, checked = true) => fire(box, "onChange", { currentTarget: { checked } });
const open = (row: FakeElement) => fire(row, "onClick", { target: { closest: () => null } });
const english = () => localStorage.setItem("obserp:locale", "en");
const success = "Personnel list refreshed.";

// The fixture DOM has no native key or dialog events.
async function dispatch(el: FakeElement, event: "onKeyDown" | "onClose", props: object) {
  const key = Object.keys(el).find(k => k.startsWith("__reactProps$"))!;
  const handlers = (el as unknown as Record<string, Record<string, (e: object) => void>>)[key];
  await act(async () => handlers[event]({ currentTarget: el, target: el, ...props }));
}

function ScopedPage() {
  const auth = useAuthSession();
  const [site, setSite] = useState("east");
  return <AuthContext.Provider value={{ ...auth, session: { ...auth.session!, operating_site: site } }}>
    <button data-testid="switch-site" onClick={() => setSite(site === "east" ? "west" : "east")}>Switch</button>
    <HrPage />
  </AuthContext.Provider>;
}

describe.each(["th", "en"] as const)("QA365 personnel (%s)", locale => {
  const th = locale === "th";
  const language = () => localStorage.setItem("obserp:locale", locale);
  const select = th ? "เลือกแถว" : "Select rows";
  const exit = th ? "ออกจากโหมดเลือก" : "Exit selection";
  const review = th ? "ตรวจรายการที่เลือก" : "Review selected";
  const refreshed = th ? "รีเฟรชรายชื่อบุคลากรแล้ว" : success;
  const mount = () => mountAiPage(<HrPage />, () => json({ items }), language);

  it("keeps the header of all 42 rows in a bounded keyboard region with a visible open cue", async () => {
    const { container } = await mount();
    const table = tags(container, "TABLE")[0];
    const region = table.parentNode as FakeElement;
    expect(rows(table)).toHaveLength(42);
    expect(table.getAttribute("class")).toContain("cl-table-stack");
    expect(texts(table, "TH")).toHaveLength(6);
    expect(tags(rows(table)[41], "TD").map(el => el.getAttribute("data-label"))).toEqual(texts(table, "TH"));
    expect.soft(region.getAttribute("role")).toBe("region");
    expect.soft(region.getAttribute("aria-labelledby")).toBe("title-hr");
    expect.soft(region.getAttribute("tabindex")).toBe("0");
    expect.soft(region.getAttribute("class")).toContain("sm:max-h-[60dvh] sm:overflow-y-auto sm:scroll-pt-14");
    expect.soft(tags(table, "THEAD")[0].getAttribute("class")).toContain("sm:sticky sm:top-0 sm:z-10");
    expect(container.textContent).toContain(th ? "คลิกแถวหรือกด Enter เพื่อดูรายละเอียด" : "Click a row or press Enter to view details.");
    expect(rows(table).every(row => tags(row, "SVG").some(icon =>
      icon.getAttribute("aria-hidden") === "true" && icon.getAttribute("class")?.includes("sm:inline")))).toBe(true);
  });

  it("opens a named six-field record with Enter and click and leaves no stale detail after removal", async () => {
    const { container, client, get, fetcher } = await mount();
    const row = rows(container)[41];
    const title = th ? "รายละเอียดบุคลากร" : "Personnel details";
    const preventDefault = vi.fn();
    expect(row.getAttribute("tabindex")).toBe("0");
    await dispatch(row, "onKeyDown", { key: "Enter", preventDefault });
    expect(preventDefault).toHaveBeenCalled();
    const dialog = get("record-view");
    expect.soft(dialog.getAttribute("aria-label")).toBe(title);
    expect.soft(texts(dialog, "H2")).toEqual([title]);
    expect(texts(dialog, "DT")).toEqual(texts(container, "TH"));
    expect(texts(dialog, "DD")).toEqual(texts(row, "TD"));
    expect(tags(dialog, "BUTTON")[0].getAttribute("type")).toBe("submit");
    await dispatch(dialog, "onClose", {});
    expect(tags(container, "DIALOG")).toHaveLength(0);
    await open(rows(container)[0]);
    expect(texts(get("record-view"), "DD")).toEqual(texts(rows(container)[0], "TD"));
    client.setQueriesData({ queryKey }, { items: items.slice(1) });
    await settle();
    expect(texts(get("record-view"), "DD")).toEqual([th ? "ไม่พบรายการนี้ในรายการปัจจุบัน" : "This record is no longer in the list."]);
    expect(container.textContent).not.toContain("private-");
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it("shows mode, count from zero and the clearing rule before button or Escape exit", async () => {
    const { container, click } = await mount();
    const toggle = button(container, select);
    expect(toggle.getAttribute("aria-pressed")).toBe("false");
    await click(toggle);
    expect(toggle.getAttribute("aria-pressed")).toBe("true");
    expect.soft(toggle.getAttribute("class")).toContain("cl-btn-primary");
    expect.soft(toggle.textContent).toBe(exit);
    expect(elements(container).find(el => el.getAttribute("id") === toggle.getAttribute("aria-describedby"))?.textContent).toContain("Escape");
    const count = (n: number) => expect.soft(elements(container).filter(el => el.getAttribute("role") === "status")
      .map(el => el.textContent)).toContain(th ? `เลือกแล้ว ${n} แถว` : `${n} selected`);
    count(0);
    expect.soft(container.textContent).toContain(th ? "เมื่อออกจากโหมดเลือกหรือกด Escape ระบบจะล้างการเลือกทั้งหมด"
      : "Exiting selection or pressing Escape clears all selections.");
    const boxes = tags(container, "INPUT");
    expect(boxes).toHaveLength(42);
    await check(boxes[0]);
    count(1);
    await check(boxes[41]);
    count(2);
    await check(boxes[0], false);
    count(1);
    await click(toggle);
    expect(tags(container, "INPUT")).toHaveLength(0);
    await click(toggle);
    count(0);
    expect(button(container, review)).toBeUndefined();
    await check(tags(container, "INPUT")[1]);
    await dispatch(tags(container, "SECTION")[0], "onKeyDown", { key: "Escape", target: { closest: () => null } });
    expect(toggle.ownerDocument?.activeElement).toBe(toggle);
    expect(toggle.textContent).toBe(select);
    expect(tags(container, "INPUT")).toHaveLength(0);
    await click(toggle);
    count(0);
  });

  it("preserves two-row review in display order, step focus, dialog Escape and close focus", async () => {
    const { container, click, fetcher } = await mount();
    const displayed = rows(container).map(row => texts(row, "TD"));
    await click(button(container, select));
    const boxes = tags(container, "INPUT");
    for (const i of [41, 0]) await check(boxes[i]);
    const trigger = button(container, review);
    await click(trigger);
    const dialog = tags(container, "DIALOG")[0];
    expect(texts(dialog, "DD")).toEqual(displayed[0]);
    const prev = button(dialog, th ? "ก่อนหน้า" : "Previous");
    const next = button(dialog, th ? "ถัดไป" : "Next");
    expect(prev.getAttribute("aria-disabled")).toBe("true");
    next.focus();
    await click(next);
    expect(texts(dialog, "DD")).toEqual(displayed[41]);
    expect(next.getAttribute("aria-disabled")).toBe("true");
    expect(next.ownerDocument?.activeElement).toBe(next);
    await click(prev);
    expect(texts(dialog, "DD")).toEqual(displayed[0]);
    await dispatch(tags(container, "SECTION")[0], "onKeyDown", { key: "Escape", target: { closest: () => dialog } });
    expect(tags(container, "DIALOG")[0]).toBe(dialog);
    await dispatch(dialog, "onClose", {});
    expect(trigger.ownerDocument?.activeElement).toBe(trigger);
    expect(tags(container, "INPUT")).toHaveLength(42);
    expect(container.textContent).not.toContain("private-");
    expect(fetcher.mock.calls.map(([url, init]) => [url, init?.method ?? "GET"])).toEqual([[endpoint, "GET"]]);
  });

  it("reports only successful explicit refresh and clears feedback on failure and retry", async () => {
    let calls = 0;
    const { container, click, get, client, fetcher } = await mountAiPage(<HrPage />, () => {
      calls++;
      return calls === 4 ? json({ message: "private-error" }, 403) : json({ items: items.slice(0, calls) });
    }, language);
    await client.invalidateQueries({ queryKey });
    await settle();
    expect(container.textContent).not.toContain(refreshed);
    await click(button(container, select));
    await check(tags(container, "INPUT")[0]);
    const refresh = button(container, th ? "รีเฟรช" : "Refresh");
    await click(refresh);
    expect(tags(container, "INPUT")).toHaveLength(0);
    expect(rows(container)).toHaveLength(3);
    expect.soft(elements(container).some(el => el.getAttribute("role") === "status" && el.textContent === refreshed)).toBe(true);
    await click(refresh);
    expect(get("error-state").getAttribute("role")).toBe("alert");
    expect(container.textContent).not.toContain(refreshed);
    expect(container.textContent).not.toContain("private-");
    await click(button(container, th ? "ลองใหม่" : "Retry"));
    expect(rows(container)).toHaveLength(5);
    expect(container.textContent).not.toContain(refreshed);
    expect(fetcher).toHaveBeenCalledTimes(5);
  });
});

it("selects only unique, nonblank IDs, reviews a single numeric zero and resets on list change", async () => {
  const mixed = [null, " ", "dup", "dup", 0, 1, "1"].map((id, i) => ({ ...items[i], id }));
  const { container, click, client } = await mountAiPage(<HrPage />, () => json({ items: mixed }), english);
  await click(button(container, "Select rows"));
  const boxes = tags(container, "INPUT");
  expect(boxes).toHaveLength(1);
  await check(boxes[0]);
  await click(button(container, "Review selected"));
  expect(texts(container, "DD")[0]).toBe("EX-4");
  expect(button(container, "Next").getAttribute("aria-disabled")).toBe("true");
  client.setQueriesData({ queryKey }, { items: mixed.slice(0, 4) });
  await settle();
  expect(tags(container, "DIALOG")).toHaveLength(0);
  expect(tags(container, "INPUT")).toHaveLength(0);
  expect(button(container, "Select rows")).toBeUndefined();
});

it.each(["site", "navigation", "cancel", "replace"])("drops stale feedback after %s even when the old fetch resolves", async change => {
  let release!: (value: Response) => void;
  const pending = new Promise<Response>(resolve => { release = resolve; });
  let calls = 0;
  const { container, client, click } = await mountAiPage(<ScopedPage />, () => ++calls === (change === "site" ? 4 : 3) ? pending : json({ items }), english);
  let refresh = button(container, "Refresh");
  await click(refresh);
  expect.soft(container.textContent).toContain(success);
  const changeScope = async () => {
    if (change === "site") await click("switch-site");
    else await act(async () => { history.push(history.location.search ? "/hr" : "/hr?tab=other"); });
  };
  if (change === "site" || change === "navigation") {
    await click(button(container, "Select rows"));
    await check(tags(container, "INPUT")[0]);
    await changeScope();
    refresh = button(container, "Refresh");
    expect(tags(container, "INPUT")).toHaveLength(0);
    expect(container.textContent).not.toContain(success);
  }
  await click(refresh);
  expect(refresh.hasAttribute("disabled")).toBe(true);
  expect(container.textContent).not.toContain(success);
  if (change === "cancel") await client.cancelQueries({ queryKey });
  else if (change === "replace") await client.invalidateQueries({ queryKey });
  else { await changeScope(); await changeScope(); }
  await settle();
  expect(container.textContent).not.toContain(success);
  release(json({ items }));
  await settle();
  expect(container.textContent).not.toContain(success);
  expect(calls).toBe(change === "site" ? 6 : change === "replace" ? 4 : 3);
});

it("retires the success message on a later background update, even with identical rows", async () => {
  const { container, click, client, fetcher } = await mountAiPage(<HrPage />, () => json({ items }), english);
  await click(button(container, "Refresh"));
  expect(container.textContent).toContain(success);
  await client.invalidateQueries({ queryKey });
  await settle();
  expect(container.textContent).not.toContain(success);
  expect(fetcher).toHaveBeenCalledTimes(3);
});

it("leaves the generic vendor list, toggle and refresh unchanged", async () => {
  const { container, click } = await mountAiPage(
    <SharedDomainPage routeKey="vendors" endpoint="/api/v2/finance/vendors" columns={[{ key: "title", label: "Name" }]} />,
    () => json({ items: [items[0]] }), english,
  );
  const toggle = button(container, "Select rows");
  await click(toggle);
  expect(toggle.textContent).toBe("Select rows");
  expect(toggle.getAttribute("class")).not.toContain("cl-btn-primary");
  expect(tags(container, "THEAD")[0].getAttribute("class")).toBeNull();
  expect(container.textContent).not.toMatch(/Escape|press Enter/);
  await click(button(container, "Refresh"));
  expect(container.textContent).not.toContain(success);
});
