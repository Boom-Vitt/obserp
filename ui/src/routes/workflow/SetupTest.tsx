import { AlertTriangle, CheckCircle2 } from "lucide-react";
import { useI18n } from "../../lib/i18n";
import { duration, workflowErrorText, type WorkflowDefinition, type WorkflowTestRun } from "../../lib/workflow";
import { nameOf } from "./SetupModel";

const STATES: Record<string, [th: string, en: string]> = {
  queued: ["เริ่มแล้ว รอคนรับ", "Started, waiting to be taken"],
  taken: ["กำลังทำ", "In progress"],
  done: ["เสร็จ", "Finished"],
  skipped: ["ไม่ต้องทำ", "Not needed"],
  cancelled: ["ยกเลิก", "Cancelled"],
  late: ["เกินเวลา", "Late"],
};

export function SetupTest({ definition, result, error, running, canRun, dirty, tested, stepName, roleName, onRun }: {
  definition: WorkflowDefinition;
  result?: { ok: boolean; runs: WorkflowTestRun[] };
  error: unknown;
  running: boolean;
  canRun: boolean;
  dirty: boolean;
  tested: boolean;
  stepName: (key: string) => string;
  roleName: (key: string | null) => string;
  onRun: () => void;
}) {
  const th = useI18n().locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  return (
    <div className="grid gap-3">
      <div className="wfs-bar">
        <p className="m-0" data-testid="nothing-sent">{tx("ทดสอบด้วยเคสสมมติทุกแบบ ไม่มีการส่งอะไรถึงใคร และลบเคสทดสอบทิ้งทันที", "The test runs a made-up case for every combination. Nothing is sent to anyone, and the test cases are removed at once.")}</p>
        {canRun && (
          <button type="button" className="cl-btn cl-btn-primary" disabled={dirty || running} data-testid="run-test" onClick={onRun}>
            {running ? tx("กำลังทดสอบ…", "Testing…") : tx("ทดสอบรุ่นนี้", "Test this version")}
          </button>
        )}
      </div>
      {definition.steps.some((s) => s.recheck_of) && <p className="m-0" data-testid="test-recheck">{tx("การทดสอบถือว่ามีคนที่สองมาตรวจซ้ำเสมอ ใช้งานจริงถ้าไม่มี งานจะไปที่เจ้าของและผู้ดูแลระบบ", "The test assumes a second person is there for each recheck. In real use, without one, the work goes to the owner and admins.")}</p>}
      {dirty && <p role="status" className="m-0" data-testid="save-first">{tx("บันทึกร่างก่อน แล้วค่อยทดสอบ", "Save the draft first, then test it.")}</p>}
      {!dirty && !!error && <p role="alert" className="cl-auth-alert m-0">{workflowErrorText(error, th)}</p>}
      {!dirty && result && !running ? (
        <>
          <p role="status" className="m-0 font-bold" data-testid="test-result">{result.ok
            ? tx("ผ่าน ทุกแบบทำจนจบเคส", "Passed. Every combination reached the end.")
            : tx("ไม่ผ่าน มีบางแบบที่ไปไม่ถึงจบเคส", "Failed. At least one combination did not reach the end.")}</p>
          {result.runs.map((run, i) => <Run key={i} run={run} definition={definition} stepName={stepName} roleName={roleName} />)}
        </>
      ) : !dirty && !running && !error && <p className="cl-card m-0" role="status" data-testid="test-empty">{tested
        ? tx("รุ่นนี้ทดสอบผ่านแล้ว ทดสอบอีกครั้งเพื่อดูลำดับเวลา", "This version has passed its test. Test it again to see the timeline.")
        : tx("รุ่นนี้ยังไม่ได้ทดสอบ", "This version has not been tested yet.")}</p>}
    </div>
  );
}

function Run({ run, definition: { facts, steps }, stepName, roleName }: {
  run: WorkflowTestRun; definition: WorkflowDefinition; stepName: (key: string) => string; roleName: (key: string | null) => string;
}) {
  const th = useI18n().locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const given = Object.entries(run.facts).map(([key, yes]) => {
    const fact = facts.find((f) => f.key === key);
    return `${fact ? nameOf(fact, th) : key}: ${yes ? tx("ใช่", "Yes") : tx("ไม่ใช่", "No")}`;
  });
  const end = Math.max(1, ...run.timeline.map((r) => Math.max(r.at_minute, r.due_minute ?? 0)));
  return (
    <section className="cl-card grid gap-3" data-testid="test-run">
      <div className="cl-row justify-between">
        <h2 className="m-0 text-lg font-bold">{given.join(", ") || tx("ทุกเคส", "Every case")}</h2>
        <span className="cl-row gap-1!">{run.finished
          ? <><CheckCircle2 size={16} aria-hidden className="text-[var(--ok)]" />{tx("ทำจนจบเคส", "Reached the end")}</>
          : <><AlertTriangle size={16} aria-hidden className="text-[var(--danger)]" /><strong>{tx("ไปไม่ถึงจบเคส", "Did not reach the end")}</strong></>}</span>
      </div>
      <ol className="wfs-timeline" data-testid="timeline">
        {run.timeline.map((row, i) => {
          const skipped = row.state === "skipped", late = row.state === "late";
          const state = STATES[row.state] ?? ["เริ่มแล้ว", "Started"];
          return (
            <li key={i} data-state={row.state}>
              <div>
                <strong>{stepName(row.step)}</strong>
                {!skipped && row.role && <span className="cl-page-sub m-0!"> {roleName(row.role)}</span>}
                {!skipped && steps.some((s) => s.key === row.step && s.recheck_of) && <p className="m-0">{tx("ตรวจซ้ำโดยคนที่สอง", "Recheck by a second person")}</p>}
              </div>
              {skipped ? <p className="cl-page-sub m-0!">{state[th ? 0 : 1]}</p> : (
                <div>
                  <p className="m-0 flex flex-wrap justify-between gap-x-4">
                    <span>
                      {row.at_minute === 0 ? tx("เริ่มทันที", "Starts at once") : tx(`เริ่มที่ ${duration(row.at_minute, th)}`, `Starts at ${duration(row.at_minute, th)}`)}
                      {row.due_minute !== null && tx(` ช้าที่ ${duration(row.due_minute, th)}`, `, late at ${duration(row.due_minute, th)}`)}
                    </span>{" "}
                    {late ? <strong className="text-[var(--danger)]"><AlertTriangle size={14} aria-hidden className="inline" /> {state[th ? 0 : 1]}</strong> : <span>{state[th ? 0 : 1]}</span>}
                  </p>
                  {/* The same times as a picture: from when a step starts to when it is late. */}
                  <div className="wfs-track" aria-hidden="true">
                    <span style={{ left: `${(row.at_minute / end) * 100}%`, width: `${((Math.max(row.at_minute, row.due_minute ?? 0) - row.at_minute) / end) * 100}%` }} />
                  </div>
                </div>
              )}
            </li>
          );
        })}
      </ol>
      <p className="cl-page-sub m-0!">{tx(`เวลานับจากตอนเปิดเคส แถบคือเวลาที่ให้ทำแต่ละขั้น เต็มแถวคือ ${duration(end, th)}`, `Times count from when the case opens. Each bar is the time allowed for a step; a full row is ${duration(end, th)}.`)}</p>
    </section>
  );
}
