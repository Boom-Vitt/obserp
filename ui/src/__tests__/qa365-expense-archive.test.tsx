import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { ExpensesPage } from "../routes/finance";
import { fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
}));

const main = "/api/v2/finance/expenses";
const archive = main + "?archived=1";
const waiting = main + "/waiting";
const active = { id: "active", claim_no: "EXP-101" };

describe.each(["th", "en"])("expense archive (%s)", locale => {
  const th = locale === "th";
  const hint = th ? "สร้างรายการแรก" : "Create your first";
  async function mount(archived: () => Response | Promise<Response>, items = [active]) {
    const ui = await mountAiPage(<ExpensesPage />, url => url === archive ? archived() : url === waiting ? json({ items: [], more: false }) : json({ items }),
      () => localStorage.setItem("obserp:locale", locale));
    const checkReads = () => expect(ui.fetcher.mock.calls.map(([url, init]) => [url, init?.method ?? "GET"]))
      .toEqual(expect.arrayContaining([[main, "GET"], [waiting, "GET"], [archive, "GET"]]));
    return { ...ui, checkReads: () => { checkReads(); expect(ui.fetcher).toHaveBeenCalledTimes(3); } };
  }

  it("shows each claim by its number, never by a raw id", async () => {
    const claims = [1, 2].map(n => ({ id: "same-prefix-" + n, claim_no: "EXP-10" + n, net_baht: "1.00" }));
    const { container, click } = await mount(() => json({ items: [] }), claims);
    for (const n of [1, 2]) expect(container.textContent).toContain("EXP-10" + n);
    expect(container.textContent).not.toContain("same-prefix");
    await click(elements(container).find(el => el.tagName === "BUTTON" && el.textContent === (th ? "เลือกแถว" : "Select rows"))!);
    expect(elements(container).filter(el => el.tagName === "INPUT").map(el => el.getAttribute("aria-label")))
      .toContain((th ? "เลือกแถว" : "Select row") + " 1 EXP-101");
  });

  it("explains the empty archive and returns to the populated main list", async () => {
    const { container, get, find, click, checkReads } = await mount(() => json({ items: [] }));
    expect(container.textContent).toContain(active.claim_no);
    await click("show-archived");
    expect(get("show-archived").getAttribute("aria-pressed")).toBe("true");
    expect(container.textContent).not.toContain(active.claim_no);
    expect(get("empty-state").textContent).toContain(th ? "ยังไม่มีค่าใช้จ่ายที่เก็บเข้าคลัง" : "No archived expenses.");
    expect(get("empty-state").textContent).toContain(get("show-archived").textContent);
    expect(get("empty-state").textContent).toContain(th ? "กลับไปยังรายการหลัก" : "return to the main list");
    expect(get("empty-state").getAttribute("role")).toBe("status");
    expect(find("empty-action-card")).toBeNull();
    expect(container.textContent).not.toContain(hint);
    await click("show-archived");
    expect(get("show-archived").getAttribute("aria-pressed")).toBe("false");
    expect(container.textContent).toContain(active.claim_no);
    expect(find("empty-state")).toBeNull();
    checkReads();
  });

  it("keeps pending and failed archive reads distinct from empty results", async () => {
    let release!: (response: Response) => void;
    const pending = new Promise<Response>(resolve => { release = resolve; });
    const { click, get, find, checkReads } = await mount(() => pending);
    await click("show-archived");
    expect(get("loading-state")).toBeTruthy();
    expect(find("empty-state")).toBeNull();
    release(json({ error: "fixture" }, 500));
    await settle();
    expect(get("error-state").getAttribute("role")).toBe("alert");
    expect(find("empty-state")).toBeNull();
    checkReads();
  });

  it("keeps the main empty prompt and displays archived rows", async () => {
    const { click, get, find, container, checkReads } = await mount(
      () => json({ items: [{ id: "old", claim_no: "EXP-202" }] }), []);
    expect(get("empty-action-card").textContent).toContain(hint);
    await click("show-archived");
    expect(container.textContent).toContain("EXP-202");
    expect(find("empty-state")).toBeNull();
    expect(find("row-archive")).toBeNull();
    const row = elements(container).find(el => el.hasAttribute("data-opens"))!;
    await fire(row, "onClick", { target: { closest: () => null } });
    expect(get("record-view").getAttribute("aria-label")).toBe(th ? "รายละเอียดใบเบิกค่าใช้จ่าย" : "Expense claim details");
    checkReads();
  });
});
