import type { NamedKey, WorkflowDefinition, WorkflowStep } from "../../lib/workflow";

/** Changes to a workflow draft. The server checks every rule again; nothing here may be looser than it is. */
type Steps = WorkflowStep[];

export const PROBLEMS: Record<string, [th: string, en: string]> = {
  no_steps: ["ยังไม่มีขั้นตอน เพิ่มอย่างน้อยหนึ่งขั้น", "There are no steps. Add at least one."],
  missing_name: ["ใส่ชื่อทั้งภาษาไทยและอังกฤษ", "Enter a Thai and an English name."],
  missing_role: ["เลือกว่าใครทำ", "Choose who does it."],
  unknown_role: ["ไม่มีบทบาทนี้แล้ว เลือกใหม่", "This role no longer exists. Choose another."],
  missing_minutes: ["ใส่เวลาที่ต้องเสร็จ", "Enter the time it must be finished in."],
  missing_escalation: ["เลือกว่าจะเตือนใครเมื่อช้า", "Choose who is alerted when it is late."],
  unknown_step: ["เชื่อมกับขั้นตอนที่ไม่มีแล้ว เลือกขั้นตอนก่อนหน้าใหม่", "It is linked to a step that no longer exists. Choose what it starts after."],
  cycle: ["ขั้นตอนรอกันเป็นวง เอาเส้นเชื่อมออกหนึ่งเส้น", "Steps wait for each other in a circle. Remove one link."],
  unknown_fact: ["เงื่อนไขนี้ไม่มีแล้ว เลือกใหม่", "This condition no longer exists. Choose another."],
  bad_goto: ["ส่งกลับได้เฉพาะขั้นก่อนหน้า จัดให้ตรวจเสร็จก่อนส่งเคลม เก็บเงิน หรือให้ผู้ป่วยกลับบ้าน เพื่อไม่ให้ทำซ้ำ", "Send work back only to an earlier step. Finish the check before submitting a claim, collecting payment or releasing the patient to avoid repeating those actions."],
  after_release: ["ย้ายงานนี้ไปก่อนให้ผู้ป่วยกลับบ้าน หรือเปลี่ยนเป็นการแจ้งเตือน เพื่อให้หัวหน้าย้อนรายการได้", "Move this task before patient release or change it to a notice so a supervisor can still reverse the release."],
  locked_changed: ["ขั้นตอนที่ล็อกถูกเปลี่ยน ทิ้งการแก้ไขหรือคืนค่าเดิม", "A locked step was changed. Put it back as it was."],
  fact_dead_end: ["บางคำตอบทำให้งานไปต่อไม่ได้ ตรวจเงื่อนไขของขั้นตอน", "With some answers the work cannot reach the end. Check the conditions."],
  bad_recheck: ["ขั้นตรวจซ้ำต้องรอขั้นที่ตรวจทุกเคส และส่งกลับไปขั้นนั้นได้ ลบแล้วเพิ่มใหม่", "A recheck must always wait for the step it checks and send work back to it. Remove it and add it again."],
  open_role: ["ทีม IT และ AI หรือพนักงานทั่วไปรับงานของเคสไม่ได้ เพราะจะเห็นเลขที่เคส เลือกบทบาทอื่น", "The IT and AI team, or all staff, cannot take case work, because they would see case numbers. Choose another role."],
};
export const problemText = (code: string, th: boolean) =>
  (Object.hasOwn(PROBLEMS, code) ? PROBLEMS[code] : ["มีปัญหาที่หน้านี้ยังไม่รู้จัก แจ้งผู้ดูแลระบบ", "There is a problem this page does not know. Tell an administrator."])[th ? 0 : 1];

export const nameOf = (item: NamedKey, th: boolean) =>
  (th ? item.name_th || item.name_en : item.name_en || item.name_th)?.trim() || (th ? "ยังไม่มีชื่อ" : "No name yet");

export const newKey = (prefix: string) => `${prefix}_${crypto.randomUUID().slice(0, 8)}`;
const DONE = { key: "done", name_th: "เสร็จแล้ว", name_en: "Done" };
export const newStep = (): WorkflowStep => ({
  key: newKey("step"), name_th: "", name_en: "", block: "task", role: null, assignee: null, after: [], when: null, minutes: null,
  escalate_role: null, place: "obserp", outcomes: [{ ...DONE }], max_rounds: null, locked: false, skill: null,
});
/** A notice only tells a team, so it has no time limit, result or helper. */
export const asBlock = (block: WorkflowStep["block"]): Partial<WorkflowStep> =>
  block === "notify" ? { block, minutes: null, escalate_role: null, outcomes: [{ ...DONE }], max_rounds: null, skill: null } : { block };

/** Roles that must never receive case work, as the server's open_role has it. */
export const OPEN_ROLES = ["technology_ops", "member"];

/** Every step that must finish before this one, through other steps too. */
export function before(steps: Steps, key: string): Set<string> {
  const found = new Set<string>();
  const walk = (k: string) => steps.find((s) => s.key === k)?.after.forEach((a) => {
    if (!found.has(a)) { found.add(a); walk(a); }
  });
  walk(key);
  return found;
}

/** A return replaces every descendant, even through steps that some cases skip. */
export function unsafeReturns(steps: Steps, source: string): Set<string> {
  const facts = new Set(steps.flatMap((s) => s.when ? [s.when.fact] : []));
  if (facts.size > 3) return new Set(steps.map((s) => s.key)); // The server allows at most three questions.
  let answers: Record<string, boolean>[] = [{}];
  for (const key of facts) answers = answers.flatMap((a) => [{ ...a, [key]: true }, { ...a, [key]: false }]);
  const blocked = new Set<string>();
  for (const answer of answers) {
    const needed = (s: WorkflowStep) => !s.when || answer[s.when.fact] === s.when.is;
    const active = steps.filter((s) => needed(s) && (!s.recheck_of || steps.some((c) => c.key === s.recheck_of && needed(c))));
    if (!active.some((s) => s.key === source)) continue;
    for (const effect of ["send", "collect", "release"]) {
      if (!active.some((s) => s.key === effect) || before(active, effect).has(source)) continue;
      blocked.add(effect);
      before(steps, effect).forEach((key) => blocked.add(key));
    }
  }
  return blocked;
}

const same = (a: unknown, b: unknown) => JSON.stringify(a ?? null) === JSON.stringify(b ?? null);

/** True when a change would take a guard away from a locked step. */
export function loosens(prior: Steps, next: Steps): boolean {
  const locked = new Set(prior.filter((s) => s.locked).map((s) => s.key));
  return prior.filter((s) => s.locked).some((s) => {
    const now = next.find((n) => n.key === s.key);
    if (!now?.locked || now.block !== s.block || !same(now.when, s.when) || !same(now.outcomes, s.outcomes) || now.recheck_of !== s.recheck_of) return true;
    const direct = new Set(now.after);
    const all = before(next, s.key);
    return s.after.some((a) => locked.has(a) && !direct.has(a)) || [...before(prior, s.key)].some((a) => locked.has(a) && !all.has(a));
  });
}

export const patchStep = (steps: Steps, key: string, patch: Partial<WorkflowStep>) =>
  steps.map((s) => (s.key === key ? { ...s, ...patch } : s));

export const canFollow = (steps: Steps, from: string, to: string) => from !== to && !before(steps, from).has(to);

/** `to` starts after `from`, or no longer does. */
export function link(steps: Steps, from: string, to: string, on: boolean): Steps {
  const after = steps.find((s) => s.key === to)?.after ?? [];
  if (on && (after.includes(from) || !canFollow(steps, from, to))) return steps;
  return patchStep(steps, to, { after: on ? [...after, from] : after.filter((a) => a !== from) });
}

/** Puts a step between two others; a null end is the start or the end of the workflow. */
export function insert(steps: Steps, step: WorkflowStep, from: string | null, to: string | null): Steps {
  const placed = { ...step, after: from ? [from] : [] };
  const linked = to
    ? steps.map((s) => (s.key !== to ? s : { ...s, after: from ? s.after.map((a) => (a === from ? step.key : a)) : [step.key] }))
    : steps;
  const at = from ? linked.findIndex((s) => s.key === from) + 1 : to ? linked.findIndex((s) => s.key === to) : linked.length;
  return [...linked.slice(0, at), placed, ...linked.slice(at)];
}

export const recheckOf = (steps: Steps, key: string) => steps.find((s) => s.recheck_of === key);
/** Only work a team does can be rechecked, once, and a recheck is not rechecked. */
export const canRecheck = (steps: Steps, step: WorkflowStep) =>
  step.block === "task" && step.assignee === null && !step.recheck_of && !recheckOf(steps, step.key)
  && !before(steps, step.key).has("release") && !unsafeReturns(steps, step.key).has(step.key);

/** A second person's check right after a step; what followed the step now waits for the check. */
export function addRecheck(steps: Steps, key: string): Steps {
  const step = steps.find((s) => s.key === key);
  if (!step || !canRecheck(steps, step)) return steps;
  const added: WorkflowStep = {
    ...newStep(), key: newKey("recheck"), recheck_of: key, after: [key], role: step.role, minutes: step.minutes, escalate_role: step.escalate_role, place: step.place,
    name_th: `ตรวจซ้ำ: ${nameOf(step, true)}`.slice(0, 80), name_en: `Recheck: ${nameOf(step, false)}`.slice(0, 80),
    outcomes: [{ key: "correct", name_th: "ถูกต้อง", name_en: "Correct" }, { key: "send_back", name_th: "ส่งกลับแก้ไข", name_en: "Send back", goto: key }],
  };
  return steps.flatMap((s) => {
    // Work that can come back needs a limit. Three is the built-in workflow's.
    if (s.key === key) return [{ ...s, max_rounds: s.max_rounds ?? 3 }, added];
    // A locked step keeps its own link to a locked step, and waits for the check as well.
    return s.after.includes(key) ? { ...s, after: s.locked && step.locked ? [...s.after, added.key] : s.after.map((a) => (a === key ? added.key : a)) } : s;
  });
}

/** What followed the removed step now follows what came before it. */
export function remove(steps: Steps, key: string): Steps {
  const gone = steps.find((s) => s.key === key);
  return steps.filter((s) => s.key !== key).map((s) => (s.after.includes(key)
    ? { ...s, after: [...new Set(s.after.flatMap((a) => (a === key ? gone!.after : [a])))] } : s));
}

/** Why a step cannot be removed, or "" when it can. */
export function keepReason(steps: Steps, step: WorkflowStep, th: boolean): string {
  if (step.locked) return th ? "ขั้นตอนนี้ล็อกไว้ ลบไม่ได้" : "This step is locked and cannot be removed.";
  const back = steps.find((s) => s.key !== step.key && s.outcomes.some((o) => o.goto === step.key));
  if (back) return th ? `"${nameOf(back, th)}" ส่งงานกลับมาที่ขั้นนี้ เปลี่ยนตรงนั้นก่อน` : `"${nameOf(back, th)}" sends work back to this step. Change that first.`;
  return loosens(steps, remove(steps, step.key)) ? (th ? "ขั้นตอนที่ล็อกต้องใช้ขั้นนี้" : "A locked step needs this one.") : "";
}

export function conditionText(step: WorkflowStep, facts: NamedKey[], th: boolean): string {
  if (!step.when) return "";
  const fact = facts.find((f) => f.key === step.when!.fact);
  const name = fact ? nameOf(fact, th) : th ? "เงื่อนไขที่ไม่มีแล้ว" : "a missing condition";
  return step.when.is ? (th ? `เฉพาะเมื่อ${name}` : `Only if: ${name}`) : (th ? `เฉพาะเมื่อไม่ใช่: ${name}` : `Only if not: ${name}`);
}

export interface Placed { col: number; row: number }
/**
 * Left to right by dependency. A step keeps its row until the last step that waits for it, so a long link
 * runs through empty space and never behind another box.
 */
export function layout(steps: Steps): { at: Map<string, Placed>; cols: number; rows: number } {
  const known = new Map(steps.map((s) => [s.key, s]));
  const cols = new Map<string, number>();
  const column = (key: string, path: Set<string>): number => {
    if (cols.has(key)) return cols.get(key)!;
    if (path.has(key)) return 0; // a circle in a saved draft is a listed problem, not an endless loop
    const within = new Set(path).add(key);
    const col = Math.max(-1, ...known.get(key)!.after.filter((a) => known.has(a)).map((a) => column(a, within))) + 1;
    cols.set(key, col);
    return col;
  };
  steps.forEach((s) => column(s.key, new Set()));
  const count = Math.max(0, ...cols.values()) + 1;
  const at = new Map<string, Placed>();
  const taken: { row: number; from: number; to: number }[] = [];
  for (const s of [...steps].sort((a, b) => cols.get(a.key)! - cols.get(b.key)!)) {
    const from = cols.get(s.key)!;
    const next = steps.filter((n) => n.after.includes(s.key)).map((n) => cols.get(n.key)!);
    const to = Math.max(from, (next.length ? Math.max(...next) : count) - 1);
    const rowsBefore = s.after.flatMap((a) => at.get(a)?.row ?? []);
    const wish = rowsBefore.length ? rowsBefore.reduce((a, b) => a + b, 0) / rowsBefore.length : 0;
    const row = steps.map((_, i) => i).filter((r) => !taken.some((t) => t.row === r && t.from <= to && from <= t.to))
      .sort((a, b) => Math.abs(a - wish) - Math.abs(b - wish) || a - b)[0];
    at.set(s.key, { col: from, row });
    taken.push({ row, from, to });
  }
  return { at, cols: count, rows: Math.max(0, ...[...at.values()].map((p) => p.row)) + 1 };
}

export const sameDefinition = (a: WorkflowDefinition, b: WorkflowDefinition) => same(a, b);
