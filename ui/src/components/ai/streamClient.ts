import { fileReviewCode, storedAttachments, type StoredAttachmentRef } from "../../lib/storageFilesApi";
import type { OutputTemplate } from "./OcrTemplates";
import { workspaceFetch } from "../../lib/workspaceFetch";
import { fetchJSON, HttpError, httpErrorMessage, notifyUnauthorized } from "../../lib/api";

// Lives here, not in aiQueue.ts, so the app-core chunk does not pull the queue hook in.
export const queuePlaceLine = (place: number, th: boolean) =>
  th ? `คิวที่ ${place} — กำลังตอบผู้ใช้ก่อนหน้า` : `Queue position ${place}: answering earlier users first`;

export interface LocalModelInfo {
  name: string;
  size: number;
  parameter_size?: string;
  quantization?: string;
  family?: string;
  capabilities?: string[];
}

export interface LocalRuntimesStatus {
  direct_mlx_only?: boolean;
  llamacpp_installed: boolean;
  llamacpp_binary?: string;
  mlx_supported: boolean;
  mlx_installed: boolean;
  mlx_binary?: string;
  managed_active: boolean;
  managed_provider?: string;
  managed_model_id?: string;
  managed_origin?: string;
}

export interface AIStatusResponse {
  available: boolean;
  origin: string;
  provider?: string;
  protocol?: string;
  runtimes?: LocalRuntimesStatus;
  default_model: string;
  models: LocalModelInfo[];
  vision_models?: string[];
  embedding_models?: string[];
  ocr_ready?: boolean;
  rag_ready?: boolean;
  memory_ready?: boolean;
  data_factory_enabled?: boolean;
  tools?: string[];
  harness_db_active?: boolean;
  tesseract_available?: boolean;
  org_id?: string;
  privacy?: string;
  reason?: string;
  mobile_mode?: boolean;
  tailscale_origin?: string;
}

/** #915: a phone kernel never calls a model; it reports org_server_link and AI runs on the linked organisation Mac. */
export function aiViaOrgServer(status?: AIStatusResponse): boolean {
  return status?.privacy === "org_server_link";
}

/** AI can answer: a model here, or the phone's healthy link to the organisation Mac. */
export function aiReady(status?: AIStatusResponse): boolean {
  return Boolean(status?.available) || aiViaOrgServer(status);
}

export function selectableChatModels(models: LocalModelInfo[] = [], directMLX = false) {
  return directMLX ? models.filter((m) => m.capabilities?.includes("completion")) : models;
}

interface TailscaleAIConfigResponse {
  ok?: boolean;
  mobile_mode?: boolean;
  tailscale_origin: string;
  default_origin?: string;
  available?: boolean;
  models_count?: number;
}

export interface HFModelCatalogItem {
  id: string;
  label: string;
  provider: "llamacpp" | "mlx";
  role: "chat" | "embedding";
  hf_repo: string;
  hf_file?: string;
  est_size_gb: number;
  min_ram_gb: number;
  license: string;
  platforms?: string[];
  recommended?: boolean;
}

export interface InstalledLocalModel {
  id: string;
  provider: "llamacpp" | "mlx";
  role: string;
  hf_repo?: string;
  hf_file?: string;
  path: string;
  size_bytes: number;
  sha256?: string;
  verified_at?: string;
}

export interface HFDownloadJob {
  id: string;
  provider: string;
  role: string;
  hf_repo: string;
  hf_file?: string;
  status: "downloading" | "verifying" | "ready" | "failed";
  bytes_downloaded: number;
  total_bytes: number;
  error?: string;
  updated_at: string;
}

export interface AIModelsResponse {
  catalog: HFModelCatalogItem[];
  installed: InstalledLocalModel[];
  cached_ids?: string[] | null;
  downloads: HFDownloadJob[];
  runtimes: LocalRuntimesStatus;
  models_dir: string;
  can_manage: boolean;
  /** True when this daemon runs on a phone or tablet with no local runtimes of its own. */
  mobile_mode?: boolean;
}

/** Short name of the runtime that is serving models right now. */
export function localAIProviderName(provider?: string): string {
  if (provider === "llamacpp") return "llama.cpp";
  if (provider === "mlx") return "MLX";
  if (provider === "vllm") return "vLLM";
  return "Local AI";
}

interface HubItemState {
  state: "installed" | "downloading" | "failed" | "idle";
  /** Whole percent, or null while the total size is still unknown. */
  pct: number | null;
  error?: string;
}

/** What one catalog entry or custom pull is doing, from the hub's installed list and jobs. */
export function hubItemState(id: string, hub: Pick<AIModelsResponse, "installed" | "downloads" | "cached_ids">): HubItemState {
  if (hub.cached_ids?.includes(id) || hub.installed.some((m) => m.id === id)) return { state: "installed", pct: 100 };
  const job = hub.downloads.find((d) => d.id === id);
  if (!job || job.status === "ready") return { state: "idle", pct: null };
  if (job.status === "failed") return { state: "failed", pct: null, error: job.error || "Download failed" };
  const pct =
    job.total_bytes > 0 ? Math.min(100, Math.floor((job.bytes_downloaded / job.total_bytes) * 100)) : null;
  return { state: "downloading", pct };
}

export interface RAGHit {
  id: string;
  source_kind: string;
  source_id: string;
  module: string;
  title: string;
  href: string;
  content: string;
  match_kind: string;
  score: number;
  created_at?: string;
}

export type ChatSearchResult = Readonly<Pick<RAGHit, "source_kind" | "source_id" | "title" | "href">>;

// Only personal standalone scans have v4 ids. Bound chat attachments require their original turn.
export function isPersonalScanId(id: unknown): id is string {
  return typeof id === "string" && /^[\da-f]{8}-[\da-f]{4}-4[\da-f]{3}-[89ab][\da-f]{3}-[\da-f]{12}$/i.test(id);
}

export function isScanHit(hit: ChatSearchResult) {
  const id = hit?.source_id;
  return hit?.source_kind === "ocr" && isPersonalScanId(id) && hit.href === "/ocr?scan=" + id;
}

interface RAGSearchResponse {
  refused?: boolean;
  guardrail_status?: string;
  query: string;
  terms: string[];
  vector_active: boolean;
  pgvector_ext?: boolean;
  embedding_model?: string;
  indexed_sources: number;
  indexed_chunks: number;
  harness_db_active: boolean;
  hits: RAGHit[];
  notice?: string;
}

interface RAGIndexResponse {
  ok: boolean;
  indexed_sources: number;
  indexed_chunks: number;
  embedding_model?: string;
  vector_active: boolean;
  harness_db_active: boolean;
  org_id: string;
}

export type MemoryKind = "fact" | "preference" | "decision";

export interface AIMemoryItem {
  id: string;
  org_id: string;
  user_id: string;
  content: string;
  kind: string;
  confidence: number;
  revision: number;
  source_conversation_id?: string;
  created_at?: string;
  updated_at?: string;
  match_source?: string;
  score?: number;
}

export interface MemoryEventPayload {
  action: "remembered" | "forgotten" | "not_forgotten" | "forget_pending" | "rejected";
  deduplicated?: boolean;
  reason?: string;
  memory?: AIMemoryItem;
  candidates?: AIMemoryItem[]; // not_forgotten: close saved memories; forget_pending: all that match. Nothing was deleted
  confirm_token?: string; // forget_pending: the one confirm for confirmBulkForget
}

export interface ToolEventPayload {
  name: string;
  status: "running" | "done" | "error";
  summary?: string;
}

export interface ChatTurnMessage {
  /** Absent on older user turns whose origin is unknown. */
  voice?: boolean;
  /** A server-bound scan of the single attachment on this ERP user turn. */
  ocr_context_id?: string;
  ocr_unavailable?: boolean;
  created_at?: string;
  attachments?: StoredAttachmentRef[];
  role: "user" | "assistant";
  content: string;
  thinking?: string;
  rag_hits?: readonly (RAGHit | ChatSearchResult)[];
  recalled_memories?: AIMemoryItem[];
  memory_events?: MemoryEventPayload[];
  tool_events?: ToolEventPayload[];
  /** The model hit its output-token limit, so the answer ends early. */
  truncated?: boolean;
  partial?: boolean;
  /** The turn's place in line for an AI seat (1 = next); cleared once it is seated. */
  queue_position?: number;
  /** Older turns were left out of the prompt; the rolling summary stands in for them. */
  context_trimmed?: boolean;
  rolling_summary_active?: boolean;
  bot_role_id?: string;
  bot_role_name?: string;
  /** Data Factory graph nodes and links the answer was built from ("Show me why"). */
  graph_vector_hits?: GraphAnswerHit[];
  graph_vector_edges?: GraphAnswerEdge[];
}

export interface GraphAnswerHit {
  id: string;
  kind: string;
  label: string;
  path?: string;
  snippet?: string;
}

export interface GraphAnswerEdge {
  src_id: string;
  dst_id: string;
  relation: string;
}

const AGENT_TOOL_LABELS: Record<string, { th: string; en: string }> = {
  get_finance_overview: { th: "อ่านสรุปการเงินและเงินสด", en: "Finance Overview" },
  list_invoices: { th: "ตรวจรายการใบแจ้งหนี้", en: "Invoices Check" },
  list_expenses: { th: "ตรวจค่าใช้จ่ายรออนุมัติ", en: "Expense Claims" },
  observe_sales_team: { th: "ดูผลงานทีมขายและไปป์ไลน์", en: "Sales Team Pipeline" },
  observe_crm_inbox: { th: "ดูคิวแชทลูกค้าและ CRM", en: "CRM Customer Queue" },
  list_team_activity: { th: "ดูรายชื่อพนักงาน · POS · นัดหมาย", en: "Team Activity" },
  list_inventory_products: { th: "ตรวจคลังสินค้าและสินค้า", en: "Inventory & Products" },
  list_purchase_orders: { th: "ตรวจรายการใบสั่งซื้อ", en: "Purchase Orders" },
  list_purchase_requisitions: { th: "ตรวจรายการใบขอซื้อ", en: "Purchase Requisitions" },
  list_vendors: { th: "ดูรายชื่อผู้ขาย", en: "Vendors" },
  list_leave_requests: { th: "ตรวจรายการการลา", en: "Leave Requests" },
  search_knowledge_rag: { th: "ค้นหาฐานความรู้บริษัท", en: "Knowledge Search" },
  search_data_factory: { th: "ค้นหาบันทึก Data Factory", en: "Data Factory Search" },
  recall_memory: { th: "เรียกดูความจำระยะยาว", en: "Recall Memory" },
  save_memory: { th: "บันทึกลงความจำระยะยาว", en: "Save Memory" },
  forget_memory: { th: "ลบความจำระยะยาว", en: "Forget Memory" },
  think: { th: "วางแผนขั้นตอนก่อนตอบ", en: "Planning" },
  get_hospital_overview: { th: "อ่านภาพรวมงานหลังบ้านโรงพยาบาล", en: "Hospital Overview" },
  search_hospital_sop: { th: "ค้นหาระเบียบปฏิบัติโรงพยาบาล (SOP)", en: "Hospital SOP Search" },
  check_gworkspace_dlp: { th: "ตรวจข้อมูลอ่อนไหวก่อนส่งออก", en: "Workspace DLP Check" },
  get_erp_suite_overview: { th: "อ่านภาพรวมระบบ ERP", en: "ERP Suite Overview" },
  get_dynamic_orm_overview: { th: "ดูโมเดลข้อมูลที่สร้างเอง", en: "Custom Models Overview" },
  propose_erp_action: { th: "เสนอรายการรอยืนยันก่อนบันทึก", en: "Propose ERP Action" },
  propose_reminder: { th: "ตั้งการแจ้งเตือน", en: "Set a Reminder" },
};

export function formatAgentToolLabel(name: string, th: boolean): string {
  const entry = AGENT_TOOL_LABELS[name];
  if (entry) {
    return th ? entry.th : entry.en;
  }
  return name.replace(/_/g, " ");
}

/**
 * Resolves the compact live activity status line shown above the mobile composer while streaming.
 */
export function resolveLiveAgentStatus(
  messages: ChatTurnMessage[],
  streaming: boolean,
  th: boolean,
  modelLoading = false,
): string | null {
  if (!streaming) return null;
  const last = messages[messages.length - 1];
  if (last && last.role === "assistant") {
    const runningTool = last.tool_events?.find((te) => te.status === "running");
    if (runningTool) {
      const label = formatAgentToolLabel(runningTool.name, th);
      return th ? `กำลังใช้ ${label}...` : `Running ${label}...`;
    }
    if (last.content.trim().length > 0) {
      return th ? "กำลังเรียบเรียงคำตอบ..." : "Drafting response...";
    }
    if (last.thinking && last.thinking.trim().length > 0) {
      return th ? "กำลังวิเคราะห์ข้อมูล..." : "Analyzing data...";
    }
    const place = last.queue_position ?? 0;
    if (place > 0) {
      return queuePlaceLine(place, th);
    }
  }
  if (modelLoading) {
    return th ? "กำลังโหลดโมเดล AI… ครั้งแรกใช้เวลาสักครู่" : "Loading the AI model… the first answer takes a little longer";
  }
  return th ? "กำลังตรวจข้อมูลบริษัท..." : "Checking company data...";
}

export interface AgentConversation {
  other_site?: boolean;
  bot_id?: string | null;
  id: string;
  org_id: string;
  user_id: string;
  title: string;
  messages: ChatTurnMessage[];
  revision: number;
  updated_at: string;
}

export interface AgentConversationSummary {
  bot_id?: string | null;
  id: string;
  org_id?: string;
  user_id?: string;
  title: string;
  revision?: number;
  updated_at: string;
  messages?: ChatTurnMessage[];
}

type StreamAIChatEvent =
  | {
      type: "meta";
      model?: string;
      graph_vector_hits?: GraphAnswerHit[] | null;
      graph_vector_edges?: GraphAnswerEdge[] | null;
      scope?: string;
      reasoning_effort?: string;
      id_slot?: number;
      conversation_id?: string;
      rag_hits?: RAGHit[];
      recalled_memories?: AIMemoryItem[];
      tools?: string[];
      vector_active?: boolean;
      rolling_summary_active?: boolean;
      bot_role_id?: string;
      bot_role_name?: string;
      tainted?: boolean;
    }
  | { type: "tool_call"; name: string }
  | { type: "tool_result"; name: string; ok: boolean; summary?: string }
  | {
      type: "memory_event";
    } & MemoryEventPayload
  | {
      type: "approval_event";
      action: "staged" | "rejected";
      reason?: string;
      approval?: { id: string; action_type: string; payload?: Record<string, unknown> };
      /** A refusal the reviewer must act on: a Thai sentence and the flagged fields. */
      message?: string;
      fields?: Record<string, string>;
    }
  | { type: "thinking"; delta: string }
  | { type: "token"; delta: string }
  | {
      type: "approval_event";
      action: "staged" | "rejected";
      reason?: string;
      approval?: Record<string, unknown>;
      /** A refusal the reviewer must act on: a Thai sentence and the flagged fields. */
      message?: string;
      fields?: Record<string, string>;
    }
  | { type: "truncated"; reason: "length" }
  | { type: "context_trimmed" }
  | { type: "done"; created_at?: string; user_created_at?: string; message_id?: string; partial?: boolean; conversation_id?: string; bot_id?: string; model?: string; duration_ms?: number; saved?: boolean; reply_source?: string; rag_hits?: RAGHit[] | null }
  | { type: "error"; code?: string; message?: string }
  /** The stream is open; the server sends it again once the turn has its AI seat. */
  | { type: "conversation"; conversation_id: string; title?: string }
  | { type: "status"; message?: string }
  /** The turn waits for an AI seat; position 1 is next. The UI words the line itself. */
  | { type: "queue"; position: number; message?: string };

export interface OCREngineInfo {
  id: string;
  label: string;
  kind: "vision" | "tesseract";
  recommended?: boolean;
  size_bytes?: number;
}

export interface OCREnginesResponse {
  reason?: string;
  available: boolean;
  provider?: string;
  origin?: string;
  engines: OCREngineInfo[];
  tesseract_available: boolean;
  org_id?: string;
}

export interface OCRFieldMeta {
  confidence: number;
  source: string;
}

export interface OCRFields {
  vendor?: string | null;
  date?: string | null;
  documentNumber?: string | null;
  description?: string | null;
  subtotalSatang?: number | null;
  vatSatang?: number | null;
  totalSatang?: number | null;
  taxId?: string | null;
  branch?: string | null;
  currency?: string | null;
  whtSatang?: number | null;
  lineItems?: Array<{
    description: string;
    quantity?: number | null;
    unitPriceSatang?: number | null;
    totalSatang?: number | null;
  }>;
}

export interface OCRScanResult {
  extracted_fields?: {key: string; label: string; value: string}[];
  template_name?: string;
  output_format?: OutputTemplate["format"];
  id: string;
  filename: string;
  mode: string;
  model: string;
  engine: string;
  mime: string;
  width: number;
  height: number;
  raw_text: string;
  fields: OCRFields;
  field_meta?: Record<string, OCRFieldMeta>;
  /** Field key → plain-Thai reason a rule check failed; each must be corrected or confirmed before saving. */
  field_flags?: Record<string, string>;
  /** Field key → the page it was read from, for a multi-page PDF. */
  field_pages?: Record<string, number>;
  warnings: string[];
  /** Pages of a multi-page PDF with no readable text (1-based), set by scanPdf. */
  blank_pages?: number[];
  /** Set when the scan was read but not stored; it then has no id and cannot become an expense. */
  save_error?: string;
  prompt_injection_detected?: boolean;
  safety_issues?: string[];
  /** Only on the initial response, never saved in OCR history. */
  receipt_image?: string;
  raster_sha256: string;
  text_sha256: string;
  duration_ms: number;
  created_at: string;
}

export interface OCRHistoryItem {
  id: string;
  created_at: string;
  result: OCRScanResult;
}

export function fetchAIStatus(): Promise<AIStatusResponse> {
  return fetchJSON<AIStatusResponse>("/api/v2/ai/status");
}

/** True when the next AI request has to load the on-device model first (it unloads when idle). */
export function modelColdStart(): Promise<boolean> {
  return fetchAIStatus().then(
    (s) => Boolean(s.runtimes?.direct_mlx_only && !s.runtimes.managed_active),
    () => false,
  );
}

/** Starts loading the on-device chat model as the chat opens, so the first answer does not wait for it. */
export function warmChatModel(): Promise<void> {
  return fetchJSON("/api/v2/ai/chat/warm", { method: "POST", body: "{}" }).then(
    () => undefined,
    () => undefined,
  );
}

export async function updateTailscaleAIOrigin(origin: string): Promise<TailscaleAIConfigResponse> {
  const res = await workspaceFetch("/api/v2/ai/tailscale", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ origin }),
  });
  if (res.status === 401) notifyUnauthorized();
  const body = (await res.json()) as TailscaleAIConfigResponse & { error?: string; message?: string };
  if (!res.ok) {
    throw new Error(body.message || body.error || `HTTP ${res.status}`);
  }
  return body;
}

export function fetchAIModels(): Promise<AIModelsResponse> {
  return fetchJSON<AIModelsResponse>("/api/v2/ai/models");
}

export function pullHFModel(payload: {
  catalog_id?: string;
  id?: string;
  provider?: "llamacpp" | "mlx";
  role?: "chat" | "embedding";
  hf_repo?: string;
  hf_file?: string;
}): Promise<{ ok: boolean; job: HFDownloadJob }> {
  return fetchJSON("/api/v2/ai/models/pull", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function deleteLocalModel(id: string): Promise<{ ok: boolean; id: string }> {
  return fetchJSON(`/api/v2/ai/models?id=${encodeURIComponent(id)}`, { method: "DELETE" });
}

export function startAIRuntime(payload: {
  provider?: string;
  model_id: string;
}): Promise<{ ok: boolean; provider: string; model_id: string; origin: string; runtimes: LocalRuntimesStatus }> {
  return fetchJSON("/api/v2/ai/runtime/start", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function stopAIRuntime(): Promise<{ ok: boolean; runtimes: LocalRuntimesStatus }> {
  return fetchJSON("/api/v2/ai/runtime/stop", { method: "POST", body: "{}" });
}

export function fetchAIConversationsSummary(botId?: string | null): Promise<{ items: AgentConversationSummary[] }> {
  const bot = botId ? `&bot_id=${encodeURIComponent(botId)}` : "";
  return fetchJSON<{ items: AgentConversationSummary[] }>(`/api/v2/ai/conversations?summary=1${bot}`);
}

export async function fetchAIConversation(id: string, botId?: string | null): Promise<AgentConversation | null> {
  const res = await fetchJSON<{ item?: AgentConversation | null; items?: AgentConversation[] }>(
    `/api/v2/ai/conversations?id=${encodeURIComponent(id)}`,
  );
  const item = res.item ?? res.items?.find((c) => c.id === id);
  if (item?.other_site) throw new HttpError(404, "Chat unavailable at this branch", "room_other_site");
  if (!item || item.id !== id || (item.bot_id !== undefined && (item.bot_id ?? "obserp-general") !== (botId ?? "obserp-general"))) return null;
  for (const message of item.messages ?? []) {
    const single = Array.isArray(message.attachments) && message.attachments.length === 1;
    if (message.attachments) message.attachments = storedAttachments(message.attachments);
    const file = message.attachments?.[0];
    if (message.role !== "user" || message.ocr_unavailable !== true) delete message.ocr_unavailable;
    if (message.ocr_unavailable || message.role !== "user" || !single || !file || !(file.content_type.startsWith("image/") || file.content_type === "application/pdf")
      || !validScanId(message.ocr_context_id)) delete message.ocr_context_id;
  }
  return item;
}

export function createAIConversation(title: string, botId?: string | null): Promise<{ item: AgentConversation }> {
  return fetchJSON<{ item: AgentConversation }>("/api/v2/ai/conversations", {
    method: "POST",
    body: JSON.stringify({ title, bot_id: botId || undefined }),
  });
}

/** Marks the last `drop` stored messages superseded: they stay on the server but no longer load. */
export function rewindAIConversation(id: string, drop: number): Promise<unknown> {
  return fetchJSON(`/api/v2/ai/conversations?id=${encodeURIComponent(id)}`, {
    method: "PATCH",
    body: JSON.stringify({ drop }),
  });
}

// Answers a bulk forget list (item 271 ME04, ME12): confirm deletes exactly the listed memories, once; cancel deletes none.
export function confirmBulkForget(token: string, conversationId: string, confirm: boolean): Promise<{ deleted: number; reply?: string }> {
  return fetchJSON("/api/v2/ai/memories/forget", {
    method: "POST",
    body: JSON.stringify({ token, conversation_id: conversationId, confirm }),
  });
}

export function searchRAG(query: string, limit = 8): Promise<RAGSearchResponse> {
  return fetchJSON<RAGSearchResponse>(
    `/api/v2/ai/rag/search?q=${encodeURIComponent(query)}&limit=${encodeURIComponent(String(limit))}`,
  );
}

export function triggerRAGIndex(limit = 25): Promise<RAGIndexResponse> {
  return fetchJSON<RAGIndexResponse>("/api/v2/ai/rag/index", {
    method: "POST",
    body: JSON.stringify({ limit }),
  });
}

export function listMemories(
  q = "",
  kind = "",
): Promise<{ items: AIMemoryItem[]; total: number; max_memories: number; harness_db_active: boolean }> {
  const params = new URLSearchParams();
  if (q.trim()) params.set("q", q.trim());
  if (kind && kind !== "all") params.set("kind", kind);
  const qs = params.toString();
  return fetchJSON(`/api/v2/ai/memories${qs ? `?${qs}` : ""}`);
}

export async function createMemory(
  content: string,
  kind: MemoryKind = "fact",
  conversationId?: string,
): Promise<{ item: AIMemoryItem; deduplicated?: boolean }> {
  const res = await workspaceFetch("/api/v2/ai/memories", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      content,
      kind,
      conversation_id: conversationId || undefined,
    }),
  });
  if (res.status === 401) notifyUnauthorized();
  const body = (await res.json()) as { item?: AIMemoryItem; deduplicated?: boolean; error?: string; message?: string };
  if (!res.ok || !body.item) {
    throw new Error(body.message || body.error || `HTTP ${res.status}`);
  }
  return { item: body.item, deduplicated: body.deduplicated };
}

export async function updateMemory(
  id: string,
  revision: number,
  content: string,
  kind: MemoryKind = "fact",
): Promise<{ item: AIMemoryItem }> {
  const res = await workspaceFetch("/api/v2/ai/memories", {
    method: "PATCH",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ id, revision, content, kind }),
  });
  if (res.status === 401) notifyUnauthorized();
  const body = (await res.json()) as { item?: AIMemoryItem; error?: string; message?: string };
  if (!res.ok || !body.item) {
    throw new Error(body.message || body.error || `HTTP ${res.status}`);
  }
  return { item: body.item };
}

export function deleteMemory(id: string): Promise<{ ok: boolean; id: string; deleted?: AIMemoryItem }> {
  return fetchJSON(`/api/v2/ai/memories?id=${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}

/** The local runtime named in assistant and OCR copy: Apple silicon serves every AI path on MLX. */
export function localRuntimeLabel(directMLX?: boolean): string {
  return directMLX ? "MLX" : "llama.cpp / MLX";
}

/** The runtime plus the model it serves from live status, e.g. "MLX · Qwen3.8-27B-4bit". */
export function localModelLabel(status?: Pick<AIStatusResponse, "runtimes" | "default_model">): string {
  const directMLX = status?.runtimes?.direct_mlx_only;
  const model = status?.default_model?.split("/").pop();
  return directMLX && model ? `MLX · ${model}` : localRuntimeLabel(directMLX);
}

export function fetchOCREngines(): Promise<OCREnginesResponse> {
  return fetchJSON<OCREnginesResponse>("/api/v2/ai/ocr/engines");
}

/** The kernel refused an attached file. The message is its sentence for the user, or "" (see attachments.ts). */
export class KernelRefusal extends Error {
  /** code is the kernel's reason (pdf_text_too_long), so an English page can say it in English. */
  constructor(message: string, readonly code = "") {
    super(message);
  }
}

// The codes the kernel's refuseAttachment answers with (cmd/obserpd/ai_ocr.go); the code itself stays in its log.
const ATTACHMENT_REFUSALS = new Set([
  "invalid_raster",
  "invalid_raster_attachment",
  "invalid_pdf_text",
  "pdf_text_too_long",
  "image_required",
  "invalid_base64_image",
]);
// Any other scan failure (no OCR engine, a model error): the code stays in the kernel's log, never on screen.
export const SCAN_FAILED_TH = "อ่านเอกสารไม่สำเร็จ ลองใหม่อีกครั้ง หรือแจ้งผู้ดูแลระบบถ้ายังไม่ได้";
export const SCAN_FORBIDDEN_TH = "บัญชีนี้ไม่มีสิทธิ์ใช้การสแกนเอกสาร ติดต่อผู้ดูแลพื้นที่ทำงานเพื่อขอสิทธิ์";

function kernelRefusal(body: { error?: unknown; message?: unknown }): KernelRefusal | null {
  const review = fileReviewCode(body);
  if (review) return new KernelRefusal("", review);
  if (typeof body.error !== "string" || !ATTACHMENT_REFUSALS.has(body.error)) return null;
  return new KernelRefusal(typeof body.message === "string" ? body.message.trim() : "", body.error);
}

export async function scanOCR(payload: {
  /** A page image, or `text`: a text PDF's own text, read in the browser. */
  image_base64?: string;
  text?: string;
  filename?: string;
  mode?: "accounting" | "payment_slip" | "general";
  model?: string;
  save_history?: boolean;
  output_template?: OutputTemplate;
  attachment_id?: string;
  conversation_id?: string;
  bot_id?: string;
  reuse_only?: boolean;
  ocr_context_id?: string;
}, signal?: AbortSignal): Promise<OCRScanResult> {
  const res = await workspaceFetch("/api/v2/ai/ocr/scan", {
    method: "POST",
    signal,
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  });
  if (res.status === 401) notifyUnauthorized();
  const body = (await res.json().catch(() => ({}))) as OCRScanResult & { error?: string; message?: string };
  if (!res.ok) {
    // A Thai server line (e.g. low memory: close other AI apps) says more than the generic one.
    const thai = typeof body.message === "string" && /[\u0E00-\u0E7F]/.test(body.message) ? body.message.trim() : "";
    throw kernelRefusal(body) ?? new KernelRefusal(thai || (res.status === 403 ? SCAN_FORBIDDEN_TH : SCAN_FAILED_TH), "scan_failed");
  }
  return body;
}

function validScanId(id: unknown): id is string {
  return typeof id === "string" && /^[\w-]{1,128}$/.test(id);
}

/** Reuse never falls back to a fresh scan when a binding is gone or access changes. */
export async function scanChatAttachment(file: StoredAttachmentRef, conversationId: string, botId: string | null, reuseId?: string, signal?: AbortSignal) {
  if (!conversationId || (reuseId !== undefined && !validScanId(reuseId))) throw new KernelRefusal(SCAN_FAILED_TH);
  const scan = await scanOCR({
    attachment_id: file.id, conversation_id: conversationId, bot_id: botId || undefined,
    ...(reuseId ? { reuse_only: true, ocr_context_id: reuseId } : { mode: "accounting", save_history: true }),
  }, signal);
  if (!reuseId && !scan.id && scan.raw_text?.trim() === "") throw new KernelRefusal("", "attachment_unreadable");
  if (!validScanId(scan.id) || (reuseId && scan.id !== reuseId) || scan.save_error) throw new KernelRefusal(SCAN_FAILED_TH);
  return scan;
}

export function listOCRHistory(): Promise<{ items: OCRHistoryItem[] }> {
  return fetchJSON<{ items: OCRHistoryItem[] }>("/api/v2/ai/ocr/history");
}

export async function fetchOCRHistoryItem(id: string, signal: AbortSignal) {
  if (!validScanId(id)) return;
  const { items } = await fetchJSON<{ items: OCRHistoryItem[] }>(
    `/api/v2/ai/ocr/history?id=${encodeURIComponent(id)}`, { signal },
  );
  const item = items?.length === 1 ? items[0] : undefined;
  if (item?.id === id && item.result && (!item.result.id || item.result.id === id)) return { ...item.result, id };
}

export function deleteOCRHistory(id: string): Promise<{ ok: boolean; id: string }> {
  return fetchJSON<{ ok: boolean; id: string }>(
    `/api/v2/ai/ocr/history?id=${encodeURIComponent(id)}`,
    { method: "DELETE" },
  );
}

export async function streamAIChat(
  payload: {
    conversation_id?: string;
    model?: string;
    scope: "erp" | "general";
    message: string;
    voice_input?: boolean;
    replay?: boolean;
    attachment_ids?: string[];
    history?: Array<{ role: "user" | "assistant"; content: string }>;
    use_rag?: boolean;
    use_memory?: boolean;
    use_tools?: boolean;
    ocr_context_id?: string;
    image_base64?: string;
    bot_role_id?: string;
    bot_id?: string;
  },
  callbacks: {
    onEvent: (ev: StreamAIChatEvent) => void;
    signal?: AbortSignal;
  },
): Promise<void> {
  const res = await workspaceFetch("/api/v2/ai/chat", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
    signal: callbacks.signal,
  });
  if (res.status === 401) notifyUnauthorized();

  if (!res.ok) {
    const body = (await res.clone().json().catch(() => ({}))) as { error?: unknown; message?: unknown };
    const code = typeof body.error === "string" ? body.error : undefined;
    throw kernelRefusal(body) ?? new HttpError(res.status, await httpErrorMessage(res, "/api/v2/ai/chat"), code);
  }

  if (!res.body) {
    throw new Error("Streaming not supported by response");
  }

  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  // The server ends every turn with done or error; a stream that stops before either was cut off mid-answer.
  let ended = false;
  const deliver = (line: string) => {
    let ev: StreamAIChatEvent;
    try {
      ev = JSON.parse(line.replace(/^data:\s*/, "")) as StreamAIChatEvent;
    } catch {
      return; // a malformed line is skipped; a cut-off last line leaves the turn without its done event
    }
    ended ||= ev.type === "done" || ev.type === "error";
    callbacks.onEvent(ev);
  };

  try {
    while (true) {
      const { done, value } = await reader.read();
      callbacks.signal?.throwIfAborted();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      let newlineIndex = buffer.indexOf("\n");
      while (newlineIndex >= 0) {
        const rawLine = buffer.slice(0, newlineIndex).trim();
        buffer = buffer.slice(newlineIndex + 1);
        if (rawLine) deliver(rawLine);
        newlineIndex = buffer.indexOf("\n");
      }
    }
  } catch (err) {
    void reader.cancel().catch(() => undefined); // the handler threw: stop the server writing into a body nobody reads
    throw err;
  }

  const rem = buffer.trim();
  if (rem) deliver(rem);
  if (!ended) throw new Error("chat stream ended without done or error");
}
