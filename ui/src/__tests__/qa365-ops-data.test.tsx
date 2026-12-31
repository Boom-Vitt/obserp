import type { ComponentProps } from "react";
import { expect, it, vi } from "vitest";
import BotBenchmarkStudioTab from "../components/ai/BotBenchmarkStudioTab";
import { DataFactoryAdvisorTab } from "../components/ai/DataFactoryAdvisorTab";
import DataFactoryChatInboxTab from "../components/ai/DataFactoryChatInboxTab";
import * as factory from "../lib/dataFactory";
import { DataFactoryPage } from "../routes/workspace/DataFactoryPage";
import { FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", () => ({
  Link: ({ to, ...props }: ComponentProps<"a"> & { to: string }) => <a href={to} {...props} />,
}));

const change = (el: FakeElement, value: string) => fire(el, "onChange", { target: { value } });
const locale = (lang: string) => () => localStorage.setItem("obserp:locale", lang);
const bots = { items: [{ id: "sample", name: "Sample" }] };

function label(el: FakeElement) {
  expect(el.parentNode?.nodeName).toBe("LABEL");
  return el.parentNode!.textContent;
}

function description(el: FakeElement, form: FakeElement) {
  const id = el.getAttribute("aria-describedby");
  expect(id).toBeTruthy();
  return elements(form).find(node => node.getAttribute("id") === id)!.textContent;
}

function erp(url: string) {
  if (url.endsWith("/runs")) return json({ can_manage: true, runs: [] });
  if (url.includes("/dataset")) return json({ rows: [], fields: {} });
  if (url.endsWith("/invoices")) return json({ items: [{ net_satang: 278299999 }, { total_satang: 1 }] });
  if (url.endsWith("/deals")) return json({ items: [{ value_satang: 328200000, status: "pending" }] });
  return json({ items: [] });
}

it.each(["th", "en"])("130 shows the workspace scope before running and keeps long paths readable (%s)", async lang => {
  const { container, fetcher } = await mountAiPage(<DataFactoryAdvisorTab />, () => json({ has_report: false }), locale(lang));
  const form = elements(container).find(el => el.nodeName === "FORM")!;
  const field = elements(form).find(el => el.nodeName === "INPUT")!;
  expect(label(field)).toContain(lang === "th" ? "โฟลเดอร์" : "Folders");
  const help = description(field, form);
  expect(help).toContain(lang === "th" ? "จุลภาค" : "commas");
  expect(help).toContain("~/");
  expect(help).toContain(lang === "th" ? "เว้นว่าง" : "blank");
  expect(help).toContain(lang === "th" ? "โฟลเดอร์ย่อยระดับแรก" : "top-level folders");
  expect(help).toContain(lang === "th" ? "ยกเว้น" : "excluded");
  expect(form.textContent).not.toMatch(/zero files|ไม่ส่งไฟล์|อย่างปลอดภัย|safe home/i);
  const path = "~/" + "workspace".repeat(12);
  await change(field, "  " + path + ", ~/notes ");
  expect(elements(form).some(el => el.textContent.includes(path + ", ~/notes") && el.style.overflowWrap === "anywhere")).toBe(true);
  await change(field, " ,  , ");
  expect(description(field, form)).toContain(lang === "th" ? "เว้นว่าง" : "blank");
  expect(fetcher.mock.calls.map(([url]) => url)).toEqual(["/api/v2/ai/data-factory/advisor"]);
});

it("131 makes queue text wrap and keeps the correction label connected", async () => {
  const item = { id: "q", bot_id: "sample", status: "staging", redacted_prompt: "a".repeat(120), redacted_reply: "ตอบ\nกลับ" };
  const { get, fetcher } = await mountAiPage(<DataFactoryChatInboxTab />, url => url.endsWith("/bots")
    ? json(bots) : json({ items: [item], counts: { staging: 1, correction_needed: 0, approved: 0, rejected: 0 } }));
  const card = elements(get("df-ingest-item-q"));
  for (const value of [item.redacted_prompt, item.redacted_reply]) {
    const body = card.find(el => el.nodeName === "P" && el.textContent === value)!;
    expect(body.getAttribute("class")).toMatch(/leading-relaxed/);
    expect(body.getAttribute("class")).toContain("whitespace-pre-wrap");
    expect(body.getAttribute("class")).toContain("wrap-anywhere");
  }
  const correction = get("df-ingest-correction-q");
  expect(card.find(el => el.getAttribute("for") === correction.getAttribute("id"))?.getAttribute("class")).toContain("text-sm");
  expect(fetcher.mock.calls.every(([, init]) => (init?.method ?? "GET") === "GET")).toBe(true);
});

it.each(["th", "en"])("131 distinguishes loading from an empty Golden Eval set and keeps labels after typing (%s)", async lang => {
  let finish!: (response: Response) => void;
  const pending = new Promise<Response>(resolve => { finish = resolve; });
  const { get, click, fetcher } = await mountAiPage(<BotBenchmarkStudioTab />, url => url.endsWith("/bots") ? json(bots) : pending, locale(lang));
  const status = () => elements(get("df-eval-cases-section")).find(el => el.getAttribute("role") === "status")?.textContent;
  await click("df-eval-cases-toggle");
  expect(get("df-eval-cases-toggle").textContent).not.toContain("(0");
  expect(status()).toContain(lang === "th" ? "กำลังโหลด" : "Loading");
  finish(json({ versions: [], benchmark_runs: [], eval_cases: [] }));
  await settle();
  expect(status()).toContain(lang === "th" ? "ยังไม่มีข้อสอบ" : "No golden eval cases");
  expect(get("df-eval-add-btn").hasAttribute("disabled")).toBe(true);
  for (const [id, th, en, required] of [
    ["prompt", "คำถาม", "Test question", true], ["facts", "ข้อเท็จจริง", "Expected facts", true],
    ["tool", "เครื่องมือ", "Expected tool", false], ["forbidden", "คำต้องห้าม", "Forbidden", false],
  ] as const) {
    const field = get("df-eval-" + id);
    await change(field, "example");
    expect(label(field)).toContain(lang === "th" ? th : en);
    expect(label(field)).toContain(lang === "th" ? required ? "จำเป็น" : "ไม่บังคับ" : required ? "required" : "optional");
    expect(field.hasAttribute("required")).toBe(required);
  }
  expect(get("df-eval-add-btn").hasAttribute("disabled")).toBe(false);
  expect(fetcher.mock.calls.map(([url]) => url)).toEqual(["/api/v2/ai/bots", "/api/v2/ai/bots/sample/versions"]);
});

it("131 does not announce loading or an empty set when there is no bot", async () => {
  const { get, click } = await mountAiPage(<BotBenchmarkStudioTab />, () => json({ items: [] }), locale("en"));
  await click("df-eval-cases-toggle");
  expect(get("df-eval-cases-section").textContent).toContain("No bots available");
  expect(get("df-eval-cases-section").textContent).not.toMatch(/Loading|No golden eval cases|\(0/);
  expect(get("df-eval-add-btn").hasAttribute("disabled")).toBe(true);
});

it.each(["th", "en"])("133 keeps full satang in a single responsive line before and after filtering (%s)", async lang => {
  const { container, click } = await mountAiPage(<DataFactoryPage embedded />, erp, locale(lang));
  const links = () => elements(container).filter(el => el.nodeName === "A");
  function check(route: string, amount: string) {
    const card = links().find(el => el.getAttribute("href") === route)!;
    const figure = elements(card).find(el => el.textContent === amount)!;
    expect(figure.textContent).toBe(amount);
    expect(card.style.containerType).toBe("inline-size");
    expect(figure.style.whiteSpace).toBe("nowrap");
    expect(figure.style.fontSize).toContain("cqi / " + amount.length);
    expect(figure.getAttribute("class")).toContain("tabular-nums");
  }
  expect(links()).toHaveLength(7);
  check("/finance", "฿2,783,000.00");
  check("/deals", "฿3,282,000.00");
  const select = elements(container).find(el => el.nodeName === "SELECT")!;
  await change(select, "invoices");
  expect(links()).toHaveLength(1);
  check("/finance", "฿2,783,000.00");
  await change(select, "");
  await click(elements(container).find(el => el.hasAttribute("aria-pressed"))!);
  expect(links()).toHaveLength(1);
  check("/deals", "฿3,282,000.00");
});

it("133 sizes longer totals with their sign, separators and nonzero satang intact", async () => {
  const { container } = await mountAiPage(<DataFactoryPage embedded />, url => url.endsWith("/deals")
    ? json({ items: [{ value_satang: -123456789012345 }] }) : erp(url));
  const amount = "-฿1,234,567,890,123.45";
  const figure = elements(container).find(el => el.textContent === amount)!;
  expect(figure.style.whiteSpace).toBe("nowrap");
  expect(figure.style.fontSize).toContain("cqi / " + amount.length);
});

it.each(["th", "en"])("134 labels paste-only input and blocks blank submit even without a button click (%s)", async lang => {
  const parse = vi.spyOn(factory, "parseGenericChatExport");
  const { container, fetcher } = await mountAiPage(<DataFactoryPage embedded />, erp, locale(lang));
  const form = elements(container).find(el => el.nodeName === "FORM")!;
  const controls = elements(form);
  const name = controls.find(el => el.nodeName === "INPUT")!;
  const text = controls.find(el => el.nodeName === "TEXTAREA")!;
  const submit = controls.find(el => el.getAttribute("type") === "submit")!;
  for (const value of ["", " \n\t "]) {
    await change(text, value);
    expect(submit.hasAttribute("disabled")).toBe(true);
    await fire(form, "onSubmit", { preventDefault() {} });
  }
  expect(parse).not.toHaveBeenCalled();
  expect(fetcher.mock.calls.some(([url]) => url.endsWith("/command"))).toBe(false);
  expect(controls.some(el => el.getAttribute("type") === "file")).toBe(false);
  expect(label(name)).toContain(lang === "th" ? "ไม่บังคับ" : "optional");
  expect(label(text)).toContain(lang === "th" ? "จำเป็น" : "required");
  expect(description(text, form)).toContain(lang === "th" ? "ไม่มีปุ่มเลือกไฟล์" : "no file picker");
  expect(description(text, form)).toContain("JSON");
  expect(text.hasAttribute("required")).toBe(true);
  await change(text, "2026-11-25 09:00 A: hello");
  expect(submit.hasAttribute("disabled")).toBe(false);
});

it("134 preserves the fallback name, original byte count and dedup key in a mocked JSON record", async () => {
  const { container, click, fetcher } = await mountAiPage(<DataFactoryPage embedded />, url => url.endsWith("/command") ? json({}, 503) : erp(url));
  const form = elements(container).find(el => el.nodeName === "FORM")!;
  const raw = ' [{"sent_at":"2026-11-25","author":"A","text":"สวัสดี"}] ';
  await change(elements(form).find(el => el.nodeName === "INPUT")!, "");
  await change(elements(form).find(el => el.nodeName === "TEXTAREA")!, raw);
  await click(elements(form).find(el => el.getAttribute("type") === "submit")!);
  const posts = fetcher.mock.calls.filter(([url]) => url.endsWith("/command"));
  expect(posts).toHaveLength(1);
  expect(JSON.parse(String(posts[0][1]?.body))).toMatchObject({
    command: "record", data: { parser: "chat_json", file: { name: "chat-export.txt", bytes: new Blob([raw]).size },
      rows: [{ key: "chat:chat-export.txt:1:2026-11-25T00:00:00+07:00:A", raw: JSON.parse(raw)[0] }] },
  });
});

it("134 keeps the import form hidden without can_manage", async () => {
  const { container } = await mountAiPage(<DataFactoryPage embedded />, url => url.endsWith("/runs") ? json({ can_manage: false, runs: [] }) : erp(url));
  expect(elements(container).some(el => el.nodeName === "FORM")).toBe(false);
});
