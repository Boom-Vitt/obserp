import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { TelesalePage } from "../routes/commercial";
import { byTestId, FakeDocument, FakeElement, type FakeNode, fire, settle } from "./fakeDom";

vi.mock("@tanstack/react-router", async original => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  useRouter: () => null,
}));

const list = "/api/v2/commercial/telesale";
const utc = "2026-12-31T17:15:00.123456Z";
const callback = { outcome: "callback", follow_up_at: utc, duration_sec: 0 };
const demo = { outcome: "demo_booked", duration_sec: 312 };
const tags = (node: FakeNode, tag: string): FakeElement[] => node.childNodes.flatMap(child =>
  child instanceof FakeElement ? [...(child.tagName === tag ? [child] : []), ...tags(child, tag)] : []);
const button = (node: FakeNode, text: string) => tags(node, "BUTTON").find(b => b.textContent === text)!;
const handlers = (el: FakeElement) =>
  (el as unknown as Record<string, { onKeyDown: (event: unknown) => void; onClose: (event: unknown) => void }>)
    [Object.keys(el).find(key => key.startsWith("__reactProps$"))!];

let cleanup: () => void;
afterEach(async () => {
  await act(async () => cleanup());
  vi.unstubAllGlobals();
});

async function mount(locale: string, data: Record<string, unknown>[]) {
  const items = data.map((row, i) => ({
    id: "call-" + i, lead_name: "Sample " + i, outcome: "answered", owner_user_id: "private-owner",
    queue_id: "private-queue", contact_id: "private-contact", ...row,
  }));
  const doc = new FakeDocument();
  const win = Object.assign(new EventTarget(), { document: doc, HTMLIFrameElement: class {}, setTimeout, clearTimeout,
    location: { search: "" }, localStorage: { getItem: (key: string) => key === "obserp:locale" ? locale : null } });
  doc.defaultView = win;
  const calls: string[] = [];
  const fetch = async (url: string, init?: RequestInit) => {
    calls.push((init?.method ?? "GET") + " " + url);
    if (url !== list) throw new Error("Unexpected request");
    return Response.json({ items });
  };
  for (const [key, value] of Object.entries({ window: win, document: doc, fetch, IS_REACT_ACT_ENVIRONMENT: true,
    HTMLElement: FakeElement, Element: FakeElement, ShadowRoot: class {} })) vi.stubGlobal(key, value);
  const { createRoot } = await import("react-dom/client");
  const node = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(node as unknown as Element);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  cleanup = () => { root.unmount(); client.clear(); };
  const session = { authenticated: true, role: "member", org_id: "org", user_id: "reader", permissions: ["telesale:access"] };
  await act(async () => root.render(<QueryClientProvider client={client}>
    <AuthContext.Provider value={{ ready: true, status: "authenticated", session, landing: false, clearLanding: vi.fn(), signOut: vi.fn() }}>
      <I18nProvider><TelesalePage /></I18nProvider>
    </AuthContext.Provider>
  </QueryClientProvider>));
  await settle();
  return { node, calls, rows: tags(node, "TR").slice(1) };
}

function expectTitle(dialog: FakeElement, title: string) {
  const heading = tags(dialog, "H2")[0];
  expect(heading?.textContent).toBe(title);
  expect(heading.getAttribute("id")).toBeTruthy();
  expect(dialog.getAttribute("aria-labelledby")).toBe(heading.getAttribute("id"));
}

for (const locale of ["th", "en"]) {
  const th = locale === "th";
  const zero = th ? "ระบบระบุ 0 วินาที (ยังไม่ยืนยัน)" : "Reported 0 seconds (unconfirmed)";
  const positive = th ? "312 วินาที" : "312 seconds";
  const missing = th ? "ไม่มีข้อมูลระยะเวลา" : "Duration unavailable";
  const when = th ? "1 ม.ค. 2570 00:15 (เวลากรุงเทพฯ)" : "1 Jan 2027, 00:15 (Bangkok time)";
  const unavailable = th ? "ไม่มีข้อมูลเวลานัดโทรกลับ" : "Callback time unavailable";
  const review = th ? "ตรวจรายการที่เลือก" : "Review selected";

  it(`79,143: distinguishes reported zero, positive seconds and unusable durations (${locale})`, async () => {
    const { node, rows, calls } = await mount(locale, [
      { duration_sec: 0, started_at: "2026-12-01T12:00:00Z", ended_at: "2026-12-01T12:08:00Z" },
      demo, { duration_sec: 1 }, {}, { duration_sec: null }, { duration_sec: -5 }, { duration_sec: "private-value" },
      { duration_sec: { raw: "private-field" } },
    ]);
    expect(tags(rows[0], "TD")[1].textContent).toBe(th ? "รับสาย" : "Answered");
    expect(rows.map(row => tags(row, "TD")[2].textContent)).toEqual([
      zero, positive, th ? "1 วินาที" : "1 second", missing, missing, missing, missing, missing,
    ]);
    expect(tags(node, "TABLE")[0].getAttribute("class")).toContain("cl-table-stack");
    expect(tags(node, "SECTION")[0].getAttribute("class")).toContain("[overflow-wrap:anywhere]");
    expect(calls).toEqual(["GET " + list]);
  });

  it(`79,143: shows only explicit callback instants in Bangkok and ignores stale times (${locale})`, async () => {
    const invalid = [undefined, null, "private-time", "2026-12-31", "2026-12-31T17:15:00", "2026-02-30T09:00:00Z", "2026-12-31T24:00:00Z"];
    const { node, rows, calls } = await mount(locale, [
      callback, { ...callback, follow_up_at: "2026-12-31T12:15:00-05:00" },
      ...invalid.map(follow_up_at => ({ ...callback, follow_up_at })),
      { outcome: "dnc", follow_up_at: utc }, { outcome: "no_answer", follow_up_at: utc },
    ]);
    for (const row of rows.slice(0, 2)) {
      expect.soft(row.textContent).toContain(th ? "นัดโทรกลับ" : "Callback");
      expect.soft(row.textContent).toContain(when);
    }
    for (const row of rows.slice(2, -2)) expect.soft(row.textContent).toContain(unavailable);
    expect(rows.at(-2)!.textContent).toContain(th ? "ห้ามโทร" : "Do not call");
    expect(rows.at(-1)!.textContent).toContain(th ? "ไม่รับสาย" : "No answer");
    for (const row of rows.slice(-2)) expect(row.textContent).not.toMatch(/Bangkok|กรุงเทพ|Callback|โทรกลับ/);
    await fire(rows[4], "onClick", { target: { closest: () => null } });
    expect(byTestId(node, "record-view")!.textContent).toContain(unavailable);
    expect(node.textContent).not.toMatch(/private-|Invalid Date|2026-/);
    expect(tags(node, "A")).toHaveLength(0);
    expect(calls).toEqual(["GET " + list]);
  });

  it(`79,143: names ordinary details on click and Enter without extra reads or actions (${locale})`, async () => {
    const { node, rows, calls } = await mount(locale, [callback, demo]);
    for (const [i, row] of rows.entries()) {
      if (i === 0) await fire(row, "onClick", { target: { closest: () => null } });
      else {
        const preventDefault = vi.fn();
        await act(async () => handlers(row).onKeyDown({ key: "Enter", target: row, currentTarget: row, preventDefault }));
        expect(preventDefault).toHaveBeenCalledOnce();
      }
      const detail = byTestId(node, "record-view")!;
      expectTitle(detail, th ? "รายละเอียดการโทร" : "Call details");
      expect(detail.textContent).toContain("Sample " + i);
      expect(detail.textContent).toContain(i === 0 ? zero : positive);
      if (i === 0) expect(detail.textContent).toContain(when);
      expect(detail.textContent).not.toContain("private-");
      expect(tags(detail, "A")).toHaveLength(0);
      expect(tags(detail, "BUTTON").map(b => b.getAttribute("aria-label"))).toEqual([th ? "ปิด" : "Close"]);
      await act(async () => handlers(detail).onClose({ currentTarget: { open: false } }));
      expect(tags(node, "DIALOG")).toHaveLength(0);
    }
    expect(calls).toEqual(["GET " + list]);
  });

  it(`79,143: retains two-row review with the corresponding call fields (${locale})`, async () => {
    const { node, rows, calls } = await mount(locale, [callback, demo]);
    await fire(button(node, th ? "เลือกแถว" : "Select rows"), "onClick");
    for (const row of rows) await fire(tags(row, "INPUT")[0], "onChange", { currentTarget: { checked: true } });
    await fire(button(node, review), "onClick");
    const dialog = tags(node, "DIALOG")[0];
    expectTitle(dialog, review);
    expect(dialog.textContent).toContain("1 / 2");
    expect.soft(dialog.textContent).toContain(when);
    await fire(button(dialog, th ? "ถัดไป" : "Next"), "onClick");
    expect(dialog.textContent).toContain("2 / 2");
    expect(dialog.textContent).toContain("Sample 1");
    expect.soft(dialog.textContent).toContain(positive);
    expect(dialog.textContent).not.toContain(when);
    await fire(button(dialog, th ? "ก่อนหน้า" : "Previous"), "onClick");
    expect(dialog.textContent).toContain("Sample 0");
    expect(dialog.textContent).toContain(zero);
    expect(calls).toEqual(["GET " + list]);
  });
}
