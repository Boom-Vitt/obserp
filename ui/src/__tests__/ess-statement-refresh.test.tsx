import { act } from "react";
import { expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { ChatReceipt } from "../components/ai/ChatReceipt";
import SelfServicePage from "../routes/self-service";
import { fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async original => ({
  ...await original<typeof import("@tanstack/react-router")>(),
  Link: ({ children, to }: { children: string; to: string }) => <a href={to}>{children}</a>,
}));

const session = { authenticated: true, org_id: "demo", user_id: "staff", session_id: "session", role: "member",
  permissions: ["leave:access", "leave:create", "expenses:access", "expenses:create", "assistant:access"] };
const receipt = <ChatReceipt scan={{
  id: "scan", mode: "accounting", raw_text: "Synthetic receipt", fields: { date: "2026-12-01", totalSatang: 13000 },
  warnings: [], model: "", engine: "", filename: "receipt.png", width: 1, height: 1, mime: "image/png",
  raster_sha256: "", text_sha256: "", created_at: "2026-12-01", duration_ms: 1,
}}>{() => null}</ChatReceipt>;

it.each(["page", "chat", "receipt"])("discards both statements after a denied %s refresh until a fresh read succeeds", async source => {
  let status = 200;
  let denyApprover = false;
  let sends = 0;
  const ui = await mountAiPage(
    <AuthContext.Provider value={{ status: "authenticated", ready: true, landing: false, clearLanding() {}, signOut: async () => {}, session }}>
      <SelfServicePage />
      <SelfServicePage chatTask="requests" />
      {source === "receipt" && receipt}
    </AuthContext.Provider>,
    (url, init) => {
      if (url.endsWith("/expenses/approver")) return denyApprover ? json({ error: "forbidden" }, 403) : json({ assigned: true, name: "Manager" });
      if (url.endsWith("/ess/requests") && init?.method === "POST") {
        sends++;
        return json({}, 502);
      }
      expect(url).toBe("/api/v2/erp/ess/me");
      expect(init?.method ?? "GET").toBe("GET");
      if (status === 0) throw Error("Offline");
      if (status === 403) return json({ error: "forbidden", message: "private response" }, status);
      return json({ expense_reviews: [], requests: [{ kind: "expense", id: "bill", claim_no: "EXP-PRIVATE", date: "2026-12-19", amount_satang: 12345, status: "PENDING" }],
        payslips: [{ period: "2026-12", gross_satang: 987600, net_pay_satang: 987600, deductions: [] }] });
    }, () => localStorage.setItem("obserp:locale", "en"));
  const screen = () => ui.container.textContent;
  const form = () => elements(ui.container).find(e => e.tagName === "FORM");
  expect(screen().match(/EXP-PRIVATE/g)).toHaveLength(2);
  expect(screen()).toContain("9,876");
  expect(form()).toBeTruthy();
  const filter = source === "page" ? { queryKey: ["ess", "me"], exact: true } : { queryKey: ["ess", "me", "chat"] };
  const refresh = async () => {
    await act(async () => { await ui.client.refetchQueries(filter); });
    await settle();
  };
  if (source === "receipt") {
    await ui.click("chat-receipt-review");
    await fire(ui.get("chat-receipt-confirm"), "onChange", { target: { checked: true } });
    await ui.click("chat-receipt-send");
    expect(sends).toBe(1);
    denyApprover = true;
    await ui.click("chat-receipt-recheck");
    expect(screen()).toContain("9,876");
    denyApprover = false;
  }
  for (status of [403, 0]) {
    if (source === "receipt") {
      await ui.click("chat-receipt-recheck");
      await settle();
      expect(ui.find("chat-receipt-recheck")).not.toBeNull();
    } else await refresh();
    expect(screen()).not.toMatch(/EXP-PRIVATE|9,876|private response/);
    expect(form()).toBeUndefined();
    expect(JSON.stringify(ui.client.getQueriesData({ queryKey: ["ess", "me"] }))).not.toMatch(/EXP-PRIVATE|987600/);
  }
  status = 200;
  const retry = () => elements(ui.container).find(e => e.tagName === "BUTTON" && e.textContent === "Try again")!;
  await ui.click(retry());
  await settle();
  await ui.click(retry());
  await settle();
  expect(screen().match(/EXP-PRIVATE/g)).toHaveLength(2);
  expect(form()).toBeTruthy();
  if (source === "receipt") {
    expect(ui.find("chat-receipt-recheck")).not.toBeNull();
    expect(sends).toBe(1);
  }
});

it.each(["reviewed", "reading", "sending", "posted"])("discards receipt data after a denied statement during %s", async phase => {
  let answer = "ok";
  let finish!: (r: Response) => void;
  let posts = 0;
  const statement = () => json({
    expense_reviews: [{ date: "2026-12-01", amount_satang: 13000, reviewed: "f".repeat(64) }],
    requests: [{ kind: "expense", id: "old", claim_no: "OLD-CLAIM", vendor: "Old seller", date: "2026-12-01", amount_satang: 13000, status: "PENDING" }],
    payslips: [{ period: "2026-12", gross_satang: 987600, net_pay_satang: 987600, deductions: [] }],
  });
  const ui = await mountAiPage(
    <AuthContext.Provider value={{ status: "authenticated", ready: true, landing: false, clearLanding() {}, signOut: async () => {}, session }}>
      <SelfServicePage chatTask={phase === "reviewed" ? undefined : "requests"} />
      {receipt}
    </AuthContext.Provider>, (url, init) => {
      if (url.endsWith("/expenses/approver")) return json({ assigned: true, name: "Private manager" });
      if (init?.method === "POST") {
        posts++;
        return new Promise<Response>(resolve => { finish = resolve; });
      }
      expect(url).toBe("/api/v2/erp/ess/me");
      if (answer === "late") return new Promise<Response>(resolve => { finish = resolve; });
      if (answer === "denied") return json({ error: "forbidden" }, 403);
      return statement();
    }, () => localStorage.setItem("obserp:locale", "en"));
  const card = () => ui.get("chat-receipt").textContent;
  await fire(ui.get("chat-receipt-vendor"), "onChange", { target: { value: "My draft" } });
  if (phase === "reading") answer = "late";
  await ui.click("chat-receipt-review");
  if (phase !== "reading") {
    expect(card()).toContain("Private manager");
    expect(card()).toContain("Old seller");
    expect(card()).not.toContain("9,876");
    for (const id of ["confirm", "separate"]) await fire(ui.get("chat-receipt-" + id), "onChange", { target: { checked: true } });
    if (phase === "sending") answer = "late";
    if (phase === "sending" || phase === "posted") await ui.click("chat-receipt-send");
  }
  answer = "denied";
  await act(async () => { await ui.client.refetchQueries({ queryKey: ["ess", "me"] }); });
  await settle();
  expect(card()).not.toMatch(/Private manager|Old seller|OLD-CLAIM|9,876/);
  if (phase === "posted") {
    expect(posts).toBe(1);
    expect(ui.find("chat-receipt-send")).toBeNull();
    await act(async () => finish(json({}, 502)));
    await settle();
    expect(ui.find("chat-receipt-recheck")).not.toBeNull();
    expect(posts).toBe(1);
    return;
  }
  if (phase !== "reviewed") {
    await act(async () => finish(statement()));
    await settle();
  }
  expect(card()).not.toMatch(/Private manager|Old seller|OLD-CLAIM|9,876/);
  expect(posts).toBe(0);
  expect(ui.find("chat-receipt-send")).toBeNull();
  expect((ui.get("chat-receipt-vendor") as unknown as HTMLInputElement).defaultValue).toBe("My draft");
  answer = "ok";
  await ui.click("chat-receipt-review");
  expect(card()).toContain("Old seller");
  expect(ui.get("chat-receipt-send").hasAttribute("disabled")).toBe(true);
});
