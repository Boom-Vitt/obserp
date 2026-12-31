import { expect, it } from "vitest";
import LeaveQuotas from "../routes/ops/LeaveQuotas";
import { fire, type FakeElement } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

const person = (name: string, over: Record<string, unknown> = {}) => ({ id: "id-" + name, name, branch: "สาขา 1", approver: true,
  quota_days: null, used_days: 0, extra_days: 0, previous_days: null, own: false, ...over });
const years = [{ year: 2026, missing: 3 }, { year: 2027, missing: 4 }];
const now = { year: 2026, years, types: [{ name: "ลาป่วย", quota_days: 30 }], can_set_types: true,
  people: [person("Mali"), person("Noi", { approver: false }), person("Self", { own: true }), person("Ton", { quota_days: 10, used_days: 4.5 })] };
const next = { ...now, year: 2027, people: [person("Mali", { previous_days: 8 }), person("New"), person("Self", { own: true, previous_days: 15 }), person("Ton", { previous_days: 10 })] };

async function open(locale: "th" | "en" = "en", reply: () => Response = () => json(now), first = now) {
  const sent: [string, unknown][] = [];
  const ui = await mountAiPage(<LeaveQuotas settingsKey={["hr"]} />, (url, init) => {
    if (init?.method) { sent.push([init.method, JSON.parse(String(init.body))]); return reply(); }
    return json(url.endsWith("?year=2027") ? next : first);
  }, () => localStorage.setItem("obserp:locale", locale));
  const tag = (name: string) => elements(ui.container).filter((e) => e.tagName === name);
  const button = (text: string) => tag("BUTTON").find((e) => e.textContent.startsWith(text)) as FakeElement;
  const input = (id: string) => tag("INPUT").find((e) => e.getAttribute("id")?.endsWith(id)) as FakeElement;
  return { ...ui, sent, tag, button, text: () => ui.container.textContent,
    boxes: () => tag("INPUT").filter((e) => !e.getAttribute("id")),
    type: (id: string, value: string) => fire(input(id), "onChange", { target: { value } }),
    year: (value: string) => fire(tag("SELECT")[0], "onChange", { target: { value } }) };
}

it("sets one number for several people, but never the viewer or a person nobody decides for", async () => {
  const ui = await open();
  expect(ui.tag("SUMMARY")[0].textContent).toContain("2026: 3 without days");
  expect(ui.boxes().map((b) => b.hasAttribute("disabled"))).toEqual([false, true, true, false]);
  expect(ui.text()).toContain("Set this person's approver first.");
  expect(ui.text()).toContain("10 days · 4.5 used");
  await ui.click(ui.button("Select those without days (1)"));
  await fire(ui.boxes()[3], "onChange", { target: { checked: true } });
  await ui.type("-days", "4");
  expect(ui.text()).toContain("Fewer than already used or waiting: Ton (4.5 days)");
  expect(ui.button("Save 2026 for 2 people").hasAttribute("disabled")).toBe(true);
  await ui.type("-days", "1.5");
  expect(ui.text()).toContain("Enter a whole number from 0 to 366.");
  await ui.type("-days", "12");
  await ui.click(ui.button("Save 2026 for 2 people"));
  expect(ui.sent).toEqual([["POST", { year: 2026, quotas: [{ employee_id: "id-Mali", days: 12 }, { employee_id: "id-Ton", days: 12 }] }]]);
  expect(ui.text()).toContain("Saved 2026 days for 2 people.");
});

it("starts next year from this year's numbers only after they are read and confirmed", async () => {
  const ui = await open("th", () => json(next));
  await ui.year("2027");
  expect(ui.tag("SUMMARY")[0].textContent).toContain("ปี 2570 ยังไม่มีวันลา 4 คน");
  await ui.click(ui.button("เลือกคนที่ยังไม่มีวันลา (3)"));
  await ui.click(ui.button("ใช้ตัวเลขปี 2569 ของแต่ละคน (2 คน)"));
  expect(ui.sent).toEqual([]);
  expect(ui.text()).toContain("Mali · 8 วัน");
  expect(ui.text()).toContain("Ton · 10 วัน");
  await ui.click(ui.button("ยืนยันให้ 2 คน"));
  expect(ui.sent).toEqual([["POST", { year: 2027, quotas: [{ employee_id: "id-Mali", days: 8 }, { employee_id: "id-Ton", days: 10 }] }]]);
});

it("says what a refusal means and keeps the selection", async () => {
  const ui = await open("th", () => json({ error: "quota_below_used" }, 422));
  await ui.click(ui.button("เลือกคนที่ยังไม่มีวันลา (1)"));
  await ui.type("-days", "3");
  await ui.click(ui.button("บันทึกปี 2569 ให้ 1 คน"));
  expect(ui.text()).toContain("ยังไม่มีการบันทึก");
  expect(ui.button("บันทึกปี 2569 ให้ 1 คน").hasAttribute("disabled")).toBe(false);
});

it("adds and closes another kind of leave, for an owner or admin only", async () => {
  const ui = await open();
  await ui.type("-kind", " ลากิจ ");
  await ui.type("-kind-days", "5");
  await ui.click(ui.button("Save this kind of leave"));
  await ui.click(ui.button("Stop using"));
  expect(ui.sent).toEqual([["PUT", { name: "ลากิจ", days: 5 }], ["PUT", { name: "ลาป่วย" }]]);
  const hr = await open("en", undefined, { ...now, can_set_types: false, types: [] });
  expect(hr.text()).toContain("sick leave too, now uses annual leave days");
  expect(hr.text()).toContain("An owner or admin sets these.");
  expect(hr.button("Save this kind of leave")).toBeUndefined();
});
