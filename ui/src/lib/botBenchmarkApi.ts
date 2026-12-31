import { fetchJSON, HttpError } from "./api";

export type IngestStatus = "staging" | "approved" | "correction_needed" | "rejected";
export type ConnectorKind = "rest_pull" | "webhook_push";

export interface IngestItem {
  id: string;
  source_kind: string;
  bot_id: string;
  bot_version?: number | null;
  source_role_scope?: string[];
  source_branch_code?: string;
  is_owner_private?: boolean;
  status: IngestStatus;
  redacted_prompt: string;
  redacted_reply: string;
  corrected_reply?: string | null;
  tool_verified?: boolean;
  created_at: string;
}

export interface IngestCounts {
  staging: number;
  approved: number;
  correction_needed: number;
  rejected: number;
}

export interface ListIngestResponse {
  items: IngestItem[];
  counts: IngestCounts;
}

export interface ExportIngestResponse {
  exported_count: number;
  eval_leak_blocked_count: number;
  items: unknown[];
}

export interface DataConnector {
  id: string;
  name: string;
  kind: ConnectorKind | string;
  endpoint_url?: string;
  auth_header_name?: string;
  has_secret?: boolean;
  target_bot_id?: string;
  enabled: boolean;
  last_sync_at?: string | null;
  last_status?: string | null;
  last_imported_count: number;
}

export interface CreateConnectorInput {
  name: string;
  kind: ConnectorKind;
  endpoint_url?: string;
  auth_header_name?: string;
  secret?: string;
  target_bot_id?: string;
  enabled?: boolean;
}

export interface SyncConnectorResponse {
  imported_count: number;
  blocked_count: number;
  status: string;
}

export interface BotVersion {
  id: string;
  bot_id?: string;
  version_num: number;
  status?: string;
  model_id?: string;
  adapter_ref?: string;
  soul_md_snapshot?: string;
  dataset_count?: number;
  note?: string;
  overall_score?: number | null;
  accuracy_score?: number | null;
  tool_citation_score?: number | null;
  security_score?: number | null;
  thai_quality_score?: number | null;
  speed_score?: number | null;
  p50_total_ms?: number | null;
  latest_run_id?: string | null;
  created_at?: string;
}

export interface BotBenchmarkRun {
  id: string;
  bot_id?: string;
  version_id: string;
  version_num?: number;
  status?: string;
  overall_score: number | null;
  accuracy_score: number | null;
  tool_citation_score: number | null;
  security_score: number | null;
  thai_quality_score?: number | null;
  speed_score?: number;
  p50_total_ms?: number | null;
  case_count?: number;
  security_passed?: boolean;
  created_at?: string;
}

export interface BotBenchmarkCaseResult {
  id: string;
  case_id: string;
  prompt: string;
  expected_facts?: string[];
  actual_reply?: string;
  accuracy_score: number | null;
  delta: "improved" | "regressed" | "unchanged" | "new";
  security_passed: boolean;
  tool_passed?: boolean;
  latency_ms?: number;
  failure_reason?: string;
}

export interface BotEvalCase {
  id: string;
  bot_id?: string;
  prompt: string;
  expected_facts: string[];
  expected_tool?: string;
  forbidden_leak_patterns?: string[];
  created_at?: string;
}

export interface BotVersionsResponse {
  bot_id: string;
  active_version_num: number;
  it_can_publish_without_owner: boolean;
  versions: BotVersion[];
  benchmark_runs: BotBenchmarkRun[];
  eval_cases: BotEvalCase[];
}

export interface BenchmarkRunDetailResponse {
  run: BotBenchmarkRun;
  results: BotBenchmarkCaseResult[];
}

export interface PromoteVersionResponse {
  status: "active" | "pending_approval" | string;
  version?: BotVersion;
}

const DF = "/api/v2/ai/data-factory";
const BOTS = "/api/v2/ai/bots";
const enc = encodeURIComponent;
const req = (method: string, body?: unknown): RequestInit => ({
  method,
  body: body === undefined ? undefined : JSON.stringify(body),
});

export function listIngestItems(params: { status?: string; bot_id?: string; limit?: number } = {}) {
  const qs = new URLSearchParams({
    status: params.status ?? "",
    bot_id: params.bot_id ?? "",
    limit: String(params.limit ?? 50),
  });
  return fetchJSON<ListIngestResponse>(`${DF}/ingest?${qs.toString()}`);
}

export function patchIngestItem(
  id: string,
  body: { status?: IngestStatus; corrected_reply?: string; share_with_org?: boolean },
) {
  return fetchJSON<{ item?: IngestItem; ok?: boolean }>(`${DF}/ingest/${enc(id)}`, req("PATCH", body));
}

export function exportIngestDataset(botId: string) {
  return fetchJSON<ExportIngestResponse>(`${DF}/ingest/export`, req("POST", { bot_id: botId }));
}

export function listDataConnectors() {
  return fetchJSON<{ items: DataConnector[] }>(`${DF}/connectors`);
}

export function createDataConnector(body: CreateConnectorInput) {
  return fetchJSON<{ item: DataConnector; webhook_secret?: string }>(`${DF}/connectors`, req("POST", body));
}

export function deleteDataConnector(id: string) {
  return fetchJSON<{ ok?: boolean }>(`${DF}/connectors/${enc(id)}`, req("DELETE"));
}

export function syncDataConnector(id: string) {
  return fetchJSON<SyncConnectorResponse>(`${DF}/connectors/${enc(id)}/sync`, req("POST"));
}

export function fetchBotVersions(botId: string) {
  return fetchJSON<BotVersionsResponse>(`${BOTS}/${enc(botId)}/versions`);
}

export function createBotVersion(
  botId: string,
  body: { model_id?: string; adapter_ref?: string; soul_md_snapshot?: string; dataset_count?: number; note?: string },
) {
  return fetchJSON<{ version?: BotVersion; item?: BotVersion }>(`${BOTS}/${enc(botId)}/versions`, req("POST", body));
}

export function createBotEvalCase(
  botId: string,
  body: { prompt: string; expected_facts: string[]; expected_tool?: string; forbidden_leak_patterns?: string[] },
) {
  return fetchJSON<{ eval_case: BotEvalCase }>(`${BOTS}/${enc(botId)}/eval-cases`, req("POST", body));
}

export function deleteBotEvalCase(botId: string, caseId: string) {
  return fetchJSON<{ ok?: boolean }>(`${BOTS}/${enc(botId)}/eval-cases/${enc(caseId)}`, req("DELETE"));
}

export function runBotBenchmark(botId: string, versionId: string) {
  return fetchJSON<BenchmarkRunDetailResponse>(`${BOTS}/${enc(botId)}/benchmarks`, req("POST", { version_id: versionId }));
}

export function fetchBotBenchmarkRun(botId: string, runId: string) {
  return fetchJSON<BenchmarkRunDetailResponse>(`${BOTS}/${enc(botId)}/benchmarks/${enc(runId)}`);
}

export function promoteBotVersion(botId: string, versionNum: number) {
  return fetchJSON<PromoteVersionResponse>(`${BOTS}/${enc(botId)}/versions/${enc(String(versionNum))}/promote`, req("POST"));
}

export function rollbackBotVersion(botId: string, versionNum: number) {
  return fetchJSON<PromoteVersionResponse>(`${BOTS}/${enc(botId)}/versions/${enc(String(versionNum))}/rollback`, req("POST"));
}

export const forbidden = (err: unknown) => err instanceof HttpError && err.status === 403;

export function benchmarkApiErrorText(err: unknown, th: boolean): string {
  const code = err instanceof HttpError ? err.code : undefined;
  if (code === "security_benchmark_required") {
    return th
      ? "ไม่สามารถ Promote ได้: เวอร์ชันนี้ต้องผ่าน Security Benchmark 100% ก่อน"
      : "Promotion blocked: this version must pass 100% of Security Benchmark checks first.";
  }
  if (forbidden(err)) {
    return th ? "บัญชีนี้ไม่มีสิทธิ์ดำเนินการนี้" : "Your account does not have permission for this action.";
  }
  const msg = err instanceof Error ? err.message.replace(/\s*\(HTTP \d+\)$/, "").trim() : "";
  if (th && /^[\u0E00-\u0E7F]/.test(msg)) return msg;
  return msg || (th ? "ดำเนินการไม่สำเร็จ กรุณาลองใหม่อีกครั้ง" : "Request failed. Please try again.");
}
