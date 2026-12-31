import { act, createElement, type ReactNode } from "react";
import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";
import AiChat from "../components/ai/AiChat";
import ExecutiveImpactPanel from "../components/feedback/ExecutiveImpactPanel";
import { MicroCsatBar } from "../components/feedback/MicroCsatBar";
import { PulseSurveyModal, PULSE_SESSION_KEY } from "../components/feedback/PulseSurveyModal";
import type { AiBot } from "../lib/aiBotsApi";
import { impactAccess, type FeedbackSummary, type SpeedReport } from "../lib/feedbackSpeedApi";
import { useWorkflowTimer } from "../lib/useWorkflowTimer";
import { ExecutiveHome } from "../routes/dashboard";
import { byTestId, FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light", toggleTheme: vi.fn() }) }));
vi.mock("../components/three/webgl", () => ({ supportsWebGL2: () => false }));
vi.mock("../components/DisplayModeProvider", () => ({
  useDisplayMode: () => ({ preferred: "2d", status: "ready", setMode: vi.fn() }),
}));
vi.mock("@tanstack/react-router", async (original) => ({
  ...(await original<typeof import("@tanstack/react-router")>()),
  Link: ({ to, children, ...rest }: { to?: string; children?: ReactNode } & Record<string, unknown>) =>
    createElement("a", { href: to, ...rest }, children),
  useRouterState: (opts?: { select?: (s: { location: { pathname: string } }) => unknown }) =>
    opts?.select ? opts.select({ location: { pathname: "/dashboard" } }) : "/dashboard",
  useNavigate: () => vi.fn(async () => {}),
  useSearch: () => ({}),
}));
// The fake DOM cannot measure SVG; the table carries the numbers the tests read.
vi.mock("recharts", () => {
  const box = (id: string) => ({ children }: { children?: ReactNode }) => createElement("div", { "data-testid": id }, children);
  const none = () => null;
  return {
    ResponsiveContainer: box("impact-chart"), BarChart: box("impact-barchart"), Bar: none, XAxis: none, YAxis: none,
    Tooltip: none, Legend: none, CartesianGrid: none,
  };
});

const EMOJI_RE = /[\u{1F300}-\u{1FAFF}\u{2600}-\u{27BF}]/u;

type Call = { url: string; method: string; body: Record<string, unknown> | null };
const calls = (fetcher: { mock: { calls: unknown[][] } }, path: string): Call[] =>
  fetcher.mock.calls
    .map(([url, init]) => ({
      url: String(url),
      method: (init as RequestInit | undefined)?.method ?? "GET",
      body: (init as RequestInit | undefined)?.body ? JSON.parse(String((init as RequestInit).body)) : null,
    }))
    .filter((c) => c.url.includes(path));

const speed = (over: Partial<SpeedReport> = {}): SpeedReport => ({
  days: 30,
  total_ai_tasks: 42,
  total_traditional_tasks: 18,
  min_samples_met: true,
  headline_speedup_x: 3.4,
  net_time_saved_hours: 12.5,
  first_pass_rate_pct: 88,
  click_reduction_pct: 61,
  workflows: [
    { workflow_key: "invoice_summary", label_th: "สรุปใบแจ้งหนี้", label_en: "Invoice summary", baseline_p50_sec: 300, baseline_source: "measured_traditional", baseline_samples: 12, ai_p50_sec: 60, ai_p90_sec: 95, ai_samples: 20, first_pass_rate_pct: 90, speedup_x: 5, net_hours_saved: 8 },
    { workflow_key: "po_create", label_th: "สร้างใบสั่งซื้อ", label_en: "Create PO", baseline_p50_sec: 240, baseline_source: "org_reported", baseline_samples: 0, ai_p50_sec: 90, ai_p90_sec: 140, ai_samples: 15, first_pass_rate_pct: 80, speedup_x: 2.7, net_hours_saved: 3.5 },
    { workflow_key: "stock_check", label_th: "เช็กสต็อก", label_en: "Stock check", baseline_p50_sec: 120, baseline_source: "industry_estimate", baseline_samples: 0, ai_p50_sec: 30, ai_p90_sec: 50, ai_samples: 7, first_pass_rate_pct: 95, speedup_x: 4, net_hours_saved: 1 },
  ],
  version_trend: [],
  ...over,
});

const summary = (over: Partial<FeedbackSummary> = {}): FeedbackSummary => ({
  csat_avg: 4.3,
  csat_count: 25,
  helpful_rate_pct: 91,
  helpful_count: 120,
  faster_pct: 76,
  reason_breakdown: [{ tag: "wrong_data", count: 5 }, { tag: "too_slow", count: 2 }],
  role_slices: [{ role: "accountant", csat_avg: 4.5, count: 5 }, { role: "hr_staff", csat_avg: 2, count: 2 }],
  backlog: [{ id: "b1", category: "wrong_data", route: "/ai", device: "mobile", summary: "ยอดขายรวมผิดเดือน", votes: 4, status: "open", linked_bot_version: null, created_at: "2026-12-01T00:00:00Z" }],
  resolved_count: 3,
  ...over,
});

const ok = () => json({ ok: true });

describe("G20 W2-C micro-CSAT", () => {
  it("thumbs-up posts helpful=true with no message text and shows a quiet confirmation", async () => {
    const onRated = vi.fn();
    const { get, find, click, fetcher, container } = await mountAiPage(
      <MicroCsatBar messageId="m1" botId="bot-main" isMobile onRated={onRated} />,
      ok,
    );
    expect(get("csat-up").getAttribute("aria-label")).toBeTruthy();
    await click("csat-up");
    const [post] = calls(fetcher, "/api/v2/ai/feedback");
    expect(post.method).toBe("POST");
    expect(post.body).toMatchObject({ message_id: "m1", bot_id: "bot-main", helpful: true, device: "mobile" });
    expect(typeof post.body?.route).toBe("string");
    expect(find("csat-thanks")).not.toBeNull();
    expect(find("csat-reasons")).toBeNull();
    expect(onRated).toHaveBeenCalledWith(true);
    expect(EMOJI_RE.test(container.textContent)).toBe(false);
  });

  it("thumbs-down opens six Thai reason chips and an optional correction for the Data Factory queue", async () => {
    const onRated = vi.fn();
    const { get, find, click, fetcher } = await mountAiPage(<MicroCsatBar messageId="m2" onRated={onRated} />, ok);
    await click("csat-down");
    expect(calls(fetcher, "/api/v2/ai/feedback")[0].body).toMatchObject({ message_id: "m2", helpful: false, device: "desktop" });
    expect(onRated).toHaveBeenCalledWith(false);
    const chips = elements(get("csat-reasons")).filter((el) => el.getAttribute("data-testid")?.startsWith("csat-reason-"));
    expect(chips.map((c) => c.textContent)).toEqual(["ข้อมูล/ตัวเลขผิด", "ช้าเกินไป", "หาข้อมูลไม่เจอ", "UI กดยาก", "ภาษาไทย", "สิทธิ์ไม่ครบ"]);
    await click("csat-reason-wrong_data");
    expect(get("csat-reason-wrong_data").getAttribute("aria-pressed")).toBe("true");
    const note = get("csat-correction");
    expect(note.getAttribute("placeholder")).toBe("คำตอบที่ถูกควรเป็น...");
    await fire(note, "onChange", { target: { value: "ยอดขายเดือนนี้ 420,000 บาท" } });
    await click("csat-submit");
    const detail = calls(fetcher, "/api/v2/ai/feedback")[1];
    expect(detail.body).toMatchObject({ message_id: "m2", helpful: false, reason_tag: "wrong_data", correction_note: "ยอดขายเดือนนี้ 420,000 บาท" });
    expect(find("csat-reasons")).toBeNull();
    expect(find("csat-thanks")).not.toBeNull();
  });

  it("stays quiet when the feedback API is not deployed yet (404)", async () => {
    const { find, click } = await mountAiPage(<MicroCsatBar messageId="m3" />, () => json({ message: "not found" }, 404));
    await click("csat-up");
    expect(find("csat-thanks")).not.toBeNull();
  });

  it("CSS keeps chat feedback blur-free with 44px touch targets", () => {
    const css = readFileSync(new URL("../styles/cream-ledger.css", import.meta.url), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
    const csatRules = Array.from(css.matchAll(/([^{}]+)\{([^{}]+)\}/g)).filter(([, sel]) => sel.includes(".cl-csat"));
    expect(csatRules.length).toBeGreaterThan(0);
    for (const [, , body] of csatRules) expect(body).not.toMatch(/backdrop-filter:\s*(?!none)/);
    expect(csatRules.some(([, sel, body]) => sel.includes(".cl-csat-btn") && /min-height:\s*44px/.test(body))).toBe(true);
  });
});

describe("G20 W2-C workflow timer", () => {
  it("posts counts and timings only, with rework breaking first-pass success", async () => {
    let timer!: ReturnType<typeof useWorkflowTimer>;
    function Probe() {
      timer = useWorkflowTimer({ workflow_key: "ai_chat", mode: "obserp_ai", bot_id: "bot-main" });
      return null;
    }
    const now = vi.spyOn(Date, "now").mockReturnValue(1_000);
    const { fetcher } = await mountAiPage(<Probe />, ok);
    timer.begin();
    now.mockReturnValue(4_000);
    timer.answered();
    timer.rework();
    timer.begin();
    now.mockReturnValue(6_000);
    timer.answered();
    timer.click();
    timer.flush();
    const [event] = calls(fetcher, "/api/v2/ai/analytics/events");
    expect(event.method).toBe("POST");
    expect(event.body).toEqual({
      workflow_key: "ai_chat", mode: "obserp_ai", bot_id: "bot-main", duration_ms: 5_000,
      turns_count: 2, rework_count: 1, click_count: 1, first_pass_success: false, abandoned: false,
    });
    timer.flush();
    expect(calls(fetcher, "/api/v2/ai/analytics/events")).toHaveLength(1);

    timer.begin();
    timer.flush();
    const abandoned = calls(fetcher, "/api/v2/ai/analytics/events")[1].body;
    expect(abandoned).toMatchObject({ abandoned: true, first_pass_success: false, turns_count: 1 });
  });
});

describe("G20 W2-C pulse survey", () => {
  const eligible = (body: object) => (url: string) => (url.includes("/survey/eligibility") ? json(body) : ok());

  it("opens only when eligible and posts an anonymous-by-default survey", async () => {
    const { get, find, click, fetcher, memory } = await mountAiPage(
      <PulseSurveyModal />,
      eligible({ eligible: true, completed_tasks: 12, days_until_next: 0 }),
    );
    expect(calls(fetcher, "/survey/eligibility")).toHaveLength(1);
    const dialog = get("pulse-survey");
    expect(dialog.getAttribute("role")).toBe("dialog");
    expect(get("pulse-speed-1").textContent).toContain("ช้าลง");
    expect(get("pulse-speed-5").textContent).toContain("เร็วขึ้นมาก");
    expect(get("pulse-anon").textContent).toContain("ส่งแบบไม่ระบุตัวตน");
    expect(get("pulse-submit").hasAttribute("disabled")).toBe(true);
    await click("pulse-csat-4");
    await click("pulse-speed-5");
    await click("pulse-cat-too_slow");
    await fire(get("pulse-comment"), "onChange", { target: { value: "ดีขึ้นมาก" } });
    await click("pulse-submit");
    const [post] = calls(fetcher, "/api/v2/ai/feedback/survey").filter((c) => c.method === "POST");
    expect(post.body).toEqual({ anonymous: true, csat_score: 4, speed_vs_traditional: 5, top_category: "too_slow", comment: "ดีขึ้นมาก" });
    expect(find("pulse-survey")).toBeNull();
    expect(memory.get(PULSE_SESSION_KEY)).toBeTruthy();
    expect(EMOJI_RE.test(dialog.textContent)).toBe(false);
  });

  it("stays closed when not eligible, and skip is remembered for the session", async () => {
    const closed = await mountAiPage(<PulseSurveyModal />, eligible({ eligible: false, completed_tasks: 2, days_until_next: 9 }));
    expect(closed.find("pulse-survey")).toBeNull();
  });

  it("one tap Skip closes it and marks the session so it never nags twice", async () => {
    const { find, click, memory } = await mountAiPage(<PulseSurveyModal />, eligible({ eligible: true, completed_tasks: 12, days_until_next: 0 }));
    await click("pulse-skip");
    expect(find("pulse-survey")).toBeNull();
    expect(memory.get(PULSE_SESSION_KEY)).toBeTruthy();
  });

  it("does not ask the server again once the session was checked", async () => {
    const { find, fetcher } = await mountAiPage(
      <PulseSurveyModal />,
      eligible({ eligible: true, completed_tasks: 12, days_until_next: 0 }),
      () => window.sessionStorage.setItem(PULSE_SESSION_KEY, "1"),
    );
    expect(calls(fetcher, "/survey/eligibility")).toHaveLength(0);
    expect(find("pulse-survey")).toBeNull();
  });
});

describe("G20 W2-C executive impact panel", () => {
  const api = (report: SpeedReport | null, sum: FeedbackSummary | null) => (url: string, init?: RequestInit) => {
    if (url.includes("/analytics/speed")) return report ? json(report) : json({}, 404);
    if (url.includes("/feedback/summary")) return sum ? json(sum) : json({}, 404);
    return init?.method ? ok() : json({});
  };

  it("shows four headline cards, provenance badges, p90 and sample counts", async () => {
    const { get, find, container } = await mountAiPage(<ExecutiveImpactPanel canManage />, api(speed(), summary()));
    expect(get("metric-speedup").textContent).toContain("3.4x");
    expect(get("metric-speedup").textContent).toContain("เร็วขึ้น");
    expect(get("metric-net-saved").textContent).toContain("12.5");
    expect(get("metric-first-pass").textContent).toContain("88%");
    expect(get("metric-csat").textContent).toContain("4.3");
    expect(get("metric-csat").textContent).toContain("91%");
    expect(find("impact-chart")).not.toBeNull();
    const row = get("impact-row-invoice_summary");
    expect(row.textContent).toContain("95");
    expect(row.textContent).toContain("n=20");
    expect(get("impact-source-invoice_summary").textContent).toBe("Measured");
    expect(get("impact-source-po_create").textContent).toBe("Org Baseline");
    expect(get("impact-source-stock_check").textContent).toBe("Estimate");
    expect(EMOJI_RE.test(container.textContent)).toBe(false);
  });

  it("asks for more data instead of a speed claim until the minimum sample is met", async () => {
    const { get } = await mountAiPage(<ExecutiveImpactPanel canManage={false} />, api(speed({ min_samples_met: false, total_ai_tasks: 4 }), summary()));
    expect(get("metric-speedup").textContent).toContain("เก็บข้อมูลเพิ่ม (4/10)");
    expect(get("metric-speedup").textContent).not.toContain("3.4x");
  });

  it("hides role slices under three answers (k-anonymity) and lists top thumbs-down reasons", async () => {
    const { get, find } = await mountAiPage(<ExecutiveImpactPanel canManage={false} />, api(speed(), summary()));
    expect(find("impact-role-accountant")).not.toBeNull();
    expect(find("impact-role-hr_staff")).toBeNull();
    expect(get("impact-reasons").textContent).toContain("ข้อมูล/ตัวเลขผิด");
    expect(find("backlog-advance-b1")).toBeNull();
    expect(find("baseline-editor")).toBeNull();
    expect(find("stopwatch")).toBeNull();
  });

  it("lets Owner/IT move a backlog item forward and save an org baseline", async () => {
    const { get, click, fetcher } = await mountAiPage(<ExecutiveImpactPanel canManage />, api(speed(), summary()));
    await click("backlog-advance-b1");
    const [patch] = calls(fetcher, "/api/v2/ai/feedback/backlog/b1");
    expect(patch).toMatchObject({ method: "PATCH", body: { status: "in_progress" } });

    await fire(get("baseline-workflow"), "onChange", { target: { value: "po_create" } });
    await fire(get("baseline-p50"), "onChange", { target: { value: "210" } });
    await fire(get("baseline-clicks"), "onChange", { target: { value: "14" } });
    await click("baseline-save");
    const [put] = calls(fetcher, "/api/v2/ai/analytics/baselines");
    expect(put).toMatchObject({ method: "PUT", body: { workflow_key: "po_create", baseline_p50_sec: 210, baseline_clicks: 14, source_kind: "org_reported" } });
  });

  it("freezes a traditional-UI pilot at Stop and saves only the reviewed time", async () => {
    const now = vi.spyOn(Date, "now").mockReturnValue(10_000);
    const { get, click, fetcher } = await mountAiPage(<ExecutiveImpactPanel canManage />, api(speed(), summary()));
    await fire(get("stopwatch-workflow"), "onChange", { target: { value: "stock_check" } });
    await click("stopwatch-mode-traditional_ui");
    await click("stopwatch-start");
    expect(get("stopwatch-mode-obserp_ai").hasAttribute("disabled")).toBe(true);
    now.mockReturnValue(55_000);
    const stop = get("stopwatch-stop");
    await activateTogether(stop, stop);
    expect(calls(fetcher, "/analytics/events")).toHaveLength(0);
    const review = elements(get("stopwatch")).find(el => el.getAttribute("aria-label") === "ตรวจสอบเวลาก่อนบันทึก");
    expect(review?.contains(get("stopwatch-save"))).toBe(true);
    expect(review?.contains(get("stopwatch-cancel"))).toBe(true);
    expect(get("stopwatch").textContent).toContain("45.0 วินาที");
    expect(get("stopwatch").textContent).not.toContain("บันทึกแล้ว");
    expect(get("stopwatch-workflow").hasAttribute("disabled")).toBe(true);
    expect(get("stopwatch-mode-obserp_ai").hasAttribute("disabled")).toBe(true);
    now.mockReturnValue(95_000);
    await click("stopwatch-save");
    expect(calls(fetcher, "/api/v2/ai/analytics/events")).toEqual([{
      url: "/api/v2/ai/analytics/events", method: "POST",
      body: { workflow_key: "stock_check", mode: "traditional_ui", duration_ms: 45_000, first_pass_success: true },
    }]);
    expect(get("stopwatch").textContent).toContain("บันทึกแล้ว 45.0 วินาที");
    await click("stopwatch-mode-obserp_ai");
    expect(get("stopwatch").textContent).not.toContain("45.0");
  });

  // Activate controls in the same render, before disabled can reach the fake DOM.
  async function activateTogether(...controls: FakeElement[]) {
    await act(async () => {
      for (const control of controls) {
        const key = Object.keys(control).find(k => k.startsWith("__reactProps$"))!;
        (control as unknown as Record<string, { onClick: () => void }>)[key].onClick();
      }
    });
    await settle();
  }

  it("discards a pilot without posting and starts the next mode with a fresh clock", async () => {
    const now = vi.spyOn(Date, "now").mockReturnValue(1_000);
    const { get, find, click, fetcher } = await mountAiPage(<ExecutiveImpactPanel canManage />, api(speed(), summary()));
    await click("stopwatch-start");
    now.mockReturnValue(9_000);
    await click("stopwatch-stop");
    await activateTogether(get("stopwatch-cancel"), get("stopwatch-save"));
    expect(calls(fetcher, "/analytics/events")).toHaveLength(0);
    expect(find("stopwatch-save")).toBeNull();
    expect(get("stopwatch").textContent).not.toContain("8.0");
    await click("stopwatch-mode-traditional_ui");
    await fire(get("stopwatch-workflow"), "onChange", { target: { value: "po_create" } });
    await click("stopwatch-start");
    now.mockReturnValue(10_200);
    await click("stopwatch-stop");
    await click("stopwatch-save");
    expect(calls(fetcher, "/analytics/events").map(event => event.body)).toEqual([
      { workflow_key: "po_create", mode: "traditional_ui", duration_ms: 1200, first_pass_success: true },
    ]);
  });

  it("blocks simultaneous saves, keeps a failed sample for an explicit retry and refreshes once", async () => {
    const now = vi.spyOn(Date, "now").mockReturnValue(1_000);
    let resolve!: (response: Response) => void;
    const pending = new Promise<Response>(done => { resolve = done; });
    const respond = api(speed(), summary());
    let posts = 0;
    const { get, find, click, fetcher } = await mountAiPage(<ExecutiveImpactPanel canManage />, (url, init) =>
      url.includes("/analytics/events") && ++posts === 1 ? pending : respond(url, init));
    await click("stopwatch-start");
    now.mockReturnValue(3_345);
    await click("stopwatch-stop");
    const save = get("stopwatch-save");
    await activateTogether(save, save, get("stopwatch-cancel"));
    expect(posts).toBe(1);
    for (const control of ["save", "cancel", "workflow", "mode-traditional_ui"]) {
      expect(get("stopwatch-" + control).hasAttribute("disabled")).toBe(true);
    }
    resolve(json({}, 500));
    await settle();
    expect(get("stopwatch").textContent).toContain("บันทึกเวลาไม่สำเร็จ");
    expect(get("stopwatch").textContent).toContain("2.345 วินาที");
    expect(calls(fetcher, "/analytics/speed")).toHaveLength(1);
    now.mockReturnValue(90_000);
    await click("stopwatch-save");
    const events = calls(fetcher, "/analytics/events");
    expect(events).toHaveLength(2);
    expect(events[0].body).toMatchObject({ duration_ms: 2345, mode: "obserp_ai" });
    expect(events[1]).toEqual(events[0]);
    expect(calls(fetcher, "/analytics/speed")).toHaveLength(2);
    expect(find("stopwatch-save")).toBeNull();
    expect(get("stopwatch").textContent).toContain("บันทึกแล้ว");
  });

  it("does not claim success or refresh when the event endpoint is unavailable", async () => {
    const respond = api(speed(), summary());
    const { get, click, fetcher } = await mountAiPage(<ExecutiveImpactPanel canManage />, (url, init) =>
      url.includes("/analytics/events") ? json({}, 404) : respond(url, init));
    await click("stopwatch-start");
    await click("stopwatch-stop");
    await click("stopwatch-save");
    expect(get("stopwatch").textContent).toContain("ยืนยันการบันทึกไม่ได้");
    expect(get("stopwatch").textContent).not.toContain("บันทึกแล้ว");
    await click("stopwatch-cancel");
    expect(calls(fetcher, "/analytics/events")).toHaveLength(1);
    expect(calls(fetcher, "/analytics/speed")).toHaveLength(1);
    expect(get("stopwatch").textContent).not.toContain("ยืนยันการบันทึกไม่ได้");
  });

  it("shows no multiplier for a missing measurement and records at least one millisecond", async () => {
    vi.spyOn(Date, "now").mockReturnValue(10_000);
    const report = speed({ headline_speedup_x: null, version_trend: [{ bot_version: 7, avg_sec: null, first_pass_rate_pct: 80, samples: 12 }] });
    report.workflows[0].speedup_x = null;
    const { get, click, fetcher, container } = await mountAiPage(<ExecutiveImpactPanel canManage />, api(report, summary()));
    expect(get("metric-speedup").textContent).not.toContain("0.0x");
    expect(get("impact-row-invoice_summary").textContent).not.toContain("0.0x");
    expect(container.textContent).toContain("v7 · n=12");
    await click("stopwatch-start");
    await click("stopwatch-stop");
    expect(get("stopwatch").textContent).toContain("0.001 วินาที");
    await click("stopwatch-save");
    expect(calls(fetcher, "/analytics/events")[0].body?.duration_ms).toBe(1);
  });

  it("shows a calm empty state when the analytics API is not deployed", async () => {
    const { find } = await mountAiPage(<ExecutiveImpactPanel canManage />, api(null, null));
    expect(find("impact-empty")).not.toBeNull();
  });

  it("limits the panel to owner, IT and executives and editing to owner and IT", () => {
    expect(impactAccess({ role: "owner" })).toEqual({ view: true, manage: true });
    expect(impactAccess({ roles: ["technology_ops"] })).toEqual({ view: true, manage: true });
    expect(impactAccess({ role: "executive" })).toEqual({ view: true, manage: false });
    expect(impactAccess({ role: "accountant" })).toEqual({ view: false, manage: false });
    expect(impactAccess(null)).toEqual({ view: false, manage: false });
  });
});

const sampleBot: AiBot = {
  id: "bot-main", org_id: "org-1", name: "ERP Assistant", description: "Main assistant", icon_key: "bot", color_hex: "#d97706",
  soul_md: "# Persona", visibility: "org", is_system_default: true, tools: [], effective_tools: [], rag_scope: {},
  memory_enabled: true, revision: 1, pinned: true,
} as unknown as AiBot;

describe("G20 W2-C wiring", () => {
  it("AiChat puts the micro-CSAT bar under finished assistant replies and keeps ERP metric callouts", async () => {
    const answer = "สรุปใบแจ้งหนี้:\n- รายได้รวม: 420,000 บาท\n- ใบแจ้งหนี้เกินกำหนด: 2 รายการ\n- รออนุมัติ: 3 รายการ";
    const { container, fetcher, click } = await mountAiPage(
      <AiChat />,
      (url, init) => {
        if (url.includes("/api/v2/ai/conversations?id=erp-1")) {
          return json({ item: { id: "erp-1", title: "สรุป", messages: [{ role: "user", content: "สรุปใบแจ้งหนี้เดือนนี้" }, { role: "assistant", content: answer }] } });
        }
        if (url.includes("/api/v2/ai/conversations")) return json({ items: [{ id: "erp-1", title: "สรุป" }] });
        if (url.includes("/api/v2/ai/bots")) return json({ items: [sampleBot], org_id: "org-1", can_publish: true });
        if (init?.method === "POST" && url.includes("/api/v2/ai/feedback")) return ok();
        return json({ items: [], permissions: [] });
      },
      () => {
        Object.assign(FakeElement.prototype, { scrollTo: vi.fn() });
        localStorage.setItem("obserp.ai.erp_conversation_id", "erp-1");
      },
    );
    expect(byTestId(container, "ai-answer-metrics")).not.toBeNull();
    const bars = elements(container).filter((el) => el.getAttribute("data-testid") === "micro-csat");
    expect(bars).toHaveLength(1);
    await click(elements(bars[0]).find((el) => el.getAttribute("data-testid") === "csat-up")!);
    const [post] = calls(fetcher, "/api/v2/ai/feedback");
    expect(post.body).toMatchObject({ helpful: true, bot_id: "bot-main" });
    expect(Object.keys(post.body ?? {})).not.toContain("content");
  });

  it("the owner dashboard lazy-loads the impact panel and checks pulse eligibility once", async () => {
    const { find, fetcher } = await mountAiPage(<ExecutiveHome />, (url) => {
      if (url.includes("/analytics/speed")) return json(speed());
      if (url.includes("/feedback/summary")) return json(summary());
      if (url.includes("/survey/eligibility")) return json({ eligible: false, completed_tasks: 1, days_until_next: 10 });
      if (url.includes("/api/v2/ai/home")) return json({ security: { local_only: true }, edge: { this_device: "desktop" }, engine: { ready: false }, ocr_pending: 0 });
      return json({ items: [] });
    });
    for (let i = 0; i < 5 && !find("exec-impact"); i++) await new Promise((r) => setTimeout(r, 20)).then(() => import("./fakeDom").then((m) => m.settle()));
    expect(find("exec-impact")).not.toBeNull();
    expect(calls(fetcher, "/survey/eligibility")).toHaveLength(1);
  });

  it("dashboard keeps recharts behind React.lazy", () => {
    const src = readFileSync(new URL("../routes/dashboard.tsx", import.meta.url), "utf8");
    expect(src).not.toMatch(/from\s+["']recharts["']/);
    expect(src).not.toMatch(/^import\s[^\n]*ExecutiveImpactPanel/m);
    expect(src).toMatch(/lazy\(\(\)\s*=>\s*import\(["']\.\.\/components\/feedback\/ExecutiveImpactPanel["']\)/);
  });
});
