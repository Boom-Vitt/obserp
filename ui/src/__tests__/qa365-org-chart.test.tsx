import { readFileSync } from "node:fs";
import { act } from "react";
import { describe, expect, it } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { OrgChartPage } from "../routes/ops/OrgChart";
import { fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const endpoint = "/api/v2/ops/org-chart";
const rows = [
  { id: "one", name: "Main", name_th: "ส่วนกลาง", manager_name: "Alex", headcount: 2 },
  { id: "two", name: "Lab A", name_th: "แล็บ ก", parent_id: "one", manager_name: " ", headcount: 0 },
  { id: "three", name: "Lab B", name_th: "แล็บ ข", parent_id: "one", headcount: null },
  { id: "four", name: "Annex", parent_id: "outside" },
  { id: "five", name: "Cycle", parent_id: "six" },
  { id: "six", name: "Loop", parent_id: "five" },
];
const change = (input: FakeElement, value: string) => fire(input, "onChange", { target: { value } });
const handlers = (el: FakeElement) => (el as unknown as Record<string, Record<string, (e?: unknown) => void>>)
  [Object.keys(el).find((key) => key.startsWith("__reactProps$"))!];

async function openChart(locale: "th" | "en", post?: () => Promise<Response>) {
  const session = { authenticated: true, role: "member", permissions: ["organization:access", "organization:create"] };
  const ui = await mountAiPage(
    <AuthContext.Provider value={{ status: "authenticated", ready: true, session, signOut: async () => {}, landing: false, clearLanding() {} }}>
      <OrgChartPage />
    </AuthContext.Provider>,
    (url, init) => {
      if (url !== endpoint) throw new Error("Unexpected request");
      if (!init?.method || init.method === "GET") return json({ items: rows, total: rows.length, has_more: false });
      if (init.method === "POST" && post) return post();
      throw new Error("Unexpected write");
    },
    () => window.localStorage.setItem("obserp:locale", locale),
  );
  const tags = (name: string) => elements(ui.container).filter((el) => el.tagName === name);
  const button = (name: string) => tags("BUTTON").find((el) => (el.getAttribute("aria-label") ?? el.textContent) === name)!;
  const linkedLabel = (input: FakeElement) => tags("LABEL").find((el) => el.getAttribute("for") === input.getAttribute("id"));
  const description = (input: FakeElement) => elements(ui.container).find((el) => el.getAttribute("id") === input.getAttribute("aria-describedby"));
  const name = tags("INPUT").find((el) => (el as FakeElement & { name: string }).name === "name")!;
  const submit = () => fire(tags("FORM")[0], "onSubmit", { preventDefault() {} });
  const cards = () => tags("LI").filter((el) => el.hasAttribute("data-org-unit"));
  const writes = () => ui.fetcher.mock.calls.filter(([, init]) => (init?.method ?? "GET") !== "GET");
  return { ...ui, tags, button, linkedLabel, description, name, submit, cards, writes };
}

describe("QA365 organization chart", () => {
  for (const locale of ["th", "en"] as const) {
    const th = locale === "th";
    it(`explains an empty or whitespace-only name before confirmation (${locale})`, async () => {
      const { name, linkedLabel, description, button, submit, writes } = await openChart(locale);
      const add = button(th ? "เพิ่มหน่วยงาน" : "Add Department");
      expect(name.getAttribute("id")).toBeTruthy();
      expect(linkedLabel(name)?.textContent).toBe(th ? "ชื่อหน่วยงาน" : "Unit name");
      for (const value of ["", " \t  "]) {
        await change(name, value);
        expect(add.hasAttribute("disabled")).toBe(true);
        expect(description(name)?.textContent).toContain(th ? "กรอกชื่อหน่วยงาน" : "Enter a unit name");
        await submit();
        expect(button(th ? "ยืนยันสร้าง" : "Create")).toBeUndefined();
      }
      await change(name, " Lab ");
      expect(add.hasAttribute("disabled")).toBe(false);
      await submit();
      await change(name, "Revised");
      expect(button(th ? "ยืนยันสร้าง" : "Create")).toBeUndefined();
      await submit();
      await fire(button(th ? "ยกเลิก" : "Cancel"), "onClick");
      expect(handlers(name).value).toBe("Revised");
      expect(writes()).toEqual([]);
    });

    it(`labels staffing and only names a valid returned parent (${locale})`, async () => {
      const { cards, container, tags, writes } = await openChart(locale);
      const [root, zero, missing, orphan, loop] = cards();
      expect(root.textContent).toContain(th ? "หัวหน้า Alex" : "Manager Alex");
      expect(zero.textContent).toContain(th ? "หัวหน้า ไม่ระบุ" : "Manager not listed");
      expect(zero.textContent).toContain(th ? "จำนวนคน 0 คน" : "Headcount 0");
      expect(missing.textContent).toContain(th ? "จำนวนคน ไม่ระบุ" : "Headcount not listed");
      const counts = tags("TD").filter((cell) => cell.getAttribute("data-label") === (th ? "จำนวนคน" : "Headcount"));
      expect(counts.slice(0, 3).map((cell) => cell.textContent)).toEqual(["2", "0", th ? "ไม่ระบุ" : "Not listed"]);
      expect(missing.textContent).toContain(th ? "ขึ้นกับ ส่วนกลาง" : "Under Main");
      expect(orphan.textContent).not.toContain("outside");
      expect(loop.textContent).toContain(th ? "ข้อมูลสายงานวนซ้ำ" : "Circular reporting data");
      expect(loop.textContent).not.toContain(th ? "ขึ้นกับ Loop" : "Under Loop");
      expect(container.textContent).toContain(th ? "ไม่เปลี่ยนสายบังคับบัญชา" : "Reporting lines stay unchanged");
      expect(writes()).toEqual([]);
    });

    it(`jumps between matches in local order without hiding context or sending requests (${locale})`, async () => {
      const { tags, linkedLabel, description, button, cards, click, container, fetcher } = await openChart(locale);
      const search = tags("INPUT").find((el) => (el as FakeElement & { type: string }).type === "search")!;
      expect(search).toBeDefined();
      expect(linkedLabel(search)?.textContent).toBe(th ? "ค้นหาชื่อหน่วยงานในผัง" : "Find a unit in this diagram");
      const order = () => cards().map((el) => el.getAttribute("data-org-unit"));
      const first = th ? "แล็บ ก" : "Lab A";
      const second = th ? "แล็บ ข" : "Lab B";
      const next = () => button(th ? "ไปยังผลถัดไป" : "Next match");
      const original = rows.map((row) => row.id);
      await change(search, "Alex");
      expect(description(search)?.textContent).toContain(th ? "ไม่พบ" : "No matches");
      expect(next().hasAttribute("disabled")).toBe(true);
      await change(search, th ? " แล็บ " : " lAB ");
      expect(description(search)?.textContent).toContain("2");
      await act(async () => handlers(search).onKeyDown({ key: "Enter", nativeEvent: { isComposing: false }, preventDefault() {} }));
      expect(container.ownerDocument!.activeElement).toBe(button(first));
      await click(next());
      expect(container.ownerDocument!.activeElement).toBe(button(second));
      expect(order()).toEqual(original);
      await click(button(th ? "เลื่อนขึ้น" : "Move up"));
      await click(button(th ? "ย้าย ส่วนกลาง" : "Move Main"));
      await click(next());
      expect(container.ownerDocument!.activeElement).toBe(button(second));
      expect(button(th ? "ยกเลิกการย้าย" : "Cancel move")).toBeUndefined();
      await change(search, "");
      expect(order()).toEqual(["one", "three", "two", "four", "five", "six"]);
      expect(cards()[1].textContent).toContain(th ? "ขึ้นกับ ส่วนกลาง" : "Under Main");
      await click(button(th ? "ย้อนการจัดวาง" : "Undo layout"));
      expect(order()).toEqual(original);
      expect(fetcher).toHaveBeenCalledTimes(1);
      expect(fetcher.mock.calls[0][1]?.method ?? "GET").toBe("GET");
    });
  }

  it.each([409, 200])("sends once despite rapid confirm and resubmit, keeping newer edits after %i", async (status) => {
    let finish!: (response: Response) => void;
    const { name, submit, button, writes, tags } = await openChart("en", () => new Promise((resolve) => { finish = resolve; }));
    await change(name, "  Lab C  ");
    await submit();
    expect(writes()).toEqual([]);
    const confirm = handlers(button("Create")).onClick;
    const resubmit = handlers(tags("FORM")[0]).onSubmit;
    await act(async () => { confirm(); confirm(); resubmit({ preventDefault() {} }); });
    await settle();
    expect(writes().map(([url, init]) => [url, init?.method, init?.body])).toEqual([[endpoint, "POST", '{"name":"Lab C"}']]);
    expect(Boolean(button("Create")), "resubmit must not reopen the confirmation").toBe(false);
    await change(name, "New draft");
    expect(button("Add Department").hasAttribute("disabled")).toBe(true);
    await submit();
    expect(button("Create")).toBeUndefined();
    await act(async () => finish(json(status === 200 ? { item: { id: "new" } } : { error: "fixture" }, status)));
    await settle();
    expect(tags("SPAN").some((el) => el.getAttribute("role") === "alert")).toBe(status === 409);
    expect(handlers(name).value).toBe("New draft");
    expect(writes()).toHaveLength(1);
  });

  it("keeps readable details and a wrapping search row scoped to the diagram", () => {
    const css = readFileSync(new URL("../routes/ops/org-diagram.css", import.meta.url), "utf8");
    expect(css).toMatch(/\.org-node small\s*\{[^}]*display:\s*grid;[^}]*font-size:\s*1rem;/);
    expect(css).toMatch(/\.org-diagram-search[^{]*\{[^}]*flex-wrap:\s*wrap;/);
    expect(css).toMatch(/\.org-diagram-search \.cl-input\s*\{[^}]*min-inline-size:\s*0;/);
  });
});
