import { expect, it, vi } from "vitest";
import DataFactoryPipelinePicture from "../components/ai/DataFactoryPipelinePicture";
import { DataFactoryPipelineTab } from "../components/ai/DataFactoryPipelineTab";
import { fire, type FakeElement, type FakeNode } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", () => ({ useNavigate: () => vi.fn() }));

const stats = {
  stats: { total_nodes: 40, total_edges: 90, nodes_by_kind: { chunk: 321, file: 5, dataset: 2 } },
  confirmed_roots: ["/docs"],
  local_ai: { available: true, default_model: "sample", models: [{ name: "sample" }, { name: "alternate" }] },
};

const change = (el: FakeElement, value: string) => fire(el, "onChange", { target: { value } });
const submit = (form: FakeElement) => fire(form, "onSubmit", { preventDefault() {} });
const fields = (form: FakeNode, tag: string) => elements(form).filter(el => el.nodeName === tag);

function label(el: FakeElement) {
  expect(el.parentNode?.nodeName).toBe("LABEL");
  return el.parentNode!.childNodes[0].textContent;
}

function description(el: FakeElement, container: FakeNode) {
  const id = el.getAttribute("aria-describedby");
  expect(id).toBeTruthy();
  const note = elements(container).find(node => node.getAttribute("id") === id)!;
  expect(note.hasAttribute("hidden")).toBe(false);
  expect(note.getAttribute("class")).not.toContain("sr-only");
  return note.textContent;
}

it.each(["th", "en"])("125 names the actual tabs in the fallback list without changing figures (%s)", async lang => {
  const th = lang === "th";
  const open = vi.fn();
  const { container, click } = await mountAiPage(
    <DataFactoryPipelinePicture th={th} pairs={9} onOpenTab={open} />,
    url => json(url.endsWith("/graph/stats") ? stats : { roles: [], runs: [], items: [], articles: [] }),
  );
  expect(elements(container).some(el => el.getAttribute("data-mode") === "list")).toBe(true);
  for (const [id, figure, tab] of [["imports", "7", "pipeline"], ["passages", "321", "graph"], ["map", "40 · 90", "graph"]]) {
    const pill = elements(container).find(el => el.getAttribute("data-node") === id)!;
    expect(pill.textContent).toContain(figure);
    const cue = description(pill, container);
    if (tab === "pipeline") {
      expect(pill.textContent).toContain(th ? "เปิดขั้นตอนงาน" : "Open workflow");
      expect(cue).toContain(th ? "ไฟล์นำเข้า" : "Imported files");
      expect(cue).toContain(th ? "ขั้นตอนงานและกราฟความรู้" : "Workflow & knowledge graph");
      expect(cue).toContain(th ? "ไฟล์และชุดข้อมูล" : "files and datasets");
    } else {
      expect(pill.textContent).toContain(th ? "เปิดกราฟ" : "Open graph");
      expect(cue).toContain(th ? "ส่วนเนื้อหา" : "Passages");
      expect(cue).toContain(th ? "ผังความรู้" : "Knowledge map");
      expect(cue).toContain(th ? "กราฟความรู้" : "Knowledge graph");
      expect(cue).toContain("Ops");
    }
    await click(pill);
    expect(open).toHaveBeenLastCalledWith(tab);
  }
});

async function workflow(lang: string, state = "idle") {
  const posts: { url: string; body: Record<string, unknown> }[] = [];
  const page = await mountAiPage(<DataFactoryPipelineTab />, (url, init) => {
    if (init?.method === "POST") {
      const body = JSON.parse(String(init.body));
      posts.push({ url, body });
      if (body.confirm && state !== "confirming") return json({ confirmed_roots: ["/docs", "/new"], resolved_roots: ["/new"] });
      return new Promise<Response>(() => {}); // Hold the simulated request while trying a second submit.
    }
    if (url.endsWith("/graph/stats")) return json(stats);
    if (url.endsWith("/pipeline/status")) return json({ running: state === "running", runs: [] });
    return json({ tasks: [], active_task_ids: [] });
  }, () => localStorage.setItem("obserp:locale", lang));
  const forms = () => fields(page.container, "FORM");
  return { ...page, forms, posts };
}

it.each(["th", "en"])("128 explains missing paths before submit and keeps confirmation explicit (%s)", async lang => {
  const th = lang === "th";
  const { get, find, click, forms, posts } = await workflow(lang);
  await click("df-pipeline-advanced-toggle");
  const [form] = forms();
  const [paths] = fields(form, "INPUT");
  const run = get("df-pipeline-run-btn");
  for (const raw of ["", "   ", " , , "]) {
    await change(paths, raw);
    expect(run.hasAttribute("disabled")).toBe(true);
    expect(description(paths, form)).toContain(th ? "อย่างน้อย 1" : "at least one");
    expect(run.getAttribute("aria-describedby")).toBe(paths.getAttribute("aria-describedby"));
    await submit(form);
    expect(find("df-confirm-roots")).toBeNull();
  }
  expect(paths.hasAttribute("required")).toBe(true);
  await change(paths, " /docs, /new, /new ");
  expect(label(paths)).toContain(th ? "เส้นทางโฟลเดอร์" : "Folder paths");
  expect(description(paths, form)).toContain(th ? "จุลภาค" : "commas");
  expect(run.textContent).toContain(th ? "ตรวจสอบโฟลเดอร์ใหม่" : "Review new folders");
  await change(fields(form, "SELECT")[0], "25000");
  expect(run.hasAttribute("disabled")).toBe(false);
  await click(run);
  expect(get("df-confirm-roots").textContent).toContain("/new");
  expect(get("df-confirm-roots").textContent).not.toContain("/docs");
  expect(posts).toEqual([]);
  await click("df-confirm-roots-btn");
  expect(posts.map(p => p.body.roots)).toEqual([["/new"], ["/docs", "/new"]]);
  expect(posts[0].body.confirm).toBe(true);
  expect(posts[1].url).toMatch(/pipeline\/run$/);
  expect(posts[1].body.max_files).toBe(25000);
});

it.each(["running", "removing", "starting", "confirming"])("128 guards direct form submit while %s", async state => {
  const { get, click, forms, posts } = await workflow("en", state);
  await click("df-pipeline-advanced-toggle");
  await click(fields(get("df-confirmed-roots-list"), "BUTTON")[0]);
  if (state === "confirming") {
    const [paths] = fields(forms()[0], "INPUT");
    await change(paths, "/new");
    await click("df-pipeline-run-btn");
    await click("df-confirm-roots-btn");
    await change(paths, "/docs");
  }
  if (state === "removing") await click("df-remove-root-btn");
  if (state === "starting") await click("df-pipeline-run-btn");
  expect(get("df-pipeline-run-btn").hasAttribute("disabled")).toBe(true);
  await submit(forms()[0]);
  expect(posts).toHaveLength(state === "running" ? 0 : 1);
  if (state === "starting") expect(posts[0].body.roots).toEqual(["/docs"]);
});

it.each(["th", "en"])("128 labels survive presets and describe the values actually sent (%s)", async lang => {
  const th = lang === "th";
  const { container, get, click, forms, posts } = await workflow(lang);
  expect(fields(container, "SELECT")).toHaveLength(0);
  const [, task] = forms();
  const [title] = fields(task, "INPUT");
  const [goal] = fields(task, "TEXTAREA");
  await change(goal, "   ");
  expect(get("df-task-create-btn").hasAttribute("disabled")).toBe(true);
  await submit(task);
  await click(fields(container, "BUTTON").find(el => /Preset: Dataset|เทมเพลต: ตรวจ/.test(el.textContent))!);
  expect(title).toHaveProperty("value", expect.stringContaining(th ? "เอกสารสแกน" : "Quality Audit"));
  expect(goal).toHaveProperty("value", expect.stringContaining(th ? "ใบเสร็จ" : "OCR pairs"));
  expect(label(title)).toContain(th ? "ชื่องาน (ไม่บังคับ)" : "Task title (optional)");
  expect(label(goal)).toContain(th ? "เป้าหมายงาน (จำเป็น)" : "Task goal (required)");
  expect(title.hasAttribute("required")).toBe(false);
  expect(goal.hasAttribute("required")).toBe(true);
  await click("df-pipeline-advanced-toggle");
  const [index, search] = forms();
  await fire(fields(index, "INPUT")[1], "onChange", { target: { checked: true } });
  const [files, model] = fields(index, "SELECT");
  const [budget, depth] = fields(search, "SELECT");
  const [step] = fields(task, "SELECT");
  expect(label(files)).toContain(th ? "ไฟล์" : "File");
  expect(label(model)).toContain(th ? "สรุปและงาน" : "summaries and tasks");
  expect(label(budget)).toContain(th ? "โทเคน" : "tokens");
  expect(label(depth)).toContain(th ? "ขั้น" : "hops");
  expect(description(budget, search)).toContain(th ? "หลักฐาน" : "evidence");
  expect(description(depth, search)).toContain(th ? "เส้นเชื่อม" : "link");
  expect(label(step)).toContain(th ? "โทเคนต่อขั้น" : "tokens per step");
  expect(budget.textContent).not.toContain("คำ");
  expect(step.textContent).not.toContain("tok / step");
  const [query] = fields(search, "INPUT");
  await change(query, " handbook ");
  expect(label(query)).toContain(th ? "ค้นหา" : "Graph search");
  await change(budget, "1536");
  await change(depth, "1");
  await change(model, "alternate");
  await change(step, "4096");
  await change(title, " ");
  expect(posts).toEqual([]);
  await click("df-graph-query-btn");
  await submit(search);
  await click("df-task-create-btn");
  await submit(task);
  expect(posts).toHaveLength(2);
  expect(posts[0].body).toEqual({ query: "handbook", budget_tokens: 1536, hops: 1 });
  expect(posts[1].body).toMatchObject({ context_budget_tokens: 4096, model: "alternate", locale: lang, auto_start: true });
  expect(posts[1].body).not.toHaveProperty("title");
});
