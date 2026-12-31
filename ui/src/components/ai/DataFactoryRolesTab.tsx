import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState, type FormEvent } from "react";
import {
  BarChart3,
  Bot,
  Database,
  Flame,
  Gauge,
  MessageSquarePlus,
  PlusCircle,
  ShieldCheck,
  Sparkles,
  Trash2,
} from "lucide-react";
import { useAuthSession } from "../AuthGate";
import { useToast } from "../ToastProvider";
import { useI18n } from "../../lib/i18n";
import { neutralAiText } from "../../lib/aiNames";
import {
  buildDataFactoryRoleDataset,
  deleteDataFactoryRole,
  fetchDataFactoryBenchmark,
  fetchDataFactoryRoles,
  runDataFactoryBenchmark,
  runDataFactoryRoleFineTune,
  upsertDataFactoryRole,
  type BotRole,
  dataFactoryErrorText,
} from "./dataFactoryClient";

export function DataFactoryRolesTab() {
  const { locale } = useI18n();
  const th = locale === "th";
  const { ready } = useAuthSession();
  const queryClient = useQueryClient();
  const { pushToast } = useToast();

  const [baseModel, setBaseModel] = useState("");
  const [selectedMethod, setFtMethod] = useState<"mlx_lora" | "llama_finetune">("llama_finetune");
  const [ggufPath, setGgufPath] = useState("");
  const [benchRoleID, setBenchRoleID] = useState("erp_accountant");
  const [benchSamples, setBenchSamples] = useState(3);

  const [customName, setCustomName] = useState("");
  const [customDomain, setCustomDomain] = useState("custom_ops");
  const [customKeywords, setCustomKeywords] = useState("ใบกำกับภาษี, ภาษีมูลค่าเพิ่ม, ใบแจ้งหนี้");
  const [customSystem, setCustomSystem] = useState("");

  const rolesQuery = useQuery({
    queryKey: ["ai", "data-factory", "roles"],
    queryFn: fetchDataFactoryRoles,
    enabled: ready,
    staleTime: 15_000,
    retry: false,
  });

  const benchmarkQuery = useQuery({
    queryKey: ["ai", "data-factory", "benchmark", benchRoleID],
    queryFn: () => fetchDataFactoryBenchmark(benchRoleID),
    enabled: ready,
    staleTime: 15_000,
    retry: false,
  });

  const roles: BotRole[] = rolesQuery.data?.roles ?? [];
  const caps = rolesQuery.data?.capabilities;
  const localAI = rolesQuery.data?.local_ai;
  const ftMethod = caps?.direct_mlx_only ? "mlx_lora" : selectedMethod;
  const activeBaseModel = baseModel || localAI?.default_model || "";
  const specializedRoles = roles.filter((r) => !r.is_baseline);
  const latestBench = benchmarkQuery.data?.latest ?? null;

  const datasetMutation = useMutation({
    mutationFn: (roleId: string) => buildDataFactoryRoleDataset(roleId),
    onSuccess: (res) => {
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "roles"] });
      pushToast(
        th
          ? `สร้างชุดข้อมูล ${res.role.name}: train ${res.summary.train_examples} / valid ${res.summary.valid_examples}`
          : `Built ${res.role.name} dataset: ${res.summary.train_examples} train / ${res.summary.valid_examples} valid`,
        "success",
      );
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const finetuneMutation = useMutation({
    mutationFn: (roleId: string) =>
      runDataFactoryRoleFineTune({
        role_id: roleId,
        method: ftMethod,
        base_model: activeBaseModel || undefined,
        gguf_path: ftMethod === "llama_finetune" ? ggufPath.trim() : undefined,
      }),
    onSuccess: (res) => {
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "roles"] });
      void queryClient.invalidateQueries({ queryKey: ["ai", "status"] });
      pushToast(
        th
          ? `Fine-Tune สำเร็จ: สร้างโมเดล ${res.run.output_model} แล้ว`
          : `Fine-tuned locally -> ${res.run.output_model}`,
        "success",
      );
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const createRoleMutation = useMutation({
    mutationFn: () =>
      upsertDataFactoryRole({
        name: customName.trim(),
        domain: customDomain.trim(),
        system_prompt: customSystem.trim(),
        base_model: activeBaseModel || undefined,
        filter_keywords: customKeywords
          .split(",")
          .map((k) => k.trim())
          .filter(Boolean),
      }),
    onSuccess: (res) => {
      setCustomName("");
      setCustomSystem("");
      setBenchRoleID(res.role.id);
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "roles"] });
      pushToast(th ? `เพิ่มบทบาทบอท ${res.role.name} แล้ว` : `Saved bot role ${res.role.name}`, "success");
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const deleteRoleMutation = useMutation({
    mutationFn: (id: string) => deleteDataFactoryRole(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["ai", "data-factory", "roles"] });
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const benchmarkMutation = useMutation({
    mutationFn: () =>
      runDataFactoryBenchmark({
        role_id: benchRoleID,
        base_model: activeBaseModel || undefined,
        max_samples: benchSamples,
      }),
    onSuccess: (res) => {
      queryClient.setQueryData(["ai", "data-factory", "benchmark", benchRoleID], {
        latest: res.report,
        runs: res.runs,
      });
      pushToast(
        th
          ? `รัน 3-Way Benchmark เสร็จสมบูรณ์ (${res.report.cases.length} ตัวอย่างทดสอบ)`
          : `Completed 3-way benchmark (${res.report.cases.length} held-out prompts)`,
        "success",
      );
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const handleCreateRole = (e: FormEvent) => {
    e.preventDefault();
    if (!customName.trim() || !customSystem.trim()) return;
    createRoleMutation.mutate();
  };

  return (
    <div className="space-y-4" data-testid="df-roles-tab">
      {/* Section 1: Role Controls & Training Runtime */}
      <div className="cl-card space-y-3">
        <div className="cl-page-head">
          <div className="space-y-1">
            <strong className="text-base flex items-center gap-2">
              <Bot size={16} />
              {th
                ? "บทบาทบอทเฉพาะทาง & Fine-Tune ในเครื่อง (เทียบโมเดลฐานไม่ Fine-Tune)"
                : "Multi-Role Local Bots, Dataset Curation & In-App Fine-Tuning"}
            </strong>
            <p className="cl-page-sub text-xs">
              {th
                ? "เก็บ base_nofinetune เป็นชุดควบคุม A/B และเทรน/สร้างโมเดลเฉพาะทางแยกตามบทบาทจากข้อมูลจริงในเครื่อง"
                : "Preserves an untuned open-source control alongside domain-specialized models trained from your redacted local transcripts & Graph-Vector memory."}
            </p>
          </div>
          <div className="cl-row">
            <span className="cl-badge">MLX LoRA: {caps?.mlx_lora ? "READY" : "Unavailable"}</span>
            {!caps?.direct_mlx_only && (<span className="cl-badge">llama-finetune: {caps?.llama_finetune ? "READY" : "Unavailable"}</span>)}
          </div>
        </div>

        <div className="df-advisor-controls">
          {localAI && localAI.models.length > 0 ? (
            <select
              className="cl-input"
              aria-label="Base local model"
              value={activeBaseModel}
              onChange={(e) => setBaseModel(e.target.value)}
            >
              {localAI.models.map((m) => (
                <option key={m.name} value={m.name}>
                  Base: {m.name}
                </option>
              ))}
            </select>
          ) : null}
          <select
            className="cl-input"
            aria-label="Fine-tune method"
            value={ftMethod}
            onChange={(e) =>
              setFtMethod(e.target.value as "mlx_lora" | "llama_finetune")
            }
          >
            <option value="mlx_lora">Apple Silicon MLX LoRA (mlx_lm.lora)</option>
            {!caps?.direct_mlx_only && (<option value="llama_finetune">llama.cpp LoRA (llama-finetune)</option>)}
          </select>
          {ftMethod === "llama_finetune" ? (
            <input
              className="cl-input flex-1"
              placeholder="/path/to/model.gguf"
              value={ggufPath}
              onChange={(e) => setGgufPath(e.target.value)}
            />
          ) : null}
          <Link to="/ai" className="cl-btn">
            <MessageSquarePlus size={14} />
            {th ? "ทดลองใช้ใน Assistant Studio" : "Test Roles in Assistant Studio"}
          </Link>
        </div>

        <div className="df-role-grid">
          {roles.map((role) => (
            <article key={role.id} className="df-role-card">
              <div className="flex items-start justify-between gap-2">
                <div className="space-y-0.5">
                  <div className="cl-row">
                    <span className="cl-badge">
                      {role.is_baseline
                        ? th
                          ? "ชุดควบคุม (ไม่ Fine-Tune)"
                          : "CONTROL (NO FINE-TUNE)"
                        : role.status === "finetuned"
                          ? th
                            ? "Fine-Tuned แล้ว"
                            : "FINE-TUNED"
                          : role.domain}
                    </span>
                    <span className="cl-badge tabular-nums">
                      train {role.train_examples} / valid {role.valid_examples}
                    </span>
                    {role.feedback_count > 0 ? (
                      <span className="cl-badge tabular-nums">+{role.feedback_count} feedback</span>
                    ) : null}
                  </div>
                  <h3 className="text-sm font-bold m-0">{role.name}</h3>
                </div>
                {!role.is_baseline &&
                !["erp_accountant", "code_architect", "sales_crm", "ocr_specialist", "router_compressor"].includes(
                  role.id,
                ) ? (
                  <button
                    type="button"
                    className="cl-btn text-xs"
                    aria-label={`Delete ${role.name}`}
                    onClick={() => deleteRoleMutation.mutate(role.id)}
                  >
                    <Trash2 size={12} />
                  </button>
                ) : null}
              </div>

              <p className="cl-page-sub text-xs m-0">{role.description}</p>
              {role.active_model ? (
                <div className="text-xs font-mono">
                  <strong>{th ? "โมเดลปัจจุบัน:" : "Active Model:"}</strong> {role.active_model}
                </div>
              ) : null}

              <div className="cl-row pt-1">
                <button
                  type="button"
                  className="cl-btn text-xs"
                  disabled={datasetMutation.isPending}
                  onClick={() => datasetMutation.mutate(role.id)}
                >
                  <Database size={12} />
                  {th ? "เตรียมชุดข้อมูล" : "Build Dataset"}
                </button>
                {!role.is_baseline ? (
                  <button
                    type="button"
                    className="cl-btn cl-btn-primary text-xs"
                    data-testid={`df-ft-btn-${role.id}`}
                    disabled={finetuneMutation.isPending}
                    onClick={() => finetuneMutation.mutate(role.id)}
                  >
                    <Flame size={12} />
                    {finetuneMutation.isPending
                      ? th
                        ? "กำลัง Fine-Tune..."
                        : "Training..."
                      : th
                        ? "Fine-Tune บทบาทนี้"
                        : "Fine-Tune Role"}
                  </button>
                ) : null}
              </div>
            </article>
          ))}
        </div>

        {/* Custom Bot Role Form */}
        <details className="cl-card">
          <summary className="cursor-pointer font-semibold text-xs flex items-center gap-1.5">
            <PlusCircle size={13} />
            {th ? "สร้างบทบาทบอทเฉพาะทางใหม่ (Custom Bot Role)" : "Create Custom Specialized Bot Role"}
          </summary>
          <form className="space-y-2 mt-3" onSubmit={handleCreateRole}>
            <div className="df-advisor-controls">
              <input
                className="cl-input flex-1"
                placeholder={th ? "ชื่อบทบาท (เช่น HR Payroll TH Bot)" : "Role Name (e.g. Clinic Inventory Bot)"}
                value={customName}
                onChange={(e) => setCustomName(e.target.value)}
              />
              <input
                className="cl-input"
                placeholder="Domain slug"
                value={customDomain}
                onChange={(e) => setCustomDomain(e.target.value)}
              />
              <input
                className="cl-input flex-1"
                placeholder={th ? "คำสำคัญคัดข้อมูล (คั่นด้วยจุลภาค)" : "Filter keywords (comma-separated)"}
                value={customKeywords}
                onChange={(e) => setCustomKeywords(e.target.value)}
              />
            </div>
            <textarea
              className="cl-input w-full"
              rows={2}
              placeholder={th ? "System prompt เฉพาะบทบาท..." : "Role-specific system prompt..."}
              value={customSystem}
              onChange={(e) => setCustomSystem(e.target.value)}
            />
            <button
              type="submit"
              className="cl-btn cl-btn-primary text-xs"
              disabled={createRoleMutation.isPending || !customName.trim() || !customSystem.trim()}
            >
              {th ? "บันทึกบทบาทบอท" : "Save Custom Role"}
            </button>
          </form>
        </details>
      </div>

      {/* Section 2: 3-Way Scientific Benchmark (Open-Source Base vs Fine-Tuned vs a published cloud reference) */}
      <div className="cl-card space-y-3" data-testid="df-benchmark-card">
        <div className="cl-page-head">
          <div>
            <strong className="text-base flex items-center gap-2">
              <BarChart3 size={16} />
              {th
                ? "Benchmark เปรียบเทียบ 3 แนวทาง: Open-Source Base vs Open-Source + Fine-Tune vs โมเดลคลาวด์อ้างอิง"
                : "3-Way Benchmark: Open-Source Base vs Open-Source + Fine-Tune vs a Cloud Reference Model"}
            </strong>
            <p className="cl-page-sub text-xs">
              {th
                ? "วัดผลจริงจากเครื่อง macOS ของคุณบนชุดข้อมูลทดสอบ Held-out เทียบกับราคาและคาร์บอนที่เผยแพร่ของโมเดลคลาวด์อ้างอิง"
                : "Runs live side-by-side local evaluation on held-out valid.jsonl prompts alongside a cloud reference model's published pricing & environmental telemetry."}
            </p>
          </div>
        </div>

        <div className="df-advisor-controls">
          <select
            className="cl-input"
            aria-label="Benchmark role"
            value={benchRoleID}
            onChange={(e) => setBenchRoleID(e.target.value)}
          >
            {specializedRoles.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name} {r.active_model ? `(${r.active_model})` : ""}
              </option>
            ))}
          </select>
          <select
            className="cl-input"
            aria-label="Benchmark samples"
            value={benchSamples}
            onChange={(e) => setBenchSamples(Number(e.target.value))}
          >
            <option value={2}>2 {th ? "ตัวอย่าง" : "samples"}</option>
            <option value={3}>3 {th ? "ตัวอย่าง" : "samples"}</option>
            <option value={5}>5 {th ? "ตัวอย่าง" : "samples"}</option>
          </select>
          <button
            type="button"
            className="cl-btn cl-btn-primary"
            data-testid="df-benchmark-run-btn"
            disabled={benchmarkMutation.isPending}
            onClick={() => benchmarkMutation.mutate()}
          >
            <Gauge size={14} />
            {benchmarkMutation.isPending
              ? th
                ? "กำลังวัดผล 3 แนวทาง..."
                : "Running 3-Way Benchmark..."
              : th
                ? "รัน Benchmark เปรียบเทียบ 3 แนวทาง"
                : "Run 3-Way Benchmark"}
          </button>
        </div>

        {latestBench ? (
          <div className="space-y-3">
            <div className="cl-table-wrap">
              <table className="cl-table">
                <thead>
                  <tr>
                    <th>{th ? "แนวทาง / โมเดล" : "Track / Model"}</th>
                    <th>{th ? "วิธีวัดผล" : "Source"}</th>
                    <th className="text-right">{th ? "คุณภาพ (0-100)" : "Quality Score"}</th>
                    <th className="text-right">{th ? "Latency / Speed" : "Latency / Speed"}</th>
                    <th className="text-right">{th ? "ค่า API / 1k" : "API Cost / 1k"}</th>
                    <th className="text-right">{th ? "พลังงาน & CO2e / 1k" : "Energy & CO2e / 1k"}</th>
                  </tr>
                </thead>
                <tbody>
                  {latestBench.tracks.map((tr) => (
                    <tr
                      key={tr.track}
                      className={tr.track === "opensource_finetuned" ? "df-bench-highlight" : ""}
                    >
                      <td>
                        <div className="font-semibold">{neutralAiText(tr.label)}</div>
                        <div className="cl-page-sub text-xs font-mono">{neutralAiText(tr.model)}</div>
                        <div className="cl-page-sub text-xs">{neutralAiText(tr.privacy_guarantee)}</div>
                      </td>
                      <td>
                        <div className="cl-row">
                          <span className="cl-badge">
                            {tr.measurement_kind === "live_measured"
                              ? th
                                ? "วัดจริงในเครื่อง"
                                : "Live Measured"
                              : th
                                ? "ค่าอ้างอิงเผยแพร่"
                                : "Published Ref"}
                          </span>
                          {tr.adaptation_kind ? (
                            <span className="cl-badge font-mono">{tr.adaptation_kind}</span>
                          ) : null}
                          {tr.prompt_source ? (
                            <span className="cl-badge">{tr.prompt_source}</span>
                          ) : null}
                        </div>
                      </td>
                      <td className="text-right tabular-nums">
                        {tr.measurement_kind === "live_measured" ? (
                          <div>
                            <strong>{tr.avg_quality_score.toFixed(1)}</strong>
                            {tr.quality_delta_vs_base !== 0 ? (
                              <div
                                className="text-xs font-semibold"
                                style={{
                                  color: tr.quality_delta_vs_base >= 0 ? "var(--ok)" : "var(--warn)",
                                }}
                              >
                                {tr.quality_delta_vs_base >= 0 ? "+" : ""}
                                {tr.quality_delta_vs_base.toFixed(1)} vs base
                              </div>
                            ) : null}
                            {tr.errors_count ? (
                              <div className="cl-page-sub text-xs">{tr.errors_count} err excluded</div>
                            ) : null}
                          </div>
                        ) : (
                          <div className="text-xs">
                            Unmeasured (Idx ~60 · SEC 88.2%)
                          </div>
                        )}
                      </td>
                      <td className="text-right tabular-nums">
                        {tr.measurement_kind === "live_measured"
                          ? `${tr.avg_latency_ms} ms · ${tr.tokens_per_sec.toFixed(1)} tok/s`
                          : "Unmeasured · Cloud API"}
                      </td>
                      <td className="text-right tabular-nums font-semibold">
                        <div>${tr.api_cost_usd_per_1k.toFixed(3)}</div>
                        {tr.api_cost_std_usd_per_1k ? (
                          <div className="cl-page-sub text-xs">
                            (${tr.api_cost_std_usd_per_1k.toFixed(3)} std)
                          </div>
                        ) : (
                          <div className="cl-page-sub text-xs">
                            Elec ${tr.electricity_usd_per_1k.toFixed(4)}
                          </div>
                        )}
                      </td>
                      <td className="text-right tabular-nums">
                        {tr.measurement_kind === "live_measured" ? (
                          <>
                            <div>{tr.wh_per_1k_prompts.toFixed(1)} Wh</div>
                            <div className="cl-page-sub text-xs">{tr.gco2e_per_1k_prompts.toFixed(1)} gCO2e</div>
                          </>
                        ) : (
                          <>
                            <div>N/A (unmeasured)</div>
                            <div className="cl-page-sub text-xs">Published cloud reference (May 2025): 240 Wh / 30 gCO2e</div>
                          </>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            <div className="cl-card text-xs space-y-1">
              <div className="font-semibold flex items-center gap-1.5">
                <ShieldCheck size={13} />
                {th ? "ระเบียบวิธีและงานวิจัยอ้างอิง:" : "Methodology & Published Research Citations:"}
              </div>
              <p className="cl-page-sub m-0">{latestBench.methodology}</p>
              <ul className="m-0 pl-4 list-disc space-y-0.5">
                {latestBench.references.map((ref) => (
                  <li key={ref.id}>
                    <strong>{neutralAiText(ref.title)}</strong> ({ref.id}): {neutralAiText(ref.finding)}
                  </li>
                ))}
              </ul>
            </div>

            <div className="space-y-2">
              {latestBench.cases.map((c) => (
                <details key={c.index} className="df-step-card">
                  <summary className="cursor-pointer text-xs font-semibold flex flex-wrap items-center justify-between gap-2">
                    <span>
                      #{c.index} [{c.origin}]: {c.prompt}
                    </span>
                    <span className="cl-badge tabular-nums">
                      Base {c.base_score.toFixed(1)} vs Fine-Tuned {c.ft_score.toFixed(1)} (Graph{" "}
                      {c.graph_tokens_used} tok)
                    </span>
                  </summary>
                  <div className="cl-grid mt-2 text-xs">
                    <div className="cl-card">
                      <strong>Open-Source Base ({c.base_score.toFixed(1)}, {c.base_latency_ms}ms)</strong>
                      {c.base_error ? <div className="text-[var(--danger)] mt-1">Error: {c.base_error}</div> : null}
                      <p className="m-0 mt-1 whitespace-pre-wrap">{c.base_output_excerpt}</p>
                    </div>
                    <div className="cl-card">
                      <strong>
                        <Sparkles size={12} className="inline mr-1" />
                        Fine-Tuned + Graph ({c.ft_score.toFixed(1)}, {c.ft_latency_ms}ms)
                      </strong>
                      {c.ft_error ? <div className="text-[var(--danger)] mt-1">Error: {c.ft_error}</div> : null}
                      <p className="m-0 mt-1 whitespace-pre-wrap">{c.ft_output_excerpt}</p>
                    </div>
                  </div>
                </details>
              ))}
            </div>
          </div>
        ) : null}
      </div>
    </div>
  );
}
