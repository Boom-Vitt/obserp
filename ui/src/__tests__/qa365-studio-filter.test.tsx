import { act } from "react";
import { expect, it } from "vitest";
import { useI18n } from "../lib/i18n";
import type { ORMPredicate } from "../lib/ormApi";
import StudioPage from "../routes/studio";
import { fire, settle, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const fields = [
  ["confidence", "bps", "Confidence (bps)"], ["reference_no", "text", "Reference"],
  ["qty", "integer", "Quantity"], ["cost", "satang", "Cost (satang)"],
  ["units", "computed", "Units"], ["total_satang", "computed", "Total (satang)"],
  ["document_date", "date", "Document date"],
].map(([field_key, field_type, label_en]) => ({ field_key, field_type, label_en, label_th: label_en }));
const model = {
  model_key: "x_docs", label_en: "Docs", label_th: "Docs", transitions: {}, fields,
  states: ["draft", "approved", "qa_hold", "review", "in_review", "pending_approval"],
};
const other = { ...model, model_key: "x_other", states: ["draft"], fields: [{ ...fields[0], field_type: "text" }] };
const rows = [
  { id: "A", data: { document_date: "2000-02-29", confidence: 0, reference_no: "0001", qty: -1, cost: 0 }, computed: { units: -1, total_satang: 0 } },
  { id: "B", data: { document_date: "2026-01-02", confidence: 5000, reference_no: "0002", qty: 0, cost: -5 }, computed: { units: 0, total_satang: -5 } },
  { id: "C", data: { document_date: "2026-12-16", confidence: 5333, reference_no: "0003", qty: 1, cost: 125050 }, computed: { units: 1, total_satang: 125050 } },
  { id: "D", data: { document_date: "2026-12-17", confidence: 10000, reference_no: "0004", qty: 2, cost: 1000 }, computed: { units: 2, total_satang: 1000 } },
  { id: "E", data: { reference_no: "5333" } },
].map((r, i) => ({ ...r, state: model.states[i], revision: 1 }));

// Match the decoded wire types strictly, as in dynorm.compareScalars.
function matches(row: Record<string, unknown>, { field, op, value }: ORMPredicate) {
  const stored = row[field];
  if (op === "=") return stored === value;
  if (op === "ilike") return typeof stored === "string" && stored.toLowerCase().includes(String(value).toLowerCase());
  if (!(typeof stored === "number" && typeof value === "number") &&
      !(typeof stored === "string" && typeof value === "string")) return false;
  return op === ">" ? stored > value : op === ">=" ? stored >= value : op === "<" && stored < value;
}

function LanguageSwitch() {
  const { toggleLocale } = useI18n();
  return <button onClick={toggleLocale}>Toggle language</button>;
}

async function mountFilter(locale = "en", pendingSearch?: Promise<Response>) {
  let models = [model, other];
  const requests: { model_key: string; domain: ORMPredicate[] }[] = [];
  const groups: unknown[] = [];
  const ui = await mountAiPage(<><LanguageSwitch /><StudioPage /></>, (url, init) => {
    if (url.endsWith("/models")) return json({ models });
    if (url.includes("/orm/audit?")) return json({ items: [] });
    if (url.endsWith("/records/group") && init?.method === "POST") {
      const group = JSON.parse(String(init.body));
      groups.push(group);
      const records = group.model_key === model.model_key ? rows : rows.slice(0, 1);
      return json({ result: { groups: records.map((r) => ({ key: r.state, count: 1, sums: r.computed })) } });
    }
    if (url === "/api/v2/orm/records" && init?.method === "POST") return json({ ok: true });
    if (url !== "/api/v2/orm/records/search" || init?.method !== "POST") throw new Error("Unexpected request " + url);
    const request: (typeof requests)[number] = JSON.parse(String(init.body));
    requests.push(request);
    if (pendingSearch && request.model_key === model.model_key && request.domain.length) return pendingSearch;
    const records = request.model_key === model.model_key ? rows : [{ id: "F", state: "draft", data: { confidence: "05333" }, computed: {} }];
    const items = records.filter((r) => !request.domain.length || matches({ state: r.state, ...r.data, ...r.computed }, request.domain[0]));
    return json({ items, total: items.length });
  }, () => localStorage.setItem("obserp:locale", locale));
  const label = (th: string, en: string) => ui.memory.get("obserp:locale") === "th" ? th : en;
  const nodes = () => elements(ui.container);
  const select = (label: string) => nodes().find((n) => n.getAttribute("aria-label") === label)!;
  const button = (text: string) => nodes().find((n) => n.tagName === "BUTTON" && n.textContent === text)!;
  const change = (el: FakeElement, value: string) => fire(el, "onChange", { target: { value } });
  const input = () => nodes().find((n) => n.getAttribute("placeholder") === label("ค่าที่ค้นหา", "Filter value"))!;
  const condition = () => select(label("เงื่อนไข", "Condition"));
  const apply = () => ui.click(button(label("กรอง", "Filter")));
  const cells = (name: string) => nodes().filter((n) => n.getAttribute("data-label") === name).map((n) => n.textContent);
  const choices = () => {
    const list = nodes().find((n) => n.tagName === "DATALIST" && n.getAttribute("id") === input().getAttribute("list"))!;
    return elements(list).map((n) => [n.getAttribute("value"), n.getAttribute("label")]);
  };
  return {
    ...ui, requests, groups, input, condition, apply, nodes, cells, choices,
    type: (text: string) => change(input(), text),
    toggleLanguage: () => ui.click(button("Toggle language")),
    summary: () => ui.click(button(label("สรุปและประวัติแก้ไข", "Summary and change log"))),
    records: () => ui.click(button(label("รายการข้อมูล", "Records"))),
    value: () => (input() as unknown as HTMLInputElement).value,
    field: (key: string) => change(select(label("กรองตาม", "Filter by")), key),
    op: (op: string) => change(condition(), op),
    switchModel: (key = other.model_key) => change(ui.get("orm-model-select"), key),
    async refresh(next: typeof models) {
      models = next;
      await ui.click(button(label("รีเฟรช", "Refresh")));
    },
    async submit(value: string) {
      await change(input(), value);
      await apply();
    },
    clear: () => ui.click(button(label("ล้าง", "Clear"))),
    ids: () => cells(label("รหัส", "ID")),
  };
}

it.each([
  ["th", "ร่าง", " ร่าง ", "draft", "A"], ["th", "ร่าง", "draft", "draft", "A"],
  ["en", "Draft", "Draft", "draft", "A"], ["en", "Approved", "aPpROVed", "approved", "B"],
  ["en", "Qa hold", "QA HOLD", "qa_hold", "C"], ["th", "qa_hold", "QA_HOLD", "qa_hold", "C"],
])("matches the displayed %s state %s using %s", async (locale, shown, text, value, id) => {
  const ui = await mountFilter(locale);
  const state = locale === "th" ? "สถานะ" : "State";
  expect(ui.cells(state)).toContain(shown);
  await ui.submit(text);
  expect(ui.requests.at(-1)?.domain).toEqual([{ field: "state", op: "=", value }]);
  expect(ui.ids()).toEqual([id]);
  expect(ui.cells(state)).toEqual([shown]);
});

it("offers model keys even outside the results and retains a Thai draft through a language switch", async () => {
  const ui = await mountFilter("th");
  await ui.submit("approved");
  expect(ui.ids()).toEqual(["B"]);
  expect(ui.input().getAttribute("aria-label")).toBe("ค่าที่ค้นหา");
  expect(ui.choices()).toContainEqual(["pending_approval", "รออนุมัติ"]);
  await ui.type("ร่าง");
  await ui.toggleLanguage();
  expect(ui.choices()).toContainEqual(["draft", "Draft"]);
  await ui.apply();
  expect(ui.requests.at(-1)?.domain).toEqual([{ field: "state", op: "=", value: "draft" }]);
  expect(ui.ids()).toEqual(["A"]);
  await ui.submit("Pending approval");
  expect(ui.requests.at(-1)?.domain).toEqual([{ field: "state", op: "=", value: "pending_approval" }]);
  expect(ui.ids()).toEqual([]);
  await ui.clear();
  expect(ui.value()).toBe("");
  expect(ui.ids()).toEqual(["A", "B", "C", "D", "E"]);
  await ui.switchModel();
  expect(ui.choices()).toEqual([["draft", "Draft"]]);
  await ui.submit("Approved");
  expect(ui.requests.at(-1)).toMatchObject({ model_key: "x_other", domain: [{ field: "state", op: "=", value: "Approved" }] });
});

it("requires an explicit key for duplicate Thai labels and keeps prior results until resolved", async () => {
  const ui = await mountFilter("th");
  await ui.submit("draft");
  const before = ui.requests.length;
  await ui.submit("รอตรวจ");
  expect(ui.requests).toHaveLength(before);
  expect(ui.ids()).toEqual(["A"]);
  const error = ui.nodes().find((n) => n.getAttribute("role") === "alert");
  expect(error?.textContent).toContain("review, in_review");
  expect(ui.input().getAttribute("aria-invalid")).toBe("true");
  expect(ui.input().getAttribute("aria-describedby")).toBe(error?.getAttribute("id"));
  for (const [value, id] of [["review", "D"], ["in_review", "E"]]) {
    expect(ui.choices()).toContainEqual([value, `รอตรวจ (${value})`]);
    await ui.submit(value);
    expect(ui.requests.at(-1)?.domain).toEqual([{ field: "state", op: "=", value }]);
    expect(ui.ids()).toEqual([id]);
    expect(ui.cells("สถานะ")[0]).toContain("รอตรวจ");
    expect(ui.nodes().some((n) => n.getAttribute("role") === "alert")).toBe(false);
  }
});

it("respects exact key case, resolves only unique aliases and uses refreshed state metadata", async () => {
  const ui = await mountFilter();
  await ui.refresh([{ ...model, states: ["draft", "DRAFT", "My_Hold"] }]);
  await ui.submit("Draft");
  expect(ui.requests.at(-1)?.domain).toEqual([]);
  expect(ui.container.textContent).toContain("draft, DRAFT");
  for (const [text, value] of [["DRAFT", "DRAFT"], ["draft", "draft"], ["My hold", "My_Hold"], ["Unknown_X", "Unknown_X"]]) {
    await ui.submit(text);
    expect(ui.requests.at(-1)?.domain).toEqual([{ field: "state", op: "=", value }]);
  }
  await ui.refresh([{ ...model, states: [] }]);
  await ui.submit("Draft");
  expect(ui.requests.at(-1)?.domain).toEqual([{ field: "state", op: "=", value: "Draft" }]);
});

it("keeps non-equality state searches and text fields literal", async () => {
  const ui = await mountFilter();
  for (const op of ["ilike", ">"]) {
    await ui.op(op);
    expect(ui.input().hasAttribute("list")).toBe(false);
    await ui.submit("Draft");
    expect(ui.requests.at(-1)?.domain).toEqual([{ field: "state", op, value: "Draft" }]);
    if (op === "ilike") expect(ui.ids()).toEqual(["A"]);
  }
  await ui.op("=");
  for (const field of ["reference_no", "target_ref"]) {
    await ui.field(field);
    expect(ui.value()).toBe("");
    expect(ui.input().hasAttribute("list")).toBe(false);
    await ui.submit("ร่าง");
    expect(ui.requests.at(-1)?.domain).toEqual([{ field, op: "=", value: "ร่าง" }]);
  }
});

it.each(["th", "en"])("explains the %s summary scope only using applied filters for this table", async (locale) => {
  const ui = await mountFilter(locale);
  const th = locale === "th";
  const scope = th ? "สรุปข้อมูลของตารางนี้" : "Summary for this table";
  const warning = th ? "ตัวกรองที่ใช้ในแท็บรายการข้อมูลไม่มีผลต่อสรุปนี้" : "The active filter on the Records tab does not apply to this summary.";
  const group = { model_key: "x_docs", group_by: "state", agg_fields: ["qty", "cost", "units", "total_satang"] };
  await ui.type("approved");
  await ui.summary();
  expect(ui.groups).toEqual([group]);
  expect(ui.container.textContent).toContain(scope);
  expect(ui.container.textContent).not.toContain(warning);
  await ui.records();
  await ui.apply();
  expect(ui.requests.at(-1)?.domain).toEqual([{ field: "state", op: "=", value: "approved" }]);
  expect(ui.ids()).toEqual(["B"]);
  await ui.type("");
  await ui.summary();
  expect(ui.groups.at(-1)).toEqual(group);
  expect(ui.container.textContent).toContain(warning);
  expect(ui.cells(th ? "สถานะ" : "State")[0]).toBe("draft");
  expect(ui.cells(th ? "จำนวน" : "Count")[0]).toBe("1");
  expect(ui.cells(th ? "Total (บาท) (รวม)" : "Total (baht) (sum)")).toContain("฿1,250.50");
  await ui.records();
  await ui.clear();
  await ui.summary();
  expect(ui.container.textContent).not.toContain(warning);
  await ui.records();
  await ui.submit("approved");
  await ui.summary();
  expect(ui.container.textContent).toContain(warning);
  await ui.switchModel();
  expect(ui.groups.at(-1)).toEqual({ model_key: "x_other", group_by: "state", agg_fields: [] });
  expect(ui.container.textContent).toContain(scope);
  expect(ui.container.textContent).not.toContain(warning);
});

it.each([
  ["=", " 5333 ", ["C"]], [">", "5000", ["C", "D"]], [">=", "5000", ["B", "C", "D"]],
  ["<", "5000", ["A"]], ["=", "0", ["A"]], [">", "10000", []],
] as const)("filters raw confidence %s %s, excluding missing values", async (op, text, expected) => {
  const ui = await mountFilter();
  await ui.field("confidence");
  await ui.op(op);
  await ui.submit(text);
  expect(ui.requests.at(-1)).toEqual({
    model_key: "x_docs", domain: [{ field: "confidence", op, value: Number(text) }], expand: true, limit: 100,
  });
  expect(ui.input().getAttribute("inputMode")).toBe("numeric");
  expect(ui.ids()).toEqual(expected);
});

it.each([
  ["qty", "-1", -1, "A"], ["units", "2", 2, "D"], ["cost", "1,250.50", 125050, "C"],
  ["cost", "-0.05", -5, "B"], ["total_satang", "฿10.00", 1000, "D"], ["cost", "0", 0, "A"],
] as const)("uses displayed units for %s = %s", async (field, text, value, id) => {
  const ui = await mountFilter();
  await ui.field(field);
  await ui.submit(text);
  expect(ui.requests.at(-1)?.domain).toEqual([{ field, op: "=", value }]);
  expect(ui.input().getAttribute("inputMode")).toBe(field === "qty" || field === "units" ? "numeric" : "decimal");
  expect(ui.condition().textContent).not.toContain("contains");
  expect(ui.ids()).toEqual([id]);
});

it("keeps the last safe satang and a signed integer threshold exact across field changes", async () => {
  const ui = await mountFilter();
  await ui.field("cost");
  await ui.op("<");
  await ui.submit("90,071,992,547,409.91");
  expect(ui.requests.at(-1)?.domain).toEqual([{ field: "cost", op: "<", value: Number.MAX_SAFE_INTEGER }]);
  expect(ui.ids()).toEqual(["A", "B", "C", "D"]);
  await ui.field("qty");
  await ui.op(">");
  await ui.submit("-9007199254740991");
  expect(ui.requests.at(-1)?.domain).toEqual([{ field: "qty", op: ">", value: Number.MIN_SAFE_INTEGER }]);
});

it("keeps leading-zero text and prevents a stale contains operator on numeric fields", async () => {
  const ui = await mountFilter();
  await ui.field("reference_no");
  await ui.submit(" 0002 ");
  expect(ui.ids()).toEqual(["B"]);
  await ui.op("ilike");
  await ui.submit("33");
  expect(ui.ids()).toEqual(["E"]);
  await ui.field("confidence");
  expect(ui.condition().textContent).not.toContain("contains");
  await ui.submit("5333");
  expect(ui.requests.at(-1)?.domain).toEqual([{ field: "confidence", op: "=", value: 5333 }]);
  expect(ui.ids()).toEqual(["C"]);
  await ui.field("reference_no");
  expect(ui.condition().textContent).toContain("contains");
  expect(ui.input().hasAttribute("inputMode")).toBe(false);
});

it("clears a numeric predicate by button or blank input without treating blank as zero", async () => {
  const ui = await mountFilter();
  await ui.field("confidence");
  for (const clear of [ui.clear, () => ui.submit("   ")]) {
    await ui.submit("0");
    expect(ui.ids()).toEqual(["A"]);
    await clear();
    expect(ui.requests.at(-1)?.domain).toEqual([]);
    expect(ui.ids()).toEqual(["A", "B", "C", "D", "E"]);
  }
});

it("drops the previous numeric field, operator and domain when switching tables", async () => {
  const ui = await mountFilter();
  await ui.field("qty");
  await ui.op(">");
  await ui.submit("1");
  await ui.switchModel();
  expect(ui.requests.at(-1)).toMatchObject({ model_key: "x_other", domain: [] });
  expect(ui.value()).toBe("");
  await ui.submit("draft");
  expect(ui.requests.at(-1)?.domain).toEqual([{ field: "state", op: "=", value: "draft" }]);
  await ui.field("confidence");
  await ui.submit("05333");
  expect(ui.ids()).toEqual(["F"]);
});

it.each([
  ["en", "confidence", ["53.33", "53%", "5e3", "0x10"], "whole number in bps"],
  ["th", "qty", ["9007199254740992", "-9007199254740992", "1.0000000000000001", "abc"], "จำนวนเต็ม"],
  ["en", "cost", ["1.234", "90071992547409.92", "-", "1,2"], "baht"],
  ["th", "total_satang", ["0.001", "abc"], "บาท"],
] as const)("blocks invalid %s %s searches and retains prior results", async (locale, field, invalid, feedback) => {
  const ui = await mountFilter(locale);
  await ui.field("reference_no");
  await ui.submit("0002");
  await ui.field(field);
  const before = ui.requests.length;
  for (const text of invalid) {
    await ui.submit(text);
    expect(ui.requests).toHaveLength(before);
    expect(ui.container.textContent).toContain(feedback);
    expect(ui.ids()).toEqual(["B"]);
  }
});

it.each([
  ["=", " 16/12/2026 ", "2026-12-16", ["C"]], ["=", "2026-12-16", "2026-12-16", ["C"]],
  ["=", "02/01/2026", "2026-01-02", ["B"]], ["=", "29/02/2000", "2000-02-29", ["A"]],
  [">", "16/12/2026", "2026-12-16", ["D"]], [">=", "16/12/2026", "2026-12-16", ["C", "D"]],
  ["<", "2026-12-16", "2026-12-16", ["A", "B"]], ["=", "16/12/2569", "2569-12-16", []],
  ["=", "01/02/0099", "0099-02-01", []],
] as const)("searches document date %s %s as a calendar day", async (op, input, value, ids) => {
  const ui = await mountFilter();
  await ui.field("document_date");
  await ui.op(op);
  await ui.submit(input);
  expect(ui.requests.at(-1)).toEqual({
    model_key: "x_docs", domain: [{ field: "document_date", op, value }], expand: true, limit: 100,
  });
  expect(ui.ids()).toEqual(ids);
});

it.each(["th", "en"])("explains date formats in %s and rejects invalid dates without a request", async (locale) => {
  const ui = await mountFilter(locale);
  await ui.field("document_date");
  const hint = ui.container.textContent;
  await ui.submit("2026-12-16");
  const before = ui.requests.length;
  for (const invalid of [
    "29/02/1900", "2026-02-29", "31/04/2026", "2026-12-32", "00/01/2026", "01/00/2026",
    "2026-13-01", "0000-01-01", "12/16/2026", "2026/12/16", "1/2/2026", "2026-2-01", "16/12/26", "2026-12-16T00:00:00Z",
  ]) {
    await ui.submit(invalid);
    expect(ui.requests, invalid).toHaveLength(before);
    expect(ui.container.textContent).toContain(locale === "th" ? "วันที่ที่ถูกต้อง" : "valid date");
    expect(ui.ids()).toEqual(["C"]);
  }
  expect(hint).toContain(locale === "th" ? "วัน/เดือน/ปี" : "DD/MM/YYYY");
  expect(hint).toContain("YYYY-MM-DD");
});

it("keeps date-like text literal, switches contains to equality for dates and clears both ways", async () => {
  const ui = await mountFilter();
  await ui.field("reference_no");
  await ui.op("ilike");
  await ui.submit("16/12/2026");
  expect(ui.requests.at(-1)?.domain).toEqual([{ field: "reference_no", op: "ilike", value: "16/12/2026" }]);
  await ui.field("document_date");
  expect(ui.condition().textContent).not.toContain("contains");
  for (const clear of [ui.clear, () => ui.submit("   ")]) {
    await ui.submit("16/12/2026");
    expect(ui.requests.at(-1)?.domain).toEqual([{ field: "document_date", op: "=", value: "2026-12-16" }]);
    await clear();
    expect(ui.requests.at(-1)?.domain).toEqual([]);
    expect(ui.ids()).toEqual(["A", "B", "C", "D", "E"]);
  }
});

it("does not resubmit a numeric draft as text when changing fields", async () => {
  const ui = await mountFilter();
  await ui.field("confidence");
  await ui.submit("5333");
  await ui.field("reference_no");
  await ui.apply();
  expect(ui.requests.at(-1)?.domain).toEqual([]);
  expect(ui.value()).toBe("");
  await ui.submit("0002");
  expect(ui.ids()).toEqual(["B"]);
});

it("drops a selected table's predicate before searching its fallback, even with a shared field key", async () => {
  const ui = await mountFilter();
  await ui.switchModel();
  await ui.field("confidence");
  await ui.op("ilike");
  await ui.submit("05333");
  const before = ui.requests.length;
  await ui.refresh([model]);
  expect(ui.requests.slice(before)).toEqual([{ model_key: "x_docs", domain: [], expand: true, limit: 100 }]);
  expect(ui.value()).toBe("");
  await ui.submit("draft");
  expect(ui.requests.at(-1)?.domain).toEqual([{ field: "state", op: "=", value: "draft" }]);
});

it.each([["state", "draft"], ["target_ref", "0002"]])("retains the built-in %s on refresh but not a new default table", async (field, value) => {
  const ui = await mountFilter();
  await ui.field(field);
  await ui.submit(value);
  await ui.refresh([model, other]);
  expect(ui.requests.at(-1)?.domain).toEqual([{ field, op: "=", value }]);
  expect(ui.value()).toBe(value);
  const before = ui.requests.length;
  await ui.refresh([other, model]);
  expect(ui.requests.slice(before)).toEqual([{ model_key: "x_other", domain: [], expand: true, limit: 100 }]);
  expect(ui.value()).toBe("");
});

it("does not revive a filter when models disappear and return via the shared cache", async () => {
  const ui = await mountFilter();
  await ui.field("document_date");
  await ui.submit("16/12/2026");
  const before = ui.requests.length;
  for (const models of [[], [model]]) {
    await act(async () => { ui.client.setQueryData(["orm", "models"], { models }); });
    await settle();
  }
  expect(ui.requests.slice(before)).toEqual([{ model_key: "x_docs", domain: [], expand: true, limit: 100 }]);
  expect(ui.value()).toBe("");
});

it.each(["archive", "retype", "remove"])("discards a stale numeric filter on field %s before refetch or resubmit", async (change) => {
  const ui = await mountFilter();
  await ui.field("confidence");
  await ui.op(">");
  await ui.submit("5000");
  const before = ui.requests.length;
  const updated = change === "archive" ? { ...fields[0], archived_at: "2026-12-17" } : { ...fields[0], field_type: "text" };
  await ui.refresh([{ ...model, fields: change === "remove" ? fields.slice(1) : [updated, ...fields.slice(1)] }]);
  expect(ui.requests.slice(before).map((r) => r.domain)).toEqual([[]]);
  expect(ui.value()).toBe("");
  await ui.apply();
  expect(ui.requests.at(-1)?.domain).toEqual([]);
  await ui.refresh([model]);
  expect(ui.requests.at(-1)?.domain).toEqual([]);
  await ui.submit("draft");
  expect(ui.requests.at(-1)?.domain).toEqual([{ field: "state", op: "=", value: "draft" }]);
});

it("checks the applied field independently of a new draft and keeps valid filters on refresh", async () => {
  const ui = await mountFilter();
  await ui.field("confidence");
  await ui.submit("5333");
  const before = ui.requests.length;
  await ui.refresh([{ ...model, fields: [{ ...fields[0], label_en: "Renamed" }, fields[1]] }]);
  expect(ui.requests.slice(before).map((r) => r.domain)).toEqual([[{ field: "confidence", op: "=", value: 5333 }]]);
  expect(ui.value()).toBe("5333");
  await ui.field("reference_no");
  await ui.refresh([{ ...model, fields: [fields[1]] }]);
  expect(ui.requests.at(-1)?.domain).toEqual([]);
  await ui.submit("0002");
  expect(ui.ids()).toEqual(["B"]);
});

it("ignores a late search response across rapid table switches", async () => {
  let resolve!: (response: Response) => void;
  const ui = await mountFilter("en", new Promise<Response>((done) => { resolve = done; }));
  await ui.field("confidence");
  await ui.submit("5333");
  const before = ui.requests.length;
  await ui.switchModel();
  await ui.switchModel(model.model_key);
  await ui.switchModel();
  expect(ui.requests.slice(before).map((r) => [r.model_key, r.domain])).toEqual([
    ["x_other", []], ["x_docs", []], ["x_other", []],
  ]);
  await ui.field("confidence");
  await ui.submit("05333");
  await act(async () => resolve(json({ items: [rows[2]] })));
  await settle();
  expect(ui.ids()).toEqual(["F"]);
  expect(ui.value()).toBe("05333");
});

it.each(["th", "en"])("shows bps and distinct group keys without changing wire values (%s)", async locale => {
  const ui = await mountFilter(locale);
  expect(ui.cells("Confidence (bps)")).toEqual(["0 bps (0.00%)", "5000 bps (50.00%)", "5333 bps (53.33%)", "10000 bps (100.00%)", "—"]);
  const rate = ui.nodes().find(n => n.getAttribute("id") === "orm-field-confidence")!;
  const hint = (field: FakeElement) => ui.nodes().find(n => n.getAttribute("id") === field.getAttribute("aria-describedby"))?.textContent;
  expect(hint(rate)).toContain("125 bps = 1.25%");
  const create = async (value: string) => {
    await fire(rate, "onChange", { currentTarget: { value, validity: { valid: true } } });
    await ui.click(ui.nodes().find(n => n.tagName === "BUTTON" && n.textContent === (locale === "th" ? "เพิ่มข้อมูล" : "Create"))!);
  };
  await create("1.25");
  await create("1e2");
  await create("10001");
  expect(ui.fetcher.mock.calls.some(([url]) => url === "/api/v2/orm/records")).toBe(false);
  await create("125");
  const save = ui.fetcher.mock.calls.find(([url]) => url === "/api/v2/orm/records");
  expect(JSON.parse(String(save?.[1]?.body)).data).toEqual({ confidence: 125 });
  await ui.field("confidence");
  expect(hint(ui.input())).toContain("125 bps = 1.25%");
  await ui.submit("125");
  expect(ui.requests.at(-1)?.domain).toEqual([{ field: "confidence", op: "=", value: 125 }]);
  const field = { ...fields[1], label_th: "อ้างอิง" };
  await ui.refresh([{ ...model, fields: [field, { ...field, field_key: "alt_no" }] }, other]);
  await ui.summary();
  const group = ui.nodes().find(n => n.getAttribute("aria-label") === (locale === "th" ? "จัดกลุ่มตาม" : "Group by"))!;
  const name = locale === "th" ? "อ้างอิง" : "Reference";
  expect(group.textContent).toContain(name + " (reference_no)");
  expect(group.textContent).toContain(name + " (alt_no)");
  await fire(group, "onChange", { target: { value: "alt_no" } });
  expect(ui.groups.at(-1)).toMatchObject({ group_by: "alt_no" });
});
