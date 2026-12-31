import { appointmentOnDay } from "../routes/commercial";
import { useState } from "react";
import { afterEach, expect, it, vi } from "vitest";
import LazyAppointmentsCalendar from "../components/LazyAppointmentsCalendar";
import { elements, mountAiPage } from "./mountAiPage";

afterEach(() => vi.useRealTimers());

it("matches the selected calendar day in Bangkok across midnight and year end", () => {
  const day = new Date(2027, 0, 1);
  expect(appointmentOnDay("2026-12-31T16:59:59Z", day)).toBe(false);
  expect(appointmentOnDay("2026-12-31T17:00:00Z", day)).toBe(true);
  expect(appointmentOnDay("2027-01-01T23:59:59+07:00", day)).toBe(true);
  expect(appointmentOnDay("2027-01-02T00:00:00+07:00", day)).toBe(false);
  for (const value of [undefined, null, "", "bad-date"]) expect(appointmentOnDay(value, day)).toBe(false);
});

it.each([
  {
    thai: false, lang: "en-US", december: "December 2026", november: "November 2026",
    label: "Filter appointments by date",
    help: "Select a date to filter loaded appointments by Bangkok time. Select it again to show all.",
  },
  {
    thai: true, lang: "th", december: "ธันวาคม 2569", november: "พฤศจิกายน 2569",
    label: "กรองนัดหมายตามวันที่",
    help: "เลือกวันเพื่อกรองนัดหมายที่โหลดแล้วตามเวลากรุงเทพฯ เลือกวันเดิมอีกครั้งเพื่อดูทั้งหมด",
  },
])("keeps the $lang appointment calendar scope clear across interactions", async ({ thai, lang, december, november, label, help }) => {
  vi.setSystemTime(new Date(2026, 11, 15, 12));
  const selected = vi.fn();
  function Calendar() {
    const [day, setDay] = useState<Date | undefined>(new Date(2026, 11, 15));
    return <LazyAppointmentsCalendar thai={thai} selected={day} onSelect={date => {
      selected(date);
      setDay(date);
    }} />;
  }
  const { container, click, fetcher } = await mountAiPage(<Calendar />, () => { throw new Error("Unexpected request"); });
  const nodes = () => elements(container);
  function checkScope(month: string) {
    const group = nodes().find(el => el.getAttribute("role") === "group");
    expect(group?.getAttribute("aria-label")).toBe(label);
    const description = nodes().find(el => el.getAttribute("id") === group?.getAttribute("aria-describedby"));
    expect(description?.textContent).toBe(help);
    expect(elements(group!).some(el => el.getAttribute("lang") === lang)).toBe(true);
    expect(group?.textContent).toContain(month);
    expect(fetcher).not.toHaveBeenCalled();
  }
  const dayButton = () => nodes().find(el => el.tagName === "BUTTON" && el.textContent === "16")!;
  checkScope(december);
  await click(dayButton());
  expect(selected).toHaveBeenLastCalledWith(new Date(2026, 11, 16));
  checkScope(december);
  await click(dayButton());
  expect(selected).toHaveBeenLastCalledWith(undefined);
  checkScope(december);
  await click(nodes().find(el => el.getAttribute("class")?.includes("rdp-button_previous"))!);
  checkScope(november);
  expect(selected).toHaveBeenCalledTimes(2);
});
