import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import { BulkForgetCard } from "../components/ai/AiChat";
import { byTestId, FakeDocument, fire } from "./fakeDom";

// Item 271 ME04, ME12: a bulk forget list ends in one confirm and a cancel; the server decides, the card shows its answer.
let doc: FakeDocument;
let createRoot: typeof import("react-dom/client").createRoot;
let sent: unknown[] = [];
let reply: { status: number; body: unknown };

beforeAll(async () => {
  doc = new FakeDocument();
  const win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, { document: doc, HTMLIFrameElement: class {} });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    sent.push({ url, body: JSON.parse(String(init.body)) });
    return new Response(JSON.stringify(reply.body), { status: reply.status, headers: { "Content-Type": "application/json" } });
  });
  ({ createRoot } = await import("react-dom/client"));
});

afterAll(() => vi.unstubAllGlobals());

async function mount() {
  const view = doc.createElement("div");
  doc.body.appendChild(view);
  const root = createRoot(view as unknown as HTMLElement);
  await act(async () =>
    root.render(
      <QueryClientProvider client={new QueryClient()}>
        <BulkForgetCard forget={{ token: "tok", items: ["ก", "ข", "ค"], conversation_id: "c1" }} tx={(th) => th} />
      </QueryClientProvider>,
    ),
  );
  return view;
}

describe("bulk forget card", () => {
  const rows = [
    { name: "confirm", button: "erp-forget-yes", confirm: true, status: 200, body: { ok: true, deleted: 3, reply: "ลบความจำแล้ว 3 รายการ" }, shows: "ลบความจำแล้ว 3 รายการ" },
    { name: "cancel", button: "erp-forget-no", confirm: false, status: 200, body: { ok: true, deleted: 0, reply: "ยกเลิกแล้ว ไม่ได้ลบความจำใด" }, shows: "ยกเลิกแล้ว ไม่ได้ลบความจำใด" },
    { name: "used or voided", button: "erp-forget-yes", confirm: true, status: 404, body: { error: "forget_confirm_expired", deleted: 0 }, shows: "ปุ่มนี้ใช้ไม่ได้แล้ว ไม่ได้ลบความจำใด" },
    { name: "server failure after the delete may have run", button: "erp-forget-yes", confirm: true, status: 500, body: { error: "internal" }, shows: "ไม่ทราบผล ลองเปิดรายการความจำเพื่อตรวจดู" },
  ];
  for (const row of rows)
    it(`${row.name}: sends one decision for this conversation and shows the server's answer`, async () => {
      sent = [];
      reply = { status: row.status, body: row.body };
      const view = await mount();
      expect(byTestId(view, "erp-forget-yes")!.textContent).toContain("ยืนยันลบ 3 รายการ");
      expect(byTestId(view, "erp-forget-no")!.textContent).toBe("ยกเลิก");
      await fire(byTestId(view, row.button)!, "onClick");
      expect(sent).toEqual([{ url: "/api/v2/ai/memories/forget", body: { token: "tok", conversation_id: "c1", confirm: row.confirm } }]);
      expect(byTestId(view, "erp-forget-result")!.textContent).toBe(row.shows);
      expect(byTestId(view, "erp-forget-yes")).toBeNull(); // the button works once
    });
});
