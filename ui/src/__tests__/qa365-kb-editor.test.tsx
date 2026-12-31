import { act } from "react";
import { expect, it, vi } from "vitest";
import KbManagePage from "../routes/kb-manage";
import { type FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../components/ai/VoiceToKbButton", async original => ({
  ...await original<typeof import("../components/ai/VoiceToKbButton")>(),
  VoiceToKbButton: ({ onTranscript }: { onTranscript: (s: string) => void }) =>
    <button type="button" data-testid="segment" onClick={() => onTranscript("คู่มือจากเสียง")}>พูด</button>,
}));

const api = "/api/v2/kb/manage/articles";
const article = {
  id: "draft", title: "คู่มือ", body: "เดิม", category: "", tags: ["iOS", "QA  Team"],
  status: "draft", version: 1, department_id: "ops", confidentiality: "general",
  audience_everyone: true, audience_roles: [], audience_department_ids: [], audience_branch_codes: [],
};

function props(el: FakeElement) {
  const key = Object.keys(el).find(k => k.startsWith("__reactProps$"))!;
  return (el as unknown as Record<string, Record<string, any>>)[key];
}

async function mount(options: { edit?: boolean; en?: boolean; save?: () => Response | Promise<Response> } = {}) {
  let current = article;
  const write = vi.fn(async (_url: string, init: RequestInit) => {
    if (options.save) return options.save();
    current = { ...current, ...JSON.parse(String(init.body)) };
    return json(current);
  });
  const ui = await mountAiPage(<KbManagePage />, (url, init) => {
    if (init?.method && init.method !== "GET") return write(url, init);
    if (url.endsWith("/context")) return json({ permissions: ["kb:author"], departments: [{ id: "ops", name: "Ops" }] });
    if (url === api) return json({ articles: [current] });
    if (url === api + "/draft") return json(current);
    if (url.endsWith("/history")) return json([]);
    throw new Error("Unexpected request " + url);
  }, () => { if (options.en) localStorage.setItem("obserp:locale", "en"); });
  const edit = async () => {
    if (!ui.find("kb-edit")) await ui.click(elements(ui.get("kb-list")).find(el => el.getAttribute("class") === "kb-item-title")!);
    await ui.click("kb-edit");
  };
  if (options.edit) await edit();
  else await ui.click("kb-new");
  const field = (name: string) => ui.get("kb-" + name);
  const change = (name: string, value: string) => fire(field(name), "onChange", { target: { value } });
  const error = (name: string) => {
    const input = field(name);
    expect(input.getAttribute("aria-invalid")).toBe("true");
    const id = input.getAttribute("aria-describedby");
    expect(id).toBeTruthy();
    const messages = elements(field("editor")).filter(el => el.getAttribute("id") === id);
    expect(messages).toHaveLength(1);
    expect(messages[0].getAttribute("role")).toBe("alert");
    return messages[0].textContent;
  };
  const clear = (name: string) => {
    expect(field(name).getAttribute("aria-invalid")).not.toBe("true");
    expect(field(name).getAttribute("aria-describedby")).toBeNull();
  };
  const submit = () => ui.click("kb-save");
  const payload = (i = 0) => JSON.parse(String(write.mock.calls[i][1].body));
  return { ...ui, field, edit, change, error, clear, submit, write, payload };
}

it("marks both required fields up front in Thai", async () => {
  const ui = await mount();
  for (const name of ["title", "body"]) {
    const input = ui.field(name);
    expect(input.hasAttribute("required")).toBe(true);
    expect(input.parentNode?.textContent).toContain("จำเป็น");
    ui.clear(name);
  }
  expect(ui.field("body").parentNode?.textContent).toContain("Markdown");
  expect(props(ui.field("editor")).noValidate).toBe(true);
});

it("cancels a bubbled native invalid event and shows linked Thai feedback", async () => {
  const ui = await mount();
  const preventDefault = vi.fn();
  await act(async () => props(ui.field("editor")).onInvalid?.({ target: ui.field("title"), preventDefault }));
  expect(preventDefault).toHaveBeenCalled();
  expect(ui.error("title")).toContain("หัวข้อ");
  expect(document.activeElement).toBe(ui.field("title"));
  expect(ui.write).not.toHaveBeenCalled();
});

it("blocks blank POSTs, focuses in order and clears each linked Thai message independently", async () => {
  const ui = await mount();
  await ui.submit();
  expect(ui.write).not.toHaveBeenCalled();
  expect(document.activeElement).toBe(ui.field("title"));
  expect(ui.error("title")).toMatch(/กรุณา.*หัวข้อ/);
  expect(ui.error("body")).toMatch(/กรุณา.*เนื้อหา/);
  await ui.change("title", " \u00a0\u3000");
  await ui.change("body", "\t \n\u0085");
  await ui.submit();
  expect(ui.write).not.toHaveBeenCalled();
  expect(ui.error("title")).toContain("หัวข้อ");
  await ui.change("title", "  คู่มือ  ");
  ui.clear("title");
  expect(ui.error("body")).toContain("เนื้อหา");
  await ui.submit();
  expect(document.activeElement).toBe(ui.field("body"));
  expect(ui.write).not.toHaveBeenCalled();
  const body = "# คู่มือ\n\n\t- ขั้นตอน 1  \n  ต่อไป\n";
  await ui.change("body", body);
  ui.clear("body");
  expect(ui.write).not.toHaveBeenCalled();
  await ui.submit();
  expect(ui.write).toHaveBeenCalledTimes(1);
  expect(ui.write.mock.calls[0][0]).toBe(api);
  expect(ui.payload()).toEqual({
    title: "  คู่มือ  ", body, category: "", tags: [], department_id: "ops", confidentiality: "general",
    audience_everyone: true, audience_roles: [], audience_department_ids: [], audience_branch_codes: [],
  });
});

it("blocks whitespace-only PUTs in English and clears errors on a simulated transcript without autosaving", async () => {
  const ui = await mount({ edit: true, en: true });
  await ui.change("title", "   ");
  await ui.change("body", "\t\n  ");
  await ui.submit();
  expect(ui.write).not.toHaveBeenCalled();
  expect(ui.field("title").parentNode?.textContent).toMatch(/Title.*required/i);
  expect(ui.field("body").parentNode?.textContent).toMatch(/Markdown.*required/i);
  expect(ui.error("title")).toMatch(/title/i);
  expect(ui.error("body")).toMatch(/body|content/i);
  await ui.click("segment");
  ui.clear("title");
  ui.clear("body");
  expect(ui.write).not.toHaveBeenCalled();
  await ui.submit();
  expect(ui.write).toHaveBeenCalledTimes(1);
  expect(ui.write).toHaveBeenCalledWith(api + "/draft", expect.objectContaining({ method: "PUT" }));
  expect(ui.payload()).toMatchObject({ title: "คู่มือจากเสียง", body: "คู่มือจากเสียง" });
});

it("checks trimmed code points and tag count without clipping valid supplementary characters", async () => {
  const ui = await mount({ edit: true });
  const letter = "\u{10400}";
  const title = " " + letter.repeat(200) + " ";
  const category = letter.repeat(80);
  const body = "x".repeat(49999) + letter;
  const tag = letter.repeat(40);
  const tags = Array(20).fill(tag);
  await ui.change("title", title + "x");
  await ui.change("body", body + "x");
  await ui.change("category", category + "x");
  await ui.change("tags", tag + "x");
  await ui.submit();
  expect(ui.write).not.toHaveBeenCalled();
  expect(ui.error("title")).toContain("200");
  expect(ui.error("body").replaceAll(",", "")).toContain("50000");
  expect(ui.error("category")).toContain("80");
  expect(ui.error("tags")).toContain("40");
  await ui.change("title", title);
  await ui.change("body", body);
  await ui.change("category", category);
  await ui.change("tags", [...tags, "extra"].join(","));
  await ui.submit();
  expect(ui.write).not.toHaveBeenCalled();
  expect(ui.error("tags")).toContain("20");
  expect(document.activeElement).toBe(ui.field("tags"));
  for (const name of ["title", "category"]) expect(props(ui.field(name)).maxLength).toBeUndefined();
  await ui.change("tags", tags.join(", "));
  ui.clear("tags");
  await ui.submit();
  expect(ui.payload()).toMatchObject({ title, body, category, tags });
});

it("blocks interior controls in single-line fields but accepts trimmed edges and Markdown tabs", async () => {
  const ui = await mount({ edit: true, en: true });
  await ui.change("title", "A\tB");
  await ui.change("category", "A\u007fB");
  await ui.change("tags", "ok, A\u0001B");
  await ui.submit();
  expect(ui.write).not.toHaveBeenCalled();
  for (const name of ["title", "category", "tags"]) expect(ui.error(name)).toMatch(/control/i);
  await ui.change("title", "\tnew");
  await ui.change("category", "");
  await ui.change("tags", "ok, \u0085");
  await ui.submit();
  expect(ui.write).not.toHaveBeenCalled();
  expect(ui.error("tags")).toMatch(/tag/i);
  await ui.change("tags", ",  ,");
  await ui.change("body", "a\n\tb");
  await ui.submit();
  expect(ui.payload()).toMatchObject({ body: "a\n\tb", category: "", tags: [] });
});

it("catches the JSON byte limit for a Thai draft even below the body character limit", async () => {
  const ui = await mount({ edit: true });
  await ui.change("body", "ก".repeat(44000));
  await ui.submit();
  expect(ui.write).not.toHaveBeenCalled();
  expect(ui.error("body")).toContain("128");
  await ui.change("body", "ก".repeat(43000));
  ui.clear("body");
  await ui.submit();
  expect(ui.write).toHaveBeenCalledTimes(1);
});

it("keeps tag case and internal spaces through the mock PUT and reopens with comma-space separators", async () => {
  const ui = await mount({ edit: true });
  expect(props(ui.field("tags")).value).toBe("iOS, QA  Team");
  const value = "  iOS,QA  Team , ,Ops/HR;SOP, ios, iOS,";
  await ui.change("tags", value);
  expect(props(ui.field("tags")).value).toBe(value);
  await ui.submit();
  expect(ui.payload().tags).toEqual(["iOS", "QA  Team", "Ops/HR;SOP", "ios", "iOS"]);
  await ui.edit();
  expect(props(ui.field("tags")).value).toBe("iOS, QA  Team, Ops/HR;SOP, ios, iOS");
  expect(ui.write).toHaveBeenCalledTimes(1);
});

it("guards same-turn and pending submits, keeps a late edit and permits an explicit retry", async () => {
  let finish!: (response: Response) => void;
  const pending = new Promise<Response>(resolve => { finish = resolve; });
  const save = vi.fn().mockReturnValueOnce(pending).mockReturnValueOnce(json({}, 500)).mockReturnValueOnce(json(article));
  const ui = await mount({ save });
  await ui.change("title", "คู่มือ");
  await ui.change("body", "ก่อน");
  const submit = () => props(ui.field("editor")).onSubmit({ preventDefault() {} });
  await act(async () => { void submit(); void submit(); });
  expect(ui.write).toHaveBeenCalledTimes(1);
  expect(ui.field("save").hasAttribute("disabled")).toBe(true);
  await ui.change("body", "หลัง");
  await act(async () => { void submit(); });
  expect(ui.write).toHaveBeenCalledTimes(1);
  await act(async () => finish(json(article)));
  await settle();
  expect(ui.payload().body).toBe("ก่อน");
  expect(props(ui.field("body")).value).toBe("หลัง");
  await ui.submit();
  expect(ui.get("kb-error").textContent).toContain("500");
  await ui.submit();
  expect(ui.write.mock.calls.map(([url, init]) => [url, init.method])).toEqual([
    [api, "POST"], [api + "/draft", "PUT"], [api + "/draft", "PUT"],
  ]);
  expect(ui.payload(1).body).toBe("หลัง");
  expect(ui.payload(2)).toEqual(ui.payload(1));
  expect(ui.find("kb-editor")).toBeNull();
});
