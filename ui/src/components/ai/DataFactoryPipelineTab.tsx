import { fitFigure } from "../../lib/fitFigure";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import {
  CheckCircle2,
  GitBranch,
  Layers,
  ListChecks,
  Pause,
  Play,
  RefreshCw,
  Search,
  Sparkles,
  Trash2,
  Workflow,
  Wrench,
} from "lucide-react";
import { useAuthSession } from "../AuthGate";
import { useToast } from "../ToastProvider";
import { useI18n } from "../../lib/i18n";
import { neutralAiText } from "../../lib/aiNames";
import { MarkdownView } from "./MarkdownView";
import {
  confirmDataFactoryPipelineRoots,
  createDataFactoryTask,
  deleteDataFactoryTask,
  fetchDataFactoryGraphStats,
  fetchDataFactoryPipelineStatus,
  fetchDataFactoryTasks,
  pauseDataFactoryTask,
  queryDataFactoryGraph,
  removeDataFactoryPipelineRoots,
  runDataFactoryPipeline,
  runDataFactoryTask,
  type GraphContextPack,
  type GraphStatsResponse,
  type PipelineRun,
  dataFactoryErrorText,
} from "./dataFactoryClient";

export function parsePipelineRoots(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(",")) {
    const trimmed = part.trim();
    if (trimmed && !seen.has(trimmed)) {
      seen.add(trimmed);
      out.push(trimmed);
    }
  }
  return out;
}

export function unconfirmedPipelineRoots(requested: string[], confirmed: string[]): string[] {
  const allowed = new Set(confirmed);
  return requested.filter((r) => !allowed.has(r));
}

export function resolveTypedRootsAfterConfirm(
  rawInput: string,
  pendingTyped: string[],
  confirmedRoots: string[],
  resolvedRoots?: string[],
): string[] {
  const mapped = new Map<string, string>();
  for (let i = 0; i < pendingTyped.length; i++) {
    const typed = pendingTyped[i];
    const resolved = resolvedRoots?.[i] ?? (pendingTyped.length === 1 && confirmedRoots.length === 1 ? confirmedRoots[0] : undefined);
    if (resolved) {
      mapped.set(typed, resolved);
    }
  }
  const seen = new Set<string>();
  const next: string[] = [];
  for (const item of parsePipelineRoots(rawInput)) {
    const replacement = mapped.get(item) ?? item;
    if (replacement && !seen.has(replacement)) {
      seen.add(replacement);
      next.push(replacement);
    }
  }
  return next;
}

export function emptyPipelineRootsMessage(th: boolean): string {
  return th
    ? "ระบุเส้นทางหรือเลือกโฟลเดอร์ที่ยืนยันแล้วอย่างน้อย 1 โฟลเดอร์ จึงจะเริ่มสร้างดัชนีได้"
    : "Enter a path or select at least one confirmed folder to enable indexing.";
}

export function pipelineRootsErrorMessage(err: unknown, th: boolean, fallback: string): string {
  if (err instanceof Error && (err as { code?: unknown }).code === "roots_required") {
    return emptyPipelineRootsMessage(th);
  }
  return err instanceof Error ? dataFactoryErrorText(err, th) : fallback;
}

export function PipelineConfirmRootsPrompt({
  th,
  roots,
  isPending,
  onConfirm,
  onCancel,
}: {
  th: boolean;
  roots: string[];
  isPending: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  if (roots.length === 0) return null;
  return (
    <div
      className="cl-card space-y-2 border border-[var(--warn,#d97706)]"
      role="region"
      aria-label={th ? "ยืนยันโฟลเดอร์สำหรับ Data Factory" : "Confirm Data Factory scan folders"}
      data-testid="df-confirm-roots"
    >
      <p className="text-xs font-medium m-0">
        {th
          ? "ยืนยันอนุญาตให้ Data Factory สแกนเฉพาะโฟลเดอร์ต่อไปนี้:"
          : "Confirm indexing access for each named folder before running:"}
      </p>
      <ul className="list-disc pl-5 text-xs space-y-0.5 m-0">
        {roots.map((folder) => (
          <li key={folder}>
            <code>{folder}</code>
          </li>
        ))}
      </ul>
      <div className="cl-row">
        <button
          type="button"
          className="cl-btn cl-btn-primary text-xs"
          data-testid="df-confirm-roots-btn"
          disabled={isPending}
          onClick={onConfirm}
        >
          {th ? "ยืนยันโฟลเดอร์และเริ่มสแกน" : "Confirm folders & run"}
        </button>
        <button
          type="button"
          className="cl-btn text-xs"
          disabled={isPending}
          onClick={onCancel}
        >
          {th ? "ยกเลิก" : "Cancel"}
        </button>
      </div>
    </div>
  );
}

export function ConfirmedPipelineRootsList({
  th,
  roots,
  isRemoving,
  onSelect,
  onRemove,
}: {
  th: boolean;
  roots: string[];
  isRemoving: boolean;
  onSelect: (folder: string) => void;
  onRemove: (folder: string) => void;
}) {
  if (roots.length === 0) return null;
  return (
    <div className="cl-row flex-wrap items-center gap-1.5 text-xs" data-testid="df-confirmed-roots-list">
      <span className="cl-page-sub">{th ? "โฟลเดอร์ที่ยืนยันแล้ว:" : "Confirmed folders:"}</span>
      {roots.map((folder) => (
        <span key={folder} className="inline-flex items-center gap-1 cl-badge">
          <button
            type="button"
            className="cursor-pointer bg-transparent border-0 p-0 text-inherit font-inherit"
            onClick={() => onSelect(folder)}
          >
            {folder}
          </button>
          <button
            type="button"
            className="cursor-pointer bg-transparent border-0 p-0 text-inherit opacity-75 hover:opacity-100"
            data-testid="df-remove-root-btn"
            aria-label={th ? `นำ ${folder} ออกจากรายการยืนยัน` : `Remove ${folder} from confirmed folders`}
            disabled={isRemoving}
            onClick={() => onRemove(folder)}
          >
            ×
          </button>
        </span>
      ))}
    </div>
  );
}

const PIPELINE_STAGES: { key: PipelineRun["stage"]; en: string; th: string }[] = [
  { key: "discover", en: "1. Discover", th: "1. ค้นหาไฟล์" },
  { key: "chunk_graph", en: "2. Chunk & Graph", th: "2. ตัดท่อน & สร้างกราฟ" },
  { key: "vector_index", en: "3. Vector Index", th: "3. สร้างเวกเตอร์" },
  { key: "community_link", en: "4. Community Links", th: "4. เชื่อมคลัสเตอร์" },
  { key: "summarize", en: "5. Summarize", th: "5. สรุปโหนดหลัก" },
];

const RELATION_TH: Record<string, string> = {
  CONTAINS: "ประกอบด้วย",
  BELONGS_TO: "อยู่ในกลุ่ม",
  USES_AGENT: "ใช้ผู้ช่วย",
  REFERENCES: "อ้างอิง",
  SIMILAR_TO: "เนื้อหาใกล้เคียงกับ",
  CHECKPOINT_OF: "จุดตรวจของ",
};

const NODE_KIND_TH: Record<string, string> = {
  entity: "เอนทิตีสำคัญ",
  community: "หมวดความรู้",
  file: "ระเบียบและเอกสาร",
  session: "บทสนทนาถาม-ตอบ",
  chunk: "ส่วนเนื้อหา",
  ocr: "เอกสารสแกน",
  dataset: "ชุดข้อมูล",
  task_memory: "ความจำงาน",
  project: "โครงการ",
  folder: "กลุ่มเอกสาร",
  agent: "ตัวช่วย AI",
};

function embedModeBadge(mode: string, th: boolean): string {
  if (!th) return mode || "hash256";
  if (mode.startsWith("neural:")) return "ดัชนีความหมายในเครื่อง";
  return "ดัชนีคำสำคัญในเครื่อง";
}

function relationLabel(rel: string, th: boolean): string {
  if (!th) return rel;
  return RELATION_TH[rel] ?? rel;
}

function nodeKindLabel(kind: string, th: boolean): string {
  if (!th) return kind;
  return NODE_KIND_TH[kind] ?? kind;
}

function cleanDisplayLabel(raw: string, th: boolean): string {
  if (!th) return raw.trim() === "Claude.ai / general" ? "Organisation knowledge" : neutralAiText(raw);
  const trimmed = raw
    .replace(/^HDG-[A-Za-z0-9-]+\.md$/i, "เอกสารความรู้")
    .replace(/^HDG-[A-Za-z0-9-]+\s*/i, "")
    .replace(/\.md(?:#[0-9]+)?$/i, "")
    .replace(/#[0-9]+$/i, "")
    .replace(/\s*\(community hub\)$/i, "")
    .trim();
  if (!trimmed || trimmed === "Claude.ai / general" || trimmed === "general" || trimmed === "docs") {
    return "คลังความรู้องค์กร";
  }
  return neutralAiText(trimmed);
}

function isGenericOrFolderLabel(id: string, label: string, th: boolean): boolean {
  const cleaned = cleanDisplayLabel(label, th);
  if (!cleaned) return true;
  if (id === "community:ocr" || id.startsWith("folder:")) return true;
  if (id.startsWith("community:") && !id.startsWith("community:cat:")) return true;
  if (cleaned === "เอกสารความรู้" || cleaned === "คลังความรู้องค์กร") return true;
  return /^[a-z0-9._/-]+$/i.test(cleaned);
}

function isDomainRelationName(rel: string): boolean {
  return !["CONTAINS", "BELONGS_TO", "USES_AGENT", "SIMILAR_TO", "CHECKPOINT_OF", "REFERENCES", "เกี่ยวข้องกับ"].includes(rel) && rel !== "";
}

const TASK_STATUS_TH: Record<string, string> = {
  pending: "รอดำเนินการ",
  running: "กำลังทำงาน",
  paused: "พักชั่วคราว",
  completed: "เสร็จสิ้น",
  failed: "ไม่สำเร็จ",
};

export function DataFactoryPipelineTab() {
  const { locale } = useI18n();
  const th = locale === "th";
  const { ready } = useAuthSession();
  const queryClient = useQueryClient();
  const { pushToast } = useToast();

  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [rootsInput, setRootsInput] = useState("");
  const [rootsError, setRootsError] = useState<string | null>(null);
  const [pendingConfirmRoots, setPendingConfirmRoots] = useState<string[]>([]);
  const [maxFiles, setMaxFiles] = useState(100000);
  const [summarizeComms, setSummarizeComms] = useState(false);
  const [selectedModel, setSelectedModel] = useState("");

  const [graphQueryInput, setGraphQueryInput] = useState("");
  const [budgetTokens, setBudgetTokens] = useState(3072);
  const [hops, setHops] = useState(2);
  const [contextPack, setContextPack] = useState<GraphContextPack | null>(null);

  const [taskTitle, setTaskTitle] = useState("");
  const [taskGoal, setTaskGoal] = useState("");
  const [taskBudget, setTaskBudget] = useState(3072);

  const statsQuery = useQuery({
    queryKey: ["ai", "data-factory", "graph", "stats"],
    queryFn: fetchDataFactoryGraphStats,
    enabled: ready,
    staleTime: 10_000,
    retry: false,
  });

  const tasksQuery = useQuery({
    queryKey: ["ai", "data-factory", "tasks"],
    queryFn: fetchDataFactoryTasks,
    enabled: ready,
    staleTime: 5_000,
    retry: false,
    refetchInterval: (q) => {
      const data = q.state.data;
      if (!data) return false;
      const anyRunning =
        data.active_task_ids.length > 0 || data.tasks.some((tk) => tk.status === "running");
      return anyRunning ? 2000 : false;
    },
  });

  const isPipelineRunningFromStats = Boolean(statsQuery.data?.pipeline_running);

  const pipelineStatusQuery = useQuery({
    queryKey: ["ai", "data-factory", "pipeline", "status"],
    queryFn: fetchDataFactoryPipelineStatus,
    enabled: ready,
    staleTime: 5_000,
    retry: false,
    refetchInterval: (q) => {
      const running = Boolean(q.state.data?.running || isPipelineRunningFromStats);
      return running ? 2000 : false;
    },
  });

  const stats = pipelineStatusQuery.data?.stats ?? statsQuery.data?.stats;
  const confirmedRoots = statsQuery.data?.confirmed_roots ?? [];
  const localAI = statsQuery.data?.local_ai;
  const activeModel = selectedModel || localAI?.default_model || "";
  const pipelineRunning = Boolean(
    pipelineStatusQuery.data?.running || statsQuery.data?.pipeline_running,
  );
  const lastRun = pipelineStatusQuery.data?.runs?.[0] ?? stats?.last_run ?? null;
  const tasks = tasksQuery.data?.tasks ?? [];
  const activeTaskIds = tasksQuery.data?.active_task_ids ?? [];

  const runPipelineMutation = useMutation({
    mutationFn: (roots: string[]) =>
      runDataFactoryPipeline({
        roots,
        max_files: maxFiles,
        include_disk: true,
        include_sessions: true,
        include_ocr: true,
        summarize_communities: summarizeComms,
        model: activeModel || undefined,
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "pipeline", "status"] });
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "graph", "stats"] });
      pushToast(
        th
          ? "เริ่มท่อส่งสแกน Graph-Vector แล้ว (ติดตามความคืบหน้าอัตโนมัติ)"
          : "Started 5-stage Graph-Vector scan pipeline",
        "success",
      );
    },
    onError: (err) => {
      const msg = pipelineRootsErrorMessage(err, th, "Pipeline start failed");
      setRootsError(msg);
      pushToast(msg, "error");
    },
  });

  const confirmRootsMutation = useMutation({
    mutationFn: (rootsToConfirm: string[]) => confirmDataFactoryPipelineRoots(rootsToConfirm),
    onSuccess: (data, rootsToConfirm) => {
      const nextRoots = resolveTypedRootsAfterConfirm(
        rootsInput,
        rootsToConfirm,
        data.confirmed_roots,
        data.resolved_roots,
      );
      setRootsInput(nextRoots.join(", "));
      setPendingConfirmRoots([]);
      setRootsError(null);
      queryClient.setQueryData<GraphStatsResponse>(
        ["ai", "data-factory", "graph", "stats"],
        (prev) => (prev ? { ...prev, confirmed_roots: data.confirmed_roots } : prev),
      );
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "graph", "stats"] });
      if (nextRoots.length > 0) {
        runPipelineMutation.mutate(nextRoots);
      }
    },
    onError: (err) => {
      const msg = pipelineRootsErrorMessage(err, th, "Folder confirmation failed");
      setRootsError(msg);
      pushToast(msg, "error");
    },
  });

  const removeRootMutation = useMutation({
    mutationFn: (folder: string) => removeDataFactoryPipelineRoots([folder]),
    onSuccess: (data, folder) => {
      setRootsInput((prev) =>
        parsePipelineRoots(prev)
          .filter((item) => item !== folder)
          .join(", "),
      );
      setPendingConfirmRoots((prev) => prev.filter((item) => item !== folder));
      queryClient.setQueryData<GraphStatsResponse>(
        ["ai", "data-factory", "graph", "stats"],
        (prev) => (prev ? { ...prev, confirmed_roots: data.confirmed_roots } : prev),
      );
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "graph", "stats"] });
      pushToast(
        th ? "ถอนการยืนยันโฟลเดอร์แล้ว" : "Removed folder from confirmed list",
        "success",
      );
    },
    onError: (err) => {
      const msg = pipelineRootsErrorMessage(err, th, "Remove confirmed folder failed");
      setRootsError(msg);
      pushToast(msg, "error");
    },
  });

  const graphQueryMutation = useMutation({
    mutationFn: (overrideQuery?: string) =>
      queryDataFactoryGraph({
        query: (overrideQuery ?? graphQueryInput).trim(),
        budget_tokens: budgetTokens,
        hops,
      }),
    onSuccess: (pack) => setContextPack(pack),
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const createTaskMutation = useMutation({
    mutationFn: () =>
      createDataFactoryTask({
        title: taskTitle.trim() || undefined,
        goal: taskGoal.trim(),
        context_budget_tokens: taskBudget,
        model: activeModel || undefined,
        locale,
        use_local_ai: Boolean(localAI?.available),
        auto_start: true,
      }),
    onSuccess: () => {
      setTaskTitle("");
      setTaskGoal("");
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "tasks"] });
      pushToast(
        th ? "สร้างและเริ่มงานระยะยาวแบบบันทึกจุดตรวจแล้ว" : "Created & started checkpointed long-term task",
        "success",
      );
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const runTaskMutation = useMutation({
    mutationFn: (id: string) =>
      runDataFactoryTask({
        id,
        model: activeModel || undefined,
        use_local_ai: Boolean(localAI?.available),
      }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "tasks"] });
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const pauseTaskMutation = useMutation({
    mutationFn: (id: string) => pauseDataFactoryTask(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "tasks"] });
      pushToast(th ? "พักงานชั่วคราวแล้ว (เก็บจุดตรวจไว้ครบ)" : "Task paused cleanly (checkpoints saved)", "success");
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const deleteTaskMutation = useMutation({
    mutationFn: (id: string) => deleteDataFactoryTask(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "tasks"] });
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "graph", "stats"] });
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const roots = parsePipelineRoots(rootsInput);
  const missing = unconfirmedPipelineRoots(roots, confirmedRoots);
  const indexingDisabled = roots.length === 0 || pipelineRunning ||
    runPipelineMutation.isPending || confirmRootsMutation.isPending || removeRootMutation.isPending;
  const searchDisabled = !graphQueryInput.trim() || graphQueryMutation.isPending;
  const taskDisabled = !taskGoal.trim() || createTaskMutation.isPending;

  const handlePipelineSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (indexingDisabled) return;
    setRootsError(null);
    if (missing.length > 0) {
      setPendingConfirmRoots(missing);
      return;
    }
    setPendingConfirmRoots([]);
    runPipelineMutation.mutate(roots);
  };

  const handleGraphSearch = (e: FormEvent) => {
    e.preventDefault();
    if (searchDisabled) return;
    graphQueryMutation.mutate(undefined);
  };

  const inspectGraphTopic = (topic: string) => {
    const clean = cleanDisplayLabel(topic, th);
    setGraphQueryInput(clean);
    graphQueryMutation.mutate(clean);
  };

  const handleCreateTask = (e: FormEvent) => {
    e.preventDefault();
    if (taskDisabled) return;
    createTaskMutation.mutate();
  };

  const activeStageIndex = lastRun
    ? lastRun.stage === "done"
      ? PIPELINE_STAGES.length
      : Math.max(
          0,
          PIPELINE_STAGES.findIndex((s) => s.key === lastRun.stage),
        )
    : -1;

  const applyPreset = (presetTitle: string, presetGoal: string) => {
    setTaskTitle(presetTitle);
    setTaskGoal(presetGoal);
  };

  return (
    <div className="space-y-4" data-testid="df-pipeline-tab">
      {/* Section 1: 5-Stage High-Performance Graph-Vector Pipeline */}
      <div className="cl-card space-y-3">
        <div className="cl-page-head">
          <div className="space-y-1">
            <strong className="text-base flex items-center gap-2">
              <Workflow size={16} />
              {th
                ? "กราฟความรู้และดัชนีเอกสารองค์กร"
                : "High-Performance 5-Stage Graph-Vector Index Pipeline"}
            </strong>
            <p className="cl-page-sub text-xs">
              {th
                ? "เชื่อมโยงระเบียบ หน่วยงาน แบบฟอร์ม และผู้มีอำนาจอนุมัติในองค์กรให้ค้นหาได้ตรงบริบท"
                : "Incrementally indexes local workspace files, sessions, and OCR into SQLite WAL + FTS5 + Dual-Mode Vectors so short-context Local AI scans everything without overflow."}
            </p>
          </div>
          <div className="cl-row">
            <span className="cl-badge">
              <span
                className="cl-badge-dot"
                style={{ background: pipelineRunning ? "var(--warn)" : "var(--ok)" }}
              />
              {pipelineRunning
                ? th
                  ? "กำลังปรับปรุงดัชนี..."
                  : "Pipeline running..."
                : th
                  ? "ดัชนีพร้อมใช้งาน"
                  : "Index Ready"}
            </span>
            {stats?.embed_mode ? <span className="cl-badge">{embedModeBadge(stats.embed_mode, th)}</span> : null}
            <button
              type="button"
              className={`cl-btn text-xs${advancedOpen ? " cl-btn-primary" : ""}`}
              aria-expanded={advancedOpen}
              data-testid="df-pipeline-advanced-toggle"
              onClick={() => setAdvancedOpen((prev) => !prev)}
            >
              <Wrench size={13} aria-hidden />
              {th ? "ตั้งค่าขั้นสูง" : "Advanced"}
            </button>
          </div>
        </div>

        <div className="df-kpi-grid">
          <div className="df-kpi">
            <span className="df-kpi-label">{th ? "หัวข้อและเอนทิตีในกราฟ" : "Indexed Nodes"}</span>
            <strong ref={fitFigure} className="df-kpi-val tabular-nums">{(stats?.total_nodes ?? 0).toLocaleString()}</strong>
            <span className="cl-page-sub text-xs">
              {th
                ? `ขนาดฐานข้อมูล ${((stats?.db_bytes ?? 0) / (1024 * 1024)).toFixed(2)} เมกะไบต์`
                : `${((stats?.db_bytes ?? 0) / (1024 * 1024)).toFixed(2)} MB SQLite WAL`}
            </span>
          </div>
          <div className="df-kpi">
            <span className="df-kpi-label">{th ? "ความเชื่อมโยงระหว่างเอกสาร" : "Graph Edges"}</span>
            <strong ref={fitFigure} className="df-kpi-val tabular-nums">{(stats?.total_edges ?? 0).toLocaleString()}</strong>
            <span className="cl-page-sub text-xs">
              {th ? "อ้างอิงระเบียบ · หน่วยงาน · แบบฟอร์ม · ผู้อนุมัติ" : "CONTAINS · BELONGS_TO · SIMILAR_TO"}
            </span>
          </div>
          <div className="df-kpi">
            <span className="df-kpi-label">{th ? "ดัชนีค้นหาความหมาย" : "Vector Embeddings"}</span>
            <strong ref={fitFigure} className="df-kpi-val tabular-nums">
              {(stats?.vectors_indexed ?? 0).toLocaleString()}
            </strong>
            <span className="cl-page-sub text-xs">{embedModeBadge(stats?.embed_mode || "hash256", th)}</span>
          </div>
          <div className="df-kpi">
            <span className="df-kpi-label">{th ? "การอัปเดตล่าสุด" : "Last Run & Delta Skip"}</span>
            <strong ref={fitFigure} className="df-kpi-val tabular-nums">
              {lastRun ? (th ? `${(lastRun.duration_ms / 1000).toFixed(1)} วินาที` : `${lastRun.duration_ms} ms`) : "—"}
            </strong>
            <span className="cl-page-sub text-xs">
              {lastRun
                ? th
                  ? `ข้ามรายการเดิม ${lastRun.skipped_unchanged.toLocaleString()} · อัปเดต ${lastRun.nodes_written.toLocaleString()} รายการ`
                  : `${lastRun.skipped_unchanged.toLocaleString()} unchanged skipped · ${lastRun.nodes_written.toLocaleString()} updated`
                : th
                  ? "ยังไม่ได้อัปเดต"
                  : "Not run yet"}
            </span>
          </div>
        </div>

        {advancedOpen ? (
          <section className="space-y-3" data-testid="df-pipeline-advanced" aria-label={th ? "ตั้งค่าขั้นสูง" : "Advanced settings"}>
            <div className="df-stage-strip" aria-label="Pipeline stages">
              {PIPELINE_STAGES.map((st, idx) => {
                const isDone = lastRun?.status === "completed" || idx < activeStageIndex;
                const isActive = pipelineRunning && idx === activeStageIndex;
                return (
                  <div
                    key={st.key}
                    className={`df-stage-pill${isDone ? " is-done" : ""}${isActive ? " is-active" : ""}`}
                  >
                    {isDone ? <CheckCircle2 size={13} /> : <Layers size={13} />}
                    <span>{th ? st.th : st.en}</span>
                  </div>
                );
              })}
            </div>

            <form className="space-y-2" onSubmit={handlePipelineSubmit}>
              <div className="df-advisor-controls">
                <label className="grid flex-1 basis-60 gap-1 text-sm">
                  {th ? "เส้นทางโฟลเดอร์ที่จะสร้างดัชนี (จำเป็น)" : "Folder paths to index (required)"}
                  <input
                    className="cl-input w-full"
                    required
                    aria-describedby="df-roots-help"
                    placeholder="/path/to/docs, /path/to/notes"
                    value={rootsInput}
                    onChange={(e) => {
                      setRootsInput(e.target.value);
                      if (rootsError) setRootsError(null);
                      if (pendingConfirmRoots.length > 0) setPendingConfirmRoots([]);
                    }}
                  />
                </label>
                <label className="grid gap-1 text-sm">
                  {th ? "จำนวนไฟล์สูงสุดที่สแกน" : "File scan limit"}
                  <select
                    className="cl-input"
                    value={maxFiles}
                    onChange={(e) => setMaxFiles(Number(e.target.value))}
                  >
                    <option value={25000}>25,000 {th ? "ไฟล์" : "files"}</option>
                    <option value={100000}>100,000 {th ? "ไฟล์" : "files"}</option>
                    <option value={250000}>250,000 {th ? "ไฟล์" : "files"}</option>
                  </select>
                </label>
                {summarizeComms && localAI && localAI.models.length > 0 ? (
                  <label className="grid min-w-0 max-w-full gap-1 text-sm">
                    {th ? "โมเดลในเครื่องสำหรับการสรุปและงาน" : "Local model for summaries and tasks"}
                    <select
                      className="cl-input w-full"
                      value={activeModel}
                      onChange={(e) => setSelectedModel(e.target.value)}
                    >
                      {localAI.models.map((m) => (
                        <option key={m.name} value={m.name}>
                          {m.name}
                        </option>
                      ))}
                    </select>
                  </label>
                ) : null}
                <button
                  type="submit"
                  className="cl-btn cl-btn-primary self-end"
                  data-testid="df-pipeline-run-btn"
                  aria-describedby="df-roots-help"
                  disabled={indexingDisabled}
                >
                  <RefreshCw size={14} />
                  {pipelineRunning
                    ? th ? "กำลังสร้างดัชนี..." : "Indexing..."
                    : missing.length > 0
                      ? th ? "ตรวจสอบโฟลเดอร์ใหม่" : "Review new folders"
                      : th ? "สร้างดัชนีจากโฟลเดอร์ที่ยืนยันแล้ว" : "Build index from confirmed folders"}
                </button>
              </div>
              <p id="df-roots-help" className="cl-page-sub text-sm">
                {th ? "คั่นเส้นทางด้วยจุลภาค " : "Separate paths with commas. "}
                {roots.length === 0
                  ? emptyPipelineRootsMessage(th)
                  : th ? "หากมีโฟลเดอร์ใหม่ ระบบจะขอให้ยืนยันก่อนเริ่มสร้างดัชนี" : "New folders require confirmation before indexing starts."}
              </p>
              {rootsError ? (
                <p className="text-xs text-[var(--err,#b91c1c)] m-0" role="alert" data-testid="df-roots-error">
                  {rootsError}
                </p>
              ) : null}
              <ConfirmedPipelineRootsList
                th={th}
                roots={confirmedRoots}
                isRemoving={removeRootMutation.isPending}
                onSelect={(folder) => {
                  const current = parsePipelineRoots(rootsInput);
                  const next = current.includes(folder) ? current : [...current, folder];
                  setRootsInput(next.join(", "));
                  setRootsError(null);
                  setPendingConfirmRoots([]);
                }}
                onRemove={(folder) => removeRootMutation.mutate(folder)}
              />
              <PipelineConfirmRootsPrompt
                th={th}
                roots={pendingConfirmRoots}
                isPending={confirmRootsMutation.isPending}
                onConfirm={() => confirmRootsMutation.mutate(pendingConfirmRoots)}
                onCancel={() => setPendingConfirmRoots([])}
              />
              <label className="inline-flex items-center gap-1.5 text-xs cursor-pointer">
                <input
                  type="checkbox"
                  checked={summarizeComms}
                  onChange={(e) => setSummarizeComms(e.target.checked)}
                />
                <span>
                  {th
                    ? "ให้ผู้ช่วยในเครื่องสรุปหมวดหมู่สำคัญอัตโนมัติ (ขั้นที่ 5)"
                    : "Generate AI summaries for top workspace communities (Stage 5)"}
                </span>
              </label>
            </form>
          </section>
        ) : null}
      </div>

      {/* Section 2: Knowledge Graph Search */}
      <div className="cl-card space-y-3">
        <div className="cl-page-head">
          <div>
            <strong className="text-base flex items-center gap-2">
              <GitBranch size={16} />
              {th
                ? "ค้นหาในกราฟความรู้และดูความเชื่อมโยง"
                : "Short-Context Graph-Vector Packer (Live Inspector)"}
            </strong>
            <p className="cl-page-sub text-xs">
              {th
                ? "ค้นหาหัวข้อ เอกสาร และระเบียบที่เกี่ยวข้องพร้อมสายสัมพันธ์ในองค์กร"
                : "Fuses Vector Cosine + FTS5 BM25 + 2-hop Graph expansion and packs evidence strictly under your local model's context ceiling."}
            </p>
          </div>
        </div>

        <form className="df-advisor-controls" onSubmit={handleGraphSearch}>
          {advancedOpen && (
            <p className="cl-page-sub basis-full" id="df-graph-search-help">
              {th
                ? "จำนวนโทเคนจำกัดปริมาณหลักฐานที่นำมาใช้ แต่ละขั้นค้นหาต่อไปอีกหนึ่งเส้นเชื่อมจากผลที่พบ"
                : "The token limit controls how much evidence fits in the results. Each hop follows one more link from a match."}
            </p>
          )}
          <label className="grid flex-1 basis-60 gap-1 text-sm">
            {th ? "คำค้นหาในกราฟ (จำเป็น)" : "Graph search (required)"}
            <input
              className="cl-input w-full"
              required
              placeholder={th ? "เช่น เบิกค่าใช้จ่าย การอนุมัติ หน่วยงาน" : "e.g. VAT, invoice, DataFactory"}
              value={graphQueryInput}
              onChange={(e) => setGraphQueryInput(e.target.value)}
            />
          </label>
          {advancedOpen ? (
            <>
              <label className="grid gap-1 text-sm">
                {th ? "ขนาดบริบทจากการค้นหา (โทเคน)" : "Search context limit (tokens)"}
                <select
                  className="cl-input"
                  aria-describedby="df-graph-search-help"
                  value={budgetTokens}
                  onChange={(e) => setBudgetTokens(Number(e.target.value))}
                >
                  <option value={1536}>1,536</option>
                  <option value={3072}>3,072</option>
                  <option value={4096}>4,096</option>
                  <option value={8192}>8,192</option>
                </select>
              </label>
              <label className="grid gap-1 text-sm">
                {th ? "ระยะค้นหาตามเส้นเชื่อม (ขั้น)" : "Search depth (hops)"}
                <select
                  className="cl-input"
                  aria-describedby="df-graph-search-help"
                  value={hops}
                  onChange={(e) => setHops(Number(e.target.value))}
                >
                  <option value={1}>{th ? "1 ขั้น" : "1 hop"}</option>
                  <option value={2}>{th ? "2 ขั้น" : "2 hops"}</option>
                </select>
              </label>
            </>
          ) : null}
          <button
            type="submit"
            className="cl-btn cl-btn-primary self-end"
            data-testid="df-graph-query-btn"
            disabled={searchDisabled}
          >
            <Search size={14} />
            {th ? "ค้นหาความเชื่อมโยง" : "Pack Context"}
          </button>
        </form>

        {contextPack ? (
          <div className="space-y-2">
            <div className="flex flex-wrap items-center gap-2 text-xs">
              {!th ? (
                <span className="cl-badge tabular-nums">
                  {contextPack.used_tokens} / {contextPack.budget_tokens} tokens
                </span>
              ) : null}
              <span className="cl-badge">
                {th ? `พบจากความหมาย ${contextPack.vector_hits}` : `Vector: ${contextPack.vector_hits}`}
              </span>
              <span className="cl-badge">
                {th ? `ตรงคำค้น ${contextPack.fts_hits}` : `FTS5: ${contextPack.fts_hits}`}
              </span>
              <span className="cl-badge">
                {th ? `เชื่อมโยงกราฟ +${contextPack.graph_expanded}` : `Graph +${contextPack.graph_expanded}`}
              </span>
              <span className="cl-badge">{embedModeBadge(contextPack.embed_mode, th)}</span>
            </div>
            <div className="df-budget-bar">
              <i
                style={{
                  width: `${Math.min(100, Math.round((contextPack.used_tokens * 100) / Math.max(1, contextPack.budget_tokens)))}%`,
                }}
              />
            </div>

            {contextPack.edges.length > 0 ? (
              <div className="df-edge-list">
                {contextPack.edges.map((ed, idx) => (
                  <span key={`${ed.src_id}-${ed.relation}-${ed.dst_id}-${idx}`} className="df-edge-pill">
                    {cleanDisplayLabel(ed.src_label, th)} — {relationLabel(ed.relation, th)} → {cleanDisplayLabel(ed.dst_label, th)}
                  </span>
                ))}
              </div>
            ) : null}

            <div className="space-y-2">
              {contextPack.nodes.map((node) => (
                <div key={node.id} className="df-step-card">
                  <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                    <strong>{cleanDisplayLabel(node.label, th)}</strong>
                    <div className="cl-row">
                      <span className="cl-badge">{nodeKindLabel(node.kind, th)}</span>
                      <span className="cl-badge">
                        {th ? (node.hop === 0 ? "ตรงคำค้น" : `เชื่อมโยงขั้นที่ ${node.hop}`) : `hop ${node.hop}`}
                      </span>
                      {!th ? <span className="cl-badge">{node.match_kinds.join("+")}</span> : null}
                      {!th ? <span className="cl-badge tabular-nums">{node.token_est} tok</span> : null}
                    </div>
                  </div>
                  {!th && node.path ? <div className="cl-page-sub text-xs">{node.path}</div> : null}
                  <p className="text-xs m-0 whitespace-pre-wrap">{node.snippet}</p>
                </div>
              ))}
            </div>
          </div>
        ) : (() => {
          const topEntities = stats?.top_entities ?? statsQuery.data?.stats.top_entities ?? [];
          const sampleEdges = stats?.sample_edges ?? statsQuery.data?.stats.sample_edges ?? [];
          const chips = [...topEntities, ...(stats?.top_communities ?? [])].filter((item, idx, arr) => {
            if (isGenericOrFolderLabel(item.id, item.label, th)) return false;
            const label = cleanDisplayLabel(item.label, th);
            return arr.findIndex((x) => !isGenericOrFolderLabel(x.id, x.label, th) && cleanDisplayLabel(x.label, th) === label) === idx;
          });
          const edges = sampleEdges.filter((ed, idx, arr) => {
            if (!isDomainRelationName(ed.relation)) return false;
            if (isGenericOrFolderLabel(ed.src_id, ed.src_label, th) || isGenericOrFolderLabel(ed.dst_id, ed.dst_label, th)) {
              return false;
            }
            const pill = `${cleanDisplayLabel(ed.src_label, th)}|${relationLabel(ed.relation, th)}|${cleanDisplayLabel(ed.dst_label, th)}`;
            return (
              arr.findIndex(
                (x) =>
                  `${cleanDisplayLabel(x.src_label, th)}|${relationLabel(x.relation, th)}|${cleanDisplayLabel(x.dst_label, th)}` ===
                  pill,
              ) === idx
            );
          });
          if (!stats || (chips.length === 0 && edges.length === 0)) return null;
          return (
            <div className="space-y-3" data-testid="df-graph-overview">
              {chips.length > 0 ? (
                <div className="space-y-1.5">
                  <span className="cl-page-sub text-xs block">
                    {th ? "เอนทิตีและหมวดความรู้ที่สกัดได้" : "Extracted entities & knowledge hubs"}
                  </span>
                  <div className="flex flex-wrap gap-1.5">
                    {chips.slice(0, 12).map((item) => {
                      const label = cleanDisplayLabel(item.label, th);
                      return (
                        <button
                          key={item.id}
                          type="button"
                          className="cl-btn text-xs"
                          data-testid="df-entity-chip"
                          onClick={() => inspectGraphTopic(label)}
                        >
                          <span>{label}</span>
                          {item.node_count > 0 ? (
                            <span className="text-[var(--muted-ink)] tabular-nums">({item.node_count})</span>
                          ) : null}
                        </button>
                      );
                    })}
                  </div>
                </div>
              ) : null}
              {edges.length > 0 ? (
                <div className="space-y-1.5">
                  <span className="cl-page-sub text-xs block">
                    {th ? "ตัวอย่างความสัมพันธ์ในกราฟความรู้" : "Sample knowledge graph relations"}
                  </span>
                  <div className="df-edge-list">
                    {edges.slice(0, 8).map((ed) => (
                      <span key={`${ed.src_id}-${ed.relation}-${ed.dst_id}`} className="df-edge-pill">
                        {cleanDisplayLabel(ed.src_label, th)} — {relationLabel(ed.relation, th)} → {cleanDisplayLabel(ed.dst_label, th)}
                      </span>
                    ))}
                  </div>
                </div>
              ) : null}
            </div>
          );
        })()}
      </div>

      {/* Section 3: Checkpointed Long-Term Tasks */}
      <div className="cl-card space-y-3">
        <div className="cl-page-head">
          <div>
            <strong className="text-base flex items-center gap-2">
              <ListChecks size={16} />
              {th
                ? "งานวิเคราะห์ระยะยาวแบบบันทึกความคืบหน้า"
                : "Long-Term Checkpointed Task Runner (Short-Context Safe)"}
            </strong>
            <p className="cl-page-sub text-xs">
              {th
                ? "แตกเป้าหมายใหญ่เป็นข้อย่อย ดึงข้อมูลจากคลังความรู้ทีละขั้น และหยุดพักหรือทำต่อได้ทุกเมื่อ"
                : "Breaks multi-hour goals into step-by-step Graph-Vector checkpoints with rolling Working Memory and pause/resume persistence."}
            </p>
          </div>
        </div>

        <div className="cl-row">
          <button
            type="button"
            className="cl-btn text-xs"
            onClick={() =>
              applyPreset(
                th ? "แผนทบทวนต้นทุนและการจัดซื้อทั้งองค์กร" : "Full Workspace & Cost Audit Roadmap",
                th
                  ? "ตรวจสอบระเบียบจัดซื้อ ต้นทุนหลัก และประวัติการถาม-ตอบในองค์กร เพื่อลดรายจ่ายและเพิ่มประสิทธิภาพ"
                  : "Audit core workspace modules, internal Q&A history, and local datasets to cut API spend and boost margin.",
              )
            }
          >
            <Sparkles size={12} />
            {th ? "เทมเพลต: ทบทวนต้นทุนทั้งองค์กร" : "Preset: Cost & Architecture Audit"}
          </button>
          <button
            type="button"
            className="cl-btn text-xs"
            onClick={() =>
              applyPreset(
                th ? "ประเมินความครบถ้วนของคลังความรู้และเอกสารสแกน" : "Dataset & OCR Quality Audit",
                th
                  ? "ตรวจความครบถ้วนของเอกสารระเบียบภาษาไทย ใบเสร็จสแกน และคู่ถาม-ตอบในคลังความรู้"
                  : "Inspect indexed Thai OCR pairs and internal Q&A datasets with zero data leakage.",
              )
            }
          >
            <Sparkles size={12} />
            {th ? "เทมเพลต: ตรวจความครบถ้วนคลังความรู้" : "Preset: Dataset Quality Audit"}
          </button>
        </div>

        <form className="space-y-2" onSubmit={handleCreateTask}>
          <div className="df-advisor-controls">
            <label className="grid flex-1 basis-60 gap-1 text-sm">
              {th ? "ชื่องาน (ไม่บังคับ) เว้นว่างเพื่อใช้เป้าหมายเป็นชื่อ" : "Task title (optional) – defaults to the goal"}
              <input
                className="cl-input w-full"
                placeholder={th ? "เช่น แผนทบทวนระเบียบจัดซื้อและงบประมาณประจำไตรมาส" : "e.g. Quarterly Procurement & Budget Policy Review"}
                value={taskTitle}
                onChange={(e) => setTaskTitle(e.target.value)}
              />
            </label>
            {advancedOpen ? (
              <label className="grid gap-1 text-sm">
                {th ? "ขนาดบริบทของงาน (โทเคนต่อขั้น)" : "Task context limit (tokens per step)"}
                <select
                  className="cl-input"
                  value={taskBudget}
                  onChange={(e) => setTaskBudget(Number(e.target.value))}
                >
                  <option value={2048}>2,048</option>
                  <option value={3072}>3,072</option>
                  <option value={4096}>4,096</option>
                  <option value={6144}>6,144</option>
                </select>
              </label>
            ) : null}
          </div>
          <label className="grid gap-1 text-sm">
            {th ? "เป้าหมายงาน (จำเป็น)" : "Task goal (required)"}
            <textarea
              className="cl-input w-full"
              required
              rows={2}
              placeholder={th ? "ระบุเป้าหมายงานระยะยาว..." : "Describe the long-term goal to decompose, execute, and checkpoint..."}
              value={taskGoal}
              onChange={(e) => setTaskGoal(e.target.value)}
            />
          </label>
          <button
            type="submit"
            className="cl-btn cl-btn-primary"
            data-testid="df-task-create-btn"
            disabled={taskDisabled}
          >
            <Play size={14} />
            {createTaskMutation.isPending
              ? th
                ? "กำลังวางแผน & เริ่มงาน..."
                : "Planning & Starting..."
              : th
                ? "สร้างแผน & รันงานระยะยาว"
                : "Create & Start Long-Term Task"}
          </button>
        </form>

        <div className="space-y-3">
          {tasks.map((tk) => {
            const isActive = tk.status === "running" || activeTaskIds.includes(tk.id);
            const doneSteps = tk.steps.filter((s) => s.status === "done").length;
            return (
              <article key={tk.id} className="df-proposal-card">
                <div className="cl-page-head">
                  <div className="space-y-1">
                    <div className="cl-row">
                      <span className="cl-badge">{th ? (TASK_STATUS_TH[tk.status] ?? tk.status) : tk.status.toUpperCase()}</span>
                      <span className="cl-badge tabular-nums">
                        {doneSteps}/{tk.total_steps} {th ? "ขั้น" : "steps"}
                      </span>
                      {advancedOpen ? (
                        <span className="cl-badge tabular-nums">{tk.context_budget_tokens} tok</span>
                      ) : null}
                    </div>
                    <h3 className="text-base font-bold m-0">{tk.title}</h3>
                    <p className="cl-page-sub text-xs m-0">{tk.goal}</p>
                  </div>
                  <div className="cl-row">
                    {isActive ? (
                      <button
                        type="button"
                        className="cl-btn text-xs"
                        onClick={() => pauseTaskMutation.mutate(tk.id)}
                      >
                        <Pause size={13} />
                        {th ? "พักงาน" : "Pause"}
                      </button>
                    ) : tk.status !== "completed" ? (
                      <button
                        type="button"
                        className="cl-btn cl-btn-primary text-xs"
                        onClick={() => runTaskMutation.mutate(tk.id)}
                      >
                        <Play size={13} />
                        {tk.status === "paused" ? (th ? "ทำต่อ" : "Resume") : th ? "เริ่มรัน" : "Run"}
                      </button>
                    ) : null}
                    <button
                      type="button"
                      className="cl-btn text-xs"
                      aria-label="Delete task"
                      onClick={() => deleteTaskMutation.mutate(tk.id)}
                    >
                      <Trash2 size={13} />
                    </button>
                  </div>
                </div>

                {tk.working_memory ? (
                  <details className="text-xs">
                    <summary className="cursor-pointer font-semibold">
                      {th ? "บันทึกความจำระหว่างทำงาน" : "Rolling Working Memory"}
                    </summary>
                    <pre className="mt-1 whitespace-pre-wrap text-xs">{tk.working_memory}</pre>
                  </details>
                ) : null}

                <div className="space-y-2">
                  {tk.steps.map((st) => (
                    <div key={st.id} className="df-step-card">
                      <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                        <strong>
                          {st.step_index + 1}. {st.title}
                        </strong>
                        <div className="cl-row">
                          <span className="cl-badge">{th ? (TASK_STATUS_TH[st.status] ?? st.status) : st.status}</span>
                          {advancedOpen && st.context_tokens_used > 0 ? (
                            <span className="cl-badge tabular-nums">{st.context_tokens_used} tok</span>
                          ) : null}
                        </div>
                      </div>
                      {st.output ? (
                        <details>
                          <summary className="cursor-pointer text-xs text-[var(--muted-ink)]">
                            {th ? "ดูผลลัพธ์ของขั้นนี้" : "View checkpoint finding"}
                          </summary>
                          <div className="mt-2">
                            <MarkdownView content={st.output} />
                          </div>
                        </details>
                      ) : null}
                    </div>
                  ))}
                </div>

                {tk.final_output ? (
                  <div className="cl-card space-y-2">
                    <strong className="text-sm">
                      {th ? "รายงานสรุปฉบับสมบูรณ์" : "Final Task Synthesis"}
                    </strong>
                    <MarkdownView content={tk.final_output} />
                  </div>
                ) : null}
              </article>
            );
          })}
        </div>
      </div>
    </div>
  );
}
