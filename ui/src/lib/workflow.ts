import { fetchJSON, HttpError } from "./api";

/** Contract: docs/plans/workflow-engine-spec.md. References travel in request bodies only, never in a URL. */
const BASE = "/api/v2/workflow/";

export const PROBLEM_REASONS = {
  waiting_person: { th: "รอคนอื่น", en: "Waiting for someone" },
  missing_information: { th: "ข้อมูลไม่ครบ", en: "Information is missing" },
  system_down: { th: "ระบบใช้งานไม่ได้", en: "A system is down" },
  wrong_queue: { th: "งานนี้ไม่ใช่ของทีมเรา", en: "Not our team's work" },
  other: { th: "เหตุผลอื่น", en: "Something else" },
} as const;
export type ProblemReason = keyof typeof PROBLEM_REASONS;

/** Why a recheck sends work back. */
export const BACK_REASONS = {
  missing_information: { th: "ข้อมูลไม่ครบ", en: "Information is missing" },
  wrong_information: { th: "ข้อมูลไม่ถูกต้อง", en: "Information is wrong" },
  missing_document: { th: "เอกสารไม่ครบ", en: "A document is missing" },
  wrong_amount: { th: "ยอดเงินไม่ตรง", en: "The amount does not match" },
  other: { th: "เหตุผลอื่น", en: "Something else" },
} as const;
export type BackReason = keyof typeof BACK_REASONS;

export const CANCEL_REASONS = {
  wrong_number: { th: "เลขผิด", en: "Wrong number" },
  patient_stays: { th: "ผู้ป่วยยังไม่กลับบ้าน", en: "The patient is staying" },
  transferred: { th: "ย้ายไปโรงพยาบาลอื่น", en: "Moved to another hospital" },
  died: { th: "ผู้ป่วยเสียชีวิต", en: "The patient died" },
  other: { th: "เหตุผลอื่น", en: "Something else" },
} as const;
/** What really happened to the claim, the money or the patient, when a supervisor reverses that step. Other steps have no reason. */
export const REVERSE_REASONS: Record<string, Record<string, { th: string; en: string }>> = {
  send: {
    not_done: { th: "ยังไม่ได้ส่งเคลม", en: "The claim was not sent" },
    taken_back: { th: "ถอนเคลมจากบริษัทประกันสำเร็จแล้ว", en: "The claim was recalled from the insurer" },
    to_correct: { th: "ส่งผิด จะแก้แล้วส่งใหม่", en: "It was sent wrong and will be sent again" },
  },
  collect: {
    not_done: { th: "ยังไม่ได้รับเงิน", en: "No money was taken" },
    taken_back: { th: "คืนเงินให้ผู้ป่วยแล้ว", en: "The money was given back" },
    to_correct: { th: "รับเงินผิดยอด จะแก้ให้ถูก", en: "The wrong amount was taken and will be corrected" },
  },
  release: {
    not_done: { th: "ผู้ป่วยยังอยู่ในหอผู้ป่วย", en: "The patient is still on the ward" },
    taken_back: { th: "ผู้ป่วยกลับมาแล้ว", en: "The patient is back" },
  },
};
export const PAUSE_REASONS = {
  system_down: { th: "ระบบใช้งานไม่ได้", en: "A system is down" },
  wrong_steps: { th: "ขั้นตอนไม่ถูกต้อง กำลังแก้ไข", en: "The steps are wrong and are being corrected" },
  other: { th: "เหตุผลอื่น", en: "Something else" },
} as const;
export type PauseReason = keyof typeof PAUSE_REASONS;
export type CancelReason = keyof typeof CANCEL_REASONS;

export const REFERENCE_PATTERN = /^[A-Za-z0-9][A-Za-z0-9/_-]{0,39}$/;

export interface NamedKey {
  key: string;
  name_th: string;
  name_en: string;
}

interface HandedOver {
  step_th: string;
  step_en: string;
  /** Null when no person is on record: the system finished it, or the account is gone. */
  name: string | null;
  at: string;
}

/** Who finished the work right before this, and why it came back. Only in My work. */
export interface Handover {
  /** Who handed it to the person who has it now. */
  given: { name: string | null; at: string } | null;
  /** Who reversed the last Done, until it is done again. */
  reversed: { name: string | null; at: string; reason: string | null } | null;
  /** What the case says about itself where this step needs to know it: insured, or pays alone. */
  answers: { name_th: string; name_en: string; value: boolean }[];
  from: HandedOver[];
  back: (HandedOver & { outcome_th: string | null; outcome_en: string | null; reason: BackReason | null }) | null;
}

export interface WorkItem {
  /** Changes when Done is taken back or work changes hands, even within one round. */
  attempt: number;
  id: string;
  case_id: string;
  reference: string;
  workflow_key: string;
  workflow_th: string;
  workflow_en: string;
  step_key: string;
  step_th: string;
  step_en: string;
  /** Null, like the site, when the work belongs to one person (an expense claim's manager). */
  role_key: string | null;
  role_th: string | null;
  role_en: string | null;
  site_code: string | null;
  site_name: string | null;
  status: "queued" | "taken" | "done" | "skipped" | "cancelled" | "withdrawn";
  round: number;
  mine: boolean;
  assignee_name: string | null;
  created_at: string;
  taken_at: string | null;
  due_at: string | null;
  late: boolean;
  triage: boolean;
  problem_reason: ProblemReason | null;
  place: "obserp" | "his";
  /** A second person checks a colleague's work; whoever finished that work never gets this item. */
  recheck: boolean;
  outcomes: NamedKey[];
  /** A path inside the app when the decision is made on the record's own page; can_finish is then false. */
  link: string | null;
  can_take: boolean;
  can_finish: boolean;
  can_pass: boolean;
  handover?: Handover;
  /** Only in My work: a head passed it on. `to` is null for the team, and "" for a person without a name. `waits_for`: not passed on, but stopped until that step is done again. */
  moved?: { event_id: string; name: string | null; at: string; to: string | null; waits_for: { step_th: string; step_en: string } | null } | null;
  /** Until when this person can undo their own Done. */
  undo_until?: string | null;
  /** With undo_until: who can reverse it later. Null: an owner or administrator. */
  supervisor?: { role_th: string; role_en: string } | null;
  /** Only after Done: sent back too often, so this team has it now. */
  passed_to?: { role_th: string; role_en: string } | null;
  /** Only after giving it back: nobody else at the branch can do it. */
  alone?: boolean;
  /** Only in My work: the case was cancelled while this person had the work, or after they sent the claim or took the money. */
  cancelled?: { name: string | null; at: string; reason: CancelReason } | null;
}

/** Open work of a team, for whoever looks after it. Without the number for an owner or admin who may not do the work. */
export type TeamItem = Omit<WorkItem, "reference" | "case_id"> & { reference: string | null; case_id: string | null };

/** Who can have an item, apart from the person who has it now. */
export interface PassOptions {
  holder: string | null;
  holder_name: string | null;
  people: { id: string; name: string }[];
}

/** A finished step that this person may reverse. */
export interface FinishedStep {
  attempt: number;
  id: string;
  step_key: string;
  step_th: string;
  step_en: string;
  name: string | null;
  at: string;
}

/** An open case the caller may cancel, started, or may reverse a step of. */
export interface OpenCase {
  id: string;
  /** Null for an owner or admin who only stands in for a missing head. */
  reference: string | null;
  workflow_th: string;
  workflow_en: string;
  site_code: string | null;
  site_name: string | null;
  opened_at: string;
  opened_by_name: string | null;
  /** The furthest it got: a finished step, the claim sent, or money taken or being taken. */
  progress: "none" | "started" | "claim" | "money";
  /** People who have work of this case right now. */
  held: number;
  /** Queued steps with no eligible team member at this branch. */
  needs_staff: { name_th: string; name_en: string }[];
  /** Why this person cannot cancel it now, as the server would answer. */
  refusal: string | null;
  /** Set when it ended a moment ago, and only its release can be reversed. */
  closed_at: string | null;
  reversible: FinishedStep[];
}

export interface WorkList {
  items: WorkItem[];
  as_of: string;
}

export interface StartWorkflow extends NamedKey {
  facts: NamedKey[];
}

export interface StartOptions {
  workflows: StartWorkflow[];
  sites: { site_code: string; name: string }[];
  /** Workflows this person could start if they were not paused. */
  paused: (NamedKey & { reason: PauseReason | null })[];
  /** This person may have a team to look after. */
  leads: boolean;
  /** More cases are open at their branches than fit on a screen. */
  many_cases: boolean;
}

export interface StartCaseInput {
  key: string;
  reference: string;
  site_code: string | null;
  facts: Record<string, boolean>;
  event_key: string;
}

/** `created` is false when the number already had an open case. */
export interface StartedCase {
  case_id: string;
  created: boolean;
  /** Omitted for a duplicate opened by somebody else. */
  needs_staff?: OpenCase["needs_staff"];
}

export interface WorkflowOutcome extends NamedKey {
  goto?: string;
}

/** A saved draft may be incomplete, so a role, a time limit or a name can still be missing. */
export interface WorkflowStep extends NamedKey {
  /** The earlier step that a second person checks here. Left out on every other step. */
  recheck_of?: string;
  block: "task" | "notify";
  role: string | null;
  assignee: "expense_manager" | null;
  after: string[];
  when: { fact: string; is: boolean } | null;
  minutes: number | null;
  escalate_role: string | null;
  place: "obserp" | "his";
  outcomes: WorkflowOutcome[];
  /** Null: no limit. */
  max_rounds: number | null;
  locked: boolean;
  skill: "insurer_letter" | "bill_check" | null;
}

export interface WorkflowDefinition {
  trigger: "manual" | "expense_submitted" | "his_import";
  facts: NamedKey[];
  steps: WorkflowStep[];
}

export interface WorkflowRow extends NamedKey {
  live_version: number | null;
  draft_version: number | null;
  paused: boolean;
  paused_reason: PauseReason | null;
  cases_open: number;
}

export interface WorkflowDraft {
  version_id: string;
  version: number;
  status: "draft" | "published" | "retired";
  definition: WorkflowDefinition;
  problems: { code: string; step: string | null }[];
  tested_at: string | null;
  editors: string[];
  /** How many people may still publish this draft. */
  publishers: number;
  updated_at: string;
  updated_by: string | null;
  live: WorkflowDefinition | null;
}

export interface WorkflowTestRun {
  facts: Record<string, boolean>;
  timeline: { step: string; role: string | null; at_minute: number; due_minute: number | null; state: string }[];
  finished: boolean;
}

export interface WorkflowLive {
  cases_open: number;
  steps: { key: string; queued: number; taken: number; late: number; triage: number; problem: number; oldest_at: string | null }[];
  stuck: Omit<WorkItem, "reference" | "case_id" | "handover" | "can_pass" | "attempt">[];
}

export interface TodayStep extends NamedKey {
  role_key: string | null;
  role_th: string | null;
  role_en: string | null;
  open: number;
  queued: number;
  late: number;
  late_minutes: number | null;
  /** Work nobody on the team can take. */
  no_one: number;
  problem: number;
}

interface TodayCounts<Count = number> {
  cases_open: Count;
  cases_late: Count;
  late_minutes: number | null;
}

export interface TodaySite extends TodayCounts {
  /** Null in a workspace without branches. */
  site_code: string | null;
  name: string | null;
  /** False where no case was ever started: its zero means "not used", not "all done". */
  in_use: boolean;
  steps: TodayStep[];
}

/** The figures are null, and there are no sites, while the workflow is not in use. */
export interface TodayWorkflow extends NamedKey, TodayCounts<number | null> {
  status: "live" | "paused" | "not_in_use";
  sites: TodaySite[];
}

export interface Today {
  approvals_waiting: number;
  workflows: TodayWorkflow[];
}

export interface WorkflowMetrics {
  cases_done: number;
  /** In no other figure. */
  cases_cancelled: number;
  case_minutes_median: number | null;
  steps: {
    key: string;
    samples: number;
    wait_minutes_median: number | null;
    touch_minutes_median: number | null;
    returned: number;
    late: number;
  }[];
}

// --- Reading answers: a wrong shape is refused whole, so a half-read list never looks complete. -------------

type Row = Record<string, unknown>;
type Check = (value: unknown) => boolean;

const isText: Check = (v) => typeof v === "string";
const isName: Check = (v) => typeof v === "string" && v.trim() !== "";
const isUUID: Check = (v) => typeof v === "string" && /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i.test(v);
const isBool: Check = (v) => typeof v === "boolean";
const isCount: Check = (v) => Number.isSafeInteger(v) && (v as number) >= 0;
const isMinutes: Check = (v) => typeof v === "number" && Number.isFinite(v) && v >= 0;
const isTime: Check = (v) => typeof v === "string" && !Number.isNaN(Date.parse(v));
const isOne = (...allowed: string[]): Check => (v) => typeof v === "string" && allowed.includes(v);
const orNull = (check: Check): Check => (v) => v === null || check(v);
const isOptional = (check: Check): Check => (v) => v === undefined || v === null || check(v);
const isRow = (shape: Record<string, Check>): Check => (v) =>
  !!v && typeof v === "object" && !Array.isArray(v) && Object.entries(shape).every(([key, check]) => check((v as Row)[key]));
const isList = (check: Check): Check => (v) => Array.isArray(v) && v.every(check);
const isFlags: Check = (v) => isRow({})(v) && Object.values(v as Row).every(isBool);

/** Checks the answer and returns it unchanged. */
function read<T>(value: unknown, check: Check): T {
  if (!check(value)) throw new Error("Invalid workflow reply");
  return value as T;
}

const named = { key: isName, name_th: isText, name_en: isText };
const isStaffingList = isList(isRow({ name_th: isName, name_en: isName }));
// Only a path inside this app: never another site, "//host" or a script address.
const isAppPath: Check = (v) => typeof v === "string" && /^\/[A-Za-z0-9][A-Za-z0-9/_-]*$/.test(v);

const stuckItem = {
  id: isName, workflow_key: isName, workflow_th: isText, workflow_en: isText,
  step_key: isName, step_th: isText, step_en: isText, role_key: orNull(isName), role_th: orNull(isText), role_en: orNull(isText),
  site_code: orNull(isText), site_name: orNull(isText), status: isOne("queued", "taken", "done", "skipped", "cancelled", "withdrawn"), round: isCount,
  mine: isBool, assignee_name: orNull(isText), created_at: isTime, taken_at: orNull(isTime), due_at: orNull(isTime),
  late: isBool, triage: isBool, problem_reason: orNull(isOne(...Object.keys(PROBLEM_REASONS))),
  place: isOne("obserp", "his"), recheck: isBool, outcomes: isList(isRow(named)), link: orNull(isAppPath), can_take: isBool, can_finish: isBool,
};
const handedOver = { step_th: isText, step_en: isText, name: orNull(isText), at: isTime };
const isTeamItem = isRow({ ...stuckItem, attempt: isCount, case_id: orNull(isName), reference: orNull(isName), can_pass: isBool });
const isItem = isRow({
  ...stuckItem, attempt: isCount, case_id: isName, reference: isName, can_pass: isBool,
  moved: isOptional(isRow({ event_id: isUUID, name: orNull(isText), at: isTime, to: orNull(isText), waits_for: isOptional(isRow({ step_th: isText, step_en: isText })) })), undo_until: isOptional(isTime),
  supervisor: isOptional(isRow({ role_th: isText, role_en: isText })),
  passed_to: isOptional(isRow({ role_th: isText, role_en: isText })), alone: isOptional(isBool),
  handover: isOptional(isRow({
    given: orNull(isRow({ name: orNull(isText), at: isTime })), reversed: isOptional(isRow({ name: orNull(isText), at: isTime, reason: orNull(isText) })), answers: isList(isRow({ name_th: isText, name_en: isText, value: isBool })),
    from: isList(isRow(handedOver)),
    back: orNull(isRow({ ...handedOver, outcome_th: orNull(isText), outcome_en: orNull(isText), reason: orNull(isOne(...Object.keys(BACK_REASONS))) })),
  })),
  cancelled: isOptional(isRow({ name: orNull(isText), at: isTime, reason: isOne(...Object.keys(CANCEL_REASONS)) })),
});

const isDefinition = isRow({
  trigger: isOne("manual", "expense_submitted", "his_import"),
  facts: isList(isRow(named)),
  steps: isList(isRow({
    key: isName, name_th: isOptional(isText), name_en: isOptional(isText), block: isOne("task", "notify"),
    role: isOptional(isText), assignee: isOptional(isText), after: isList(isName),
    when: isOptional(isRow({ fact: isName, is: isBool })), minutes: isOptional(isMinutes), escalate_role: isOptional(isText),
    place: isOptional(isOne("obserp", "his")), outcomes: isList(isRow({ key: isName, goto: isOptional(isText) })),
    max_rounds: isOptional(isCount), locked: isBool, skill: isOptional(isText), recheck_of: isOptional(isName),
  })),
});
const isSetupRow = isRow({ ...named, live_version: orNull(isCount), draft_version: orNull(isCount), paused: isBool, paused_reason: orNull(isOne(...Object.keys(PAUSE_REASONS))), cases_open: isCount });
const isDraft = isRow({
  version_id: isName, version: isCount, status: isOne("draft", "published", "retired"), definition: isDefinition,
  problems: isList(isRow({ code: isName, step: isOptional(isText) })), tested_at: orNull(isTime), editors: isList(isName),
  publishers: isCount, updated_at: isTime, updated_by: orNull(isText),
  live: orNull(isDefinition),
});

const get = async (path: string, signal?: AbortSignal): Promise<unknown> => fetchJSON(BASE + path, { signal });
const post = async (path: string, body: unknown): Promise<unknown> =>
  fetchJSON(BASE + path, { method: "POST", body: JSON.stringify(body) });

// --- Staff -----------------------------------------------------------------------------------------------------

/** What this person holds, can take, or must follow up. */
export const fetchMyWork = async (signal?: AbortSignal) =>
  read<WorkList>(await get("my-work?team=1", signal), isRow({ items: isList(isItem), as_of: isTime }));

export const takeWork = async ({ id, attempt }: WorkItem) => read<WorkItem>(await post("work/take", { id, attempt }), isItem);
/** Gives a taken item back to its queue. */
export const releaseWork = async ({ id, attempt }: WorkItem, notDone?: boolean) =>
  read<WorkItem>(await post("work/release", { id, attempt, not_done: notDone }), isItem);
/** Gives back everything this person holds. `alone` counts the work nobody else at the branch can do. */
export const releaseAllWork = async () =>
  read<{ released: number; alone: number }>(await post("work/release-all", {}), isRow({ released: isCount, alone: isCount }));
/** `notDone` states that the claim was not sent, the money not taken or the patient not released. */
export const undoWork = async ({ id, attempt }: WorkItem, notDone: boolean) =>
  read<WorkItem>(await post("work/undo", { id, attempt, ...(notDone && { not_done: true }) }), isItem);

/** Someone else's Done. `reason` says what really happened, for the steps in REVERSE_REASONS only. */
export const reverseWork = async ({ id, attempt }: FinishedStep, reason?: string, caseCode?: string) =>
  read<TeamItem>(await post("work/reverse", { id, attempt, reason, case_code: caseCode }), isTeamItem);

export const fetchTeamWork = async (signal?: AbortSignal) =>
  read<{ items: TeamItem[]; as_of: string }>(await get("team", signal), isRow({ items: isList(isTeamItem), as_of: isTime }));
export const fetchPassOptions = async (id: string, signal?: AbortSignal) =>
  read<PassOptions>(await get(`work/people?id=${encodeURIComponent(id)}`, signal), isRow({
    holder: orNull(isName), holder_name: orNull(isText), people: isList(isRow({ id: isName, name: isText })),
  }));
/** To a person, or to the team (null). `holder` is who the screen said has it, so work somebody has just taken is not moved unseen. */
export const passWork = async ({ id, attempt }: TeamItem, to: string | null, holder: string | null) =>
  read<TeamItem>(await post("work/pass", { id, attempt, to, holder }), isTeamItem);
/** Sends an item that arrived as a problem back to the role it came from. */
export const returnWork = async ({ id, attempt }: WorkItem) => read<WorkItem>(await post("work/return", { id, attempt }), isItem);
/** The reason goes with a recheck that sends work back, and with nothing else. */
export const finishWork = async ({ id, attempt }: WorkItem, outcome?: string, reason?: BackReason) =>
  read<WorkItem>(await post("work/finish", { id, attempt, outcome, reason }), isItem);
export const reportWorkProblem = async ({ id, attempt }: WorkItem, reason: ProblemReason) =>
  read<WorkItem>(await post("work/problem", { id, attempt, reason }), isItem);

const isTodayStep = isRow({
  ...named, role_key: orNull(isName), role_th: orNull(isText), role_en: orNull(isText),
  open: isCount, queued: isCount, late: isCount, late_minutes: orNull(isMinutes), no_one: isCount, problem: isCount,
});
export const fetchToday = async (signal?: AbortSignal) =>
  read<Today>(await get("today", signal), isRow({
    approvals_waiting: isCount,
    workflows: isList(isRow({
      ...named, status: isOne("live", "paused", "not_in_use"),
      cases_open: orNull(isCount), cases_late: orNull(isCount), late_minutes: orNull(isMinutes),
      sites: isList(isRow({
        site_code: orNull(isText), name: orNull(isText), in_use: isBool, cases_open: isCount, cases_late: isCount, late_minutes: orNull(isMinutes),
        steps: isList((step) => {
          if (!isTodayStep(step)) return false;
          const { open, queued, no_one, late, problem } = step as TodayStep;
          return no_one <= queued && queued <= open && late <= open && problem <= open;
        }),
      })),
    })),
  }));

export const fetchStartOptions = async (signal?: AbortSignal) =>
  read<StartOptions>(await get("start-options", signal), isRow({
    workflows: isList(isRow({ ...named, facts: isList(isRow(named)) })),
    sites: isList(isRow({ site_code: isName, name: isText })),
    paused: isList(isRow({ ...named, reason: orNull(isOne(...Object.keys(PAUSE_REASONS))) })), leads: isBool, many_cases: isBool,
  }));
export const startCase = async (input: StartCaseInput) =>
  read<StartedCase>(await post("cases", input), isRow({ case_id: isName, created: isBool, needs_staff: isOptional(isStaffingList) }));

export const fetchOpenCases = async (signal?: AbortSignal) =>
  read<{ cases: OpenCase[] }>(await get("cases", signal), isRow({ cases: isList(isRow({
    id: isName, reference: orNull(isName), workflow_th: isText, workflow_en: isText, site_code: orNull(isText), site_name: orNull(isText), opened_at: isTime, opened_by_name: orNull(isText),
    progress: isOne("none", "started", "claim", "money"), held: isCount, needs_staff: isStaffingList, refusal: orNull(isName), closed_at: orNull(isTime),
    reversible: isList(isRow({ id: isName, attempt: isCount, step_key: isName, step_th: isText, step_en: isText, name: orNull(isText), at: isTime })),
  })) }));
/** Sends back what the person saw, so a case that moved on meanwhile is not ended unseen. */
export const cancelCase = async ({ id, progress }: OpenCase, reason: CancelReason) =>
  read<{ case_id: string; reference: string }>(await post("cases/cancel", { id, reason, progress }), isRow({ case_id: isName, reference: isName }));
/** Only the displayed move can be acknowledged. A cancellation is terminal. */
export const confirmCancelledWork = async ({ id, moved }: WorkItem) => {
  read(await post("work/seen", { id, event_id: moved?.event_id }), isRow({ id: isOne(id) }));
};

// --- Setup (/workflows) ----------------------------------------------------------------------------------------

export const fetchWorkflowSetup = async (signal?: AbortSignal) =>
  read<{ workflows: WorkflowRow[] }>(await get("setup", signal), isRow({ workflows: isList(isSetupRow) }));
export const fetchWorkflowDraft = async (key: string, signal?: AbortSignal) =>
  read<WorkflowDraft>(await get(`draft?key=${encodeURIComponent(key)}`, signal), isDraft);
export const saveWorkflowDraft = async (key: string, definition: WorkflowDefinition, baseVersionId: string) =>
  read<WorkflowDraft>(await post("draft", { key, definition, base_version_id: baseVersionId }), isDraft);
export const testWorkflow = async (versionId: string) =>
  read<{ ok: boolean; runs: WorkflowTestRun[] }>(await post("test", { version_id: versionId }), isRow({
    ok: isBool,
    runs: isList(isRow({
      facts: isFlags, finished: isBool,
      timeline: isList(isRow({ step: isName, role: orNull(isText), at_minute: isMinutes, due_minute: orNull(isMinutes), state: isName })),
    })),
  }));
export const publishWorkflow = async (versionId: string) =>
  read<WorkflowDraft>(await post("publish", { version_id: versionId }), isDraft);
/** Ends a draft unpublished. What is left is the live version, or the built-in steps when nothing is live. */
export const discardWorkflowDraft = async (versionId: string) =>
  read<WorkflowDraft>(await post("discard", { version_id: versionId }), isDraft);
export const pauseWorkflow = async (key: string, paused: boolean, reason?: PauseReason) =>
  read<WorkflowRow>(await post("pause", { key, paused, reason }), isSetupRow);
export const fetchWorkflowLive = async (key: string, signal?: AbortSignal) =>
  read<WorkflowLive>(await get(`live?key=${encodeURIComponent(key)}`, signal), isRow({
    cases_open: isCount,
    steps: isList(isRow({
      key: isName, queued: isCount, taken: isCount, late: isCount, triage: isCount, problem: isCount, oldest_at: orNull(isTime),
    })),
    stuck: isList(isRow(stuckItem)),
  }));
/** Dates are YYYY-MM-DD. */
export const fetchWorkflowMetrics = async (key: string, from: string, to: string, signal?: AbortSignal) =>
  read<WorkflowMetrics>(await get(`metrics?${new URLSearchParams({ key, from, to })}`, signal), isRow({
    cases_done: isCount, cases_cancelled: isCount, case_minutes_median: orNull(isMinutes),
    steps: isList(isRow({
      key: isName, samples: isCount, wait_minutes_median: orNull(isMinutes), touch_minutes_median: orNull(isMinutes),
      returned: isCount, late: isCount,
    })),
  }));

// --- Words for a refusal ---------------------------------------------------------------------------------------

const ERRORS: Record<string, [th: string, en: string]> = {
  work_not_found: ["ไม่พบงานนี้แล้ว", "This work is no longer here."],
  work_forbidden: ["คุณไม่มีสิทธิ์ทำงานนี้", "You cannot do this work."],
  work_already_taken: ["มีคนอื่นรับงานนี้แล้ว", "Someone else took this work."],
  work_changed: ["งานนี้เปลี่ยนไปแล้ว ดูรายการล่าสุด", "This work has changed. See the latest list."],
  work_decided_elsewhere: ["งานนี้ต้องตัดสินในหน้าของรายการนั้น", "Decide this on the record's own page."],
  invalid_outcome: ["เลือกผลนี้ไม่ได้ เลือกใหม่อีกครั้ง", "That result cannot be used. Choose again."],
  invalid_reason: ["เลือกเหตุผลนี้ไม่ได้ เลือกใหม่อีกครั้ง", "That reason cannot be used. Choose again."],
  invalid_reference: ["เลขที่ใช้ได้เฉพาะ A-Z ตัวเลข / _ และ -", "Use only letters A-Z, digits, / _ and - in the number."],
  invalid_facts: ["ตอบคำถามให้ครบทุกข้อ", "Answer every question."],
  draft_changed: ["มีคนอื่นแก้ฉบับร่างนี้แล้ว เปิดใหม่ก่อนแก้ต่อ", "Someone else changed this draft. Open it again before editing."],
  case_facts_differ: ["เลขที่นี้เปิดเคสไว้แล้ว แต่ตอบเรื่องประกันหรือข้อมูลอื่นไว้ไม่ตรงกัน ตรวจกับผู้ที่เปิดเคสก่อน", "This number already has an open case with a different answer, such as insurance. Check with whoever started it."],
  case_in_progress: ["มีขั้นตอนที่ทำเสร็จแล้ว ให้หัวหน้าหอผู้ป่วยเป็นผู้ยกเลิก", "A step is already finished. Ask the ward head to cancel this case."],
  case_money_taken: ["แคชเชียร์รับเงินแล้วหรือกำลังรับเงิน ให้ผู้จัดการฝ่ายบัญชีเป็นผู้ยกเลิก", "Money has been taken, or is being taken. Ask the accounting manager to cancel this case."],
  undo_too_late: ["เลิกทำไม่ได้แล้ว เพราะเกินเวลาหรือมีคนรับงานขั้นต่อไปแล้ว", "It is too late to undo: time has run out, or someone has the next step."],
  next_finished: ["งานขั้นถัดไปเสร็จแล้ว ต้องย้อนขั้นนั้นก่อน", "A later step is already finished. That one has to be reversed first."],
  settle_later_work: ["มีงานรับเงินหรือส่งเคลมค้างอยู่ ให้ฝ่ายการเงินตรวจสอบกับ HIS ก่อนย้อนขั้นตอน", "A payment or claim is pending. Ask Finance to check the HIS before reversing this step."],
  patient_released: ["ผู้ป่วยกลับบ้านแล้ว ย้อนในระบบนี้ไม่ได้ ให้แก้ยอดเงินหรือเคลมใน HIS แล้วติดต่อผู้ป่วยหรือบริษัทประกัน", "The patient has already gone home, so this cannot be reversed here. Correct the payment or claim in the HIS, then contact the patient or the insurer."],
  own_reversal: ["คุณเป็นคนกดเสร็จเอง ให้หัวหน้าอีกคนหรือผู้ดูแลระบบย้อนให้", "You pressed Done on this yourself. Another supervisor has to reverse it."],
  undo_unconfirmed: ["ยืนยันก่อนว่ายังไม่ได้ทำจริง", "First confirm that it has not really been done."],
  invalid_person: ["คนนี้รับงานนี้ไม่ได้ เลือกคนอื่น", "This person cannot do this work. Choose someone else."],
  workflow_paused: ["ขั้นตอนงานนี้หยุดชั่วคราว ให้ทำต่อแบบเดิมที่เคยทำ", "This workflow is paused. Carry on the usual manual way."],
  invalid_definition: ["ขั้นตอนงานนี้ไม่ถูกต้อง", "This workflow is not valid."],
  workflow_untested: ["ทดสอบขั้นตอนงานก่อนเผยแพร่", "Test the workflow before you publish it."],
  workflow_incomplete: ["ยังมีข้อที่ต้องแก้ก่อนเผยแพร่", "Fix the open problems before you publish."],
  own_recheck: ["คุณทำขั้นที่ต้องตรวจเอง ให้อีกคนตรวจซ้ำ", "You finished the step being checked. Someone else must recheck it."],
  own_change: ["ผู้แก้ไขเผยแพร่เองไม่ได้ ให้อีกคนอนุมัติ", "You edited this. Someone else must publish it."],
  workflow_needs_database: ["โหมดตัวอย่างบันทึกงานไม่ได้", "Demo mode cannot save work."],
};

/** False when no clear answer came back, so the change may or may not have been saved. */
export const serverRefused = (error: unknown) => error instanceof HttpError && error.status < 500;

/** One short sentence for a failed workflow call. The server's own text is never shown. With `item`, a refused Undo names the role that can still help. */
export function workflowErrorText(error: unknown, th: boolean, item?: WorkItem): string {
  const at = th ? 0 : 1;
  const code = (error as { code?: unknown } | null)?.code;
  if (code === "undo_too_late" && item) return ERRORS.undo_too_late[at] + (th
    ? ` แจ้ง${item.supervisor?.role_th ?? "เจ้าของหรือผู้ดูแลระบบ"}ให้ย้อนขั้นนี้ที่ “เคสที่เปิดอยู่”`
    : ` This role can reverse it under Open cases: ${item.supervisor?.role_en ?? "owner or administrator"}.`);
  if (typeof code === "string" && Object.hasOwn(ERRORS, code)) return ERRORS[code][at];
  if (error instanceof HttpError) {
    if (error.status === 401) return th ? "หมดเวลาเข้าสู่ระบบ เข้าสู่ระบบอีกครั้ง" : "Your sign-in has ended. Sign in again.";
    if (error.status === 403) return ERRORS.work_forbidden[at];
    if (error.status === 404) return ERRORS.work_not_found[at];
    if (error.status === 409) return ERRORS.work_changed[at];
  }
  return th ? "ยังไม่ได้รับการยืนยันจากเซิร์ฟเวอร์ ลองอีกครั้ง" : "The server has not confirmed this. Try again.";
}

// --- Times --------------------------------------------------------------------------------------------------------

/** Clock time in Bangkok, with the date when it is not the same day as `today`. */
export function clock(value: string, today: string, th: boolean) {
  const day = (v: string) => new Date(v).toLocaleDateString("en-CA", { timeZone: "Asia/Bangkok" });
  return new Intl.DateTimeFormat(th ? "th-TH" : "en-GB", {
    timeZone: "Asia/Bangkok", hour: "2-digit", minute: "2-digit", hourCycle: "h23",
    ...(day(value) === day(today) ? {} : { day: "numeric", month: "short" }),
  }).format(new Date(value));
}

export function duration(minutes: number, th: boolean) {
  const days = Math.floor(minutes / 1440), hours = Math.floor((minutes % 1440) / 60), rest = minutes % 60;
  if (days) return th ? `${days} วัน ${hours} ชม.` : `${days} d ${hours} h`;
  if (hours && !rest) return th ? `${hours} ชม.` : `${hours} h`;
  if (hours) return th ? `${hours} ชม. ${rest} นาที` : `${hours} h ${rest} min`;
  return th ? `${rest} นาที` : `${rest} min`;
}
