import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import PlannerPage from "../routes/ops/Planner";
import { FakeDocument, FakeElement, type FakeNode } from "./fakeDom";

const endpoint = "/api/v2/ops/plans";
const session: SessionInfo = {
  authenticated: true, role: "member", permissions: ["planner:access", "planner:edit"],
  org_id: "fixture", user_id: "member-a", session_id: "test",
};
const saved = {
  id: "fixture-plan", revision: 4, site: "N", team: "OPS", shared: true, title: "แผนทดสอบ",
  steps: [
    { id: "a", title: "ตรวจรายการ", person: "member-a", team: "OPS" },
    { id: "b", title: "ยืนยันรายการ", person: "member-a", team: "OPS" },
    { id: "c", title: "ส่งรายการ", person: "member-b", team: "OPS" },
  ],
  edges: [{ from: "a", to: "b" }],
};
const scope = (site: string, team: string, can_edit: boolean) => ({
  site, team, site_name: "สาขาทดสอบ", team_name: team, can_create: can_edit, can_edit,
});
const directory = {
  self: "member-a",
  scopes: [scope("N", "OPS", true), scope("N", "QA", true), scope("N", "VIEW", false), scope("S", "OPS", true)],
  plans: [{ id: saved.id, title: saved.title }],
  people: [
    { person: "member-a", name: "ตำแหน่งทดสอบ ก", site: "N", team: "OPS", manager: null },
    { person: "member-b", name: "ตำแหน่งทดสอบ ข", site: "N", team: "OPS", manager: "member-a" },
    { person: "member-c", name: "ตำแหน่งทดสอบ ค", site: "N", team: "QA", manager: "member-a" },
    { person: "member-d", name: "ตำแหน่งทีมอ่าน", site: "N", team: "VIEW", manager: null },
    { person: "member-e", name: "ตำแหน่งต่างสาขา", site: "S", team: "OPS", manager: null },
  ],
};

let doc: FakeDocument;
let createRoot: typeof import("react-dom/client").createRoot;
let root: ReturnType<typeof createRoot> | undefined;

beforeAll(async () => {
  doc = new FakeDocument();
  const win = Object.assign(new EventTarget(), { document: doc, HTMLIFrameElement: class {}, confirm: vi.fn(() => true) });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("sessionStorage", { getItem: () => saved.id, setItem: vi.fn(), removeItem: vi.fn() });
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  ({ createRoot } = await import("react-dom/client"));
});
afterEach(async () => {
  await act(async () => root?.unmount());
  root = undefined;
  doc.body.textContent = "";
  vi.mocked(window.confirm).mockReset().mockReturnValue(true);
});
afterAll(() => vi.unstubAllGlobals());

function find(node: FakeNode, match: (element: FakeElement) => boolean): FakeElement | undefined {
  if (node instanceof FakeElement && match(node)) return node;
  for (const child of node.childNodes) {
    const result = find(child, match);
    if (result) return result;
  }
}

const named = (name: string) => find(doc.body, (el) =>
  el.tagName === "BUTTON" && (el.getAttribute("aria-label") ?? el.textContent) === name,
);

async function click(name: string) {
  const element = named(name);
  expect(element, `button ${name}`).toBeDefined();
  const key = Object.keys(element!).find((k) => k.startsWith("__reactProps$"))!;
  const props = (element as unknown as Record<string, { onClick: () => void }>)[key];
  await act(async () => props.onClick());
}

function response(status: number, body: unknown) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

async function openPlan({ readOnly = false, status = 200 } = {}) {
  let persisted = saved;
  const mutations: { url: string; method: string; body: unknown }[] = [];
  const fixture = readOnly
    ? { ...directory, scopes: directory.scopes.map((s) => ({ ...s, can_create: false, can_edit: false })) }
    : directory;
  vi.stubGlobal("fetch", vi.fn(async (url: string, init: RequestInit) => {
    if (!init.method && url === endpoint) return response(200, fixture);
    if (!init.method && url === endpoint + "?id=" + saved.id) return response(200, persisted);
    const body = JSON.parse(String(init.body));
    mutations.push({ url, method: init.method!, body });
    if (status !== 200) return response(status, { error: "fixture_refused" });
    persisted = { ...saved, ...body, revision: saved.revision + 1 };
    return response(200, persisted);
  }));
  const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  qc.setQueryData(["planner", "fixture/member-a/test"], fixture);
  const container = doc.body.appendChild(doc.createElement("div"));
  root = createRoot(container as unknown as HTMLElement);
  await act(async () => root!.render(
    <QueryClientProvider client={qc}>
      <AuthContext.Provider value={{
        status: "authenticated", ready: true, session: readOnly ? { ...session, permissions: ["planner:access"] } : session,
        signOut: async () => {}, landing: false, clearLanding: () => {},
      }}>
        <I18nProvider><PlannerPage /></I18nProvider>
      </AuthContext.Provider>
    </QueryClientProvider>,
  ));
  return { container, mutations };
}

describe("visual plan editor", () => {
  it("rejects a connector that closes a cycle without changing the draft", async () => {
    const { container, mutations } = await openPlan();
    await click("เชื่อมจาก ยืนยันรายการ");
    await click("ตรวจรายการ");
    expect(container.textContent).toContain("เชื่อมได้เฉพาะขั้นตอนที่อยู่ถัดไป");
    expect(named("บันทึกแผน")?.hasAttribute("disabled")).toBe(true);
    expect(mutations).toEqual([]);
  });

  it("keeps a connected draft and its original revision when the server rejects a stale save", async () => {
    const { container, mutations } = await openPlan({ status: 409 });
    await click("เชื่อมจาก ยืนยันรายการ");
    await click("ส่งรายการ");
    await click("บันทึกแผน");
    expect(mutations).toEqual([{
      url: endpoint + "?id=" + saved.id, method: "PUT",
      body: {
        title: saved.title, site: "N", team: "OPS", shared: true, revision: 4, steps: saved.steps,
        edges: [{ from: "a", to: "b" }, { from: "b", to: "c" }],
      },
    }]);
    expect(container.textContent).toContain("แผนมีรุ่นใหม่แล้ว");
    expect(container.textContent).toContain("ยังไม่บันทึก");
    vi.mocked(window.confirm).mockReturnValue(false);
    await click("เปิดรุ่นที่บันทึก");
    expect(container.textContent).toContain("ยังไม่บันทึก");
    vi.mocked(window.confirm).mockReturnValue(true);
    await click("เปิดรุ่นที่บันทึก");
    expect(container.textContent).toContain("รุ่น 4");
    expect(named("บันทึกแผน")?.hasAttribute("disabled")).toBe(true);
  });

  it("shows the connected diagram to a read-only viewer without mutation controls", async () => {
    const { container, mutations } = await openPlan({ readOnly: true });
    expect(named("ตรวจรายการ")?.getAttribute("aria-describedby")).toBeTruthy();
    await click("ยืนยันรายการ");
    expect(container.textContent).toContain("อ่านอย่างเดียว");
    expect(named("เชื่อมจาก ยืนยันรายการ")).toBeUndefined();
    expect(named("มอบหมายให้ ตำแหน่งทดสอบ ข · OPS")).toBeUndefined();
    expect(named("+ เพิ่มขั้นตอน")).toBeUndefined();
    expect(named("เลื่อนขึ้น")).toBeUndefined();
    expect(named("บันทึกแผน")?.hasAttribute("disabled")).toBe(true);
    expect(mutations).toEqual([]);
  });

  it("uses only eligible plan assignments, preserving HR reporting lines and the existing save payload", async () => {
    const { container, mutations } = await openPlan();
    expect(named("มอบหมายให้ ตำแหน่งต่างสาขา · OPS")).toBeUndefined();
    expect(named("มอบหมายให้ ตำแหน่งทีมอ่าน · VIEW")).toBeUndefined();
    await click("มอบหมายให้ ตำแหน่งทดสอบ ค · QA");
    await click("บันทึกแผน");
    await click("ผังองค์กร");
    expect(container.textContent).toContain("รายงานต่อ ตำแหน่งทดสอบ ก");
    const seat = find(container, (el) => el.getAttribute("class") === "pl-seat" && el.textContent.startsWith("ตำแหน่งทดสอบ ค"));
    expect(seat?.textContent).toContain("รายงานต่อ ตำแหน่งทดสอบ ก");
    expect(seat?.textContent).toContain("รับผิดชอบ · ตรวจรายการ");
    expect(mutations).toEqual([{
      url: endpoint + "?id=" + saved.id, method: "PUT",
      body: {
        title: saved.title, site: "N", team: "OPS", shared: true, revision: 4, edges: saved.edges,
        steps: [{ ...saved.steps[0], team: "QA", person: "member-c" }, ...saved.steps.slice(1)],
      },
    }]);
  });

  it("moves an independent step, blocks a move across a dependency, and undoes back to the saved plan", async () => {
    const { container, mutations } = await openPlan();
    await click("ส่งรายการ");
    await click("เลื่อนขึ้น");
    expect(container.textContent).toContain("ยังไม่บันทึก");
    await click("ยืนยันรายการ");
    await click("เลื่อนขึ้น");
    await click("เลื่อนขึ้น");
    expect(container.textContent).toContain("ลำดับต้องอยู่หลังขั้นตอนที่เชื่อมเข้ามา");
    await click("ย้อนการแก้ไข");
    await click("ย้อนการแก้ไข");
    expect(named("ย้อนการแก้ไข")).toBeUndefined();
    expect(named("บันทึกแผน")?.hasAttribute("disabled")).toBe(true);
    expect(mutations).toEqual([]);
  });
});
