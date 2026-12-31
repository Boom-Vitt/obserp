import { fitFigure } from "../../lib/fitFigure";
import { HttpError } from "../../lib/api";
import { ShellPortal } from "../Portal";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useState, type ChangeEvent, type FormEvent } from "react";
import {
  BarChart3,
  Bot,
  Brain,
  Download,
  Factory,
  FolderMinus,
  FolderOpen,
  FolderPlus,
  ImagePlus,
  Inbox,
  Plug,
  RefreshCw,
  Search,
  ShieldCheck,
  Sparkles,
  Terminal,
  Trash2,
  Upload,
  Waypoints,
  Workflow,
} from "lucide-react";
import { useAuthSession } from "../AuthGate";
import { useToast } from "../ToastProvider";
import { useI18n } from "../../lib/i18n";
import { neutralAiSource, neutralAiText } from "../../lib/aiNames";
import { isNativeMobileShell } from "../../lib/platform";
import { fetchAIStatus } from "./streamClient";
import { DataFactoryAdvisorTab } from "./DataFactoryAdvisorTab";
import { DataFactoryGraphView } from "./DataFactoryGraphView";
import { GRAPH_WHY_KEY } from "./dataFactoryGraphModel";
import DataFactoryPipelinePicture, { DataFactoryStoreTiles } from "./DataFactoryPipelinePicture";
import { DataFactoryPipelineTab } from "./DataFactoryPipelineTab";
import { recommendationLabels } from "./dataFactoryRecommendation";
import { DataFactoryRolesTab } from "./DataFactoryRolesTab";
import {
  collectDataFactory,
  connectDataFactoryMCP,
  exportDataFactory,
  fetchDataFactoryOverview,
  fetchDataFactorySession,
  importDataFactoryFile,
  indexDataFactoryOCR,
  logDataFactoryTurn,
  revealDataFactoryTarget,
  searchDataFactory,
  updateDataFactoryExclude,
  type DataFactoryOverview,
  dataFactoryErrorText,
  dataFactorySkipText,
} from "./dataFactoryClient";

const LazyDataFactoryChatInboxTab = lazy(() => import("./DataFactoryChatInboxTab"));
const LazyDataFactoryConnectorsTab = lazy(() => import("./DataFactoryConnectorsTab"));
const LazyBotBenchmarkStudioTab = lazy(() => import("./BotBenchmarkStudioTab"));

type FactoryTab =
  | "overview"
  | "inbox"
  | "connectors"
  | "benchmarks"
  | "graph"
  | "pipeline"
  | "roles"
  | "advisor"
  | "assistant";

function formatUnixAge(epochSec: number, locale: "th" | "en"): string {
  if (!epochSec) return "";
  const diffSec = Math.round(epochSec - Date.now() / 1000);
  const abs = Math.abs(diffSec);
  const rtf = new Intl.RelativeTimeFormat(locale, { numeric: "auto" });
  if (abs < 3600) return rtf.format(Math.round(diffSec / 60), "minute");
  if (abs < 86400) return rtf.format(Math.round(diffSec / 3600), "hour");
  return rtf.format(Math.round(diffSec / 86400), "day");
}

function NoPermission() {
  const { locale } = useI18n();
  return <p className="cl-card cl-page-sub" role="status">{locale === "th" ? "บัญชีนี้ไม่มีสิทธิ์เข้าถึง Data Factory" : "No permission to access Data Factory."}</p>;
}

function FactoryTabs({ tab, setTab, grouped = false }: { tab: FactoryTab; setTab: (tab: FactoryTab) => void; grouped?: boolean }) {
  const th = useI18n().locale === "th";
  const tabs = [
    ["inbox", Inbox, th ? "คิวข้อมูลไหลเข้าคลัง" : "Chat staging inbox"],
    ["connectors", Plug, th ? "API ภายนอกและไฟล์" : "External APIs & files"],
    ["benchmarks", BarChart3, th ? "ประเมินคุณภาพบอท v1–v4" : "Bot Benchmarks v1–v4"],
  ] as const;
  return tabs.map(([id, Icon, label]) => (
    <button key={id} type="button" data-testid={`df-tab-${id}`}
      {...(grouped ? { "aria-pressed": tab === id } : { role: "tab", "aria-selected": tab === id })}
      className={`cl-btn min-h-11${tab === id ? " cl-btn-primary" : ""}`} onClick={() => setTab(id)}>
      <Icon size={14} />{label}
    </button>
  ));
}

function FactoryContent({ tab, onOpenFileUpload }: { tab: FactoryTab; onOpenFileUpload?: () => void }) {
  const { t } = useI18n();
  return (
    <Suspense fallback={<div className="cl-card cl-page-sub">{t("loadingWorkspace")}</div>}>
      {tab === "inbox" && <LazyDataFactoryChatInboxTab />}
      {tab === "connectors" && <LazyDataFactoryConnectorsTab onOpenFileUpload={onOpenFileUpload} />}
      {tab === "benchmarks" && <LazyBotBenchmarkStudioTab />}
    </Suspense>
  );
}

function UnboundFactory() {
  const [tab, setTab] = useState<FactoryTab>("overview");
  const th = useI18n().locale === "th";
  return (
    <div className="space-y-3">
      <div className="cl-card cl-ai-tabs" role="group" aria-label="Data Factory Tabs" data-testid="df-tabs">
        <button type="button" aria-pressed={tab === "overview"} className="cl-btn" data-testid="df-tab-overview" onClick={() => setTab("overview")}>
          {th ? "ภาพรวม" : "Overview"}
        </button>
        <FactoryTabs tab={tab} setTab={setTab} grouped />
      </div>
      {tab === "overview" && <div className="cl-card space-y-2">
        <p className="cl-page-sub">{th ? "เชื่อม Data Factory กับเวิร์กสเปซนี้ก่อนจึงจะรวบรวมข้อมูลในเครื่องได้" : "Bind Data Factory to collect local data."}</p>
        <button type="button" className="cl-btn min-h-11" data-testid="df-collect-btn" disabled>{th ? "เก็บข้อมูลในเครื่อง" : "Collect local data"}</button>
      </div>}
      <FactoryContent tab={tab} />
    </div>
  );
}

export default function DataFactoryPanel() {
  const { ready, session } = useAuthSession();
  const canManage = [session?.role, ...(session?.roles ?? [])].some(role => role === "owner" || role === "admin" || role === "technology_ops");
  const { t } = useI18n();
  const status = useQuery({
    queryKey: ["ai", "status"],
    queryFn: fetchAIStatus,
    enabled: ready,
    staleTime: 20_000,
    retry: false,
  });
  if (status.error instanceof HttpError && status.error.status === 403) return <NoPermission />;
  if (status.isError || (status.isSuccess && status.data?.data_factory_enabled == null)) {
    return <button type="button" className="cl-btn" data-testid="df-status-retry" disabled={status.isFetching} onClick={() => void status.refetch()}>{t("retry")}</button>;
  }
  if (!status.data) return <div className="cl-card cl-page-sub">{t("loadingWorkspace")}</div>;
  if (!status.data.data_factory_enabled) return canManage ? <UnboundFactory /> : <NoPermission />;
  return <BoundDataFactoryPanel canManage={canManage} />;
}

function BoundDataFactoryPanel({ canManage }: { canManage: boolean }) {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const { ready } = useAuthSession();
  const queryClient = useQueryClient();
  const { pushToast } = useToast();

  const [tab, setTab] = useState<FactoryTab>(() => {
    // "Show me why" in the chat leaves the answer's path here and lands on the graph.
    try {
      return window.sessionStorage.getItem(GRAPH_WHY_KEY) ? "graph" : "overview";
    } catch {
      return "overview";
    }
  });
  const [sourceFilter, setSourceFilter] = useState("");
  const [searchInput, setSearchInput] = useState("");
  const [submittedSearch, setSubmittedSearch] = useState<{ q: string; source: string } | null>(null);
  const [activeSession, setActiveSession] = useState<{ source: string; session: string } | null>(null);

  const [ocrFolder, setOcrFolder] = useState("");
  const [excludeFolder, setExcludeFolder] = useState("");
  const [logSource, setLogSource] = useState("");
  const [logModel, setLogModel] = useState("");
  const [logPrompt, setLogPrompt] = useState("");
  const [logResponse, setLogResponse] = useState("");

  const overviewQuery = useQuery({
    queryKey: ["ai", "data-factory", "overview"],
    queryFn: fetchDataFactoryOverview,
    enabled: ready,
    staleTime: 20_000,
    retry: false,
  });

  const searchQuery = useQuery({
    queryKey: ["ai", "data-factory", "search", submittedSearch?.q ?? "", submittedSearch?.source ?? ""],
    queryFn: () => searchDataFactory(submittedSearch!.q, submittedSearch!.source, 30),
    enabled: ready && Boolean(submittedSearch?.q),
    staleTime: 10_000,
    retry: false,
  });

  const sessionQuery = useQuery({
    queryKey: ["ai", "data-factory", "session", activeSession?.source ?? "", activeSession?.session ?? ""],
    queryFn: () => fetchDataFactorySession(activeSession!.source, activeSession!.session),
    enabled: ready && Boolean(activeSession?.source && activeSession?.session),
    staleTime: 10_000,
    retry: false,
  });

  const updateOverviewCache = (ov: DataFactoryOverview) => {
    queryClient.setQueryData(["ai", "data-factory", "overview"], ov);
  };

  const collectMutation = useMutation({
    mutationFn: collectDataFactory,
    onSuccess: (res) => {
      updateOverviewCache(res.overview);
      const added = res.collect.sources.reduce((acc, s) => acc + s.messages, 0);
      pushToast(
        th
          ? `เก็บข้อมูลสำเร็จ (+${added.toLocaleString()} ข้อความใหม่)`
          : `Collected local transcripts (+${added.toLocaleString()} messages)`,
        "success",
      );
      const sum = (key: "failed" | "media_not_saved" | "skipped_patient_data") => res.collect.sources.reduce((acc, s) => acc + (s[key] ?? 0), 0);
      const skipped = dataFactorySkipText(sum("failed"), sum("media_not_saved"), th, sum("skipped_patient_data"));
      if (skipped) pushToast(skipped, "error");
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const exportMutation = useMutation({
    mutationFn: exportDataFactory,
    onSuccess: (res) => {
      updateOverviewCache(res.overview);
      pushToast(
        th
          ? `ส่งออก JSONL แล้ว (${res.export.asked.toLocaleString()} train / ${res.export.brief.toLocaleString()} briefs)`
          : `Exported JSONL (${res.export.asked.toLocaleString()} train / ${res.export.brief.toLocaleString()} briefs)`,
        "success",
      );
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const importMutation = useMutation({
    mutationFn: (file: File) => importDataFactoryFile(file),
    onSuccess: (res) => {
      updateOverviewCache(res.overview);
      pushToast(
        th
          ? `นำเข้าแล้ว ${res.import.imported} จาก ${res.import.total_conversations} บทสนทนา`
          : `Imported ${res.import.imported} of ${res.import.total_conversations} conversations`,
        "success",
      );
      const skipped = dataFactorySkipText(0, res.import.media_not_saved ?? 0, th, res.import.skipped_patient_data ?? 0);
      if (skipped) pushToast(skipped, "error");
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const ocrMutation = useMutation({
    mutationFn: (folder: string) => indexDataFactoryOCR(folder),
    onSuccess: (res) => {
      updateOverviewCache(res.overview);
      setOcrFolder("");
      pushToast(
        th
          ? `ทำดัชนี OCR ${res.ocr.total.toLocaleString()} คู่ (train ${res.ocr.train} / test ${res.ocr.test})`
          : `Indexed ${res.ocr.total.toLocaleString()} OCR pairs (train ${res.ocr.train} / test ${res.ocr.test})`,
        "success",
      );
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const logMutation = useMutation({
    mutationFn: () =>
      logDataFactoryTurn({
        source: logSource.trim() || "manual",
        prompt: logPrompt.trim(),
        response: logResponse.trim(),
        model: logModel.trim() || undefined,
      }),
    onSuccess: (res) => {
      updateOverviewCache(res.overview);
      setLogPrompt("");
      setLogResponse("");
      pushToast(th ? "บันทึกคู่คำถาม-คำตอบเข้าโรงงานแล้ว" : "Saved turn to Data Factory", "success");
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const excludeMutation = useMutation({
    mutationFn: ({ folder, remove }: { folder: string; remove: boolean }) =>
      updateDataFactoryExclude(folder, remove),
    onSuccess: (res) => {
      updateOverviewCache(res.overview);
      if (!res.result.removed) setExcludeFolder("");
      pushToast(
        res.result.removed
          ? th
            ? "นำโฟลเดอร์ออกจากรายการยกเว้นแล้ว"
            : "Removed folder from exclusion list"
          : th
            ? `ยกเว้นโฟลเดอร์และลบข้อมูลเดิมแล้ว (${res.result.sessions_deleted} เซสชัน)`
            : `Excluded folder & pruned ${res.result.sessions_deleted} sessions`,
        "success",
      );
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const mcpMutation = useMutation({
    mutationFn: (only?: string[]) => connectDataFactoryMCP(only),
    onSuccess: (res) => {
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "overview"] });
      const connectedCount = res.results.filter((r) => r.connected).length;
      pushToast(
        th
          ? `เชื่อมต่อ MCP แล้ว ${connectedCount} ไคลเอนต์ (เริ่มเซสชันใหม่เพื่อใช้งาน)`
          : `Connected MCP for ${connectedCount} client(s). Start a new session to use it.`,
        "success",
      );
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const revealMutation = useMutation({
    mutationFn: (target: "store" | "train" | "train_briefs") => revealDataFactoryTarget(target),
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  if (overviewQuery.isError) {
    if (overviewQuery.error instanceof HttpError && overviewQuery.error.status === 403) return <NoPermission />;
    return (
      <div className="cl-card space-y-2" style={{ marginTop: 12 }}>
        <p className="cl-page-sub">{t("loadFailed")}</p>
        <button type="button" className="cl-btn" onClick={() => void overviewQuery.refetch()}>
          {t("retry")}
        </button>
      </div>
    );
  }

  const ov = overviewQuery.data;
  if (!ov) {
    return (
      <div className="cl-card cl-page-sub" style={{ marginTop: 12 }} data-testid="loading-state">
        {t("loadingWorkspace")}
      </div>
    );
  }

  const topMessages = Math.max(1, ...ov.agents.map((a) => a.messages));
  const filteredRecent = sourceFilter
    ? ov.recent.filter((r) => r.source === sourceFilter)
    : ov.recent;
  const mobileShell = isNativeMobileShell();
  const canRevealInFinder = ov.platform === "darwin" && !mobileShell;

  const handleSelectMachine = (src: string) => {
    setSourceFilter((prev) => (prev === src ? "" : src));
  };

  const handleSearchSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (!searchInput.trim()) return;
    const q = searchInput.trim();
    if (submittedSearch?.q === q && submittedSearch.source === sourceFilter) {
      void searchQuery.refetch();
    } else setSubmittedSearch({ q, source: sourceFilter });
  };

  const handleFilePick = (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (file) {
      importMutation.mutate(file);
      e.target.value = "";
    }
  };

  const handleAskLocalAI = (text: string) => {
    window.dispatchEvent(
      new CustomEvent("obserp:ask-ai", {
        detail: {
          prompt: th
            ? `ช่วยวิเคราะห์และต่อยอดจากบทสนทนาใน Data Factory นี้:\n\n${text.slice(0, 1200)}`
            : `Analyze and follow up on this Data Factory transcript snippet:\n\n${text.slice(0, 1200)}`,
        },
      }),
    );
  };

  return (
    <div className="space-y-4" style={{ marginTop: 12 }} data-testid="data-factory-panel">
      {/* The company's data stores first; the hero's lead, actions and tiles under it */}
      <div className="cl-card space-y-3">
        {tab === "overview" ? <DataFactoryPipelinePicture th={th} pairs={ov.pairs} onOpenTab={setTab} /> : null}
        <div className="cl-page-head">
          <div className="space-y-1">
            <div className="cl-row">
              {!mobileShell ? (
                <span className="cl-badge">
                  <Factory size={13} />
                  data-factory v2 (Native Go)
                </span>
              ) : null}
              <span className="cl-badge">
                <ShieldCheck size={13} />
                {th ? "เก็บเฉพาะในเครื่อง · ลับเฉพาะคุณ" : "100% Local Store · Auto-Redacted"}
              </span>
            </div>
            <p className="cl-page-sub text-xs" data-testid="df-lead">
              {th
                ? "หน้านี้เตรียมข้อมูลของบริษัทเอง ให้ทีมค้นหาได้และให้ AI ใช้ตอบคำถามได้ ทุกขั้นตอนทำบนเครื่องนี้"
                : "This page prepares the company's own data for search and for AI, all on this machine."}
              {!mobileShell ? (th ? ` · จัดเก็บที่ ${ov.store_dir}` : ` · Store: ${ov.store_dir}`) : null}
            </p>
          </div>
          <div className="cl-row">
            {!mobileShell ? (
              <>
                <button
                  type="button"
                  className="cl-btn"
                  data-testid="df-open-pipeline-btn"
                  onClick={() => setTab("pipeline")}
                >
                  <Workflow size={14} />
                  {th ? "กราฟความรู้และงานยาว" : "Graph-Vector Pipeline"}
                </button>
                <button
                  type="button"
                  className="cl-btn"
                  data-testid="df-open-roles-btn"
                  onClick={() => setTab("roles")}
                >
                  <Bot size={14} />
                  {th ? "บทบาทผู้ช่วยและทดสอบคุณภาพ" : "Bot Roles & Benchmark"}
                </button>
                <button
                  type="button"
                  className="cl-btn"
                  data-testid="df-open-advisor-btn"
                  onClick={() => setTab("advisor")}
                >
                  <Brain size={14} />
                  {th ? "AI วิเคราะห์ดิสก์ & โมเดล" : "AI Disk Advisor"}
                </button>
              </>
            ) : null}
            <button
              type="button"
              className="cl-btn"
              data-testid="df-export-btn"
              disabled={exportMutation.isPending}
              onClick={() => exportMutation.mutate()}
            >
              <Sparkles size={14} />
              {exportMutation.isPending
                ? th
                  ? "กำลังส่งออก..."
                  : "Exporting..."
                : th
                  ? "สร้าง train.jsonl"
                  : "Export JSONL"}
            </button>
            {ov.train_ready ? (
              <a
                className="cl-btn"
                href="/api/v2/ai/data-factory/download?kind=train"
                download="train.jsonl"
              >
                <Download size={14} />
                train.jsonl
              </a>
            ) : null}
            {ov.briefs_ready ? (
              <a
                className="cl-btn"
                href="/api/v2/ai/data-factory/download?kind=train_briefs"
                download="train_briefs.jsonl"
              >
                <Download size={14} />
                train_briefs.jsonl
              </a>
            ) : null}
            {canRevealInFinder ? (
              <button
                type="button"
                className="cl-btn"
                disabled={revealMutation.isPending}
                onClick={() => revealMutation.mutate("store")}
              >
                <FolderOpen size={14} />
                {th ? "เปิดใน Finder" : "Reveal in Finder"}
              </button>
            ) : null}
          </div>
        </div>

        <DataFactoryStoreTiles th={th} pairs={ov.pairs} />
      </div>

      {/* Navigation Tabs */}
      <div className="cl-card space-y-3">
        <div className="cl-ai-tabs" role="tablist" aria-label="Data Factory Tabs" data-testid="df-tabs">
          <button
            type="button"
            role="tab"
            aria-selected={tab === "overview"}
            className={`cl-btn${tab === "overview" ? " cl-btn-primary" : ""}`}
            data-testid="df-tab-overview"
            onClick={() => setTab("overview")}
          >
            <Factory size={14} />
            {th ? "ภาพรวมคลังข้อมูลของบริษัท" : "Company data overview"}
          </button>
          {canManage && <FactoryTabs tab={tab} setTab={setTab} />}
          <button
            type="button"
            role="tab"
            aria-selected={tab === "graph"}
            className={`cl-btn${tab === "graph" ? " cl-btn-primary" : ""}`}
            data-testid="df-tab-graph"
            onClick={() => setTab("graph")}
          >
            <Waypoints size={14} />
            {th ? "กราฟความรู้" : "Knowledge graph"}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "pipeline"}
            className={`cl-btn${tab === "pipeline" ? " cl-btn-primary" : ""}`}
            data-testid="df-tab-pipeline"
            onClick={() => setTab("pipeline")}
          >
            <Workflow size={14} />
            {th ? "ขั้นตอนงานและกราฟความรู้" : "Workflow & knowledge graph"}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "roles"}
            className={`cl-btn${tab === "roles" ? " cl-btn-primary" : ""}`}
            data-testid="df-tab-roles"
            onClick={() => setTab("roles")}
          >
            <Bot size={14} />
            {th ? "บทบาทผู้ช่วย · ฝึกโมเดล · ทดสอบคุณภาพ" : "Bot Roles · Fine-Tune · Benchmark"}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "advisor"}
            className={`cl-btn${tab === "advisor" ? " cl-btn-primary" : ""}`}
            data-testid="df-tab-advisor"
            onClick={() => setTab("advisor")}
          >
            <Brain size={14} />
            {th ? "วิเคราะห์ดิสก์และวิจัยโมเดล" : "AI Disk Advisor & Research"}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "assistant"}
            className={`cl-btn${tab === "assistant" ? " cl-btn-primary" : ""}`}
            data-testid="df-tab-assistant"
            onClick={() => setTab("assistant")}
          >
            <Sparkles size={14} />
            {th ? "บันทึกผู้ช่วย AI" : "AI assistant logs"}
          </button>
          {sourceFilter ? (
            <button type="button" className="cl-btn" onClick={() => setSourceFilter("")}>
              {th ? `ล้างตัวกรอง (${neutralAiSource(sourceFilter, sourceFilter, th)})` : `Clear filter (${neutralAiSource(sourceFilter, sourceFilter, th)})`}
            </button>
          ) : null}
        </div>
      </div>

      {canManage && <FactoryContent tab={tab} onOpenFileUpload={() => setTab("assistant")} />}

      {/* Tab 2: Local AI Graph-Vector Workflow & Long-Term Tasks */}
      {tab === "graph" ? <DataFactoryGraphView /> : null}

      {tab === "pipeline" ? <DataFactoryPipelineTab /> : null}

      {/* Tab 3: Multi-Role Bots, Local Fine-Tune & 3-Way Benchmark */}
      {tab === "roles" ? <DataFactoryRolesTab /> : null}

      {/* Tab 4: Local AI Disk & Strategy Advisor */}
      {tab === "advisor" ? <DataFactoryAdvisorTab /> : null}

      {/* Secondary tab: what the local AI assistants logged, and how it is collected */}
      {tab === "assistant" ? (
        <div className="space-y-4">
          <div className="cl-card space-y-3">
            <div className="cl-page-head">
              <p className="cl-page-sub text-xs" id="df-collect-scope">
                {th
                  ? "ระบบอ่านคำขอ คำตอบ และไฟล์แนบที่รองรับจากบันทึกผู้ช่วย AI ในเครื่อง รวมถึงประวัติสนทนาล่าสุดของคุณกับ obserp AI ในองค์กรนี้ แล้วรวมกับบทสนทนาที่นำเข้าไว้แล้วจากไฟล์ .zip หรือ .json เพื่ออัปเดตสถิติและสร้างไฟล์ JSONL สำหรับคู่ถามตอบและโจทย์งาน การเก็บข้อมูลไม่ฝึกโมเดล"
                  : "Collection reads requests, replies and supported attachments from local AI assistant logs, plus your recent obserp AI conversations in this organisation. It combines these with conversations already imported from .zip or .json files, updates the statistics and creates JSONL files for question-answer pairs and task briefs. It does not train a model."}
              </p>
              <div className="cl-row">
                <button
                  type="button"
                  className="cl-btn cl-btn-primary"
                  data-testid="df-collect-btn"
                  aria-describedby="df-collect-scope"
                  disabled={collectMutation.isPending}
                  onClick={() => collectMutation.mutate()}
                >
                  <RefreshCw size={14} />
                  {collectMutation.isPending
                    ? th
                      ? "กำลังเก็บข้อมูล..."
                      : "Collecting..."
                    : th
                      ? "เก็บข้อมูลจากเครื่องทันที"
                      : "Collect Now"}
                </button>
              </div>
            </div>
            <div className="df-kpi-grid">
              <div className="df-kpi">
                <span className="df-kpi-label">{th ? "บทสนทนา" : "Conversations"}</span>
                <strong ref={fitFigure} className="df-kpi-val tabular-nums">{ov.sessions.toLocaleString()}</strong>
                <span className="cl-page-sub text-xs">{ov.sources_count} {th ? "แหล่ง" : "sources"}</span>
              </div>
              <div className="df-kpi">
                <span className="df-kpi-label">{th ? "ข้อความทั้งหมด" : "Messages"}</span>
                <strong ref={fitFigure} className="df-kpi-val tabular-nums">{ov.messages.toLocaleString()}</strong>
                <span className="cl-page-sub text-xs">{ov.media_count.toLocaleString()} {th ? "ไฟล์แนบภาพ" : "pasted media"}</span>
              </div>
              <div className="df-kpi">
                <span className="df-kpi-label">{th ? "คู่ข้อมูลสำหรับฝึกโมเดล" : "Training Pairs"}</span>
                <strong ref={fitFigure} className="df-kpi-val tabular-nums">{ov.pairs.toLocaleString()}</strong>
                <span className="cl-page-sub text-xs">
                  {ov.train_pairs.toLocaleString()} {th ? "คำขอที่พิมพ์" : "typed"} · {ov.brief_pairs.toLocaleString()} {th ? "โจทย์งาน" : "briefs"}
                </span>
              </div>
              <div className="df-kpi">
                <span className="df-kpi-label">{th ? "คู่ภาพฝึก OCR" : "OCR Pairs"}</span>
                <strong ref={fitFigure} className="df-kpi-val tabular-nums">{ov.profile.ocr_pairs?.toLocaleString() ?? "—"}</strong>
                <span className="cl-page-sub text-xs">{ov.profile.ocr_test?.toLocaleString() ?? "—"} {th ? "คู่ที่กันไว้ทดสอบ" : "held-out test"}</span>
              </div>
            </div>
          </div>

          <div className="cl-card space-y-3">
            <div>
              <h2 className="text-lg font-bold m-0">
                {th ? "คำแนะนำในการใช้ข้อมูลกับ AI ในเครื่อง" : "Ways to use this data with local AI"}
              </h2>
              <p className="cl-page-sub text-xs">
                {th
                  ? "สถานะและจำนวนตัวอย่างมาจากข้อมูลที่เก็บไว้ บางงานต้องเตรียมข้อมูลเพิ่มแม้จำนวนตัวอย่างถึงเป้าหมายแล้ว"
                  : "Status and example counts reflect the stored data. Some tasks still need preparation after the target is met."}
              </p>
            </div>
            <ul className="df-recs">
              {ov.recommendations.map((rec) => {
                const labels = recommendationLabels(rec, ov.profile, th);
                const pct = rec.target > 0 && rec.have != null ? Math.min(100, Math.round((100 * rec.have) / rec.target)) : null;
                return (
                  <li key={rec.id} className={`df-rec s-${labels.status ?? "unknown"}`}>
                    <div>
                      <h3>{labels.title}</h3>
                      <p>{labels.what}</p>
                      <p className="df-rec-next">{labels.next}</p>
                    </div>
                    <div>
                      <span className={labels.status ? "df-chip" : "cl-badge"}>{labels.label}</span>
                      {pct !== null ? (
                        <div className="df-meter">
                          <i style={{ width: `${pct}%` }} />
                        </div>
                      ) : null}
                      {labels.count ? <p className="df-rec-cnt tabular-nums">{labels.count}</p> : null}
                      {labels.model ? <p className="df-rec-model">{labels.model}</p> : null}
                    </div>
                  </li>
                );
              })}
            </ul>
          </div>

          <div className="cl-card space-y-3">
            <h2 className="text-lg font-bold m-0">
              {th ? "ปริมาณข้อมูลแยกตามแหล่ง AI" : "What each agent sent in"}
            </h2>
            <div className="cl-table-wrap">
              <table className="cl-table">
                <thead>
                  <tr>
                    <th>{th ? "เอเจนต์" : "Agent"}</th>
                    <th className="text-right">{th ? "บทสนทนา" : "Conversations"}</th>
                    <th className="text-right">{th ? "ข้อความ" : "Messages"}</th>
                    <th style={{ width: "36%" }} />
                  </tr>
                </thead>
                <tbody>
                  {ov.agents.length === 0 ? (
                    <tr>
                      <td colSpan={4} className="cl-page-sub">
                        {th ? "ยังไม่มีข้อมูล กด \"เก็บข้อมูลจากเครื่องทันที\" ด้านบน" : "Nothing collected yet. Click Collect Now above."}
                      </td>
                    </tr>
                  ) : (
                    ov.agents.map((ag) => (
                      <tr key={ag.source}>
                        <td>
                          <button
                            type="button"
                            className="df-agent-btn"
                            onClick={() => handleSelectMachine(ag.source)}
                          >
                            <i className="df-dot" style={{ background: ag.color }} />
                            <span>{neutralAiSource(ag.source, ag.label, th)}</span>
                          </button>
                        </td>
                        <td className="text-right tabular-nums">{ag.sessions.toLocaleString()}</td>
                        <td className="text-right tabular-nums">{ag.messages.toLocaleString()}</td>
                        <td>
                          <div className="df-bar">
                            <i style={{ width: `${(100 * ag.messages) / topMessages}%`, background: ag.color }} />
                          </div>
                        </td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          </div>

          <div className="cl-card space-y-3">
            <div className="cl-page-head">
              <h2 className="text-lg font-bold m-0">
                {th ? "บทสนทนาล่าสุด" : "Latest conversations"}
              </h2>
              <span className="cl-badge tabular-nums">{filteredRecent.length} shown</span>
            </div>
            <div className="cl-table-wrap">
              <table className="cl-table">
                <thead>
                  <tr>
                    <th>{th ? "ใช้งานล่าสุด" : "Last activity"}</th>
                    <th>{th ? "เอเจนต์" : "Agent"}</th>
                    <th>{th ? "คำขอเริ่มต้น (คลิกเพื่อเปิดดู)" : "It started with (click to inspect)"}</th>
                  </tr>
                </thead>
                <tbody>
                  {filteredRecent.length === 0 ? (
                    <tr>
                      <td colSpan={3} className="cl-page-sub">
                        {th ? "ไม่พบบทสนทนาในตัวกรองนี้" : "No conversations match the active filter."}
                      </td>
                    </tr>
                  ) : (
                    filteredRecent.map((item) => (
                      <tr
                        key={`${item.source}/${item.session}`}
                        className="df-clickable-row"
                        onClick={() => setActiveSession({ source: item.source, session: item.session })}
                      >
                        <td className="tabular-nums whitespace-nowrap text-xs text-[var(--muted-ink)]">
                          {formatUnixAge(item.mtime, locale)}
                        </td>
                        <td className="whitespace-nowrap">
                          <i className="df-dot" style={{ background: item.color || "#2f7d6b" }} />
                          {neutralAiSource(item.source, item.label, th)}
                        </td>
                        <td className="text-sm">{item.snippet}</td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          </div>
        </div>
      ) : null}

      {tab === "assistant" ? (
        <div className="cl-card space-y-3">
          <form onSubmit={handleSearchSubmit} className="cl-row">
            <input
              name="df_query"
              className="cl-input flex-1"
              placeholder={
                th
                  ? "ค้นหาทุกบทสนทนาในเครื่อง (เช่น ระเบียบการลา, ใบแจ้งหนี้, ยาคงคลัง)..."
                  : "Search every local AI conversation (e.g. leave policy, invoices, drug stock)..."
              }
              value={searchInput}
              onChange={(e) => setSearchInput(e.target.value)}
            />
            <select
              className="cl-input"
              value={sourceFilter}
              onChange={(e) => setSourceFilter(e.target.value)}
              aria-label="Filter by AI agent"
            >
              <option value="">{th ? "ทุกแหล่ง AI" : "All agents"}</option>
              {ov.agents.map((ag) => (
                <option key={ag.source} value={ag.source}>
                  {neutralAiSource(ag.source, ag.label, th)} ({ag.sessions})
                </option>
              ))}
            </select>
            <button type="submit" className="cl-btn cl-btn-primary" disabled={!searchInput.trim() || searchQuery.isFetching} data-testid="df-search-submit">
              <Search size={14} />
              {th ? "ค้นหา" : "Search"}
            </button>
          </form>

          {searchQuery.isFetching ? (
            <p className="cl-page-sub text-xs">{th ? "กำลังค้นหา JSONL..." : "Scanning sessions..."}</p>
          ) : searchQuery.isError ? (
            <p className="cl-page-sub text-xs" role="alert">{dataFactoryErrorText(searchQuery.error, th)}</p>
          ) : submittedSearch && (searchQuery.data?.hits.length ?? 0) === 0 ? (
            <p className="cl-page-sub text-xs">{th ? "ไม่พบข้อความที่ตรงคำค้น" : "No matches found."}</p>
          ) : (
            <div className="space-y-2">
              {(searchQuery.data?.hits ?? []).map((hit, idx) => (
                <article
                  key={`${hit.source}-${hit.session}-${idx}`}
                  className="rounded-lg border border-[var(--border)] bg-[var(--stage)] p-3 space-y-1.5"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="cl-badge">{neutralAiSource(hit.source, hit.label, th)}</span>
                      <span className="cl-badge">{hit.role}</span>
                      <span className="tabular-nums text-[var(--muted-ink)]">{hit.session}</span>
                    </div>
                    {hit.ts ? <span className="tabular-nums text-[var(--muted-ink)]">{hit.ts}</span> : null}
                  </div>
                  <p className="m-0 text-sm whitespace-pre-wrap">{hit.snippet}</p>
                  <div className="cl-row pt-1">
                    <button
                      type="button"
                      className="cl-btn text-xs"
                      onClick={() => setActiveSession({ source: hit.source, session: hit.session })}
                    >
                      {th ? "เปิดทั้งบทสนทนา" : "Open Session"}
                    </button>
                    <button
                      type="button"
                      className="cl-btn text-xs"
                      onClick={() => handleAskLocalAI(hit.snippet)}
                    >
                      <Sparkles size={12} />
                      {th ? "ถาม Local AI ต่อ" : "Ask Local AI"}
                    </button>
                  </div>
                </article>
              ))}
            </div>
          )}
        </div>
      ) : null}

      {tab === "assistant" ? (
        <div className="cl-grid">
          <div className="cl-card space-y-3">
            <strong className="text-base flex items-center gap-2">
              <Upload size={16} />
              {th ? "นำเข้าไฟล์ส่งออกบทสนทนา (.zip หรือ .json)" : "Import a conversation export (.zip or .json)"}
            </strong>
            <p className="cl-page-sub text-xs">
              {th
                ? "อัปโหลดไฟล์ส่งออก .zip หรือ conversations.json ระบบจะคัดกรองคีย์ลับและสร้าง train.jsonl ให้อัตโนมัติ"
                : "Upload a data export .zip or a conversations.json directly into your local store."}
            </p>
            <label className="cl-btn cl-btn-primary w-fit cursor-pointer">
              <Upload size={14} />
              {importMutation.isPending
                ? th
                  ? "กำลังนำเข้า..."
                  : "Importing..."
                : th
                  ? "เลือกไฟล์ .zip / .json"
                  : "Choose .zip or .json"}
              <input
                type="file"
                accept=".zip,.json,application/zip,application/json"
                className="cl-sr-input"
                onChange={handleFilePick}
                disabled={importMutation.isPending}
              />
            </label>
          </div>

          <div className="cl-card space-y-3">
            <strong className="text-base flex items-center gap-2">
              <ImagePlus size={16} />
              {th ? "ทำดัชนีชุดข้อมูลฝึก OCR" : "Index OCR Dataset Folder"}
            </strong>
            <p className="cl-page-sub text-xs">
              {th
                ? "ระบุพาธโฟลเดอร์ที่มี JSONL manifest ({\"image\":..., \"text\":...}) ระบบบันทึกเฉพาะพาธ ไม่ก๊อปปี้ภาพซ้ำ และแยก test ไว้ต่างหาก"
                : "Indexes {\"image\", \"text\"} JSONL manifests in place without copying images, keeping test splits separate."}
            </p>
            <form
              className="cl-row"
              onSubmit={(e) => {
                e.preventDefault();
                if (ocrFolder.trim()) ocrMutation.mutate(ocrFolder.trim());
              }}
            >
              <input
                className="cl-input flex-1"
                placeholder="~/datasets/thai-ocr"
                value={ocrFolder}
                onChange={(e) => setOcrFolder(e.target.value)}
              />
              <button type="submit" className="cl-btn cl-btn-primary" disabled={ocrMutation.isPending || !ocrFolder.trim()}>
                {th ? "ทำดัชนี OCR" : "Index Folder"}
              </button>
            </form>
          </div>

          <div className="cl-card space-y-3" style={{ gridColumn: "1 / -1" }}>
            <strong className="text-base flex items-center gap-2">
              <Sparkles size={16} />
              {th ? "บันทึกบทสนทนาด้วยตนเอง" : "Log a Turn Manually"}
            </strong>
            <form
              className="space-y-2"
              onSubmit={(e) => {
                e.preventDefault();
                if (logPrompt.trim() && logResponse.trim()) logMutation.mutate();
              }}
            >
              <div className="cl-row">
                <input
                  className="cl-input"
                  placeholder={th ? "แหล่ง (เช่น notes, pharmacy)" : "Source (e.g. notes, pharmacy)"}
                  value={logSource}
                  onChange={(e) => setLogSource(e.target.value)}
                />
                <input
                  className="cl-input flex-1"
                  placeholder={th ? "ชื่อโมเดล (ไม่บังคับ)" : "Model (optional)"}
                  value={logModel}
                  onChange={(e) => setLogModel(e.target.value)}
                />
              </div>
              <textarea
                className="cl-input w-full"
                rows={3}
                placeholder={th ? "คำถาม / Prompt..." : "User prompt..."}
                value={logPrompt}
                onChange={(e) => setLogPrompt(e.target.value)}
              />
              <textarea
                className="cl-input w-full"
                rows={4}
                placeholder={th ? "คำตอบสุดท้าย..." : "Assistant final response..."}
                value={logResponse}
                onChange={(e) => setLogResponse(e.target.value)}
              />
              <button
                type="submit"
                className="cl-btn cl-btn-primary"
                disabled={logMutation.isPending || !logPrompt.trim() || !logResponse.trim()}
              >
                {th ? "บันทึกเข้า Data Factory" : "Save to Store"}
              </button>
            </form>
          </div>
        </div>
      ) : null}

      {/* The connect cards name the client app they connect: the card cannot work without it. */}
      {tab === "assistant" ? (
        <div className="cl-grid">
          <div className="cl-card space-y-3">
            <strong className="text-base flex items-center gap-2">
              <FolderMinus size={16} />
              {th ? "โฟลเดอร์ที่ยกเว้นการเก็บข้อมูล (exclude.txt)" : "Excluded Project Folders (exclude.txt)"}
            </strong>
            <p className="cl-page-sub text-xs">
              {th
                ? "การเพิ่มโฟลเดอร์จะลบบทสนทนาและไฟล์แนบที่เก็บไว้จากโฟลเดอร์นั้นทันที และข้ามโฟลเดอร์นี้ทุกครั้งที่เก็บข้อมูล"
                : "Adding a folder deletes stored conversations and unreferenced media from that project and skips it on every future collect."}
            </p>
            <form
              className="cl-row"
              onSubmit={(e) => {
                e.preventDefault();
                if (excludeFolder.trim()) excludeMutation.mutate({ folder: excludeFolder.trim(), remove: false });
              }}
            >
              <input
                className="cl-input flex-1"
                placeholder="~/work/client-project"
                value={excludeFolder}
                onChange={(e) => setExcludeFolder(e.target.value)}
              />
              <button
                type="submit"
                className="cl-btn cl-btn-primary"
                disabled={excludeMutation.isPending || !excludeFolder.trim()}
              >
                <FolderPlus size={14} />
                {th ? "ยกเว้นโฟลเดอร์" : "Exclude"}
              </button>
            </form>
            <div className="space-y-1.5">
              {ov.excluded.length === 0 ? (
                <p className="cl-page-sub text-xs">{th ? "ยังไม่มีโฟลเดอร์ที่ถูกยกเว้น" : "No folders are currently excluded."}</p>
              ) : (
                ov.excluded.map((folder) => (
                  <div key={folder} className="cl-device-row">
                    <code className="cl-tailscale-code">{folder}</code>
                    <button
                      type="button"
                      className="cl-btn text-xs"
                      disabled={excludeMutation.isPending}
                      onClick={() => excludeMutation.mutate({ folder, remove: true })}
                    >
                      <Trash2 size={13} />
                      {th ? "นำออก" : "Remove"}
                    </button>
                  </div>
                ))
              )}
            </div>
          </div>

          <div className="cl-card space-y-3">
            <div className="cl-page-head">
              <strong className="text-base flex items-center gap-2">
                <Terminal size={16} />
                {th ? "เชื่อมต่อ Local MCP Server กับ AI บนเครื่อง" : "Connect MCP Server to Local AI Clients"}
              </strong>
              <button
                type="button"
                className="cl-btn cl-btn-primary"
                disabled={mcpMutation.isPending}
                onClick={() => mcpMutation.mutate(undefined)}
              >
                <Plug size={14} />
                {th ? "เชื่อมต่อทั้งหมดที่ตรวจพบ" : "Connect All Detected"}
              </button>
            </div>
            <p className="cl-page-sub text-xs">
              {th
                ? "เปิดใช้เครื่องมือ factory_log, factory_search และ factory_show ผ่าน obserp-cli data-factory mcp (stdio ภายในเครื่อง)"
                : "Exposes factory_log, factory_search, and factory_show locally via obserp-cli data-factory mcp."}
            </p>
            <div className="space-y-1.5">
              {ov.mcp_clients.map((c) => (
                <div key={c.key} className="cl-device-row">
                  <div className="space-y-0.5">
                    <div className="flex items-center gap-2 text-sm font-semibold">
                      <span>{c.name}</span>
                      <span className="cl-badge">
                        {!c.installed
                          ? th
                            ? "ไม่ได้ติดตั้ง"
                            : "Not installed"
                          : c.configured
                            ? th
                              ? "เชื่อมต่อแล้ว"
                              : "Connected"
                            : th
                              ? "พร้อมเชื่อมต่อ"
                              : "Ready"}
                      </span>
                    </div>
                    {c.detail ? <span className="cl-page-sub text-xs">{c.detail}</span> : null}
                  </div>
                  {c.installed ? (
                    <button
                      type="button"
                      className="cl-btn text-xs"
                      disabled={mcpMutation.isPending}
                      onClick={() => mcpMutation.mutate([c.key === "claude-desktop" ? "desktop" : c.key])}
                    >
                      {c.configured ? (th ? "อัปเดต" : "Reconnect") : th ? "เชื่อมต่อ" : "Connect"}
                    </button>
                  ) : null}
                </div>
              ))}
            </div>
          </div>
        </div>
      ) : null}

      {/* Inline Session Transcript Modal / Drawer */}
      {activeSession ? (
        <ShellPortal><div
          className="cl-modal-backdrop"
          role="presentation"
          onClick={() => setActiveSession(null)}
        >
          <div
            className="cl-modal df-session-modal"
            role="dialog"
            aria-modal="true"
            aria-label={`${neutralAiSource(activeSession.source, sessionQuery.data?.label ?? "", th)}/${activeSession.session}`}
            onClick={(e) => e.stopPropagation()}
          >
            <div className="cl-page-head">
              <div>
                <strong className="text-base">
                  {neutralAiSource(activeSession.source, sessionQuery.data?.label ?? "", th)} · {activeSession.session}
                </strong>
                <p className="cl-page-sub text-xs">
                  {th
                    ? "แสดงเฉพาะคำถามและคำตอบ (ลับถูกซ่อนเป็น [REDACTED] แล้ว)"
                    : "Normalized prompt & answer transcript (secrets redacted as [REDACTED])"}
                </p>
              </div>
              <button type="button" className="cl-btn" onClick={() => setActiveSession(null)}>
                Esc
              </button>
            </div>
            <div className="df-session-body">
              {sessionQuery.isPending ? (
                <p className="cl-page-sub text-xs">{t("loadingWorkspace")}</p>
              ) : sessionQuery.isError ? (
                <p className="cl-page-sub text-xs" role="alert">{dataFactoryErrorText(sessionQuery.error, th)}</p>
              ) : (sessionQuery.data?.messages.length ?? 0) === 0 ? (
                <p className="cl-page-sub text-xs">{t("noRecordsYet")}</p>
              ) : (
                sessionQuery.data!.messages.map((msg, idx) => (
                  <div key={idx} className={`cl-ai-msg ${msg.role === "user" ? "is-user" : "is-assistant"}`}>
                    <div className="flex items-center justify-between gap-2 text-xs text-[var(--muted-ink)] mb-1">
                      <strong>{msg.role}</strong>
                      <span>
                        {[msg.model && neutralAiText(msg.model), msg.ts].filter(Boolean).join(" · ")}
                      </span>
                    </div>
                    <p className="m-0 whitespace-pre-wrap text-sm">{msg.text}</p>
                    {msg.media && msg.media.length > 0 ? (
                      <div className="cl-row mt-1.5">
                        {msg.media.map((m) => (
                          <span key={m} className="cl-badge tabular-nums">
                            media: {m}
                          </span>
                        ))}
                      </div>
                    ) : null}
                    <div className="mt-2">
                      <button
                        type="button"
                        className="cl-btn text-xs"
                        onClick={() => {
                          setActiveSession(null);
                          handleAskLocalAI(msg.text);
                        }}
                      >
                        <Sparkles size={12} />
                        {th ? "ถาม AI ต่อ" : "Ask Local AI"}
                      </button>
                    </div>
                  </div>
                ))
              )}
            </div>
          </div>
        </div></ShellPortal>
      ) : null}
    </div>
  );
}
