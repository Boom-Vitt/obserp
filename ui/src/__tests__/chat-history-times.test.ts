import { expect, it } from "vitest";
import { historyListQuery, upsertHistoryEntry, type ChatHistoryEntry } from "../components/ai/chatHistory";

const row: ChatHistoryEntry = {
  key: "erp:a", source: "erp", id: "a", title: "Saved", updated_at: "2026-12-18T03:01:00Z",
};

it("keeps the last server activity and manual title through streaming, old receipts and refreshes", () => {
  for (const updated_at of ["", "invalid", "2026-12-18T03:00:00Z"]) {
    const stale = { ...row, title: "First question", updated_at };
    expect(upsertHistoryEntry([row], stale)[0]).toEqual(row);
    expect(upsertHistoryEntry([row], stale, false)[0]).toEqual(row);
    expect(historyListQuery(true).structuralSharing([row], [stale])[0].updated_at).toBe(row.updated_at);
  }
  const later = { ...row, updated_at: "2026-12-18T03:02:00Z" };
  expect(upsertHistoryEntry([row], later)[0]).toEqual(later);
  expect(upsertHistoryEntry(undefined, later)).toEqual([later]);
  expect(historyListQuery(true).structuralSharing([row], [])).toEqual([]);
});
