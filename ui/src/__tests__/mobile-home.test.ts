import { describe, expect, it } from "vitest";
import { aiHomeView, type AIHomeStatus } from "../lib/aiHome";
import { maskedBaht, needsBranchPicker, thaiDay } from "../lib/mobileHome";

const status: AIHomeStatus = {
  org_id: "o",
  security: { local_only: true, egress: "local", audit_log: true },
  edge: { this_device: "desktop", linked_devices: 2 },
  engine: { provider: "mlx", model: "Qwen3.8-27B-4bit", ready: true, warm: true, last_answer_ms: 1234 },
  data_factory: { documents: 12, chunks: 340, graph_links: 7, last_ingest_at: "2026-12-05T02:30:00Z" },
  ocr_pending: 3,
};

describe("Local AI Home", () => {
  it("states each live status in Thai, straight from the kernel figures", () => {
    const v = aiHomeView(status);
    expect(v.security).toEqual([
      { label: "AI ประมวลผลที่", value: "เครื่องนี้", ok: true },
      { label: "กันข้อมูลออกนอกเครื่อง", value: "เปิด", ok: true },
      { label: "บันทึกการใช้งาน (audit log)", value: "เปิด", ok: true },
    ]);
    expect(v.localOnly).toBe(true);
    expect(v.layers.map((l) => l.detail)).toEqual([
      "เครื่องนี้ (เดสก์ท็อป) · อุปกรณ์เชื่อมต่อ 2",
      "MLX · Qwen3.8-27B-4bit · พร้อมใช้งาน (อุ่นเครื่องแล้ว) · ตอบล่าสุด 1.2 วินาที",
      "เอกสาร 12 · ชิ้นข้อมูล 340 · ลิงก์กราฟ 7 · นำเข้าล่าสุด 5 ธ.ค. 2569 09:30",
    ]);
  });

  it("never claims local-only or a figure the kernel did not report", () => {
    const v = aiHomeView({
      ...status,
      security: { local_only: false, egress: "remote_blocked", audit_log: false },
      edge: { this_device: "phone", linked_devices: null },
      engine: { provider: "", model: "", ready: false, warm: false, last_answer_ms: null },
      data_factory: null,
      ocr_pending: null,
    });
    expect(v.localOnly).toBe(false);
    expect(v.security.map((s) => [s.value, s.ok])).toEqual([["ไม่พร้อม", false], ["บล็อกปลายทางภายนอก", false], ["ปิด", false]]);
    expect(v.layers.map((l) => l.detail)).toEqual(["เครื่องนี้ (มือถือ)", "ยังไม่พร้อม", "ยังอ่านสถานะไม่ได้"]);
    // A kernel that leaves the device count out shows no count either, never "undefined".
    expect(aiHomeView({ ...status, edge: { this_device: "desktop" } }).layers[0].detail).toBe("เครื่องนี้ (เดสก์ท็อป)");
    expect(aiHomeView({ ...status, security: { local_only: false, egress: "remote_blocked", audit_log: true } }).security[0]).toEqual(
      { label: "AI ประมวลผลที่", value: "ปลายทางภายนอก (ถูกบล็อก)", ok: false },
    );
    expect(aiHomeView({ ...status, security: { local_only: true, egress: "linked_mac", audit_log: true } }).security[0].value).toBe(
      "Mac ขององค์กร (เชื่อมแล้ว)",
    );
  });

});

describe("phone helpers", () => {
  it("masks amounts until revealed, without the value in the masked text", () => {
    expect(maskedBaht(192_045_000, false)).toBe("฿•••••");
    expect(maskedBaht(192_045_000, true)).toBe("฿1,920,450.00");
  });
  it("formats the Thai Buddhist-era date line", () => {
    expect(thaiDay("2026-11-24")).toBe("วันอังคารที่ 24 พ.ย. 2569");
  });
  it("asks only companies with more than one branch that the user did not remember", () => {
    const sites = [{ selectable: true }, { selectable: true }, { selectable: false }];
    expect(needsBranchPicker(sites, false, false)).toBe(true);
    expect(needsBranchPicker(sites, true, false)).toBe(false);
    expect(needsBranchPicker(sites, false, true)).toBe(false);
    expect(needsBranchPicker([{ selectable: true }, { selectable: false }], false, false)).toBe(false);
  });
});
