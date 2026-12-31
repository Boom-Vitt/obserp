import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import ExecutiveImpactPanel from "../components/feedback/ExecutiveImpactPanel";
import type { FeedbackSummary, SpeedReport, SpeedWorkflow } from "../lib/feedbackSpeedApi";
import { fire, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

// Exercise the panel's chart inputs and tick renderer without measuring SVG in fakeDom.
const chart = vi.hoisted(() => ({ data: vi.fn(), tooltip: vi.fn() }));
vi.mock("recharts", () => {
  const none = () => null;
  return {
    ResponsiveContainer: ({ children }: { children: ReactNode }) => children,
    BarChart: ({ data, children }: { data: unknown; children: ReactNode }) => {
      chart.data(data);
      return <svg>{children}</svg>;
    },
    XAxis: ({ tick }: { tick: unknown }) => typeof tick === "function"
      ? tick({ x: 0, y: 0, payload: { value: chart.data.mock.lastCall![0][0].name } }) : null,
    Tooltip: ({ filterNull }: { filterNull?: boolean }) => { chart.tooltip(filterNull); return null; },
    Bar: none, Legend: none, YAxis: none, CartesianGrid: none,
  };
});

const empty: SpeedWorkflow = {
  workflow_key: "invoice_summary", label_en: "Summarize customer invoices", label_th: "สรุปใบแจ้งหนี้ของลูกค้า",
  baseline_p50_sec: 180, baseline_source: "measured_traditional", baseline_samples: 14,
  ai_samples: 0, ai_p50_sec: 0, ai_p90_sec: 0, first_pass_rate_pct: 0, speedup_x: null, net_hours_saved: 0,
};
const measured: SpeedWorkflow = {
  ...empty, workflow_key: "stock_check", label_en: "Check stock", label_th: "เช็กสต็อก",
  baseline_source: "industry_estimate", baseline_samples: 0, ai_samples: 2, first_pass_rate_pct: 100,
};
const report: SpeedReport = {
  days: 30, total_ai_tasks: 2, total_traditional_tasks: 14, min_samples_met: false,
  headline_speedup_x: null, net_time_saved_hours: 0.1, first_pass_rate_pct: 100, click_reduction_pct: 50,
  workflows: [empty, measured], version_trend: [],
};
const feedback: FeedbackSummary = {
  csat_count: 7, csat_avg: 4, helpful_count: 3, helpful_rate_pct: 75, faster_pct: 0,
  reason_breakdown: [], role_slices: [], backlog: [], resolved_count: 0,
};

function mount(locale: string, speed = report, summary = feedback, manage = false) {
  return mountAiPage(<ExecutiveImpactPanel canManage={manage} />, url => {
    if (url.includes("/analytics/speed")) return json(speed);
    if (url.includes("/feedback/summary")) return json(summary);
    throw new Error("Unexpected request");
  }, () => localStorage.setItem("obserp:locale", locale));
}
const cells = (row: FakeElement) => row.childNodes.map(c => c.textContent);

describe.each(["en", "th"])("QA365 impact (%s)", locale => {
  const th = locale === "th";
  it("distinguishes measured zeros from no AI samples alongside the measured baseline", async () => {
    const { get } = await mount(locale);
    const missing = cells(get("impact-row-invoice_summary"));
    expect(missing[1]).toContain("180s");
    expect(missing.slice(2, 7)).toEqual(["-", "-", "n=0", "-", "-"]);
    expect(missing[1]).toContain("n=14");
    expect(cells(get("impact-row-stock_check")).slice(1, 7)).toEqual(["180s", "0s", "0s", "n=2", "100%", "-"]);
  });

  it("keeps full names available on truncated ticks and in the accessible table", async () => {
    const { container, get } = await mount(locale);
    const full = th ? empty.label_th : empty.label_en;
    const tick = elements(container).find(el => el.nodeName === "TEXT");
    expect(tick?.getAttribute("aria-label")).toBe(full);
    expect(elements(tick!).find(el => el.nodeName === "TITLE")?.textContent).toBe(full);
    expect(tick?.textContent).toContain("…");
    expect(elements(container).find(el => el.nodeName === "TABLE")?.getAttribute("aria-label")).toBeTruthy();
    expect(elements(get("impact-row-invoice_summary")).find(el => el.getAttribute("scope") === "row")?.textContent).toBe(full);
    expect(elements(container).find(el => el.getAttribute("class") === "cl-impact-chart")?.hasAttribute("aria-hidden")).toBe(false);
  });

  it("explains 100% at 2/10 without treating completions as the attempt count or votes as surveys", async () => {
    const { get, find } = await mount(locale);
    const completed = th ? "งาน AI ที่เสร็จ n=2" : "Completed AI tasks n=2";
    expect(get("metric-speedup").textContent).toContain("(2/10)");
    expect(get("metric-speedup").textContent).not.toContain("50%");
    for (const key of ["speedup", "net-saved", "first-pass"]) expect(get("metric-" + key).textContent).toContain(completed);
    expect(get("metric-net-saved").textContent).not.toContain("0.1");
    expect(get("metric-first-pass").textContent).toContain("100%");
    expect(get("metric-first-pass").textContent).toContain(th ? "ไม่ทราบจำนวนครั้งทั้งหมด" : "Total attempts unavailable");
    expect(get("metric-first-pass").textContent).toContain(th ? "รวมครั้งที่ยกเลิก" : "including abandoned");
    expect(get("metric-csat").textContent).toContain(th ? "แบบสำรวจ n=7" : "Surveys n=7");
    expect(get("metric-csat").textContent).toContain("75%");
    expect(get("metric-csat").textContent).toContain(th ? "โหวตว่ามีประโยชน์ 3 ครั้ง" : "3 helpful votes");
    expect(get("metric-csat").textContent).toContain(th ? "ไม่ทราบจำนวนโหวตทั้งหมด" : "Total votes unavailable");
    expect(get("metric-csat").textContent).not.toContain("n=3");
    expect(find("stopwatch")).toBeNull();
  });

  it("keeps field labels visible after typing", async () => {
    const { get } = await mount(locale, report, feedback, true);
    for (const [id, label] of [["baseline-p50", th ? "เวลากลาง (วินาที)" : "Median time (seconds)"], ["baseline-clicks", th ? "จำนวนคลิก" : "Clicks"]]) {
      const input = get(id);
      await fire(input, "onChange", { target: { value: "12" } });
      expect(input.parentNode?.nodeName).toBe("LABEL");
      expect(input.parentNode?.textContent).toBe(label);
    }
  });

  it("keeps the selected mode clear after focus moves", async () => {
    const { get, click, fetcher } = await mount(locale, report, feedback, true);
    const ai = get("stopwatch-mode-obserp_ai");
    const traditional = get("stopwatch-mode-traditional_ui");
    const selected = th ? "เลือกอยู่" : "Selected";
    expect(ai.textContent).toContain(selected);
    for (const [on, off] of [[traditional, ai], [ai, traditional]]) {
      on.focus();
      await click(on);
      get("stopwatch-workflow").focus();
      expect(on.ownerDocument?.activeElement).not.toBe(on);
      expect(on.getAttribute("aria-pressed")).toBe("true");
      expect(on.textContent).toContain(selected);
      expect(on.getAttribute("class")).toContain("cl-btn-primary");
      expect(off.getAttribute("aria-pressed")).toBe("false");
      expect(off.textContent).not.toContain(selected);
      expect(off.getAttribute("class")).not.toContain("cl-btn-primary");
    }
    expect(traditional.textContent).toContain(th ? "วิธีเดิม" : "Traditional UI");
    expect(get("stopwatch-start").hasAttribute("disabled")).toBe(false);
    expect(fetcher).toHaveBeenCalledTimes(2);
  });
});

it("omits missing AI bars and tooltip values while keeping measured zero and baseline data", async () => {
  await mount("en");
  expect(chart.data.mock.lastCall?.[0]).toMatchObject([
    { name: empty.label_en, baseline: 180, ai: null },
    { name: measured.label_en, baseline: 180, ai: 0 },
  ]);
  expect(chart.tooltip).toHaveBeenLastCalledWith(true);
});

it("does not claim rates or gains for empty data even if a numeric placeholder is returned", async () => {
  const { get, container } = await mount("en", {
    ...report, total_ai_tasks: 0, first_pass_rate_pct: 0, workflows: [{ ...empty, speedup_x: 0 }],
    version_trend: [{ bot_version: 8, avg_sec: 0, first_pass_rate_pct: 0, samples: 0 }],
  }, { ...feedback, csat_count: 0, helpful_count: 0, helpful_rate_pct: 0 });
  expect(get("metric-speedup").textContent).toContain("(0/10)");
  expect(get("metric-first-pass").textContent).not.toContain("%");
  expect(get("metric-first-pass").getAttribute("data-tone")).toBe("info");
  expect(get("metric-csat").textContent).not.toMatch(/%|5\.0/);
  expect(get("impact-row-invoice_summary").textContent).not.toContain("0.0x");
  expect(container.textContent).not.toMatch(/0\.0s|0%/);
});

it("keeps measured zero rates, gains and version values, separating baseline clicks from AI counts", async () => {
  const { get, container } = await mount("en", {
    ...report, total_ai_tasks: 10, min_samples_met: true, first_pass_rate_pct: 0,
    headline_speedup_x: 1, net_time_saved_hours: 0, click_reduction_pct: 0,
    workflows: [{ ...measured, ai_samples: 10, first_pass_rate_pct: 0, speedup_x: 0 }],
    version_trend: [{ bot_version: 9, avg_sec: 0, first_pass_rate_pct: 0, samples: 10 }],
  }, { ...feedback, helpful_count: 0, helpful_rate_pct: 0, reason_breakdown: [{ tag: "other", count: 2 }] });
  expect(get("metric-speedup").textContent).toContain("0% fewer clicks");
  expect(get("metric-speedup").textContent).toContain("Baseline click count unavailable");
  expect(get("metric-first-pass").textContent).toContain("0%");
  expect(get("metric-net-saved").textContent).toContain("0.0");
  expect(get("metric-csat").textContent).toContain("0 helpful votes (0%)");
  expect(cells(get("impact-row-stock_check")).slice(5, 7)).toEqual(["0%", "0.0x"]);
  expect(container.textContent).toContain("v9 · n=10");
  expect(container.textContent).toContain("0.0s · 0%");
});

it("does not turn a null click rate from the server into 0%", async () => {
  const { get } = await mount("en", {
    ...report, total_ai_tasks: 10, min_samples_met: true, headline_speedup_x: 2,
    // The wire format permits null even though the client declaration only lists number.
    click_reduction_pct: null as unknown as number,
  });
  expect(get("metric-speedup").textContent).toContain("2.0x");
  expect(get("metric-speedup").textContent).not.toContain("%");
});

it("does not invent an AI sample count when only feedback is available", async () => {
  const { get } = await mountAiPage(<ExecutiveImpactPanel canManage={false} />,
    url => url.includes("/feedback/summary") ? json(feedback) : json({}, 404));
  expect(get("metric-speedup").textContent).not.toMatch(/0\/10|n=0/);
  expect(get("metric-first-pass").textContent).not.toMatch(/%|n=0/);
  expect(get("metric-csat").textContent).toContain("n=7");
});
