import { workspaceFetch } from "../../lib/workspaceFetch";
import { fetchJSON, HttpError, httpErrorMessage, notifyUnauthorized } from "../../lib/api";

export interface DataFactoryAgentSummary {
  source: string;
  label: string;
  sessions: number;
  messages: number;
  color: string;
}

export interface DataFactoryRecentSession {
  source: string;
  label: string;
  session: string;
  color: string;
  mtime: number;
  snippet: string;
}

export interface DataFactoryProfileCounts {
  asked: number;
  thai: number;
  steer: number;
  brief: number;
  review: number;
  summary: number;
  ocr: number;
  ocr_pairs: number;
  ocr_test: number;
}

export interface DataFactoryRecommendation {
  id: string;
  title: string;
  what: string;
  have: number;
  target: number;
  status: "ready" | "prep" | "more" | "missing" | "no";
  status_label: string;
  model: string;
  next_step: string;
}

export interface DataFactoryMCPClient {
  name: string;
  key: string;
  installed: boolean;
  configured: boolean;
  detail?: string;
}

export interface DataFactoryOverview {
  updated_at: string;
  platform: string;
  store_dir: string;
  sessions: number;
  messages: number;
  pairs: number;
  train_pairs: number;
  brief_pairs: number;
  sources_count: number;
  media_count: number;
  agents: DataFactoryAgentSummary[];
  recent: DataFactoryRecentSession[];
  profile: DataFactoryProfileCounts;
  recommendations: DataFactoryRecommendation[];
  excluded: string[];
  mcp_clients: DataFactoryMCPClient[];
  train_ready: boolean;
  briefs_ready: boolean;
}

interface DataFactoryCollectResponse {
  collect: {
    reread_all: boolean;
    sources: {
      source: string;
      label: string;
      found: number;
      updated: number;
      messages: number;
      /** Transcripts that could not be read or saved. */
      failed?: number;
      /** Pasted files not saved because they could not be read or screened for patient data. */
      media_not_saved?: number;
      /** Conversations held back because they carry patient data. */
      skipped_patient_data?: number;
    }[];
    export: DataFactoryExportResult;
  };
  overview: DataFactoryOverview;
}

interface DataFactoryExportResult {
  asked: number;
  brief: number;
  duplicate: number;
  steer: number;
  machine: number;
  summary: number;
  ocr: number;
  train_file: string;
  train_briefs_file: string;
}

interface DataFactorySearchHit {
  source: string;
  label: string;
  session: string;
  ts?: string;
  role: string;
  snippet: string;
}

interface DataFactoryRecord {
  source: string;
  session: string;
  role: string;
  text: string;
  ts: string | null;
  model: string | null;
  cwd: string | null;
  media?: string[];
}

interface DataFactoryMCPInstallResult {
  name: string;
  key: string;
  installed: boolean;
  connected: boolean;
  message: string;
}

const DF_ERRORS_TH: Record<string, string> = {
  forbidden: "บัญชีนี้ไม่มีสิทธิ์ใช้โรงงานข้อมูล ให้เจ้าของหรือผู้ดูแลระบบของพื้นที่ทำงานเป็นผู้ใช้งาน",
  folder_required: "ยังไม่ได้เลือกโฟลเดอร์ เลือกโฟลเดอร์ก่อนแล้วลองอีกครั้ง",
  invalid_root: "โฟลเดอร์นี้อยู่นอกโฟลเดอร์หลักของเครื่อง หรือเป็นโฟลเดอร์ที่ซ่อนไว้ เลือกโฟลเดอร์อื่นแล้วลองใหม่",
  advisor_save_failed: "วิเคราะห์เสร็จแล้วแต่บันทึกรายงานไม่สำเร็จ ตรวจพื้นที่ว่างในเครื่องแล้วลองใหม่",
  profile_failed: "สรุปข้อมูลที่เก็บมาไม่สำเร็จ ลองใหม่อีกครั้ง",
  export_failed: "ส่งออกชุดข้อมูลไม่สำเร็จ ตรวจพื้นที่ว่างในเครื่องแล้วลองใหม่",
  ocr_index_failed: "สร้างดัชนีจากโฟลเดอร์นี้ไม่สำเร็จ ตรวจว่าโฟลเดอร์มีอยู่และเปิดอ่านได้ แล้วลองใหม่",
};

/** One line for a failed Data Factory action: on the Thai UI always a Thai sentence with a next step, never a raw code. */
export function dataFactoryErrorText(err: unknown, th: boolean): string {
  const message = (err instanceof Error ? err.message : String(err ?? "")).replace(/\s*\(HTTP \d+\)$/, "").trim();
  if (!th) return message || "Request failed. Try again.";
  // A Thai server sentence starts in Thai; "not a folder: /รายงาน" only carries a Thai path.
  if (/^[\u0E00-\u0E7F]/.test(message)) return message;
  const code = err instanceof HttpError ? (err.status === 403 ? "forbidden" : err.code ?? "") : "";
  return DF_ERRORS_TH[code] ?? "ทำรายการไม่สำเร็จ ลองใหม่อีกครั้ง หรือแจ้งผู้ดูแลระบบหากยังไม่ได้";
}

export function fetchDataFactoryOverview() {
  return fetchJSON<DataFactoryOverview>("/api/v2/ai/data-factory/overview");
}

/** D3: says in Thai what a collect or import left out; empty when nothing was. */
export function dataFactorySkipText(failed: number, mediaNotSaved: number, th: boolean, patientData = 0): string {
  const parts: string[] = [];
  if (patientData)
    parts.push(
      th
        ? `ไม่ได้เก็บบทสนทนา ${patientData} รายการ เพราะมีข้อมูลระบุตัวผู้ป่วย`
        : `${patientData} conversations were not kept because they hold patient data`,
    );
  if (failed) parts.push(th ? `อ่านหรือบันทึกบทสนทนาไม่สำเร็จ ${failed} รายการ` : `${failed} transcripts could not be read or saved`);
  if (mediaNotSaved)
    parts.push(
      th
        ? `ไฟล์แนบ ${mediaNotSaved} ไฟล์ไม่ได้บันทึก เพราะอ่านไฟล์หรือตรวจข้อมูลผู้ป่วยในไฟล์ไม่ได้ (เก็บเฉพาะข้อความ)`
        : `${mediaNotSaved} attached files were not saved: they could not be read or screened for patient data (text kept)`,
    );
  return parts.join(th ? " · " : "; ");
}

export function collectDataFactory() {
  return fetchJSON<DataFactoryCollectResponse>("/api/v2/ai/data-factory/collect", {
    method: "POST",
    body: JSON.stringify({}),
  });
}

export function searchDataFactory(q: string, source = "", limit = 25) {
  const params = new URLSearchParams({ q, limit: String(limit) });
  if (source) params.set("source", source);
  return fetchJSON<{ query: string; source: string; hits: DataFactorySearchHit[] }>(
    `/api/v2/ai/data-factory/search?${params.toString()}`,
  );
}

export function fetchDataFactorySession(source: string, session: string) {
  const params = new URLSearchParams({ source, session });
  return fetchJSON<{ source: string; label: string; session: string; messages: DataFactoryRecord[] }>(
    `/api/v2/ai/data-factory/session?${params.toString()}`,
  );
}

export async function importDataFactoryFile(file: File) {
  const form = new FormData();
  form.append("file", file);
  const res = await workspaceFetch("/api/v2/ai/data-factory/import", {
    method: "POST",
    credentials: "same-origin",
    body: form,
  });
  if (!res.ok) {
    if (res.status === 401) notifyUnauthorized();
    throw new HttpError(res.status, await httpErrorMessage(res, "/api/v2/ai/data-factory/import"));
  }
  return (await res.json()) as {
    import: { total_conversations: number; imported: number; messages: number; media_not_saved?: number; skipped_patient_data?: number; export: DataFactoryExportResult };
    overview: DataFactoryOverview;
  };
}

export function indexDataFactoryOCR(folder: string) {
  return fetchJSON<{
    ocr: { output_file: string; total: number; train: number; val: number; test: number; missing: number };
    overview: DataFactoryOverview;
  }>("/api/v2/ai/data-factory/ocr", {
    method: "POST",
    body: JSON.stringify({ folder }),
  });
}

export function exportDataFactory() {
  return fetchJSON<{ export: DataFactoryExportResult; overview: DataFactoryOverview }>(
    "/api/v2/ai/data-factory/export",
    { method: "POST", body: JSON.stringify({}) },
  );
}

export function updateDataFactoryExclude(folder: string, remove = false) {
  return fetchJSON<{
    result: { folder?: string; removed?: boolean; sessions_deleted: number; media_deleted: number; excluded: string[] };
    overview: DataFactoryOverview;
  }>("/api/v2/ai/data-factory/exclude", {
    method: "POST",
    body: JSON.stringify({ folder, remove }),
  });
}

export function logDataFactoryTurn(input: { source: string; prompt: string; response: string; model?: string }) {
  return fetchJSON<{ ok: boolean; path: string; overview: DataFactoryOverview }>(
    "/api/v2/ai/data-factory/log",
    {
      method: "POST",
      body: JSON.stringify(input),
    },
  );
}

export function connectDataFactoryMCP(only?: string[]) {
  return fetchJSON<{
    results: DataFactoryMCPInstallResult[];
    clients: DataFactoryMCPClient[];
    cli_binary: string;
  }>("/api/v2/ai/data-factory/mcp", {
    method: "POST",
    body: JSON.stringify(only && only.length > 0 ? { only } : {}),
  });
}

export function revealDataFactoryTarget(target: "store" | "train" | "train_briefs") {
  return fetchJSON<{ ok: boolean; path: string }>("/api/v2/ai/data-factory/reveal", {
    method: "POST",
    body: JSON.stringify({ target }),
  });
}

interface AdvisorHardwareSummary {
  os: string;
  arch: string;
  chip: string;
  ram_gb: number;
  disk_gb: number;
  runtimes: string[];
}

interface AdvisorModelUsageStat {
  model: string;
  messages: number;
  est_input_tokens: number;
  est_output_tokens: number;
  est_cloud_cost_usd: number;
}

interface AdvisorAgentUsageStats {
  source: string;
  label: string;
  sessions: number;
  messages: number;
  user_messages: number;
  assistant_messages: number;
  est_input_tokens: number;
  est_output_tokens: number;
  est_cloud_cost_usd: number;
  top_models: AdvisorModelUsageStat[];
}

interface AdvisorWorkloadCluster {
  id: string;
  label: string;
  examples: number;
  share_pct: number;
  est_monthly_cost_usd: number;
  offload_potential_pct: number;
  evidence_note: string;
}

interface AdvisorDiskFolderSummary {
  name: string;
  path: string;
  files: number;
  total_bytes: number;
  kind: "dataset" | "code" | "ocr_media" | "audio" | "models" | "mixed";
  highlights: string[];
}

interface AdvisorDiskCorpusSummary {
  scanned_roots: string[];
  skipped_permission: number;
  files_scanned: number;
  total_bytes: number;
  truncated: boolean;
  dataset_files: number;
  dataset_bytes: number;
  image_files: number;
  pdf_files: number;
  audio_files: number;
  local_model_files: number;
  languages: { language: string; files: number; bytes: number }[];
  top_folders: AdvisorDiskFolderSummary[];
}

interface AdvisorDiskEvidence {
  scanned_at: string;
  home_dir: string;
  store_dir: string;
  total_sessions: number;
  total_messages: number;
  est_total_input_tokens: number;
  est_total_output_tokens: number;
  est_total_cloud_cost_usd: number;
  est_monthly_spend_usd: number;
  active_days: number;
  agents: AdvisorAgentUsageStats[];
  workloads: AdvisorWorkloadCluster[];
  top_projects: { name: string; sessions: number; messages: number }[];
  profile: DataFactoryProfileCounts;
  disk: AdvisorDiskCorpusSummary;
  hardware: AdvisorHardwareSummary;
}

interface AdvisorResearchPaper {
  id: string;
  title: string;
  authors: string;
  published: string;
  summary: string;
  url: string;
  source: "curated" | "arxiv_live";
  topic: string;
}

interface AdvisorTrendingModel {
  repo_id: string;
  downloads: number;
  likes: number;
  pipeline_tag: string;
  tags: string[];
  url: string;
  fit_note: string;
  source: "curated" | "huggingface_live";
}

interface AdvisorResearchTrends {
  fetched_at: string;
  web_search_used: boolean;
  queries_sent: string[];
  web_errors: string[];
  papers: AdvisorResearchPaper[];
  trending_models: AdvisorTrendingModel[];
}

export interface AdvisorStrategyProposal {
  id: string;
  strategy: "finetune" | "from_scratch" | "hybrid_rag";
  readiness: "ready" | "prep" | "collect_more";
  title: string;
  summary: string;
  target_agents: string[];
  base_model_or_arch: string;
  training_method: string;
  hardware_fit: string;
  est_cost_reduction_pct: number;
  est_monthly_savings_usd: number;
  profit_impact: string;
  evidence_summary: string;
  paper_ids: string[];
  trending_repos: string[];
  action_steps: string[];
}

interface AdvisorLocalAIAnalysis {
  used: boolean;
  provider?: string;
  model?: string;
  locale?: string;
  generated_at?: string;
  markdown?: string;
  error?: string;
}

interface AdvisorReport {
  generated_at: string;
  evidence: AdvisorDiskEvidence;
  research: AdvisorResearchTrends;
  proposals: AdvisorStrategyProposal[];
  local_ai: AdvisorLocalAIAnalysis;
}

export interface AdvisorLocalAIInfo {
  available: boolean;
  provider: string;
  origin: string;
  default_model: string;
  models: { name: string; size?: number; capabilities?: string[] }[];
  reason?: string;
}

interface DataFactoryAdvisorState {
  has_report: boolean;
  report: AdvisorReport | null;
  hardware: AdvisorHardwareSummary;
  local_ai: AdvisorLocalAIInfo;
}

export function fetchDataFactoryAdvisor() {
  return fetchJSON<DataFactoryAdvisorState>("/api/v2/ai/data-factory/advisor");
}

export function runDataFactoryAdvisor(input: {
  roots?: string[];
  include_internet: boolean;
  use_local_ai: boolean;
  model?: string;
  locale: "th" | "en";
}) {
  return fetchJSON<{ report: AdvisorReport; hardware: AdvisorHardwareSummary; local_ai: AdvisorLocalAIInfo }>(
    "/api/v2/ai/data-factory/advisor/analyze",
    {
      method: "POST",
      body: JSON.stringify(input),
    },
  );
}

interface GraphCommunityHub {
  id: string;
  label: string;
  path?: string;
  node_count: number;
  summary: string;
}

export interface PipelineRun {
  id: string;
  status: "running" | "completed" | "paused" | "failed";
  stage: "discover" | "chunk_graph" | "vector_index" | "community_link" | "summarize" | "done";
  roots: string[];
  total_items: number;
  processed_items: number;
  skipped_unchanged: number;
  nodes_written: number;
  edges_written: number;
  vectors_indexed: number;
  embed_mode: string;
  duration_ms: number;
  error?: string;
  started_at: string;
  updated_at: string;
  finished_at?: string;
}

export interface GraphStats {
  db_path: string;
  db_bytes: number;
  total_nodes: number;
  total_edges: number;
  vectors_indexed: number;
  embed_mode: string;
  nodes_by_kind: Record<string, number>;
  last_run?: PipelineRun | null;
  top_communities: GraphCommunityHub[];
  top_entities?: GraphCommunityHub[];
  sample_edges?: GraphEdgeView[];
}

export interface GraphStatsResponse {
  stats: GraphStats;
  local_ai: AdvisorLocalAIInfo;
  pipeline_running: boolean;
  active_task_ids: string[];
  confirmed_roots?: string[];
}

export interface GraphRetrievedNode {
  id: string;
  kind: string;
  label: string;
  path?: string;
  source?: string;
  snippet: string;
  score: number;
  match_kinds: string[];
  hop: number;
  token_est: number;
}

export interface GraphEdgeView {
  src_id: string;
  src_label: string;
  relation: string;
  dst_id: string;
  dst_label: string;
  weight: number;
}

export interface GraphContextPack {
  query: string;
  budget_tokens: number;
  used_tokens: number;
  embed_mode: string;
  vector_hits: number;
  fts_hits: number;
  graph_expanded: number;
  nodes: GraphRetrievedNode[];
  edges: GraphEdgeView[];
  formatted_prompt: string;
}

interface LongTermTaskStep {
  id: string;
  task_id: string;
  step_index: number;
  title: string;
  query: string;
  status: "pending" | "running" | "done" | "failed";
  context_tokens_used: number;
  retrieved_nodes: string[];
  output: string;
  error?: string;
  started_at?: string;
  finished_at?: string;
}

interface LongTermTask {
  id: string;
  title: string;
  goal: string;
  status: "pending" | "running" | "paused" | "completed" | "failed";
  model?: string;
  locale: string;
  context_budget_tokens: number;
  current_step: number;
  total_steps: number;
  working_memory?: string;
  final_output?: string;
  error?: string;
  created_at: string;
  updated_at: string;
  steps: LongTermTaskStep[];
}

export interface GraphViewNode {
  id: string;
  kind: string;
  /** person, department, document, product, customer, vendor, account or other */
  type: string;
  label: string;
  path?: string;
  summary?: string;
  degree: number;
  updated_at: string;
}

export interface GraphViewEdge {
  src: string;
  dst: string;
  relation: string;
  weight: number;
  updated_at: string;
}

export interface GraphViewResult {
  nodes: GraphViewNode[];
  edges: GraphViewEdge[];
  total: number;
  last_run?: PipelineRun | null;
}

/** The graph this viewer's role may see. With ids: those nodes and their direct neighbours. */
export function fetchDataFactoryGraphView(ids: string[] = []) {
  const q = ids.map((id) => `id=${encodeURIComponent(id)}`).join("&");
  return fetchJSON<GraphViewResult>(`/api/v2/ai/data-factory/graph/view${q ? `?${q}` : ""}`);
}

export function fetchDataFactoryGraphStats() {
  return fetchJSON<GraphStatsResponse>("/api/v2/ai/data-factory/graph/stats");
}

export function fetchDataFactoryPipelineStatus() {
  return fetchJSON<{ running: boolean; runs: PipelineRun[]; stats: GraphStats }>(
    "/api/v2/ai/data-factory/pipeline/status",
  );
}

export function confirmDataFactoryPipelineRoots(roots: string[]) {
  return fetchJSON<{ confirmed_roots: string[]; resolved_roots?: string[] }>(
    "/api/v2/ai/data-factory/pipeline/roots",
    {
      method: "POST",
      body: JSON.stringify({ roots, confirm: true }),
    },
  );
}

export function removeDataFactoryPipelineRoots(roots: string[]) {
  return fetchJSON<{ confirmed_roots: string[] }>("/api/v2/ai/data-factory/pipeline/roots", {
    method: "POST",
    body: JSON.stringify({ roots, remove: true }),
  });
}

export function runDataFactoryPipeline(input: {
  roots: string[];
  max_files?: number;
  include_disk?: boolean;
  include_sessions?: boolean;
  include_ocr?: boolean;
  summarize_communities?: boolean;
  model?: string;
  sync?: boolean;
}) {
  return fetchJSON<{ started?: boolean; running: boolean; run?: PipelineRun; stats: GraphStats }>(
    "/api/v2/ai/data-factory/pipeline/run",
    {
      method: "POST",
      body: JSON.stringify(input),
    },
  );
}

export function queryDataFactoryGraph(input: { query: string; budget_tokens?: number; hops?: number }) {
  return fetchJSON<GraphContextPack>("/api/v2/ai/data-factory/graph/query", {
    method: "POST",
    body: JSON.stringify(input),
  });
}

export function fetchDataFactoryTasks() {
  return fetchJSON<{ tasks: LongTermTask[]; active_task_ids: string[] }>("/api/v2/ai/data-factory/tasks");
}

export function createDataFactoryTask(input: {
  title?: string;
  goal: string;
  context_budget_tokens?: number;
  model?: string;
  locale?: "th" | "en";
  use_local_ai?: boolean;
  auto_start?: boolean;
  sync?: boolean;
}) {
  return fetchJSON<{ task: LongTermTask; running?: boolean }>("/api/v2/ai/data-factory/tasks", {
    method: "POST",
    body: JSON.stringify(input),
  });
}

export function runDataFactoryTask(input: {
  id: string;
  model?: string;
  use_local_ai?: boolean;
  sync?: boolean;
}) {
  return fetchJSON<{ task: LongTermTask; running: boolean }>("/api/v2/ai/data-factory/tasks/run", {
    method: "POST",
    body: JSON.stringify(input),
  });
}

export function pauseDataFactoryTask(id: string) {
  return fetchJSON<{ task: LongTermTask }>("/api/v2/ai/data-factory/tasks/pause", {
    method: "POST",
    body: JSON.stringify({ id }),
  });
}

export function deleteDataFactoryTask(id: string) {
  return fetchJSON<{ ok: boolean; id: string }>(`/api/v2/ai/data-factory/tasks?id=${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}

export interface BotRole {
  id: string;
  name: string;
  domain: string;
  description: string;
  system_prompt: string;
  base_model: string;
  active_model: string;
  is_baseline: boolean;
  filter_keywords: string[];
  graph_budget_tokens: number;
  temperature: number;
  train_examples: number;
  valid_examples: number;
  feedback_count: number;
  status: "baseline" | "ready" | "finetuned";
  last_finetuned_at?: string;
  updated_at: string;
}

interface FineTuneCapabilities {
  direct_mlx_only?: boolean;
  mlx_lora: boolean;
  llama_finetune: boolean;
}

interface FineTuneRun {
  id: string;
  role_id: string;
  method: "mlx_lora" | "llama_finetune";
  base_model: string;
  output_model: string;
  status: "running" | "completed" | "failed";
  train_examples: number;
  valid_examples: number;
  dataset_dir: string;
  artifact_path?: string;
  log_text?: string;
  error?: string;
  duration_ms: number;
  started_at: string;
  finished_at?: string;
}

interface RoleDatasetSummary {
  role_id: string;
  dataset_dir: string;
  train_file: string;
  valid_file: string;
  train_examples: number;
  valid_examples: number;
  domain_matches: number;
  feedback_pairs: number;
}

interface BenchmarkTrackResult {
  track: "opensource_base" | "opensource_finetuned" | "gemini_4_carbon";
  measurement_kind: "live_measured" | "published_reference";
  adaptation_kind?: string;
  prompt_source?: string;
  label: string;
  model: string;
  samples_evaluated: number;
  errors_count?: number;
  avg_quality_score: number;
  quality_delta_vs_base: number;
  avg_latency_ms: number;
  tokens_per_sec: number;
  avg_output_tokens: number;
  api_cost_usd_per_1k: number;
  api_cost_std_usd_per_1k?: number;
  electricity_usd_per_1k: number;
  wh_per_1k_prompts: number;
  gco2e_per_1k_prompts: number;
  metrics_unavailable?: string[];
  published_benchmarks?: string[];
  privacy_guarantee: string;
  notes: string;
}

interface BenchmarkPromptCase {
  index: number;
  origin: "held_out_valid" | "synthetic_probe";
  prompt: string;
  expected_excerpt: string;
  base_output_excerpt: string;
  base_score: number;
  base_latency_ms: number;
  base_error?: string;
  ft_output_excerpt: string;
  ft_score: number;
  ft_latency_ms: number;
  ft_error?: string;
  graph_tokens_used: number;
}

interface BenchmarkReport {
  id: string;
  role_id: string;
  role_name: string;
  base_model: string;
  finetuned_model: string;
  created_at: string;
  tracks: BenchmarkTrackResult[];
  cases: BenchmarkPromptCase[];
  references: { id: string; title: string; finding: string }[];
  methodology: string;
}

export function fetchDataFactoryRoles() {
  return fetchJSON<{
    roles: BotRole[];
    capabilities: FineTuneCapabilities;
    local_ai: AdvisorLocalAIInfo;
  }>("/api/v2/ai/data-factory/roles");
}

export function upsertDataFactoryRole(input: {
  id?: string;
  name: string;
  domain?: string;
  description?: string;
  system_prompt: string;
  base_model?: string;
  filter_keywords?: string[];
  graph_budget_tokens?: number;
  temperature?: number;
}) {
  return fetchJSON<{ role: BotRole; roles: BotRole[] }>("/api/v2/ai/data-factory/roles", {
    method: "POST",
    body: JSON.stringify(input),
  });
}

export function deleteDataFactoryRole(id: string) {
  return fetchJSON<{ ok: boolean; id: string; roles: BotRole[] }>(
    `/api/v2/ai/data-factory/roles?id=${encodeURIComponent(id)}`,
    { method: "DELETE" },
  );
}

export function buildDataFactoryRoleDataset(role_id: string) {
  return fetchJSON<{ summary: RoleDatasetSummary; role: BotRole }>("/api/v2/ai/data-factory/roles/dataset", {
    method: "POST",
    body: JSON.stringify({ role_id }),
  });
}

export function runDataFactoryRoleFineTune(input: {
  role_id: string;
  method: "mlx_lora" | "llama_finetune";
  base_model?: string;
  iters?: number;
  gguf_path?: string;
}) {
  return fetchJSON<{ run: FineTuneRun; role: BotRole; roles: BotRole[]; runs: FineTuneRun[] }>(
    "/api/v2/ai/data-factory/roles/finetune",
    {
      method: "POST",
      body: JSON.stringify(input),
    },
  );
}

export function fetchDataFactoryBenchmark(roleID = "") {
  const qs = roleID ? `?role_id=${encodeURIComponent(roleID)}` : "";
  return fetchJSON<{ latest: BenchmarkReport | null; runs: BenchmarkReport[] }>(
    `/api/v2/ai/data-factory/benchmark${qs}`,
  );
}

export function runDataFactoryBenchmark(input: {
  role_id: string;
  base_model?: string;
  finetuned_model?: string;
  max_samples?: number;
}) {
  return fetchJSON<{ report: BenchmarkReport; runs: BenchmarkReport[] }>("/api/v2/ai/data-factory/benchmark", {
    method: "POST",
    body: JSON.stringify(input),
  });
}
