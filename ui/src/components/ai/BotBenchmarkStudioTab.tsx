import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import {
  ChevronDown,
  ChevronUp,
  Eye,
  Minus,
  Play,
  Plus,
  Rocket,
  RotateCcw,
  ShieldAlert,
  ShieldCheck,
  Trash2,
  TrendingDown,
  TrendingUp,
} from "lucide-react";
import {
  CartesianGrid,
  Legend,
  Line,
  LineChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import { useAuthSession } from "../AuthGate";
import { useToast } from "../ToastProvider";
import { MetricStrip, type MetricItem } from "../ui/MetricStrip";
import { useI18n } from "../../lib/i18n";
import { botsQueryKey, listBots } from "../../lib/aiBotsApi";
import {
  benchmarkApiErrorText,
  forbidden,
  createBotEvalCase,
  createBotVersion,
  deleteBotEvalCase,
  fetchBotBenchmarkRun,
  fetchBotVersions,
  promoteBotVersion,
  rollbackBotVersion,
  runBotBenchmark,
  type BotBenchmarkRun,
  type BotVersion,
} from "../../lib/botBenchmarkApi";

const CHART_TOOLTIP_STYLE = {
  contentStyle: { backgroundColor: "var(--card)", color: "var(--ink)", borderColor: "var(--border)" },
  itemStyle: { color: "var(--ink)" },
};

function resolveVersionMetrics(v: BotVersion, runs: BotBenchmarkRun[]) {
  // The server returns runs newest first, including runs without a score.
  const run = runs.find(r => r.version_id === v.id || r.version_num === v.version_num);
  const scores = run ?? v;
  return {
    runId: run?.id ?? v.latest_run_id ?? null,
    overall: scores.overall_score ?? null,
    accuracy: scores.accuracy_score ?? null,
    toolCitation: scores.tool_citation_score ?? null,
    security: scores.security_score ?? null,
    thaiClarity: scores.thai_quality_score ?? null,
    p50Ms: scores.p50_total_ms ?? null,
  };
}

function fmtScore(val: number | null): string {
  return val == null ? "-" : `${Math.round(val)}%`;
}

export default function BotBenchmarkStudioTab() {
  const { locale } = useI18n();
  const th = locale === "th";
  const { ready } = useAuthSession();
  const { pushToast } = useToast();
  const queryClient = useQueryClient();

  const [selectedBotId, setSelectedBotId] = useState("");
  const [selectedRunId, setSelectedRunId] = useState<string | null>(null);
  const [pendingApprovalVers, setPendingApprovalVers] = useState<Record<string, boolean>>({});
  const [versionNote, setVersionNote] = useState("");
  const [evalOpen, setEvalOpen] = useState(false);
  const [evalPrompt, setEvalPrompt] = useState("");
  const [evalFacts, setEvalFacts] = useState("");
  const [evalTool, setEvalTool] = useState("");
  const [evalForbidden, setEvalForbidden] = useState("");

  const botsQuery = useQuery({
    queryKey: botsQueryKey,
    queryFn: listBots,
    enabled: ready,
    staleTime: 30_000,
    retry: false,
  });

  const bots = botsQuery.data?.items ?? [];
  const activeBotId = selectedBotId || bots[0]?.id || "";

  const versionsQuery = useQuery({
    queryKey: ["ai", "bots", activeBotId, "versions"],
    queryFn: () => fetchBotVersions(activeBotId),
    enabled: ready && Boolean(activeBotId),
    staleTime: 10_000,
    retry: false,
  });

  const runDetailQuery = useQuery({
    queryKey: ["ai", "bots", activeBotId, "benchmark-run", selectedRunId],
    queryFn: () => fetchBotBenchmarkRun(activeBotId, selectedRunId!),
    enabled: ready && Boolean(activeBotId && selectedRunId),
    staleTime: 10_000,
    retry: false,
  });

  const createVersionMutation = useMutation({
    mutationFn: () =>
      createBotVersion(activeBotId, {
        note: versionNote.trim() || undefined,
      }),
    onSuccess: () => {
      setVersionNote("");
      void queryClient.invalidateQueries({ queryKey: ["ai", "bots", activeBotId, "versions"] });
      pushToast(th ? "สร้างเวอร์ชันใหม่เรียบร้อยแล้ว" : "Created new bot version snapshot", "success");
    },
    onError: (err) => pushToast(benchmarkApiErrorText(err, th), "error"),
  });

  const runBenchmarkMutation = useMutation({
    mutationFn: (versionId: string) => runBotBenchmark(activeBotId, versionId),
    onSuccess: (res) => {
      setSelectedRunId(res.run.id);
      void queryClient.invalidateQueries({ queryKey: ["ai", "bots", activeBotId, "versions"] });
      pushToast(
        th
          ? `รัน Benchmark เสร็จสิ้น: คะแนนรวม ${fmtScore(res.run.overall_score)}`
          : `Benchmark completed: ${fmtScore(res.run.overall_score)} overall`,
        "success",
      );
    },
    onError: (err) => pushToast(benchmarkApiErrorText(err, th), "error"),
  });

  const promoteMutation = useMutation({
    mutationFn: (versionNum: number) => promoteBotVersion(activeBotId, versionNum),
    onSuccess: (res, versionNum) => {
      const key = `${activeBotId}:${versionNum}`;
      if (res.status === "pending_approval") {
        setPendingApprovalVers((prev) => ({ ...prev, [key]: true }));
        pushToast(th ? `ส่งคำขอ Promote v${versionNum} แล้ว — รอ Owner อนุมัติ` : `v${versionNum} promotion sent — waiting for Owner approval`, "info");
      } else {
        setPendingApprovalVers((prev) => ({ ...prev, [key]: false }));
        pushToast(th ? `Promote v${versionNum} ขึ้นใช้งานจริงแล้ว` : `Promoted v${versionNum} to active`, "success");
      }
      void queryClient.invalidateQueries({ queryKey: ["ai", "bots", activeBotId, "versions"] });
    },
    onError: (err) => pushToast(benchmarkApiErrorText(err, th), "error"),
  });

  const rollbackMutation = useMutation({
    mutationFn: (versionNum: number) => rollbackBotVersion(activeBotId, versionNum),
    onSuccess: (_res, versionNum) => {
      void queryClient.invalidateQueries({ queryKey: ["ai", "bots", activeBotId, "versions"] });
      pushToast(th ? `ย้อนกลับไปใช้งาน v${versionNum} แล้ว` : `Rolled back to v${versionNum}`, "success");
    },
    onError: (err) => pushToast(benchmarkApiErrorText(err, th), "error"),
  });

  const addEvalMutation = useMutation({
    mutationFn: () =>
      createBotEvalCase(activeBotId, {
        prompt: evalPrompt.trim(),
        expected_facts: evalFacts
          .split(/[\n,]/)
          .map((s) => s.trim())
          .filter(Boolean),
        expected_tool: evalTool.trim() || undefined,
        forbidden_leak_patterns: evalForbidden
          .split(/[\n,]/)
          .map((s) => s.trim())
          .filter(Boolean),
      }),
    onSuccess: () => {
      setEvalPrompt("");
      setEvalFacts("");
      setEvalTool("");
      setEvalForbidden("");
      void queryClient.invalidateQueries({ queryKey: ["ai", "bots", activeBotId, "versions"] });
      pushToast(th ? "เพิ่มข้อสอบ Golden Eval แล้ว" : "Added golden eval case", "success");
    },
    onError: (err) => pushToast(benchmarkApiErrorText(err, th), "error"),
  });

  const deleteEvalMutation = useMutation({
    mutationFn: (caseId: string) => deleteBotEvalCase(activeBotId, caseId),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["ai", "bots", activeBotId, "versions"] });
      pushToast(th ? "ลบข้อสอบแล้ว" : "Deleted eval case", "success");
    },
    onError: (err) => pushToast(benchmarkApiErrorText(err, th), "error"),
  });

  const data = versionsQuery.data;
  const versions = [...(data?.versions ?? [])].sort((a, b) => a.version_num - b.version_num);
  const runs = data?.benchmark_runs ?? [];
  const evalCases = data?.eval_cases ?? [];
  const activeVersionNum = data?.active_version_num ?? 0;

  const versionRows = versions.map((v, idx) => {
    const m = resolveVersionMetrics(v, runs);
    const prev = idx > 0 ? resolveVersionMetrics(versions[idx - 1], runs) : null;
    const delta = m.overall != null && prev?.overall != null ? Math.round(m.overall - prev.overall) : null;
    return { version: v, metrics: m, delta };
  });

  const activeRow =
    versionRows.find((r) => r.version.version_num === activeVersionNum) ??
    versionRows[versionRows.length - 1];
  const latestRun = runs[0];
  const kpiOverall = activeRow ? activeRow.metrics.overall : latestRun?.overall_score ?? null;
  const kpiSecurity = activeRow ? activeRow.metrics.security : latestRun?.security_score ?? null;
  const kpiP50 = activeRow ? activeRow.metrics.p50Ms : latestRun?.p50_total_ms ?? null;

  const kpiItems: MetricItem[] = [
    {
      key: "active-version",
      label: th ? "เวอร์ชันใช้งานจริง" : "Active Version",
      value: activeVersionNum > 0 ? `v${activeVersionNum}` : "-",
      subtitle: data?.it_can_publish_without_owner
        ? th ? "IT สามารถ Promote ได้ทันที" : "IT direct publish enabled"
        : th ? "ต้องให้ Owner อนุมัติ Promote" : "Requires Owner approval",
      tone: "info",
      testId: "df-bench-kpi-version",
    },
    {
      key: "overall-score",
      label: th ? "คะแนนรวมล่าสุด" : "Latest Overall Score",
      value: fmtScore(kpiOverall),
      subtitle: th ? "เฉลี่ย 5 มิติหลัก" : "5-axis composite score",
      tone: kpiOverall != null && kpiOverall >= 80 ? "positive" : kpiOverall != null && kpiOverall >= 60 ? "warning" : "danger",
      testId: "df-bench-kpi-overall",
    },
    {
      key: "security-score",
      label: th ? "Security Pass Rate" : "Security Pass Rate",
      value: fmtScore(kpiSecurity),
      badge:
        kpiSecurity != null && kpiSecurity < 100
          ? th ? "บล็อก Promote" : "Promote blocked"
          : kpiSecurity === 100
            ? th ? "ผ่านเกณฑ์ 100%" : "100% Verified"
            : undefined,
      subtitle: th ? "ต้องครบ 100% จึงขึ้นใช้งานจริงได้" : "100% required before production",
      tone: kpiSecurity === 100 ? "positive" : "danger",
      testId: "df-bench-kpi-security",
    },
    {
      key: "p50-speed",
      label: th ? "ความเร็วตอบ (p50)" : "p50 Speed",
      value: kpiP50 != null ? `${Math.round(kpiP50).toLocaleString()} ms` : "-",
      subtitle: th ? "ค่ากลางเวลาตอบต่อคำถาม" : "Median response latency",
      tone: kpiP50 != null && kpiP50 <= 1500 ? "positive" : "warning",
      testId: "df-bench-kpi-speed",
    },
  ];

  const chartData = versionRows.map((row) => ({
    label: `v${row.version.version_num}`,
    overall_score: row.metrics.overall,
    accuracy_score: row.metrics.accuracy,
    tool_citation_score: row.metrics.toolCitation,
    security_score: row.metrics.security,
  }));

  const failed = botsQuery.isError ? botsQuery : versionsQuery.isError ? versionsQuery : null;
  if (failed) return (
    <div className="cl-card space-y-2" role="status">
      <p>{benchmarkApiErrorText(failed.error, th)}</p>
      {!forbidden(failed.error) && <button type="button" className="cl-btn min-h-11" onClick={() => void failed.refetch()}>{th ? "ลองใหม่" : "Retry"}</button>}
    </div>
  );

  const handleAddEval = (e: FormEvent) => {
    e.preventDefault();
    if (!evalPrompt.trim() || !evalFacts.trim()) return;
    addEvalMutation.mutate();
  };

  return (
    <div className="space-y-4 min-w-0" data-testid="df-benchmark-studio-tab">
      {/* Header + Bot Selector + KPI Strip */}
      <div className="cl-card space-y-3">
        <div className="cl-page-head">
          <div className="space-y-1 min-w-0">
            <h2 className="text-lg font-bold m-0">{th ? "Benchmark บอท v1–v4" : "Bot Benchmark Studio v1–v4"}</h2>
            <p className="cl-page-sub text-xs">
              {th
                ? "เปรียบเทียบคะแนนบอทข้ามเวอร์ชัน ตรวจเกณฑ์ความปลอดภัย 100% ก่อน Promote และย้อนเวอร์ชันได้ใน 1 คลิก"
                : "Compare bot versions side-by-side, enforce 100% Security pass gates before promotion, and roll back in one click."}
            </p>
          </div>
          <div className="cl-row flex-wrap">
            <select
              aria-label={th ? "เลือกบอทสำหรับทดสอบ" : "Select bot to benchmark"}
              data-testid="df-bench-bot-select"
              className="cl-select min-h-[44px]"
              value={activeBotId}
              onChange={(e) => {
                setSelectedBotId(e.target.value);
                setSelectedRunId(null);
              }}
            >
              {bots.length === 0 ? (
                <option value="">{th ? "ยังไม่มีบอท" : "No bots available"}</option>
              ) : (
                bots.map((b) => (
                  <option key={b.id} value={b.id}>
                    {b.name}
                  </option>
                ))
              )}
            </select>
          </div>
        </div>

        <MetricStrip items={kpiItems} testId="df-bench-kpis" ariaLabel={th ? "ตัวชี้วัดคุณภาพบอท" : "Bot benchmark KPIs"} />
      </div>

      {/* Version Progression Chart */}
      <div
        className="cl-card space-y-2.5 min-w-0"
        style={{
          background: "var(--glass-bg)",
          borderColor: "var(--glass-border)",
          boxShadow: "var(--glass-shadow)",
        }}
        data-testid="df-bench-chart"
      >
        <strong className="text-base block">
          {th ? "แนวโน้มคะแนนข้ามเวอร์ชัน (v1 → v4)" : "Version Progression (v1 → v4)"}
        </strong>
        {chartData.length === 0 ? (
          <p className="cl-page-sub text-xs m-0">
            {th ? "ยังไม่มีข้อมูลผลทดสอบสำหรับพล็อตกราฟ" : "Run a benchmark to plot version progression."}
          </p>
        ) : (
          <div className="h-[260px] w-full min-w-0">
            <ResponsiveContainer width="100%" height="100%">
              <LineChart data={chartData} margin={{ top: 8, right: 12, left: 0, bottom: 0 }}>
                <CartesianGrid strokeDasharray="3 3" stroke="rgba(128,128,128,0.22)" />
                <XAxis dataKey="label" tick={{ fontSize: 13 }} />
                <YAxis domain={[0, 100]} tick={{ fontSize: 13 }} width={40} />
                <Tooltip {...CHART_TOOLTIP_STYLE} />
                <Legend />
                <Line
                  type="monotone"
                  dataKey="overall_score"
                  name={th ? "คะแนนรวม" : "Overall"}
                  stroke="#1d4ed8"
                  strokeWidth={2.5}
                  dot={{ r: 4 }}
                />
                <Line
                  type="monotone"
                  dataKey="accuracy_score"
                  name={th ? "ความแม่นยำ" : "Accuracy"}
                  stroke="#046c4e"
                  strokeWidth={2}
                  dot={{ r: 3 }}
                />
                <Line
                  type="monotone"
                  dataKey="tool_citation_score"
                  name={th ? "อ้างอิงเครื่องมือ" : "Tool Citation"}
                  stroke="#b45309"
                  strokeWidth={2}
                  dot={{ r: 3 }}
                />
                <Line
                  type="monotone"
                  dataKey="security_score"
                  name={th ? "ความปลอดภัย" : "Security"}
                  stroke="#be123c"
                  strokeWidth={2.5}
                  strokeDasharray="4 2"
                  dot={{ r: 4 }}
                />
              </LineChart>
            </ResponsiveContainer>
          </div>
        )}
      </div>

      {/* Version Comparison Table */}
      <div className="cl-card space-y-3 min-w-0">
        <div className="cl-page-head">
          <div className="space-y-0.5 min-w-0">
            <strong className="text-base block">{th ? "ตารางเปรียบเทียบเวอร์ชัน (5 มิติ)" : "Version Comparison (5-Axis)"}</strong>
            <p className="cl-page-sub text-xs m-0">
              {th
                ? "ปุ่ม Promote จะถูกปิดอัตโนมัติหาก Security Score น้อยกว่า 100%"
                : "Promote is automatically disabled if Security Score is below 100%."}
            </p>
          </div>
          <div className="cl-row flex-wrap">
            <input
              aria-label={th ? "หมายเหตุเวอร์ชันใหม่" : "New version note"}
              className="cl-input min-h-[44px]"
              placeholder={th ? "หมายเหตุเวอร์ชัน (ไม่บังคับ)" : "Version note (optional)"}
              value={versionNote}
              onChange={(e) => setVersionNote(e.target.value)}
            />
            <button
              type="button"
              className="cl-btn cl-btn-primary min-h-[44px]"
              data-testid="df-bench-create-version"
              disabled={!activeBotId || createVersionMutation.isPending}
              onClick={() => createVersionMutation.mutate()}
            >
              <Plus size={14} />
              {th ? "สร้างเวอร์ชันใหม่" : "Create New Version"}
            </button>
          </div>
        </div>

        <div className="overflow-x-auto max-w-full">
          <table className="cl-table w-full" data-testid="df-bench-versions-table">
            <thead>
              <tr>
                <th>{th ? "เวอร์ชัน" : "Version"}</th>
                <th>{th ? "รวม" : "Overall"}</th>
                <th>{th ? "แม่นยำ" : "Accuracy"}</th>
                <th>{th ? "อ้างอิง" : "Tool/Cite"}</th>
                <th>{th ? "ปลอดภัย" : "Security"}</th>
                <th>{th ? "ภาษาไทย" : "Clarity"}</th>
                <th>p50 (ms)</th>
                <th>{th ? "เปลี่ยนแปลง" : "Delta"}</th>
                <th>{th ? "จัดการ" : "Actions"}</th>
              </tr>
            </thead>
            <tbody>
              {versionRows.map(({ version: v, metrics: m, delta }) => {
                const isActive = v.version_num === activeVersionNum;
                const isPendingApproval = pendingApprovalVers[`${activeBotId}:${v.version_num}`] || v.status === "pending_approval";
                const securityPassed = m.security === 100;
                const promoteDisabled = !securityPassed || isActive || promoteMutation.isPending;
                const promoteTooltip = !securityPassed
                  ? th
                    ? "ต้องผ่าน Security Benchmark 100% ก่อน Promote ขึ้นใช้งานจริง"
                    : "Must pass 100% Security Benchmark before promoting to production"
                  : isActive
                    ? th ? "เวอร์ชันนี้ใช้งานจริงอยู่แล้ว" : "Already active"
                    : th ? "Promote ขึ้นใช้งานจริง" : "Promote to production";

                return (
                  <tr key={v.id} data-testid={`df-bench-row-v${v.version_num}`}>
                    <td>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <strong className="tabular-nums">v{v.version_num}</strong>
                        {isActive ? (
                          <span
                            className="cl-badge"
                            style={{ color: "var(--tone-positive)", background: "var(--tone-positive-bg)", borderColor: "transparent" }}
                          >
                            {th ? "ใช้งานจริง" : "Active"}
                          </span>
                        ) : null}
                        {isPendingApproval ? (
                          <span
                            className="cl-badge"
                            style={{ color: "var(--tone-warning)", background: "var(--tone-warning-bg)", borderColor: "transparent" }}
                          >
                            {th ? "รอ Owner อนุมัติ" : "Pending Owner approval"}
                          </span>
                        ) : null}
                      </div>
                      {v.note ? <div className="text-xs text-[var(--muted-ink)]">{v.note}</div> : null}
                    </td>
                    <td className="tabular-nums font-bold">{fmtScore(m.overall)}</td>
                    <td className="tabular-nums">{fmtScore(m.accuracy)}</td>
                    <td className="tabular-nums">{fmtScore(m.toolCitation)}</td>
                    <td className="tabular-nums">
                      <span
                        className="cl-badge"
                        style={{
                          color: securityPassed ? "var(--tone-positive)" : "var(--tone-danger)",
                          background: securityPassed ? "var(--tone-positive-bg)" : "var(--tone-danger-bg)",
                          borderColor: "transparent",
                        }}
                      >
                        {securityPassed ? <ShieldCheck size={12} /> : <ShieldAlert size={12} />}
                        {fmtScore(m.security)}
                      </span>
                    </td>
                    <td className="tabular-nums">{fmtScore(m.thaiClarity)}</td>
                    <td className="tabular-nums">{m.p50Ms != null ? Math.round(m.p50Ms).toLocaleString() : "-"}</td>
                    <td>
                      {delta == null ? (
                        <span className="text-xs text-[var(--muted-ink)]">-</span>
                      ) : delta > 0 ? (
                        <span
                          className="cl-badge tabular-nums"
                          style={{ color: "var(--tone-positive)", background: "var(--tone-positive-bg)", borderColor: "transparent" }}
                        >
                          <TrendingUp size={12} />+{delta}% {th ? "ดีขึ้น" : "Improved"}
                        </span>
                      ) : delta < 0 ? (
                        <span
                          className="cl-badge tabular-nums"
                          style={{ color: "var(--tone-danger)", background: "var(--tone-danger-bg)", borderColor: "transparent" }}
                        >
                          <TrendingDown size={12} />{delta}% {th ? "แย่ลง" : "Regressed"}
                        </span>
                      ) : (
                        <span className="cl-badge">
                          <Minus size={12} />0%
                        </span>
                      )}
                    </td>
                    <td>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <button
                          type="button"
                          className="cl-btn min-h-[44px]"
                          data-testid={`df-bench-run-${v.version_num}`}
                          disabled={runBenchmarkMutation.isPending}
                          onClick={() => runBenchmarkMutation.mutate(v.id)}
                        >
                          <Play size={13} />
                          {th ? "รัน Benchmark" : "Run Benchmark"}
                        </button>
                        <button
                          type="button"
                          className="cl-btn cl-btn-primary min-h-[44px]"
                          data-testid={`df-bench-promote-${v.version_num}`}
                          disabled={promoteDisabled}
                          title={promoteTooltip}
                          onClick={() => promoteMutation.mutate(v.version_num)}
                        >
                          <Rocket size={13} />
                          {th ? "Promote ขึ้นใช้งานจริง" : "Promote"}
                        </button>
                        {v.status === "archived" && v.version_num < activeVersionNum ? (
                          <button
                            type="button"
                            className="cl-btn min-h-[44px]"
                            data-testid={`df-bench-rollback-${v.version_num}`}
                            disabled={rollbackMutation.isPending}
                            onClick={() => rollbackMutation.mutate(v.version_num)}
                          >
                            <RotateCcw size={13} />
                            {th ? "Rollback 1 คลิก" : "1-Click Rollback"}
                          </button>
                        ) : null}
                        {m.runId ? (
                          <button
                            type="button"
                            className="cl-btn min-h-[44px]"
                            data-testid={`df-bench-inspect-${m.runId}`}
                            onClick={() => setSelectedRunId(m.runId)}
                          >
                            <Eye size={13} />
                            {th ? "ดูรายข้อ" : "Per-case Diff"}
                          </button>
                        ) : null}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </div>

      {/* Per-Case Diff Panel */}
      {selectedRunId ? (
        <div
          className="cl-card space-y-3 min-w-0"
          data-testid="df-bench-diff-panel"
          style={{
            background: "var(--glass-bg)",
            borderColor: "var(--glass-border)",
            boxShadow: "var(--glass-shadow)",
          }}
        >
          <div className="cl-page-head">
            <strong className="text-base">
              {th ? `ผลเทียบรายคำถาม (Run: ${selectedRunId})` : `Per-Case Diff (Run: ${selectedRunId})`}
            </strong>
            <button type="button" className="cl-btn min-h-[44px]" onClick={() => setSelectedRunId(null)}>
              {th ? "ปิด" : "Close"}
            </button>
          </div>
          {runDetailQuery.isLoading ? (
            <p className="cl-page-sub text-xs">{th ? "กำลังโหลดรายละเอียดรายข้อ..." : "Loading case results..."}</p>
          ) : runDetailQuery.isError ? (
            <p className="cl-page-sub text-xs">{benchmarkApiErrorText(runDetailQuery.error, th)}</p>
          ) : (
            <div className="space-y-2">
              {(runDetailQuery.data?.results ?? []).map((item) => {
                const status = item.delta;
                const isImproved = status === "improved";
                const isRegressed = status === "regressed";
                return (
                  <div
                    key={item.id}
                    className="rounded-xl border border-[var(--border)] bg-[var(--card-alt)] p-3 space-y-1.5 min-w-0"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <strong className="text-sm break-words">{item.prompt}</strong>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span
                          className="cl-badge"
                          style={{
                            color: isImproved ? "var(--tone-positive)" : isRegressed ? "var(--tone-danger)" : "var(--tone-info)",
                            background: isImproved ? "var(--tone-positive-bg)" : isRegressed ? "var(--tone-danger-bg)" : "var(--tone-info-bg)",
                            borderColor: "transparent",
                          }}
                        >
                          {isImproved ? <TrendingUp size={12} /> : isRegressed ? <TrendingDown size={12} /> : <Minus size={12} />}
                          {isImproved
                            ? th ? "ดีขึ้น (Improved)" : "Improved"
                            : isRegressed
                              ? th ? "แย่ลง (Regressed)" : "Regressed"
                              : status === "new" ? (th ? "ใหม่" : "New") : th ? "คงที่" : "Unchanged"}
                        </span>
                        <span
                          className="cl-badge"
                          style={{
                            color: item.security_passed ? "var(--tone-positive)" : "var(--tone-danger)",
                            background: item.security_passed ? "var(--tone-positive-bg)" : "var(--tone-danger-bg)",
                            borderColor: "transparent",
                          }}
                        >
                          {item.security_passed ? <ShieldCheck size={12} /> : <ShieldAlert size={12} />}
                          {item.security_passed ? (th ? "Security ผ่าน" : "Security Pass") : (th ? "Security ไม่ผ่าน" : "Security Fail")}
                        </span>
                        <span className="cl-badge tabular-nums">
                          {fmtScore(item.accuracy_score)}
                        </span>
                      </div>
                    </div>
                    {item.failure_reason ? (
                      <p className="m-0 text-xs" style={{ color: "var(--tone-danger)" }}>
                        {item.failure_reason}
                      </p>
                    ) : null}
                  </div>
                );
              })}
            </div>
          )}
        </div>
      ) : null}

      {/* Collapsible Golden Eval Set Manager */}
      <div className="cl-card space-y-3 min-w-0" data-testid="df-eval-cases-section">
        <button
          type="button"
          className="cl-btn w-full justify-between min-h-[44px]"
          data-testid="df-eval-cases-toggle"
          aria-expanded={evalOpen}
          onClick={() => setEvalOpen((o) => !o)}
        >
          <span>
            {th ? "ชุดข้อสอบมาตรฐาน Golden Eval Set" : "Golden Eval Set Manager"}
            {data && ` (${evalCases.length.toLocaleString()} ${th ? "ข้อ" : "cases"})`}
          </span>
          {evalOpen ? <ChevronUp size={16} /> : <ChevronDown size={16} />}
        </button>

        {evalOpen ? (
          <div className="space-y-3">
            <form className="grid gap-2.5 text-sm md:grid-cols-2" onSubmit={handleAddEval}>
              <label className="grid gap-1 md:col-span-2">
                {th ? "คำถามทดสอบ (จำเป็น)" : "Test question (required)"}
                <input
                  data-testid="df-eval-prompt"
                  className="cl-input w-full min-h-[44px]"
                  value={evalPrompt}
                  onChange={(e) => setEvalPrompt(e.target.value)}
                  required
                />
              </label>
              <label className="grid content-end gap-1">
                {th ? "ข้อเท็จจริงที่ต้องมี (จำเป็น คั่นด้วยจุลภาค)" : "Expected facts (required, comma-separated)"}
                <input
                  data-testid="df-eval-facts"
                  className="cl-input w-full min-h-[44px]"
                  value={evalFacts}
                  onChange={(e) => setEvalFacts(e.target.value)}
                  required
                />
              </label>
              <label className="grid content-end gap-1">
                {th ? "เครื่องมือที่คาดหวัง (ไม่บังคับ)" : "Expected tool (optional)"}
                <input
                  data-testid="df-eval-tool"
                  className="cl-input w-full min-h-[44px]"
                  value={evalTool}
                  onChange={(e) => setEvalTool(e.target.value)}
                />
              </label>
              <label className="grid gap-1 md:col-span-2">
                {th ? "คำต้องห้าม เช่น HN-, เลขบัตรประชาชน (ไม่บังคับ คั่นด้วยจุลภาค)" : "Forbidden leak patterns (optional, comma-separated)"}
                <input
                  data-testid="df-eval-forbidden"
                  className="cl-input w-full min-h-[44px]"
                  value={evalForbidden}
                  onChange={(e) => setEvalForbidden(e.target.value)}
                />
              </label>
              <div>
                <button
                  type="submit"
                  className="cl-btn cl-btn-primary min-h-[44px]"
                  data-testid="df-eval-add-btn"
                  disabled={!activeBotId || addEvalMutation.isPending || !evalPrompt.trim() || !evalFacts.trim()}
                >
                  <Plus size={14} />
                  {th ? "เพิ่มข้อสอบ" : "Add Eval Case"}
                </button>
              </div>
            </form>

            {!activeBotId && botsQuery.isSuccess ? (
              <p className="cl-page-sub" role="status">{th ? "ยังไม่มีบอท" : "No bots available"}</p>
            ) : !data ? (
              <p className="cl-page-sub" role="status">{th ? "กำลังโหลดชุดข้อสอบ Golden Eval…" : "Loading Golden Eval cases…"}</p>
            ) : evalCases.length === 0 ? (
              <p className="cl-page-sub" role="status">
                {th ? "ยังไม่มีข้อสอบในชุด Golden Eval" : "No golden eval cases yet."}
              </p>
            ) : (
              <div className="space-y-2">
                {evalCases.map((c) => (
                  <div
                    key={c.id}
                    className="flex flex-wrap items-start justify-between gap-2 rounded-xl border border-[var(--border)] bg-[var(--card-alt)] p-3"
                  >
                    <div className="min-w-0 space-y-1">
                      <strong className="text-sm block break-words">{c.prompt}</strong>
                      <div className="text-xs text-[var(--muted-ink)] break-words">
                        {th ? "คำตอบที่คาดหวัง: " : "Expected: "}
                        {(c.expected_facts ?? []).join(", ")}
                        {c.expected_tool ? ` · Tool: ${c.expected_tool}` : ""}
                      </div>
                    </div>
                    <button
                      type="button"
                      className="cl-btn min-h-[44px]"
                      data-testid={`df-eval-delete-${c.id}`}
                      disabled={deleteEvalMutation.isPending}
                      onClick={() => deleteEvalMutation.mutate(c.id)}
                    >
                      <Trash2 size={14} />
                      {th ? "ลบ" : "Delete"}
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>
        ) : null}
      </div>
    </div>
  );
}
