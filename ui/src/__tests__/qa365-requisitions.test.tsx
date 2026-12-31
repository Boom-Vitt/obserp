import { onlineManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { ProcurementApprovals } from "../components/BusinessActions";
import { I18nProvider } from "../lib/i18n";
import { FakeDocument, FakeElement, type FakeNode, fire, settle } from "./fakeDom";

const path = "/api/v2/erp/procurement/requisitions";
const creator = { permissions: ["requisitions:access", "requisitions:create"] };
const approver = { permissions: ["requisitions:access", "requisitions:approve"] };
const scoped = { ...creator, operating_site: "00002", allowed_sites: ["00002", "00003"], allowed_departments: ["004"] };
const row = { id: "PR-001", site_code: "00001", department_code: "004", sku: "00078", qty: 3,
  unit_price_satang: 125001, total_satang: 375003, fiscal_year: 2026, status: "PENDING", can_approve: true,
  requested_by: "private-maker", approved_by: "private-checker" };
const draft = { id: "PR-001", sku: "00078", qty: "3", unit_price_baht: "฿1,250.01" };
const payload = { id: draft.id, sku: draft.sku, qty: 3, unit_price_satang: 125001 };
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const elements = (n: FakeNode): FakeElement[] => n.childNodes.flatMap(c => c instanceof FakeElement ? [c, ...elements(c)] : []);
const tags = (n: FakeNode, tag: string) => elements(n).filter(e => e.tagName === tag);
const alerts = (n: FakeNode) => elements(n).filter(e => e.getAttribute("role") === "alert");
function checkDisclosure(summary: FakeElement) {
  const cues = tags(summary, "SPAN").filter(e => e.getAttribute("class")?.includes("group-open:"));
  expect(cues.map(e => e.getAttribute("class"))).toEqual(["group-open:hidden", "hidden group-open:inline"]);
}
type Props = { name: string; value: string; onChange?: () => void; onClick: () => void; onSubmit: (event: unknown) => void };
const props = (e: FakeElement) => (e as unknown as Record<string, Props>)[Object.keys(e).find(k => k.startsWith("__reactProps$"))!];
const nameOf = (e: FakeElement) => props(e).name;
let cleanup: () => void;
afterEach(async () => {
  await act(async () => cleanup());
  onlineManager.setOnline(true);
  vi.unstubAllGlobals();
});

async function mount(session: Partial<SessionInfo>, rows: unknown[] = [], locale = "en") {
  const doc = new FakeDocument();
  const win = Object.assign(new EventTarget(), { document: doc, HTMLIFrameElement: class {}, setTimeout, clearTimeout,
    localStorage: { getItem: (k: string) => k === "obserp:locale" ? locale : null } });
  doc.defaultView = win;
  const posts: unknown[] = [];
  const reads: string[] = [];
  const server = { read: async () => json({ requisitions: rows }), write: async () => json(row) };
  const fetch = async (url: string, init?: RequestInit) => {
    if (init?.method === "POST") {
      posts.push([url, JSON.parse(String(init.body))]);
      return server.write();
    }
    reads.push(url);
    return server.read();
  };
  for (const [key, value] of Object.entries({ window: win, document: doc, fetch, IS_REACT_ACT_ENVIRONMENT: true,
    HTMLElement: FakeElement, Element: FakeElement, ShadowRoot: class {} })) vi.stubGlobal(key, value);
  const { createRoot } = await import("react-dom/client");
  const node = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(node as unknown as Element);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  cleanup = () => { root.unmount(); client.clear(); };
  const render = async (session: Partial<SessionInfo>) => act(async () => root.render(<QueryClientProvider client={client}>
    <AuthContext.Provider value={{ ready: true, status: "authenticated", landing: false, clearLanding: vi.fn(), signOut: vi.fn(),
      session: { authenticated: true, role: "member", ...session } }}>
      <I18nProvider><ProcurementApprovals /></I18nProvider>
    </AuthContext.Provider>
  </QueryClientProvider>));
  await render(session);
  await settle();
  const form = tags(node, "FORM")[0];
  const field = (name: string) => tags(form, "INPUT").find(e => nameOf(e) === name)!;
  const event = { preventDefault() {}, currentTarget: form };
  const submit = () => fire(form, "onSubmit", event);
  const change = async (fields: Record<string, string>) => {
    for (const [name, value] of Object.entries(fields)) {
      const input = field(name);
      Object.assign(input, { value });
      if (props(input).onChange) await fire(input, "onChange", { target: { value } });
    }
  };
  // Node's FormData cannot read a fake form. Include only the currently rendered controls.
  vi.stubGlobal("FormData", class extends Map<string, string> {
    constructor() {
      super();
      for (const e of tags(form, "INPUT")) this.set(nameOf(e), (e as FakeElement & { value: string }).value);
    }
  });
  const described = (name: string) => (field(name).getAttribute("aria-describedby") ?? "").split(" ")
    .map(id => elements(form).find(e => e.getAttribute("id") === id)?.textContent).join(" ");
  const invalid = () => tags(form, "INPUT").filter(e => e.getAttribute("aria-invalid") === "true").map(nameOf);
  return { doc, node, form, server, reads, posts, client, field, submit, change, described, invalid, event, render };
}

for (const locale of ["en", "th"]) {
  const th = locale === "th";
  it(`138: labelled disclosure, permitted suggestions and linked, correctable errors (${locale})`, async () => {
    const { doc, node, form, reads, posts, field, change, submit, described, invalid } = await mount(scoped, [], locale);
    const details = tags(node, "DETAILS")[0];
    expect(details.firstChild?.nodeName).toBe("SUMMARY");
    expect(details.hasAttribute("open")).toBe(false);
    checkDisclosure(tags(details, "SUMMARY")[0]);
    expect(details.firstChild?.textContent).toMatch(th ? /เปิดแบบฟอร์ม.*ปิดแบบฟอร์ม/ : /Open form.*Close form/);
    expect(props(tags(details, "SUMMARY")[0]).onClick).toBeUndefined();
    const labels = tags(form, "LABEL");
    expect(labels).toHaveLength(6);
    expect(labels.every(e => e.getAttribute("class")?.includes("text-base"))).toBe(true);
    expect(labels.map(e => e.textContent).join(" ")).toMatch(th ? /เลขที่คำขอ.*รหัสสาขา.*รหัสแผนก.*SKU.*จำนวน.*ราคาต่อหน่วย.*บาท/ : /Request number.*Site code.*Department code.*SKU.*Quantity.*Unit price.*baht/);
    expect(described("site_code")).toMatch(th ? /สาขา/ : /site/);
    expect(described("department_code")).toMatch(th ? /แผนก/ : /department/);
    expect(described("sku")).toMatch(th ? /สินค้า/ : /catalog/);
    expect(tags(form, "OPTION").map(e => e.textContent)).toEqual(["00002", "00003", "004"]);
    expect(field("site_code").getAttribute("list")).toBe("pr-sites");
    expect(field("department_code").getAttribute("list")).toBe("pr-departments");
    expect(props(field("site_code")).value).toBe("00002");
    const names = ["id", "site_code", "department_code", "sku", "qty", "unit_price_baht"];
    expect(labels.map(e => e.getAttribute("for"))).toEqual(names.map(name => field(name).getAttribute("id")));
    await change(Object.fromEntries(names.map(name => [name, "  "])));
    await submit();
    expect(invalid()).toEqual(names);
    expect(doc.activeElement).toBe(field("id"));
    expect(alerts(form).length).toBe(1);
    const announcement = alerts(form)[0].textContent;
    expect(announcement).toMatch(th ? /ตรวจสอบ/ : /check/i);
    for (const name of names) {
      const id = field(name).getAttribute("id") + "-error";
      expect(field(name).getAttribute("aria-describedby")?.split(" ")).toContain(id);
      const error = elements(form).find(e => e.getAttribute("id") === id);
      expect(error?.textContent).toBeTruthy();
      expect(described(name)).toContain(error!.textContent);
    }
    await change({ id: "001" });
    expect(invalid()).toEqual(names.slice(1));
    expect(alerts(form).map(e => e.textContent)).toEqual([announcement]);
    await submit();
    expect(doc.activeElement).toBe(field("site_code"));
    await change({ ...draft, site_code: "00002", department_code: "004" });
    expect(invalid()).toEqual([]);
    expect(alerts(form).length).toBe(0);
    expect(reads).toEqual([path]);
    expect(posts).toEqual([]);
  });

  it(`links only a confirmed request-number conflict and preserves the draft (${locale})`, async () => {
    const { form, server, change, submit, doc, field, described, invalid, posts, reads } = await mount(creator, [], locale);
    await change(draft);
    server.write = async () => json({ error: "workflow_state", message: "private-message" }, 409);
    await submit();
    expect(invalid()).toEqual(["id"]);
    expect(doc.activeElement).toBe(field("id"));
    expect(field("id").getAttribute("aria-describedby")?.split(" ")).toContain("pr-id-error");
    expect(described("id")).toMatch(th ? /ใช้แล้ว.*ตรวจสอบ/ : /already in use.*check/i);
    expect(alerts(form).length).toBe(1);
    expect(form.textContent).not.toContain("private-");
    for (const [name, value] of Object.entries(draft)) expect(props(field(name)).value).toBe(value);
    await submit();
    expect(posts).toEqual([[path, payload]]);
    await change({ id: "PR-002" });
    expect(alerts(form).length).toBe(0);
    expect(invalid()).toEqual([]);
    expect(posts).toEqual([[path, payload]]);
    expect(reads).toEqual([path]);
  });

  it(`keeps budget, unknown conflict and unconfirmed submission guidance separate (${locale})`, async () => {
    const { form, server, change, submit, invalid, posts, reads } = await mount(creator, [], locale);
    await change(draft);
    for (const [error, status, guidance] of [
      ["budget_exceeded", 422, th ? /งบประมาณ.*ไม่เพียงพอ.*ตรวจสอบ/ : /insufficient.*budget.*check/i],
      ["other_conflict", 409, th ? /ขัดแย้ง.*ตรวจสอบ/ : /conflict.*check/i],
      ["internal_error", 500, th ? /ยืนยัน.*ไม่ได้.*ตรวจสอบ/ : /could not confirm.*check/i],
    ] as const) {
      server.write = async () => json({ error, message: "private-message" }, status);
      await submit();
      expect(invalid()).toEqual([]);
      expect(alerts(form).map(e => e.textContent)).toEqual([expect.stringMatching(guidance)]);
      expect(form.textContent).not.toMatch(/private-|already in use|ใช้แล้ว/);
      await change({ qty: String(posts.length + 3) });
      expect(alerts(form).length).toBe(0);
    }
    expect(posts).toEqual([3, 4, 5].map(qty => [path, { ...payload, qty }]));
    expect(reads).toEqual([path]);
  });

  it(`distinguishes masked numbers and marks SQL pending rows as review only (${locale})`, async () => {
    const ids = ["12345678-abcd-4000-8000-000000000001", "12345678-abcd-4000-8000-000000000002"];
    const sql = { ...row, source: "sql", title: "Pump", can_approve: false, id: "PR-SQL", total_satang: 0 };
    const { node, server, posts, reads } = await mount(approver, [...ids.map(id => ({ ...row, id })), sql,
      { ...sql, id: "PR-SQL2", can_approve: true }], locale);
    const items = tags(node, "LI");
    for (const item of items.slice(2)) {
      expect(item.textContent).toMatch(th ? /ดู.*เท่านั้น/ : /review only/i);
      expect(item.textContent).not.toMatch(/await|รอผู้มีสิทธิ์/i);
      expect(item.textContent).toContain("฿0.00");
      expect(item.textContent).toMatch(th ? /อาจ.*ต้นทุน/ : /may reflect missing costs/);
      expect(tags(item, "BUTTON").length).toBe(0);
    }
    const cues = [1, 2].map(n => (th ? "รายการที่ " : "Row ") + n);
    const buttons = tags(node, "BUTTON");
    expect(buttons.map(e => e.getAttribute("aria-label"))).toEqual(cues.map(cue => (th ? "อนุมัติ " : "Approve ") + cue));
    for (const [i, cue] of cues.entries()) expect(tags(items[i], "SUMMARY")[0].textContent).toContain(cue);
    expect(node.textContent + elements(node).flatMap(e => [...e.attrs.values()]).join(" ")).not.toMatch(/12345678-abcd|private-/);
    expect(reads).toEqual([path]);
    expect(posts).toEqual([]);
    server.write = async () => json({ ...row, id: ids[1], status: "APPROVED" });
    await fire(buttons[1], "onClick");
    expect(posts).toEqual([[path + "/approve", { id: ids[1] }]]);
    expect(node.textContent).not.toContain("12345678-abcd");
    // An identical queue response cannot make a just-approved row actionable again.
    expect(tags(tags(node, "LI")[1], "BUTTON").length).toBe(0);
    expect(tags(tags(node, "LI")[0], "BUTTON").length).toBe(1);
  });

  it(`distinguishes approval refusals and an uncertain result, with only explicit retry (${locale})`, async () => {
    const { node, server, posts, reads } = await mount(approver, [row], locale);
    for (const [error, status, guidance] of [
      ["forbidden", 403, th ? /อนุมัติ.*ไม่ได้.*สิทธิ์/ : /cannot approve.*permission/i],
      ["workflow_state", 409, th ? /สถานะ.*เปลี่ยน/ : /status.*changed/i],
      ["request_not_found", 404, th ? /ไม่พบคำขอ/ : /request.*not found/i],
      ["other_conflict", 409, th ? /ขัดแย้ง.*ตรวจสอบ/ : /conflict.*check/i],
      ["internal_error", 500, th ? /ยืนยัน.*อนุมัติ.*ไม่ได้.*ตรวจสอบ/ : /could not confirm approval.*check/i],
    ] as const) {
      server.write = async () => json({ error, message: "private-message" }, status);
      const before = posts.length;
      const stale = props(tags(node, "BUTTON")[0]).onClick;
      await act(async () => stale());
      await settle();
      expect(alerts(node).map(e => e.textContent)).toEqual([expect.stringMatching(guidance)]);
      expect(node.textContent).not.toMatch(/private-|already in use|ใช้แล้ว/);
      await act(async () => stale());
      await settle();
      expect(posts.length).toBe(before + 1);
      expect(reads.length).toBe(before + 2);
    }
    server.write = async () => json({ ...row, status: "APPROVED" });
    server.read = async () => json({ requisitions: [{ ...row, can_approve: false, status: "APPROVED" }] });
    await fire(tags(node, "BUTTON")[0], "onClick");
    expect(alerts(node).length).toBe(0);
    expect(tags(node, "BUTTON").length).toBe(0);
    expect(node.textContent).toContain(th ? "อนุมัติแล้ว" : "Approved");
    expect(posts).toEqual(Array(6).fill([path + "/approve", { id: row.id }]));
    expect(reads).toEqual(Array(7).fill(path));
  });

  it(`pauses offline without replaying a queued write on reconnect (${locale})`, async () => {
    const { node, server, client, posts, reads } = await mount(approver, [row], locale);
    const stale = props(tags(node, "BUTTON")[0]).onClick;
    await act(async () => { onlineManager.setOnline(false); void client.invalidateQueries({ queryKey: [path] }); });
    await settle();
    expect(client.getQueryState([path])?.fetchStatus).toBe("paused");
    expect(node.textContent).toMatch(th ? /ออฟไลน์/ : /offline/i);
    expect(node.textContent).not.toMatch(/PR-001|Loading|กำลังโหลด/);
    expect(tags(node, "BUTTON").length).toBe(0);
    await act(async () => stale());
    expect(client.isMutating()).toBe(0);
    let finish!: () => void;
    server.read = () => new Promise(resolve => { finish = () => resolve(json({ requisitions: [row] })); });
    await act(async () => onlineManager.setOnline(true));
    await settle();
    expect(node.textContent).toMatch(th ? /กำลังโหลด/ : /Loading/);
    expect(tags(node, "BUTTON").length).toBe(0);
    await act(async () => finish());
    await settle();
    expect(tags(node, "BUTTON").length).toBe(1);
    expect(reads).toEqual([path, path]);
    expect(posts).toEqual([]);
  });

  it(`reconciles a lost approval response without automatically sending another approval (${locale})`, async () => {
    const { node, server, reads, posts } = await mount(approver, [row], locale);
    server.write = async () => { throw new Error("private-network"); };
    server.read = async () => json({ requisitions: [{ ...row, status: "APPROVED", can_approve: false }] });
    await fire(tags(node, "BUTTON")[0], "onClick");
    expect(alerts(node)[0].textContent).toMatch(th ? /ยืนยัน.*อนุมัติ.*ไม่ได้.*ตรวจสอบ/ : /could not confirm approval.*check/i);
    expect(node.textContent).not.toMatch(/private-|try again|ลองอีกครั้ง/i);
    expect(tags(node, "BUTTON").length).toBe(0);
    expect(reads).toEqual([path, path]);
    expect(posts).toEqual([[path + "/approve", { id: row.id }]]);
  });

  it(`138: review ten separate rows without leaking identities or mislabelling SQL placeholders (${locale})`, async () => {
    const sql = { ...row, id: "00008", source: "sql", title: "Pump", department_code: "Pump", site_code: "00000",
      sku: "", qty: 0, unit_price_satang: 0, total_satang: 0, can_approve: false };
    const rows = [row, sql, { ...sql, id: "00009", site_code: "00047", total_satang: null },
      { id: "PR-004", status: "APPROVED", total_satang: Number.MAX_SAFE_INTEGER + 1 },
      ...Array.from({ length: 6 }, (_, i) => ({ ...row, id: "PO-" + i, status: "ORDERED", po_no: "00042" }))];
    const { node, posts, reads } = await mount({ permissions: ["requisitions:access"] }, rows, locale);
    expect(tags(node, "FORM")).toHaveLength(0);
    const list = tags(node, "UL")[0];
    expect(list?.getAttribute("aria-label")).toBeTruthy();
    const items = tags(list, "LI");
    expect(items).toHaveLength(10);
    for (const item of items) {
      const details = tags(item, "DETAILS")[0];
      expect(details.firstChild?.nodeName).toBe("SUMMARY");
      checkDisclosure(tags(item, "SUMMARY")[0]);
      expect(details.firstChild?.textContent).toMatch(th ? /ดูรายละเอียด.*ซ่อนรายละเอียด/ : /Review.*Hide details/);
      expect(props(tags(item, "SUMMARY")[0]).onClick).toBeUndefined();
      expect(props(item).onClick).toBeUndefined();
    }
    for (const value of ["PR-001", "00001", "004", "00078", "฿1,250.01", "฿3,750.03", "2026"]) expect(items[0].textContent).toContain(value);
    expect(items[0].textContent).toMatch(th ? /จำนวน.*3/ : /Quantity.*3/);
    expect(items[0].textContent).toContain(th ? "รออนุมัติ" : "Pending approval");
    expect(items[0].textContent).toMatch(th ? /ยังอนุมัติ.*ไม่ได้/ : /Approval is unavailable/);
    expect(items[1].textContent).toMatch(/00008.*Pump.*฿0\.00/);
    expect(items[1].textContent.match(/Pump/g)).toHaveLength(1);
    expect(items[1].textContent).not.toMatch(/00000|SKU|Site|Department|Quantity|Unit price|สาขา|แผนก|จำนวน|ราคาต่อหน่วย/);
    expect(items[2].textContent).toMatch(th ? /งบประมาณ.*00047/ : /Budget line.*00047/);
    for (const i of [2, 3]) {
      expect(items[i].textContent).not.toContain("฿");
      expect(items[i].textContent).toContain("—");
    }
    expect(items[4].textContent).toContain("00042");
    expect(items[4].textContent).toContain(th ? "สั่งซื้อแล้ว" : "Ordered");
    expect(node.textContent).not.toContain("private-");
    expect(tags(node, "BUTTON")).toHaveLength(0);
    expect(reads).toEqual([path]);
    expect(posts).toEqual([]);
  });
}

it("links a catalog refusal to the SKU and keeps placement failures separate without exposing response text", async () => {
  const { form, field, doc, change, submit, server, described, invalid, posts } = await mount(creator, [], "th");
  await change(draft);
  server.write = async () => json({ error: "unknown_item", detail: "private-ref" }, 404);
  await submit();
  expect(doc.activeElement).toBe(field("sku"));
  expect(invalid()).toEqual(["sku"]);
  expect(described("sku")).toContain("ไม่พบรหัสสินค้า");
  await change({ sku: "00079" });
  expect(invalid()).toEqual([]);
  server.write = async () => json({ error: "missing_placement", message: "private-message" }, 422);
  await submit();
  expect(form.textContent).toContain("ตรวจสอบสาขาและแผนกที่กำหนด");
  expect(form.textContent).not.toMatch(/private-|ไม่พบรหัสสินค้า/);
  expect(posts).toEqual([[path, payload], [path, { ...payload, sku: "00079" }]]);
});

it("rejects bad references, quantities, grouping, precision and unsafe products before POST", async () => {
  const { node, change, submit, invalid, posts, reads, described } = await mount(scoped);
  const valid = { ...draft, site_code: "00002", department_code: "004" };
  await change(valid);
  const cases = {
    id: [" ", "a".repeat(38), "-bad", " bad", "bad "], site_code: ["a b", "X".repeat(41)], department_code: ["?dept", ""],
    sku: ["", "x@z", "ก", "X".repeat(41)], qty: ["0", "-1", "2.5", "1e2", "9007199254740992"],
    unit_price_baht: ["0", "-1", "1,00", "1 2", "1.123", "1e4", "90071992547409.92", "90071992547409.91"],
  };
  for (const [name, values] of Object.entries(cases)) {
    for (const value of values) {
      await change({ [name]: value });
      await submit();
      expect(posts, name + " " + value).toEqual([]);
      expect(invalid()).toEqual([name]);
    }
    if (name === "unit_price_baht") expect(described(name)).toMatch(/total/i);
    await change({ [name]: valid[name as keyof typeof valid] });
    expect(invalid()).toEqual([]);
  }
  expect(reads).toEqual([path]);
  await submit();
  expect(posts).toEqual([[path, { ...payload, site_code: "00002", department_code: "004" }]]);
  expect(node.textContent).toContain("PR-001");
});

for (const price of ["12,34.50", "90071992547409.91"]) it(`does not send malformed or unsafe totals for ${price}`, async () => {
  const { change, submit, posts, invalid } = await mount(creator);
  await change({ ...draft, unit_price_baht: price });
  await submit();
  expect(posts).toEqual([]);
  expect(invalid()).toEqual(["unit_price_baht"]);
});

it("omits implicit scope, guards same-turn and pending repeats, retains a failed draft for retry", async () => {
  const { form, node, change, submit, field, server, posts, event, reads } = await mount({ ...creator, operating_site: "00002" });
  expect(tags(form, "INPUT").map(nameOf)).toEqual(["id", "sku", "qty", "unit_price_baht"]);
  expect(form.textContent).not.toContain("00002");
  await change(draft);
  let finish!: () => void;
  server.write = () => new Promise(resolve => { finish = () => resolve(json({ message: "private-message" }, 403)); });
  await act(async () => { props(form).onSubmit(event); props(form).onSubmit(event); });
  await settle();
  expect(tags(form, "BUTTON")[0].hasAttribute("disabled")).toBe(true);
  expect(tags(form, "INPUT").every(e => e.hasAttribute("readOnly") || e.hasAttribute("readonly"))).toBe(true);
  await submit();
  expect(posts).toEqual([[path, payload]]);
  expect(form.textContent).toMatch(/site and department/i);
  await act(async () => finish());
  await settle();
  expect(form.textContent).not.toContain("private-message");
  expect(elements(form).some(e => e.getAttribute("role") === "alert")).toBe(true);
  for (const [name, value] of Object.entries(draft)) expect(props(field(name)).value).toBe(value);
  await change({ qty: "1", unit_price_baht: "0.01" });
  expect(elements(form).some(e => e.getAttribute("role") === "alert")).toBe(false);
  server.write = async () => json(row);
  await submit();
  expect(posts).toEqual([[path, payload], [path, { ...payload, qty: 1, unit_price_satang: 1 }]]);
  expect(reads).toEqual([path, path]);
  expect(node.textContent).toContain("PR-001");
});

it("treats a malformed result as a read error and never exposes a partial approval queue", async () => {
  const { node, posts } = await mount({ permissions: ["finance:access", "finance:approve"] }, [row, null]);
  expect(elements(node).some(e => e.getAttribute("role") === "alert")).toBe(true);
  expect(tags(node, "BUTTON").map(e => e.textContent)).toEqual(["Retry"]);
  expect(node.textContent).not.toContain(row.id);
  expect(posts).toEqual([]);
});

it("keeps manual scope for full access without suggestions and accepts the exact safe boundary", async () => {
  const { change, submit, posts, node } = await mount({ role: "owner" });
  expect(tags(node, "OPTION")).toHaveLength(0);
  const refs = { id: "1".repeat(37), site_code: "00000", department_code: "D_A.B/C-1", sku: "S".repeat(40) };
  await change({ ...refs, qty: "1", unit_price_baht: "90,071,992,547,409.91" });
  await submit();
  expect(posts).toEqual([[path, { ...refs, qty: 1, unit_price_satang: Number.MAX_SAFE_INTEGER }]]);
});

for (const area of ["finance", "purchases", "requisitions"]) it(`keeps ${area} approval conditional on both row gates`, async () => {
  const { node, posts } = await mount({ permissions: [area + ":access", area + ":approve"] }, [row,
    { ...row, id: "002", status: "APPROVED" }, { ...row, id: "003", can_approve: false },
    { ...row, id: "004", can_approve: undefined }, { ...row, id: "005", can_approve: "false" }]);
  expect(tags(node, "FORM")).toHaveLength(0);
  expect(tags(node, "BUTTON").length).toBe(1);
  expect(tags(node, "LI")[0].textContent).toContain("Approval available");
  expect(tags(node, "BUTTON")[0].getAttribute("aria-label")).toContain(row.id);
  expect(tags(tags(node, "SUMMARY")[0], "BUTTON")).toHaveLength(0);
  expect(posts).toEqual([]);
});

it("retains only an unchanged open review through refresh and rejects stale approval handlers", async () => {
  const { node, server, reads, posts, client, render } = await mount(approver, [row]);
  const details = () => tags(node, "DETAILS")[0];
  const button = () => props(tags(node, "BUTTON")[0]).onClick;
  const before = button();
  // FakeDocument does not implement the native summary default action.
  details().setAttribute("open", "");
  expect(posts).toEqual([]);
  expect(reads).toEqual([path]);
  let finish!: () => void;
  server.read = () => new Promise(resolve => { finish = () => resolve(json({ requisitions: [row] })); });
  await act(async () => { void client.invalidateQueries({ queryKey: [path] }); before(); });
  await settle();
  expect(node.textContent).not.toMatch(/PR-001|00078|3,750/);
  expect(tags(node, "UL")[0].hasAttribute("hidden")).toBe(true);
  expect(tags(node, "SUMMARY").length).toBe(0);
  expect(tags(node, "BUTTON").length).toBe(0);
  await act(async () => finish());
  await settle();
  expect(details().hasAttribute("open")).toBe(true);
  expect(tags(node, "UL")[0].hasAttribute("hidden")).toBe(false);
  expect(reads).toEqual([path, path]);
  const oldAmount = button();
  await act(async () => { client.setQueryData([path], { requisitions: [{ ...row, total_satang: 375004 }] }); });
  await settle();
  expect(details().hasAttribute("open")).toBe(false);
  expect(details().textContent).toContain("฿3,750.04");
  details().setAttribute("open", "");
  const lost = button();
  await render({ permissions: ["requisitions:access"] });
  expect(details().hasAttribute("open")).toBe(false);
  expect(tags(node, "BUTTON").length).toBe(0);
  await act(async () => { oldAmount(); lost(); });
  await settle();
  expect(posts).toEqual([]);
  await render({ permissions: [] });
  expect(node.textContent).not.toContain(row.id);
  expect(reads).toEqual([path, path]);
});

it("does not expose cached controls when authentication lapses", async () => {
  const { node, render, posts, reads } = await mount(approver, [row]);
  const stale = props(tags(node, "BUTTON")[0]).onClick;
  await render({ authenticated: false });
  expect(node.textContent).not.toContain(row.id);
  expect(tags(node, "BUTTON").length).toBe(0);
  await act(async () => stale());
  await settle();
  expect(reads).toEqual([path]);
  expect(posts).toEqual([]);
});

it("does not submit from a removed form or replay an offline draft", async () => {
  const { node, form, change, event, posts, render, client } = await mount(creator);
  await change(draft);
  const submit = props(form).onSubmit;
  await act(async () => { onlineManager.setOnline(false); submit(event); });
  expect(client.isMutating()).toBe(0);
  expect(tags(form, "BUTTON")[0].hasAttribute("disabled")).toBe(true);
  await act(async () => onlineManager.setOnline(true));
  await settle();
  await render({ permissions: ["requisitions:access"] });
  expect(tags(node, "FORM").length).toBe(0);
  await act(async () => submit(event));
  await settle();
  expect(posts).toEqual([]);
});

it("rejects an old draft handler and a repeated successful submission", async () => {
  const { form, event, change, posts, submit, server } = await mount(creator);
  server.write = async () => json({ ...row, id: "PR-002" });
  await change(draft);
  const stale = props(form).onSubmit;
  await change({ id: "PR-002" });
  await act(async () => stale(event));
  await settle();
  expect(posts).toEqual([]);
  await submit();
  await submit();
  expect(posts).toEqual([[path, { ...payload, id: "PR-002" }]]);
});

it("hides stale actions through refresh, failure and retry, then explicitly approves exactly once", async () => {
  const { node, posts, reads, client, server } = await mount({ permissions: ["finance:access", "finance:approve"] }, [row]);
  let fail!: () => void;
  tags(node, "DETAILS")[0].setAttribute("open", "");
  const stale = props(tags(node, "BUTTON")[0]).onClick;
  server.read = () => new Promise(resolve => { fail = () => resolve(json({ message: "private-error" }, 403)); });
  await act(async () => { void client.invalidateQueries({ queryKey: [path] }); });
  await settle();
  expect(tags(node, "BUTTON").length).toBe(0);
  expect(elements(node).some(e => e.getAttribute("role") === "status")).toBe(true);
  await act(async () => fail());
  await settle();
  expect(elements(node).some(e => e.getAttribute("role") === "alert")).toBe(true);
  expect(node.textContent).not.toMatch(/PR-001|private-error/);
  await act(async () => stale());
  await settle();
  expect(posts).toEqual([]);
  server.read = async () => json({ requisitions: [row] });
  await fire(tags(node, "BUTTON")[0], "onClick");
  expect(tags(node, "DETAILS")[0].hasAttribute("open")).toBe(false);
  expect(posts).toEqual([]);
  const button = tags(node, "BUTTON")[0];
  expect(button.textContent).toBe("Approve");
  let done!: () => void;
  server.write = () => new Promise(resolve => { done = () => resolve(json({ ...row, status: "APPROVED" })); });
  await act(async () => { props(button).onClick(); props(button).onClick(); });
  await settle();
  expect(button.hasAttribute("disabled")).toBe(true);
  server.read = async () => json({ requisitions: [] });
  await act(async () => done());
  await settle();
  expect(posts).toEqual([[path + "/approve", { id: row.id }]]);
  expect(reads).toEqual([path, path, path, path]);
  expect(node.textContent).toMatch(/PR-001.*Approved/);
  expect(node.textContent).toMatch(/No records yet/i);
  expect(tags(node, "BUTTON")).toHaveLength(0);
});
