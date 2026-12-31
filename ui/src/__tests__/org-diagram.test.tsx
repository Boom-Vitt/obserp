import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { ToastProvider } from "../components/ToastProvider";
import { I18nProvider } from "../lib/i18n";
import { OrgChartPage } from "../routes/ops/OrgChart";
import { buildUnits, linkPairs } from "../routes/ops/OrgDiagram";
import { FakeDocument, FakeElement, fire, settle, type FakeNode } from "./fakeDom";

const endpoint = "/api/v2/ops/org-chart";
// Synthetic units: three levels, a vacancy, a parent outside the rows, a two-unit loop and a self loop.
const rows = [
  { id: "u1", name: "Hospital", name_th: "โรงพยาบาลทดสอบ", parent_id: null, manager_name: "ผู้อำนวยการทดสอบ", headcount: 3 },
  { id: "u2", name: "Nursing", name_th: "ฝ่ายการพยาบาลทดสอบ", parent_id: "u1", manager_name: "หัวหน้าทดสอบ ก", headcount: 2 },
  { id: "u3", name: "Ward", name_th: "หอผู้ป่วยทดสอบ", parent_id: "u2", manager_name: "", headcount: 0 },
  { id: "u4", name: "Lab", name_th: "", parent_id: "hidden-9", manager_name: "หัวหน้าทดสอบ ข", headcount: 1 },
  { id: "u5", name: "Loop A", name_th: "วงทดสอบ ก", parent_id: "u6", manager_name: "หัวหน้าทดสอบ ค", headcount: 1 },
  { id: "u6", name: "Loop B", name_th: "วงทดสอบ ข", parent_id: "u5", manager_name: null, headcount: null },
  { id: "u7", name: "Self", name_th: "หน่วยวนตัวเอง", parent_id: "u7", manager_name: "หัวหน้าทดสอบ ง", headcount: 5 },
];
const viewer: SessionInfo = {
  authenticated: true, role: "member", permissions: ["organization:access"],
  org_id: "fixture", user_id: "viewer", session_id: "test",
};
const creator: SessionInfo = { ...viewer, user_id: "creator", permissions: ["organization:access", "organization:create"] };

let doc: FakeDocument;
let createRoot: typeof import("react-dom/client").createRoot;
let root: ReturnType<typeof createRoot> | undefined;

beforeAll(async () => {
  doc = new FakeDocument();
  const win = Object.assign(new EventTarget(), {
    document: doc, HTMLIFrameElement: class {},
    localStorage: { getItem: () => null, setItem: vi.fn(), removeItem: vi.fn() },
    setTimeout, clearTimeout,
  });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  ({ createRoot } = await import("react-dom/client"));
  // Warm the lazily loaded diagram so a busy full run does not outwait the render loop.
  await import("../routes/ops/OrgDiagram");
});
afterEach(async () => {
  await act(async () => root?.unmount());
  root = undefined;
  doc.body.textContent = "";
});
afterAll(() => vi.unstubAllGlobals());

function findAll(node: FakeNode, match: (element: FakeElement) => boolean, out: FakeElement[] = []) {
  if (node instanceof FakeElement && match(node)) out.push(node);
  for (const child of node.childNodes) findAll(child, match, out);
  return out;
}
const button = (name: string) => findAll(doc.body, (el) =>
  el.tagName === "BUTTON" && (el.getAttribute("aria-label") ?? el.textContent) === name)[0];
const cards = () => findAll(doc.body, (el) => el.tagName === "LI" && el.hasAttribute("data-org-unit"));
const order = () => cards().map((el) => el.getAttribute("data-org-unit"));
const card = (id: string) => cards().find((el) => el.getAttribute("data-org-unit") === id)!;
const props = (el: FakeElement) =>
  (el as unknown as Record<string, Record<string, (e?: unknown) => void>>)[Object.keys(el).find((k) => k.startsWith("__reactProps$"))!];

async function press(name: string) {
  const element = button(name);
  expect(element, `button ${name}`).toBeDefined();
  expect(element.hasAttribute("disabled"), `button ${name} enabled`).toBe(false);
  await act(async () => props(element).onClick({ detail: 0 }));
}

function response(status: number, body: unknown) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

// React 19 sets an input's name as a property, not an attribute.
const nameInputs = () => findAll(doc.body, (el) => el.tagName === "INPUT" && (el as unknown as { name?: string }).name === "name");

type Call = { url: string; method: string; body?: unknown };
const listed = () => Promise.resolve(response(200, { items: rows, total: rows.length, has_more: false }));
async function openOrg({
  session = viewer,
  ready = true,
  get = listed,
  seed = false,
  post = (): Promise<Response> => Promise.resolve(response(200, { item: { id: "new" } })),
} = {}) {
  const calls: Call[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url: string, init: RequestInit = {}) => {
    const method = init.method ?? "GET";
    calls.push({ url, method, body: init.body ? JSON.parse(String(init.body)) : undefined });
    if (method === "GET" && url === endpoint) return get();
    if (method === "POST" && url === endpoint) return post();
    return response(404, { error: "not_found" });
  }));
  // Mutations default to retrying here, so the page must refuse a retry itself.
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: 2, retryDelay: 0 } } });
  // A cache left from an earlier load, as after a session change.
  if (seed) qc.setQueryData(["module", endpoint], { items: rows, total: rows.length, has_more: false });
  const container = doc.body.appendChild(doc.createElement("div"));
  root = createRoot(container as unknown as HTMLElement);
  await act(async () => root!.render(
    <QueryClientProvider client={qc}>
      <I18nProvider>
        <ToastProvider>
          <AuthContext.Provider value={{
            status: "authenticated", ready, session, signOut: async () => {}, landing: false, clearLanding: () => {},
          }}>
            <OrgChartPage />
          </AuthContext.Provider>
        </ToastProvider>
      </I18nProvider>
    </QueryClientProvider>,
  ));
  for (let i = 0; i < 10 && ready && cards().length === 0; i++) await settle();
  return { container, calls };
}

const nonGet = (calls: Call[]) => calls.filter((c) => c.method !== "GET");

describe("organization diagram", () => {
  it("builds one node per returned unit and links only between returned rows, without fetching a hidden parent", async () => {
    const { container, calls } = await openOrg();
    expect(order()).toEqual(["u1", "u2", "u3", "u4", "u5", "u6", "u7"]);
    expect(button("โรงพยาบาลทดสอบ")).toBeDefined();
    expect(button("Lab")).toBeDefined();
    expect(card("u2").textContent).toContain("ขึ้นกับ โรงพยาบาลทดสอบ");
    expect(card("u3").textContent).toContain("ขึ้นกับ ฝ่ายการพยาบาลทดสอบ");
    expect(card("u1").textContent).not.toContain("ขึ้นกับ");
    expect(card("u2").textContent).toContain("หัวหน้าทดสอบ ก");
    expect(card("u2").textContent).toContain("2 คน");
    expect(container.textContent).not.toContain("hidden-9");
    expect(calls).toEqual([{ url: endpoint, method: "GET", body: undefined }]);
  });

  it("hides names and headcounts the list hides when a refresh is refused, and shows them again after a good reload", async () => {
    let status = 200;
    const { container } = await openOrg({
      get: () => status === 200 ? listed() : Promise.resolve(response(status, { error: "fixture_refused" })),
    });
    expect(cards()).toHaveLength(7);
    status = 403;
    await press("รีเฟรช");
    for (let i = 0; i < 3; i++) await settle();
    expect(findAll(doc.body, (el) => el.getAttribute("data-testid") === "error-state")).toHaveLength(1);
    expect(cards()).toEqual([]);
    for (const shown of ["โรงพยาบาลทดสอบ", "ผู้อำนวยการทดสอบ", "หัวหน้าทดสอบ ก", "3 คน", "ผังหน่วยงาน"]) {
      expect(container.textContent).not.toContain(shown);
    }
    status = 200;
    await press("ลองใหม่");
    for (let i = 0; i < 3; i++) await settle();
    expect(cards()).toHaveLength(7);
  });

  it("shows no cached unit while the session is not ready, as the list shows none", async () => {
    const { container, calls } = await openOrg({ ready: false, seed: true });
    await settle();
    expect(findAll(doc.body, (el) => el.getAttribute("data-testid") === "loading-state")).toHaveLength(1);
    expect(cards()).toEqual([]);
    expect(container.textContent).not.toContain("โรงพยาบาลทดสอบ");
    expect(calls).toEqual([]);
  });

  it("links each unit to its returned parent only, in any local order", () => {
    const units = buildUnits(rows, true);
    const pairs = (ids: string[]) => linkPairs(ids, units, "")
      .map(({ from, to, cycle }) => `${ids[from]}>${ids[to]}${cycle ? " loop" : ""}`).sort();
    const expected = ["u1>u2", "u2>u3", "u5>u6 loop", "u6>u5 loop"];
    expect(pairs(units.map((unit) => unit.id))).toEqual(expected);
    expect(pairs(["u7", "u3", "u6", "u4", "u2", "u5", "u1"])).toEqual(expected);
    expect(linkPairs(["u1", "u2"], units, "u2").find((link) => link.to === 1)?.active).toBe(true);
  });

  it("marks vacant, missing-parent and circular units distinctly and keeps the loop finite", async () => {
    await openOrg();
    expect(card("u3").hasAttribute("data-vacant")).toBe(true);
    expect(card("u3").textContent).toContain("หัวหน้า ไม่ระบุ");
    expect(card("u6").hasAttribute("data-vacant")).toBe(true);
    expect(card("u2").hasAttribute("data-vacant")).toBe(false);
    expect(card("u4").hasAttribute("data-missing-parent")).toBe(true);
    expect(card("u4").textContent).toContain("ขึ้นกับหน่วยที่ไม่อยู่ในรายการนี้");
    expect(card("u4").textContent).not.toContain("สิทธิ์");
    expect(card("u1").hasAttribute("data-missing-parent")).toBe(false);
    for (const id of ["u5", "u6", "u7"]) {
      expect(card(id).hasAttribute("data-cycle"), id).toBe(true);
      expect(card(id).textContent).toContain("ข้อมูลสายงานวนซ้ำ");
    }
    for (const id of ["u1", "u2", "u3", "u4"]) expect(card(id).hasAttribute("data-cycle"), id).toBe(false);
  });

  it("nests a unit that hangs off a loop under the loop even when the rows list it first", () => {
    const units = buildUnits([
      { id: "d", name: "Desk", parent_id: "a" },
      { id: "a", name: "Loop A", parent_id: "b" },
      { id: "b", name: "Loop B", parent_id: "a" },
    ], false);
    expect(units.map((u) => [u.id, u.depth, u.cycle])).toEqual([["a", 0, true], ["d", 1, false], ["b", 1, true]]);
  });

  it("reaches three levels by keyboard and moves a chosen unit to a chosen place without changing its parent", async () => {
    const { container, calls } = await openOrg();
    const depth = ["u1", "u2", "u3"].map((id) => card(id).getAttribute("data-depth"));
    expect(depth).toEqual(["0", "1", "2"]);
    for (const name of ["โรงพยาบาลทดสอบ", "ฝ่ายการพยาบาลทดสอบ", "หอผู้ป่วยทดสอบ"]) {
      expect(button(name)?.hasAttribute("disabled")).toBe(false);
      expect(button(name)?.getAttribute("tabindex")).toBeNull();
    }
    await press("หอผู้ป่วยทดสอบ");
    expect(button("หอผู้ป่วยทดสอบ").getAttribute("aria-pressed")).toBe("true");
    expect(button("โรงพยาบาลทดสอบ").getAttribute("aria-pressed")).toBe("false");
    const hint = findAll(doc.body, (el) => el.getAttribute("role") === "status")[0];
    expect(hint).toBeDefined();
    await press("ย้าย หอผู้ป่วยทดสอบ");
    expect(button("ย้าย หอผู้ป่วยทดสอบ").getAttribute("aria-pressed")).toBe("true");
    expect(hint.textContent).toContain("หอผู้ป่วยทดสอบ");
    const section = findAll(doc.body, (el) => el.tagName === "SECTION" && el.getAttribute("class")?.includes("org-diagram") === true)[0];
    await act(async () => props(section).onKeyDown({ key: "Escape", stopPropagation() {} }));
    expect(button("ย้าย หอผู้ป่วยทดสอบ").getAttribute("aria-pressed")).toBe("false");
    await press("ย้าย หอผู้ป่วยทดสอบ");
    await press("โรงพยาบาลทดสอบ");
    expect(order()).toEqual(["u3", "u1", "u2", "u4", "u5", "u6", "u7"]);
    expect(card("u3").textContent).toContain("ขึ้นกับ ฝ่ายการพยาบาลทดสอบ");
    expect(card("u3").getAttribute("data-depth")).toBe("2");
    expect(container.textContent).toContain("จัดวางบนหน้าจอนี้เท่านั้น ไม่บันทึก");
    expect(container.textContent).toContain("Layout only, not saved");
    expect(nonGet(calls)).toEqual([]);
  });

  it("moves by drag and by command, undoes in order, and sends nothing", async () => {
    const { container, calls } = await openOrg();
    const handle = button("ย้าย ฝ่ายการพยาบาลทดสอบ");
    vi.stubGlobal("document", Object.assign(doc, { elementFromPoint: () => ({ closest: () => card("u5") }) }));
    const p = props(handle);
    await act(async () => p.onPointerDown({ button: 0, pointerId: 1, clientX: 0, clientY: 0, currentTarget: { setPointerCapture() {} } }));
    await act(async () => p.onPointerMove({ pointerId: 1, clientX: 0, clientY: 60 }));
    expect(card("u5").hasAttribute("data-over")).toBe(true);
    await act(async () => p.onPointerUp({ pointerId: 1, clientX: 0, clientY: 60 }));
    expect(order()).toEqual(["u1", "u3", "u4", "u5", "u2", "u6", "u7"]);
    expect(card("u2").textContent).toContain("ขึ้นกับ โรงพยาบาลทดสอบ");
    await press("Lab");
    await press("เลื่อนขึ้น");
    expect(order()).toEqual(["u1", "u4", "u3", "u5", "u2", "u6", "u7"]);
    await press("เลื่อนลง");
    await press("เลื่อนลง");
    expect(order()).toEqual(["u1", "u3", "u5", "u4", "u2", "u6", "u7"]);
    expect(container.textContent).toContain("ไม่บันทึก");
    await press("ย้อนการจัดวาง");
    await press("ย้อนการจัดวาง");
    expect(order()).toEqual(["u1", "u4", "u3", "u5", "u2", "u6", "u7"]);
    await press("ย้อนการจัดวาง");
    await press("ย้อนการจัดวาง");
    expect(order()).toEqual(["u1", "u2", "u3", "u4", "u5", "u6", "u7"]);
    expect(button("ย้อนการจัดวาง")).toBeUndefined();
    expect(calls).toEqual([{ url: endpoint, method: "GET", body: undefined }]);
  });

  it("hides the create form without the create permission and offers no parent change", async () => {
    const { container, calls } = await openOrg();
    expect(nameInputs()).toEqual([]);
    expect(button("เพิ่มหน่วยงาน")).toBeUndefined();
    expect(container.textContent).not.toMatch(/เปลี่ยนสายงาน|เปลี่ยนต้นสังกัด/);
    expect(nonGet(calls)).toEqual([]);
  });

  it("confirms the trimmed name first, sends exactly one POST, disables a second submit while pending, and refreshes", async () => {
    let release!: (r: Response) => void;
    const { container, calls } = await openOrg({
      session: creator,
      post: () => new Promise<Response>((resolve) => { release = resolve; }),
    });
    const input = nameInputs()[0];
    const form = findAll(doc.body, (el) => el.tagName === "FORM")[0];
    await fire(input, "onChange", { target: { value: "  แผนกใหม่ทดสอบ  " } });
    await fire(form, "onSubmit", { preventDefault() {} });
    expect(nonGet(calls)).toEqual([]);
    expect(container.textContent).toContain("“แผนกใหม่ทดสอบ”");
    // The form echoes typed text; an unbroken name must wrap instead of widening a 320 px page.
    expect((form as unknown as { style: Record<string, unknown> }).style.overflowWrap).toBe("anywhere");
    await press("ยกเลิก");
    expect(button("ยืนยันสร้าง")).toBeUndefined();
    expect(nonGet(calls)).toEqual([]);
    await fire(form, "onSubmit", { preventDefault() {} });
    await press("ยืนยันสร้าง");
    await settle();
    expect(nonGet(calls)).toEqual([{ url: endpoint, method: "POST", body: { name: "แผนกใหม่ทดสอบ" } }]);
    expect(button("ยืนยันสร้าง")).toBeUndefined();
    expect(button("เพิ่มหน่วยงาน").hasAttribute("disabled")).toBe(true);
    await fire(form, "onSubmit", { preventDefault() {} });
    expect(button("ยืนยันสร้าง")).toBeUndefined();
    await act(async () => release(response(200, { item: { id: "u8" } })));
    await settle();
    expect(container.textContent).not.toContain("บันทึกข้อมูลไม่สำเร็จ");
    expect(nonGet(calls)).toHaveLength(1);
    expect(calls.filter((c) => c.method === "GET")).toHaveLength(2);
    expect(calls.every((c) => c.url === endpoint)).toBe(true);
  });

  for (const [status, message] of [[403, "บันทึกไม่ได้: บัญชีนี้ไม่มีสิทธิ์"], [409, "บันทึกข้อมูลไม่สำเร็จ"], [400, "บันทึกข้อมูลไม่สำเร็จ"]] as const) {
    it(`shows a ${status} in Thai and does not retry`, async () => {
      const { container, calls } = await openOrg({ session: creator, post: () => Promise.resolve(response(status, { error: "fixture_refused" })) });
      const input = nameInputs()[0];
      await fire(input, "onChange", { target: { value: "แผนกใหม่ทดสอบ" } });
      await fire(findAll(doc.body, (el) => el.tagName === "FORM")[0], "onSubmit", { preventDefault() {} });
      await press("ยืนยันสร้าง");
      for (let i = 0; i < 3; i++) await settle();
      expect(container.textContent).toContain(message);
      expect(nonGet(calls)).toEqual([{ url: endpoint, method: "POST", body: { name: "แผนกใหม่ทดสอบ" } }]);
      expect(calls.filter((c) => c.method === "GET")).toHaveLength(1);
    });
  }
});
