import { expect, it } from "vitest";
import { ExpensesWaiting, waitedFor } from "../routes/finance/ExpensesWaiting";
import { elements, json, mountAiPage } from "./mountAiPage";

it("counts whole minutes, hours and days", () => {
  const now = Date.parse("2026-12-20T12:00:00Z");
  const ago = (minutes: number, th = false) => waitedFor(new Date(now - minutes * 60_000).toISOString(), th, now);
  expect([ago(0), ago(1), ago(59), ago(60), ago(47 * 60 + 59), ago(48 * 60), ago(-5)])
    .toEqual(["0 minutes", "1 minute", "59 minutes", "1 hour", "47 hours", "2 days", "0 minutes"]);
  expect(ago(3 * 1440, true)).toBe("3 วัน");
});

it("lists who holds each waiting claim in the server's order, and nothing when none wait", async () => {
  const item = (claim_no: string, approver: string) => ({ id: claim_no, claim_no, category: "food", claimant: "Mali", approver, submitted_at: "2026-12-01T00:00:00Z" });
  const ui = await mountAiPage(<ExpensesWaiting />, () => json({ items: [item("EXP-1", "Somchai"), item("EXP-2", "")], more: false }),
    () => localStorage.setItem("obserp:locale", "en"));
  const links = elements(ui.container).filter((e) => e.tagName === "A");
  expect(links.map((a) => a.getAttribute("href"))).toEqual(["/expenses/EXP-1", "/expenses/EXP-2"]);
  expect(links[0].textContent).toMatch(/days waiting · with Somchai/);
  expect(links[1].textContent).toContain("no approver");
  const none = await mountAiPage(<ExpensesWaiting />, () => json({ items: [], more: false }));
  expect(none.find("expenses-waiting")).toBeNull();
});
