import { useMutation, type UseQueryResult } from "@tanstack/react-query";
import { useId, useRef, useState, type FormEvent } from "react";
import { useAuthSession } from "../../components/AuthGate";
import { HttpError } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import {
  REFERENCE_PATTERN, serverRefused, startCase, workflowErrorText,
  type StartCaseInput, type StartedCase, type StartOptions,
} from "../../lib/workflow";

/** `site` is the name of the branch the case is for, empty without branches. */
type OnStarted = (started: StartedCase, input: StartCaseInput, site: string) => void;
const pauseRefusal = (error: unknown) => error instanceof HttpError && error.code === "workflow_paused";

export function MyWorkStart({ options, onClose, onStarted }: { options: UseQueryResult<StartOptions>; onClose: () => void; onStarted: OnStarted }) {
  const th = useI18n().locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const title = useId();
  return (
    <section className="cl-card grid gap-3" aria-labelledby={title} data-testid="start-case">
      <h2 id={title} className="m-0 text-lg font-bold">{tx("เริ่มเคส", "Start a case")}</h2>
      {options.data ? (
        <StartForm options={options.data} onStarted={onStarted} onPaused={options.refetch} checkFailed={options.isError} />
      ) : options.isError ? (
          <div className="cl-row" role="alert">
            <span>{workflowErrorText(options.error, th)}</span>
            <button type="button" className="cl-btn" onClick={() => void options.refetch()}>{tx("ลองใหม่", "Try again")}</button>
          </div>
        ) : <p role="status" className="m-0">{tx("ตอนนี้ไม่มีขั้นตอนงานให้เริ่ม", "There is no workflow to start right now.")}</p>}
      <button type="button" className="cl-btn w-full! justify-center!" onClick={onClose}>{tx("ปิด", "Close")}</button>
    </section>
  );
}

function StartForm({ options, onStarted, onPaused, checkFailed }: {
  options: StartOptions; onStarted: OnStarted; onPaused: () => Promise<unknown>; checkFailed: boolean;
}) {
  const { locale } = useI18n();
  const th = locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const { session } = useAuthSession();
  const ids = useId();
  const { workflows, sites } = options;
  const [eventKey] = useState(() => crypto.randomUUID()); // one per opened form, so a repeat starts one case
  const [key, setKey] = useState(() => workflows.length === 1 ? workflows[0].key : "");
  const [site, setSite] = useState(() => sites.length === 1 ? sites[0].site_code
    : sites.find((s) => s.site_code === session?.operating_site)?.site_code ?? "");
  const [facts, setFacts] = useState<Record<string, boolean>>({});
  const [reference, setReference] = useState("");
  const [checked, setChecked] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  const sending = useRef(false);
  const [retry, setRetry] = useState<StartCaseInput>();
  const start = useMutation({
    networkMode: "always",
    mutationFn: (input: StartCaseInput) => startCase(input),
    onSuccess: (started, input) => onStarted(started, input, sites.find((s) => s.site_code === input.site_code)?.name ?? ""),
    onError: async (error, input) => {
      if (pauseRefusal(error)) await onPaused();
      // A later refusal can precede the server's lookup of the original case.
      else if (!serverRefused(error) || (error instanceof HttpError && error.status === 408)) setRetry(input);
    },
    onSettled: () => { sending.current = false; },
  });
  // Without a clear answer the case may exist, so only the same values may be sent again under this key.
  const locked = start.isPending || !!retry;
  const uncertain = retry && <p role="alert" className="cl-auth-alert m-0 text-[length:var(--fs-body)]!">
    {pauseRefusal(start.error) && checkFailed && tx("ขั้นตอนงานนี้หยุดชั่วคราว ", "This workflow was paused. ")}
    {tx("ยังไม่ได้รับการยืนยันจากเซิร์ฟเวอร์ เคสนี้อาจเปิดแล้ว ตรวจดูใน “เคสที่เปิดอยู่” และสอบถามหัวหน้าเวรก่อนเริ่มซ้ำหรือทำด้วยวิธีเดิม",
      "The server has not confirmed this. The case may already be open. Check Open cases and ask your supervisor before retrying or starting manually.")}
  </p>;
  const paused = options.paused.some(w => w.key === key);
  if (!workflows.length && !options.paused.length) return <>{uncertain}<p role="status" className="m-0">
    {tx("ตอนนี้ไม่มีขั้นตอนงานให้เริ่ม", "There is no workflow to start right now.")}</p></>;
  if (paused || !workflows.length) return <>{uncertain}<p className="m-0">{tx(
    "เปิดหน้านี้ไว้เพื่อใช้ข้อมูลเดิมเมื่อเริ่มเคสได้อีกครั้ง",
    "Keep this form open to reuse your answers when the workflow resumes.")}</p></>;

  const workflow = workflows.find((w) => w.key === key);
  if ((key && !workflow) || (site && !sites.some(s => s.site_code === site))) return <>{uncertain}<p role="alert" className="m-0">{tx(
    "ขั้นตอนงานหรือสาขานี้ไม่พร้อมใช้งานแล้ว ปิดแบบฟอร์มแล้วตรวจสอบกับหัวหน้าเวร",
    "This workflow or branch is no longer available. Close the form and check with your supervisor.")}</p></>;
  const trimmed = reference.trim().toUpperCase(); // as the server saves it
  const errors = {
    workflow: workflow ? "" : tx("เลือกขั้นตอนงาน", "Choose a workflow."),
    site: site || !sites.length ? "" : tx("เลือกสาขา", "Choose a site."),
    reference: REFERENCE_PATTERN.test(trimmed) ? "" : trimmed
      ? workflowErrorText({ code: "invalid_reference" }, th)
      : tx("ใส่เลขรับผู้ป่วย (AN)", "Enter the admission number (AN)."),
  };
  const missing = workflow?.facts.filter((f) => facts[f.key] === undefined) ?? [];
  const valid = !Object.values(errors).some(Boolean) && !missing.length;

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (sending.current || checkFailed) return;
    setChecked(true);
    if (!valid || !workflow) {
      requestAnimationFrame(() => form.current?.querySelector<HTMLElement>("[aria-invalid=true], [data-missing] input")?.focus());
      return;
    }
    sending.current = true;
    start.mutate(retry ?? {
      key: workflow.key, reference: trimmed, site_code: site || null, event_key: eventKey,
      facts: Object.fromEntries(workflow.facts.map((f) => [f.key, facts[f.key]])),
    });
  };
  const error = (field: keyof typeof errors) => checked && errors[field]
    ? <p id={`${ids}-${field}-error`} role="alert" className="m-0 text-[var(--danger)]">{errors[field]}</p> : null;
  const invalid = (field: keyof typeof errors) => checked && errors[field]
    ? { "aria-invalid": true, "aria-describedby": `${ids}-${field}-error` } : {};

  return (
    <form ref={form} className="grid gap-3" noValidate autoComplete="off" onSubmit={submit}>
      <div className="grid gap-1">
        <label htmlFor={`${ids}-reference`} className="cl-auth-label">{tx("เลขรับผู้ป่วย (AN)", "Admission number (AN)")}</label>
        {/* A handheld scanner types like a keyboard and presses Enter; unanswered questions below still stop the send. */}
        {/* No hint makes a Thai iPhone open Latin keys (iOS 27.0: url, email and even a password field open the keyboard used last), but after one
            tap on the globe the Latin one comes back each time. "url" adds / beside the letters, with digits and - one tap away; "numeric" and
            "tel" have no letters. A hint blocks nothing: every character the rule allows can be typed, pasted or scanned. */}
        <input id={`${ids}-reference`} autoFocus inputMode="url" className="cl-input w-full min-w-0! tabular-nums" value={reference} readOnly={locked}
          autoComplete="off" autoCorrect="off" autoCapitalize="characters" spellCheck={false} maxLength={40} enterKeyHint="done"
          {...invalid("reference")} onChange={(e) => setReference(e.target.value)} />
        <p className="cl-page-sub m-0!">{tx("พิมพ์ หรือใช้เครื่องสแกนบาร์โค้ด ห้ามใส่ชื่อผู้ป่วย", "Type it or use a barcode scanner. Never enter a name.")}</p>
        {error("reference")}
      </div>
      {workflows.length > 1 || !key ? (
        <div className="grid gap-1">
          <label htmlFor={`${ids}-workflow`} className="cl-auth-label">{tx("ขั้นตอนงาน", "Workflow")}</label>
          <select id={`${ids}-workflow`} className="cl-select min-h-[44px] w-full" value={key} disabled={locked} {...invalid("workflow")}
            onChange={(e) => { setKey(e.target.value); setFacts({}); }}>
            <option value="">{tx("เลือก", "Choose")}</option>
            {workflows.map((w) => <option key={w.key} value={w.key}>{th ? w.name_th : w.name_en}</option>)}
          </select>
          {error("workflow")}
        </div>
      ) : workflow && <p className="m-0">{tx("ขั้นตอนงาน", "Workflow")}: <strong>{th ? workflow.name_th : workflow.name_en}</strong></p>}
      {sites.length === 1 && site && <p className="m-0">{tx("สาขา", "Branch")}: <strong>{sites[0].name}</strong></p>}
      {(sites.length > 1 || (sites.length === 1 && !site)) && (
        <div className="grid gap-1">
          <label htmlFor={`${ids}-site`} className="cl-auth-label">{tx("สาขา", "Site")}</label>
          <select id={`${ids}-site`} className="cl-select min-h-[44px] w-full" value={site} disabled={locked} {...invalid("site")}
            onChange={(e) => setSite(e.target.value)}>
            <option value="">{tx("เลือก", "Choose")}</option>
            {sites.map((s) => <option key={s.site_code} value={s.site_code}>{s.name}</option>)}
          </select>
          {error("site")}
        </div>
      )}
      {workflow?.facts.map((fact) => (
        <fieldset key={fact.key} className="m-0 border-0 p-0" disabled={locked} data-missing={checked && facts[fact.key] === undefined ? true : undefined}>
          <legend className="cl-auth-label p-0">{th ? fact.name_th : fact.name_en}</legend>
          <div className="mt-1 flex gap-2">
            {[true, false].map((value) => (
              <label key={String(value)} className="cl-btn flex-1 justify-center!">
                <input type="radio" name={`${ids}-${fact.key}`} checked={facts[fact.key] === value}
                  onChange={() => setFacts((prior) => ({ ...prior, [fact.key]: value }))} />
                {value ? tx("ใช่", "Yes") : tx("ไม่ใช่", "No")}
              </label>
            ))}
          </div>
          {checked && facts[fact.key] === undefined && <p role="alert" className="m-0 text-[var(--danger)]">{tx("เลือกใช่หรือไม่ใช่", "Choose yes or no.")}</p>}
        </fieldset>
      ))}
      {uncertain || (start.isError && <p role="alert" className="cl-auth-alert m-0 text-[length:var(--fs-body)]!">
        {pauseRefusal(start.error) && !checkFailed
          ? tx("เปิดใช้งานต่อแล้ว ตรวจสอบข้อมูลแล้วกดเริ่มเคสอีกครั้ง", "The workflow is available again. Check your answers and try again.")
          : workflowErrorText(start.error, th)}
      </p>)}
      <button type="submit" disabled={checkFailed} aria-disabled={checkFailed || start.isPending} className="cl-btn cl-btn-primary min-h-[52px]! w-full! justify-center!">
        {start.isPending ? tx("กำลังเริ่ม…", "Starting…") : tx("เริ่มเคส", "Start case")}
      </button>
    </form>
  );
}
