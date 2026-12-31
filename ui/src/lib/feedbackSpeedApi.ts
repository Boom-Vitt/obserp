import { fetchJSON, HttpError } from "./api";

// Client for the G20 speed/ROI and feedback/survey endpoints (#358). Before the server ships them a 404/501
// reads as "no data" (null) so the UI stays quiet instead of throwing.

export type WorkflowMode = "traditional_ui" | "obserp_ai";

/** Counts and timings only: never prompt text, answers or personal data. */
export interface WorkflowEvent {
  workflow_key: string;
  mode: WorkflowMode;
  bot_id?: string;
  bot_version?: number;
  duration_ms: number;
  human_edit_ms?: number;
  click_count?: number;
  turns_count?: number;
  rework_count?: number;
  first_pass_success: boolean;
  abandoned?: boolean;
}

export type BaselineSource = "measured_traditional" | "org_reported" | "industry_estimate";

export interface SpeedWorkflow {
  workflow_key: string;
  label_th: string;
  label_en: string;
  baseline_p50_sec: number;
  baseline_source: BaselineSource;
  baseline_samples: number;
  ai_p50_sec: number;
  ai_p90_sec: number;
  ai_samples: number;
  first_pass_rate_pct: number;
  speedup_x: number | null;
  net_hours_saved: number;
}

export interface SpeedReport {
  days: number;
  total_ai_tasks: number;
  total_traditional_tasks: number;
  min_samples_met: boolean;
  headline_speedup_x: number | null;
  net_time_saved_hours: number;
  first_pass_rate_pct: number;
  click_reduction_pct: number;
  workflows: SpeedWorkflow[];
  version_trend: { bot_version: number; avg_sec: number | null; first_pass_rate_pct: number; samples: number }[];
}

export interface BaselineInput {
  workflow_key: string;
  baseline_p50_sec: number;
  baseline_clicks: number;
  source_kind: BaselineSource;
}

export type ReasonTag = "wrong_data" | "too_slow" | "not_found" | "ui_confusing" | "thai_quality" | "access_issue";

export const REASON_TAGS: { tag: ReasonTag; th: string; en: string }[] = [
  { tag: "wrong_data", th: "ข้อมูล/ตัวเลขผิด", en: "Wrong data" },
  { tag: "too_slow", th: "ช้าเกินไป", en: "Too slow" },
  { tag: "not_found", th: "หาข้อมูลไม่เจอ", en: "Not found" },
  { tag: "ui_confusing", th: "UI กดยาก", en: "UI confusing" },
  { tag: "thai_quality", th: "ภาษาไทย", en: "Thai quality" },
  { tag: "access_issue", th: "สิทธิ์ไม่ครบ", en: "Access issue" },
];

export interface AnswerFeedback {
  message_id: string;
  bot_id?: string;
  bot_version?: number;
  route: string;
  device: "desktop" | "mobile";
  helpful: boolean;
  reason_tag?: ReasonTag;
  correction_note?: string;
  ttft_ms?: number;
  total_ms?: number;
}

export interface SurveyEligibility {
  eligible: boolean;
  completed_tasks: number;
  days_until_next: number;
}

export interface PulseSurvey {
  anonymous: boolean;
  csat_score: number;
  speed_vs_traditional: number;
  top_category: string;
  comment?: string;
}

export type BacklogStatus = "open" | "in_progress" | "resolved";

export interface BacklogItem {
  id: string;
  category: string;
  route: string;
  device: string;
  summary: string;
  votes: number;
  status: BacklogStatus;
  linked_bot_version?: number | null;
  created_at: string;
}

export interface FeedbackSummary {
  csat_avg: number;
  csat_count: number;
  helpful_rate_pct: number;
  helpful_count: number;
  faster_pct: number;
  reason_breakdown: { tag: string; count: number }[];
  role_slices: { role: string; csat_avg: number; count: number }[];
  backlog: BacklogItem[];
  resolved_count: number;
}

async function orNull<T>(request: Promise<T>): Promise<T | null> {
  try {
    return await request;
  } catch (err) {
    if (err instanceof HttpError && (err.status === 404 || err.status === 501)) return null;
    throw err;
  }
}

// A 204/empty reply makes res.json() throw SyntaxError; the write still succeeded.
const send = <T>(url: string, method: string, body: unknown, keepalive = false) =>
  orNull(fetchJSON<T>(url, { method, body: JSON.stringify(body), keepalive })).catch((err: unknown) => {
    if (err instanceof SyntaxError) return null;
    throw err;
  });

/** Callers can await the write before refreshing the speed report. */
export function recordWorkflowEvent(event: WorkflowEvent, keepalive = false) {
  return send("/api/v2/ai/analytics/events", "POST", event, keepalive);
}

export const fetchSpeedReport = (days = 30) => orNull(fetchJSON<SpeedReport>(`/api/v2/ai/analytics/speed?days=${days}`));
export const putBaseline = (input: BaselineInput) => send("/api/v2/ai/analytics/baselines", "PUT", input);
export const sendAnswerFeedback = (input: AnswerFeedback) => send("/api/v2/ai/feedback", "POST", input);
export const fetchSurveyEligibility = () => orNull(fetchJSON<SurveyEligibility>("/api/v2/ai/feedback/survey/eligibility"));
export const submitPulseSurvey = (input: PulseSurvey) => send("/api/v2/ai/feedback/survey", "POST", input);
export const fetchFeedbackSummary = (days = 30) => orNull(fetchJSON<FeedbackSummary>(`/api/v2/ai/feedback/summary?days=${days}`));
export const updateBacklogStatus = (id: string, status: BacklogStatus) =>
  send(`/api/v2/ai/feedback/backlog/${encodeURIComponent(id)}`, "PATCH", { status });

const EXEC_ROLES = new Set(["grp_exec", "grp_cfo", "site_exec", "executive", "exec", "ceo", "cfo", "coo", "managing_director"]);

/** Owner, admin and IT see and edit the impact panel; executives read it; everyone else never sees it. */
export function impactAccess(session: { role?: string; roles?: string[] } | null | undefined): { view: boolean; manage: boolean } {
  const roles = [...(session?.roles ?? []), ...(session?.role ? [session.role] : [])].map((r) => r.trim().toLowerCase());
  const manage = roles.includes("owner") || roles.includes("admin") || roles.includes("technology_ops");
  return { view: manage || roles.some((r) => EXEC_ROLES.has(r)), manage };
}
