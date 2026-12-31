import { expect, it, vi } from "vitest";
import DataFactoryPanel from "../components/ai/DataFactoryPanel";
import type { DataFactoryProfileCounts } from "../components/ai/dataFactoryClient";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", () => ({ useNavigate: () => vi.fn() }));

function rec(id: string, status: string, have = 0, target = 0) {
  const labels: Record<string, string> = {
    prep: "Needs preparation", more: "Needs more examples", missing: "Not collected yet", no: "Not recommended",
  };
  return {
    id, status, have, target,
    status_label: labels[status] ?? "Ready now",
    title: "Search everything you ever asked",
    what: "Find any past question or answer by meaning.",
    next_step: "Use ChatGPT and Gemini history.",
    model: "",
  };
}

const examples = [
  { ...rec("search", "ready", 1234), model: "Use BGE-M3 or SEA-Embedding as they are" },
  { ...rec("eval_test", "more", 17, 240), model: "Works with any model" },
  { ...rec("prompt_router", "prep", 2017, 2000), model: "Start from Gemma 4 E2B, the smallest current Gemma, as a classifier" },
  { ...rec("report_writer", "ready", 1000, 1000), model: "Start from Model A or Model B with LoRA. For speed: Model C (3B active)" },
  { ...rec("summariser", "prep", 500, 500), model: "Start from Model A with LoRA" },
  rec("thai_assistant", "more", 97, 3000),
  { ...rec("thai_ocr", "more", 35, 2000), model: "Start from Model A with LoRA. Smaller: Model B; test their Thai first" },
  { ...rec("thai_stt", "missing"), model: "Start from Model A or Model B; Typhoon Isan for the Isan dialect" },
  rec("coding_agent", "no"),
];

async function assistant(lang: string, recommendations = examples, profile: Partial<DataFactoryProfileCounts> = { ocr: 63, ocr_pairs: 35, ocr_test: 9 }) {
  const page = await mountAiPage(<DataFactoryPanel />, () => json({}, 503), client => {
    localStorage.setItem("obserp:locale", lang);
    client.setQueryData(["ai", "status"], { data_factory_enabled: true });
    client.setQueryData(["ai", "data-factory", "overview"], {
      platform: "darwin", store_dir: "", agents: [], recent: [], pairs: 0, train_pairs: 0, brief_pairs: 0, sources_count: 0,
      messages: 1234, sessions: 2, media_count: 0, profile, recommendations, excluded: [], mcp_clients: [],
    });
  });
  expect(page.find("df-collect-btn")).toBeNull();
  const pairs = elements(page.get("df-picture")).find(el => el.getAttribute("data-node") === "pairs")!;
  expect(pairs.textContent).toContain(lang === "th" ? "คู่ถามตอบ0" : "Question-answer pairs0");
  await page.click(pairs);
  expect(page.get("df-tab-assistant").getAttribute("aria-selected")).toBe("true");
  expect(page.fetcher.mock.calls.some(([url, init]) => /\/(collect|export)$/.test(url) || init?.method === "POST")).toBe(false);
  const nodes = elements(page.container);
  const rows = nodes.filter(el => el.getAttribute("class")?.startsWith("df-rec "));
  expect(rows).toHaveLength(recommendations.length);
  return { ...page, nodes, rows };
}

it.each(["th", "en"])("126 explains collection before the button and leaves it opt-in (%s)", async lang => {
  const { nodes, get, container } = await assistant(lang);
  const button = get("df-collect-btn");
  const id = button.getAttribute("aria-describedby");
  expect(id).toBeTruthy();
  const note = nodes.find(el => el.getAttribute("id") === id)!;
  expect(nodes.indexOf(note)).toBeLessThan(nodes.indexOf(button));
  expect(note.hasAttribute("hidden")).toBe(false);
  const terms = lang === "th"
    ? ["บันทึก", "ในเครื่อง", "นำเข้า", "ของคุณ", "องค์กรนี้", "คู่ถามตอบ", "ไม่ฝึกโมเดล"]
    : ["local", "imported", "your", "this organisation", "question-answer pairs", "does not train"];
  for (const term of [...terms, "obserp", ".zip", ".json", "JSONL"]) expect(note.textContent).toContain(term);
  expect(container.textContent).not.toMatch(/695\+|ChatGPT|Gemini/i);
});

it("126 translates all nine recommendations and keeps readiness separate from meeting the target", async () => {
  const { rows } = await assistant("th");
  const expected = [
    ["ค้นหา", "พร้อมใช้งาน", "ความหมาย", "ดัชนี", "1,234 ข้อความ"],
    ["ทดสอบโมเดล", "ต้องเพิ่มตัวอย่าง", "คำขอ", "240 รายการ", "กันไว้", "17 จาก 240", "ได้กับทุกโมเดล"],
    ["แยกคำขอ", "ต้องเตรียมข้อมูล", "Gemma 4 E2B", "ง่ายหรือยาก", "2,017", "เป้าหมาย 2,000"],
    ["เขียนรายงาน", "พร้อมใช้งาน", "รูปแบบ", "เครื่องมือ", "เป้าหมาย 1,000", "Model C"],
    ["สรุปบทสนทนา", "ต้องเตรียมข้อมูล", "เชื่อม", "500"],
    ["ผู้ช่วยภาษาไทย", "ต้องเพิ่มตัวอย่าง", "นำเข้า", "97 จาก 3,000"],
    ["อ่านข้อความ", "ต้องเพิ่มตัวอย่าง", "63 ครั้ง", "35 จาก 2,000", "9 คู่", "ห้ามใช้ฝึก", "ทดสอบภาษาไทย"],
    ["เสียงพูด", "ยังไม่ได้เก็บข้อมูล", "ไฟล์เสียง", "คำถอดเสียง", "ภาษาอีสาน"],
    ["เขียนโค้ด", "ไม่แนะนำ", "เรียกใช้เครื่องมือ"],
  ];
  rows.forEach((row, i) => {
    for (const term of expected[i]) expect(row.textContent, examples[i].id).toContain(term);
    expect(row.textContent).not.toMatch(/Ready now|Needs |examples|messages to search|Search everything|Find any|Use |as they are|ChatGPT|Gemini|Start from|For speed|Smaller|classifier|dialect/);
  });
  expect(rows[2].getAttribute("class")).toContain("s-prep");
  expect(rows[0].textContent).toContain("BGE-M3");
});

it("126 keeps English server guidance and counts with neutral assistant names", async () => {
  const { rows } = await assistant("en");
  for (const term of ["Search everything", "Find any", "Use AI assistant history", "BGE-M3", "Ready now", "1,234 messages to search"]) {
    expect(rows[0].textContent).toContain(term);
  }
  expect(rows[1].textContent).toContain("Needs more examples");
  expect(rows[1].textContent).toContain("17 of 240 examples");
  expect(rows[2].textContent).toContain("Needs preparation");
  expect(rows[3].textContent).toContain("1,000 examples; 1,000 is enough");
});

it("126 distinguishes empty search and missing OCR pairs from held-out tests", async () => {
  const { rows } = await assistant("th", [rec("search", "ready"), rec("thai_ocr", "missing", 0, 2000)], {
    ocr: 0, ocr_pairs: 0, ocr_test: 0,
  });
  expect(rows[0].textContent).toContain("0 ข้อความ");
  expect(rows[1].textContent).toContain("โฟลเดอร์");
  expect(rows[1].textContent).not.toContain("ห้ามใช้ฝึก");
});

it("126 does not infer missing OCR calls or test counts from available training pairs", async () => {
  const { rows, container } = await assistant("th", [rec("thai_ocr", "more", 7, 20)], { ocr_pairs: 7 });
  expect(rows[0].textContent).toContain("7 จาก 20");
  expect(rows[0].textContent).not.toMatch(/\d+ ครั้ง|\d+ คู่/);
  expect(container.textContent).not.toMatch(/undefined|NaN/);
});

it.each(["th", "en"])("126 never marks an unknown id or state ready (%s)", async lang => {
  const { rows } = await assistant(lang, [rec("future", "ready", 19, 5), rec("search", "future", 8)]);
  for (const row of rows) {
    expect(row.getAttribute("class")).not.toContain("s-ready");
    expect(row.textContent).not.toMatch(/พร้อมใช้งาน|Ready now|is enough|ChatGPT|Gemini/);
    expect(row.textContent).toContain(lang === "th" ? "ไม่ทราบสถานะ" : "Unknown status");
  }
});
