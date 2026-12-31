import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Gauge, Play, Square } from "lucide-react";
import { useRef, useState, type FormEvent } from "react";
import { Bar, BarChart, CartesianGrid, Legend, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import {
  fetchFeedbackSummary,
  fetchSpeedReport,
  putBaseline,
  recordWorkflowEvent,
  REASON_TAGS,
  updateBacklogStatus,
  type BacklogStatus,
  type FeedbackSummary,
  type SpeedReport,
  type WorkflowEvent,
  type WorkflowMode,
} from "../../lib/feedbackSpeedApi";
import { useI18n } from "../../lib/i18n";
import { MetricStrip, type MetricItem, type MetricTone } from "../ui/MetricStrip";

const DAYS = 30;
const MIN_SAMPLES = 10;
const speedKey = ["ai-impact", "speed", DAYS] as const;
const feedbackKey = ["ai-impact", "feedback", DAYS] as const;

const SOURCE: Record<string, [string, MetricTone, string]> = {
  measured_traditional: ["Measured", "positive", "วัดจากวิธีเดิม"],
  org_reported: ["Org Baseline", "info", "องค์กรระบุ"],
  industry_estimate: ["Estimate", "warning", "ประมาณการอุตสาหกรรม"],
};
const sourceBadge = (kind: string): [string, MetricTone, string] => SOURCE[kind] ?? SOURCE.industry_estimate;

const NEXT: Partial<Record<BacklogStatus, BacklogStatus>> = { open: "in_progress", in_progress: "resolved" };

const one = (n: number | null, unit = "") => n != null && Number.isFinite(n) ? n.toFixed(1) + unit : "-";
const pct = (n: number) => Number.isFinite(n) ? `${Math.round(n)}%` : "-";
const shortWorkflow = (name: string) => name.length > 14 ? name.slice(0, 13) + "…" : name;
const attemptBasis = (th: boolean) => th
  ? "ไม่ทราบจำนวนครั้งทั้งหมด (รวมครั้งที่ยกเลิก)"
  : "Total attempts unavailable (including abandoned attempts)";

function impactMetrics(speed: SpeedReport | null, fb: FeedbackSummary | null, th: boolean): MetricItem[] {
  const tx = (a: string, b: string) => (th ? a : b);
  const met = speed?.min_samples_met === true && speed.total_ai_tasks > 0;
  const completed = speed ? tx(`งาน AI ที่เสร็จ n=${speed.total_ai_tasks}`, `Completed AI tasks n=${speed.total_ai_tasks}`) : undefined;
  const progress = `(${Math.min(speed?.total_ai_tasks ?? 0, MIN_SAMPLES)}/${MIN_SAMPLES})`;
  const firstPass = speed && speed.total_ai_tasks > 0 ? speed.first_pass_rate_pct : null;
  const multiplier = met ? speed.headline_speedup_x : null;
  let speedNote = completed;
  if (multiplier != null && multiplier > 1) speedNote += tx(" · เร็วขึ้น", " · faster");
  if (multiplier != null && speed && Number.isFinite(speed.click_reduction_pct)) {
    const rate = pct(speed.click_reduction_pct);
    speedNote += tx(` · คลิกน้อยลง ${rate} (ไม่ทราบจำนวนคลิกวิธีเดิม)`, ` · ${rate} fewer clicks (Baseline click count unavailable)`);
  }
  // Helpful votes are a numerator. Untagged negative votes are absent from the breakdown.
  const hasVotes = fb && (fb.helpful_count > 0 || fb.reason_breakdown?.some(r => r.count > 0));
  const helpful = hasVotes
    ? tx(`โหวตว่ามีประโยชน์ ${fb.helpful_count} ครั้ง`, `${fb.helpful_count} helpful ${fb.helpful_count === 1 ? "vote" : "votes"}`) + ` (${pct(fb.helpful_rate_pct)})`
    : tx("โหวตว่ามีประโยชน์ -", "Helpful votes -");
  return [
    {
      key: "speedup",
      label: tx("ความเร็วเทียบวิธีเดิม", "Speed vs the old way"),
      value: !speed ? "-" : met ? one(multiplier, "x") : tx(`เก็บข้อมูลเพิ่ม ${progress}`, `Collecting data ${progress}`),
      subtitle: speedNote,
      tone: multiplier != null && multiplier > 1 ? "positive" : "info",
    },
    {
      key: "net-saved",
      label: tx("เวลาที่ประหยัดได้จริง", "Net time saved"),
      value: met ? one(speed.net_time_saved_hours) : "-",
      subtitle: completed && `${completed} · ${tx("ชม./เดือน หลังหักงานแก้", "hrs/month after rework")}`,
      tone: met && speed.net_time_saved_hours > 0 ? "positive" : "info",
    },
    {
      key: "first-pass",
      label: tx("จบในรอบเดียว", "First-pass success"),
      value: firstPass == null ? "-" : pct(firstPass),
      subtitle: firstPass == null ? completed : `${completed} · ${attemptBasis(th)}`,
      tone: firstPass == null ? "info" : firstPass >= 80 ? "positive" : firstPass >= 60 ? "warning" : "danger",
    },
    {
      key: "csat",
      label: tx("ความพึงพอใจรวม", "Overall satisfaction"),
      value: fb && fb.csat_count > 0 ? `${one(fb.csat_avg)} / 5.0` : "-",
      badge: fb ? tx(`แบบสำรวจ n=${fb.csat_count}`, `Surveys n=${fb.csat_count}`) : undefined,
      subtitle: fb ? `${helpful} · ${tx("ไม่ทราบจำนวนโหวตทั้งหมด", "Total votes unavailable")}` : undefined,
      tone: !fb || fb.csat_count === 0 ? "info" : fb.csat_avg >= 4 ? "positive" : fb.csat_avg >= 3 ? "warning" : "danger",
    },
  ];
}

/** Owner/IT/Exec proof that the AI saves time, plus the closed CSAT loop. Lazy-loaded: it carries recharts. */
export default function ExecutiveImpactPanel({ canManage }: { canManage: boolean }) {
  const { locale } = useI18n();
  const th = locale === "th";
  const tx = (a: string, b: string) => (th ? a : b);
  const qc = useQueryClient();
  const speed = useQuery({ queryKey: speedKey, queryFn: () => fetchSpeedReport(DAYS), staleTime: 60_000 });
  const fb = useQuery({ queryKey: feedbackKey, queryFn: () => fetchFeedbackSummary(DAYS), staleTime: 60_000 });

  if (speed.isPending || fb.isPending) {
    return <section className="cl-card cl-impact" data-testid="exec-impact" aria-busy="true"><p className="cl-page-sub">{tx("กำลังโหลดผลลัพธ์ AI…", "Loading AI impact…")}</p></section>;
  }
  const report = speed.data ?? null;
  const summary = fb.data ?? null;
  const workflows = report?.workflows ?? [];
  const label = (w: { label_th: string; label_en: string; workflow_key: string }) => (th ? w.label_th : w.label_en) || w.workflow_key;
  const options = workflows.map((w) => ({ key: w.workflow_key, label: label(w) }));
  const workflowTitle = tx("เวลาและจำนวนตัวอย่างแยกตามงาน", "Times and sample counts by workflow");
  const refreshSpeed = () => void qc.invalidateQueries({ queryKey: speedKey });

  return (
    <section className="cl-card cl-impact space-y-4" data-testid="exec-impact" aria-labelledby="impact-title">
      <header className="cl-row">
        <Gauge size={18} aria-hidden />
        <h2 id="impact-title" className="cl-impact-title">{tx("ผลลัพธ์ AI: ความเร็วและความพึงพอใจ", "AI impact: speed and satisfaction")}</h2>
        <span className="cl-page-sub">{tx(`${DAYS} วันล่าสุด`, `Last ${DAYS} days`)}</span>
      </header>

      {!report && !summary ? (
        <p className="cl-page-sub" data-testid="impact-empty">
          {tx("ยังไม่มีข้อมูลการวัดผล ระบบจะเริ่มแสดงเมื่อมีการใช้งาน AI", "No measurements yet. Figures appear once people use the AI.")}
        </p>
      ) : (
        <>
          <MetricStrip items={impactMetrics(report, summary, th)} ariaLabel={tx("ตัวชี้วัดผลลัพธ์ AI", "AI impact metrics")} />
          {workflows.length > 0 ? (
            <>
              <div className="cl-impact-chart">
                <ResponsiveContainer width="100%" height="100%">
                  <BarChart title={tx("เวลากลางแยกตามงาน (วินาที)", "Median seconds by workflow")}
                    data={workflows.map(w => ({ name: label(w), baseline: w.baseline_p50_sec, ai: w.ai_samples > 0 ? w.ai_p50_sec : null }))}
                    margin={{ top: 8, right: 8, left: 0, bottom: 0 }}>
                    <CartesianGrid strokeDasharray="3 3" stroke="rgba(128,128,128,0.2)" />
                    <XAxis dataKey="name" tickFormatter={shortWorkflow} tick={({ x, y, payload }) => (
                      <text x={x} y={y} dy="1em" textAnchor="middle" fontSize={12} fill="var(--muted-ink)" aria-label={payload.value}>
                        <title>{payload.value}</title>{shortWorkflow(payload.value)}
                      </text>
                    )} />
                    <YAxis tick={{ fontSize: 12 }} width={44} unit="s" />
                    <Tooltip filterNull contentStyle={{ backgroundColor: "var(--card)", color: "var(--ink)", borderColor: "var(--border)" }} />
                    <Legend />
                    <Bar dataKey="baseline" name={tx("วิธีเดิม (p50 วินาที)", "Old way (p50 s)")} fill="var(--tone-warning)" radius={[6, 6, 0, 0]} />
                    <Bar dataKey="ai" name={tx("obserp AI (p50 วินาที)", "obserp AI (p50 s)")} fill="var(--tone-positive)" radius={[6, 6, 0, 0]} />
                  </BarChart>
                </ResponsiveContainer>
              </div>
              <p className="cl-page-sub" id="impact-samples">
                {tx("n=0 หมายถึงยังไม่มีตัวอย่าง AI · จบรอบเดียว", "n=0 means no AI samples · First pass")} — {attemptBasis(th)}
              </p>
              <div className="cl-impact-scroll">
                <table className="cl-table cl-impact-table" aria-label={workflowTitle} aria-describedby="impact-samples">
                  <thead>
                    <tr>
                      <th>{tx("งาน", "Workflow")}</th>
                      <th>{tx("วิธีเดิม p50", "Old p50")}</th>
                      <th>AI p50</th>
                      <th>AI p90</th>
                      <th>{tx("งาน AI ที่เสร็จ", "Completed AI tasks")}</th>
                      <th>{tx("จบรอบเดียว", "First pass")}</th>
                      <th>{tx("เร็วขึ้น", "Speed-up")}</th>
                      <th>{tx("ที่มา", "Source")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {workflows.map((w) => {
                      const [badge, tone, thaiLabel] = sourceBadge(w.baseline_source);
                      const sampled = w.ai_samples > 0;
                      return (
                        <tr key={w.workflow_key} data-testid={`impact-row-${w.workflow_key}`}>
                          <th scope="row">{label(w)}</th>
                          <td className="tabular-nums">{w.baseline_p50_sec}s{w.baseline_samples > 0 && ` · n=${w.baseline_samples}`}</td>
                          <td className="tabular-nums">{sampled ? `${w.ai_p50_sec}s` : "-"}</td>
                          <td className="tabular-nums">{sampled ? `${w.ai_p90_sec}s` : "-"}</td>
                          <td className="tabular-nums">n={w.ai_samples}</td>
                          <td className="tabular-nums">{sampled ? pct(w.first_pass_rate_pct) : "-"}</td>
                          <td className="tabular-nums">{sampled ? one(w.speedup_x, "x") : "-"}</td>
                          <td>{th && <span className="mr-1">{thaiLabel}</span>}<span className="cl-badge cl-impact-badge" data-tone={tone} data-testid={`impact-source-${w.workflow_key}`}>{badge}</span></td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
              {canManage && (
                <>
                  <BaselineEditor workflows={options} th={th} onSaved={refreshSpeed} />
                  <PilotStopwatch workflows={options} th={th} onDone={refreshSpeed} />
                </>
              )}
            </>
          ) : null}
          {report?.version_trend?.length ? (
            <ul className="cl-impact-list" aria-label={tx("แนวโน้มตามรุ่นบอท", "Bot version trend")}>
              {report.version_trend.map((row) => (
                <li key={row.bot_version} className="flex justify-between gap-2">
                  <span>v{row.bot_version} · n={row.samples}</span>
                  <span>{row.samples > 0 ? `${one(row.avg_sec, "s")} · ${pct(row.first_pass_rate_pct)}` : "-"}</span>
                </li>
              ))}
            </ul>
          ) : null}
          {summary ? <CsatLoop summary={summary} canManage={canManage} th={th} onChanged={() => void qc.invalidateQueries({ queryKey: feedbackKey })} /> : null}
        </>
      )}
    </section>
  );
}

type Option = { key: string; label: string };

function BaselineEditor({ workflows, th, onSaved }: { workflows: Option[]; th: boolean; onSaved: () => void }) {
  const tx = (a: string, b: string) => (th ? a : b);
  const [workflow, setWorkflow] = useState(workflows[0]?.key ?? "");
  const [p50, setP50] = useState("");
  const [clicks, setClicks] = useState("");
  const save = useMutation({
    mutationFn: () => putBaseline({ workflow_key: workflow, baseline_p50_sec: Number(p50), baseline_clicks: Number(clicks || 0), source_kind: "org_reported" }),
    onSuccess: () => {
      setP50("");
      setClicks("");
      onSaved();
    },
  });
  const p50Ok = Number(p50) > 0 && Number.isFinite(Number(p50));
  const clicksOk = clicks === "" || (Number.isInteger(Number(clicks)) && Number(clicks) >= 0);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (workflow && p50Ok && clicksOk && !save.isPending) save.mutate();
  };
  return (
    <form className="cl-impact-tool" data-testid="baseline-editor" onSubmit={submit}>
      <h3 className="cl-impact-sub">{tx("ตั้งค่าเวลาวิธีเดิมขององค์กร", "Org baseline")}</h3>
      <div className="cl-impact-fields items-end">
        <select className="cl-input" data-testid="baseline-workflow" aria-label={tx("งาน", "Workflow")} value={workflow} onChange={(e) => setWorkflow(e.target.value)}>
          {workflows.map((w) => <option key={w.key} value={w.key}>{w.label}</option>)}
        </select>
        <label className="grid gap-1">
          <span className="cl-page-sub">{tx("เวลากลาง (วินาที)", "Median time (seconds)")}</span>
          <input className="cl-input min-w-0! w-full tabular-nums" data-testid="baseline-p50" inputMode="decimal" placeholder={tx("วินาที", "seconds")} value={p50} onChange={(e) => setP50(e.target.value)} />
        </label>
        <label className="grid gap-1">
          <span className="cl-page-sub">{tx("จำนวนคลิก", "Clicks")}</span>
          <input className="cl-input min-w-0! w-full tabular-nums" data-testid="baseline-clicks" inputMode="numeric" placeholder={tx("คลิก", "clicks")} value={clicks} onChange={(e) => setClicks(e.target.value)} />
        </label>
        <button type="submit" className="cl-btn" data-testid="baseline-save" disabled={!p50Ok || !clicksOk || save.isPending}>{tx("บันทึก", "Save")}</button>
      </div>
      {save.isError ? <p className="cl-page-sub" role="alert">{tx("บันทึกไม่สำเร็จ", "Could not save")}</p> : null}
    </form>
  );
}

function PilotStopwatch({ workflows, th, onDone }: { workflows: Option[]; th: boolean; onDone: () => void }) {
  const tx = (a: string, b: string) => (th ? a : b);
  const [workflow, setWorkflow] = useState(workflows[0]?.key ?? "");
  const [mode, setMode] = useState<WorkflowMode>("obserp_ai");
  const [startedAt, setStartedAt] = useState<number | null>(null);
  const [review, setReview] = useState<WorkflowEvent | null>(null);
  // Only the first Save or Cancel can claim this review, even before React renders.
  const reviewAvailable = useRef(false);
  const sample = useMutation({
    mutationFn: (event: WorkflowEvent) => recordWorkflowEvent(event),
    retry: false,
    onSettled: (result, error) => {
      // The client returns null for both empty responses and unavailable endpoints.
      if (error || result == null) {
        reviewAvailable.current = true;
        return;
      }
      setReview(null);
      onDone();
    },
  });
  const stop = () => {
    if (startedAt === null || reviewAvailable.current) return;
    reviewAvailable.current = true;
    setReview({
      workflow_key: workflow, mode, first_pass_success: true,
      duration_ms: Math.max(1, Math.round(Date.now() - startedAt)),
    });
    setStartedAt(null);
  };
  const finishReview = (action: "save" | "cancel") => {
    if (!review || !reviewAvailable.current) return;
    reviewAvailable.current = false;
    if (action === "save") sample.mutate(review);
    else {
      setReview(null);
      sample.reset();
    }
  };
  const locked = startedAt !== null || review !== null || sample.isPending;
  const duration = review?.duration_ms ?? sample.variables?.duration_ms;
  const seconds = duration == null ? "" : (duration / 1000).toFixed(duration % 1000 ? 3 : 1);
  const time = tx(`${seconds} วินาที`, `${seconds} s`);
  const modes: [WorkflowMode, string][] = [["traditional_ui", tx("A · วิธีเดิม", "A · Traditional UI")], ["obserp_ai", "B · obserp AI"]];
  return (
    <div className="cl-impact-tool" data-testid="stopwatch">
      <h3 className="cl-impact-sub">{tx("จับเวลาทดลอง A/B", "Pilot A/B stopwatch")}</h3>
      <div className="cl-impact-fields">
        <select className="cl-input" data-testid="stopwatch-workflow" aria-label={tx("งาน", "Workflow")} value={workflow} disabled={locked} onChange={(e) => { sample.reset(); setWorkflow(e.target.value); }}>
          {workflows.map((w) => <option key={w.key} value={w.key}>{w.label}</option>)}
        </select>
        <div className="cl-impact-seg" role="group" aria-label={tx("วิธีทำงาน", "Method")}>
          {modes.map(([m, name]) => (
            <button key={m} type="button" className={mode === m ? "cl-btn cl-btn-primary" : "cl-btn"} data-testid={`stopwatch-mode-${m}`}
              aria-pressed={mode === m} disabled={locked} onClick={() => { sample.reset(); setMode(m); }}>
              {name}{mode === m && <strong aria-hidden>{tx("เลือกอยู่", "Selected")}</strong>}
            </button>
          ))}
        </div>
        {startedAt === null ? (
          <button type="button" className="cl-btn cl-btn-primary" data-testid="stopwatch-start" disabled={!workflow || locked} onClick={() => { sample.reset(); setStartedAt(Date.now()); }}>
            <Play size={14} aria-hidden />{tx("เริ่ม", "Start")}
          </button>
        ) : (
          <button type="button" className="cl-btn cl-btn-primary" data-testid="stopwatch-stop" onClick={stop}>
            <Square size={14} aria-hidden />{tx("หยุด", "Stop")}
          </button>
        )}
      </div>
      <p className="cl-page-sub tabular-nums" role="status" id="stopwatch-status">
        {startedAt !== null && tx("กำลังจับเวลา…", "Timing…")}
        {review && tx(`เวลาทดลอง ${time} · `, `Pilot time ${time} · `)}
        {review && sample.isIdle && tx("ตรวจสอบก่อนบันทึก", "Review before saving")}
        {sample.isPending && tx("กำลังบันทึก…", "Saving…")}
        {sample.isError && tx("บันทึกเวลาไม่สำเร็จ", "Could not save timing")}
        {sample.isSuccess && (sample.data == null
          ? tx("ยืนยันการบันทึกไม่ได้ โปรดตรวจสอบก่อนลองอีกครั้ง", "Save unconfirmed. Check before retrying.")
          : tx(`บันทึกแล้ว ${time}`, `Saved ${time}`))}
      </p>
      {review && (
        <div className="cl-impact-fields" role="group" aria-label={tx("ตรวจสอบเวลาก่อนบันทึก", "Review timing")} aria-describedby="stopwatch-status">
          <button type="button" className="cl-btn" data-testid="stopwatch-cancel" disabled={sample.isPending} onClick={() => finishReview("cancel")}>
            {tx("ยกเลิก", "Cancel")}
          </button>
          <button type="button" className="cl-btn cl-btn-primary" data-testid="stopwatch-save" disabled={sample.isPending} onClick={() => finishReview("save")}>
            {sample.isError ? tx("ลองบันทึกอีกครั้ง", "Retry save") : tx("บันทึกเวลา", "Save time")}
          </button>
        </div>
      )}
    </div>
  );
}

function CsatLoop({ summary, canManage, th, onChanged }: { summary: FeedbackSummary; canManage: boolean; th: boolean; onChanged: () => void }) {
  const tx = (a: string, b: string) => (th ? a : b);
  const reasonLabel = (tag: string) => {
    const r = REASON_TAGS.find((x) => x.tag === tag);
    return r ? (th ? r.th : r.en) : tag;
  };
  const advance = useMutation({
    mutationFn: ({ id, status }: { id: string; status: BacklogStatus }) => updateBacklogStatus(id, status),
    onSuccess: onChanged,
  });
  const reasons = [...(summary.reason_breakdown ?? [])].sort((a, b) => b.count - a.count).slice(0, 5);
  // k-anonymity: a role slice under 3 answers could identify a person.
  const slices = (summary.role_slices ?? []).filter((s) => s.count >= 3);
  const statusLabel: Record<BacklogStatus, string> = { open: tx("รอแก้", "Open"), in_progress: tx("กำลังแก้", "In progress"), resolved: tx("แก้แล้ว", "Resolved") };
  return (
    <div className="cl-impact-loop">
      <div className="cl-impact-tool" data-testid="impact-reasons">
        <h3 className="cl-impact-sub">{tx("เหตุผลที่ไม่พอใจมากที่สุด", "Top thumbs-down reasons")}</h3>
        {reasons.length === 0 ? <p className="cl-page-sub">{tx("ยังไม่มี", "None yet")}</p> : (
          <ul className="cl-impact-list">
            {reasons.map((r) => <li className="flex justify-between gap-2" key={r.tag}><span>{reasonLabel(r.tag)}</span><span className="tabular-nums">{r.count}</span></li>)}
          </ul>
        )}
      </div>
      <div className="cl-impact-tool" data-testid="impact-roles">
        <h3 className="cl-impact-sub">{tx("ความพึงพอใจตามบทบาท", "Satisfaction by role")}</h3>
        {slices.length === 0 ? <p className="cl-page-sub">{tx("ต้องมีอย่างน้อย 3 คำตอบต่อบทบาท", "Needs at least 3 answers per role")}</p> : (
          <ul className="cl-impact-list">
            {slices.map((s) => <li className="flex justify-between gap-2" key={s.role} data-testid={`impact-role-${s.role}`}><span>{s.role.replace(/_/g, " ")}</span><span className="tabular-nums">{one(s.csat_avg)} · n={s.count}</span></li>)}
          </ul>
        )}
      </div>
      <div className="cl-impact-tool" data-testid="impact-backlog">
        <h3 className="cl-impact-sub">
          {tx("รายการปรับปรุง", "Optimization backlog")} <span className="cl-page-sub tabular-nums">· {tx(`แก้แล้ว ${summary.resolved_count}`, `${summary.resolved_count} resolved`)}</span>
        </h3>
        {!summary.backlog?.length ? <p className="cl-page-sub">{tx("ไม่มีรายการค้าง", "Nothing waiting")}</p> : (
          <ul className="cl-impact-list">
            {summary.backlog.map((b) => {
              const next = NEXT[b.status];
              return (
                <li className="cl-impact-item" key={b.id} data-testid={`backlog-${b.id}`}>
                  <span className="grid min-w-0 break-words">
                    <span>{b.summary}</span>
                    <span className="cl-page-sub">{reasonLabel(b.category)} · {b.device} · {tx(`${b.votes} เสียง`, `${b.votes} votes`)}</span>
                  </span>
                  <span className="cl-badge" data-tone={b.status === "resolved" ? "positive" : b.status === "in_progress" ? "info" : "warning"}>{statusLabel[b.status]}</span>
                  {canManage && next ? (
                    <button type="button" className="cl-btn" data-testid={`backlog-advance-${b.id}`} disabled={advance.isPending} onClick={() => advance.mutate({ id: b.id, status: next })}>
                      {statusLabel[next]}
                    </button>
                  ) : null}
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </div>
  );
}
