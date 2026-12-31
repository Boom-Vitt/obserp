import { onlineManager } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import { act } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { HospitalDeskPage } from "../routes/commercial/HospitalDeskPage";
import { fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const endpoint = "/api/v2/commercial/clinic";
const first = {
  queue_ref: "hidden-ref-a", scheduled_at: "2026-12-17T03:25:00Z", destination: "Desk A",
  status: "booked", patient_name: "private patient",
};
const second = { ...first, queue_ref: "hidden-ref-b", destination: "Desk B", scheduled_at: "2026-12-17T04:25:00Z" };
const list = { items: [first, second] };

async function mount(locale: string, role = "pos_clinic_desk", ready = true) {
  const now = vi.spyOn(Date, "now").mockReturnValue(Date.parse("2026-12-17T16:59:59Z"));
  const replies: Array<(response: Response) => void> = [];
  vi.stubGlobal("window", { location: new URL("http://localhost/clinic") });
  vi.stubGlobal("self", window);
  vi.stubGlobal("scrollTo", vi.fn());
  const root = createRootRoute();
  const route = createRoute({ getParentRoute: () => root, path: "/clinic", component: HospitalDeskPage });
  const router = createRouter({
    isServer: false, routeTree: root.addChildren([route]), history: createMemoryHistory({ initialEntries: ["/clinic"] }),
  });
  await router.load();
  const ui = await mountAiPage(
    <AuthContext.Provider value={{
      ready, status: ready ? "authenticated" : "checking", landing: false, clearLanding() {}, signOut: async () => {},
      session: { authenticated: true, roles: [role], hospital: true, permissions: ["clinic:access"] },
    }}><RouterProvider router={router} /></AuthContext.Provider>,
    () => new Promise<Response>(resolve => replies.push(resolve)),
    () => window.localStorage.setItem("obserp:locale", locale),
  );
  const nodes = (tag: string) => elements(ui.container).filter(el => el.nodeName === tag);
  const message = (role: string) => elements(ui.container).find(el => el.getAttribute("role") === role)?.textContent;
  const reply = async (body: unknown, status = 200) => {
    await act(async () => replies.shift()!(json(body, status)));
    await settle();
    expect(ui.container.textContent).not.toMatch(/hidden-ref|private patient|raw failure/);
  };
  const refresh = nodes("BUTTON")[0];
  const follow = async () => {
    const currentTarget = nodes("A")[0];
    await fire(currentTarget, "onClick", { currentTarget, button: 0, preventDefault() {} });
  };
  const requests = () => ui.fetcher.mock.calls.map(([url, init]) => [init?.method ?? "GET", url]);
  return { ...ui, now, nodes, message, reply, refresh, requests, router, follow };
}

afterEach(async () => {
  await act(async () => onlineManager.setOnline(true));
  await settle();
});

describe("Reception queue", () => {
  it.each(["th", "en"])("reports only successful local reads, including unchanged rows across Bangkok midnight (%s)", async locale => {
    const th = locale === "th";
    const ui = await mount(locale);
    const status = () => ui.message("status");
    expect(status()).toContain(th ? "กำลังโหลดคิว" : "Loading queue");
    expect(ui.client.getQueryCache().find({ queryKey: ["hospital-desk"], exact: false })?.options)
      .toMatchObject({ refetchInterval: 30_000, refetchOnWindowFocus: true, retry: false, gcTime: 0 });
    expect(ui.refresh.hasAttribute("disabled")).toBe(true);
    await ui.reply(list);
    expect(ui.container.textContent).toContain(th ? "กะปัจจุบันที่สาขาที่ได้รับมอบหมาย" : "current shift at the assigned site");
    expect(status()).toContain(th ? "อ่านสำเร็จล่าสุด" : "Last successful read");
    expect(status()).toContain(th ? "17 ธ.ค. 2569" : "17 Dec 2026");
    expect(status()).toContain("23:59:59");
    expect(status()).toContain(th ? "กรุงเทพฯ" : "Bangkok");
    await ui.click(ui.refresh);
    expect(status()).toContain(th ? "กำลังรีเฟรช" : "Refreshing");
    expect(ui.refresh.hasAttribute("disabled")).toBe(true);
    ui.now.mockReturnValue(Date.parse("2026-12-17T17:00:01Z"));
    await ui.reply(list);
    expect(status()).toContain(th ? "รีเฟรชสำเร็จ" : "Refresh complete");
    expect(status()).toContain(th ? "18 ธ.ค. 2569" : "18 Dec 2026");
    expect(status()).toContain("00:00:01");
    expect(ui.nodes("DL").map(el => el.textContent)).toEqual([
      expect.stringContaining("10:25"), expect.stringContaining("11:25"),
    ]);
    await ui.click(ui.refresh);
    ui.now.mockReturnValue(Date.parse("2026-12-17T17:00:30Z"));
    await ui.reply({ message: "raw failure" }, 500);
    expect(ui.message("alert")).toContain(th ? "ไม่สำเร็จ" : "Failed");
    expect(status()).toContain("00:00:01");
    expect(ui.container.textContent).not.toMatch(/00:00:30|Refresh complete|รีเฟรชสำเร็จ|Desk A/);
    await ui.click(ui.refresh);
    expect(status()).toContain(th ? "กำลังรีเฟรช" : "Refreshing");
    await ui.reply({ items: [] });
    expect(ui.message("alert")).toBeUndefined();
    expect(status()).toContain("00:00:30");
    expect(ui.container.textContent).toContain(th ? "ไม่มีรายการในคิว" : "No queue entries");
    expect(ui.requests()).toEqual(Array(4).fill(["GET", endpoint]));
  });

  it.each(["th", "en"])("opens the numbered link once, refreshes the same entry, switches and returns (%s)", async locale => {
    const th = locale === "th";
    const ui = await mount(locale, "admin");
    await ui.reply(list);
    const links = () => ui.nodes("A");
    expect(links().map(a => a.textContent)).toEqual(th ? ["1 เปิดคิว", "2 เปิดคิว"] : ["1 Open entry", "2 Open entry"]);
    expect(links()[0].getAttribute("href")).toBe("/clinic?queue_ref=hidden-ref-a");
    expect(ui.container.textContent).toContain(th ? "คิววันนี้ตามเวลากรุงเทพฯ" : "today’s queue in Bangkok time");
    expect(ui.container.textContent).toContain(th ? "ดูได้อย่างเดียว" : "Read-only");
    await ui.follow();
    expect(ui.container.textContent).not.toMatch(/23:59:59|Desk B/);
    await ui.reply({ item: first });
    expect(ui.container.textContent).toContain(th ? "รายละเอียดคิว" : "Queue entry");
    expect(ui.nodes("DT")).toHaveLength(3);
    expect(links().map(a => a.textContent)).toEqual([th ? "กลับไปยังคิว" : "Back to queue"]);
    await ui.click(ui.refresh);
    await ui.reply({ item: first });
    expect(ui.message("status")).toContain(th ? "รีเฟรชสำเร็จ" : "Refresh complete");
    await act(async () => { await ui.router.navigate({ href: "/clinic?queue_ref=hidden-ref-b" }); });
    await settle();
    expect(ui.container.textContent).not.toMatch(/Desk A|Refresh complete|รีเฟรชสำเร็จ/);
    await ui.reply({ item: second });
    expect(ui.container.textContent).toContain("Desk B");
    expect(ui.message("status")).not.toMatch(/Refresh complete|รีเฟรชสำเร็จ/);
    await ui.follow();
    await ui.reply(list);
    expect(links()).toHaveLength(2);
    expect(ui.requests()).toEqual(["", "/queue/hidden-ref-a", "/queue/hidden-ref-a", "/queue/hidden-ref-b", ""]
      .map(path => ["GET", endpoint + path]));
  });

  it.each([["nurse", true], ["owner", false]] as const)("does not read or enable refresh for %s when gated", async (role, ready) => {
    const ui = await mount("en", role, ready);
    expect(ui.refresh.hasAttribute("disabled")).toBe(true);
    if (ready) expect(ui.message("alert")).toContain("No access");
    expect(ui.container.textContent).not.toMatch(/Last successful read|Refresh complete|current shift|today’s queue/);
    expect(ui.requests()).toEqual([]);
  });

  it("does not mark a paused refresh as complete or expose denied data", async () => {
    const ui = await mount("en");
    await ui.reply(list);
    onlineManager.setOnline(false);
    await ui.click(ui.refresh);
    expect(ui.message("status")).toContain("paused");
    expect(ui.message("status")).not.toMatch(/Refresh complete|Refreshing/);
    expect(ui.requests()).toEqual([["GET", endpoint]]);
    await act(async () => onlineManager.setOnline(true));
    await settle();
    await ui.reply({ message: "raw failure" }, 403);
    expect(ui.message("alert")).toContain("active desk shift");
    expect(ui.container.textContent).not.toMatch(/Desk A|Refresh complete/);
  });

  it("keeps an unavailable entry private and does not carry a refresh receipt back to a new list read", async () => {
    const ui = await mount("en", "owner");
    await ui.reply(list);
    await ui.click(ui.refresh);
    await ui.reply(list);
    expect(ui.message("status")).toContain("Refresh complete");
    await ui.follow();
    await ui.reply({ message: "raw failure" }, 404);
    expect(ui.message("alert")).toContain("This queue entry is unavailable");
    expect(ui.container.textContent).not.toMatch(/Last successful read|Desk A/);
    await ui.follow();
    await ui.reply({ items: [] });
    expect(ui.message("status")).not.toContain("Refresh complete");
    expect(ui.container.textContent).not.toContain("shift");
    expect(ui.requests()).toHaveLength(4);
  });

  it("does not infer shift requirements after a staff denial", async () => {
    const ui = await mount("en", "admin");
    await ui.reply({ message: "raw failure" }, 403);
    expect(ui.message("alert")).toContain("cannot view");
    expect(ui.container.textContent).not.toMatch(/shift|Last successful read|Refresh complete/);
    expect(ui.requests()).toEqual([["GET", endpoint]]);
  });
});
