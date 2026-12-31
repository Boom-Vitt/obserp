import { useMutation, useQuery } from "@tanstack/react-query";
import { AlertTriangle, RotateCcw, UserCheck, UserRoundX } from "lucide-react";
import { useEffect, useId, useRef, useState, type ReactNode, type RefObject } from "react";
import { HttpError } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { siteLabel } from "../../lib/labels";
import { clock, duration, fetchPassOptions, passWork, PROBLEM_REASONS, workflowErrorText, type TeamItem, type WorkItem } from "../../lib/workflow";

/** A failed retry after a denial must not reveal the previous holder or list. */
export function useWorkDenied({ error, isSuccess }: { error: unknown; isSuccess: boolean }) {
  const [revoked, setRevoked] = useState(false);
  const denied = error instanceof HttpError && [401, 403].includes(error.status);
  useEffect(() => { if (denied || isSuccess) setRevoked(denied); }, [denied, isSuccess]);
  return denied || (revoked && !isSuccess);
}

export function Flag({ icon, tone = "", children }: { icon: ReactNode; tone?: string; children: ReactNode }) {
  return <li className={`cl-badge whitespace-normal! ${tone}`}>{icon}<span>{children}</span></li>;
}

export function ItemHead({ item, id }: { item: TeamItem; id: string }) {
  const { locale } = useI18n();
  const th = locale === "th";
  return (
    <div className="space-y-1">
      <h2 id={`${id}-step`} className="m-0 text-lg font-bold [overflow-wrap:anywhere]">{th ? item.step_th : item.step_en}</h2>
      {item.reference && (
        <p className="m-0 [overflow-wrap:anywhere]">
          <span id={`${id}-ref`}>{th ? "เลขที่" : "No."} <strong className="tabular-nums">{item.reference}</strong></span>
        </p>
      )}
      <p className="cl-page-sub">{[th ? item.workflow_th : item.workflow_en, th ? item.role_th : item.role_en, siteLabel(item, locale)].filter(Boolean).join(" · ")}</p>
    </div>
  );
}

export function ItemFlags({ item }: { item: TeamItem }) {
  const { locale } = useI18n();
  const tx = (thai: string, english: string) => (locale === "th" ? thai : english);
  if (!item.late && !item.recheck && item.round <= 1 && !item.triage && !item.problem_reason) return null;
  return (
    <ul className="m-0 flex list-none flex-wrap gap-2 p-0">
      {item.late && <Flag icon={<AlertTriangle size={14} aria-hidden />} tone="text-[var(--danger)]!">{tx("เกินเวลา", "Late")}</Flag>}
      {item.recheck && <Flag icon={<UserCheck size={14} aria-hidden />}>{tx("ตรวจซ้ำโดยคนที่สอง", "Recheck by a second person")}</Flag>}
      {item.round > 1 && <Flag icon={<RotateCcw size={14} aria-hidden />}>{tx(`กลับมาทำรอบที่ ${item.round}`, `Sent back, round ${item.round}`)}</Flag>}
      {item.triage && <Flag icon={<UserRoundX size={14} aria-hidden />}>{item.recheck ? tx("ยังไม่มีคนที่สองที่ทำได้", "No second person can do this") : tx("ไม่มีคนในทีมที่รับงานนี้ได้", "No one on the team can take this")}</Flag>}
      {item.problem_reason && <Flag icon={<AlertTriangle size={14} aria-hidden />}>{tx("ติดปัญหา: ", "Problem: ")}{PROBLEM_REASONS[item.problem_reason][locale]}</Flag>}
    </ul>
  );
}

export function DueLine({ item, asOf, old }: { item: TeamItem; asOf: string; old: boolean }) {
  const th = useI18n().locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  if (!item.due_at) return null;
  const overdue = Math.round((Date.parse(asOf) - Date.parse(item.due_at)) / 60_000);
  return (
    <p className="m-0">
      {tx("ให้เสร็จก่อน", "Finish by")} <strong>{clock(item.due_at, asOf, th)}</strong>
      {/* A count of minutes is wrong once the list is old; the clock time stays right. */}
      {!old && (item.late || overdue > 0
        ? ` · ${tx(`เกินมา ${duration(Math.max(0, overdue), th)}`, `${duration(Math.max(0, overdue), th)} over`)}`
        : ` · ${tx(`เหลือ ${duration(-overdue, th)}`, `${duration(-overdue, th)} left`)}`)}
    </p>
  );
}

export function HolderLine({ item }: { item: TeamItem }) {
  const th = useI18n().locale === "th";
  return <p className="m-0">{item.assignee_name ? (th ? `${item.assignee_name} รับไว้` : `${item.assignee_name} has it`)
    : item.status === "taken" ? (th ? "มีคนรับไว้แล้ว" : "Someone has it")
    : th ? "ยังไม่มีใครรับ" : "Nobody has taken it yet"}</p>;
}

/** "AN1 · Close the bill", or only the step for someone who may not see the number. */
export const itemName = (item: TeamItem, th: boolean) => [item.reference, th ? item.step_th : item.step_en].filter(Boolean).join(" · ");

/** More cards than fit on a phone: from here a number is faster to type or scan than to look for. */
export const MANY = 3;
const asNumber = (typed: string) => typed.trim().toUpperCase();
const bare = (text: string) => text.replace(/[-/_\s]/g, "");
/** What was typed as it stands; only when that finds nothing, without dashes, slashes and spaces. */
export function finding<T>(items: T[], typed: string, words: (item: T) => (string | null)[]): T[] {
  const wanted = asNumber(typed);
  if (!wanted) return items;
  const hits = (as: (text: string) => string) => items.filter((i) => words(i).some((w) => w && as(w.toUpperCase()).includes(as(wanted))));
  const exact = hits((text) => text);
  return exact.length || !bare(wanted) ? exact : hits(bare);
}

/** The most rows public.my_work, public.team_work and public.my_cases send (migration 516). */
export const LIMITS = { work: 200, team: 500, cases: 500 };

/** A full list may have left some out, and finding a number only looks through what is here. */
export function MayBeCut({ count, limit, newest = false }: { count: number; limit: number; newest?: boolean }) {
  const { locale } = useI18n();
  if (count < limit) return null;
  return <p role="status" className="cl-card m-0" data-testid="may-be-cut">{locale === "th"
    ? `แสดง ${limit} รายการ${newest ? "ที่เริ่มล่าสุด" : "ที่ต้องเสร็จก่อน"} อาจมีมากกว่านี้ และการค้นหาดูเฉพาะรายการที่แสดง`
    : `Showing the ${limit} ${newest ? "started last" : "due first"}. There may be more, and finding looks only through these.`}</p>;
}

/** Narrows the list below while typing. A scanner types and presses Enter: that goes to the first card found and presses nothing, so the next Enter cannot take work unseen. */
export function Find({ label, value, onChange, list }: { label: string; value: string; onChange: (value: string) => void; list: RefObject<HTMLElement | null> }) {
  const id = useId();
  return (
    <div className="grid gap-1">
      <label htmlFor={id} className="cl-auth-label">{label}</label>
      <input id={id} className="cl-input w-full min-w-0! tabular-nums" value={value} onChange={(e) => onChange(e.target.value)} onFocus={(e) => e.target.select()}
        onKeyDown={(e) => {
          if (e.key !== "Enter" || !value.trim()) return;
          e.preventDefault();
          const card = list.current?.querySelector<HTMLElement>("li");
          if (card) card.focus();
          else e.currentTarget.select();
        }}
        type="search" inputMode="url" enterKeyHint="search" autoComplete="off" autoCorrect="off" autoCapitalize="characters" spellCheck={false} maxLength={40} />
    </div>
  );
}

const workMissing = (error: unknown) => error instanceof HttpError && error.status === 404 && error.code === "work_not_found";

/** To a named person who may do the work, or back to the team. */
export function PassOn({ item, onPassed, onBack, onMissing }: {
  item: TeamItem; onPassed: (text: string) => void; onBack: () => void; onMissing: (id: string, text: string) => void;
}) {
  const th = useI18n().locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const ids = useId();
  const question = useRef<HTMLParagraphElement>(null);
  const problem = useRef<HTMLParagraphElement>(null);
  const sending = useRef(false);
  const [wanted, setWanted] = useState("");
  const people = useRef<HTMLUListElement>(null);
  const options = useQuery({
    queryKey: ["workflow", "people", item.id, item.attempt], queryFn: ({ signal }) => fetchPassOptions(item.id, signal),
    networkMode: "always", retry: false, staleTime: 0, gcTime: 0, refetchOnWindowFocus: false,
  });
  const pass = useMutation({
    networkMode: "always",
    mutationFn: (to: { id: string; name: string } | null) => passWork(item, to?.id ?? null, options.data!.holder),
    onSuccess: (_, to) => onPassed(`${itemName(item, th)}: ${to ? tx(`ส่งต่อให้ ${to.name} แล้ว`, `handed to ${to.name}.`) : tx("คืนให้ทีมแล้ว", "back with the team.")}`),
    onError: (error) => {
      if (workMissing(error) || error instanceof HttpError && [401, 403].includes(error.status)) return onMissing(item.id, workflowErrorText(error, th));
      return options.refetch(); // the next press is made knowing who has it now
    },
    onSettled: () => { sending.current = false; },
  });
  useEffect(() => question.current?.focus(), []);
  useEffect(() => { if (pass.isError) problem.current?.focus(); }, [pass.isError, pass.submittedAt]);
  const send = (to: { id: string; name: string } | null) => {
    if (sending.current) return; // a double press sends one request
    sending.current = true;
    pass.mutate(to);
  };
  useEffect(() => {
    if (workMissing(options.error)) onMissing(item.id, workflowErrorText(options.error, th));
  }, [options.error, item.id, th, onMissing]);
  const found = useWorkDenied(options) || workMissing(options.error) ? undefined : options.data;
  const shown = found?.people.filter((p) => p.name.toLocaleLowerCase().includes(wanted.trim().toLocaleLowerCase())) ?? [];
  const button = "cl-btn w-full! justify-center! [overflow-wrap:anywhere]";
  return (
    <div role="group" aria-labelledby={`${ids}-ask`} aria-busy={pass.isPending} className="grid gap-2" data-testid="pass-on">
      <p ref={question} id={`${ids}-ask`} tabIndex={-1} className="m-0 font-semibold">{tx("ส่งต่อให้ใคร", "Hand over to whom?")}</p>
      {pass.isError && <p ref={problem} tabIndex={-1} role="alert" className="cl-auth-alert m-0 text-[length:var(--fs-body)]!">{workflowErrorText(pass.error, th)}</p>}
      {options.isError && (
        <div role="alert" className="cl-row">
          <span>{found && tx("รายการนี้อาจไม่ใช่ล่าสุด ", "This list may be out of date. ")}{workflowErrorText(options.error, th)}</span>
          <button type="button" className="cl-btn" onClick={() => void options.refetch()}>{tx("ลองใหม่", "Try again")}</button>
        </div>
      )}
      {found ? <>
        <p className="m-0 [overflow-wrap:anywhere]">{found.holder
          ? tx(`ตอนนี้ ${found.holder_name ?? "คนอื่น"} รับไว้`, `${found.holder_name ?? "Someone"} has it now.`) : tx("ตอนนี้ยังไม่มีใครรับ", "Nobody has it now.")}</p>
        {!found.people.length && <p className="m-0">{tx("ไม่มีคนอื่นในสาขานี้ที่ทำงานนี้ได้", "Nobody else at this branch can do this work.")}</p>}
        {found.people.length > 8 && <Find label={tx("หาชื่อ", "Find a name")} value={wanted} onChange={setWanted} list={people} />}
        <ul ref={people} className="m-0 grid list-none gap-2 p-0">
          {shown.map((p) => <li key={p.id} tabIndex={-1}><button type="button" aria-disabled={pass.isPending} className={button} onClick={() => send(p)}>{p.name}</button></li>)}
        </ul>
        {(found.holder || item.problem_reason) && <button type="button" aria-disabled={pass.isPending} className={button} onClick={() => send(null)}>{tx("คืนให้ทีม", "Back to the team")}</button>}
      </> : options.isPending && <p role="status" className="cl-page-sub">{tx("กำลังโหลด…", "Loading…")}</p>}
      <button type="button" className={`${button} border-dashed!`} onClick={onBack}>{tx("ย้อนกลับ", "Back")}</button>
    </div>
  );
}

/** What the person must be sure of before a record about papers, money or the patient is undone. */
const REALLY: Record<string, [ask: [string, string], yes: [string, string], no: [string, string]]> = {
  send: [["ยังไม่ได้ส่งเคลมให้บริษัทประกันใช่ไหม", "Was the claim not sent to the insurer?"], ["ใช่ ยังไม่ได้ส่ง", "Right, it was not sent"], ["ส่งไปแล้ว ไม่เลิกทำ", "It was sent, keep Done"]],
  collect: [["ยังไม่ได้รับเงินจากผู้ป่วยใช่ไหม", "Was no money taken from the patient?"], ["ใช่ ยังไม่ได้รับเงิน", "Right, no money was taken"], ["รับเงินแล้ว ไม่เลิกทำ", "It was taken, keep Done"]],
  release: [["ผู้ป่วยยังไม่ได้ออกจากหอผู้ป่วยใช่ไหม", "Is the patient still on the ward?"], ["ใช่ ยังอยู่", "Yes, still here"], ["ออกไปแล้ว ไม่เลิกทำ", "They have left, keep Done"]],
};

export function UndoDone({ item, disabled, onUndo }: { item: WorkItem; disabled: boolean; onUndo: (notDone: boolean) => void }) {
  const th = useI18n().locale === "th";
  const at = th ? 0 : 1;
  const ids = useId();
  const [asking, setAsking] = useState(false);
  const question = useRef<HTMLParagraphElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const asked = useRef(false);
  useEffect(() => {
    if (asking) question.current?.focus();
    else if (asked.current) button.current?.focus();
    asked.current = asking;
  }, [asking]);
  const really = Object.hasOwn(REALLY, item.step_key) ? REALLY[item.step_key] : undefined;
  const wide = "cl-btn w-full! justify-center!";
  if (!asking || !really) return (
    <button ref={button} type="button" aria-disabled={disabled} className={wide} onClick={() => (really ? setAsking(true) : onUndo(false))}>
      <RotateCcw size={16} aria-hidden />{th ? "เลิกทำ" : "Undo"}
    </button>
  );
  return (
    <div role="group" aria-labelledby={`${ids}-ask`} className="grid gap-2">
      <p ref={question} id={`${ids}-ask`} tabIndex={-1} className="m-0 font-semibold">{really[0][at]}</p>
      <button type="button" aria-disabled={disabled} className={wide} onClick={() => onUndo(true)}>{really[1][at]}</button>
      <button type="button" className={`${wide} border-dashed!`} onClick={() => setAsking(false)}>{really[2][at]}</button>
    </div>
  );
}
