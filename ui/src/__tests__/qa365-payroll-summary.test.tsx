import { useState, type ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { AuthContext, useAuthSession, type SessionInfo } from "../components/AuthGate";
import { buildAccess } from "../lib/access";
import { PayrollPage } from "../routes/ops";
import { fire, settle, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: ReactNode }) => <a>{children}</a>,
}));

const key = ["module", "/api/v2/ops/payroll"];
const draft = {
  id: "private-run", org_id: "private-org", period: "2026-11-01", headcount: 1, status: "draft",
  gross_baht: "30000.00", wht_baht: "200.00", net_baht: "29050.00",
  deduction_baht: "950.00", employee_name: "private-name", lines: [{ account: "private-bank" }],
};
const posted = {
  id: "other", period: "2026-10", headcount: 0, status: "posted",
  gross_baht: "9007199254740993.01", wht_baht: "0.00", net_baht: "1234.56",
};
const tags = (root: FakeNode, tag: string) => elements(root).filter(el => el.nodeName === tag);
const texts = (root: FakeNode, tag: string) => tags(root, tag).map(el => el.textContent);
const rows = (root: FakeNode) => tags(root, "TR").filter(el => el.hasAttribute("data-opens"));
const open = (root: FakeNode, index = 0) => fire(rows(root)[index], "onClick", { target: { closest: () => null } });
const mount = (items: object[], locale = "en") =>
  mountAiPage(<PayrollPage />, () => json({ items }), () => localStorage.setItem("obserp:locale", locale));

function heldResponse() {
  let release!: (response: Response) => void;
  const response = new Promise<Response>(resolve => { release = resolve; });
  return { response, release };
}

function ScopedPayroll({ change }: { change: Partial<SessionInfo> }) {
  const auth = useAuthSession();
  const [changed, setChanged] = useState(false);
  const [visible, setVisible] = useState(true);
  const session = {
    authenticated: true, org_id: "org", session_id: "session", user_id: "reader", operating_site: "north",
    role: "member", permissions: ["payroll:access"], ...(changed ? change : {}),
  };
  return (
    <AuthContext.Provider value={{ ...auth, session }}>
      <button data-testid="change-scope" onClick={() => setChanged(true)}>Change scope</button>
      <button data-testid="toggle-page" onClick={() => setVisible(!visible)}>Toggle page</button>
      {visible && <PayrollPage />}
    </AuthContext.Provider>
  );
}

describe("QA365 payroll run summary", () => {
  it.each(["th", "en"])("names the %s summary and explains how to review a draft without offering actions", async locale => {
    const th = locale === "th";
    const { container, get, fetcher } = await mount([draft], locale);
    const headers = th ? ["งวด", "จำนวนคน", "สถานะ", "ยอดจ่ายสุทธิ"] : ["Period", "Headcount", "Status", "Net Payout"];
    expect(texts(container, "TH")).toEqual(headers);
    expect(tags(container, "TD").map(el => el.getAttribute("data-label"))).toEqual(headers);
    const about = [th ? "พ.ย. 2569" : "Nov 2026", "1", th ? "ร่าง" : "Draft"];
    expect(texts(container, "TD")).toEqual([...about, "฿29,050.00"]);
    await open(container);
    const dialog = get("record-view");
    const title = th ? "สรุปงวดเงินเดือน" : "Payroll run summary";
    expect(texts(dialog, "H2")).toEqual([title]);
    expect(dialog.getAttribute("aria-label")).toBe(title);
    expect(texts(dialog, "DT")).toEqual([
      ...headers.slice(0, 3), th ? "รายได้รวมก่อนหัก" : "Gross pay", th ? "ภาษีหัก ณ ที่จ่าย" : "Withholding tax",
      headers[3], th ? "ตรวจสอบร่าง" : "Draft review",
    ]);
    expect(texts(dialog, "DD")).toEqual([
      ...about, "฿30,000.00", "฿200.00", "฿29,050.00", expect.stringMatching(th ? /งวด.*จำนวนคน.*ยอด.*ผู้ดูแลเงินเดือน/ : /period.*headcount.*totals.*payroll team/),
    ]);
    expect(container.textContent).not.toMatch(/private-|฿950\.00/);
    expect(tags(dialog, "BUTTON")).toHaveLength(1);
    expect(tags(container, "A")).toHaveLength(0);
    expect(tags(dialog, "INPUT")).toHaveLength(0);
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(fetcher.mock.calls[0][0]).toBe(key[1]);
    expect(fetcher.mock.calls[0][1]?.method ?? "GET").toBe("GET");
  });

  it("reviews selected runs in list order with exact decimals, real zero and current totals", async () => {
    const { container, click, client, fetcher } = await mount([draft, posted]);
    const button = (label: string) => tags(container, "BUTTON").find(el => el.textContent === label)!;
    await click(button("Select rows"));
    for (const box of tags(container, "INPUT").reverse()) await fire(box, "onChange", { currentTarget: { checked: true } });
    await click(button("Review selected"));
    expect(texts(container, "DD").slice(3, 6)).toEqual(["฿30,000.00", "฿200.00", "฿29,050.00"]);
    expect(button("Previous").getAttribute("aria-disabled")).toBe("true");
    await click(button("Next"));
    expect(texts(container, "DD")).toEqual(["Oct 2026", "0", "Posted", "฿9,007,199,254,740,993.01", "฿0.00", "฿1,234.56"]);
    expect(button("Next").getAttribute("aria-disabled")).toBe("true");
    expect(container.textContent).not.toMatch(/Draft review|private-/);
    client.setQueriesData({ queryKey: key }, { items: [draft, { ...posted, net_baht: "0.00" }] });
    await settle();
    expect(texts(container, "DD").at(-1)).toBe("฿0.00");
    await click(button("Previous"));
    expect(texts(container, "DT")).toContain("Draft review");
    client.setQueriesData({ queryKey: key }, { items: [posted] });
    await settle();
    expect(tags(container, "DIALOG")).toHaveLength(0);
    expect(tags(container, "INPUT")).toHaveLength(0);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it("keeps signed amounts and leaves missing tax unknown even when gross, deductions and net are present", async () => {
    const { container } = await mount([{
      ...draft, status: "approved", gross_baht: "-1234.05", net_baht: "-2184.05", wht_baht: null,
    }], "th");
    await open(container);
    expect(texts(container, "DD")).toEqual(["พ.ย. 2569", "1", "อนุมัติแล้ว", "-฿1,234.05", "—", "-฿2,184.05"]);
    expect(container.textContent).not.toMatch(/ตรวจสอบร่าง|950\.00|private-/);
  });

  it.each([
    { gross_satang: 123, net_satang: 999, wht_satang: 500 },
    { period: "2026-13-01", status: ["draft"], headcount: -1, gross_baht: "1.234", net_baht: "private-net", wht_baht: 0 },
    { period: ["private-period"], status: "private-status", headcount: ["private-count"], gross_baht: null, net_baht: {}, wht_baht: "1e4" },
  ])("keeps missing or malformed fields unavailable without exposing raw values %#", async fields => {
    const { container } = await mount([{ id: "a", ...fields }]);
    expect(texts(container, "TD")).toEqual(Array(4).fill("—"));
    await open(container);
    expect(texts(container, "DD")).toEqual(Array(6).fill("—"));
    expect(container.textContent).not.toContain("private-");
  });

  it("updates an open summary by ID, then withholds totals if the run disappears", async () => {
    const { container, client, fetcher } = await mount([draft]);
    await open(container);
    client.setQueriesData({ queryKey: key }, { items: [posted, { ...draft, status: "approved", wht_baht: "201.65" }] });
    await settle();
    expect(texts(container, "DD")).toEqual(["Nov 2026", "1", "Approved", "฿30,000.00", "฿201.65", "฿29,050.00"]);
    client.setQueriesData({ queryKey: key }, { items: [posted] });
    await settle();
    expect(container.textContent).not.toMatch(/Nov 2026|201\.65|29,050|Draft review/);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it.each([
    { kind: "duplicate", id: "duplicate" },
    { kind: "missing", id: undefined },
  ])("never follows a replacement when the clicked ID was $kind", async ({ id }) => {
    const first = { ...posted, id };
    const second = { ...draft, id };
    let items: object[] = [first, second];
    const { container, get, client, fetcher } = await mountAiPage(<PayrollPage />, () => json({ items }),
      () => localStorage.setItem("obserp:locale", "en"));
    await open(container, 1);
    expect(texts(get("record-view"), "DD").slice(3, 6)).toEqual(["฿30,000.00", "฿200.00", "฿29,050.00"]);
    await client.invalidateQueries({ queryKey: key });
    await settle();
    expect(texts(get("record-view"), "DD")).toContain("฿30,000.00");
    items = [first, { ...first, net_baht: "222.00" }];
    await client.invalidateQueries({ queryKey: key });
    await settle();
    expect(texts(get("record-view"), "DD")).toEqual(["This record is no longer in the list."]);
    items = [first];
    await client.invalidateQueries({ queryKey: key });
    await settle();
    expect(texts(get("record-view"), "DD")).toEqual(["This record is no longer in the list."]);
    expect(container.textContent).not.toMatch(/private-|Nov 2026|30,000|29,050|Draft review/);
    expect(fetcher).toHaveBeenCalledTimes(4);
  });

  it("withholds the summary if a unique run is replaced by ambiguous IDs", async () => {
    const { container, client, get } = await mount([draft]);
    await open(container);
    client.setQueriesData({ queryKey: key }, { items: [{ ...posted, id: draft.id }, { ...draft, net_baht: "111.00" }] });
    await settle();
    expect(texts(get("record-view"), "DD")).toEqual(["This record is no longer in the list."]);
    expect(container.textContent).not.toMatch(/private-|30,000|29,050|Draft review/);
  });

  it("replaces open totals with loading, then resolves the same ID in the refreshed list", async () => {
    const pending = heldResponse();
    let reply = Promise.resolve(json({ items: [draft] }));
    const { container, get, client, fetcher } = await mountAiPage(<PayrollPage />, () => reply,
      () => localStorage.setItem("obserp:locale", "en"));
    await open(container);
    expect(texts(get("record-view"), "DD")).toContain("฿30,000.00");
    reply = pending.response;
    const refresh = client.resetQueries({ queryKey: key });
    await settle();
    expect(get("loading-state").textContent).toBe("Loading workspace data...");
    expect(texts(get("record-view"), "DD")).toEqual(["Loading workspace data..."]);
    expect(container.textContent).not.toMatch(/private-|Nov 2026|30,000|29,050|Draft review/);
    pending.release(json({ items: [posted, { ...draft, status: "approved", gross_baht: "32000.01" }] }));
    await refresh;
    await settle();
    expect(texts(get("record-view"), "DD")).toEqual(["Nov 2026", "1", "Approved", "฿32,000.01", "฿200.00", "฿29,050.00"]);
    expect(fetcher).toHaveBeenCalledTimes(2);
  });

  it("reuses the fresh list when reopening payroll in the same scope", async () => {
    const { container, click, fetcher } = await mountAiPage(<ScopedPayroll change={{}} />, () => json({ items: [draft] }));
    await click("toggle-page");
    expect(rows(container)).toHaveLength(0);
    await click("toggle-page");
    await open(container);
    expect(texts(container, "DD")).toContain("฿30,000.00");
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it.each([
    { scope: "site", change: { operating_site: "south" } },
    { scope: "role", change: { role: "admin" } },
    { scope: "user", change: { user_id: "another-reader" } },
  ])("discards the open summary and late response after a $scope change even with the same ID", async ({ change }) => {
    const old = heldResponse();
    const next = heldResponse();
    const replies = [Promise.resolve(json({ items: [draft] })), old.response, next.response];
    const { container, get, find, click, client, fetcher } = await mountAiPage(<ScopedPayroll change={change} />,
      () => replies.shift()!, () => localStorage.setItem("obserp:locale", "en"));
    const unrelated = ["module", "unrelated"];
    client.setQueryData(unrelated, "untouched");
    await open(container);
    expect(texts(get("record-view"), "DD")).toContain("฿30,000.00");
    const refresh = client.invalidateQueries({ queryKey: key });
    await settle();
    expect(fetcher).toHaveBeenCalledTimes(2);
    await click("change-scope");
    expect(container.textContent).not.toMatch(/private-|Nov 2026|30,000|29,050|Draft review/);
    expect(find("record-view")).toBeNull();
    expect(find("loading-state")).not.toBeNull();
    expect(client.getQueriesData({ queryKey: key }).map(([, data]) => data)).toEqual([undefined]);
    const current = { ...posted, id: draft.id };
    next.release(json({ items: [current] }));
    await settle();
    expect(find("record-view")).toBeNull();
    expect(texts(container, "TD")).toEqual(["Oct 2026", "0", "Posted", "฿1,234.56"]);
    await open(container);
    old.release(json({ items: [{ ...draft, gross_baht: "44444.44" }] }));
    await refresh;
    await settle();
    expect(texts(get("record-view"), "DD")).toEqual(["Oct 2026", "0", "Posted", "฿9,007,199,254,740,993.01", "฿0.00", "฿1,234.56"]);
    expect(container.textContent).not.toMatch(/private-|Nov 2026|30,000|29,050|44,444|Draft review/);
    expect(client.getQueriesData({ queryKey: key }).map(([, data]) => data)).toEqual([{ items: [current] }]);
    expect(client.getQueryData(unrelated)).toBe("untouched");
    expect(fetcher).toHaveBeenCalledTimes(3);
  });

  it("explains a disappeared run in Thai without retaining its details", async () => {
    const { container, client, get } = await mount([draft], "th");
    await open(container);
    client.setQueriesData({ queryKey: key }, { items: [posted] });
    await settle();
    expect(texts(get("record-view"), "DT")).toEqual(["สถานะ"]);
    expect(texts(get("record-view"), "DD")).toEqual(["ไม่พบรายการนี้ในรายการปัจจุบัน"]);
    expect(container.textContent).not.toMatch(/private-|พ.ย. 2569|30,000|29,050|ตรวจสอบร่าง|no longer/);
  });

  it.each([403, 503])("does not retain a previous summary after a %i refresh", async status => {
    const { container, client, get, fetcher } = await mount([draft]);
    fetcher.mockResolvedValueOnce(json({ message: "private-error" }, status));
    await open(container);
    await client.refetchQueries({ queryKey: key });
    await settle();
    expect(get("error-state").textContent).toContain(status === 403 ? "cannot view" : "Failed to load");
    expect(container.textContent).not.toMatch(/private-|Nov 2026|30,000|29,050|Draft review/);
  });

  it("keeps the loading and empty states free of payroll details", async () => {
    let resolve!: (response: Response) => void;
    const pending = new Promise<Response>(done => { resolve = done; });
    const { container, find } = await mountAiPage(<PayrollPage />, () => pending);
    expect(find("loading-state")).not.toBeNull();
    resolve(json({ items: [] }));
    await settle();
    expect(find("empty-state")).not.toBeNull();
    expect(tags(container, "DIALOG")).toHaveLength(0);
    expect(rows(container)).toHaveLength(0);
  });

  it("keeps payroll visibility separate from HR and approval privileges", () => {
    expect(buildAccess({ role: "member", permissions: ["hr:access"] }).canPath("/payroll")).toBe(false);
    const reader = buildAccess({ role: "member", permissions: ["payroll:access"] });
    expect(reader.canPath("/payroll")).toBe(true);
    expect(reader.can("payroll", "approve")).toBe(false);
  });
});
