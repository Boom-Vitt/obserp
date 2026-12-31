import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useId, useState } from "react";
import { useI18n } from "../../lib/i18n";
import { duration, fetchWorkflowMetrics, workflowErrorText, type WorkflowStep } from "../../lib/workflow";

const day = (offset: number) => new Date(Date.now() + offset * 86_400_000).toLocaleDateString("en-CA", { timeZone: "Asia/Bangkok" });

export function SetupMeasure({ workflow, scope, steps, stepName }: {
  workflow: string; scope: string; steps: WorkflowStep[]; stepName: (key: string) => string;
}) {
  const th = useI18n().locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const ids = useId();
  const [from, setFrom] = useState(() => day(-29));
  const [to, setTo] = useState(() => day(0));
  const valid = !!from && !!to && from <= to;
  const metrics = useQuery({
    queryKey: ["workflow", "metrics", scope, workflow, from, to], queryFn: ({ signal }) => fetchWorkflowMetrics(workflow, from, to, signal),
    enabled: valid, networkMode: "always", retry: false, staleTime: 60_000, placeholderData: keepPreviousData,
  });
  const data = valid && !metrics.isError ? metrics.data : undefined;
  const none = tx("ยังไม่ได้วัด", "Not measured yet");
  const time = (m: number) => (m < 1 ? tx("ไม่ถึง 1 นาที", "under 1 min") : duration(Math.round(m), th));
  // Steps the answer leaves out were not measured either, and are listed as such.
  const rows = data && [...data.steps, ...steps.filter((s) => s.block === "task" && !data.steps.some((m) => m.key === s.key))
    .map((s) => ({ key: s.key, samples: 0, wait_minutes_median: null, touch_minutes_median: null, returned: 0, late: 0 }))];
  // One scale for both time columns, so their bars can be compared.
  const longest = Math.max(1, ...(data?.steps ?? []).flatMap((s) => (s.samples ? [s.wait_minutes_median ?? 0, s.touch_minutes_median ?? 0] : [])));
  const cell = (m: number | null) => (
    <td>
      {m === null ? <span className="cl-page-sub">{none}</span> : <>
        {time(m)}<div className="wfs-track" aria-hidden="true"><span style={{ left: 0, width: `${(m / longest) * 100}%` }} /></div>
      </>}
    </td>
  );

  return (
    <div className="grid gap-3">
      <div className="cl-row items-end!">
        {([["from", tx("ตั้งแต่วันที่", "From"), from, setFrom], ["to", tx("ถึงวันที่", "To"), to, setTo]] as const).map(([key, label, value, set]) => (
          <div key={key} className="grid gap-1">
            <label htmlFor={`${ids}-${key}`}>{label}</label>
            <input id={`${ids}-${key}`} type="date" className="cl-input" value={value} max={day(0)} aria-invalid={!valid || undefined}
              aria-describedby={valid ? undefined : `${ids}-dates`} data-testid={`measure-${key}`} onChange={(e) => set(e.target.value)} />
          </div>
        ))}
      </div>
      {!valid && <p id={`${ids}-dates`} role="alert" className="m-0 text-[var(--danger)]">{tx("เลือกวันเริ่มและวันสิ้นสุดให้ถูกลำดับ", "Choose a start date that is not after the end date.")}</p>}
      {valid && metrics.isError ? (
        <div className="cl-card cl-row" role="alert" data-testid="measure-failed">
          <span>{tx("โหลดผลการวัดไม่ได้", "Could not load the measurements.")} {workflowErrorText(metrics.error, th)}</span>
          <button type="button" className="cl-btn" onClick={() => void metrics.refetch()}>{tx("ลองใหม่", "Try again")}</button>
        </div>
      ) : valid && !data ? <p role="status" className="cl-page-sub">{tx("กำลังโหลด…", "Loading…")}</p> : data && rows && (
        <div className="cl-card grid gap-3" aria-busy={metrics.isPlaceholderData}>
          <p className="m-0" data-testid="measure-cases">{data.cases_done < 1 ? tx("ยังไม่มีเคสที่จบในช่วงนี้", "No case finished in these dates.") : <>
            {tx(`จบแล้ว ${data.cases_done} เคส ครึ่งหนึ่งใช้เวลาไม่เกิน `, `Finished cases: ${data.cases_done}. Half took no longer than `)}
            <strong>{data.case_minutes_median === null ? none : time(data.case_minutes_median)}</strong>
          </>}</p>
          {data.cases_cancelled > 0 && <p className="m-0" data-testid="measure-cancelled">
            {tx(`ยกเลิก ${data.cases_cancelled} เคส ไม่นับรวมในเวลาด้านล่าง`, `Cancelled cases: ${data.cases_cancelled}. They are not in the times below.`)}
          </p>}
          <div className="overflow-x-auto" tabIndex={0} role="region" aria-label={tx("เวลาแต่ละขั้นตอน", "Time by step")}>
            <table className="cl-table wfs-measure" data-testid="measure-steps">
              <caption className="cl-page-sub">{tx("เวลาเป็นค่ากลางต่องานหนึ่งชิ้น สองคอลัมน์ใช้สเกลเดียวกัน", "Times are the middle value for one piece of work. Both time columns share one scale.")}</caption>
              <thead><tr>{[tx("ขั้นตอน", "Step"), tx("เวลารอคนรับ", "Waiting to be taken"), tx("เวลาลงมือทำ", "Doing the work"), tx("ถูกส่งกลับ", "Sent back"), tx("ช้า", "Late"), tx("จำนวนที่วัด", "Samples")].map((h) => <th key={h} scope="col">{h}</th>)}</tr></thead>
              <tbody>
                {rows.map((s) => (
                  <tr key={s.key} data-testid={`measure-${s.key}`}>
                    <th scope="row" className="wrap">{stepName(s.key)}</th>
                    {s.samples < 1 ? <td colSpan={5} className="cl-page-sub">{none}</td> : <>
                      {cell(s.wait_minutes_median)}{cell(s.touch_minutes_median)}
                      <td className="tabular-nums">{s.returned}</td><td className="tabular-nums">{s.late}</td><td className="tabular-nums">{s.samples}</td>
                    </>}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}
      <p className="m-0" data-testid="no-savings">{tx("เวลาที่ประหยัดได้จะแสดงหลังจากจับเวลาวิธีเดิมที่หน้างานแล้วเท่านั้น", "Time saved appears only after the old way has been timed on site.")}</p>
    </div>
  );
}
