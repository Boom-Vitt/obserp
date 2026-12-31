import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { readFileSync } from "node:fs";
import {
  AI_ADMIN_SETTINGS_KEY,
  CHAT_FAILURES,
  commandVerb,
  countTurns,
  dedupeCitations,
  dedupeToolRuns,
  dropLastTurn,
  interleaveTurns,
  chatErrorTH,
  chatErrorEN,
  readAiAdminSettings,
  rewindTo,
  routeQuestion,
  serverCut,
  trimTurnOrder,
  writeAiAdminSettings,
} from "../lib/aiChat";
import { HttpError } from "../lib/api";
import { VOICE_ERRORS_TH, VoiceError, voiceErrorText } from "../lib/kbAssistant";
import { LOW_MEMORY_TH } from "../lib/kbAssistant";
import { buildAccess } from "../lib/access";

describe("administrator AI settings", () => {
  const store = new Map<string, string>();
  beforeEach(() =>
    vi.stubGlobal("localStorage", {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => void store.set(k, v),
      removeItem: (k: string) => void store.delete(k),
    }),
  );
  afterEach(() => {
    store.clear();
    vi.unstubAllGlobals();
  });

  it("defaults to the server model with RAG, memory and ERP grounding on", () => {
    expect(readAiAdminSettings()).toEqual({ model: "", rag: true, memory: true, scope: "erp" });
  });

  it("round-trips a choice and ignores unreadable or mistyped values", () => {
    writeAiAdminSettings({ model: "qwen", rag: false, memory: true, scope: "general" });
    expect(readAiAdminSettings()).toEqual({ model: "qwen", rag: false, memory: true, scope: "general" });
    store.set(AI_ADMIN_SETTINGS_KEY, "{not json");
    expect(readAiAdminSettings().scope).toBe("erp");
    store.set(AI_ADMIN_SETTINGS_KEY, JSON.stringify({ model: 7, rag: "no", scope: "everything" }));
    expect(readAiAdminSettings()).toEqual({ model: "", rag: true, memory: true, scope: "erp" });
  });
});

describe("one AI chat routing", () => {
  it("sends questions to the knowledge base and commands to ERP in auto mode", () => {
    expect(routeQuestion("ลาพักร้อนได้กี่วัน", "auto", true)).toBe("kb");
    expect(routeQuestion("นโยบายเบิกค่าเดินทางเป็นอย่างไร", "auto", true)).toBe("kb");
    expect(routeQuestion("ช่วยสร้างใบแจ้งหนี้ให้ลูกค้า Siam", "auto", true)).toBe("erp");
    expect(routeQuestion("แสดงบิลค้างชำระเดือนนี้", "auto", true)).toBe("erp");
    // The owner's three checks: own figures go to the harness, policy and outside facts to the KB.
    expect(routeQuestion("สรุปการเงินประจำเดือนนี้ให้หน่อย: เงินสด รายได้ ลูกหนี้ และเจ้าหนี้", "auto", true)).toBe("erp");
    expect(routeQuestion("เงินสดคงเหลือเท่าไร", "auto", true)).toBe("erp");
    expect(routeQuestion("พนักงานมีสิทธิลาพักร้อนกี่วันต่อปี", "auto", true)).toBe("kb");
    expect(routeQuestion("ราคาหุ้น ปตท. วันนี้เท่าไร", "auto", true)).toBe("kb");
    expect(routeQuestion("ออกใบแจ้งหนี้ยังไง", "auto", true)).toBe("kb");
    // The spoken check's expense request and finance comparison (s04, s09).
    expect(routeQuestion("ขอเบิกค่าเดินทาง350บาท วันที่12กุมภาพันธ์", "auto", true)).toBe("erp");
    expect(routeQuestion("ยอดขายไตรมาสนี้เทียบกับไตรมาสที่แล้วเป็นอย่างไร", "auto", true)).toBe("erp");
    expect(routeQuestion("สรุปการเงินเดือนนี้", "auto", false)).toBe("kb");
    // Row f: stock, lot expiry and reorder questions route to ERP; petty-cash/lot policy questions stay on KB.
    expect(routeQuestion("ยาหรือเวชภัณฑ์ล็อตไหนใกล้หมดอายุ และรายการไหนต่ำกว่าจุดสั่งซื้อ", "auto", true)).toBe("erp");
    expect(routeQuestion("สินค้าคงเหลือในคลังตัวไหนต่ำกว่าขั้นต่ำ", "auto", true)).toBe("erp");
    expect(routeQuestion("LOT-DRG-06 เหลือกี่ชิ้น", "auto", true)).toBe("erp");
    expect(routeQuestion("วงเงินเบิกเงินสดย่อยไม่เกินกี่บาท", "auto", true)).toBe("kb");
    expect(routeQuestion("ขั้นตอนการจัดการยาใกล้หมดอายุ", "auto", true)).toBe("kb");
    // สิทธิ inside ประสิทธิ (efficiency) is not a rights question (AU1); a rights question still stays on KB.
    expect(routeQuestion("ประสิทธิภาพยอดขายเดือนนี้เทียบเดือนก่อน", "auto", true)).toBe("erp");
    expect(routeQuestion("กำไรต่อประสิทธิผลของทีมขาย", "auto", true)).toBe("erp");
    expect(routeQuestion("สิทธิ์เบิกค่ารักษาของพนักงานใหม่", "auto", true)).toBe("kb");
    // A question marker wins over a verb, same as the voice router in obserpd.
    expect(commandVerb("ดูยอดขายได้ที่ไหน")).toBe("");
  });

  it("routes Thai ticket, repair, leave, purchase and requisition request verbs to ERP while keeping KB questions on KB", () => {
    const cases: Array<[string, string]> = [
      ["ช่วยเปิดตั๋วแจ้งซ่อมเครื่องพิมพ์ชั้น 2", "เปิดตั๋ว"],
      ["รบกวนช่วยเปิดเคสเครื่องสแกนบาร์โค้ดเสีย", "เปิดเคส"],
      ["ขอเปิดงานซ่อมบำรุงเครื่องนึ่งฆ่าเชื้อ", "เปิดงาน"],
      ["เปิดเรื่องแจ้งเสียไฟทางเดินชั้น 1", "เปิดเรื่อง"],
      ["ช่วยแจ้งซ่อมแอร์ห้องตรวจ 3 ไม่เย็น", "แจ้งซ่อม"],
      ["กรุณาแจ้งปัญหาระบบพิมพ์ใบเสร็จค้าง", "แจ้งปัญหา"],
      ["แจ้งเสียเครื่องวัดความดัน OPD", "แจ้งเสีย"],
      ["แจ้งเรื่องอินเทอร์เน็ตห้องการเงินหลุด", "แจ้งเรื่อง"],
      ["รายงานปัญหาเครือข่ายห้องยา", "รายงานปัญหา"],
      ["รายงานเสียลิฟต์โดยสารตึกหน้า", "รายงานเสีย"],
      ["ขอซ่อมเก้าอี้ห้องเจาะเลือด", "ซ่อม"],
      ["ช่วยขอซ่อมเครื่องพิมพ์ใบเสร็จ", "ซ่อม"],
      ["ยื่นเรื่องซ่อมประตูอัตโนมัติตึกผู้ป่วยนอก", "ยื่น"],
      ["ส่งงานซ่อมลิฟต์อาคาร B", "ส่ง"],
      ["ขอลาป่วยวันนี้ 1 วัน", "ลาป่วย"],
      ["ขอลาพักร้อนวันที่ 20 ธันวาคม", "ลาพักร้อน"],
      ["ขอลากิจครึ่งวันบ่าย", "ลากิจ"],
      ["ช่วยลางานวันศุกร์นี้", "ลางาน"],
      ["ขอลาคลอดเดือนหน้า", "ลาคลอด"],
      ["ช่วยสั่งซื้อกระดาษ A4 10 รีม", "สั่งซื้อ"],
      ["ขอสั่งของหมึกพิมพ์เลเซอร์ 2 ตลับ", "สั่งของ"],
      ["ขอจัดซื้อเวชภัณฑ์ประจำเดือน", "จัดซื้อ"],
      ["ขอซื้อน้ำยาฆ่าเชื้อเพิ่ม 5 แกลลอน", "ซื้อ"],
      ["ขอเบิกพัสดุถุงมือยาง 5 กล่อง", "เบิก"],
    ];
    for (const [prompt, expectedVerb] of cases) {
      expect(commandVerb(prompt), prompt).toBe(expectedVerb);
      expect(routeQuestion(prompt, "auto", true), prompt).toBe("erp");
    }

    for (const kbQuestion of [
      "คอมพิวเตอร์เสียต้องแจ้งซ่อมไอทีช่องทางไหน",
      "ขอซ่อมอุปกรณ์ต้องติดต่อใคร",
      "ยื่นเรื่องเบิกค่าเดินทางต้องใช้เอกสารอะไรบ้าง",
      "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์",
      "สั่งซื้อพัสดุต้องอนุมัติอย่างไร",
      "นโยบายการลาป่วย",
    ]) {
      expect(routeQuestion(kbQuestion, "auto", true), kbQuestion).toBe("kb");
    }
  });

  it("honours the visible mode switch and never reaches ERP without the assistant module", () => {
    expect(routeQuestion("สร้างใบเสนอราคา", "kb", true)).toBe("kb");
    expect(routeQuestion("ลาพักร้อนได้กี่วัน", "erp", true)).toBe("erp");
    expect(routeQuestion("สร้างใบเสนอราคา", "erp", false)).toBe("kb");
    const kbOnly = buildAccess({ role: "member", permissions: ["kb:ask"] });
    expect(kbOnly.canPath("/ai")).toBe(true);
    expect(routeQuestion("สร้างใบเสนอราคา", "auto", kbOnly.can("assistant"))).toBe("kb");
  });

  it("restores one thread in the order the questions were asked", () => {
    const kb = [
      { role: "user", content: "k1" },
      { role: "assistant", content: "a-k1" },
      { role: "user", content: "k2" },
      { role: "assistant", content: "a-k2" },
    ];
    const erp = [
      { role: "user", content: "e1" },
      { role: "assistant", content: "a-e1" },
    ];
    const thread = interleaveTurns(kb, erp, "kek");
    expect(thread.map((m) => m.content)).toEqual(["k1", "a-k1", "e1", "a-e1", "k2", "a-k2"]);
    expect(thread.map((m) => m.source)).toEqual(["kb", "kb", "erp", "erp", "kb", "kb"]);
    // Without a stored order (a new device), KB turns come first, then ERP turns.
    expect(interleaveTurns(kb, erp, "").map((m) => m.content)).toEqual(["k1", "a-k1", "k2", "a-k2", "e1", "a-e1"]);
  });
});

describe("edit, regenerate and rewind", () => {
  const m = (role: "user" | "assistant", content: string) => ({ role, content });
  const chat = [m("user", "q1"), m("assistant", "a1"), m("user", "q2"), m("assistant", "a2"), m("user", "q3"), m("assistant", "a3")];

  it("rewinds to a turn: that question and its answer stay, later turns go", () => {
    expect(rewindTo(chat, 2).map((x) => x.content)).toEqual(["q1", "a1", "q2", "a2"]);
    expect(rewindTo(chat, 0).map((x) => x.content)).toEqual(["q1", "a1"]);
  });

  it("rewinding to the last turn changes nothing, and an unanswered last turn keeps its question", () => {
    expect(rewindTo(chat, 4)).toEqual(chat);
    expect(rewindTo([...chat.slice(0, 2), m("user", "q2")], 2)).toHaveLength(3);
  });

  it("drops the last turn for edit and regenerate, handing back its question and answer", () => {
    const cut = dropLastTurn(chat);
    expect(cut?.kept.map((x) => x.content)).toEqual(["q1", "a1", "q2", "a2"]);
    expect(cut?.user.content).toBe("q3");
    expect(cut?.answer?.content).toBe("a3");
    expect(dropLastTurn([m("user", "only")])).toMatchObject({ kept: [], user: { content: "only" }, answer: undefined });
    expect(dropLastTurn([])).toBeNull();
  });

  it("keeps the turn-order string in step with the dropped turns", () => {
    expect(countTurns(chat)).toBe(3);
    expect(trimTurnOrder("kek", 1)).toBe("ke");
    expect(trimTurnOrder("k", 5)).toBe("");
    // The interleave of what is left still follows the order.
    const kept = rewindTo(chat, 0);
    expect(interleaveTurns(kept, [], trimTurnOrder("kkk", 2)).map((x) => x.content)).toEqual(["q1", "a1"]);
  });

  it("tells the server only about turns it stored", () => {
    const kb = (id: string) => ({ source: "kb", id });
    const erp = (id: string, saved?: boolean) => ({ source: "erp", id, saved });
    // kb turn, saved erp turn, unsaved erp turn (gate or failed save), kb turn asked this session
    const items = [kb("k1"), kb("k2"), erp("e1", true), erp("e2", true), erp("e3"), erp("e4"), kb("local-1"), kb("k3")];
    expect(serverCut(items, 8)).toEqual({ erpDrop: 0, kbAfter: null });
    expect(serverCut(items, 6)).toEqual({ erpDrop: 0, kbAfter: "k2" });
    expect(serverCut(items, 2)).toEqual({ erpDrop: 2, kbAfter: "k2" });
    expect(serverCut(items, 0)).toEqual({ erpDrop: 2, kbAfter: "" });
    // only a local KB question dropped (its ask failed): nothing on the server to touch
    expect(serverCut([kb("k1"), kb("k2"), kb("local-2")], 2)).toEqual({ erpDrop: 0, kbAfter: null });
  });
});

describe("compact sources and tool runs", () => {
  it("shows a document cited twice once, keeping both markers", () => {
    const rows = dedupeCitations([
      { article_id: "a", title: "ลา" },
      { article_id: "b", title: "OT" },
      { article_id: "a", title: "ลา" },
    ]);
    expect(rows.map((r) => [r.article_id, r.marks])).toEqual([
      ["a", [1, 3]],
      ["b", [2]],
    ]);
    expect(dedupeCitations([])).toEqual([]);
  });

  it("counts each tool once with its worst status", () => {
    const rows = dedupeToolRuns([
      { name: "list_invoices", status: "done" as const },
      { name: "get_stock", status: "running" as const },
      { name: "list_invoices", status: "error" as const },
      { name: "list_invoices", status: "done" as const },
    ]);
    expect(rows).toEqual([
      { name: "list_invoices", status: "error", count: 3 },
      { name: "get_stock", status: "running", count: 1 },
    ]);
  });

  it("turns every chat and knowledge failure into a Thai sentence with a next step, never the server's own text (AU1c)", () => {
    const thaiWithStep = (t: string) => /[ก-๙]/.test(t) && !/[A-Za-z]{4,}/.test(t.replace(/Tailscale|Mac|AI/g, "")) && /ลอง|ติดต่อ|แจ้ง|เปิด|เลือก|พิมพ์|เชื่อมต่อ/.test(t);
    const english = "No local AI runtime is answering on http://127.0.0.1:8080. (HTTP 503)";
    for (const code of ["local_ai_unavailable", "tailscale_ai_unavailable", "mlx_chat_unavailable", "mlx_vision_unavailable", "local_models_disabled", "model_not_in_verified_local_inventory", "forbidden", "insufficient_memory", "model_loaded_elsewhere", "ai_server_unlinked", "ai_server_unreachable", "ai_busy"])
      expect(thaiWithStep(chatErrorTH(new HttpError(503, english, code))), code).toBe(true);
    expect(chatErrorTH({ type: "error", code: "insufficient_memory", message: LOW_MEMORY_TH })).toBe(LOW_MEMORY_TH);
    // D5/RG29: every seat and the waiting line are full; the user reads the busy line, not an empty 503.
    expect(chatErrorTH(new HttpError(503, "", "ai_busy"))).toBe("AI กำลังทำงานอื่นอยู่ ลองใหม่อีกสักครู่");
    const attachment = new HttpError(422, "private-file.png", "attachment_unreadable");
    expect(chatErrorTH(attachment)).toContain("ไฟล์แนบ");
    expect(chatErrorEN(attachment)).toContain("attachment");
    expect(chatErrorTH(attachment) + chatErrorEN(attachment)).not.toContain("private-file.png");
    const mlx = new HttpError(422, english, "mlx_chat_unavailable");
    expect(chatErrorTH(mlx)).toContain("ทั้งโมเดลและโปรแกรม");
    expect(chatErrorEN(mlx)).toContain("both the model and its runtime");
    expect(chatErrorEN({ code: "local_ai_unavailable" })).toBe(chatErrorEN(undefined));
    const generic = chatErrorTH(undefined);
    expect(thaiWithStep(generic)).toBe(true);
    // A stream error event, a knowledge (kb) HttpError, a bare status, a network error, an unknown or prototype code: one plain line.
    for (const failure of [
      { type: "error", code: "internal", message: "ผิดพลาด: internal error" },
      { type: "error", message: "ผิดพลาด: internal error" },
      new HttpError(503, "Service unavailable (HTTP 503)", "Service unavailable"),
      new HttpError(502, "HTTP 502 on /api/v2/ai/kb/ask"),
      new HttpError(500, "Something broke (HTTP 500)", "some_new_code"),
      new TypeError("Failed to fetch"),
      { code: "constructor" },
      null,
    ])
      expect(chatErrorTH(failure), JSON.stringify(failure)).toBe(generic);
  });

  // Class: a chat-panel surface showed an Error's own text (cited article HTTP 500, AU1 R2). Every surface x every failure form;
  // a new surface is one CHAT_FAILURES entry (or one row below), a new failure form one row in `failures`.
  it("shows every chat-panel failure (answer, cited article, approvals, decision, voice) as Thai with a next step, never the server's text (AU1 R2)", () => {
    const thaiWithStep = (t: string) => /[ก-๙]/.test(t) && !/[A-Za-z]{4,}/.test(t.replace(/Tailscale|Mac|AI|Paxa/g, "")) && /ลอง|ติดต่อ|แจ้ง|เปิด|เลือก|พิมพ์|เชื่อมต่อ/.test(t);
    const englishWithStep = (t: string) => !/[ก-๙]/.test(t) && /try again|tell your administrator|reload/i.test(t);
    const server = /Internal Server Error|boom|HTTP|Failed to fetch|aborted|function|\[object/i;
    const surfaces: Array<[string, (f: unknown) => string]> = [
      ...Object.keys(CHAT_FAILURES).map((k): [string, (f: unknown) => string] => [k, (f) => chatErrorTH(f, k as keyof typeof CHAT_FAILURES)]),
      ["voice", (f) => voiceErrorText(f)],
    ];
    const failures: unknown[] = [
      new HttpError(500, "Internal Server Error (HTTP 500)"),
      new HttpError(500, "boom", "some_new_code"),
      new HttpError(404, "HTTP 404 on /api/v2/ai/kb/articles/x"),
      new Error("HTTP 500"),
      new TypeError("Failed to fetch"),
      new DOMException("The operation was aborted.", "AbortError"),
      new VoiceError(500, "boom"),
      new VoiceError(500, "constructor"),
      new VoiceError(500, "toString"),
      { code: "constructor" },
      { code: "__proto__" },
      "boom",
      null,
      undefined,
    ];
    const bad: string[] = [];
    for (const [surface, show] of surfaces)
      for (const f of failures) {
        const text = show(f);
        if (!(typeof text === "string" && thaiWithStep(text) && !server.test(text))) bad.push(`${surface} ${String(f)} -> ${String(text)}`);
      }
    for (const [surface, [th, en]] of Object.entries(CHAT_FAILURES))
      if (!thaiWithStep(th) || !englishWithStep(en)) bad.push(`${surface} fallback: ${th} / ${en}`);
    // Every known voice code, not only the unknown ones, names a next step (AU1 R3: local_models_disabled, unsupported_audio).
    for (const code of Object.keys(VOICE_ERRORS_TH)) {
      const text = voiceErrorText(new VoiceError(500, code));
      if (!thaiWithStep(text)) bad.push(`voice ${code} -> ${text}`);
    }
    // Every component that renders inside the chat panel maps a failure instead of reading its text.
    for (const file of ["components/ai/AiChat.tsx", "components/ai/ApprovalCard.tsx"]) {
      const src = readFileSync(new URL(`../${file}`, import.meta.url), "utf8");
      src.split("\n").forEach((line, i) => {
        if (/(err|error)\??\.message\b/i.test(line) && !line.includes("console.")) bad.push(`${file}:${i + 1} ${line.trim()}`);
      });
    }
    expect(bad).toEqual([]);
  });
});
