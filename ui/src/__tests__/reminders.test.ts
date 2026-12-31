import { describe, expect, it } from "vitest";
import { formatApprovalSentence } from "../components/ai/ApprovalCard";
import { newlyFired, type Reminder } from "../lib/reminders";

describe("chat reminders", () => {
  it("the confirmation card says exactly what will happen, in Bangkok time", () => {
    const apr = { action_type: "create_reminder", proposed_by: "u1", rationale: "เตือน: x", payload: { text: "ส่งรายงานให้บัญชี", remind_at: "2026-12-08T02:00:00Z" } };
    const line = formatApprovalSentence(apr, "th", "u1");
    expect(line).toContain("ให้คุณ");
    expect(line).toContain("“ส่งรายงานให้บัญชี”");
    expect(line).toContain("8 ธ.ค.");
    expect(line).toContain("09:00");
  });

  it("alerts each fired reminder once, late ones included, and nothing else", () => {
    const now = Date.parse("2026-12-08T03:00:00Z");
    const r = (id: string, status: Reminder["status"], sent_at: string | null): Reminder => ({ id, text: id, remind_at: "2026-12-08T09:00:00+07:00", status, sent_at });
    const items = [
      r("on-time", "sent", "2026-12-08T02:00:00Z"),
      r("late", "missed", "2026-12-08T02:30:00Z"),
      r("old", "sent", "2026-11-01T02:00:00Z"),
      r("waiting", "pending", null),
      r("off", "cancelled", null),
      r("seen", "sent", "2026-12-08T02:00:00Z"),
    ];
    expect(newlyFired(items, new Set(["seen"]), now).map((x) => x.id)).toEqual(["on-time", "late"]);
  });
});
