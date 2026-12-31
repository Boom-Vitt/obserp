import { act, useState } from "react";
import { expect, it } from "vitest";
import { TemplatePicker, templates, type OutputTemplate } from "../components/ai/OcrTemplates";
import { fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const draft: Omit<OutputTemplate, "id"> = { name: "Orders", fields: [{ key: "order_no", label: "Order number" }], format: "table" };
const saved = { ...draft, id: "custom", name: "Returned orders" };

it("identifies date columns so the scanner can leave raw spreadsheet serials for review", () => {
  const dates = templates.flatMap(t => t.fields.filter(f => f.key === "date" || f.key === "due_date"));
  expect(dates).toHaveLength(3);
  for (const field of dates) expect(field).toMatchObject({ type: "date" });
});

function Picker() {
  const [value, setValue] = useState(templates[0]);
  return <>
    <TemplatePicker value={value} onChange={setValue} />
    <output data-testid="selection">{value.id}</output>
  </>;
}

function Page() {
  const [open, setOpen] = useState(true);
  return <>
    <button data-testid="toggle" onClick={() => setOpen(!open)}>Toggle</button>
    {open && <Picker />}
  </>;
}

async function mount(locale = "en") {
  const posts: unknown[] = [];
  let list: OutputTemplate[] = [];
  let reads = 0;
  let finish!: (response: Response) => void;
  const ui = await mountAiPage(<Page />, (url, init) => {
    if (url !== "/api/v2/ai/ocr/templates") throw new Error("Unexpected request");
    if (init?.method === "POST") {
      posts.push(JSON.parse(String(init.body)));
      return new Promise<Response>((resolve) => { finish = resolve; });
    }
    if ((init?.method ?? "GET") !== "GET") throw new Error("Unexpected method");
    reads++;
    return json({ items: list });
  }, () => window.localStorage.setItem("obserp:locale", locale));
  const respond = async (response: Response) => {
    await act(async () => finish(response));
    await settle();
  };
  const change = (id: string, value: string) => fire(ui.get(id), "onChange", { target: { value } });
  const fill = async () => {
    await change("template-name", draft.name);
    await change("template-key-0", draft.fields[0].key);
    await change("template-label-0", draft.fields[0].label);
  };
  const message = (role = "status") => elements(ui.container).find(el => el.getAttribute("role") === role)?.textContent ?? "";
  const disabled = (id = "template-save") => ui.get(id).hasAttribute("disabled");
  const revisit = async () => {
    await ui.click("toggle");
    ui.client.clear();
    list = [saved];
    await ui.click("toggle");
    expect(reads).toBe(2);
  };
  await ui.click("ocr-template-new");
  return { ...ui, posts, respond, change, fill, message, disabled, revisit };
}

it.each(["th", "en"])("explains disabled Save and keeps visible labels after entry (%s)", async (locale) => {
  const ui = await mount(locale);
  const th = locale === "th";
  expect(ui.disabled()).toBe(true);
  expect(ui.disabled("template-remove-0")).toBe(true);
  expect(ui.message()).toContain(th ? "กรอกชื่อเทมเพลต" : "Enter a template name");
  const hint = ui.get("template-save").getAttribute("aria-describedby");
  expect(elements(ui.container).find(el => hint && el.getAttribute("id") === hint)?.textContent).toBe(ui.message());
  const keyHint = ui.get("template-key-0").getAttribute("aria-describedby");
  const rules = elements(ui.container).find(el => keyHint && el.getAttribute("id") === keyHint)?.textContent;
  expect(rules).toContain("1–30");
  expect(rules).toContain(th ? "ตัวอักษรหรือ _" : "a letter or _");
  expect(rules).toContain(th ? "ไม่ซ้ำกัน" : "unique key");
  await ui.fill();
  for (const [id, label, limit] of [
    ["template-name", th ? "ชื่อเทมเพลต" : "Template name", "80"],
    ["template-key-0", th ? "คีย์ 1" : "Field key 1", "64"],
    ["template-label-0", th ? "ป้ายชื่อ 1" : "Field label 1", "120"],
  ]) {
    const input = ui.get(id);
    expect(input.parentNode?.nodeName).toBe("LABEL");
    expect(input.parentNode?.textContent).toContain(label);
    expect(input.getAttribute("maxLength")).toBe(limit);
    expect(input.getAttribute("aria-required")).toBe("true");
    expect(input.getAttribute("aria-label") ?? input.parentNode?.textContent).toContain(label);
  }
  expect(ui.get("template-format").parentNode?.textContent).toContain(th ? "รูปแบบ" : "Format");
  expect(ui.disabled()).toBe(false);
  expect(ui.message()).toContain(th ? "พร้อมบันทึก" : "Ready to save");
  await ui.click("template-add");
  await ui.change("template-key-1", "order_no");
  expect(ui.message()).toContain(th ? "คีย์ 2 ซ้ำ" : "Field key 2 is already used");
  await ui.change("template-key-1", "invoice_no");
  expect(ui.message()).toContain(th ? "กรอกป้ายชื่อ 2" : "Enter field label 2");
  expect(ui.posts).toEqual([]);
});

it("identifies blanks, bad keys and duplicates, then revalidates added, corrected and removed rows without writes", async () => {
  const ui = await mount();
  const invalid = async (id: string, value: string, reason: RegExp) => {
    await ui.change(id, value);
    expect(ui.disabled()).toBe(true);
    expect(ui.message()).toMatch(reason);
    await fire(ui.get("template-save"), "onClick");
    expect(ui.posts).toEqual([]);
  };
  await ui.fill();
  await invalid("template-name", "   ", /template name/i);
  await invalid("template-name", "x".repeat(81), /80/);
  await ui.change("template-name", "x".repeat(80));
  await invalid("template-format", "other", /choose a format/i);
  await ui.change("template-format", "markdown");
  await invalid("template-key-0", " ", /enter.*key 1/i);
  for (const key of ["2bad", "bad key", "x.", "a".repeat(65)]) await invalid("template-key-0", key, /key 1.*format/i);
  await ui.change("template-key-0", "ชื่อ_1-a");
  await invalid("template-label-0", "  ", /label 1/i);
  await invalid("template-label-0", "x".repeat(121), /120/);
  await ui.change("template-label-0", "x".repeat(120));
  expect(ui.disabled()).toBe(false);
  await ui.click("template-add");
  expect(ui.disabled()).toBe(true);
  expect(ui.message()).toMatch(/key 2/i);
  await ui.change("template-label-1", "Other");
  await invalid("template-key-1", "ชื่อ_1-a", /key 2.*already used/i);
  await ui.change("template-key-1", "_" + "x".repeat(63));
  expect(ui.disabled()).toBe(false);
  await ui.click("template-add");
  expect(ui.disabled()).toBe(true);
  await ui.click("template-remove-2");
  expect(ui.disabled()).toBe(false);
  for (let i = 2; i < 30; i++) await ui.click("template-add");
  expect(ui.disabled("template-add")).toBe(true);
  expect(ui.find("template-key-30")).toBeNull();
  await ui.click("template-remove-29");
  expect(ui.disabled("template-add")).toBe(false);
  expect(ui.posts).toEqual([]);
});

it("submits once, waits for confirmation, selects the returned item and lists it on a fresh visit", async () => {
  const ui = await mount();
  await ui.fill();
  const button = ui.get("template-save");
  // Activate twice in one render, before React can disable the button.
  const key = Object.keys(button).find(k => k.startsWith("__reactProps$"))!;
  const props = (button as unknown as Record<string, { onClick(): void }>)[key];
  await act(async () => { props.onClick(); props.onClick(); });
  await settle();
  expect(ui.posts).toEqual([draft]);
  expect(ui.disabled()).toBe(true);
  expect(ui.disabled("ocr-template")).toBe(true);
  expect(ui.message()).toMatch(/saving template/i);
  expect(ui.message()).not.toMatch(/saved/i);
  expect(ui.get("selection").textContent).toBe("receipt");
  await ui.respond(json({ item: saved }, 201));
  expect(ui.get("selection").textContent).toBe(saved.id);
  expect(ui.get("ocr-template").textContent).toContain(saved.name);
  expect(ui.find("template-save")).toBeNull();
  expect(ui.message()).toMatch(/template saved/i);
  await ui.change("ocr-template", "contact");
  await ui.change("ocr-template", saved.id);
  expect(ui.message()).toBe("");
  await ui.revisit();
  expect(ui.get("ocr-template").textContent).toContain(saved.name);
  expect(ui.get("selection").textContent).toBe("receipt");
  expect(ui.message()).toBe("");
  expect(ui.posts).toEqual([draft]);
});

it("clears a failed save on selection change or cancel without adding a template", async () => {
  const ui = await mount();
  await ui.fill();
  for (const response of [json({}, 201), json({ error: "refused" }, 403)]) {
    await ui.click("template-save");
    await ui.respond(response);
    expect(ui.message("alert")).toMatch(/could not save.*try again/i);
    expect(ui.get("ocr-template").textContent).not.toContain(draft.name);
    if (response.ok) await ui.change("ocr-template", "contact");
    else await ui.click(elements(ui.container).find(el => el.nodeName === "BUTTON" && el.textContent === "Cancel")!);
    expect(ui.message("alert")).toBe("");
  }
  await ui.click("ocr-template-new");
  expect(ui.disabled()).toBe(true);
  expect(ui.message("alert")).toBe("");
  expect(ui.posts).toEqual([draft, draft]);
});

it("keeps the draft for retry, clears stale errors and never reports an incomplete response as saved", async () => {
  const ui = await mount("th");
  await ui.fill();
  await ui.click("template-save");
  expect(ui.message()).toContain("กำลังบันทึก");
  await ui.respond(json({ error: "internal detail" }, 422));
  expect(ui.message("alert")).toContain("บันทึกเทมเพลตไม่สำเร็จ");
  expect(ui.container.textContent).not.toContain("internal detail");
  expect(ui.disabled()).toBe(false);
  await ui.change("template-format", "json");
  expect(ui.message("alert")).toBe("");
  await ui.click("template-save");
  await ui.respond(json({ item: { id: "incomplete" } }, 201));
  expect(ui.message("alert")).toContain("ลองอีกครั้ง");
  expect(ui.get("selection").textContent).toBe("receipt");
  expect(ui.message()).not.toContain("บันทึกเทมเพลตแล้ว");
  await ui.click("template-save");
  expect(ui.message("alert")).toBe("");
  await ui.respond(json({ item: { ...saved, format: "json" } }, 201));
  expect(ui.message()).toContain("บันทึกเทมเพลตแล้ว");
  expect(ui.posts).toEqual([draft, { ...draft, format: "json" }, { ...draft, format: "json" }]);
  await ui.click("ocr-template-new");
  expect(ui.message()).not.toContain("บันทึกเทมเพลตแล้ว");
  expect(ui.disabled()).toBe(true);
});
