import { AlertTriangle, ArrowLeft, Lock, Play, Plus, RotateCcw, Trash2, UserCheck } from "lucide-react";
import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { groupAccessRoles, type AccessRole } from "../../lib/access-roles";
import { useI18n } from "../../lib/i18n";
import type { WorkflowDefinition, WorkflowDraft, WorkflowStep } from "../../lib/workflow";
import { SetupCanvas } from "./SetupCanvas";
import { addRecheck, asBlock, before, canFollow, canRecheck, conditionText, insert, keepReason, link, loosens, nameOf, newKey, newStep, OPEN_ROLES, patchStep, problemText, recheckOf, remove, unsafeReturns } from "./SetupModel";

const SKILLS = {
  insurer_letter: ["อ่านจดหมายประกัน", "Read the insurer's letter"],
  bill_check: ["ตรวจบิล", "Check the bill"],
} as const;

export function SetupDesign({ definition, problems, canEdit, busy, dirty, saving, roles, rolesKnown, roleName, onChange, onSave, onDiscard, onRun }: {
  definition: WorkflowDefinition;
  problems: WorkflowDraft["problems"];
  canEdit: boolean;
  busy: boolean;
  dirty: boolean;
  saving: boolean;
  roles: AccessRole[];
  rolesKnown: boolean;
  roleName: (key: string | null) => string;
  onChange: (steps: WorkflowStep[]) => void;
  onRun: () => void;
  onSave: () => void;
  onDiscard: () => void;
}) {
  const th = useI18n().locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const { steps, facts } = definition;
  const [selected, setSelected] = useState<string | null>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const rows = useRef(new Map<string, HTMLButtonElement>());
  const ids = useId();
  const open = steps.find((s) => s.key === selected);
  const editable = canEdit && !busy;

  // The settings take the focus when a step is opened, from the picture or from the list.
  useEffect(() => { if (selected) heading.current?.focus(); }, [selected]);
  const close = () => {
    const row = selected ? rows.current.get(selected) : null;
    setSelected(null);
    row?.focus();
  };
  const add = (from: string | null, to: string | null) => {
    const step = newStep();
    onChange(insert(steps, step, from, to));
    setSelected(step.key);
  };
  const problemsOf = (key: string) => {
    const codes = problems.filter((p) => p.step === key && (!dirty || p.code !== "after_release")).map((p) => p.code);
    if (dirty && steps.find((s) => s.key === key)?.block === "task" && before(steps, key).has("release")) codes.push("after_release");
    return codes.map((code) => problemText(code, th));
  };
  const general = problems.filter((p) => !p.step || !steps.some((s) => s.key === p.step));
  const last = steps.at(-1)?.key ?? null;

  return (
    <div className="grid gap-3">
      <div className="wfs-bar">
        <p className="m-0">{canEdit ? <>
          <span className="wfs-wide">{tx("กดกล่องเพื่อตั้งค่า กด + เพื่อแทรกขั้นตอน ลากจุดด้านขวาของกล่องเพื่อเชื่อม", "Click a box to set it up, press + to add a step in between, drag the dot on a box to connect it.")}</span>
          <span className="wfs-narrow">{tx("กดชื่อขั้นตอนเพื่อตั้งค่า", "Press a step's name to set it up.")}</span>
        </> : tx("คุณดูได้อย่างเดียว", "You can look but not change anything.")}</p>
        {canEdit && (
          <div className="cl-row">
            <button type="button" className="cl-btn cl-btn-primary" disabled={busy || dirty} data-testid="diagram-run-test"
              title={dirty ? tx("บันทึกร่างก่อนทดสอบ", "Save changes before testing") : tx("ทดสอบด้วยเคสสมมติ ไม่ส่งงานจริง", "Run simulated cases without sending work")} onClick={onRun}>
              <Play size={16} aria-hidden />{tx("รันทดสอบ", "Run test")}
            </button>
            <button type="button" className="cl-btn" disabled={busy} data-testid="add-step" onClick={() => add(selected ?? last, null)}>
              <Plus size={16} aria-hidden />{tx("เพิ่มขั้นตอน", "Add a step")}
            </button>
          </div>
        )}
      </div>
      {general.length > 0 && <Problems texts={general.map((p) => problemText(p.code, th))} testId="problems-general" />}

      <div className="wfs-design" data-open={!!open || undefined}>
        <SetupCanvas steps={steps} facts={facts} selected={selected} editable={editable} bad={(key) => problemsOf(key).length > 0} roleName={roleName}
          onSelect={(key) => { if (key === selected) heading.current?.focus(); else setSelected(key); }}
          onInsert={add} onConnect={(from, to) => onChange(link(steps, from, to, true))} />
        {open && (
          <section className="cl-card wfs-settings" aria-labelledby={`${ids}-settings`} data-testid="step-settings">
            <button type="button" className="cl-btn justify-self-start" data-testid="close-settings" onClick={close}><ArrowLeft size={16} aria-hidden />{tx("กลับไปรายการขั้นตอน", "Back to the step list")}</button>
            <h2 ref={heading} id={`${ids}-settings`} tabIndex={-1} className="m-0 text-lg font-bold [overflow-wrap:anywhere]">{nameOf(open, th)}</h2>
            {problemsOf(open.key).length > 0 && <Problems texts={problemsOf(open.key)} testId="problems-open" />}
            <Settings key={open.key} step={open} steps={steps} facts={facts} roles={roles} rolesKnown={rolesKnown} roleName={roleName} disabled={!editable} onChange={onChange} onOpen={setSelected}
              onRemove={() => { onChange(remove(steps, open.key)); setSelected(null); }} />
          </section>
        )}
        <section className="cl-card wfs-list" aria-labelledby={`${ids}-list`}>
          <h2 id={`${ids}-list`} className="m-0 text-lg font-bold">{tx("รายการขั้นตอน", "Step list")}</h2>
          {steps.length ? (
            <ul className="m-0 list-none p-0" data-testid="step-list">
              {steps.map((step) => {
                const wrong = problemsOf(step.key);
                const condition = conditionText(step, facts, th);
                const by = step.assignee === "expense_manager" ? tx("หัวหน้าของผู้เบิก", "The claimant's manager") : roleName(step.role) || tx("ยังไม่เลือกว่าใครทำ", "No one chosen yet");
                return (
                  <li key={step.key} className="wfs-item" data-selected={selected === step.key || undefined} data-testid={`row-${step.key}`}>
                    <button type="button" className="wfs-name" aria-pressed={selected === step.key} data-testid={`open-${step.key}`}
                      ref={(el) => { if (el) rows.current.set(step.key, el); else rows.current.delete(step.key); }}
                      onClick={() => setSelected(step.key)}>{nameOf(step, th)}</button>
                    {step.locked && <span className="cl-badge"><Lock size={14} aria-hidden />{tx("ล็อก", "Locked")}</span>}
                    {step.recheck_of && <span className="cl-badge whitespace-normal!"><UserCheck size={14} aria-hidden />{tx("ตรวจซ้ำโดยคนที่สอง", "Recheck by a second person")}</span>}
                    <p>
                      {by}{step.block === "notify" ? tx(" ได้รับแจ้ง ไม่ต้องกดอะไร", " is told. Nothing to press.") : <>
                        {step.minutes ? tx(` ภายใน ${step.minutes} นาที`, `, within ${step.minutes} min.`) : tx(" ยังไม่กำหนดเวลา", ", no time set.")}
                        {step.escalate_role && tx(` ช้าแล้วเตือน${roleName(step.escalate_role)}`, ` If late, alerts ${roleName(step.escalate_role)}.`)}
                      </>}
                    </p>
                    <p>
                      {step.after.length ? `${tx("เริ่มหลัง: ", "Starts after: ")}${step.after.map((a) => { const s = steps.find((x) => x.key === a); return s ? nameOf(s, th) : tx("ขั้นตอนที่ลบแล้ว", "a removed step"); }).join(", ")}` : tx("เริ่มทันทีที่เปิดเคส", "Starts when the case opens")}
                      {condition && <strong> {condition}</strong>}
                    </p>
                    {step.recheck_of && <p>{checkedText(steps, step, th)}</p>}
                    {step.outcomes.filter((o) => o.goto).map((o) => {
                      const target = steps.find((s) => s.key === o.goto);
                      return <p key={o.key}><RotateCcw size={14} aria-hidden /> {tx(`ถ้า "${nameOf(o, th)}" กลับไปที่: `, `If "${nameOf(o, th)}", back to: `)}{target ? nameOf(target, th) : tx("ขั้นตอนที่ลบแล้ว", "a removed step")}</p>;
                    })}
                    {wrong.length > 0 && <Problems texts={wrong} testId={`problems-${step.key}`} />}
                  </li>
                );
              })}
            </ul>
          ) : <p role="status" className="m-0 mt-2">{tx("ยังไม่มีขั้นตอน กดเพิ่มขั้นตอนเพื่อเริ่ม", "There are no steps yet. Add a step to begin.")}</p>}
        </section>
      </div>
      {dirty && (
        <div className="wfs-save">
          <p role="status" className="m-0" data-testid="unsaved">{tx("มีการแก้ไขที่ยังไม่บันทึก ระบบจะตรวจปัญหาเมื่อบันทึก", "You have unsaved changes. Problems are checked when you save.")}</p>
          <div className="cl-row">
            <button type="button" className="cl-btn" disabled={busy} data-testid="discard" onClick={onDiscard}>{tx("ทิ้งการแก้ไข", "Discard changes")}</button>
            <button type="button" className="cl-btn cl-btn-primary" disabled={busy} data-testid="save-draft" onClick={onSave}>
              {saving ? tx("กำลังบันทึก…", "Saving…") : tx("บันทึกร่าง", "Save draft")}
            </button>
          </div>
        </div>
      )}
    </div>
  );
}

const checkedText = (steps: WorkflowStep[], step: WorkflowStep, th: boolean) => {
  const checked = steps.find((s) => s.key === step.recheck_of);
  return `${th ? "คนที่สองตรวจ: " : "A second person checks: "}${checked ? nameOf(checked, th) : th ? "ขั้นตอนที่ลบแล้ว" : "a removed step"}`;
};

function Problems({ texts, testId }: { texts: string[]; testId: string }) {
  return (
    <ul className="wfs-problems" data-testid={testId}>
      {texts.map((text, i) => <li key={i}><AlertTriangle size={16} aria-hidden /><span>{text}</span></li>)}
    </ul>
  );
}

function Settings({ step, steps, facts, roles, rolesKnown, roleName, disabled, onChange, onOpen, onRemove }: {
  step: WorkflowStep;
  steps: WorkflowStep[];
  facts: WorkflowDefinition["facts"];
  roles: AccessRole[];
  rolesKnown: boolean;
  roleName: (key: string | null) => string;
  disabled: boolean;
  onChange: (steps: WorkflowStep[]) => void;
  onOpen: (key: string) => void;
  onRemove: () => void;
}) {
  const th = useI18n().locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const ids = useId();
  const set = (patch: Partial<WorkflowStep>) => onChange(patchStep(steps, step.key, patch));
  const task = step.block === "task";
  const recheck = recheckOf(steps, step.key);
  const addCheck = () => {
    const next = addRecheck(steps, step.key);
    onChange(next);
    onOpen(recheckOf(next, step.key)!.key);
  };
  const earlier = before(steps, step.key);
  unsafeReturns(steps, step.key).forEach((key) => earlier.delete(key));
  const keep = keepReason(steps, step, th);
  const returns = steps.some((s) => s.outcomes.some((o) => o.goto === step.key));
  const others = steps.filter((s) => s.key !== step.key && (step.after.includes(s.key) || canFollow(steps, s.key, step.key)));

  const field = (id: string, label: string, control: (props: { id: string; className: string }) => ReactNode) => (
    <div className="grid gap-1">
      <label htmlFor={`${ids}-${id}`}>{label}</label>
      {control({ id: `${ids}-${id}`, className: "cl-input w-full min-w-0!" })}
    </div>
  );
  const roleChoice = (id: "role" | "escalate_role", label: string) => field(id, label, (p) => (
    <select {...p} value={step[id] ?? ""} data-testid={`set-${id}`} onChange={(e) => set({ [id]: e.target.value || null })}>
      <option value="">{tx("เลือก", "Choose")}</option>
      {step[id] && !roles.some((r) => r.key === step[id]) && <option value={step[id]}>{roleName(step[id])}</option>}
      {groupAccessRoles(roles.filter((r) => !OPEN_ROLES.includes(r.key))).map((g) => (
        <optgroup key={g.en} label={th ? g.th : g.en}>{g.items.map((r) => <option key={r.key} value={r.key}>{th ? r.th : r.en}</option>)}</optgroup>
      ))}
    </select>
  ));
  const setOutcome = (key: string, patch: Partial<WorkflowStep["outcomes"][number]>) =>
    set({ outcomes: step.outcomes.map((o) => (o.key === key ? { ...o, ...patch } : o)) });
  const sendBack = (key: string, goto: string) => {
    const outcomes = step.outcomes.map(({ goto: _old, ...o }) => {
      const to = o.key === key ? goto : _old;
      return to ? { ...o, goto: to } : o;
    });
    const next = patchStep(steps, step.key, { outcomes });
    // Work that can come back needs a limit, or it could go round for ever. Three is the built-in workflow's limit.
    onChange(goto ? next.map((s) => (s.key === goto && s.max_rounds === null ? { ...s, max_rounds: 3 } : s)) : next);
  };
  const whole = (text: string) => (/^[1-9]\d{0,5}$/.test(text) ? Number(text) : null);

  return (
    <fieldset className="wfs-form" disabled={disabled}>
      {step.locked && (
        <p className="wfs-lock" data-testid="locked-note"><Lock size={16} aria-hidden /><span>{tx("ล็อกไว้: ลบไม่ได้ และเปลี่ยนเงื่อนไข ผลลัพธ์ หรือขั้นตอนที่ล็อกก่อนหน้าไม่ได้ เพราะเกี่ยวกับเงินหรือการยืนยันโดยคน", "Locked: it cannot be removed, and its condition, results and the locked steps before it stay as they are, because it involves money or a person's confirmation.")}</span></p>
      )}
      {step.recheck_of && (
        <p className="wfs-lock" data-testid="recheck-note"><UserCheck size={16} aria-hidden /><span><strong>{checkedText(steps, step, th)}.</strong>{" "}
          {tx("คนที่ทำขั้นนั้นเสร็จในรอบนี้จะรับงานนี้ไม่ได้ ผลมีสองแบบ: ถูกต้อง หรือส่งกลับแก้ไขพร้อมเหตุผล ถ้าไม่มีคนที่สอง งานจะไปที่เจ้าของและผู้ดูแลระบบ ไม่กลับไปที่คนเดิม",
            "Whoever finished that step in this round cannot take this one. The result is Correct, or Send back with a reason. With no second person, the work goes to the owner and admins, never to the same person.")}</span></p>
      )}
      {field("name_th", tx("ชื่อภาษาไทย", "Thai name"), (p) => <input {...p} lang="th" maxLength={80} value={step.name_th ?? ""} data-testid="set-name_th" onChange={(e) => set({ name_th: e.target.value })} />)}
      {field("name_en", tx("ชื่อภาษาอังกฤษ", "English name"), (p) => <input {...p} lang="en" maxLength={80} value={step.name_en ?? ""} data-testid="set-name_en" onChange={(e) => set({ name_en: e.target.value })} />)}
      {!step.locked && !step.recheck_of && field("block", tx("ชนิด", "Type"), (p) => (
        <select {...p} value={step.block} data-testid="set-block" onChange={(e) => set(asBlock(e.target.value as WorkflowStep["block"]))}>
          <option value="task">{tx("งานที่ต้องมีคนทำ", "Work for a person")}</option>
          <option value="notify">{tx("แจ้งให้ทราบเท่านั้น", "Only tell a team")}</option>
        </select>
      ))}
      {step.assignee === "expense_manager"
        ? <p className="m-0">{tx("ใครทำ: หัวหน้าของผู้เบิก ระบบเลือกให้ทีละใบ", "Who does it: the claimant's manager, chosen for each claim.")}</p>
        : roleChoice("role", task ? tx("ใครทำ", "Who does it") : tx("แจ้งใคร", "Who is told"))}
      {!rolesKnown && <p className="cl-page-sub m-0!" data-testid="roles-limited">{tx("โหลดรายชื่อบทบาทไม่ได้ เลือกได้เฉพาะบทบาทที่ขั้นตอนงานนี้ใช้อยู่", "The list of roles did not load. You can choose only roles this workflow already uses.")}</p>}
      {task && <>
        {field("minutes", tx("ต้องเสร็จภายใน (นาที)", "Finish within (minutes)"), (p) => (
          <input {...p} type="number" inputMode="numeric" min={1} step={1} value={step.minutes ?? ""} data-testid="set-minutes" onChange={(e) => set({ minutes: whole(e.target.value) })} />
        ))}
        {roleChoice("escalate_role", tx("ถ้าช้า เตือนใคร", "If late, alert"))}
        {field("place", tx("ทำงานนี้ที่ไหน", "Where the work is done"), (p) => (
          <select {...p} value={step.place ?? "obserp"} data-testid="set-place" onChange={(e) => set({ place: e.target.value as WorkflowStep["place"] })}>
            <option value="obserp">ObsERP</option>
            <option value="his">{tx("ระบบ HIS เดิม ObsERP แค่ตามงานและจับเวลา", "The existing HIS. ObsERP only tracks and times it.")}</option>
          </select>
        ))}
      </>}
      {facts.length > 0 && field("when", tx("ทำเมื่อไร", "When it is needed"), (p) => (
        <select {...p} disabled={step.locked} data-testid="set-when" value={step.when ? `${step.when.is ? "+" : "-"}${step.when.fact}` : ""}
          onChange={(e) => set({ when: e.target.value ? { fact: e.target.value.slice(1), is: e.target.value[0] === "+" } : null })}>
          <option value="">{tx("ทุกเคส", "Every case")}</option>
          {step.when && !facts.some((f) => f.key === step.when!.fact) && <option value={`${step.when.is ? "+" : "-"}${step.when.fact}`}>{conditionText(step, facts, th)}</option>}
          {facts.flatMap((f) => [true, false].map((is) => (
            <option key={f.key + is} value={(is ? "+" : "-") + f.key}>{conditionText({ ...step, when: { fact: f.key, is } }, facts, th)}</option>
          )))}
        </select>
      ))}
      <fieldset className="wfs-group" data-testid="set-after">
        <legend>{tx("เริ่มหลังจากขั้นไหนเสร็จ", "Starts after")}</legend>
        {others.map((s) => {
          const on = step.after.includes(s.key);
          return (
            <label key={s.key} className="wfs-check">
              <input type="checkbox" checked={on} disabled={on && (loosens(steps, link(steps, s.key, step.key, false)) || (!!step.recheck_of && !before(link(steps, s.key, step.key, false), step.key).has(step.recheck_of)))} data-testid={`after-${s.key}`}
                onChange={(e) => onChange(link(steps, s.key, step.key, e.target.checked))} />
              <span>{nameOf(s, th)}</span>
            </label>
          );
        })}
        <p className="cl-page-sub m-0!">{step.after.length ? tx("รอทุกขั้นที่เลือกเสร็จก่อน", "It waits for every step you tick.") : tx("ไม่เลือกเลย: เริ่มทันทีที่เปิดเคส", "Nothing ticked: it starts when the case opens.")}</p>
      </fieldset>
      {task && step.assignee === null && !step.recheck_of && (
        <fieldset className="wfs-group" disabled={step.locked} data-testid="set-outcomes">
          <legend>{tx("ผลที่เลือกได้ตอนทำเสร็จ", "Results to choose from")}</legend>
          {step.outcomes.map((o) => (
            <div key={o.key} className="wfs-outcome">
              <input className="cl-input w-full min-w-0!" lang="th" maxLength={80} value={o.name_th ?? ""} aria-label={tx("ผลภาษาไทย", "Result in Thai")} data-testid={`outcome-${o.key}-th`} onChange={(e) => setOutcome(o.key, { name_th: e.target.value })} />
              <input className="cl-input w-full min-w-0!" lang="en" maxLength={80} value={o.name_en ?? ""} aria-label={tx("ผลภาษาอังกฤษ", "Result in English")} data-testid={`outcome-${o.key}-en`} onChange={(e) => setOutcome(o.key, { name_en: e.target.value })} />
              <select className="cl-input w-full min-w-0!" value={o.goto ?? ""} aria-label={`${nameOf(o, th)}: ${tx("แล้วไปไหนต่อ", "what happens next")}`} data-testid={`outcome-${o.key}-goto`} onChange={(e) => sendBack(o.key, e.target.value)}>
                <option value="">{tx("ทำขั้นต่อไป", "Go on to the next step")}</option>
                {steps.filter((s) => earlier.has(s.key) || s.key === o.goto).map((s) => <option key={s.key} value={s.key}>{tx("กลับไปที่: ", "Back to: ")}{nameOf(s, th)}</option>)}
                {o.goto && !steps.some((s) => s.key === o.goto) && <option value={o.goto}>{tx("ขั้นตอนที่ลบแล้ว", "A removed step")}</option>}
              </select>
              {step.outcomes.length > 1 && !step.locked && (
                <button type="button" className="cl-btn justify-self-start" data-testid={`outcome-${o.key}-remove`} onClick={() => set({ outcomes: step.outcomes.filter((x) => x.key !== o.key) })}>
                  <Trash2 size={16} aria-hidden />{tx(`ลบผล "${nameOf(o, th)}"`, `Remove "${nameOf(o, th)}"`)}
                </button>
              )}
            </div>
          ))}
          {!step.locked && (
            <button type="button" className="cl-btn justify-self-start" data-testid="add-outcome" onClick={() => set({ outcomes: [...step.outcomes, { key: newKey("result"), name_th: "", name_en: "" }] })}>
              <Plus size={16} aria-hidden />{tx("เพิ่มผล", "Add a result")}
            </button>
          )}
        </fieldset>
      )}
      {returns && field("max_rounds", tx("กลับมาทำได้กี่รอบก่อนส่งให้คนที่ถูกเตือน", "Rounds before it goes to the person alerted"), (p) => (
        <input {...p} type="number" inputMode="numeric" min={1} step={1} value={step.max_rounds ?? ""} data-testid="set-max_rounds" onChange={(e) => set({ max_rounds: whole(e.target.value) })} />
      ))}
      {(recheck || canRecheck(steps, step)) && (
        <div className="wfs-group" data-testid="recheck-offer">
          <strong>{tx("ตรวจซ้ำโดยคนที่สอง", "Recheck by a second person")}</strong>
          {recheck ? (
            <button type="button" className="cl-btn justify-self-start" data-testid="open-recheck" onClick={() => onOpen(recheck.key)}><UserCheck size={16} aria-hidden />{nameOf(recheck, th)}</button>
          ) : <>
            <p id={`${ids}-recheck`} className="cl-page-sub m-0!">{tx("เมื่อขั้นนี้เสร็จ อีกคนตรวจก่อนงานไปต่อ คนที่ทำขั้นนี้เสร็จตรวจซ้ำเองไม่ได้ ควรมีคนทำได้อย่างน้อยสองคนในสาขา",
              "When this step is finished, someone else checks it before the work goes on. Whoever finished this step cannot do the recheck. Have at least two people for it at each branch.")}</p>
            <button type="button" className="cl-btn justify-self-start" aria-describedby={`${ids}-recheck`} data-testid="add-recheck" onClick={addCheck}><Plus size={16} aria-hidden />{tx("เพิ่มการตรวจซ้ำ", "Add a recheck")}</button>
          </>}
        </div>
      )}
      {task && step.assignee === null && !step.recheck_of && field("skill", tx("ผู้ช่วย AI ในเครื่อง", "Local AI helper"), (p) => (
        <>
          <select {...p} value={step.skill ?? ""} aria-describedby={`${ids}-ai`} data-testid="set-skill" onChange={(e) => set({ skill: (e.target.value || null) as WorkflowStep["skill"] })}>
            <option value="">{tx("ไม่ใช้ AI", "No AI")}</option>
            {Object.entries(SKILLS).map(([key, names]) => <option key={key} value={key}>{names[th ? 0 : 1]}</option>)}
          </select>
          <p id={`${ids}-ai`} className="cl-page-sub m-0!">{tx("AI ช่วยเตรียม คนเป็นผู้ยืนยันเสมอ", "AI prepares. A person always confirms.")}</p>
        </>
      ))}
      {keep ? !step.locked && <p className="cl-page-sub m-0!" data-testid="keep-reason">{tx("ลบไม่ได้: ", "Cannot be removed: ")}{keep}</p> : (
        <button type="button" className="cl-btn justify-self-start text-[var(--danger)]!" data-testid="remove-step" onClick={onRemove}>
          <Trash2 size={16} aria-hidden />{tx("ลบขั้นตอนนี้", "Remove this step")}
        </button>
      )}
    </fieldset>
  );
}
