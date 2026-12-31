import { readFileSync } from "node:fs";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ErpMessageBubble } from "../components/ai/AiChat";
import { createMemory, formatAgentToolLabel, updateMemory, warmChatModel, type ToolEventPayload } from "../components/ai/streamClient";
import { fetchJSON } from "../lib/api";
import { LOW_MEMORY_TH, readsAsReceipt, voiceErrorText, VoiceError } from "../lib/kbAssistant";

const th = (thai: string) => thai;
const send = { send: () => {}, pending: false, error: null };

afterEach(() => vi.unstubAllGlobals());

describe("a receipt read in ถาม AI goes to the OCR review queue", () => {
  // What the chat read from rw-receipt-a.png in the 2026-12-06 real-window pass.
  const receipt = "ใบเสร็จรับเงินจาก ร้านมะลิ (MALI MARKET) ยอดรวมทั้งสิ้น 128.50 บาท";
  const render = (content: string, opts: { image?: boolean; live?: boolean } = {}) =>
    renderToStaticMarkup(
      <ErpMessageBubble
        msg={{ id: "a1", role: "assistant", content, image: opts.image === false ? undefined : "data:image/png;base64,AA" }}
        tx={th}
        th
        live={opts.live ?? false}
        ocr={opts.image === false ? undefined : send}
      />,
    );

  it("ends the answer with one Thai button to the review queue", () => {
    const html = render(receipt);
    expect(html.match(/data-testid="erp-ocr-handoff"/g)).toHaveLength(1);
    expect(html).toContain("ส่งเข้าคิวตรวจใบเสร็จ");
  });

  it("shows no button for a non-receipt image, a text question, or while the answer streams", () => {
    expect(render("ภาพนี้เป็นแผนผังห้องประชุมชั้น 2")).not.toContain("erp-ocr-handoff");
    expect(render(receipt, { image: false })).not.toContain("erp-ocr-handoff");
    expect(render(receipt, { live: true })).not.toContain("erp-ocr-handoff");
  });

  it("names the attached image as the source, and claims ERP data only after a tool read it", () => {
    const chips = (html: string) => [...html.matchAll(/data-testid="erp-msg-source">(?:<svg.*?<\/svg>)? ?([^<]*)/g)].map((m) => m[1].trim());
    expect(chips(render(receipt))).toEqual(["จากรูปที่แนบมา"]);
    expect(chips(render("สวัสดีครับ", { image: false }))).toEqual([]);
    const withTools = (tool_events: ToolEventPayload[]) =>
      chips(renderToStaticMarkup(<ErpMessageBubble msg={{ id: "a2", role: "assistant", content: "คำตอบ", tool_events }} tx={th} th live={false} />));
    expect(withTools([{ name: "get_finance_overview", status: "done" }])).toEqual(["จากข้อมูล ERP ตามสิทธิ์ของคุณ"]);
    // Thinking reads no ERP data, and a read that failed showed nothing.
    expect(withTools([{ name: "think", status: "done" }])).toEqual([]);
    expect(withTools([{ name: "get_finance_overview", status: "error" }])).toEqual([]);
  });

  it("gives every tool the server offers a Thai chip label", () => {
    const go = readFileSync(new URL("../../../obserp/cmd/obserpd/ai_tools.go", import.meta.url), "utf8");
    const names = [...go.matchAll(/Name:\s+"([a-z_]+)",\s*\n\s*Description:/g)].map((m) => m[1]);
    expect(names).toContain("get_hospital_overview");
    for (const name of names) expect(formatAgentToolLabel(name, true), name).toMatch(/[ก-๙]/);
  });

  it("recognises Thai and English receipts and invoices", () => {
    for (const text of ["ใบกำกับภาษีเลขที่ 12", "Total 128.50 THB", "invoice INV-1", "ยอดรวม 500 บาท"]) expect(readsAsReceipt(text)).toBe(true);
    expect(readsAsReceipt("แผนผังห้องประชุม")).toBe(false);
  });
});

describe("a spoken expense answer reads in plain Thai", () => {
  it("shows a retried step as one chip, and no status code or Maker-Checker", () => {
    // What ถาม AI answered after a spoken expense in the 2026-12-07 post-install pass (j-spoken-expense-sent.png).
    const content =
      "ได้ส่งใบเบิกค่าเดินทาง 350.00 บาท สำหรับวันที่ 12 กุมภาพันธ์ เข้าคิวตรวจแล้ว ระบบจัดสถานะเป็น รออนุมัติ (PENDING_APPROVAL) และต้องผ่านกระบวนการตรวจสอบ Maker-Checker ก่อนจึงจะตัดยอดเข้าบัญชีได้ครับ";
    const tool_events: ToolEventPayload[] = [
      { name: "propose_erp_action", status: "error" },
      { name: "propose_erp_action", status: "done" },
    ];
    const html = renderToStaticMarkup(<ErpMessageBubble msg={{ id: "a3", role: "assistant", content, tool_events }} tx={th} th live={false} />);
    const text = html.replace(/<[^>]*>/g, "");
    expect(text.match(/เสนอรายการรอยืนยันก่อนบันทึก/g)).toHaveLength(1);
    expect(html).toContain('data-status="done"');
    expect(html).not.toContain('data-status="error"');
    expect(text).toContain("ระบบจัดสถานะเป็น รออนุมัติ และต้องผ่านกระบวนการตรวจสอบสองชั้น ก่อนจึงจะตัดยอดเข้าบัญชีได้ครับ");
    expect(text).not.toMatch(/PENDING|APPROVAL|Maker|Checker|[A-Z]{2,}_/i);
  });
});

describe("tool runs in an ERP answer", () => {
  it("sit in one collapsed row below the answer, one chip per tool", () => {
    const html = renderToStaticMarkup(
      <ErpMessageBubble
        msg={{
          id: "a2",
          role: "assistant",
          content: "ยอดขายเดือนนี้ 1,000 บาท",
          tool_events: [
            { name: "sales_summary", status: "done" },
            { name: "sales_summary", status: "done" },
            { name: "list_invoices", status: "done" },
          ],
        }}
        tx={th}
        th
        live={false}
      />,
    );
    expect(html).toContain("ใช้เครื่องมือ 3 ครั้ง");
    expect(html.match(/class="cl-citation-chip"/g)).toHaveLength(2);
    expect(html).not.toMatch(/<details[^>]* open/);
    expect(html.indexOf("ยอดขายเดือนนี้")).toBeLessThan(html.indexOf("erp-tools"));
  });
});

describe("a model load refused for memory shows one plain Thai line", () => {
  it("in the chat, without a status code", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response(JSON.stringify({ error: "insufficient_memory", message: LOW_MEMORY_TH }), { status: 503 })),
    );
    await expect(fetchJSON("/api/v2/ai/chat")).rejects.toThrow(new RegExp(`^${LOW_MEMORY_TH}$`));
  });

  it("while the chat warms the model on open, without surfacing the refusal", async () => {
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ error: "insufficient_memory", message: LOW_MEMORY_TH }), { status: 503 }));
    vi.stubGlobal("fetch", fetchMock);
    await expect(warmChatModel()).resolves.toBeUndefined();
    expect(fetchMock).toHaveBeenCalledWith("/api/v2/ai/chat/warm", expect.objectContaining({ method: "POST" }));
  });

  it("for a voice question", () => {
    expect(voiceErrorText(new VoiceError(503, "insufficient_memory"))).toBe(LOW_MEMORY_TH);
  });
});

// e-fix-speed: a refused memory save showed the bare code ("forbidden"); the server's Thai sentence is the line.
describe("a refused memory save shows the server's Thai line", () => {
  const refusal = "บัญชีนี้ยังไม่มีสิทธิ์บันทึกความจำ ติดต่อผู้ดูแลระบบ";
  it.each([
    ["create", () => createMemory("จำว่าใช้ร้านมะลิ")],
    ["update", () => updateMemory("m1", 1, "จำว่าใช้ร้านมะลิ")],
  ])("on %s", async (_, save) => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ error: "forbidden", message: refusal }), { status: 403 })));
    await expect(save()).rejects.toThrow(new RegExp(`^${refusal}$`));
  });
});

vi.mock("@tanstack/react-router", async (actual) => ({
  ...(await actual<typeof import("@tanstack/react-router")>()),
  Link: ({ to, children, ...rest }: { to: string; children: React.ReactNode }) => (
    <a href={to} {...rest}>
      {children}
    </a>
  ),
}));

describe("a chat expense the documents do not confirm", () => {
  it("shows the Thai message, each flagged field and a way to the scan screen", () => {
    const html = renderToStaticMarkup(
      <ErpMessageBubble
        msg={{
          id: "a3",
          role: "assistant",
          content: "ยังเบิกไม่ได้",
          review: {
            message: "ยอดหรือวันที่ของรายการเบิกนี้ตรวจกับเอกสารที่อ่านในแชตไม่ผ่าน",
            fields: { totalSatang: "ค่าที่โมเดลอ่านได้ไม่ตรงกับค่าที่อ่านจากข้อความบนเอกสาร", hn: "รูปแบบ HN" },
          },
        }}
        tx={th}
        th
        live={false}
      />,
    );
    expect(html).toContain('role="alert"');
    expect(html).toContain("ตรวจกับเอกสารที่อ่านในแชตไม่ผ่าน");
    expect(html).toContain("ยอดรวม: ค่าที่โมเดลอ่านได้ไม่ตรงกับค่าที่อ่านจากข้อความบนเอกสาร");
    expect(html).toContain("hn: รูปแบบ HN");
    expect(html).toMatch(/href="\/ocr"[^>]*>.*เปิดหน้าสแกนเอกสาร/);
  });
});

describe("a long chat whose early turns were summarised", () => {
  const render = (context_trimmed?: boolean) =>
    renderToStaticMarkup(<ErpMessageBubble msg={{ id: "a2", role: "assistant", content: "ตอบ", context_trimmed }} tx={th} th live={false} />);

  it("shows one quiet Thai line only when the server says turns were left out", () => {
    expect(render(true).match(/data-testid="erp-msg-context-trimmed"/g)).toHaveLength(1);
    expect(render(true)).toContain("บทสนทนาช่วงแรกถูกสรุปย่อไว้แล้ว");
    expect(render()).not.toContain("erp-msg-context-trimmed");
  });
});

it("labels partial ERP answers with a localized continuation cue", () => {
  const html = renderToStaticMarkup(<ErpMessageBubble msg={{ id: "a", role: "assistant", content: "ยังไม่ครบ", partial: true }} tx={th} th live={false} />);
  expect(html).toContain("ตอบต่อ");
});
