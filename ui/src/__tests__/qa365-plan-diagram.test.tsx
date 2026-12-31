import { readFileSync } from "node:fs";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { afterAll, afterEach, beforeAll, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import PlannerPage, { type Edge } from "../routes/ops/Planner";
import { FakeDocument, FakeElement, fire, type FakeNode } from "./fakeDom";

const session: SessionInfo = {
  authenticated: true, role: "member", permissions: ["planner:access"],
  org_id: "fixture", user_id: "editor", session_id: "plan",
};
const parallel = [
  { from: "1", to: "2" }, { from: "1", to: "3" },
  { from: "2", to: "4" }, { from: "3", to: "4" },
];
const doc = new FakeDocument();
let createRoot: typeof import("react-dom/client").createRoot;
let root: ReturnType<typeof createRoot>;
let resize: () => void;
let pitch = 90;
let locale = "th";

beforeAll(async () => {
  const win = Object.assign(new EventTarget(), {
    document: doc, HTMLIFrameElement: class {}, localStorage: { getItem: () => locale },
  });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("sessionStorage", { getItem: () => "sample", setItem: vi.fn(), removeItem: vi.fn() });
  vi.stubGlobal("ResizeObserver", class {
    constructor(measure: () => void) { resize = measure; }
    observe() {}
    disconnect() {}
  });
  const create = doc.createElement.bind(doc);
  doc.createElement = (tag) => {
    const el = create(tag);
    Object.defineProperty(el, "children", { get: () => el.childNodes });
    return Object.assign(el, { getBoundingClientRect: () => tag === "ol"
      ? { top: 100, height: pitch * el.childNodes.length }
      : { top: 100 + pitch * el.parentNode!.childNodes.indexOf(el), height: 60 } });
  };
  ({ createRoot } = await import("react-dom/client"));
});
afterEach(async () => {
  await act(async () => root?.unmount());
  doc.body.textContent = "";
  pitch = 90;
});
afterAll(() => vi.unstubAllGlobals());

function all(tag: string, node: FakeNode = doc.body): FakeElement[] {
  return node.childNodes.flatMap((child) =>
    child instanceof FakeElement && child.tagName === tag ? [child, ...all(tag, child)] : all(tag, child));
}
function visibleText(node: FakeNode): string {
  if (node instanceof FakeElement && node.getAttribute("class") === "plan-sr") return "";
  return node.nodeValue ?? node.childNodes.map(visibleText).join("");
}
const button = (name: string) => all("BUTTON").find((b) => (b.getAttribute("aria-label") ?? b.textContent) === name)!;
const paths = () => all("PATH").map((p) => p.getAttribute("d")!);
const active = () => all("PATH").filter((p) => p.hasAttribute("data-active"));

async function open({ lang = "th", edges = parallel, count = 4, edit = false }: {
  lang?: string; edges?: Edge[]; count?: number; edit?: boolean;
} = {}) {
  locale = lang;
  const steps = Array.from({ length: count }, (_, i) => ({
    id: String(i + 1), title: "Step " + (i + 1), person: "a", team: "ops",
  }));
  const plan = { id: "sample", revision: 1, site: "N", team: "ops", shared: true, title: "Example", steps, edges };
  const scope = { site: "N", site_name: "North", team: "ops", team_name: "Operations", can_edit: edit, can_create: !edit };
  const directory = {
    self: "a", plans: [plan], scopes: [
      scope,
      { ...scope, team: "qa", team_name: "Quality", can_edit: !edit, can_create: edit },
      { ...scope, site: "S", site_name: "South", team_name: "Remote team" },
    ],
    people: [
      { person: "a", name: "Alex", site: "N", team: "ops", manager: null },
      { person: "b", name: "Bea", site: "N", team: "ops", manager: "a" },
      { person: "c", name: "Chris", site: "N", team: "qa", manager: "remote" },
      { person: "remote", name: "Elsewhere", site: "S", team: "ops", manager: null },
    ],
  };
  const fetch = vi.fn(async (url: string, init: RequestInit = {}) => {
    if (url !== "/api/v2/ops/plans?id=sample" || init.method) throw new Error("Unexpected request");
    return Response.json(plan);
  });
  vi.stubGlobal("fetch", fetch);
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(["planner", "fixture/editor/plan"], directory);
  root = createRoot(doc.body.appendChild(doc.createElement("div")) as unknown as HTMLElement);
  await act(async () => root.render(
    <QueryClientProvider client={client}>
      <I18nProvider>
        <AuthContext.Provider value={{
          status: "authenticated", ready: true, session: edit ? { ...session, permissions: ["planner:access", "planner:edit"] } : session,
          signOut: async () => {}, landing: false, clearLanding: () => {},
        }}>
          <PlannerPage />
        </AuthContext.Provider>
      </I18nProvider>
    </QueryClientProvider>,
  ));
  return fetch;
}

it("separates parallel ports and describes only direct neighbors on keyboard selection and resize", async () => {
  const fetch = await open();
  expect(paths()).toHaveLength(4);
  expect(active()).toHaveLength(2);
  const initialLinks = active().map((el) => el.getAttribute("d"));
  expect(new Set(paths().map((d) => d.split(" H")[0])).size).toBe(4);
  expect(new Set(paths().map((d) => d.split(" L").at(-1))).size).toBe(4);
  expect(button("Step 1").textContent).toContain("เชื่อมไป 2. Step 2, 3. Step 3");
  const middle = button("Step 2");
  middle.focus();
  await fire(middle, "onClick", { detail: 0 });
  expect(doc.activeElement === middle).toBe(true);
  expect(middle.getAttribute("aria-pressed")).toBe("true");
  const description = all("SMALL", middle).find((el) => el.getAttribute("id") === middle.getAttribute("aria-describedby"))!;
  expect(description.textContent).toContain("เชื่อมจาก 1. Step 1");
  expect(description.textContent).toContain("เชื่อมไป 4. Step 4");
  expect(description.textContent).not.toContain("Step 3");
  expect(all("SPAN", description).some((s) => s.getAttribute("class") === "plan-sr")).toBe(false);
  expect(active()).toHaveLength(2);
  expect(active().filter((el) => initialLinks.includes(el.getAttribute("d")))).toHaveLength(1);
  const before = paths();
  pitch = 130;
  await act(async () => resize());
  expect(paths()).not.toEqual(before);
  expect(all("SVG")[0].getAttribute("viewBox")).toMatch(/ 520$/);
  expect(fetch).toHaveBeenCalledTimes(1);
  expect(sessionStorage.setItem).not.toHaveBeenCalled();
  expect(all("SUMMARY")).toHaveLength(0);
});

it("shows only direct branches in a dense graph, with one arrow per destination and no lane collisions", async () => {
  const edges = Array.from({ length: 10 }, (_, i) => [
    { from: String(i + 1), to: "11" },
    { from: "11", to: String(i + 12) },
    { from: String(i + 1), to: "22" },
  ]).flat();
  const fetch = await open({ lang: "en", edges, count: 22 });
  expect(paths()).toHaveLength(2);
  await fire(button("Step 11"), "onClick", { detail: 0 });
  expect(doc.body.textContent).toContain("Showing direct links for step 11");
  expect(button("Step 11").textContent).toContain("From 1. Step 1, 2. Step 2");
  expect(button("Step 11").textContent).toContain("To 12. Step 12, 13. Step 13");
  expect(button("Step 11").textContent).not.toContain("Step 22");
  expect(visibleText(button("Step 11"))).toContain("From 1, 2, 3, 4, 5, 6, 7, 8, 9, 10");
  expect(visibleText(button("Step 11"))).toContain("To 12, 13, 14, 15, 16, 17, 18, 19, 20, 21");
  expect(active()).toHaveLength(20);
  expect(paths().filter((d) => d.includes(" V"))).toHaveLength(2);
  const arrows = paths().filter((d) => d.includes(" L"));
  expect(arrows).toHaveLength(11);
  expect(new Set(arrows.map((d) => d.split(" L").at(-1))).size).toBe(11);
  expect(paths().join(" ")).not.toMatch(/NaN|undefined|-/);
  await fire(button("Step 22"), "onClick", { detail: 0 });
  expect(paths()).toHaveLength(10);
  expect(paths().filter((d) => d.includes(" L"))).toHaveLength(1);
  expect(fetch).toHaveBeenCalledTimes(1);
});

it("ignores unresolved, self, backwards and duplicate links for both SVG and descriptions", async () => {
  const edges = [
    { from: "", to: "1" }, { from: "1", to: "gone" }, { from: "gone", to: "3" },
    { from: "2", to: "1" }, { from: "1", to: "1" }, parallel[0], parallel[0],
  ];
  await open({ lang: "en", edges });
  expect(paths()).toHaveLength(1);
  expect(button("Step 1").textContent).toMatch(/To 2\. Step 2$/);
  await fire(button("Step 3"), "onClick", { detail: 0 });
  expect(button("Step 3").textContent).toContain("No direct links");
  expect(active()).toHaveLength(0);
});

it("reserves no link gutter for dangling targets", async () => {
  await open({ edges: [{ from: "1", to: "missing" }] });
  expect(all("SVG")).toHaveLength(0);
  expect(all("DIV").some((d) => d.hasAttribute("data-linked"))).toBe(false);
  expect(button("Step 1").textContent).toContain("ไม่มีเส้นเชื่อมโดยตรง");
});

it("keeps an empty plan safe without a selected step", async () => {
  await open({ lang: "en", count: 0, edges: [] });
  expect(doc.body.textContent).toContain("No steps yet");
  expect(paths()).toHaveLength(0);
});

it("keeps eligible assignees available by native button and drop without persisting the draft", async () => {
  const fetch = await open({ lang: "en", edit: true });
  expect(all("SUMMARY")[0].textContent).toContain("Assign a step");
  const target = button("Assign to Bea · Operations");
  expect(target.hasAttribute("disabled")).toBe(false);
  expect(all("BUTTON", all("DETAILS")[0]).map((b) => b.textContent)).toEqual(["Alex · Operations", "Bea · Operations"]);
  await fire(target, "onClick", { detail: 0 });
  expect(button("Step 1").textContent).toContain("Bea");
  await fire(button("ย้อนการแก้ไข"), "onClick");
  expect(button("Step 1").textContent).toContain("Alex");
  Object.assign(target, { dataset: { planPerson: target.getAttribute("data-plan-person") } });
  Object.assign(doc, { elementFromPoint: () => ({ closest: () => target }) });
  const handle = button("Move Step 2");
  const key = Object.keys(handle).find((k) => k.startsWith("__reactProps$"))!;
  const handlers = (handle as unknown as Record<string, Record<string, (e: unknown) => void>>)[key];
  const pointer = { pointerId: 1, clientX: 0, clientY: 60 };
  await act(async () => handlers.onPointerDown({ ...pointer, button: 0, clientY: 0, currentTarget: { setPointerCapture() {} } }));
  await act(async () => handlers.onPointerMove(pointer));
  expect(target.hasAttribute("data-over")).toBe(true);
  await act(async () => handlers.onPointerUp(pointer));
  expect(button("Step 2").textContent).toContain("Bea");
  expect(fetch).toHaveBeenCalledTimes(1);
  expect(sessionStorage.setItem).not.toHaveBeenCalled();
});

it("does not wrap an eighth concurrent route over the first even with single neighbors", async () => {
  const edges = Array.from({ length: 8 }, (_, i) => ({ from: String(i + 1), to: String(i + 9) }));
  await open({ edges, count: 16 });
  expect(paths()).toHaveLength(1);
  expect(visibleText(button("Step 1"))).toContain("เชื่อมไป 9. Step 9");
  const first = paths()[0];
  await fire(button("Step 16"), "onClick", { detail: 0 });
  expect(paths()).toHaveLength(1);
  expect(paths()[0]).not.toBe(first);
  expect(visibleText(button("Step 16"))).toContain("เชื่อมจาก 8. Step 8");
  expect(doc.body.textContent).toContain("แสดงเฉพาะเส้นที่เชื่อมกับขั้นตอนที่ 16");
});

it("bounds the panel with space for focus and preserves a usable narrow gutter", () => {
  const diagramCSS = readFileSync(new URL("../routes/ops/plan-diagram.css", import.meta.url), "utf8");
  expect(diagramCSS).toMatch(/\.plan-people-options\s*\{[^}]*max-block-size:[^}]*overflow-y:\s*auto/);
  expect(diagramCSS).toMatch(/\.plan-people\s*\{[^}]*background:\s*var\(--card\)/);
  expect(diagramCSS).toContain(".plan-people summary:focus-visible");
  expect(diagramCSS).toMatch(/@media \(max-width: 840px\)[\s\S]*--plan-gutter: 48px/);
  expect(diagramCSS).toContain("touch-action: none");
});

it.each([
  ["en", "Team", "Saved plan editing", "Read only", "Edit", "Reports to Alex", "Manager not listed at this site"],
  ["th", "ทีม", "การแก้ไขแผนที่บันทึกแล้ว", "อ่านอย่างเดียว", "แก้ไข", "รายงานต่อ Alex", "ไม่พบผู้บังคับบัญชาในรายชื่อสาขานี้"],
])("shows the selected site's actual reporting lines and team edit scope in %s", async (lang, team, label, read, edit, parent, missing) => {
  const fetch = await open({ lang });
  expect(all("SUMMARY")).toHaveLength(0);
  await fire(button("ผังองค์กร"), "onClick", { detail: 0 });
  const org = all("SECTION").find((el) => el.getAttribute("class") === "pl-org")!;
  expect.soft(org.getAttribute("lang")).toBe(lang);
  expect(org.textContent).toContain("North");
  expect(org.textContent).not.toMatch(/Elsewhere|Remote team|remote|South/);
  const roots = all("UL", org)[0].childNodes;
  expect(roots).toHaveLength(2);
  expect.soft(all("LI", roots[0]).map((el) => el.textContent)).toEqual([expect.stringContaining(parent)]);
  expect.soft(roots[1].textContent).toContain(missing);
  expect(roots[1].textContent).not.toContain(parent);
  expect(all("TH", org).filter((el) => el.getAttribute("scope") === "col").map((el) => el.textContent)).toEqual([team, label]);
  expect(all("TR", org).slice(1).map((row) => row.childNodes.map((cell) => cell.textContent))).toEqual([
    ["Operations", read], ["Quality", edit],
  ]);
  expect(org.textContent).toContain(lang === "en" ? "owning team and every step" : "ทีมเจ้าของแผนและทีมของทุกขั้นตอน");
  expect(org.textContent).toContain(lang === "en" ? "Creating a plan is separate" : "การสร้างแผนใช้สิทธิ์แยกกัน");
  expect(fetch).toHaveBeenCalledTimes(1);
  expect(sessionStorage.setItem).not.toHaveBeenCalled();
});
