import { fitFigure } from "../../lib/fitFigure";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState, type FormEvent } from "react";
import {
  BookOpen,
  Brain,
  Cpu,
  ExternalLink,
  FolderSearch,
  Globe,
  HardDrive,
  ShieldCheck,
  Sparkles,
  TrendingUp,
} from "lucide-react";
import { useAuthSession } from "../AuthGate";
import { useToast } from "../ToastProvider";
import { useI18n } from "../../lib/i18n";
import { neutralAiSource, neutralAiText } from "../../lib/aiNames";
import { MarkdownView } from "./MarkdownView";
import {
  fetchDataFactoryAdvisor,
  runDataFactoryAdvisor,
  type AdvisorStrategyProposal,
  dataFactoryErrorText,
} from "./dataFactoryClient";

type StrategyFilter = "all" | "finetune" | "from_scratch" | "hybrid_rag";

function formatUSD(amount: number): string {
  return `$${amount.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;
}

function formatMB(bytes: number): string {
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function DataFactoryAdvisorTab() {
  const { locale } = useI18n();
  const th = locale === "th";
  const { ready } = useAuthSession();
  const queryClient = useQueryClient();
  const { pushToast } = useToast();

  const [rootsInput, setRootsInput] = useState("");
  const [selectedModel, setSelectedModel] = useState("");
  const [includeInternet, setIncludeInternet] = useState(true);
  const [useLocalAI, setUseLocalAI] = useState(true);
  const [strategyFilter, setStrategyFilter] = useState<StrategyFilter>("all");

  const advisorQuery = useQuery({
    queryKey: ["ai", "data-factory", "advisor"],
    queryFn: fetchDataFactoryAdvisor,
    enabled: ready,
    staleTime: 30_000,
    retry: false,
  });

  const roots = rootsInput.split(",").map((r) => r.trim()).filter(Boolean);
  const analyzeMutation = useMutation({
    mutationFn: () => {
      return runDataFactoryAdvisor({
        roots: roots.length > 0 ? roots : undefined,
        include_internet: includeInternet,
        use_local_ai: useLocalAI,
        model: selectedModel || advisorQuery.data?.local_ai.default_model || undefined,
        locale,
      });
    },
    onSuccess: (res) => {
      queryClient.setQueryData(["ai", "data-factory", "advisor"], {
        has_report: true,
        report: res.report,
        hardware: res.hardware,
        local_ai: res.local_ai,
      });
      pushToast(
        th
          ? `วิเคราะห์ดิสก์ ${res.report.evidence.disk.files_scanned.toLocaleString()} ไฟล์ และสร้างแผนโมเดลแล้ว`
          : `Scanned ${res.report.evidence.disk.files_scanned.toLocaleString()} disk files & built strategy report`,
        "success",
      );
    },
    onError: (err) => pushToast(dataFactoryErrorText(err, th), "error"),
  });

  const state = advisorQuery.data;
  const hw = state?.hardware;
  const localAI = state?.local_ai;
  const report = state?.report ?? null;

  const activeModel = selectedModel || localAI?.default_model || "";

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    analyzeMutation.mutate();
  };

  const proposals: AdvisorStrategyProposal[] = (report?.proposals ?? []).filter((p) =>
    strategyFilter === "all" ? true : p.strategy === strategyFilter,
  );

  const totalOffloadSave = report
    ? report.proposals.reduce((sum, p) => Math.max(sum, p.est_monthly_savings_usd), 0)
    : 0;

  return (
    <div className="space-y-4" data-testid="df-advisor-tab">
      {/* Controls Card */}
      <form className="cl-card space-y-3" onSubmit={handleSubmit}>
        <div className="cl-page-head">
          <div className="space-y-1">
            <strong className="text-base flex items-center gap-2">
              <Brain size={16} />
              {th
                ? "AI ในเครื่องวิเคราะห์ดิสก์และแนะนำโมเดล (Fine-Tune vs Train From Scratch)"
                : "Local AI Disk Scanner & Model Strategy Advisor"}
            </strong>
            <p className="cl-page-sub">
              {th
                ? "วิเคราะห์การใช้ผู้ช่วย AI และไฟล์ในพื้นที่ทำงานเพื่อแนะนำแนวทางพัฒนาโมเดล เลือกค้นงานวิจัยออนไลน์ได้ด้านล่าง"
                : "Review AI assistant usage and workspace files to plan model training. Online research is optional."}
            </p>
          </div>
          <div className="cl-row">
            {hw ? (
              <span className="cl-badge">
                <Cpu size={13} />
                {hw.chip || `${hw.os}/${hw.arch}`} · {Math.round(hw.ram_gb)} GB RAM
              </span>
            ) : null}
            <span className="cl-badge">
              <span
                className="cl-badge-dot"
                style={{ background: localAI?.available ? "var(--ok)" : "var(--warn)" }}
              />
              {localAI?.available
                ? `${localAI.provider} (${localAI.models.length})`
                : th
                  ? "Local AI ออฟไลน์"
                  : "Local AI offline"}
            </span>
          </div>
        </div>

        <label className="grid gap-1 text-sm">
          {th ? "โฟลเดอร์ที่จะสแกน (ไม่บังคับ)" : "Folders to scan (optional)"}
          <input
            className="cl-input w-full"
            aria-describedby="df-advisor-scope"
            placeholder="~/projects, ~/notes"
            value={rootsInput}
            onChange={(e) => setRootsInput(e.target.value)}
          />
        </label>
        <p id="df-advisor-scope" className="cl-page-sub" style={{ overflowWrap: "anywhere" }}>
          {th
            ? "ระบุโฟลเดอร์ใน Home ที่ตั้งค่าไว้ เช่น ~/projects คั่นด้วยจุลภาค ระบบจะสแกนลงไปในโฟลเดอร์ย่อย โดยข้ามโฟลเดอร์ที่ซ่อนหรือถูกยกเว้น"
            : "Enter folders under the configured home directory, such as ~/projects, separated by commas. The scan includes subfolders and skips hidden and excluded folders."}
          <strong className="block">
            {roots.length > 0
              ? (th ? "โฟลเดอร์ที่ระบุ " : "Requested folders ") + roots.join(", ")
              : th ? "เมื่อเว้นว่าง ระบบจะเริ่มสแกนจากโฟลเดอร์ย่อยระดับแรกใน Home" : "When blank, the scan starts at top-level folders under home."}
          </strong>
        </p>
        <div className="df-advisor-controls">
          {localAI && localAI.models.length > 0 ? (
            <select
              className="cl-input"
              aria-label="Local AI model"
              value={activeModel}
              onChange={(e) => setSelectedModel(e.target.value)}
            >
              {localAI.models.map((m) => (
                <option key={m.name} value={m.name}>
                  {m.name}
                </option>
              ))}
            </select>
          ) : null}
          <button
            type="submit"
            className="cl-btn cl-btn-primary"
            data-testid="df-advisor-run-btn"
            disabled={analyzeMutation.isPending}
          >
            <FolderSearch size={14} />
            {analyzeMutation.isPending
              ? th
                ? "กำลังสแกนและวิเคราะห์..."
                : "Scanning & Analyzing..."
              : th
                ? "สแกนดิสก์ + วิเคราะห์ด้วย Local AI"
                : "Scan Disk & Analyze"}
          </button>
        </div>

        <div className="flex flex-wrap items-center gap-4 text-xs">
          <label className="inline-flex items-center gap-1.5 cursor-pointer">
            <input
              type="checkbox"
              checked={useLocalAI}
              onChange={(e) => setUseLocalAI(e.target.checked)}
            />
            <span>
              {th
                ? "ให้ Local AI สรุปแผนเชิงลึก (127.0.0.1)"
                : "Synthesize executive plan with Local AI (127.0.0.1)"}
            </span>
          </label>
          <label className="inline-flex items-center gap-1.5 cursor-pointer">
            <input
              type="checkbox"
              checked={includeInternet}
              onChange={(e) => setIncludeInternet(e.target.checked)}
            />
            <Globe size={13} />
            <span>
              {th
                ? "ค้นหางานวิจัย arXiv + เทรนด์ Hugging Face ล่าสุด"
                : "Fetch live arXiv papers + Hugging Face trends"}
            </span>
          </label>
          <span className="inline-flex items-center gap-1.5">
            <ShieldCheck size={14} aria-hidden />
            {th
              ? "เมื่อเปิดการค้นหาออนไลน์ ระบบจะส่งคำค้นตามหัวข้อไปยังบริการภายนอก"
              : "Online research sends topic queries to external services when enabled."}
          </span>
        </div>
      </form>

      {!report ? (
        <div className="cl-empty-rich">
          <div className="space-y-1">
            <strong className="text-base">
              {th ? "ยังไม่มีรายงานวิเคราะห์ดิสก์และต้นทุน" : "No Disk & Model Strategy Report Yet"}
            </strong>
            <p className="cl-page-sub text-xs">
              {th
                ? "กด \"สแกนดิสก์ + วิเคราะห์ด้วย Local AI\" เพื่อตรวจปริมาณงานของผู้ช่วย AI แบบเสียเงินและค้นหาชุดข้อมูลในเครื่อง"
                : "Click \"Scan Disk & Analyze\" to audit your paid agent usage, scan disk datasets/codebases, and rank fine-tune vs from-scratch wins."}
            </p>
          </div>
          <button
            type="button"
            className="cl-btn cl-btn-primary"
            disabled={analyzeMutation.isPending}
            onClick={() => analyzeMutation.mutate()}
          >
            <Sparkles size={14} />
            {th ? "เริ่มวิเคราะห์ทันที" : "Run Analysis Now"}
          </button>
        </div>
      ) : (
        <>
          {/* Evidence KPI Summary */}
          <div className="df-kpi-grid">
            <div className="df-kpi">
              <span className="df-kpi-label">{th ? "ค่าใช้จ่ายเทียบเท่าคลาวด์" : "Est. Cloud Spend"}</span>
              <strong ref={fitFigure} className="df-kpi-val tabular-nums">{formatUSD(report.evidence.est_monthly_spend_usd)}/mo</strong>
              <span className="cl-page-sub text-xs">
                {formatUSD(report.evidence.est_total_cloud_cost_usd)} {th ? "รวม" : "total"} ({report.evidence.active_days}d)
              </span>
            </div>
            <div className="df-kpi">
              <span className="df-kpi-label">{th ? "ประหยัดได้สูงสุดต่อแผน" : "Top Proposal Savings"}</span>
              <strong ref={fitFigure} className="df-kpi-val tabular-nums" style={{ color: "var(--ok)" }}>
                -{formatUSD(totalOffloadSave)}/mo
              </strong>
              <span className="cl-page-sub text-xs">
                {report.proposals.length} {th ? "กลยุทธ์ที่แนะนำ" : "ranked strategies"}
              </span>
            </div>
            <div className="df-kpi">
              <span className="df-kpi-label">{th ? "ไฟล์ที่สแกนบนดิสก์" : "Workspace Disk Scan"}</span>
              <strong ref={fitFigure} className="df-kpi-val tabular-nums">{report.evidence.disk.files_scanned.toLocaleString()}</strong>
              <span className="cl-page-sub text-xs">
                {formatMB(report.evidence.disk.total_bytes)} · {report.evidence.disk.dataset_files} datasets
              </span>
            </div>
            <div className="df-kpi">
              <span className="df-kpi-label">{th ? "เอกสารวิจัย & เทรนด์" : "Papers & Trends"}</span>
              <strong ref={fitFigure} className="df-kpi-val tabular-nums">{report.research.papers.length}</strong>
              <span className="cl-page-sub text-xs">
                {report.research.trending_models.length} {th ? "โมเดลยอดนิยม HF" : "HF trending models"}
              </span>
            </div>
          </div>

          {/* Local AI Executive Synthesis */}
          <div className="cl-card space-y-2" data-testid="df-advisor-ai-card">
            <div className="cl-page-head">
              <strong className="text-base flex items-center gap-2">
                <Sparkles size={16} />
                {th ? "บทวิเคราะห์และแผนปฏิบัติการจาก Local AI" : "Local AI Executive Strategy Synthesis"}
              </strong>
              {report.local_ai.used ? (
                <span className="cl-badge">
                  {report.local_ai.provider} · {report.local_ai.model}
                </span>
              ) : (
                <Link to="/settings" className="cl-btn text-xs">
                  {th ? "ตั้งค่า / เปิดโมเดล Local AI" : "Configure Local AI"}
                </Link>
              )}
            </div>
            {report.local_ai.used && report.local_ai.markdown ? (
              <MarkdownView content={neutralAiText(report.local_ai.markdown)} />
            ) : (
              <p className="cl-page-sub text-xs">
                {report.local_ai.error ||
                  (th
                    ? "ข้ามการสังเคราะห์ด้วย Local AI — แสดงหลักฐานดิสก์ ข้อเสนอโมเดล และงานวิจัยด้านล่างครบถ้วน"
                    : "Local AI synthesis skipped or offline — deterministic disk evidence, ROI proposals, and research citations are shown below.")}
              </p>
            )}
          </div>

          {/* Strategy Proposals: Fine-Tune vs Train From Scratch */}
          <div className="cl-card space-y-3">
            <div className="cl-page-head">
              <div>
                <h2 className="text-lg font-bold m-0 flex items-center gap-2">
                  <TrendingUp size={17} />
                  {th
                    ? "ข้อเสนอโมเดลเพิ่มกำไรและลดต้นทุน (Fine-Tune vs Train From Scratch)"
                    : "Recommended Models to Fine-Tune or Train From Scratch"}
                </h2>
                <p className="cl-page-sub text-xs">
                  {th
                    ? "แยกชัดเจนว่างานไหนควร Fine-Tune Open-Weight และงานไหนคุ้มค่าในการ Train From Scratch บน Mac เครื่องนี้"
                    : "Separates LoRA/MLX fine-tunes from compact from-scratch models (gated by Chinchilla token economics)."}
                </p>
              </div>
              <div className="cl-row">
                {(
                  [
                    ["all", th ? "ทั้งหมด" : "All"],
                    ["finetune", th ? "Fine-Tune (LoRA/MLX)" : "Fine-Tune"],
                    ["from_scratch", th ? "Train From Scratch" : "From Scratch"],
                    ["hybrid_rag", th ? "Hybrid RAG" : "Zero-Train RAG"],
                  ] as const
                ).map(([key, label]) => (
                  <button
                    key={key}
                    type="button"
                    className={`cl-btn text-xs${strategyFilter === key ? " cl-btn-primary" : ""}`}
                    onClick={() => setStrategyFilter(key)}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>

            <div className="space-y-3">
              {proposals.map((prop) => (
                <article key={prop.id} className="df-proposal-card">
                  <div className="cl-page-head">
                    <div className="space-y-1">
                      <div className="cl-row">
                        <span className="cl-badge">
                          {prop.strategy === "from_scratch"
                            ? "TRAIN FROM SCRATCH"
                            : prop.strategy === "finetune"
                              ? "FINE-TUNE (LoRA / MLX)"
                              : "ZERO-TRAIN RAG"}
                        </span>
                        <span className="cl-badge">
                          {prop.readiness === "ready"
                            ? th
                              ? "พร้อมทำทันที"
                              : "Ready now"
                            : prop.readiness === "prep"
                              ? th
                                ? "เตรียมข้อมูลเพิ่มเล็กน้อย"
                                : "Prep dataset"
                              : th
                                ? "เก็บตัวอย่างเพิ่ม"
                                : "Collect more"}
                        </span>
                        <span className="cl-badge tabular-nums">
                          -{prop.est_cost_reduction_pct}% · -{formatUSD(prop.est_monthly_savings_usd)}/mo
                        </span>
                      </div>
                      <h3 className="text-base font-bold m-0">{neutralAiText(prop.title)}</h3>
                    </div>
                  </div>
                  <p className="text-sm m-0">{neutralAiText(prop.summary)}</p>
                  <div className="df-proposal-meta text-xs">
                    <div>
                      <strong>{th ? "โมเดล / สถาปัตยกรรม:" : "Base Model / Arch:"}</strong> {neutralAiText(prop.base_model_or_arch)}
                    </div>
                    <div>
                      <strong>{th ? "ความเหมาะสมฮาร์ดแวร์:" : "Hardware Fit:"}</strong> {neutralAiText(prop.hardware_fit)}
                    </div>
                    <div>
                      <strong>{th ? "ผลต่อกำไร:" : "Profit & Margin Impact:"}</strong> {neutralAiText(prop.profit_impact)}
                    </div>
                    <div>
                      <strong>{th ? "หลักฐานจากเครื่อง:" : "Evidence on this machine:"}</strong> {neutralAiText(prop.evidence_summary)}
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 text-xs">
                    {prop.paper_ids.map((pid) => (
                      <span key={pid} className="cl-badge">
                        {pid}
                      </span>
                    ))}
                    {prop.target_agents.map((ag) => (
                      <span key={ag} className="cl-badge">
                        {th ? "ลดค่าใช้จ่าย" : "Cuts"} {neutralAiSource(ag, ag, th)}
                      </span>
                    ))}
                  </div>
                  <ul className="m-0 pl-5 text-xs text-[var(--muted-ink)] space-y-0.5 list-disc">
                    {prop.action_steps.map((st, idx) => (
                      <li key={idx}>{neutralAiText(st)}</li>
                    ))}
                  </ul>
                </article>
              ))}
            </div>
          </div>

          {/* Agent Usage + Workload + Disk Assets Grid */}
          <div className="cl-grid">
            <div className="cl-card space-y-2">
              <strong className="text-base">
                {th ? "การใช้งาน & ค่าใช้จ่ายแยกตาม Agent" : "Observed Usage & Est. Spend by Agent"}
              </strong>
              <div className="cl-table-wrap">
                <table className="cl-table">
                  <thead>
                    <tr>
                      <th>Agent</th>
                      <th className="text-right">Sessions</th>
                      <th className="text-right">In / Out Tokens</th>
                      <th className="text-right">Est. Cost</th>
                    </tr>
                  </thead>
                  <tbody>
                    {report.evidence.agents.map((ag) => (
                      <tr key={ag.source}>
                        <td>{neutralAiSource(ag.source, ag.label, th)}</td>
                        <td className="text-right tabular-nums">{ag.sessions.toLocaleString()}</td>
                        <td className="text-right tabular-nums text-xs">
                          {(ag.est_input_tokens / 1000).toFixed(0)}k / {(ag.est_output_tokens / 1000).toFixed(0)}k
                        </td>
                        <td className="text-right tabular-nums font-semibold">
                          {formatUSD(ag.est_cloud_cost_usd)}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>

            <div className="cl-card space-y-2">
              <strong className="text-base flex items-center gap-2">
                <HardDrive size={15} />
                {th ? "โฟลเดอร์สำคัญที่พบบนดิสก์" : "Top Workspace Assets Discovered on Disk"}
              </strong>
              <div className="cl-table-wrap">
                <table className="cl-table">
                  <thead>
                    <tr>
                      <th>Folder</th>
                      <th>Kind</th>
                      <th className="text-right">Files</th>
                      <th>Highlights</th>
                    </tr>
                  </thead>
                  <tbody>
                    {report.evidence.disk.top_folders.slice(0, 8).map((f) => (
                      <tr key={f.path}>
                        <td className="font-medium">{f.name}</td>
                        <td>
                          <span className="cl-badge">{f.kind}</span>
                        </td>
                        <td className="text-right tabular-nums">{f.files.toLocaleString()}</td>
                        <td className="text-xs text-[var(--muted-ink)]">{f.highlights.join(" · ")}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          </div>

          {/* Research Papers & Trending Models + Privacy Audit */}
          <div className="cl-grid">
            <div className="cl-card space-y-2">
              <strong className="text-base flex items-center gap-2">
                <BookOpen size={15} />
                {th ? "งานวิจัยอ้างอิง (arXiv & Foundational)" : "Evidence Papers (Live arXiv + Foundational)"}
              </strong>
              <div className="space-y-2">
                {report.research.papers.slice(0, 10).map((p) => (
                  <div key={p.id} className="rounded-lg border border-[var(--border)] bg-[var(--stage)] p-2.5 text-xs space-y-1">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex items-center gap-1.5">
                        <span className="cl-badge">{p.id}</span>
                        <span className="cl-badge">{p.source === "arxiv_live" ? "Live arXiv" : "Foundational"}</span>
                      </div>
                      <a href={p.url} target="_blank" rel="noreferrer" className="cl-btn text-xs">
                        <ExternalLink size={12} />
                        arXiv
                      </a>
                    </div>
                    <strong className="block text-sm">{neutralAiText(p.title)}</strong>
                    <p className="m-0 text-[var(--muted-ink)]">{neutralAiText(p.summary)}</p>
                  </div>
                ))}
              </div>
            </div>

            <div className="cl-card space-y-3">
              <strong className="text-base flex items-center gap-2">
                <Globe size={15} />
                {th ? "เทรนด์โมเดล Open-Weight บน Hugging Face" : "Open-Weight Model Trends (Hugging Face)"}
              </strong>
              <div className="space-y-2">
                {report.research.trending_models.slice(0, 8).map((m) => (
                  <div key={m.repo_id} className="rounded-lg border border-[var(--border)] bg-[var(--stage)] p-2.5 text-xs space-y-1">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <strong className="text-sm">{m.repo_id}</strong>
                      <a href={m.url} target="_blank" rel="noreferrer" className="cl-btn text-xs">
                        <ExternalLink size={12} />
                        HF Hub
                      </a>
                    </div>
                    <p className="m-0 text-[var(--muted-ink)]">{m.fit_note}</p>
                    <div className="cl-row">
                      {m.downloads > 0 ? (
                        <span className="cl-badge tabular-nums">{m.downloads.toLocaleString()} downloads</span>
                      ) : null}
                      {m.likes > 0 ? <span className="cl-badge tabular-nums">{m.likes} likes</span> : null}
                      <span className="cl-badge">{m.source === "huggingface_live" ? "Live HF" : "Curated"}</span>
                    </div>
                  </div>
                ))}
              </div>

              {report.research.queries_sent.length > 0 ? (
                <div className="rounded-lg border border-dashed border-[var(--border)] p-2.5 text-xs space-y-1">
                  <strong>{th ? "ประวัติคำค้นภายนอก (เฉพาะคีย์เวิร์ดทั่วไป):" : "Outbound Research Queries Audit:"}</strong>
                  <ul className="m-0 pl-4 list-disc text-[var(--muted-ink)]">
                    {report.research.queries_sent.map((q) => (
                      <li key={q}>{q}</li>
                    ))}
                  </ul>
                </div>
              ) : null}
            </div>
          </div>
        </>
      )}
    </div>
  );
}
