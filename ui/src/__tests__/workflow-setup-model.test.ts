import { describe, expect, it } from "vitest";
import { addRecheck, before, canFollow, insert, keepReason, layout, link, loosens, newStep, patchStep, PROBLEMS, remove } from "../routes/workflow/SetupModel";
import { discharge } from "./workflowFixture";

const steps = () => discharge().steps;
const after = (list: ReturnType<typeof steps>, key: string) => list.find((s) => s.key === key)!.after;

describe("editing the steps of a draft", () => {
  it("puts a step between two others and takes it out again without breaking the chain", () => {
    const added = { ...newStep(), key: "weigh" };
    const more = insert(steps(), added, "medicine", "teach");
    expect(after(more, "weigh")).toEqual(["medicine"]);
    expect(after(more, "teach")).toEqual(["weigh"]);
    expect(after(more, "bill")).toEqual(["medicine"]);
    expect(remove(more, "weigh")).toEqual(steps());
  });

  it("adds a first step and a last step", () => {
    expect(after(insert(steps(), { ...newStep(), key: "x" }, null, "summary"), "summary")).toEqual(["x"]);
    expect(after(insert(steps(), { ...newStep(), key: "x" }, "release", null), "x")).toEqual(["release"]);
  });

  it("connects steps, but never in a circle", () => {
    expect(after(link(steps(), "summary", "teach", true), "teach")).toEqual(["medicine", "summary"]);
    expect(after(link(steps(), "medicine", "teach", false), "teach")).toEqual([]);
    expect(canFollow(steps(), "release", "medicine")).toBe(false);
    expect(link(steps(), "release", "medicine", true)).toEqual(steps());
    expect(link(steps(), "bill", "bill", true)).toEqual(steps());
  });

  it("gives every new step its own key", () => {
    expect(newStep().key).toMatch(/^step_[a-z0-9]+$/);
    expect(newStep().key).not.toBe(newStep().key);
  });
});

describe("locked steps", () => {
  it.each([
    ["its condition", patchStep(steps(), "check_pack", { when: null })],
    ["its type", patchStep(steps(), "check_pack", { block: "notify" })],
    ["its results", patchStep(steps(), "record_reply", { outcomes: steps()[0].outcomes })],
    ["its lock", patchStep(steps(), "collect", { locked: false })],
    ["being there", remove(steps(), "collect")],
    ["a locked step right before it", link(steps(), "record_reply", "collect", false)],
    ["a locked step before it, through an open step", link(steps(), "check_pack", "send", false)],
  ])("does not let a change take away %s", (_, next) => expect(loosens(steps(), next)).toBe(true));

  it("still allows its name, role, time and an open step around it to change", () => {
    expect(loosens(steps(), patchStep(steps(), "check_pack", { minutes: 45, role: "cashier", name_en: "Check" }))).toBe(false);
    expect(loosens(steps(), remove(steps(), "send"))).toBe(false);
    expect(after(remove(steps(), "send"), "record_reply")).toEqual(["check_pack"]);
  });

  it("says why a step must stay", () => {
    const by = (key: string, list = steps()) => keepReason(list, list.find((s) => s.key === key)!, false);
    expect(by("collect")).toBe("This step is locked and cannot be removed.");
    expect(by("teach")).toBe("");
    const open = patchStep(steps(), "check_pack", { locked: false });
    expect(by("check_pack", open)).toBe('"Record the insurer reply" sends work back to this step. Change that first.');
  });
});

describe("a recheck by a second person", () => {
  const added = () => { const list = addRecheck(steps(), "check_pack"); return { list, recheck: list.find((s) => s.recheck_of)! }; };

  it("comes right after the step it checks, before what followed it, with the two results the server asks for", () => {
    const { list, recheck } = added();
    expect(recheck).toMatchObject({ recheck_of: "check_pack", after: ["check_pack"], block: "task", role: "ar_claims_acct", escalate_role: "acct_manager", minutes: 15, when: null, locked: false,
      name_th: "ตรวจซ้ำ: ตรวจชุดเอกสารเคลม", name_en: "Recheck: Check the claim pack" });
    expect(recheck.outcomes).toEqual([{ key: "correct", name_th: "ถูกต้อง", name_en: "Correct" }, { key: "send_back", name_th: "ส่งกลับแก้ไข", name_en: "Send back", goto: "check_pack" }]);
    expect(after(list, "send")).toEqual([recheck.key]);
    expect(loosens(steps(), list)).toBe(false);
    expect(after(remove(list, recheck.key), "send")).toEqual(["check_pack"]);
  });

  it("limits how often an open step can come back, and keeps a locked step's own links", () => {
    const list = addRecheck(steps(), "bill");
    expect(list.find((s) => s.key === "bill")!.max_rounds).toBe(3);
    const locked = addRecheck(steps(), "record_reply"), key = locked.find((s) => s.recheck_of)!.key;
    expect(after(locked, "collect")).toEqual(["bill", "record_reply", key]);
    expect(loosens(steps(), locked)).toBe(false);
  });

  it("is added once, and only to work a team does", () => {
    const { list, recheck } = added();
    expect(addRecheck(list, "check_pack")).toBe(list);
    expect(addRecheck(list, recheck.key)).toBe(list);
    const notice = patchStep(steps(), "teach", { block: "notify" });
    expect(addRecheck(notice, "teach")).toBe(notice);
  });

  it.each(["send", "collect", "release", "summary"])("does not let a recheck of %s repeat an external action, even through skipped insurance steps", (key) => {
    const list = steps();
    expect(addRecheck(list, key)).toBe(list);
  });

  it("allows a summary recheck when collection always waits for the summary", () => {
    const list = link(steps(), "summary", "collect", true);
    expect(addRecheck(list, "summary").some((s) => s.recheck_of === "summary")).toBe(true);
  });

  it("protects the step it checks, and itself when locked", () => {
    const { list, recheck } = added();
    const open = patchStep(list, "check_pack", { locked: false });
    expect(keepReason(open, open.find((s) => s.key === "check_pack")!, false)).toContain("sends work back to this step");
    const locked = patchStep(list, recheck.key, { locked: true });
    expect(loosens(locked, patchStep(locked, recheck.key, { recheck_of: undefined }))).toBe(true);
  });
});

describe("laying out the boxes", () => {
  it("goes left to right and keeps long links clear of other boxes", () => {
    const { at, cols, rows } = layout(steps());
    expect(steps().map((s) => at.get(s.key)!.col)).toEqual([0, 0, 1, 1, 2, 3, 4, 5, 6]);
    expect([cols, rows]).toEqual([7, 3]);
    expect(new Set([...at.values()].map((p) => `${p.col}/${p.row}`)).size).toBe(9);
    // "Teach" waits for "Release" from column 1 to 6: nothing else may sit in its row between them.
    const teach = at.get("teach")!;
    expect(steps().filter((s) => at.get(s.key)!.row === teach.row && at.get(s.key)!.col > 1 && at.get(s.key)!.col < 6)).toEqual([]);
  });

  it("still draws a saved draft that has a circle, an unknown step or no steps", () => {
    const circle = patchStep(steps(), "medicine", { after: ["release", "gone"] });
    expect(layout(circle).at.size).toBe(9);
    expect(before(circle, "medicine").has("bill")).toBe(true);
    expect(layout([]).cols).toBe(1);
  });
});

it("has Thai and English words for every problem in the contract", () => {
  const codes = ["no_steps", "missing_name", "missing_role", "unknown_role", "missing_minutes", "missing_escalation", "unknown_step", "cycle",
    "unknown_fact", "bad_goto", "after_release", "locked_changed", "fact_dead_end", "bad_recheck", "open_role"];
  expect(Object.keys(PROBLEMS).sort()).toEqual([...codes].sort());
  for (const code of codes) {
    expect(PROBLEMS[code][0]).toMatch(/[฀-๿]/);
    expect(PROBLEMS[code][1]).toMatch(/^[A-Z][^฀-๿]+\.$/);
  }
});
