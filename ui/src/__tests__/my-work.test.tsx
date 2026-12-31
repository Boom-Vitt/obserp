import { act } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { railLinks } from "../components/AppShell";
import { AuthContext } from "../components/AuthGate";
import PersonalInbox from "../components/ai/PersonalInbox";
import { buildAccess, erpHubPaths } from "../lib/access";
import { HttpError } from "../lib/api";
import { menuEntries } from "../lib/menu";
import { fetchMyWork, fetchWorkflowLive, workflowErrorText, type OpenCase, type StartOptions, type TeamItem, type WorkItem } from "../lib/workflow";
import MyWorkPage from "../routes/workflow/MyWork";
import { FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";

vi.mock("@tanstack/react-router", async original => ({
  ...await original<typeof import("@tanstack/react-router")>(),
  Link: ({ children, to, ...props }: { children: string; to: string }) => <a href={to} {...props}>{children}</a>,
}));

const AS_OF = "2026-12-20T07:00:00Z"; // 14:00 in Bangkok
const moved = { event_id: "c5160000-0000-4000-8000-000000000003", name: "Wipa", at: AS_OF, to: "Dao", waits_for: null };
const item = (patch: Partial<WorkItem> = {}): WorkItem => ({
  id: "w1", case_id: "c1", reference: "AN68-00123", workflow_key: "discharge", workflow_th: "กลับบ้าน", workflow_en: "Discharge",
  step_key: "teach", step_th: "สอนดูแลตัวเองที่บ้าน", step_en: "Teach home care", role_key: "ward_nurse", role_th: "พยาบาลวอร์ด", role_en: "Ward nurse",
  site_code: "HQ-1", site_name: "Head office", status: "queued", round: 1, attempt: 0, mine: false, assignee_name: null, created_at: "2026-12-20T06:50:00Z", taken_at: null,
  due_at: "2026-12-20T07:20:00Z", late: false, triage: false, problem_reason: null, place: "obserp", recheck: false,
  outcomes: [{ key: "done", name_th: "เสร็จแล้ว", name_en: "Done" }], link: null, can_take: true, can_finish: false, can_pass: false, ...patch,
});
const taken = (patch: Partial<WorkItem> = {}) =>
  item({ status: "taken", mine: true, can_take: false, can_finish: true, assignee_name: "Mali", taken_at: AS_OF, ...patch });

const START: StartOptions = {
  workflows: [{ key: "discharge", name_th: "กลับบ้าน", name_en: "Discharge", facts: [{ key: "insured", name_th: "มีประกัน", name_en: "Insured" }] }],
  sites: [{ site_code: "HQ-1", name: "Head office" }, { site_code: "HQ-2", name: "Riverside" }], paused: [], leads: false, many_cases: false,
};
const paused: StartOptions = { ...START, workflows: [], sites: [], paused: [{ ...START.workflows[0], reason: "wrong_steps" }] };
const needsStaff = [
  { name_th: "เตรียมยากลับบ้าน", name_en: "Prepare take-home medicine" },
  { name_th: "ลงนามสรุปการรักษา", name_en: "Sign the summary" },
];
let options: StartOptions;
let items: WorkItem[];
let team: TeamItem[];
let people: { holder: string | null; holder_name: string | null; people: { id: string; name: string }[] };
let posts: [string, unknown][];
let online: boolean;
let answer: (path: string, body: { id: string; outcome?: string; reason?: string }) => Response | Promise<Response>;
beforeEach(() => {
  items = [];
  team = [];
  options = START;
  people = { holder: null, holder_name: null, people: [] };
  posts = [];
  online = true;
  answer = () => json({ error: "unexpected" }, 500);
});

const respond = (url: string, init?: RequestInit) => {
  if (!online) throw new TypeError("Failed to fetch");
  if (init?.method !== "POST") {
    return url.endsWith("/start-options") ? json(options) : url.includes("/work/people?id=") ? json(people)
      : json({ items: url.endsWith("/team") ? team : items, as_of: AS_OF });
  }
  const body = JSON.parse(String(init.body));
  posts.push([url.replace("/api/v2/workflow/", ""), body]);
  return answer(url.replace("/api/v2/workflow/", ""), body);
};
const open = async (locale: "th" | "en" = "en", roles?: string[]) => {
  const session = { authenticated: true, email: "n@example.com", user_id: "u", role: "member", roles, permissions: ["work:access"] };
  const value = { status: "authenticated" as const, ready: true, session, signOut: async () => {}, landing: false, clearLanding: () => {} };
  const ui = await mountAiPage(roles ? <AuthContext.Provider value={value}><MyWorkPage /></AuthContext.Provider> : <MyWorkPage />, respond, () => localStorage.setItem("obserp:locale", locale));
  const button = (name: string) => {
    const hit = elements(ui.container).find(e => e.tagName === "BUTTON" && e.textContent === name);
    if (!hit) throw new Error("No button " + name + " in: " + ui.container.textContent);
    return hit;
  };
  return { ...ui, button, press: (name: string) => ui.click(button(name)), text: () => ui.container.textContent,
    focused: () => ui.container.ownerDocument!.activeElement as FakeElement };
};

describe("taking and finishing work", () => {
  it("takes an item, then finishes it only when the server confirms", async () => {
    items = [item({ attempt: 2 })];
    answer = path => {
      items = path === "work/take" ? [taken({ attempt: 2 })] : [];
      return json(path === "work/take" ? taken({ attempt: 2 }) : taken({ attempt: 2, status: "done", can_finish: false }));
    };
    const ui = await open();
    await ui.press("Take");
    expect(posts).toEqual([["work/take", { id: "w1", attempt: 2 }]]);
    expect(ui.focused()).toBe(ui.button("Done"));
    await ui.press("Done");
    expect(posts[1]).toEqual(["work/finish", { id: "w1", attempt: 2, outcome: "done" }]);
    expect(ui.find("work-w1")).toBeNull();
    expect(ui.focused().textContent).toBe("AN68-00123 · Teach home care: done");
  });

  it("shows the results straight after Take when a step has several, and sends only the chosen one", async () => {
    const outcomes = [
      { key: "accept", name_th: "รับจ่าย", name_en: "Accepted" }, { key: "more_info", name_th: "ขอเอกสารเพิ่ม", name_en: "Needs more documents" },
    ];
    items = [item({ outcomes })];
    answer = path => {
      items = path === "work/take" ? [taken({ outcomes })] : [];
      return json(path === "work/take" ? taken({ outcomes }) : taken({ status: "done", can_finish: false, outcomes }));
    };
    const ui = await open();
    await ui.press("Take");
    expect(ui.focused().textContent).toBe("What was the result?");
    expect(elements(ui.container).some(e => e.textContent === "Done")).toBe(false);
    await ui.press("Needs more documents");
    expect(posts.at(-1)).toEqual(["work/finish", { id: "w1", attempt: 0, outcome: "more_info" }]);
    expect(posts).toHaveLength(2);
  });

  it("reports a problem with one of five reasons", async () => {
    items = [taken({ attempt: 3 })];
    answer = () => { items = []; return json(item({ attempt: 3, can_take: false, problem_reason: "system_down" })); };
    const ui = await open();
    await ui.press("Problem");
    for (const label of ["Waiting for someone", "Information is missing", "A system is down", "Not our team's work", "Something else"]) ui.button(label);
    await ui.press("A system is down");
    expect(posts).toEqual([["work/problem", { id: "w1", attempt: 3, reason: "system_down" }]]);
    expect(ui.focused().textContent).toBe("Problem reported. It has gone to the supervisor.");
  });

  it("gives a taken item back", async () => {
    items = [taken({ attempt: 1 })];
    answer = () => { items = []; return json(item({ attempt: 1 })); };
    const ui = await open();
    await ui.press("Give back");
    expect(posts).toEqual([["work/release", { id: "w1", attempt: 1 }]]);
    expect(ui.text()).toContain("Given back to the team.");
    expect(ui.text()).not.toContain("AN68-00123");
  });

  it("lets a supervisor send a problem back to the first team", async () => {
    items = [item({ attempt: 4, problem_reason: "wrong_queue" })];
    answer = () => { items = []; return json(item({ attempt: 4, can_take: false })); };
    const ui = await open();
    expect(ui.text()).toContain("Problem: Not our team's work");
    await ui.press("Send back");
    expect(posts).toEqual([["work/return", { id: "w1", attempt: 4 }]]);
  });

  it("refreshes the list and says so when someone else took the item first", async () => {
    items = [item()];
    answer = () => { items = []; return json({ error: "work_already_taken" }, 409); };
    const ui = await open();
    await ui.press("Take");
    expect(ui.find("work-w1")).toBeNull();
    expect(ui.focused().textContent).toBe("Someone else took this work.");
    expect(ui.focused().getAttribute("role")).toBe("alert");
  });

  it("sends one request for a double press", async () => {
    items = [taken()];
    let reply = (_: Response) => {};
    answer = () => new Promise<Response>(resolve => { reply = resolve; });
    const ui = await open();
    const done = ui.button("Done");
    await ui.click(done);
    await ui.click(done);
    expect(posts).toHaveLength(1);
    expect(done.textContent).toBe("Saving…");
    items = [];
    await act(async () => reply(json(taken({ status: "done" }))));
    await settle();
    expect(ui.text()).toContain("Nothing is waiting right now.");
  });
});

describe("a recheck and the handover", () => {
  const recheck = (patch: Partial<WorkItem> = {}) => taken({ recheck: true, step_th: "ตรวจซ้ำชุดเคลม", step_en: "Recheck the claim pack", outcomes: [
    { key: "correct", name_th: "ถูกต้อง", name_en: "Correct" }, { key: "send_back", name_th: "ส่งกลับแก้ไข", name_en: "Send it back" },
  ], ...patch });
  const from = { step_th: "ตรวจชุดเอกสารเคลม", step_en: "Check the claim pack", name: "Pakorn", at: "2026-12-20T06:40:00Z" };
  const back = { ...from, step_th: "ตรวจซ้ำชุดเคลม", step_en: "Recheck the claim pack", name: "Mali", outcome_th: "ส่งกลับแก้ไข", outcome_en: "Send back", reason: "missing_document" as const };

  it("asks why before work is sent back, and sends the reason with the result", async () => {
    items = [recheck()];
    answer = () => { items = []; return json(recheck({ status: "done", can_finish: false })); };
    const ui = await open();
    await ui.press("Send it back");
    expect(posts).toEqual([]);
    expect(ui.focused().textContent).toBe("Why is it going back?");
    for (const label of ["Information is missing", "Information is wrong", "A document is missing", "The amount does not match", "Something else"]) ui.button(label);
    await ui.press("Back");
    expect(ui.focused().textContent).toBe("What was the result?");
    await ui.press("Send it back");
    await ui.press("A document is missing");
    expect(posts).toEqual([["work/finish", { id: "w1", attempt: 0, outcome: "send_back", reason: "missing_document" }]]);
    expect(ui.focused().textContent).toBe("AN68-00123 · Recheck the claim pack: Send it back");
  });

  it("passes a recheck without a reason", async () => {
    items = [recheck()];
    answer = () => { items = []; return json(recheck({ status: "done", can_finish: false })); };
    const ui = await open();
    await ui.press("Correct");
    expect(posts).toEqual([["work/finish", { id: "w1", attempt: 0, outcome: "correct" }]]);
  });

  it("says in words that your own work needs someone else", async () => {
    items = [recheck({ mine: false, can_finish: false, can_take: true, status: "queued", assignee_name: null })];
    answer = () => json({ error: "own_recheck" }, 422);
    const ui = await open();
    expect(ui.text()).toContain("Recheck by a second person");
    await ui.press("Take");
    expect(ui.get("my-work-notice").textContent).toBe("You finished the step being checked. Someone else must recheck it.");
  });

  it("tells the next person who finished the step before and when", async () => {
    items = [recheck({ handover: { given: null, reversed: null, answers: [], from: [from, { ...from, step_en: "Close the bill", name: null }], back: null } })];
    const ui = await open();
    expect(ui.get("handover").textContent).toContain("Check the claim pack: Pakorn, 13:40");
    expect(ui.get("handover").textContent).toContain("Close the bill: no name on record, 13:40");
    expect(ui.get("handover").textContent).not.toContain("Sent back");
  });

  it.each([["en", "Sent back by Mali, 13:40", "Reason: A document is missing"], ["th", "ส่งกลับโดย Mali เวลา 13:40", "เหตุผล: เอกสารไม่ครบ"]] as const)(
    "tells the first person who sent it back and why (%s)", async (locale, who, why) => {
      items = [taken({ round: 2, handover: { given: null, reversed: null, answers: [], from: [], back } })];
      const ui = await open(locale);
      expect(ui.get("handover").textContent).toContain(who);
      expect(ui.get("handover").textContent).toContain(why);
    });

  it("gives the result when it came back without a reason, and nothing when nobody came before", async () => {
    items = [taken({ handover: { given: null, reversed: null, answers: [], from: [], back: { ...back, outcome_en: "More information needed", reason: null } } }),
      item({ id: "w2", handover: { given: null, reversed: null, answers: [], from: [], back: null } })];
    const ui = await open();
    expect(elements(ui.container).filter(e => e.getAttribute("data-testid") === "handover").map(e => e.textContent)).toEqual([expect.stringContaining("More information needed")]);
    expect(ui.text()).not.toContain("Reason:");
  });

  it("says a recheck nobody else can do waits for a second person", async () => {
    items = [recheck({ triage: true, mine: false, can_finish: false, can_take: true, status: "queued" })];
    expect((await open()).text()).toContain("No second person can do this");
  });
});

describe("a poor connection", () => {
  it("keeps the last list, marks it old with its time, and never shows Done as finished", async () => {
    items = [taken()];
    const ui = await open();
    expect(ui.find("my-work-old")).toBeNull();
    expect(ui.text()).toContain("20 min left");
    online = false;
    await ui.press("Done");
    expect(ui.text()).toContain("AN68-00123");
    expect(ui.focused().textContent).toBe("Done");
    expect(ui.get("my-work-notice").textContent).toBe("The server has not confirmed this. Try again.");
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "my-work"] }); });
    await settle();
    expect(ui.get("my-work-old").textContent).toContain("Last updated 14:00");
    expect(ui.text()).not.toContain("min left");
    online = true;
    await ui.press("Try again");
    expect(ui.find("my-work-old")).toBeNull();
  });

  it("marks the list old as soon as the phone goes offline, and sends nothing", async () => {
    items = [taken()];
    const ui = await open();
    const { onlineManager } = await import("@tanstack/react-query");
    try {
      await act(async () => onlineManager.setOnline(false));
      expect(ui.get("my-work-old").textContent).toContain("You are offline.");
      await ui.press("Done");
      expect(posts).toEqual([]);
      expect(ui.get("my-work-notice").textContent).toContain("Nothing was saved");
      expect(ui.text()).toContain("AN68-00123");
    } finally {
      await act(async () => onlineManager.setOnline(true));
    }
  });

  it("drops the list when the server says this person may no longer see it", async () => {
    items = [taken()];
    const ui = await open();
    ui.fetcher.mockImplementation(async () => json({ error: "forbidden" }, 403));
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "my-work"] }); });
    await settle();
    expect(ui.text()).not.toContain("AN68-00123");
    expect(ui.text()).toContain("You cannot see this work list.");
  });

  it.each([401, 403])("forgets a Done receipt and Undo after a %s, including on other tabs", async status => {
    items = [taken()];
    answer = () => {
      items = [taken({ status: "done", can_finish: false, undo_until: "2026-12-20T07:05:00Z" })];
      return json(items[0]);
    };
    const ui = await open();
    await ui.press("Done");
    ui.button("Undo");
    expect(ui.get("my-work-notice").textContent).toContain("AN68");
    ui.fetcher.mockResolvedValueOnce(json({ error: "work_forbidden" }, status));
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "my-work"] }); });
    await settle();
    expect(ui.text()).not.toMatch(/Undo|AN68/);
    expect(ui.find("my-work-notice")).toBeNull();
    items = [];
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "my-work"] }); });
    await settle();
    await ui.press("Only mine");
    await ui.press("All work");
    expect(ui.text()).not.toMatch(/Undo|AN68/);
  });
});

describe("what a card says", () => {
  it.each([["th", "collect", "ตรวจ HIS แล้ว ยังไม่ได้รับเงิน"], ["en", "collect", "I checked the HIS. No money was taken."],
    ["th", "send", "ตรวจ HIS แล้ว ยังไม่ได้ส่งเคลม"], ["en", "send", "I checked the HIS. The claim was not sent."]] as const)(
    "requires a choice before returning %s %s and drops stale confirmations", async (locale, step_key, checked) => {
    items = [taken({ step_key, place: "his" })];
    answer = () => { items = []; return json(item({ step_key, attempt: 3 })); };
    const ui = await open(locale);
    const th = locale === "th";
    const giveBack = th ? "คืนงาน" : "Give back";
    await ui.press(giveBack);
    expect(posts).toEqual([]);
    expect(ui.focused().textContent).toContain("AN68-00123");
    ui.button(checked);
    await ui.press(th ? "ยกเลิก" : "Cancel");
    await ui.press(giveBack);
    items = [taken({ step_key, place: "his", attempt: 2 })];
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "my-work"] }); });
    await settle();
    expect(ui.text()).not.toContain(checked);
    expect(posts).toEqual([]);
    await ui.press(giveBack);
    await ui.press(checked);
    expect(posts).toEqual([["work/release", { id: "w1", attempt: 2, not_done: true }]]);
  });

  it.each(["th", "en"] as const)("returns a claim for the team to check, even after a past recall (%s)", async locale => {
    items = [taken({ step_key: "send", attempt: 3, place: "his", handover: { given: null, reversed: { name: "Wipa", at: AS_OF, reason: "taken_back" }, answers: [], from: [], back: null } })];
    answer = () => { items = []; return json(item({ step_key: "send", attempt: 4 })); };
    const ui = await open(locale);
    const th = locale === "th";
    expect(ui.text()).toContain(th ? "ถอนเคลมจากบริษัทประกันสำเร็จแล้ว" : "The claim was recalled from the insurer");
    expect(ui.text()).toContain(th ? "ตรวจใน HIS ก่อนว่าส่งเคลมแล้วหรือยัง" : "Check the HIS before sending the claim");
    await ui.press(th ? "คืนงาน" : "Give back");
    await ui.press(th ? "คืนงานให้ทีมตรวจ HIS" : "Give back for the team to check the HIS");
    expect(posts).toEqual([["work/release", { id: "w1", attempt: 3, not_done: false }]]);
  });

  it("keeps an incorrect payment for correction with no false attestation", async () => {
    items = [taken({ step_key: "collect", attempt: 3, place: "his", handover: { given: null, reversed: { name: "Wipa", at: AS_OF, reason: "to_correct" }, answers: [], from: [], back: null } })];
    answer = () => { items = []; return json(item({ step_key: "collect", attempt: 4 })); };
    const ui = await open();
    await ui.press("Give back");
    expect(posts).toEqual([["work/release", { id: "w1", attempt: 3 }]]);
  });

  it.each(["th", "en"] as const)("asks staff to check the HIS after a handover and keeps corrections distinct (%s)", async locale => {
    items = [taken({ step_key: "collect", attempt: 1, place: "his", handover: { given: null, reversed: { name: "Wipa", at: AS_OF, reason: "not_done" }, answers: [], from: [], back: null } }), taken({ id: "w2", step_key: "send", attempt: 2, place: "his" }),
      taken({ id: "w3", step_key: "collect", attempt: 3, place: "his", handover: { given: null, reversed: { name: "Wipa", at: AS_OF, reason: "to_correct" }, answers: [], from: [], back: null } }),
      item({ id: "w4", step_key: "collect", attempt: 1, status: "taken", can_take: false, moved }),
      item({ id: "w5", step_key: "send", attempt: 1, can_take: false, late: true })];
    const ui = await open(locale);
    const th = locale === "th";
    expect(ui.get("work-w1").textContent).toContain(th ? "ตรวจใน HIS ก่อนว่ารับเงินแล้วหรือยัง" : "Check the HIS before collecting payment");
    expect(ui.get("work-w2").textContent).toContain(th ? "ตรวจใน HIS ก่อนว่าส่งเคลมแล้วหรือยัง" : "Check the HIS before sending the claim");
    expect(ui.get("work-w3").textContent).toContain(th ? "รับเงินผิดยอด จะแก้ให้ถูก" : "The wrong amount was taken and will be corrected");
    expect(ui.get("work-w3").textContent).toContain(th ? "คืนงานเพื่อให้ทีมแก้ไขรายการเดิม" : "Give back sends this item to the team for correction.");
    expect(ui.get("work-w3").textContent).not.toMatch(/คืนงานเฉพาะ|ตรวจใน HIS|Give back only|Check the HIS/);
    for (const id of ["work-w4", "work-w5"]) expect(ui.get(id).textContent).not.toContain("HIS");
  });

  it("opens the record instead of Take or Done when the decision is made there", async () => {
    items = [item({ link: "/expenses/457aa1e7-71a3-4077-93c9-47709040d627", can_take: false, role_key: null, role_th: null, role_en: null, site_code: null })];
    const ui = await open();
    const link = elements(ui.container).find(e => e.tagName === "A")!;
    expect([link.textContent, link.getAttribute("href")]).toEqual(["Open record", "/expenses/457aa1e7-71a3-4077-93c9-47709040d627"]);
    expect(elements(ui.container).filter(e => e.tagName === "BUTTON").map(e => e.textContent)).toEqual(["Start a case", "All work", "Only mine", "Open cases"]);
  });

  it("says late, the round and triage in words", async () => {
    items = [item({ late: true, due_at: "2026-12-20T06:30:00Z", round: 2, triage: true })];
    const ui = await open();
    for (const words of ["Late", "30 min over", "Sent back, round 2", "No one on the team can take this"]) expect(ui.text()).toContain(words);
  });

  it.each([["Mali", "Mali has it"], [null, "Nobody has taken it yet"]])("shows a supervisor who has a late item (%s), with no button", async (assignee_name, line) => {
    items = [item({ late: true, can_take: false, assignee_name, status: assignee_name ? "taken" : "queued" })];
    const ui = await open();
    expect(ui.text()).toContain(line);
    expect(elements(ui.get("work-w1")).some(e => e.tagName === "BUTTON" || e.tagName === "A")).toBe(false);
  });

  const mixed = () => [
    taken({ id: "a", reference: "HELD", due_at: "2026-12-20T09:00:00Z" }),
    item({ id: "b", reference: "WATCHED", late: true, can_take: false, assignee_name: "Mali", status: "taken", due_at: "2026-12-20T06:00:00Z" }),
    item({ id: "c", reference: "STUCK", problem_reason: "system_down", due_at: "2026-12-20T07:30:00Z" }),
    item({ id: "d", reference: "SOON", due_at: "2026-12-20T07:40:00Z" }),
    item({ id: "e", reference: "NO-LIMIT", due_at: null }),
  ];
  const order = (ui: { container: Parameters<typeof elements>[0] }) => elements(ui.container).filter(e => e.tagName === "STRONG")
    .map(e => e.textContent).filter(t => /^[A-Z-]+$/.test(t));

  it("puts what I hold first, then what I can take by deadline, and what I only follow last", async () => {
    items = mixed();
    const ui = await open("en", ["ward_nurse"]);
    expect(order(ui)).toEqual(["HELD", "STUCK", "SOON", "NO-LIMIT", "WATCHED"]);
    expect(ui.fetcher.mock.calls.map(c => c[0])).toEqual(["/api/v2/workflow/start-options", "/api/v2/workflow/my-work?team=1"]);
    await ui.press("Only mine");
    expect(order(ui)).toEqual(["HELD"]);
    expect(ui.fetcher).toHaveBeenCalledTimes(2);
  });

  it.each(["ward_head", "acct_manager", "pharmacy_head"])("puts late, then stuck work first for %s", async role => {
    items = mixed();
    expect(order(await open("en", [role]))).toEqual(["WATCHED", "STUCK", "HELD", "SOON", "NO-LIMIT"]);
  });

  it("leaves a card where it was when I take it, so Done is on the card just tapped", async () => {
    items = mixed();
    answer = () => { items[3] = taken({ id: "d", reference: "SOON", due_at: "2026-12-20T07:40:00Z" }); return json(items[3]); };
    const ui = await open("en", ["ward_nurse"]);
    await ui.click(elements(ui.get("work-d")).find(e => e.tagName === "BUTTON")!);
    expect(order(ui)).toEqual(["HELD", "STUCK", "SOON", "NO-LIMIT", "WATCHED"]);
    expect(ui.focused().textContent).toBe("Done");
  });

  it("says when a list is full and may have left work out, and only then", async () => {
    const many = (n: number) => Array.from({ length: n }, (_, i) => item({ id: `w${i}`, reference: `AN68-${10000 + i}` }));
    items = many(199);
    let ui = await open();
    expect(ui.text()).not.toContain("There may be more");
    items = many(200);
    ui = await open();
    expect(ui.text()).toContain("Showing the 200 due first. There may be more, and finding looks only through these.");
    items = many(200);
    expect((await open("th")).text()).toContain("อาจมีมากกว่านี้");
  });

  it("says when nothing is mine and leads back to all of it", async () => {
    items = [item()];
    const ui = await open();
    await ui.press("Only mine");
    expect(ui.get("my-work-empty").textContent).toContain("You have not taken any work.");
    await ui.press("See all work");
    expect(ui.text()).toContain("AN68-00123");
  });

  it("reads in Thai", async () => {
    items = [taken({ late: true, round: 3 })];
    const ui = await open("th");
    for (const words of ["งานของฉัน", "งานทั้งหมด", "เฉพาะของฉัน", "สอนดูแลตัวเองที่บ้าน", "เกินเวลา", "กลับมาทำรอบที่ 3", "เสร็จแล้ว", "ติดปัญหา", "คืนงาน"]) expect(ui.text()).toContain(words);
    expect(ui.text()).not.toMatch(/Teach|Late|Done|Problem/);
  });
});

describe("starting a case", () => {
  const openForm = async (reply: (n: number) => Response | Promise<Response>) => {
    const ui = await open();
    ui.fetcher.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url.endsWith("/start-options")) return json(options);
      if (init?.method === "POST") {
        posts.push([url, JSON.parse(String(init.body))]);
        return reply(posts.length);
      }
      if (url.endsWith("/cases")) return json({ cases: [] });
      return json({ items, as_of: AS_OF });
    });
    Object.assign(FakeElement.prototype, { querySelector: () => null });
    await ui.press("Start a case");
    const inputType = (e: FakeElement) => (e as unknown as { type?: string }).type ?? e.getAttribute("type");
    const field = (match: (e: FakeElement) => boolean) => elements(ui.get("start-case")).find(match)!;
    const type = (value: string) => fire(field(e => e.tagName === "INPUT" && inputType(e) !== "radio"), "onChange", { target: { value } });
    const choose = (value: string) => fire(field(e => e.tagName === "SELECT"), "onChange", { target: { value } });
    const yes = () => fire(field(e => inputType(e) === "radio"), "onChange", { target: { checked: true } });
    const send = () => ui.click(field(e => e.getAttribute("type") === "submit"));
    const poll = async () => {
      await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "start-options"] }); });
      await settle();
    };
    return { ...ui, type, choose, yes, send, poll };
  };

  it("asks for everything before sending, so a scanner's Enter cannot start a half-filled case", async () => {
    const ui = await openForm(() => json({ case_id: "c9", created: true }));
    await ui.type("สมชาย");
    await ui.send();
    expect(posts).toEqual([]);
    for (const words of ["Choose a site.", "Use only letters", "Choose yes or no."]) expect(ui.text()).toContain(words);
    await ui.type(" AN68-00200 ");
    await ui.choose("HQ-2");
    await ui.yes();
    await ui.send();
    expect(posts).toEqual([["/api/v2/workflow/cases", {
      key: "discharge", reference: "AN68-00200", site_code: "HQ-2", facts: { insured: true }, event_key: expect.stringMatching(/^[0-9a-f-]{36}$/),
    }]]);
    expect(ui.focused().textContent).toContain("Case AN68-00200 started at Riverside.");
  });

  it("puts the cursor in the admission number at once, with Latin letters and digits on the keyboard", async () => {
    const ui = await open();
    await ui.press("Start a case");
    // A phone opens its keyboard only for a focus inside the tap itself.
    const field = ui.focused();
    expect([field.tagName, field.getAttribute("inputMode") ?? field.getAttribute("inputmode")]).toEqual(["INPUT", "url"]);
  });

  it("writes a small letter as the capital that will be saved", async () => {
    const ui = await openForm(() => json({ case_id: "c9", created: true }));
    await ui.type("an68-00200");
    await ui.choose("HQ-2");
    await ui.yes();
    await ui.send();
    expect(ui.focused().textContent).toContain("Case AN68-00200 started at Riverside.");
    expect(ui.text()).not.toMatch(/gone to the teams|supervisor/);
  });

  it("warns the ward which teams need cover without suggesting the case failed", async () => {
    const ui = await openForm(() => json({ case_id: "c9", created: true, needs_staff: needsStaff }));
    await ui.type("AN1");
    await ui.choose("HQ-2");
    await ui.yes();
    await ui.send();
    const receipt = ui.get("my-work-notice");
    expect(receipt.getAttribute("role")).toBe("alert");
    for (const text of ["Case AN1 started at Riverside.", "Prepare take-home medicine", "Sign the summary", "supervisor"]) expect(receipt.textContent).toContain(text);
    expect(receipt.textContent).not.toContain("gone to the teams");
    ui.button("Cancel this case");
  });

  it.each([["before", true], ["after", true], ["after", false]] as const)("keeps a safe staffing alert when a pause arrives %s the start receipt (created %s)", async (when, created) => {
    let finish = (_: Response) => {};
    const ui = await openForm(() => new Promise<Response>(resolve => { finish = resolve; }));
    const confirm = async () => {
      await act(async () => finish(json({ case_id: "c9", created, needs_staff: needsStaff })));
      await settle();
    };
    await ui.type("AN1");
    await ui.choose("HQ-2");
    await ui.yes();
    await ui.send();
    if (when === "after") await confirm();
    options = paused;
    await ui.poll();
    if (when === "before") await confirm();
    const receipt = ui.get("my-work-notice");
    expect(receipt.getAttribute("role")).toBe("alert");
    expect(receipt.textContent).toContain(created ? "Case started." : "No second case was made.");
    expect(receipt.textContent).toMatch(/cover.*Open cases.*supervisor/);
    expect(ui.text()).not.toMatch(/AN1|Riverside|Prepare take-home medicine|Sign the summary|Cancel this case/);
    expect(posts).toHaveLength(1);
    options = { ...START, sites: [START.sites[0]] };
    await ui.press("Check again");
    expect(ui.text()).not.toMatch(/AN1|Riverside|Prepare take-home medicine|Sign the summary|Cancel this case/);
  });

  it("repeats an unanswered start with the same key and the same values", async () => {
    const ui = await openForm(n => n === 1 ? json({ error: "internal_error" }, 500) : json({ case_id: "c9", created: false }));
    await ui.type("AN1");
    await ui.choose("HQ-1");
    await ui.yes();
    await ui.send();
    expect(ui.text()).toContain("The server has not confirmed this.");
    expect(elements(ui.get("start-case")).find(e => e.tagName === "INPUT")!.hasAttribute("readOnly")).toBe(true);
    await ui.send();
    expect(posts).toHaveLength(2);
    expect(posts[1]).toEqual(posts[0]);
    expect(ui.text()).toContain("A case for AN1 already existed at Head office.");
    expect(ui.text()).not.toContain("already has an open case");
    expect(elements(ui.container).some(e => e.textContent === "Cancel this case")).toBe(false);
  });

  it("keeps the request frozen on a timeout response", async () => {
    const ui = await openForm(() => json({ error: "timeout" }, 408));
    await ui.type("AN1");
    await ui.choose("HQ-2");
    await ui.yes();
    await ui.send();
    expect(ui.get("start-case").textContent).toContain("case may already be open");
  });

  it.each([["invalid_facts", 400], ["work_forbidden", 403]] as const)("keeps the original uncertain start after a retry fails with %s", async (code,status) => {
    const ui = await openForm(n => n === 1 ? json({ error: "internal_error" }, 500) : n === 2 ? json({error:code},status) : json({case_id:"c9",created:false}));
    await ui.type("AN1");
    await ui.choose("HQ-2");
    await ui.yes();
    await ui.send();
    await ui.send();
    expect(ui.get("start-case").textContent).toMatch(/case may already be open.*supervisor/);
    expect(elements(ui.get("start-case")).find(e => e.tagName === "INPUT")!.hasAttribute("readOnly")).toBe(true);
    await ui.send();
    expect(posts).toEqual([posts[0], posts[0], posts[0]]);
    expect(ui.text()).toContain("No second case was made.");
  });

  it("hides the admission but preserves uncertainty when the last workflow disappears", async () => {
    const ui = await openForm(n => n === 1 ? json({ error: "internal_error" }, 500) : json({case_id:"c9",created:false}));
    await ui.type("AN1");
    await ui.choose("HQ-2");
    await ui.yes();
    await ui.send();
    options = { ...START, workflows: [], sites: [] };
    await ui.poll();
    expect(ui.get("start-case").textContent).toMatch(/case may already be open.*supervisor/);
    expect(ui.get("start-case").textContent).not.toMatch(/AN1|Riverside/);
    expect(elements(ui.get("start-case")).some(e => e.tagName === "INPUT" || e.getAttribute("type") === "submit")).toBe(false);
    options = START;
    await ui.poll();
    expect(posts).toHaveLength(1);
    await ui.send();
    expect(posts).toEqual([posts[0], posts[0]]);
    expect(ui.text()).toContain("No second case was made.");
  });

  it("recognizes a workflow resumed before the pause refusal could be checked", async () => {
    const ui = await openForm(() => json({ error: "workflow_paused" }, 409));
    await ui.type("AN1");
    await ui.choose("HQ-1");
    await ui.yes();
    await ui.send();
    expect(ui.text()).not.toContain("This workflow is paused.");
    expect(ui.text()).toContain("The workflow is available again.");
    expect(posts).toHaveLength(1);
  });

  it("checks the workflow again on opening a stale page before the nurse fills it out", async () => {
    const ui = await open();
    options = paused;
    await ui.press("Start a case");
    expect(ui.text()).toContain("The steps are wrong and are being corrected");
    expect(elements(ui.container).some(e => e.tagName === "INPUT")).toBe(false);
    expect(posts).toEqual([]);
  });

  it("refreshes a pause refusal, keeps the form through an offline check and retries only after resume", async () => {
    const ui = await openForm(n => n === 1 ? json({ error: "workflow_paused" }, 409) : json({ case_id: "c9", created: true }));
    await ui.type("AN1");
    await ui.choose("HQ-2");
    await ui.yes();
    options = paused;
    await ui.send();
    expect(ui.text()).toContain("The steps are wrong and are being corrected");
    expect(elements(ui.container).some(e => e.getAttribute("type") === "submit")).toBe(false);
    ui.fetcher.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    await ui.press("Check again");
    expect(ui.text()).toContain("The server has not confirmed");
    options = START;
    await ui.press("Check again");
    expect(ui.text()).not.toMatch(/paused|The server has not confirmed/);
    expect(posts).toHaveLength(1);
    await ui.send();
    expect(posts).toHaveLength(2);
    expect(posts[1]).toEqual(posts[0]);
    expect(ui.text()).toContain("Case AN1 started at Riverside.");
  });

  it("will not send a saved number to another branch when access changes during a pause", async () => {
    const ui = await openForm(() => json({ error: "workflow_paused" }, 409));
    await ui.type("AN1");
    await ui.choose("HQ-2");
    await ui.yes();
    options = paused;
    await ui.send();
    options = { ...START, sites: [START.sites[0]] };
    await ui.press("Check again");
    expect(ui.text()).toContain("This workflow or branch is no longer available");
    expect(elements(ui.get("start-case")).some(e => e.tagName === "INPUT" || e.getAttribute("type") === "submit")).toBe(false);
    expect(posts).toHaveLength(1);
  });

  it.each(["retry", "poll"])("keeps a lost start visible when a %s confirms the pause", async how => {
    const ui = await openForm(n => {
      if (n === 1) return json({ error: "internal_error" }, 500);
      if (options.paused.length) return json({ error: "workflow_paused" }, 409);
      return json({ case_id: "c9", created: false });
    });
    await ui.type("AN1");
    await ui.choose("HQ-2");
    await ui.yes();
    await ui.send();
    options = paused;
    if (how === "retry") await ui.send();
    else await ui.poll();
    expect(ui.get("start-case").textContent).toMatch(/case may already be open.*Open cases.*supervisor/);
    expect(ui.text()).not.toMatch(/Start new ones the usual manual way|Carry on the usual manual way/);
    expect(elements(ui.get("start-case")).some(e => e.tagName === "INPUT" || e.getAttribute("type") === "submit")).toBe(false);
    await ui.press("Open cases");
    expect(ui.get("start-case").textContent).toContain("case may already be open");
    options = START;
    await ui.press("Check again");
    expect(ui.get("start-case").textContent).toContain("case may already be open");
    expect(posts).toHaveLength(how === "retry" ? 2 : 1);
    await ui.send();
    expect(posts).toHaveLength(how === "retry" ? 3 : 2);
    expect(posts.at(-1)).toEqual(posts[0]);
    expect(ui.text()).toContain("No second case was made.");
    expect(ui.text()).not.toContain("case may already be open");
  });

  it("holds an uncertain start through a pause, even when the status check is offline", async () => {
    const ui = await openForm(n => {
      if (n === 1) return json({ error: "internal_error" }, 500);
      if (n === 2) {
        ui.fetcher.mockRejectedValueOnce(new TypeError("Failed to fetch"));
        return json({ error: "workflow_paused" }, 409);
      }
      return json({ case_id: "c9", created: false, needs_staff: needsStaff });
    });
    await ui.type("AN1");
    await ui.choose("HQ-2");
    await ui.yes();
    await ui.send();
    await ui.send();
    expect(ui.text()).toContain("The server has not confirmed");
    expect(ui.get("start-case").textContent).toMatch(/paused.*case may already be open.*Open cases.*supervisor/);
    expect(ui.text()).not.toContain("Carry on the usual manual way");
    expect(elements(ui.get("start-case")).find(e => e.getAttribute("type") === "submit")?.hasAttribute("disabled")).toBe(true);
    options = paused;
    await ui.press("Check again");
    expect(ui.get("start-case").textContent).toContain("case may already be open");
    options = START;
    await ui.press("Check again");
    expect(elements(ui.get("start-case")).find(e => e.tagName === "INPUT")!.hasAttribute("readOnly")).toBe(true);
    await ui.send();
    expect(posts).toEqual([posts[0], posts[0], posts[0]]);
    expect(ui.text()).toContain("No second case was made.");
    expect(ui.text()).toContain("Prepare take-home medicine");
  });

  it("says the open case has a different answer when the insurance answer differs", async () => {
    const ui = await openForm(() => json({ error: "case_facts_differ" }, 409));
    await ui.type("AN1");
    await ui.choose("HQ-1");
    await ui.yes();
    await ui.send();
    expect(ui.text()).toContain("already has an open case with a different answer");
  });
});

describe("cancelling a case", () => {
  const openCase = (patch: Partial<OpenCase> = {}): OpenCase => ({
    id: "c9", reference: "AN68-00200", workflow_th: "กลับบ้าน", workflow_en: "Discharge", site_code: "HQ-1", site_name: "Head office", opened_at: "2026-12-20T06:50:00Z",
    opened_by_name: "Mali", progress: "none", held: 0, needs_staff: [], refusal: null, closed_at: null, reversible: [], ...patch,
  });
  let cases: OpenCase[];
  beforeEach(() => { cases = []; });
  /** My work with the case routes, and the answer to a cancel. */
  const openCases = async (reply: () => Response | Promise<Response> = () => { cases = []; return json({ case_id: "c9", reference: "AN68-00200" }); }, locale: "th" | "en" = "en") => {
    options = { ...START, workflows: [{ ...START.workflows[0], facts: [] }], sites: [] };
    const ui = await open(locale);
    ui.fetcher.mockImplementation(async (url: string, init?: RequestInit) => {
      const path = url.replace("/api/v2/workflow/", "");
      if (init?.method === "POST") {
        posts.push([path, JSON.parse(String(init.body))]);
        return path === "cases" ? json({ case_id: "c9", created: true }) : reply();
      }
      if (path === "start-options") return json(options);
      return path === "cases" ? json({ cases }) : json({ items, as_of: AS_OF });
    });
    Object.assign(FakeElement.prototype, { querySelector: () => null });
    return ui;
  };

  it("lets a nurse who typed the wrong number cancel from the message that says it started", async () => {
    const ui = await openCases();
    await ui.press("Start a case");
    await fire(elements(ui.get("start-case")).find(e => e.tagName === "INPUT")!, "onChange", { target: { value: "AN68-00200" } });
    cases = [openCase(), openCase({ id: "c1", reference: "AN68-00001" })];
    await ui.click(elements(ui.get("start-case")).find(e => e.getAttribute("type") === "submit")!);
    expect(ui.get("my-work-notice").textContent).toContain("AN68-00200");
    await ui.press("Cancel this case");
    expect(ui.focused().textContent).toBe("Why cancel AN68-00200?");
    for (const label of ["Wrong number", "The patient is staying", "Moved to another hospital", "The patient died", "Something else"]) ui.button(label);
    await ui.press("Wrong number");
    expect(posts.at(-1)).toEqual(["cases/cancel", { id: "c9", reason: "wrong_number", progress: "none" }]);
    expect(ui.focused().textContent).toBe("Case AN68-00200 is cancelled. The number can be started again.");
  });

  it("forgets the number and Cancel action from a start receipt on access loss", async () => {
    const ui = await openCases();
    await ui.press("Start a case");
    await fire(elements(ui.get("start-case")).find(e => e.tagName === "INPUT")!, "onChange", { target: { value: "AN68-00200" } });
    await ui.click(elements(ui.get("start-case")).find(e => e.getAttribute("type") === "submit")!);
    ui.button("Cancel this case");
    ui.fetcher.mockResolvedValueOnce(json({ error: "work_forbidden" }, 403));
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "my-work"] }); });
    await settle();
    expect(ui.text()).not.toMatch(/AN68|Cancel this case/);
  });

  it("lists open cases with who started them, and says why one cannot be cancelled here", async () => {
    cases = [openCase({ held: 2 }), openCase({ id: "c2", reference: "AN2", progress: "started", refusal: "case_in_progress" }),
      openCase({ id: "c3", reference: "AN3", progress: "money", refusal: "case_money_taken" })];
    const ui = await openCases();
    await ui.press("Open cases");
    expect(ui.get("case-c9").textContent).toContain("Started by Mali, 13:50");
    expect(ui.get("case-c9").textContent).toContain("2 people are working on it now");
    expect(ui.get("case-c2").textContent).toContain("Ask the ward head");
    expect(ui.get("case-c3").textContent).toContain("accounting manager");
    expect(["c2", "c3"].map(id => elements(ui.get("case-" + id)).some(e => e.tagName === "BUTTON"))).toEqual([false, false]);
    expect(ui.fetcher.mock.calls.every(([url]) => !String(url).includes("AN"))).toBe(true);
  });

  it("shows the Thai staffing warning in open cases until the team can take the work", async () => {
    cases = [openCase({ needs_staff: needsStaff })];
    const ui = await openCases(undefined, "th");
    await ui.press("เคสที่เปิดอยู่");
    const card = ui.get("case-c9");
    for (const words of ["เตรียมยากลับบ้าน", "ลงนามสรุปการรักษา", "แจ้งหัวหน้า"]) expect(card.textContent).toContain(words);
    cases = [openCase({ needs_staff: [] })];
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "cases"] }); });
    await settle();
    expect(card.textContent).not.toMatch(/เตรียมยากลับบ้าน|ลงนามสรุปการรักษา|แจ้งหัวหน้า/);
  });

  it("retires the start receipt on a successful update limited to another branch", async () => {
    const ui = await openCases();
    options = { ...options, sites: [START.sites[0]] };
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "start-options"] }); });
    await settle();
    await ui.press("Start a case");
    await fire(elements(ui.get("start-case")).find(e => e.tagName === "INPUT")!, "onChange", { target: { value: "AN68-00200" } });
    await ui.click(elements(ui.get("start-case")).find(e => e.getAttribute("type") === "submit")!);
    ui.button("Cancel this case");
    options = { ...options, sites: [START.sites[1]] };
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow"] }); });
    await settle();
    expect(ui.text()).not.toMatch(/AN68|Cancel this case/);
  });

  it("gives the releasing nurse the code for a covered ward with no head, without any action", async () => {
    cases = [openCase({ id: "a0b2c3d4-0000-4000-8000-000000000001", closed_at: AS_OF, refusal: "work_changed" })];
    const ui = await openCases();
    await ui.press("Open cases");
    expect(ui.text()).toContain("A0B2C3D4");
    expect(ui.text()).toContain("Give this code to the person covering your ward head");
    expect(ui.text()).not.toMatch(/Cancel case|Reverse a finished step/);
  });

  it.each([["started", "Finished steps must be done again"], ["claim", "The claim has already been sent"], ["money", "Settle the money first"]] as const)(
    "warns first when a case is at %s", async (progress, words) => {
      cases = [openCase({ progress })];
      const ui = await openCases();
      await ui.press("Open cases");
      expect(ui.text()).not.toContain(words);
      await ui.press("Cancel case");
      expect(ui.text()).toContain(words);
      await ui.press("Back");
      expect(ui.focused()).toBe(ui.button("Cancel case"));
      expect(posts).toEqual([]);
    });

  it("shows the new state, and asks again, when the case moved on meanwhile", async () => {
    cases = [openCase()];
    const ui = await openCases(() => { cases = [openCase({ progress: "claim" })]; return json({ error: "work_changed" }, 409); });
    await ui.press("Open cases");
    await ui.press("Cancel case");
    expect(ui.text()).not.toContain("The claim has already been sent");
    await ui.press("The patient is staying");
    expect(ui.focused().getAttribute("role")).toBe("alert");
    expect(ui.text()).toContain("The claim has already been sent");
    await ui.press("The patient is staying");
    expect(posts.at(-1)).toEqual(["cases/cancel", { id: "c9", reason: "patient_stays", progress: "claim" }]);
  });

  it("finds one number among many, without sending it", async () => {
    cases = Array.from({ length: 12 }, (_, n) => openCase({ id: "c" + n, reference: "AN68-001" + String(n).padStart(2, "0") }));
    const ui = await openCases();
    await ui.press("Open cases");
    const asked = ui.fetcher.mock.calls.length;
    await fire(elements(ui.container).find(e => e.tagName === "INPUT")!, "onChange", { target: { value: "an68-00111" } });
    expect(elements(ui.container).filter(e => e.getAttribute("data-testid")?.startsWith("case-")).map(e => e.getAttribute("data-testid"))).toEqual(["case-c11"]);
    expect(ui.fetcher.mock.calls).toHaveLength(asked);
  });

  const paid = { id: "w7", attempt: 0, step_key: "collect", step_th: "เก็บเงิน", step_en: "Collect payment", name: "Nok", at: "2026-12-20T06:55:00Z" };
  it("finds a case without the dash even next to a hidden number, and sends one reversal on a double press", async () => {
    cases = [openCase({ reversible: [paid], progress: "money" }), ...[1, 2, 3].map(n => openCase({ id: "h" + n, reference: null, refusal: "work_not_found", reversible: [paid] }))];
    let reply = (_: Response) => {};
    const ui = await openCases(() => new Promise<Response>(resolve => { reply = resolve; }), "th");
    await ui.press("เคสที่เปิดอยู่");
    await fire(elements(ui.container).find(e => e.tagName === "INPUT")!, "onChange", { target: { value: "an6800200" } });
    expect(ui.text()).not.toContain("ไม่แสดงเลขที่");
    await ui.press("ย้อนขั้นตอนที่กดเสร็จ");
    expect(ui.focused().textContent).toContain("เก็บเงิน");
    ui.button("ยังไม่ได้รับเงิน");
    ui.button("คืนเงินให้ผู้ป่วยแล้ว");
    const wrong = ui.button("รับเงินผิดยอด จะแก้ให้ถูก");
    await ui.click(wrong);
    await ui.click(wrong);
    expect(posts).toEqual([["work/reverse", { id: "w7", attempt: 0, reason: "to_correct" }]]);
    expect(ui.text()).not.toContain("ย้อนขั้นตอน AN68-00200 แล้ว");
    cases = [];
    await act(async () => reply(json(item({ ...paid, reference: "AN68-00200", status: "taken", assignee_name: "Nok" }))));
    await settle();
    expect(ui.focused().textContent).toContain("Nok รับงานนี้อีกครั้ง");
  });
  it("lets the accounting manager reverse a payment, after saying what really happened", async () => {
    cases = [openCase({ progress: "money", held: 1, reversible: [{ ...paid, attempt: 2 }] })];
    const ui = await openCases(() => json(item({ id: "w7", reference: "AN68-00200", step_key: "collect", step_en: "Collect payment", status: "taken", assignee_name: "Nok" })));
    await ui.press("Open cases");
    await ui.press("Reverse a finished step");
    expect(ui.focused().textContent).toBe("Reverse “Collect payment”, finished by Nok, 13:55. What really happened?");
    expect(ui.text()).toContain("The work that followed is taken back, and whoever has it is told.");
    expect(posts).toEqual([]);
    await ui.press("Back");
    expect(ui.focused()).toBe(ui.button("Reverse a finished step"));
    await ui.press("Reverse a finished step");
    await ui.press("No money was taken");
    expect(posts).toEqual([["work/reverse", { id: "w7", attempt: 2, reason: "not_done" }]]);
    expect(ui.focused().textContent).toBe("AN68-00200 · Collect payment: reversed. Nok has it again. If they are not here, hand it over under My team.");
  });

  it("retries a lost reversal response once with the same payment attempt", async () => {
    cases = [openCase({ reversible: [{ ...paid, attempt: 2 }] })];
    const ui = await openCases(() => {
      if (posts.length === 1) throw new TypeError("Failed to fetch");
      cases = [];
      return json(taken({ ...paid, assignee_name: "Nok" }));
    });
    await ui.press("Open cases");
    await ui.press("Reverse a finished step");
    await ui.press("No money was taken");
    await settle();
    const request = ["work/reverse", { id: "w7", attempt: 2, reason: "not_done" }];
    expect(posts).toEqual([request, request]);
    expect(ui.get("my-work-notice").textContent).toContain("Nok has it again");
  });

  it("asks which step when there are several, and confirms one that nothing outside depends on", async () => {
    cases = [openCase({ id: "a0b2c3d4-0000-4000-8000-000000000001", refusal: "work_not_found", reference: null, reversible: [{ ...paid, id: "w8", step_key: "teach", step_en: "Teach home care" }, { ...paid, id: "w9", step_key: "summary", step_en: "Sign the summary", name: null }] })];
    const ui = await openCases(() => json({ ...item({ id: "w9", step_key: "summary", step_en: "Sign the summary" }), reference: null, case_id: null }));
    await ui.press("Open cases");
    const card = ui.get(`case-${cases[0].id}`);
    expect(card.textContent).toContain("Number not shown");
    expect(card.textContent).not.toMatch(/Cancel case|no longer here/);
    await ui.press("Reverse a finished step");
    expect(ui.focused().textContent).toBe("Which step was marked Done by mistake?");
    await ui.press("Sign the summary · no name on record, 13:55");
    expect(ui.focused().textContent).toBe("Reverse “Sign the summary”, finished by no name on record, 13:55?");
    const code = elements(card).find(e => e.tagName === "INPUT")!;
    await fire(code, "onChange", { target: { value: "A0B2C3D5" } });
    await ui.press("Yes, reverse it");
    expect(posts).toEqual([]);
    await fire(code, "onChange", { target: { value: "A0B2C3D4" } });
    await ui.press("Yes, reverse it");
    expect(posts).toEqual([["work/reverse", { id: "w9", attempt: 0, case_code: "A0B2C3D4" }]]);
    expect(ui.focused().textContent).toBe("Sign the summary: reversed. It is back with the team.");
  });

  it("says what to do outside the system once the patient has gone home", async () => {
    cases = [openCase({ progress: "money", reversible: [paid] })];
    const ui = await openCases(() => { cases = []; return json({ error: "patient_released" }, 409); });
    await ui.press("Open cases");
    await ui.press("Reverse a finished step");
    await ui.press("No money was taken");
    expect(ui.focused().textContent).toBe("The patient has already gone home, so this cannot be reversed here. Correct the payment or claim in the HIS, then contact the patient or the insurer.");
  });

  it.each(["th", "en"] as const)("explains a blocked bill reversal and retires the stale choice (%s)", async locale => {
    cases = [openCase({ reversible: [{ ...paid, step_key: "bill", step_th: "ปิดบิล", step_en: "Close the bill" }] })];
    const ui = await openCases(() => { cases = [openCase({ progress: "money" })]; return json({ error: "settle_later_work" }, 409); }, locale);
    const th = locale === "th";
    const reverse = th ? "ย้อนขั้นตอนที่กดเสร็จ" : "Reverse a finished step";
    await ui.press(th ? "เคสที่เปิดอยู่" : "Open cases");
    await ui.press(reverse);
    expect(ui.focused().textContent).toContain(th ? "ปิดบิล" : "Close the bill");
    await ui.press(th ? "ยืนยันย้อนขั้นตอน" : "Yes, reverse it");
    expect(posts).toEqual([["work/reverse", { id: "w7", attempt: 0 }]]);
    expect(ui.text()).not.toContain(reverse);
    expect(ui.focused().getAttribute("role")).toBe("alert");
    expect(ui.focused().textContent).toBe(th ? "มีงานรับเงินหรือส่งเคลมค้างอยู่ ให้ฝ่ายการเงินตรวจสอบกับ HIS ก่อนย้อนขั้นตอน"
      : "A payment or claim is pending. Ask Finance to check the HIS before reversing this step.");
  });

  it("refreshes an empty list for new releases without leaving Open cases and lets a failed refresh retry", async () => {
    const ui = await openCases();
    await ui.press("Open cases");
    expect(ui.find("case-c9")).toBeNull();
    const queryKey = ["workflow", "cases"];
    expect(ui.client.getQueryCache().find({ queryKey, exact: false })?.options)
      .toMatchObject({ refetchInterval: 30_000, refetchOnReconnect: "always" });
    cases = [openCase({ closed_at: AS_OF, reversible: [{ ...paid, step_key: "release", step_en: "Release the patient" }] })];
    ui.fetcher.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    await act(async () => { await ui.client.refetchQueries({ queryKey }); });
    await settle();
    await ui.press("Try again");
    expect(ui.get("case-c9").textContent).toContain("Finished, 14:00");
    ui.button("Reverse a finished step");
  });

  it("hides previously loaded cases when a refresh denies access", async () => {
    cases = [openCase()];
    const ui = await openCases();
    await ui.press("Open cases");
    expect(ui.get("case-c9").textContent).toContain("AN68-00200");
    ui.fetcher.mockResolvedValueOnce(json({ error: "work_forbidden" }, 403));
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "cases"] }); });
    await settle();
    expect(ui.find("case-c9")).toBeNull();
  });

  it.each(["cases", "my-work"])("forgets a reversal receipt even if %s access returns", async list => {
    cases = [openCase({ reversible: [paid] })];
    const ui = await openCases(() => { cases = []; return json(taken({ ...paid, assignee_name: "Nok" })); });
    await ui.press("Open cases");
    await ui.press("Reverse a finished step");
    await ui.press("No money was taken");
    expect(ui.get("my-work-notice").textContent).toContain("Nok");
    ui.fetcher.mockResolvedValueOnce(json({ error: "work_forbidden" }, 403));
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", list] }); });
    await settle();
    expect(ui.text()).not.toMatch(/AN68|Nok/);
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", list] }); });
    await settle();
    expect(ui.text()).not.toMatch(/AN68|Nok/);
  });

  it.each(["cases", "my-work"])("ignores a pending reversal receipt after losing %s access", async list => {
    cases = [openCase({ reversible: [paid] })];
    let reply = (_: Response) => {};
    const ui = await openCases(() => new Promise<Response>(resolve => { reply = resolve; }));
    await ui.press("Open cases");
    await ui.press("Reverse a finished step");
    await ui.press("No money was taken");
    if (list === "my-work") await ui.press("Only mine");
    ui.fetcher.mockResolvedValueOnce(json({ error: "work_forbidden" }, 403));
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", list] }); });
    await settle();
    await act(async () => reply(json(taken({ ...paid, assignee_name: "Nok" }))));
    await settle();
    expect(ui.text()).not.toMatch(/AN68|Nok/);
  });

  it("keeps the confirmed payment attempt through a refresh and reloads after a refusal", async () => {
    cases = [openCase({ reversible: [{ ...paid, attempt: 1 }] })];
    const ui = await openCases(() => { cases = []; return json({ error: "work_changed" }, 409); });
    await ui.press("Open cases");
    await ui.press("Reverse a finished step");
    cases = [openCase({ reversible: [{ ...paid, attempt: 2, name: "Mali" }] })];
    ui.fetcher.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "cases"] }); });
    await settle();
    expect(ui.text()).toContain("finished by Nok");
    await ui.press("Try again");
    expect(ui.text()).toContain("finished by Nok");
    await ui.press("No money was taken");
    expect(posts).toEqual([["work/reverse", { id: "w7", attempt: 1, reason: "not_done" }]]);
    expect(ui.find("case-c9")).toBeNull();
    expect(ui.focused().textContent).toContain("This work has changed.");
  });

  it("shows a case that has ended only to reverse its release", async () => {
    cases = [openCase({ refusal: "work_changed", closed_at: "2026-12-20T06:58:00Z", reversible: [{ ...paid, step_key: "release", step_en: "Release the patient" }] })];
    const ui = await openCases();
    await ui.press("Open cases");
    expect(ui.get("case-c9").textContent).toContain("Finished, 13:58");
    expect(elements(ui.get("case-c9")).filter(e => e.tagName === "BUTTON").map(e => e.textContent)).toEqual(["Reverse a finished step"]);
    await ui.press("Reverse a finished step");
    for (const label of ["The patient is still on the ward", "The patient is back"]) ui.button(label);
  });

  it("keeps cancelled work first until the person who had it confirms", async () => {
    const gone = taken({ id: "w9", reference: "GONE", status: "cancelled", can_finish: false, cancelled: { name: "Wipa", at: "2026-12-20T06:40:00Z", reason: "died" } });
    items = [item(), gone];
    const ui = await open();
    ui.fetcher.mockImplementation(async (url: string, init?: RequestInit) => {
      if (init?.method !== "POST") return json({ items, as_of: AS_OF });
      posts.push([url.replace("/api/v2/workflow/", ""), JSON.parse(String(init.body))]);
      items = [item()];
      return json({ id: "w9" });
    });
    expect(elements(ui.container).filter(e => e.getAttribute("data-testid")?.startsWith("work-")).map(e => e.getAttribute("data-testid"))).toEqual(["work-w9", "work-w1"]);
    expect(ui.get("work-w9").textContent).toContain("Cancelled by Wipa, 13:40");
    expect(ui.get("work-w9").textContent).toContain("The patient died");
    expect(elements(ui.get("work-w9")).filter(e => e.tagName === "BUTTON").map(e => e.textContent)).toEqual(["Got it"]);
    await ui.press("Got it");
    expect(posts).toEqual([["work/seen", { id: "w9" }]]);
    expect(ui.find("work-w9")).toBeNull();
  });

  it("reads in Thai", async () => {
    cases = [openCase({ progress: "claim", held: 1 })];
    const ui = await openCases(undefined, "th");
    await ui.press("เคสที่เปิดอยู่");
    await ui.press("ยกเลิกเคส");
    for (const words of ["เริ่มโดย Mali", "ส่งเคลมไปแล้ว", "เลขผิด", "ผู้ป่วยยังไม่กลับบ้าน", "ผู้ป่วยเสียชีวิต", "ย้อนกลับ"]) expect(ui.text()).toContain(words);
    expect(ui.text()).not.toMatch(/Cancel|Started|claim/);
  });
});

describe("handing work over", () => {
  const unread = (patch: Partial<TeamItem> = {}): TeamItem => ({ ...item({ can_take: false, can_pass: true }), ...patch });
  const labels = (ui: Awaited<ReturnType<typeof open>>, id: string) => elements(ui.get(id)).filter(e => e.tagName === "BUTTON").map(e => e.textContent);
  beforeEach(() => { options = { ...START, leads: true }; });

  it("filters queued work in server order and searches within that selection", async () => {
    team = [unread({ id: "z" }), unread({ id: "b", status: "taken", assignee_name: null }),
      unread({ id: "a", reference: null, case_id: null, can_pass: false }), unread({ id: "c", reference: "AN68-00456" })];
    const ui = await open();
    await ui.press("My team");
    await ui.press("Unassigned (3)");
    const shown = () => elements(ui.container).map(e => e.getAttribute("data-testid") ?? "").filter(t => /^team-/.test(t));
    expect(shown()).toEqual(["team-z", "team-a", "team-c"]);
    expect(labels(ui, "team-a")).toEqual([]);
    await fire(elements(ui.container).find(e => e.tagName === "INPUT")!, "onChange", { target: { value: "00123" } });
    expect(shown()).toEqual(["team-z"]);
    await ui.press("All");
    expect(shown()).toEqual(["team-z", "team-b"]);
  });

  it("keeps the selection and confirmation focus after handing over the last queued task", async () => {
    team = [unread({ attempt: 2 })];
    people = { holder: null, holder_name: null, people: [{ id: "u-dao", name: "Dao" }] };
    answer = () => { team = [unread({ attempt: 2, status: "taken", assignee_name: "Dao" })]; return json(team[0]); };
    const ui = await open();
    await ui.press("My team");
    await ui.press("Unassigned (1)");
    await ui.press("Hand over");
    await ui.press("Dao");
    expect(posts).toEqual([["work/pass", { id: "w1", attempt: 2, to: "u-dao", holder: null }]]);
    expect(ui.focused().textContent).toContain("handed to Dao");
    expect(ui.button("Unassigned (0)").getAttribute("aria-pressed")).toBe("true");
    expect(ui.text()).toContain("No unassigned work in this list.");
    expect(ui.text()).not.toContain("Dao has it");
    await ui.press("All");
    expect(ui.get("team-w1").textContent).toContain("Dao has it");
    ui.fetcher.mockResolvedValueOnce(json({ error: "forbidden" }, 403));
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "team"] }); });
    await settle();
    expect(ui.text()).not.toMatch(/AN68|Dao/);
  });

  it("keeps partial and stale warnings visible with the Thai queue filter", async () => {
    team = [unread()];
    const ui = await open("th");
    await ui.press("งานของทีม");
    await ui.press("ยังไม่มีคนรับ (1)");
    team = Array.from({ length: 500 }, (_, n) => unread({ id: String(n), status: n ? "taken" : "queued" }));
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "team"] }); });
    await settle();
    online = false;
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "team"] }); });
    await settle();
    expect(ui.get("may-be-cut").textContent).toContain("500");
    expect(ui.text()).toContain("อาจไม่ใช่ล่าสุด");
    expect(ui.button("ยังไม่มีคนรับ (1)").getAttribute("aria-pressed")).toBe("true");
  });

  it.each(["team", "people"])("hides cached handover details after the %s refresh denies access", async list => {
    team = [unread()];
    people = { holder: "u-mali", holder_name: "Mali", people: [{ id: "u-dao", name: "Dao" }] };
    const ui = await open();
    await ui.press("My team");
    await ui.press("Hand over");
    expect(ui.text()).toContain("Mali has it now.");
    ui.button("Dao");
    online = false;
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", list] }); });
    await settle();
    expect(ui.text()).toContain("out of date");
    ui.button("Dao");
    online = true;
    ui.fetcher.mockResolvedValueOnce(json({ error: "forbidden" }, list === "team" ? 403 : 401));
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", list] }); });
    await settle();
    expect(ui.text()).not.toMatch(/Mali|Dao|Back to the team|out of date/);
    ui.button("Try again");
    if (list === "team") {
      expect(ui.find("pass-on")).toBeNull();
      expect(ui.text()).not.toMatch(/AN68|Unassigned|Open:|Late:/);
    }
    online = false;
    await ui.press("Try again");
    expect(ui.text()).not.toMatch(/Mali|Dao|Back to the team|out of date/);
    online = true;
    await ui.press("Try again");
    if (list === "team") await ui.press("Hand over");
    ui.button("Dao");
  });

  it("closes an open picker when the team refresh withdraws handover permission", async () => {
    team = [unread()];
    people = { holder: null, holder_name: null, people: [{ id: "u-dao", name: "Dao" }] };
    const ui = await open();
    await ui.press("My team");
    await ui.press("Hand over");
    ui.button("Dao");
    team = [unread({ can_pass: false })];
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "team"] }); });
    await settle();
    expect(labels(ui, "team-w1")).toEqual([]);
    expect(ui.find("pass-on")).toBeNull();
  });

  it("leaves the team list as soon as the server says this person no longer leads a team", async () => {
    team = [unread()];
    people = { holder: "u-mali", holder_name: "Mali", people: [{ id: "u-dao", name: "Dao" }] };
    const ui = await open();
    await ui.press("My team");
    await ui.press("Hand over");
    ui.button("Dao");
    options = { ...options, leads: false };
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "start-options"] }); });
    await settle();
    expect(ui.text()).not.toMatch(/AN68|Mali|Dao|My team/);
    expect(ui.button("All work").getAttribute("aria-pressed")).toBe("true");
  });

  it.each(["people", "pass"])("drops a head's cached team card and picker on work_not_found from %s, even if refetch fails", async path => {
    items = [item({ can_pass: true, late: true })];
    team = [unread()];
    people = { holder: "u-mali", holder_name: "Mali", people: [{ id: "u-dao", name: "Dao" }] };
    const ui = await open();
    await ui.press("My team");
    await ui.press("Hand over");
    ui.button("Dao");
    ui.fetcher.mockClear();
    ui.fetcher.mockResolvedValueOnce(json({ error: "work_not_found" }, 404));
    online = false;
    if (path === "pass") await ui.press("Dao");
    else {
      await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "people"] }); });
      await settle();
    }
    expect(ui.find("team-w1")).toBeNull();
    expect(ui.text()).not.toMatch(/AN68|Mali|Dao|Back to the team/);
    expect(ui.text()).toContain("This work is no longer here.");
    const urls = ui.fetcher.mock.calls.map(([url]) => url);
    for (const end of ["/team", "/my-work?team=1", "/start-options"]) expect(urls.some(url => url.endsWith(end))).toBe(true);
    await ui.press("All work");
    expect(ui.text()).not.toMatch(/AN68|Mali|Dao/);
  });

  it("lets a head pass on work that someone left, to a named person", async () => {
    team = [unread({ attempt: 3, status: "taken", late: true, assignee_name: "Mali", taken_at: AS_OF })];
    people = { holder: "u-mali", holder_name: "Mali", people: [{ id: "u-dao", name: "Dao" }] };
    answer = () => { team = []; return json(unread({ attempt: 3, status: "taken", assignee_name: "Dao" })); };
    const ui = await open();
    await ui.press("My team");
    expect(ui.get("team-w1").textContent).toMatch(/AN68-00123.*Late.*Mali has it/);
    await ui.press("Hand over");
    expect(ui.focused().textContent).toBe("Hand over to whom?");
    await ui.press("Dao");
    expect(posts).toEqual([["work/pass", { id: "w1", attempt: 3, to: "u-dao", holder: "u-mali" }]]);
    expect(ui.focused().textContent).toBe("AN68-00123 · Teach home care: handed to Dao.");
  });

  it("puts it back with the team, and not when nobody has it", async () => {
    team = [unread({ status: "taken", assignee_name: "Mali" })];
    people = { holder: "u-mali", holder_name: "Mali", people: [] };
    answer = () => json(unread());
    const ui = await open();
    await ui.press("My team");
    await ui.press("Hand over");
    expect(ui.text()).toContain("Nobody else at this branch can do this work.");
    people = { holder: null, holder_name: null, people: [] };
    await ui.press("Back to the team");
    expect(posts).toEqual([["work/pass", { id: "w1", attempt: 0, to: null, holder: "u-mali" }]]);
    expect(ui.focused().textContent).toContain("back with the team");
    await ui.press("Hand over");
    expect(labels(ui, "team-w1")).toEqual(["Back"]);
  });

  it("closes the handover and gets fresh holder choices when the same work is reopened", async () => {
    team = [unread({ attempt: 1 })];
    people = { holder: "u-mali", holder_name: "Mali", people: [{ id: "u-dao", name: "Dao" }] };
    const ui = await open();
    await ui.press("My team");
    await ui.press("Hand over");
    expect(ui.text()).toContain("Mali has it now.");
    team = [unread({ attempt: 2 })];
    people = { holder: null, holder_name: null, people: [] };
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "team"] }); });
    await settle();
    expect(ui.find("pass-on")).toBeNull();
    await ui.press("Hand over");
    expect(ui.client.getQueryData(["workflow", "people", "w1", 2])).toEqual(people);
    expect(labels(ui, "team-w1")).toEqual(["Back"]);
    expect(posts).toEqual([]);
  });

  it("shows who has it now when it was taken meanwhile", async () => {
    team = [unread()];
    people = { holder: null, holder_name: null, people: [{ id: "u-dao", name: "Dao" }] };
    answer = () => { people = { ...people, holder: "u-mali", holder_name: "Mali" }; return json({ error: "work_changed" }, 409); };
    const ui = await open();
    await ui.press("My team");
    await ui.press("Hand over");
    expect(ui.text()).toContain("Nobody has it now.");
    await ui.press("Dao");
    expect(ui.focused().getAttribute("role")).toBe("alert");
    expect(ui.text()).toContain("Mali has it now.");
  });

  it("gives an owner the step, branch and holder without the number", async () => {
    team = [unread({ reference: null, case_id: null, status: "taken", assignee_name: "Mali" })];
    const ui = await open();
    await ui.press("My team");
    expect(ui.get("team-w1").textContent).toMatch(/Teach home care.*Head office.*Mali has it/);
    expect(ui.text()).toContain("Numbers show only on work you may do yourself.");
    expect(ui.text()).not.toMatch(/AN68|No\. /);
  });

  it("keeps the name typed above the team's work after a hand-over", async () => {
    team = [..."abcd"].map((id, n) => unread({ id, reference: "AN68-0" + n, status: "taken", assignee_name: n < 2 ? "Mali" : "Dao" }));
    people = { holder: "u-mali", holder_name: "Mali", people: [{ id: "u-dao", name: "Dao" }] };
    answer = () => json(unread({ id: "a", assignee_name: "Dao", status: "taken" }));
    const ui = await open();
    await ui.press("My team");
    const shown = () => elements(ui.container).map(e => e.getAttribute("data-testid") ?? "").filter(t => /^team-/.test(t));
    await fire(elements(ui.container).find(e => e.tagName === "INPUT")!, "onChange", { target: { value: "mali" } });
    expect(shown()).toEqual(["team-a", "team-b"]);
    await ui.press("Hand over");
    await ui.press("Dao");
    expect(shown()).toEqual(["team-a", "team-b"]);
  });

  it("has no team list for people without a team", async () => {
    options = START;
    const ui = await open();
    expect(elements(ui.container).some(e => e.textContent === "My team")).toBe(false);
  });

  it("offers it on a late card in the head's own list too", async () => {
    items = [item({ attempt: 2, status: "taken", late: true, can_take: false, can_pass: true, assignee_name: "Mali" }), item({ id: "w2" })];
    people = { holder: "u-mali", holder_name: "Mali", people: [{ id: "u-dao", name: "Dao" }] };
    answer = () => json(unread({ attempt: 2, status: "taken", assignee_name: "Dao" }));
    const ui = await open();
    expect([labels(ui, "work-w1"), labels(ui, "work-w2")]).toEqual([["Hand over"], ["Take"]]);
    await ui.press("Hand over");
    await ui.press("Dao");
    expect(posts).toEqual([["work/pass", { id: "w1", attempt: 2, to: "u-dao", holder: "u-mali" }]]);
  });

  it("gives back a whole shift in one go, and says what nobody else can do", async () => {
    items = [taken({ step_key: "collect" }), taken({ id: "w2", reference: "AN2", step_key: "send" }), item({ id: "w3", reference: "AN3" })];
    answer = () => { items = []; return json({ released: 2, alone: 1 }); };
    const ui = await open();
    await ui.press("Only mine");
    await ui.press("Give back all my work (2)");
    expect(posts).toEqual([]);
    expect(ui.text()).toContain("The next person must check the HIS for payments and claims.");
    await ui.press("Yes, give back 2");
    expect(posts).toEqual([["work/release-all", {}]]);
    expect(ui.focused().textContent).toBe("Given back to the team: 2. Nobody else at this branch can do 1 of them. Tell your supervisor.");
  });

  it("tells the person it was taken from, and the person it was given to", async () => {
    items = [item({ can_take: false, status: "taken", assignee_name: "Dao", moved }),
      taken({ id: "w2", handover: { given: { name: "Wipa", at: AS_OF }, reversed: null, answers: [{ name_th: "มีประกัน", name_en: "Insured", value: false }], from: [], back: null } })];
    answer = () => { items = []; return json({ id: "w1" }); };
    const ui = await open();
    expect(ui.get("work-w1").textContent).toContain("Wipa handed this to Dao, 14:00");
    expect(ui.get("work-w2").textContent).toContain("Handed to you by Wipa, 14:00");
    expect(ui.get("work-w2").textContent).toContain("Insured: no");
    await ui.press("Got it");
    expect(posts).toEqual([["work/seen", { id: "w1", event_id: moved.event_id }]]);
    expect(ui.find("work-w1")).toBeNull();
  });

  it("keeps a second move visible when an older Got it succeeds but its refetch fails", async () => {
    items = [item({ can_take: false, status: "taken", moved })];
    let reply = (_: Response) => {};
    answer = () => new Promise<Response>(resolve => { reply = resolve; });
    const ui = await open();
    await ui.press("Got it");
    const later = { ...moved, event_id: "c5160000-0000-4000-8000-000000000004", to: "Nok" };
    items = [item({ can_take: false, status: "taken", moved: later })];
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "my-work"] }); });
    await settle();
    expect(ui.text()).toContain("handed this to Nok");
    online = false;
    await act(async () => reply(json({ id: "w1" })));
    await settle();
    expect(ui.text()).toContain("handed this to Nok");
    expect(ui.text()).not.toContain("Confirmed.");
    expect(posts).toEqual([["work/seen", { id: "w1", event_id: moved.event_id }]]);
    online = true;
    answer = () => { items = []; return json({ id: "w1" }); };
    await ui.press("Got it");
    expect(posts[1]).toEqual(["work/seen", { id: "w1", event_id: later.event_id }]);
    expect(ui.find("work-w1")).toBeNull();
  });

  it("drops an open problem question when the same work moves away", async () => {
    items = [taken()];
    const ui = await open();
    await ui.press("Problem");
    items = [item({ can_take: false, status: "taken", moved })];
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "my-work"] }); });
    await settle();
    expect(labels(ui, "work-w1")).toEqual(["Got it"]);
  });

  it("replaces a stale ward Done with the stop notice after finance reverses payment", async () => {
    const release = { step_key: "release", step_th: "ให้ผู้ป่วยกลับบ้าน", step_en: "Release the patient" };
    items = [taken(release)];
    const ui = await open("th");
    answer = () => {
      items = [item({ ...release, status: "withdrawn", can_take: false,
        moved: { ...moved, to: null, waits_for: { step_th: "เก็บเงินส่วนผู้ป่วย", step_en: "Collect the patient share" } } })];
      return json({ error: "work_changed" }, 409);
    };
    await ui.press("เสร็จแล้ว");
    expect(posts).toEqual([["work/finish", { id: "w1", attempt: 0, outcome: "done" }]]);
    expect(ui.get("my-work-notice").getAttribute("role")).toBe("alert");
    expect(ui.get("work-w1").textContent).toContain("หยุดทำงานนี้ไว้ก่อน Wipa ย้อนขั้น “เก็บเงินส่วนผู้ป่วย”");
    expect(labels(ui, "work-w1")).toEqual(["รับทราบ"]);
  });

  it("stops only the refused ward step when its refresh fails, until a fresh list arrives", async () => {
    const release = { step_key: "release", step_th: "ให้ผู้ป่วยกลับบ้าน", step_en: "Release the patient" };
    const other = item({ id: "w2", case_id: "c2", reference: "DEMO-2" });
    items = [taken(release), other];
    const ui = await open("th");
    answer = () => { online = false; return json({ error: "work_changed" }, 409); };
    await ui.press("เสร็จแล้ว");
    expect(labels(ui, "work-w1")).toEqual([]);
    expect(ui.get("work-w1").textContent).toContain("หยุดทำงานนี้ไว้ก่อน");
    expect(labels(ui, "work-w2")).toEqual(["รับงาน"]);
    await ui.press("เฉพาะของฉัน");
    expect(ui.get("work-w1").textContent).toContain("หยุดทำงานนี้ไว้ก่อน");
    await ui.press("งานทั้งหมด");
    await ui.press("ลองใหม่");
    expect(labels(ui, "work-w1")).toEqual([]);
    online = true;
    items = [item({ ...release, status: "withdrawn", can_take: false,
      moved: { ...moved, to: null, waits_for: { step_th: "เก็บเงิน", step_en: "Collect payment" } } }), other];
    await ui.press("ลองใหม่");
    expect(ui.get("work-w1").textContent).toContain("Wipa ย้อนขั้น");
    expect(labels(ui, "work-w1")).toEqual(["รับทราบ"]);
    expect(posts).toEqual([["work/finish", { id: "w1", attempt: 0, outcome: "done" }]]);
  });

  it("stops a refused Take on work given back to the team until a fresh list arrives", async () => {
    const queued = item({ attempt: 2, moved: { ...moved, to: null } });
    items = [queued];
    const ui = await open();
    expect(labels(ui, "work-w1")).toEqual(["Take", "Got it"]);
    answer = () => { online = false; return json({ error: "work_changed" }, 409); };
    await ui.press("Take");
    expect(labels(ui, "work-w1")).toEqual([]);
    expect(ui.get("work-w1").textContent).toContain("Stop this work for now");
    online = true;
    items = [{ ...queued, attempt: 3, status: "taken", can_take: false, assignee_name: "Dao" }];
    await ui.press("Try again");
    expect(labels(ui, "work-w1")).toEqual(["Got it"]);
    expect(posts).toEqual([["work/take", { id: "w1", attempt: 2 }]]);
  });

  it("keeps a later move on the same queued attempt when an earlier Take is refused", async () => {
    items = [item({ attempt: 2, moved: { ...moved, to: null } })];
    let reply = (_: Response) => {};
    answer = () => new Promise<Response>(resolve => { reply = resolve; });
    const ui = await open();
    await ui.press("Take");
    const later = { ...moved, event_id: "c5160000-0000-4000-8000-000000000004", to: null, name: "Nok" };
    items = [item({ attempt: 2, can_take: false, moved: later })];
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "my-work"] }); });
    await settle();
    online = false;
    await act(async () => reply(json({ error: "work_changed" }, 409)));
    await settle();
    expect(ui.get("work-w1").textContent).toContain("Nok gave this back to the team");
    expect(labels(ui, "work-w1")).toEqual(["Got it"]);
  });

  it("retires the refused action even when the user changed tabs while waiting", async () => {
    items = [taken()];
    let reply = (_: Response) => {};
    answer = () => new Promise<Response>(resolve => { reply = resolve; });
    const ui = await open();
    await ui.press("Done");
    await ui.press("Only mine");
    online = false;
    await act(async () => reply(json({ error: "work_changed" }, 409)));
    await settle();
    expect(ui.get("work-w1").textContent).toContain("Stop this work for now");
    expect(labels(ui, "work-w1")).toEqual([]);
    expect(posts).toHaveLength(1);
  });

  it.each(["handover", "undo"] as const)("keeps a newer %s if the earlier action's refusal arrives last", async kind => {
    items = [taken()];
    let reply = (_: Response) => {};
    answer = () => new Promise<Response>(resolve => { reply = resolve; });
    const ui = await open();
    await ui.press("Give back");
    items = [kind === "handover" ? item({ can_take: false, status: "taken", moved })
      : taken({ status: "done", can_finish: false, undo_until: "2026-12-20T07:05:00Z" })];
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "my-work"] }); });
    await settle();
    if (kind === "undo") await ui.press("Only mine");
    const actions = kind === "undo" ? ["Undo"] : ["Got it"];
    expect(labels(ui, "work-w1")).toEqual(actions);
    online = false;
    await act(async () => reply(json({ error: "work_changed" }, 409)));
    await settle();
    expect(labels(ui, "work-w1")).toEqual(actions);
    if (kind === "handover") expect(ui.get("work-w1").textContent).toContain("handed this to Dao");
  });

  it("keeps a denied list hidden while a prior refusal triggers a slow, failed refresh", async () => {
    items = [taken()];
    let reply = (_: Response) => {};
    answer = () => new Promise<Response>(resolve => { reply = resolve; });
    const ui = await open();
    await ui.press("Done");
    ui.fetcher.mockResolvedValueOnce(json({ error: "work_forbidden" }, 403));
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "my-work"] }); });
    await settle();
    expect(ui.text()).toContain("You cannot see this work list.");
    let refreshed = (_: Response) => {};
    ui.fetcher.mockImplementationOnce(() => new Promise<Response>(resolve => { refreshed = resolve; }));
    await act(async () => reply(json({ error: "work_changed" }, 409)));
    await settle();
    expect(ui.text()).toContain("You cannot see this work list.");
    await act(async () => refreshed(json({ error: "unavailable" }, 503)));
    await settle();
    expect(ui.text()).not.toContain("AN68-00123");
    expect(ui.text()).toContain("You cannot see this work list.");
  });

  it("tells the nurse to stop, and the cashier why the payment is back", async () => {
    items = [item({ can_take: false, status: "withdrawn", moved: { ...moved, to: null, waits_for: { step_th: "เก็บเงิน", step_en: "Collect payment" } } }),
      taken({ id: "w2", step_key: "collect", handover: { given: null, reversed: { name: "Wipa", at: AS_OF, reason: "not_done" }, answers: [], from: [], back: null } })];
    const ui = await open();
    expect(ui.get("work-w1").textContent).toContain("Stop this work for now. Wipa reversed “Collect payment”, 14:00. It comes back when that step is done.");
    expect(elements(ui.get("work-w1")).filter(e => e.tagName === "BUTTON").map(e => e.textContent)).toEqual(["Got it"]);
    expect(ui.get("work-w2").textContent).toContain("Wipa reversed Done, 14:00 · No money was taken");
    answer = () => { items = []; return json({ id: "w1" }); };
    await ui.press("Got it");
    expect(posts).toEqual([["work/seen", { id: "w1", event_id: moved.event_id }]]);
  });
});

describe("undoing Done", () => {
  const until = "2026-12-20T07:05:00Z";
  it("offers it with the message, which names the case, and gives the work back to the same person", async () => {
    items = [taken({ attempt: 1 })];
    const finished = taken({ attempt: 1, status: "done", can_finish: false, undo_until: until });
    answer = path => { items = path === "work/finish" ? [finished] : [taken()]; return json(path === "work/finish" ? finished : taken()); };
    const ui = await open();
    await ui.press("Done");
    expect(ui.focused().textContent).toBe("AN68-00123 · Teach home care: done");
    expect(ui.find("work-w1")).toBeNull();
    await ui.press("Undo");
    expect(posts).toEqual([["work/finish", { id: "w1", attempt: 1, outcome: "done" }], ["work/undo", { id: "w1", attempt: 1 }]]);
    expect(ui.focused()).toBe(ui.button("Done"));
  });

  it("keeps the button while time is left when undoing fails, and says who can still reverse it", async () => {
    items = [taken()];
    const finished = taken({ status: "done", can_finish: false, undo_until: until, supervisor: { role_th: "ผู้จัดการฝ่ายบัญชี", role_en: "Accounting manager" } });
    answer = path => { items = [finished]; return path === "work/finish" ? json(finished) : json({ error: "undo_too_late" }, 409); };
    const ui = await open();
    await ui.press("Done");
    await ui.press("Undo");
    expect(ui.focused().textContent).toBe("It is too late to undo: time has run out, or someone has the next step. This role can reverse it under Open cases: Accounting manager.");
    answer = () => { throw new TypeError("Failed to fetch"); };
    await ui.press("Undo");
    expect(ui.focused().textContent).toContain("The server has not confirmed this.");
    const { onlineManager } = await import("@tanstack/react-query");
    await act(async () => onlineManager.setOnline(false));
    await ui.press("Undo");
    expect(ui.text()).toContain("Nothing was saved.");
    await act(async () => onlineManager.setOnline(true));
    await settle();
    expect(ui.text()).not.toContain("Nothing was saved.");
    answer = () => json(taken());
    await ui.press("Undo");
    expect(ui.text()).toContain("Undone.");
  });

  it("retires the Done receipt when a fresh list withdraws Undo", async () => {
    items = [taken()];
    answer = () => {
      items = [taken({ status: "done", can_finish: false, undo_until: until })];
      return json(items[0]);
    };
    const ui = await open();
    await ui.press("Done");
    ui.button("Undo");
    items = [];
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "my-work"] }); });
    await settle();
    expect(ui.text()).not.toMatch(/AN68|Undo/);
  });

  it("retires a refused Undo from Only mine even if the new list cannot be fetched", async () => {
    items = [taken({ attempt: 3, status: "done", can_finish: false, undo_until: until })];
    answer = () => { online = false; return json({ error: "work_changed" }, 409); };
    const ui = await open();
    await ui.press("Only mine");
    await ui.press("Undo");
    expect(posts).toEqual([["work/undo", { id: "w1", attempt: 3 }]]);
    expect(ui.get("my-work-notice").textContent).toContain("This work has changed.");
    expect(elements(ui.container).some(e => e.textContent === "Undo")).toBe(false);
  });

  it("takes the button away when the time is up", async () => {
    items = [taken()];
    const finished = taken({ status: "done", can_finish: false, undo_until: AS_OF });
    answer = path => { items = path === "work/finish" ? [finished] : []; return path === "work/finish" ? json(finished) : json({ error: "undo_too_late" }, 409); };
    const ui = await open();
    await ui.press("Done");
    await ui.press("Undo");
    expect(elements(ui.container).some(e => e.textContent === "Undo")).toBe(false);
    expect(ui.focused().textContent).toContain("This role can reverse it under Open cases: owner or administrator.");
  });

  it("keeps it in Only mine after a reload", async () => {
    items = [taken({ status: "done", can_finish: false, undo_until: until })];
    const ui = await open();
    expect(ui.text()).toContain("Nothing is waiting right now.");
    await ui.press("Only mine");
    expect(ui.get("work-w1").textContent).toContain("You can undo this until 14:05");
    ui.button("Undo");
  });

  it("asks first whether the money was really not taken", async () => {
    items = [taken({ step_key: "collect", status: "done", can_finish: false, undo_until: until })];
    answer = () => json(taken({ step_key: "collect" }));
    const ui = await open();
    await ui.press("Only mine");
    await ui.press("Undo");
    expect(posts).toEqual([]);
    expect(ui.focused().textContent).toBe("Was no money taken from the patient?");
    await ui.press("It was taken, keep Done");
    expect(posts).toEqual([]);
    await ui.press("Undo");
    await ui.press("Right, no money was taken");
    expect(posts).toEqual([["work/undo", { id: "w1", attempt: 0, not_done: true }]]);
  });

  it("says who has the work after too many rounds", async () => {
    items = [taken()];
    answer = () => { items = []; return json(taken({ status: "done", can_finish: false, passed_to: { role_th: "ผู้จัดการบัญชี", role_en: "Accounting manager" } })); };
    const ui = await open();
    await ui.press("Done");
    expect(ui.focused().textContent).toContain("It has come back too often, so it went to: Accounting manager.");
  });
});

describe("finding work", () => {
  const ids = (ui: Awaited<ReturnType<typeof open>>) => elements(ui.container).map(e => e.getAttribute("data-testid") ?? "").filter(t => /^work-w/.test(t));
  it("finds a number by typing or scanning, and Enter goes to the card without pressing anything", async () => {
    items = Array.from({ length: 6 }, (_, n) => item({ id: "w" + n, reference: "AN68-0010" + n }));
    const ui = await open();
    const field = elements(ui.container).find(e => e.tagName === "INPUT")!;
    const asked = ui.fetcher.mock.calls.length;
    await fire(field, "onChange", { target: { value: " an68-00104" } });
    expect(ids(ui)).toEqual(["work-w4"]);
    let focused = "";
    Object.assign(FakeElement.prototype, { querySelector(this: FakeElement) {
      const card = elements(this).find(e => e.tagName === "LI");
      return card && { focus: () => { focused = card.getAttribute("data-testid")!; }, scrollIntoView() {} };
    } });
    // @ts-expect-error fire() types only the common handlers
    await fire(field, "onKeyDown", { key: "Enter", preventDefault() {} });
    expect(focused).toBe("work-w4");
    expect([posts.length, ui.fetcher.mock.calls.length]).toEqual([0, asked]);
    await fire(field, "onChange", { target: { value: "NOPE" } });
    expect(ui.text()).toContain("None of your work has this number.");
  });

  it("finds a number without its dash or slash, and the exact one first", async () => {
    items = ["AN68-00104", "AN6-800104", "VN/12-3", "AN68-00109"].map((reference, n) => item({ id: "w" + n, reference }));
    const ui = await open();
    const type = (value: string) => fire(elements(ui.container).find(e => e.tagName === "INPUT")!, "onChange", { target: { value } });
    for (const [typed, found] of [["an6800109", ["work-w3"]], ["vn123", ["work-w2"]], ["an6800104", ["work-w0", "work-w1"]], ["AN68-00104", ["work-w0"]], ["an68 00109", ["work-w3"]]] as const) {
      await type(typed);
      expect(ids(ui)).toEqual(found);
    }
  });

  it("offers a search with one task too when the hospital has many open cases", async () => {
    const field = (ui: Awaited<ReturnType<typeof open>>) => elements(ui.container).filter(e => e.tagName === "INPUT").length;
    items = [item()];
    expect(field(await open())).toBe(0);
    options = { ...START, many_cases: true };
    const ui = await open();
    expect(field(ui)).toBe(1);
    await fire(elements(ui.container).find(e => e.tagName === "INPUT")!, "onChange", { target: { value: "AN9" } });
    expect(ui.text()).toContain("None of your work has this number.");
  });

  it("drops the offline message when the signal is back", async () => {
    items = [item()];
    const ui = await open();
    const { onlineManager } = await import("@tanstack/react-query");
    await act(async () => onlineManager.setOnline(false));
    await ui.press("Take");
    expect(ui.text()).toContain("Nothing was saved.");
    await act(async () => onlineManager.setOnline(true));
    await settle();
    expect(ui.text()).not.toContain("Nothing was saved.");
  });

  it("offers Start only to people with something to start, and says when it is paused", async () => {
    options = { ...START, workflows: [], sites: [], paused: [{ key: "discharge", name_th: "กลับบ้าน", name_en: "Discharge", reason: "system_down" }] };
    const ui = await open();
    expect(elements(ui.container).some(e => e.textContent === "Start a case")).toBe(false);
    expect(ui.text()).toContain("Discharge is paused: A system is down. Open cases continue as usual. For new cases, check that no case was opened before starting manually.");
  });
});

describe("who sees the page", () => {
  const nurse = buildAccess({ role: "member", roles: ["ward_nurse"], permissions: ["work:access", "notifications:access"], default_home: "/my-work" });
  const other = buildAccess({ role: "member", roles: ["member"], permissions: ["dashboard:access"] });

  it("lists My work for work access only", () => {
    expect(nurse.home).toBe("/my-work");
    expect(railLinks(nurse, true).map(l => l.to)).toEqual(["/my-work", "/erp"]);
    expect(menuEntries("ward_nurse", nurse).map(e => e.to)).toEqual(["/my-work"]);
    expect(railLinks(other, false).map(l => l.to)).not.toContain("/my-work");
    expect(menuEntries("member", other).map(e => e.to)).not.toContain("/my-work");
    expect(erpHubPaths(other)).not.toContain("/my-work");
    expect(other.canPath("/my-work")).toBe(false);
  });

  it("keeps the workflows module's actions apart: editing is not approving", () => {
    const editor = buildAccess({ role: "member", permissions: ["workflows:access", "workflows:edit"] });
    expect([editor.can("workflows"), editor.can("workflows", "edit"), editor.can("workflows", "approve")]).toEqual([true, true, false]);
    expect(nurse.can("workflows")).toBe(false);
    expect(buildAccess({ role: "owner", roles: ["owner"], permissions: [] }).can("workflows", "approve")).toBe(true);
  });

  it.each([["work_queued", "You have new work."], ["work_late", "Work is late."], ["work_cancelled", "Work you had was cancelled."]])("opens My work from a %s alert", async (event, title) => {
    const opened = vi.fn();
    const row = { id: "n1", kind: "notification", event, title: "stored text", created_at: AS_OF };
    const ui = await mountAiPage(<PersonalInbox th={false} bots={[]} harness={false} myWork={opened} />, () => json({ items: [row] }),
      () => Object.assign(FakeElement.prototype, { showModal() {}, close() {} }));
    const body = ui.container.ownerDocument!.body;
    await ui.click(elements(body).find(e => e.getAttribute("aria-haspopup") === "dialog")!);
    expect(body.textContent).toContain(title);
    await ui.click(elements(body).find(e => e.tagName === "BUTTON" && e.textContent === "Open my work")!);
    expect(opened).toHaveBeenCalledOnce();
  });
});

describe("reading the server's answer", () => {
  it.each([
    ["a missing field", { items: [{ ...item(), step_en: undefined }], as_of: AS_OF }],
    ["a link to another site", { items: [item({ link: "//evil.example/x" })], as_of: AS_OF }],
    ["an unknown problem reason", { items: [{ ...item(), problem_reason: "bored" }], as_of: AS_OF }],
    ["a move without its event", { items: [{ ...item(), moved: { ...moved, event_id: undefined } }], as_of: AS_OF }],
    ["a malformed move event", { items: [item({ moved: { ...moved, event_id: "bad-id" } })], as_of: AS_OF }],
    ["no time", { items: [] }],
  ])("refuses %s whole", async (_, body) => {
    vi.stubGlobal("fetch", async () => json(body));
    await expect(fetchMyWork()).rejects.toThrow("Invalid workflow reply");
  });

  it("reads stuck work without its reference", async () => {
    const { reference: _, ...stuck } = item({ triage: true });
    vi.stubGlobal("fetch", async () => json({ cases_open: 1, steps: [], stuck: [stuck] }));
    expect((await fetchWorkflowLive("discharge")).stuck[0].triage).toBe(true);
  });

  it("says a refusal in words, never the server's own text", () => {
    const refused = new HttpError(422, "own_change (HTTP 422)", "own_change");
    expect(workflowErrorText(refused, false)).toBe("You edited this. Someone else must publish it.");
    expect(workflowErrorText(new HttpError(500, "pg: secret", "internal_error"), true)).toBe("ยังไม่ได้รับการยืนยันจากเซิร์ฟเวอร์ ลองอีกครั้ง");
  });
});
