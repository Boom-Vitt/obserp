import { useState } from "react";
import { describe, expect, it } from "vitest";
import { AuthContext, useAuthSession, type SessionInfo } from "../components/AuthGate";
import { ClinicChartsPage } from "../routes/commercial";
import { SharedDomainPage } from "../routes/SharedDomainPage";
import { fire, settle, type FakeElement, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const endpoint = "/api/v2/commercial/clinic/charts";
const queryKey = ["module", endpoint];
const items = Array.from({ length: 20 }, (_, i) => ({
  id: "hidden-key-" + i, org_id: "hidden-org", patient_name: String(i + 1).padStart(5, "0"),
  visit_date: i ? "" : "2026-01-12", status: i === 1 ? "break_glass" : "care_team",
  soap_note: "hidden-soap", diagnosis: "hidden-diagnosis", clinical_notes: "hidden-notes",
  prescription: "hidden-rx", extra: "hidden-extra",
}));
const tags = (root: FakeNode, tag: string) => elements(root).filter(el => el.nodeName === tag);
const texts = (root: FakeNode, tag: string) => tags(root, tag).map(el => el.textContent);
const rows = (root: FakeNode) => tags(root, "TR").filter(el => el.hasAttribute("data-opens"));
const button = (root: FakeNode, label: string) => tags(root, "BUTTON").find(el => el.textContent === label)!;
const inputs = (root: FakeNode) => tags(root, "INPUT") as (FakeElement & { type: string; value: string })[];
const boxes = (root: FakeNode) => inputs(root).filter(el => el.type === "checkbox");
const search = (root: FakeNode) => inputs(root).find(el => el.type === "search")!;
const type = (root: FakeNode, value: string) => {
  const input = search(root);
  expect(input).toBeDefined();
  return fire(input, "onChange", { currentTarget: { value } });
};
const open = (root: FakeNode, index = 0) => fire(rows(root)[index], "onClick", { target: { closest: () => null } });
const announcements = (root: FakeNode) =>
  elements(root).filter(el => el.getAttribute("role") === "status" || el.hasAttribute("aria-live"));
const check = (box: FakeElement) => fire(box, "onChange", { currentTarget: { checked: true } });
const english = () => localStorage.setItem("obserp:locale", "en");
function noHiddenValues(root: FakeNode) {
  expect(root.textContent).not.toContain("hidden-");
  expect(elements(root).flatMap(el => [...el.attrs.values()]).join(" ")).not.toContain("hidden-");
}

function heldResponse() {
  let release!: (response: Response) => void;
  const response = new Promise<Response>(resolve => { release = resolve; });
  return { response, release };
}

function ScopedCharts({ change }: { change: Partial<SessionInfo> | "pause" }) {
  const auth = useAuthSession();
  const [changed, setChanged] = useState(false);
  const ready = !(changed && change === "pause");
  const session = { authenticated: true, org_id: "sample", user_id: "reader", operating_site: "east",
    session_id: "first", allowed_sites: ["east", "west"], role: "member", permissions: ["records:access"],
    ...(changed && change !== "pause" ? change : {}) };
  return <AuthContext.Provider value={{ ...auth, ready, session }}>
    <button data-testid="switch" onClick={() => setChanged(!changed)}>Switch</button>
    <ClinicChartsPage />
  </AuthContext.Provider>;
}

describe.each(["th", "en"])("QA365 clinic chart references (%s)", locale => {
  const th = locale === "th";
  const headers = th ? ["รหัสผู้ป่วย (HN)", "วันที่มารับบริการล่าสุด", "ประเภทการเข้าถึง"]
    : ["Patient reference (HN)", "Last visit", "Access type"];
  const select = th ? "เลือกแถว" : "Select rows";
  const review = th ? "ตรวจรายการที่เลือก" : "Review selected";
  const clear = th ? "ล้างการค้นหา" : "Clear search";
  const mount = () => mountAiPage(<ClinicChartsPage />, () => json({ items, total: 200, has_more: true }),
    () => localStorage.setItem("obserp:locale", locale));

  it("explains the metadata and opens a named three-field detail from 20 loaded charts", async () => {
    const { container, get, fetcher } = await mount();
    expect(rows(container)).toHaveLength(20);
    expect.soft(texts(container, "TH")).toEqual(headers);
    expect.soft(tags(rows(container)[0], "TD").map(el => el.getAttribute("data-label"))).toEqual(headers);
    expect(texts(rows(container)[0], "TD")).toEqual(["00001", th ? "12 ม.ค. 2569" : "12 Jan 2026", th ? "ทีมผู้ดูแล" : "Care team"]);
    expect(texts(rows(container)[1], "TD")).toEqual(["00002", "—", th ? "เปิดดูฉุกเฉิน" : "Emergency access"]);
    expect.soft(container.textContent).toContain(th ? "ไม่แสดงบันทึกการรักษา" : "Clinical notes are not displayed");
    expect.soft(container.textContent).not.toMatch(/#662|SOAP|encrypted|เข้ารหัส/);
    await open(container);
    const dialog = get("record-view");
    const heading = th ? "รายละเอียดเวชระเบียน" : "Chart details";
    expect.soft(texts(dialog, "H2")).toEqual([heading]);
    expect.soft(dialog.getAttribute("aria-label")).toBe(heading);
    expect(texts(dialog, "DT")).toEqual(headers);
    expect(texts(dialog, "DD")).toEqual(texts(rows(container)[0], "TD"));
    expect(tags(container, "A")).toHaveLength(0);
    noHiddenValues(container);
    expect(fetcher.mock.calls.map(([url, init]) => [url, init?.method ?? "GET"])).toEqual([[endpoint, "GET"]]);
  });

  it("finds only displayed references with literal zeros, reports no match and clears locally", async () => {
    const { container, click, client, fetcher, memory, win } = await mount();
    const input = search(container);
    expect(input).toBeDefined();
    expect(tags(container, "LABEL").find(el => el.contains(input))?.textContent).toContain(
      th ? "ค้นหารหัสผู้ป่วย (HN) ในรายการที่โหลดแล้ว" : "Search loaded charts by patient reference (HN)");
    expect(input.getAttribute("autoComplete") ?? input.getAttribute("autocomplete")).toBe("off");
    const keys = () => client.getQueryCache().getAll().map(q => q.queryKey);
    const before = keys();
    const saved = [...memory];
    await type(container, "00001");
    expect(rows(container)).toHaveLength(1);
    expect(texts(container, "TD")[0]).toBe("00001");
    expect(container.textContent).toContain(th ? "แสดง 1 จาก 20 รายการที่โหลดแล้ว" : "1 of 20 loaded charts");
    await type(container, "0002");
    expect(rows(container).map(row => texts(row, "TD")[0])).toEqual(["00002", "00020"]);
    for (const value of ["000001", "hidden-", "care_team", "2026", "Care team"]) {
      await type(container, value);
      expect(rows(container)).toHaveLength(0);
      expect(elements(container).some(el => el.getAttribute("role") === "status" &&
        el.textContent.includes(th ? "ไม่พบรหัสผู้ป่วยในรายการที่โหลดแล้ว" : "No matching patient reference in the loaded charts."))).toBe(true);
      expect(button(container, select)).toBeUndefined();
      expect(keys()).toEqual(before);
    }
    await click(button(container, clear));
    expect(input.value).toBe("");
    expect(rows(container)).toHaveLength(20);
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect([...memory]).toEqual(saved);
    expect(win.location.search).toBe("");
    noHiddenValues(container);
  });

  it("matches Thai and ASCII digits both ways without changing references or choosing a row", async () => {
    const references = ["00001", "Ab-๐๑.๒", "AB-01.2", "AB-1.2", "AB012"];
    const { container, fetcher, memory, client, win } = await mountAiPage(<ClinicChartsPage />, () => json({
      items: references.map((patient_name, i) => ({ ...items[i], patient_name, soap_note: "98765" })),
    }), () => localStorage.setItem("obserp:locale", locale));
    const saved = [...memory];
    const keys = () => client.getQueryCache().getAll().map(q => q.queryKey);
    const before = keys();
    const visible = () => rows(container).map(row => texts(row, "TD")[0]);
    await type(container, "๐๐๐๐๑");
    expect(visible()).toEqual(["00001"]);
    for (const value of ["ab-01.2", "  aB-๐1.๒  "]) {
      await type(container, value);
      expect(search(container).value).toBe(value);
      expect(visible()).toEqual(["Ab-๐๑.๒", "AB-01.2"]);
      expect(tags(container, "DIALOG")).toHaveLength(0);
      expect(boxes(container)).toHaveLength(0);
      expect(keys()).toEqual(before);
    }
    await open(container, 1);
    expect(texts(container, "DD")[0]).toBe("AB-01.2");
    await type(container, "๙๘๗๖๕");
    expect(visible()).toEqual([]);
    expect(tags(container, "DIALOG")).toHaveLength(0);
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect([...memory]).toEqual(saved);
    expect(win.location.search).toBe("");
  });

  it("announces only one polite, atomic count for matches, no matches and clear", async () => {
    const { container, click, fetcher } = await mount();
    const expectCount = (count: number) => {
      const live = announcements(container);
      expect(live).toHaveLength(1);
      expect(live[0].getAttribute("role")).toBe("status");
      expect(live[0].getAttribute("aria-live")).toBe("polite");
      expect(live[0].getAttribute("aria-atomic")).toBe("true");
      const label = th ? `แสดง ${count} จาก 20 รายการที่โหลดแล้ว` : `${count} of 20 loaded charts`;
      expect(live[0].textContent.startsWith(label)).toBe(true);
      expect(live[0].textContent).not.toMatch(/00001|0002|missing|HN|hidden-/);
    };
    await type(container, "00001");
    expectCount(1);
    await type(container, "0002");
    expectCount(2);
    await type(container, "missing");
    expectCount(0);
    await click(button(container, clear));
    expectCount(20);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it("reviews in display order from 1/2 to 2/2 and back without another read", async () => {
    const { container, click, fetcher } = await mount();
    const values = rows(container).map(row => texts(row, "TD"));
    await click(button(container, select));
    for (const index of [19, 0]) await check(boxes(container)[index]);
    await click(button(container, review));
    const dialog = tags(container, "DIALOG")[0];
    const previous = button(dialog, th ? "ก่อนหน้า" : "Previous");
    const next = button(dialog, th ? "ถัดไป" : "Next");
    expect(texts(dialog, "P")).toEqual(["1 / 2"]);
    expect(texts(dialog, "DD")).toEqual(values[0]);
    expect(previous.getAttribute("aria-disabled")).toBe("true");
    await click(next);
    expect(texts(dialog, "P")).toEqual(["2 / 2"]);
    expect(texts(dialog, "DD")).toEqual(values[19]);
    expect(next.getAttribute("aria-disabled")).toBe("true");
    await click(previous);
    expect(texts(dialog, "P")).toEqual(["1 / 2"]);
    expect(texts(dialog, "DD")).toEqual(values[0]);
    noHiddenValues(container);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it("drops review, selection and single detail when filtering, including on reset", async () => {
    const { container, click, fetcher } = await mount();
    await click(button(container, select));
    await check(boxes(container)[0]);
    await check(boxes(container)[19]);
    await click(button(container, review));
    await type(container, "00020");
    expect(rows(container)).toHaveLength(1);
    expect(tags(container, "DIALOG")).toHaveLength(0);
    expect(boxes(container)).toHaveLength(0);
    expect(button(container, review)).toBeUndefined();
    await open(container);
    expect(texts(container, "DD")[0]).toBe("00020");
    await type(container, "00001");
    expect(tags(container, "DIALOG")).toHaveLength(0);
    await click(button(container, clear));
    expect(tags(container, "DIALOG")).toHaveLength(0);
    expect(button(container, review)).toBeUndefined();
    expect(fetcher).toHaveBeenCalledTimes(1);
  });
});

it("keeps search and live result counts off other shared lists", async () => {
  const { container } = await mountAiPage(
    <SharedDomainPage routeKey="vendors" endpoint="/api/v2/finance/vendors" columns={[{ key: "title", label: "Name" }]} />,
    () => json({ items: [{ id: "sample", title: "Example" }] }), english);
  expect(rows(container)).toHaveLength(1);
  expect(search(container)).toBeUndefined();
  expect(announcements(container)).toHaveLength(0);
});

it("keeps fixture references literal and unknown, missing or malformed metadata unavailable", async () => {
  const { container, fetcher } = await mountAiPage(<ClinicChartsPage />, () => json({ items: [
    { id: "hidden-a", patient_name: "Example Alpha", status: "completed" },
    { id: "hidden-b", patient_name: "2026-01", status: "hidden-status", visit_date: "hidden-date" },
    { id: "hidden-c", patient_name: { name: "hidden-nested" }, visit_date: ["hidden-date"], status: ["care_team"] },
    { id: "hidden-d" },
    { id: "hidden-e", visit_date: "2026-02-30" },
  ], data: { extra: "hidden-raw" } }), english);
  expect(texts(container, "TD")).toEqual(["Example Alpha", "—", "—", "2026-01", "—", "—", ...Array(9).fill("—")]);
  await type(container, "alpha");
  expect(rows(container)).toHaveLength(1);
  await type(container, "hidden");
  expect(rows(container)).toHaveLength(0);
  noHiddenValues(container);
  expect(fetcher).toHaveBeenCalledTimes(1);
});

it("never offers raw diagnostics even to an admin when only a data payload arrives", async () => {
  const { container, find } = await mountAiPage(<ClinicChartsPage />, () => json({ data: [items[0]] }), english);
  expect(!!find("raw-diagnostics")).toBe(false);
  expect(find("empty-state")).not.toBeNull();
  expect(tags(container, "A")).toHaveLength(0);
  noHiddenValues(container);
});

it("withholds prior data during loading, on failed refresh and after retry", async () => {
  const pending = heldResponse();
  const replies = [pending.response, Promise.resolve(json({ message: "hidden-error" }, 403)), Promise.resolve(json({ items }))];
  const { container, get, client, click, fetcher } = await mountAiPage(<ClinicChartsPage />, () => replies.shift()!, english);
  expect(get("loading-state")).toBeDefined();
  expect(rows(container)).toHaveLength(0);
  pending.release(json({ items }));
  await settle();
  await type(container, "00001");
  await click(button(container, "Select rows"));
  await check(boxes(container)[0]);
  await open(container);
  expect(texts(container, "DD")[0]).toBe("00001");
  await client.invalidateQueries({ queryKey });
  await settle();
  expect(get("error-state").getAttribute("role")).toBe("alert");
  expect(tags(container, "DIALOG").length).toBe(0);
  expect(inputs(container)).toHaveLength(0);
  expect(container.textContent).not.toMatch(/00001|20 records|loaded charts|hidden-/);
  await click(button(container, "Retry"));
  expect(rows(container)).toHaveLength(20);
  expect(search(container).value).toBe("");
  expect(boxes(container)).toHaveLength(0);
  expect(tags(container, "DIALOG")).toHaveLength(0);
  expect(fetcher).toHaveBeenCalledTimes(3);
});

it("discards an open chart when a replacement row reuses its ID", async () => {
  const { container, client, fetcher } = await mountAiPage(<ClinicChartsPage />, () => json({ items }), english);
  await open(container);
  client.setQueriesData({ queryKey }, { items: [{ ...items[0], patient_name: "Replacement" }] });
  await settle();
  expect(texts(container, "TD")[0]).toBe("Replacement");
  expect(container.textContent).not.toContain("00001");
  expect(tags(container, "DIALOG")).toHaveLength(0);
  expect(fetcher).toHaveBeenCalledTimes(1);
});

it("withholds cached rows and controls while unready and starts fresh when ready again", async () => {
  const next = heldResponse();
  const replies = [Promise.resolve(json({ items })), next.response];
  const { container, get, click, client, fetcher } = await mountAiPage(<ScopedCharts change="pause" />, () => replies.shift()!, english);
  await type(container, "00001");
  await click(button(container, "Select rows"));
  await check(boxes(container)[0]);
  await click(button(container, "Review selected"));
  expect(texts(container, "DD")[0]).toBe("00001");
  await click("switch");
  const cached = { items: [{ ...items[0], patient_name: "Cached-example" }] };
  expect(client.setQueriesData({ queryKey }, cached).map(([, data]) => data)).toContainEqual(cached);
  await settle();
  expect(get("loading-state")).toBeDefined();
  expect(container.textContent).not.toMatch(/00001|Cached-example|loaded charts|hidden-/);
  expect(inputs(container)).toHaveLength(0);
  expect(rows(container)).toHaveLength(0);
  expect(tags(container, "DIALOG")).toHaveLength(0);
  expect(fetcher).toHaveBeenCalledTimes(1);
  await click("switch");
  expect(get("loading-state")).toBeDefined();
  next.release(json({ items: [{ ...items[0], patient_name: "Ready-example" }] }));
  await settle();
  expect(texts(container, "TD")[0]).toBe("Ready-example");
  expect(search(container).value).toBe("");
  expect(boxes(container)).toHaveLength(0);
  expect(tags(container, "DIALOG")).toHaveLength(0);
  expect(fetcher).toHaveBeenCalledTimes(2);
});

const scopeChanges = [
  { user_id: "other" }, { operating_site: "west" }, { role: "admin" }, { permissions: [] },
  { org_id: "other" }, { session_id: "second" }, { allowed_sites: ["east"] },
];
it.each(scopeChanges.flatMap(change => ["detail", "review"].map(view => ({ change, view }))))(
  "drops search, selection, $view and late data on scope change $change", async ({ change, view }) => {
    const old = heldResponse();
    const next = heldResponse();
    const replies = [Promise.resolve(json({ items })), old.response, next.response];
    const { container, get, click, client, fetcher } = await mountAiPage(<ScopedCharts change={change} />, () => replies.shift()!, english);
    await type(container, "00001");
    await click(button(container, "Select rows"));
    await check(boxes(container)[0]);
    if (view === "review") await click(button(container, "Review selected"));
    else await open(container);
    expect(texts(container, "DD")[0]).toBe("00001");
    const refresh = client.invalidateQueries({ queryKey });
    await settle();
    expect(fetcher).toHaveBeenCalledTimes(2);
    await click("switch");
    expect(get("loading-state")).toBeDefined();
    expect(container.textContent).not.toContain("00001");
    expect(inputs(container)).toHaveLength(0);
    expect(tags(container, "DIALOG")).toHaveLength(0);
    next.release(json({ items: [{ ...items[0], patient_name: "New-example" }] }));
    await settle();
    expect(texts(container, "TD")[0]).toBe("New-example");
    old.release(json({ items: [{ ...items[0], patient_name: "Late-example" }] }));
    await refresh;
    await settle();
    expect(texts(container, "TD")[0]).toBe("New-example");
    expect(container.textContent).not.toMatch(/00001|Late-example/);
    expect(search(container).value).toBe("");
    expect(boxes(container)).toHaveLength(0);
    expect(tags(container, "DIALOG")).toHaveLength(0);
    expect(client.getQueryCache().findAll({ queryKey })).toHaveLength(1);
    expect(fetcher).toHaveBeenCalledTimes(3);
  },
);
