import { useQuery } from "@tanstack/react-query";
import { useI18n } from "../../lib/i18n";
import { siteLabel } from "../../lib/labels";
import { clock, duration, fetchWorkflowLive, PROBLEM_REASONS, workflowErrorText, type WorkflowStep } from "../../lib/workflow";

/** Counts only. The case reference is never shown on this page, even if an answer were to hold one. */
export function SetupLive({ workflow, scope, steps: defined, stepName, roleName }: {
  workflow: string; scope: string; steps: WorkflowStep[]; stepName: (key: string, fallback?: string) => string; roleName: (key: string | null) => string;
}) {
  const { locale } = useI18n();
  const th = locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const live = useQuery({
    queryKey: ["workflow", "live", scope, workflow], queryFn: ({ signal }) => fetchWorkflowLive(workflow, signal),
    networkMode: "always", retry: false, staleTime: 0, refetchInterval: 30_000, refetchOnWindowFocus: "always", // stops while the page is hidden
  });
  const data = live.data;
  const asOf = new Date(live.dataUpdatedAt).toISOString();
  const ago = (from: string) => duration(Math.max(0, Math.round((live.dataUpdatedAt - Date.parse(from)) / 60_000)), th);
  const failed = live.isError && (
    <div className="cl-auth-alert cl-row justify-between" role="alert" data-testid="live-failed">
      <span>{data ? tx(`ตัวเลขอาจไม่ใช่ล่าสุด ข้อมูลเมื่อ ${clock(asOf, asOf, th)}`, `These numbers may be out of date. Last updated ${clock(asOf, asOf, th)}.`)
        : `${tx("โหลดงานที่ใช้งานจริงไม่ได้", "Could not load live work.")} ${workflowErrorText(live.error, th)}`}</span>
      <button type="button" className="cl-btn" onClick={() => void live.refetch()}>{tx("ลองใหม่", "Try again")}</button>
    </div>
  );
  if (!data) return failed || <p role="status" className="cl-page-sub">{tx("กำลังโหลด…", "Loading…")}</p>;
  const urgent = (s: (typeof data.steps)[number]) => s.late + s.problem + s.triage;
  const steps = [...data.steps].sort((a, b) => urgent(b) - urgent(a)); // equal steps keep the workflow's own order
  const second = tx("ตรวจซ้ำโดยคนที่สอง", "Recheck by a second person");
  const count = (n: number, alert = false) => <td className={`tabular-nums ${alert && n ? "font-bold text-[var(--danger)]" : ""}`}>{n}</td>;

  return (
    <div className="grid gap-3">
      {failed}
      <p className="m-0">
        <strong>{tx(`เคสที่เปิดอยู่ ${data.cases_open}`, `Open cases: ${data.cases_open}`)}</strong>{" "}
        <span className="cl-page-sub">{tx(`อัปเดต ${clock(asOf, asOf, th)} ดูได้อย่างเดียว ไม่แสดงเลขที่เคส`, `Updated ${clock(asOf, asOf, th)}. Read only. Case numbers are not shown.`)}</span>
      </p>
      <section className="cl-card grid gap-3" aria-labelledby="wfs-stuck">
        <h2 id="wfs-stuck" className="m-0 text-lg font-bold">{tx("ต้องช่วยก่อน", "Needs help first")}</h2>
        {data.stuck.length ? (
          <ul className="m-0 grid list-none gap-2 p-0" data-testid="live-stuck">
            {data.stuck.map((item) => (
              <li key={item.id} className="wfs-item">
                <strong>{stepName(item.step_key, th ? item.step_th : item.step_en)}</strong>
                <p>{[
                  item.recheck && second,
                  (th ? item.role_th : item.role_en) ?? roleName(item.role_key),
                  siteLabel(item, locale),
                  item.status === "taken" ? tx("มีคนรับแล้ว", "Someone has taken it") : tx("ยังไม่มีใครรับ", "Nobody has taken it"),
                  tx(`รอมา ${ago(item.created_at)}`, `waiting ${ago(item.created_at)}`),
                ].filter(Boolean).join(", ")}</p>
                <p className="font-bold text-[var(--danger)]">{[
                  item.late && tx("เกินเวลา", "Late"),
                  item.triage && (item.recheck ? tx("ยังไม่มีคนที่สองที่ทำได้", "No second person can do this") : tx("ไม่มีคนในทีมที่รับงานนี้ได้", "No one on the team can take this")),
                  item.problem_reason && `${tx("ติดปัญหา: ", "Problem: ")}${PROBLEM_REASONS[item.problem_reason][locale]}`,
                ].filter(Boolean).join(", ")}</p>
              </li>
            ))}
          </ul>
        ) : <p role="status" className="m-0" data-testid="live-none">{tx("ไม่มีงานช้า ติดปัญหา หรือไม่มีคนรับ", "Nothing is late, stuck or without a person.")}</p>}
      </section>
      <div className="cl-card overflow-x-auto" tabIndex={0} role="region" aria-label={tx("จำนวนงานแต่ละขั้น", "Work by step")}>
        <table className="cl-table" data-testid="live-steps">
          <thead><tr>{[tx("ขั้นตอน", "Step"), tx("ช้า", "Late"), tx("ติดปัญหา", "Stuck"), tx("ไม่มีคนรับ", "No one to take it"), tx("รอรับ", "Waiting"), tx("กำลังทำ", "In progress"), tx("รอนานสุด", "Longest wait")].map((h) => <th key={h} scope="col">{h}</th>)}</tr></thead>
          <tbody>
            {steps.map((s) => (
              <tr key={s.key}>
                <th scope="row" className="wrap">{stepName(s.key)}{defined.some((d) => d.key === s.key && d.recheck_of) && <span className="cl-page-sub block">{second}</span>}</th>
                {count(s.late, true)}{count(s.problem, true)}{count(s.triage, true)}{count(s.queued)}{count(s.taken)}
                <td>{s.oldest_at ? ago(s.oldest_at) : "-"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
