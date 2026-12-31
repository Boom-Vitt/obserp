import { act } from "react";
import { beforeEach, describe, expect, it } from "vitest";
import { railLinks } from "../components/AppShell";
import { AuthContext } from "../components/AuthGate";
import { buildAccess, erpHubPaths } from "../lib/access";
import { menuEntries } from "../lib/menu";
import type { WorkflowDefinition, WorkflowDraft, WorkflowRow } from "../lib/workflow";
import WorkflowSetupPage from "../routes/workflow/Setup";
import { FakeElement, fire, settle } from "./fakeDom";
import { elements, json, mountAiPage } from "./mountAiPage";
import { discharge } from "./workflowFixture";

const REFERENCE = "AN68-00123";
const row = (patch: Partial<WorkflowRow> = {}): WorkflowRow =>
  ({ key: "discharge", name_th: "เตรียมผู้ป่วยกลับบ้าน", name_en: "Discharge", live_version: 3, draft_version: 4, paused: false, paused_reason: null, cases_open: 5, ...patch });
const draftOf = (patch: Partial<WorkflowDraft> = {}): WorkflowDraft => ({
  version_id: "v4a", version: 4, status: "draft", definition: discharge(), problems: [], tested_at: "2026-12-20T03:00:00Z", editors: ["someone-else"], publishers: 2, updated_at: "2026-12-20T03:00:00Z", updated_by: "Wipa", live: discharge(), ...patch,
});
const roles = [["ar_claims_acct", "Claims officer", "เจ้าหน้าที่เคลม"], ["ward_head", "Ward head", "หัวหน้าหอผู้ป่วย"], ["cashier", "Cashier", "แคชเชียร์"]].map(([key, en, th]) => ({ key, en, th }));
const run = (insured: boolean, finished = true) => ({ facts: { insured }, finished, timeline: [
  { step: "summary", role: "practitioner", at_minute: 0, due_minute: 60, state: "late" },
  { step: "bill", role: "ipd_billing", at_minute: 30, due_minute: 50, state: "done" },
  { step: "check_pack", role: "ar_claims_acct", at_minute: 60, due_minute: insured ? 75 : null, state: insured ? "done" : "skipped" },
] });
const stuck = { id: "w1", case_id: "c1", reference: REFERENCE, workflow_key: "discharge", workflow_th: "กลับบ้าน", workflow_en: "Discharge", step_key: "send", step_th: "ส่งให้บริษัทประกัน",
  step_en: "Send to the insurer", recheck: false, role_key: "ar_claims_acct", role_th: "เจ้าหน้าที่เคลม", role_en: "Claims officer", site_code: null, site_name: null, status: "taken", round: 1, mine: false, assignee_name: "Mali",
  created_at: "2026-12-20T03:00:00Z", taken_at: "2026-12-20T03:05:00Z", due_at: "2026-12-20T03:10:00Z", late: true, triage: false, problem_reason: "system_down", place: "obserp", outcomes: [], link: null, can_take: false, can_finish: false };
const counts = (key: string, patch = {}) => ({ key, queued: 0, taken: 0, late: 0, triage: 0, problem: 0, oldest_at: null, ...patch });

let rows: WorkflowRow[];
let draft: WorkflowDraft;
let down: Set<string>;
let posts: [string, Record<string, unknown>][];
let answer: Record<string, (body: Record<string, unknown>) => Response>;
let gets: string[];
let live: unknown;
let metrics: unknown;
beforeEach(() => {
  rows = [row()];
  draft = draftOf();
  down = new Set();
  posts = [];
  gets = [];
  answer = {};
  live = { cases_open: 2, stuck: [stuck], steps: [counts("summary", { queued: 4 }), counts("send", { taken: 1, late: 1, problem: 1, oldest_at: "2026-12-20T03:00:00Z" })] };
  metrics = { cases_done: 12, cases_cancelled: 3, case_minutes_median: 95, steps: [
    { key: "summary", samples: 12, wait_minutes_median: 40, touch_minutes_median: 6, returned: 2, late: 3 },
    { key: "bill", samples: 0, wait_minutes_median: null, touch_minutes_median: null, returned: 0, late: 0 },
  ] };
});
const respond = (url: string, init?: RequestInit) => {
  if (url.startsWith("/api/v2/workspace/accounts")) return down.has("accounts") ? json({ error: "forbidden" }, 403) : json({ roles, members: [] });
  const path = url.replace("/api/v2/workflow/", "").split("?")[0];
  if (init?.method === "POST") {
    const body = JSON.parse(String(init.body));
    posts.push([path, body]);
    if (!answer[path]) return json({ error: "unexpected" }, 500);
    return answer[path](body);
  }
  gets.push(url);
  if (down.has(path)) return json({ error: "oops" }, 500);
  return json({ setup: { workflows: rows }, draft, live, metrics }[path] ?? {});
};
const OWNER = { role: "owner", roles: ["owner"], permissions: [] as string[] };
const open = async (session: { role: string; roles?: string[]; permissions: string[] } = OWNER, locale: "th" | "en" = "en") => {
  const value = { status: "authenticated" as const, ready: true, session: { authenticated: true, email: "a@example.com", user_id: "me", org_id: "o1", ...session }, signOut: async () => {}, landing: false, clearLanding: () => {} };
  const ui = await mountAiPage(<AuthContext.Provider value={value}><WorkflowSetupPage /></AuthContext.Provider>, respond, () => localStorage.setItem("obserp:locale", locale));
  const type = (id: string, value: string) => fire(ui.get(id), "onChange", { target: { value } });
  const tick = (id: string, checked: boolean) => fire(ui.get(id), "onChange", { target: { checked } });
  const saved = () => (posts.filter(([p]) => p === "draft").at(-1)![1].definition as WorkflowDefinition).steps;
  const step = (key: string) => saved().find((s) => s.key === key)!;
  const off = (id: string) => ui.get(id).hasAttribute("disabled");
  return { ...ui, type, tick, saved, step, off, text: () => ui.container.textContent, focused: () => ui.container.ownerDocument!.activeElement as FakeElement };
};
const saveAs = (id: string) => (body: Record<string, unknown>) => {
  draft = draftOf({ version_id: id, definition: body.definition as WorkflowDefinition, tested_at: null, editors: ["someone-else", "me"] });
  return json(draft);
};

describe("Design", () => {
  it("edits every setting of a step and saves the draft from the version it started with", async () => {
    answer.draft = saveAs("v4b");
    const ui = await open();
    await ui.click("box-teach");
    expect(ui.focused().textContent).toBe("Teach home care");
    await ui.type("set-name_en", "Teach the family");
    await ui.type("set-name_th", "สอนญาติ");
    await ui.type("set-role", "cashier");
    await ui.type("set-minutes", "45");
    await ui.type("set-escalate_role", "ward_head");
    await ui.type("set-when", "-insured");
    await ui.type("set-skill", "bill_check");
    await ui.type("outcome-done-en", "Taught");
    await ui.click("add-outcome");
    expect(ui.get("unsaved").textContent).toContain("unsaved changes");
    await ui.click("save-draft");
    expect(posts[0][0]).toBe("draft");
    expect(posts[0][1]).toMatchObject({ key: "discharge", base_version_id: "v4a" });
    expect(ui.step("teach")).toMatchObject({ name_en: "Teach the family", name_th: "สอนญาติ", role: "cashier", minutes: 45, escalate_role: "ward_head", when: { fact: "insured", is: false }, skill: "bill_check" });
    expect(ui.step("teach").outcomes.map((o) => o.name_en)).toEqual(["Taught", ""]);
    expect(ui.find("unsaved")).toBeNull();
    // Every save gives the draft a new id: the next one must start from it.
    await ui.type("set-minutes", "50");
    await ui.click("save-draft");
    expect(posts[1][1].base_version_id).toBe("v4b");
  });

  it("adds, connects, disconnects and removes a step from the list alone", async () => {
    answer.draft = saveAs("v4b");
    const ui = await open();
    await ui.click("open-medicine");
    await ui.click("add-step");
    await ui.type("set-name_en", "Weigh the patient");
    const key = elements(ui.get("step-list")).find((e) => e.tagName === "BUTTON" && e.textContent === "Weigh the patient")!.getAttribute("data-testid")!.slice(5);
    await ui.tick("after-summary", true);
    await ui.click("open-teach");
    await ui.tick(`after-${key}`, true);
    await ui.tick("after-medicine", false);
    await ui.click("save-draft");
    expect(ui.step(key).after).toEqual(["medicine", "summary"]);
    expect(ui.step("teach").after).toEqual([key]);
    await ui.click(`open-${key}`);
    await ui.click("remove-step");
    await ui.click("save-draft");
    expect(ui.saved()).toHaveLength(9);
    expect(ui.step("teach").after).toEqual(["medicine", "summary"]);
  });

  it("inserts between two boxes and connects boxes on the picture", async () => {
    answer.draft = saveAs("v4b");
    const ui = await open();
    await ui.click("insert-medicine-teach");
    const props = (el: FakeElement) => (el as unknown as Record<string, Record<string, (e: unknown) => void>>)[Object.keys(el).find((k) => k.startsWith("__reactProps$"))!];
    await act(async () => props(ui.get("connect-summary")).onPointerDown({ button: 0, pointerId: 1, currentTarget: {} }));
    await ui.click("box-teach");
    await ui.click("save-draft");
    const added = ui.saved().find((s) => s.key.startsWith("step_"))!;
    expect(added.after).toEqual(["medicine"]);
    expect(ui.step("teach").after).toEqual([added.key, "summary"]);
    await act(async () => props(ui.get("connect-release")).onPointerDown({ button: 0, pointerId: 1, currentTarget: {} }));
    await ui.click("box-medicine");
    expect(ui.text()).toContain("the steps would wait for each other in a circle");
    expect(ui.find("save-draft")).toBeNull();
  });

  it("lets a result send work back to an earlier step only, with a limit on the rounds", async () => {
    answer.draft = saveAs("v4b");
    const ui = await open();
    await ui.click("open-bill");
    const options = elements(ui.get("outcome-done-goto")).filter((e) => e.tagName === "OPTION").map((e) => e.getAttribute("value"));
    expect(options).toEqual(["", "medicine"]);
    await ui.type("outcome-done-goto", "medicine");
    await ui.click("open-medicine");
    expect(ui.get("keep-reason").textContent).toContain('"Close the bill" sends work back to this step');
    expect(ui.find("remove-step")).toBeNull();
    await ui.click("save-draft");
    expect(ui.step("bill").outcomes).toEqual([{ key: "done", name_th: "เสร็จแล้ว", name_en: "Done", goto: "medicine" }]);
    expect(ui.step("medicine").max_rounds).toBe(3);
  });

  it("hides unsafe return targets and rechecks, keeping the insurer's existing request", async () => {
    const ui = await open();
    const targets = (outcome = "done") => elements(ui.get(`outcome-${outcome}-goto`)).filter((e) => e.tagName === "OPTION").map((e) => e.getAttribute("value"));
    for (const key of ["send", "collect", "release"]) {
      await ui.click(`open-${key}`);
      expect(ui.find("add-recheck")).toBeNull();
      await ui.click("add-step");
      expect(targets()).toEqual([""]);
      await ui.click("remove-step");
    }
    await ui.click("open-teach");
    expect(targets()).toEqual([""]); // Billing can finish in parallel.
    await ui.click("open-record_reply");
    expect(targets("more_info")).toContain("check_pack");
  });

  it("explains in Thai how to keep the release reversible before saving", async () => {
    const ui = await open(OWNER, "th");
    await ui.click("open-release");
    await ui.click("add-step");
    expect(ui.get("problems-open").textContent).toContain("ก่อนให้ผู้ป่วยกลับบ้าน");
    await ui.type("set-block", "notify");
    expect(ui.find("problems-open")).toBeNull();
  });

  it("marks locked steps and keeps what protects them", async () => {
    const ui = await open();
    expect(ui.get("row-record_reply").textContent).toContain("Locked");
    expect(ui.get("row-teach").textContent).not.toContain("Locked");
    await ui.click("open-collect");
    expect(ui.get("locked-note").textContent).toContain("cannot be removed");
    expect(ui.find("remove-step")).toBeNull();
    expect(ui.find("set-block")).toBeNull();
    expect(ui.off("set-when")).toBe(true);
    expect(ui.off("set-outcomes")).toBe(true);
    expect(ui.off("after-record_reply")).toBe(true);
    expect(ui.off("after-bill")).toBe(false);
    expect(ui.off("set-minutes")).toBe(false);
    await ui.click("open-send");
    expect(ui.off("after-check_pack")).toBe(true);
  });

  it("shows conditions, loops and problems in words beside their step, in Thai too", async () => {
    draft = draftOf({ problems: [{ code: "missing_role", step: "teach" }, { code: "fact_dead_end", step: null }, { code: "something_new", step: "bill" }] });
    const ui = await open(OWNER, "th");
    expect(ui.get("row-teach").textContent).toContain("เลือกว่าใครทำ");
    expect(ui.get("row-bill").textContent).toContain("แจ้งผู้ดูแลระบบ");
    expect(ui.get("problems-general").textContent).toContain("ตรวจเงื่อนไขของขั้นตอน");
    expect(ui.get("row-check_pack").textContent).toContain("เฉพาะเมื่อมีประกัน");
    expect(ui.get("row-record_reply").textContent).toContain('ถ้า "ขอข้อมูลเพิ่ม" กลับไปที่: ตรวจชุดเอกสารเคลม');
    expect(ui.get("publish-blocked").textContent).toContain("แก้ปัญหา 3 ข้อก่อน");
    expect(ui.text()).not.toMatch(/missing_role|something_new/);
  });

  it("keeps the edits on screen when someone else saved first, and loads theirs only on request", async () => {
    answer.draft = () => { draft = draftOf({ ...draft, updated_by: "Wipa", updated_at: "2026-12-20T04:00:00Z" }); return json({ error: "draft_changed" }, 409); };
    const ui = await open();
    await ui.click("open-teach");
    await ui.type("set-name_en", "My wording");
    await ui.click("save-draft");
    expect(ui.get("setup-failed").textContent).toContain("Someone else changed this draft");
    expect(ui.get("setup-failed").textContent).toContain("Changed by Wipa, ");
    expect(ui.get("setup-failed").textContent).toContain("Your changes are still on this page");
    expect(ui.get("row-teach").textContent).toContain("My wording");
    const theirs = discharge();
    theirs.steps[3].name_en = "Their wording";
    draft = draftOf({ version_id: "v4z", definition: theirs });
    await ui.click("load-newer");
    await ui.click("confirm-no");
    expect(ui.get("row-teach").textContent).toContain("My wording");
    await ui.click("load-newer");
    await ui.click("confirm-yes");
    expect(ui.get("row-teach").textContent).toContain("Their wording");
    expect(ui.find("setup-failed")).toBeNull();
    answer.draft = saveAs("v5");
    await ui.type("set-minutes", "25");
    await ui.click("save-draft");
    expect(posts.at(-1)![1].base_version_id).toBe("v4z");
  });

  it("saves over the draft the edits began with, so a newer one that arrives meanwhile is refused and not overwritten", async () => {
    answer.draft = () => json({ error: "draft_changed" }, 409);
    const ui = await open();
    await ui.click("open-teach");
    await ui.type("set-minutes", "25");
    draft = draftOf({ version_id: "v4z" });
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "draft"] }); });
    await settle();
    await ui.type("set-minutes", "26");
    await ui.click("save-draft");
    expect(posts.at(-1)![1].base_version_id).toBe("v4a");
  });

  it("asks before another workflow replaces unsaved edits", async () => {
    rows = [row(), row({ key: "expense_approval", name_en: "Expense approval" })];
    const ui = await open();
    await ui.click("open-teach");
    await ui.type("set-minutes", "25");
    await ui.type("workflow-picker", "expense_approval");
    expect(ui.get("setup-confirm").textContent).toContain("Your changes will be lost");
    await ui.click("confirm-no");
    expect(ui.find("unsaved")).not.toBeNull();
    await ui.type("workflow-picker", "expense_approval");
    await ui.click("confirm-yes");
    expect(gets.at(-1)).toContain("draft?key=expense_approval");
    expect(ui.find("unsaved")).toBeNull();
  });

  it("offers only roles already in use, and says so, when the role list is refused", async () => {
    down.add("accounts");
    const ui = await open();
    await ui.click("open-teach");
    expect(ui.get("roles-limited").textContent).toContain("did not load");
    expect(ui.get("set-role").textContent).toContain("ward nurse");
  });
});

describe("a recheck by a second person", () => {
  const withRecheck = () => {
    const d = discharge();
    d.steps.find((s) => s.key === "send")!.after = ["again"];
    d.steps.splice(5, 0, { ...d.steps[4], key: "again", recheck_of: "check_pack", name_th: "ตรวจซ้ำชุดเคลม", name_en: "Recheck the pack", after: ["check_pack"], locked: false,
      outcomes: [{ key: "correct", name_th: "ถูกต้อง", name_en: "Correct" }, { key: "send_back", name_th: "ส่งกลับแก้ไข", name_en: "Send back", goto: "check_pack" }] });
    return d;
  };

  it("is added to a step with one press, explained before and after", async () => {
    answer.draft = saveAs("v4b");
    const ui = await open();
    await ui.click("open-check_pack");
    expect(ui.get("recheck-offer").textContent).toContain("Whoever finished this step cannot do the recheck");
    await ui.click("add-recheck");
    expect(ui.focused().textContent).toBe("Recheck: Check the claim pack");
    expect(ui.get("recheck-note").textContent).toContain("A second person checks: Check the claim pack");
    expect(ui.get("recheck-note").textContent).toContain("goes to the owner and admins");
    // Its two results are fixed, and it stays a task.
    expect([ui.find("set-block"), ui.find("add-outcome"), ui.find("set-skill")]).toEqual([null, null, null]);
    expect(ui.off("after-check_pack")).toBe(true);
    await ui.type("set-role", "cashier");
    await ui.click("save-draft");
    const added = ui.saved().find((s) => s.recheck_of)!;
    expect(added).toMatchObject({ recheck_of: "check_pack", role: "cashier", after: ["check_pack"] });
    expect(ui.step("send").after).toEqual([added.key]);
    expect(ui.saved().filter((s) => s.key !== added.key).every((s) => !("recheck_of" in s))).toBe(true);
    await ui.click("open-check_pack");
    expect(ui.find("add-recheck")).toBeNull();
    await ui.click("open-recheck");
    expect(ui.focused().textContent).toBe("Recheck: Check the claim pack");
  });

  it.each([["th", "ตรวจซ้ำโดยคนที่สอง", "คนที่สองตรวจ: ตรวจชุดเอกสารเคลม"], ["en", "Recheck by a second person", "A second person checks: Check the claim pack"]] as const)(
    "is marked in Design, Test and Live (%s)", async (locale, label, words) => {
      draft = draftOf({ definition: withRecheck(), live: withRecheck() });
      live = { cases_open: 1, stuck: [{ ...stuck, step_key: "again", recheck: true, status: "queued", late: false, problem_reason: null, triage: true }], steps: [counts("again", { queued: 1, triage: 1 })] };
      answer.test = () => json({ ok: true, runs: [{ facts: { insured: true }, finished: true, timeline: [
        { step: "check_pack", role: "ar_claims_acct", at_minute: 0, due_minute: 15, state: "done" }, { step: "again", role: "ar_claims_acct", at_minute: 15, due_minute: 30, state: "done" }] }] });
      const ui = await open(OWNER, locale);
      expect(ui.get("row-again").textContent).toContain(label);
      expect(ui.get("row-again").textContent).toContain(words);
      expect(ui.get("box-again").textContent).toContain(locale === "th" ? "คนที่สองตรวจ" : "Second person");
      expect(ui.get("row-teach").textContent).not.toContain(label);
      await ui.click("tab-test");
      await ui.click("run-test");
      expect(ui.get("test-recheck").textContent).toContain(locale === "th" ? "ถือว่ามีคนที่สอง" : "assumes a second person");
      const rows = elements(ui.get("timeline")).filter((e) => e.tagName === "LI").map((e) => e.textContent);
      expect(rows.map((r) => r!.includes(label))).toEqual([false, true]);
      await ui.click("tab-live");
      expect(ui.get("live-stuck").textContent).toContain(label);
      expect(ui.get("live-stuck").textContent).toContain(locale === "th" ? "ยังไม่มีคนที่สองที่ทำได้" : "No second person can do this");
      expect(ui.get("live-steps").textContent).toContain(label);
    });

  it("is offered on no built-in expense decision or notice, and does not offer the IT team as a role", async () => {
    const d = discharge();
    d.steps[3].block = "notify";
    draft = draftOf({ definition: d });
    roles.push({ key: "technology_ops", en: "IT Operations", th: "ฝ่ายไอที" }, { key: "member", en: "Staff", th: "พนักงาน" });
    const ui = await open();
    roles.splice(-2);
    await ui.click("open-teach");
    expect(ui.find("recheck-offer")).toBeNull();
    await ui.click("open-bill");
    for (const id of ["set-role", "set-escalate_role"]) expect(ui.get(id).textContent).not.toMatch(/IT Operations|Staff/);
  });
});

describe("Test and publish", () => {
  it("runs the current diagram once without publishing or opening a real case", async () => {
    answer.test = () => json({ ok: true, runs: [run(true), run(false)] });
    const ui = await open();
    expect(ui.get("diagram-run-test").textContent).toContain("Run test");
    await ui.click("diagram-run-test");
    expect(ui.get("tab-test").getAttribute("aria-selected")).toBe("true");
    expect(ui.get("test-result").textContent).toContain("Passed");
    expect(posts).toEqual([["test", { version_id: "v4a" }]]);
    await ui.click("tab-design");
    await ui.click("open-teach");
    await ui.type("set-minutes", "36");
    expect(ui.off("diagram-run-test")).toBe(true);
  });

  it("shows every combination as a timeline, says nothing was sent, and then allows publishing", async () => {
    draft = draftOf({ tested_at: null });
    answer.test = () => { draft = draftOf(); return json({ ok: true, runs: [run(true), run(false)] }); };
    answer.publish = () => { draft = draftOf({ status: "published" }); rows = [row({ live_version: 4, draft_version: null })]; return json(draft); };
    const ui = await open();
    expect(ui.off("publish")).toBe(true);
    expect(ui.get("publish-blocked").textContent).toContain("This exact version must pass a test first.");
    await ui.click("tab-test");
    expect(ui.get("nothing-sent").textContent).toContain("Nothing is sent to anyone");
    expect(ui.get("test-empty").textContent).toContain("has not been tested");
    await ui.click("run-test");
    expect(posts[0]).toEqual(["test", { version_id: "v4a" }]);
    expect(ui.get("test-result").textContent).toContain("Passed");
    const runs = elements(ui.container).filter((e) => e.getAttribute("data-testid") === "test-run").map((e) => e.textContent);
    expect(runs).toHaveLength(2);
    expect(runs[0]).toContain("Insured: Yes");
    expect(runs[0]).toMatch(/Starts at once, late at 1 h\s+Late/);
    expect(runs[0]).toContain("Starts at 30 min, late at 50 min");
    expect(runs[1]).toContain("Not needed");
    await ui.click("publish");
    expect(ui.get("setup-confirm").textContent).toContain("Open cases finish on their old version.");
    expect(posts).toHaveLength(1);
    await ui.click("confirm-yes");
    expect(posts[1]).toEqual(["publish", { version_id: "v4a" }]);
    expect(ui.get("setup-notice").textContent).toContain("Version 4 is live");
    expect(ui.get("publish-blocked").textContent).toContain("already live");
  });

  it("never shows the saved version's pass while an edit awaits saving", async () => {
    const ui = await open();
    await ui.click("tab-test");
    expect(ui.get("test-empty").textContent).toContain("passed its test");
    await ui.click("tab-design");
    await ui.click("open-teach");
    await ui.type("set-minutes", "35");
    await ui.click("tab-test");
    expect(ui.get("save-first").textContent).toContain("Save the draft first");
    expect(ui.find("test-empty")).toBeNull();
    expect(ui.find("test-result")).toBeNull();
    expect(ui.off("run-test")).toBe(true);
  });

  it("does not allow publishing after a failed test, nor testing unsaved edits", async () => {
    draft = draftOf({ tested_at: null });
    answer.test = () => json({ ok: false, runs: [run(true, false)] });
    const ui = await open();
    await ui.click("tab-test");
    await ui.click("run-test");
    expect(ui.get("test-result").textContent).toContain("Failed");
    expect(ui.get("test-run").textContent).toContain("Did not reach the end");
    expect(ui.off("publish")).toBe(true);
    await ui.click("tab-design");
    await ui.click("open-teach");
    await ui.type("set-minutes", "25");
    await ui.click("tab-test");
    expect(ui.off("run-test")).toBe(true);
    expect(ui.get("save-first").textContent).toContain("Save the draft first");
  });

  it("never lets an editor publish their own change, and shows the server's refusal in words", async () => {
    draft = draftOf({ editors: ["someone-else", "me"] });
    const ui = await open();
    expect(ui.off("publish")).toBe(true);
    expect(ui.get("publish-blocked").textContent).toContain("Someone else must publish it.");
  });

  it.each([["own_change", 422, "Someone else must publish it."], ["workflow_untested", 422, "Test the workflow"], ["draft_changed", 409, "Someone else changed this draft"]])("explains a refused publish: %s", async (code, status, words) => {
    answer.publish = () => json({ error: code }, status);
    const ui = await open();
    expect(ui.find("publish-blocked")).toBeNull();
    await ui.click("publish");
    await ui.click("confirm-yes");
    expect(ui.get("setup-failed").textContent).toContain(words);
    expect(ui.find("load-newer") !== null).toBe(code === "draft_changed");
  });
});

it("lets everyone who may publish, when all of them have edited the draft, discard it and start again", async () => {
  draft = draftOf({ editors: ["me", "someone-else"], publishers: 0 });
  answer.discard = () => { draft = draftOf({ version_id: "v3", version: 3, status: "published", editors: [], publishers: 2 }); rows = [row({ draft_version: null })]; return json(draft); };
  const ui = await open();
  expect(ui.get("publish-blocked").textContent).toContain("Everyone who may publish has edited this draft");
  await ui.click("discard-draft");
  expect(posts).toEqual([]);
  expect(ui.get("setup-confirm").textContent).toContain("Then one person makes the change and another publishes it.");
  await ui.click("confirm-yes");
  expect(posts).toEqual([["discard", { version_id: "v4a" }]]);
  expect(ui.get("setup-notice").textContent).toContain("Draft discarded");
  expect(ui.find("discard-draft")).toBeNull();
});

it("does not offer to discard a draft that someone can still publish", async () => {
  expect((await open()).find("discard-draft")).toBeNull();
});

it("pauses only after saying what stops and what continues", async () => {
  answer.pause = (body) => { rows = [row({ paused: body.paused as boolean, paused_reason: (body.reason as "system_down") ?? null })]; return json(rows[0]); };
  const ui = await open();
  await ui.click("pause");
  expect(ui.get("setup-confirm").textContent).toContain("Stops: new cases, late alerts and AI suggestions.");
  expect(ui.get("setup-confirm").textContent).toContain("Continues: the 5 open cases.");
  await ui.click("confirm-no");
  expect(posts).toEqual([]);
  await ui.click("pause");
  await ui.type("pause-reason", "system_down");
  await ui.click("confirm-yes");
  expect(posts).toEqual([["pause", { key: "discharge", paused: true, reason: "system_down" }]]);
  expect(ui.get("workflow-version").textContent).toContain("Paused: A system is down");
  expect(ui.get("pause").textContent).toBe("Resume");
});

it("is open to the IT and AI team, who edit, test and pause, and are told who publishes", async () => {
  const it = { role: "member", roles: ["member", "technology_ops"], permissions: ["work:access", "workflows:access", "workflows:create", "workflows:edit"] };
  const access = buildAccess(it);
  expect([access.canPath("/workflows"), railLinks(access, false).some((l) => l.to === "/workflows"), menuEntries("technology_ops", access).some((e) => e.to === "/workflows")]).toEqual([true, true, true]);
  const ui = await open(it);
  expect([ui.find("publish"), ui.find("pause") !== null, ui.find("add-step") !== null]).toEqual([null, true, true]);
  expect(ui.get("ask-approver").textContent).toContain("An owner or admin who did not edit it must publish it.");
  await ui.click("open-teach");
  await ui.type("set-minutes", "25");
  expect(ui.find("ask-approver")).toBeNull();
});

describe("Live", () => {
  it("puts late and stuck work first and never shows a case reference", async () => {
    const ui = await open();
    await ui.click("tab-live");
    expect(ui.get("live-stuck").textContent).toContain("Late, Problem: A system is down");
    const steps = elements(ui.get("live-steps")).filter((e) => e.getAttribute("scope") === "row").map((e) => e.textContent);
    expect(steps).toEqual(["Send to the insurer", "Sign the summary"]);
    expect(elements(ui.get("live-steps")).some((e) => e.tagName === "BUTTON")).toBe(false);
    for (const tab of ["design", "test", "live", "measure"]) {
      await ui.click(`tab-${tab}`);
      expect(ui.text()).not.toContain(REFERENCE);
    }
  });

  it("says when nothing needs help, and when the numbers are old", async () => {
    live = { cases_open: 0, stuck: [], steps: [] };
    const ui = await open();
    await ui.click("tab-live");
    expect(ui.get("live-none").textContent).toContain("Nothing is late");
    down.add("live");
    await act(async () => { await ui.client.refetchQueries({ queryKey: ["workflow", "live"] }); });
    await settle();
    expect(ui.get("live-failed").textContent).toContain("may be out of date");
  });
});

describe("Measure", () => {
  it("shows waiting and working time, and says what was not measured instead of 0", async () => {
    const ui = await open();
    await ui.click("tab-measure");
    expect(gets.at(-1)).toMatch(/metrics\?key=discharge&from=\d{4}-\d\d-\d\d&to=\d{4}-\d\d-\d\d$/);
    expect(ui.get("measure-summary").textContent).toBe("Sign the summary40 min6 min2312");
    expect(ui.get("measure-bill").textContent).toBe("Close the billNot measured yet");
    expect(ui.get("measure-release").textContent).toBe("Release the patientNot measured yet");
    expect(ui.get("measure-cases").textContent).toContain("1 h 35 min");
    expect(ui.get("measure-cancelled").textContent).toBe("Cancelled cases: 3. They are not in the times below.");
    expect(ui.get("no-savings").textContent).toContain("only after the old way has been timed on site");
  });

  it("asks for valid dates before it asks the server", async () => {
    const ui = await open();
    await ui.click("tab-measure");
    const asked = gets.length;
    await ui.type("measure-from", "2999-01-01");
    expect(ui.text()).toContain("Choose a start date that is not after the end date.");
    expect(gets).toHaveLength(asked);
    await ui.type("measure-from", "2026-01-01");
    expect(gets.at(-1)).toContain("from=2026-01-01");
  });

  it("has an empty and a failed state", async () => {
    metrics = { cases_done: 0, cases_cancelled: 0, case_minutes_median: null, steps: [] };
    const ui = await open();
    await ui.click("tab-measure");
    expect(ui.get("measure-cases").textContent).toBe("No case finished in these dates.");
    expect(ui.find("measure-cancelled")).toBeNull();
    expect(elements(ui.get("measure-steps")).filter((e) => e.textContent === "0")).toEqual([]);
    down.add("metrics");
    await ui.type("measure-from", "2026-01-01");
    expect(ui.get("measure-failed").textContent).toContain("Could not load the measurements.");
  });
});

describe("empty, failed and hidden", () => {
  it("says when there is no workflow, and when one has no steps", async () => {
    rows = [];
    expect((await open()).text()).toContain("There is no workflow to set up yet.");
  });

  it("starts an empty workflow with its first step", async () => {
    draft = draftOf({ definition: { ...discharge(), steps: [] }, live: null, problems: [{ code: "no_steps", step: null }] });
    const ui = await open();
    expect(ui.get("problems-general").textContent).toContain("Add at least one");
    await ui.click("add-step");
    expect(ui.get("step-list").textContent).toContain("No name yet");
  });

  it("offers a retry when loading fails", async () => {
    down.add("setup");
    const ui = await open();
    expect(ui.get("load-failed").textContent).toContain("Could not load this.");
    down.clear();
    await ui.click(elements(ui.get("load-failed")).find((e) => e.tagName === "BUTTON")!);
    expect(ui.find("step-list")).not.toBeNull();
  });

  it("is hidden without workflows access, and asks the server nothing", async () => {
    const ui = await open({ role: "member", permissions: ["work:access"] });
    expect(ui.text()).toBe("");
    expect(ui.fetcher).not.toHaveBeenCalled();
    const nurse = buildAccess({ role: "member", roles: ["ward_nurse"], permissions: ["work:access"] });
    const owner = buildAccess(OWNER);
    for (const [access, shown] of [[nurse, false], [owner, true]] as const) {
      expect(access.canPath("/workflows")).toBe(shown);
      expect(railLinks(access, false).some((l) => l.to === "/workflows")).toBe(shown);
      expect(menuEntries("x", access).some((e) => e.to === "/workflows")).toBe(shown);
      expect(erpHubPaths(access).includes("/workflows")).toBe(shown);
    }
    expect(railLinks(owner, true).some((l) => l.to === "/workflows")).toBe(false);
  });

  it("shows a reader no controls, an editor no publish, an approver no editing", async () => {
    const CONTROLS = ["add-step", "publish", "pause", "diagram-run-test"];
    const seen = async (...actions: string[]) => {
      const ui = await open({ role: "member", permissions: ["workflows:access", ...actions] });
      const there = CONTROLS.filter((id) => ui.find(id));
      await ui.click("open-teach");
      if (!actions.includes("workflows:edit")) expect(elements(ui.get("step-settings")).find((e) => e.tagName === "FIELDSET")!.hasAttribute("disabled")).toBe(true);
      await ui.click("tab-test");
      return [...there, ...(ui.find("run-test") ? ["run-test"] : [])];
    };
    expect(await seen()).toEqual([]);
    expect(await seen("workflows:edit")).toEqual(["add-step", "pause", "diagram-run-test", "run-test"]);
    expect(await seen("workflows:approve")).toEqual(["publish", "pause"]);
  });
});
