import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { useI18n } from "../../lib/i18n";
import { clock, fetchTeamWork, workflowErrorText, type TeamItem } from "../../lib/workflow";
import { DueLine, Find, finding, HolderLine, ItemFlags, ItemHead, LIMITS, MANY, MayBeCut, PassOn, useWorkDenied } from "./MyWorkParts";

interface PassResult {
  onPassed: (text: string) => void;
  onMissing: (id: string, text: string) => void;
}

/** Open work of the teams this person looks after, so that it never stays with someone who has left. */
export function MyWorkTeam({ scope, message, onPassed, onMissing, onDenied }: PassResult & { scope: string; message: ReactNode; onDenied: () => void }) {
  const th = useI18n().locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const [wanted, setWanted] = useState("");
  const [onlyQueued, setOnlyQueued] = useState(false);
  const cards = useRef<HTMLUListElement>(null);
  const list = useQuery({
    queryKey: ["workflow", "team", scope], queryFn: ({ signal }) => fetchTeamWork(signal),
    networkMode: "always", retry: false, staleTime: 0, gcTime: 0, refetchInterval: 30_000, refetchOnReconnect: "always",
  });
  const denied = useWorkDenied(list);
  useEffect(() => { if (denied) { setWanted(""); onDenied(); } }, [denied, onDenied]);
  const data = denied ? undefined : list.data;
  const failed = list.isError && (
    <div className="cl-card cl-row" role="alert">
      <span>{data && `${tx(`ข้อมูลเมื่อ ${clock(data.as_of, data.as_of, th)} อาจไม่ใช่ล่าสุด`, `From ${clock(data.as_of, data.as_of, th)}; it may be out of date.`)} `}{workflowErrorText(list.error, th)}</span>
      <button type="button" className="cl-btn" onClick={() => void list.refetch()}>{tx("ลองใหม่", "Try again")}</button>
    </div>
  );
  if (!data) return failed || <p role="status" className="cl-page-sub">{tx("กำลังโหลด…", "Loading…")}</p>;
  const { items, as_of } = data;
  const unnumbered = items.some((i) => !i.reference);
  // Without numbers, the holder, the step and the branch are what can be looked for.
  const queued = items.filter((i) => i.status === "queued");
  const shown = finding(onlyQueued ? queued : items, wanted, (i) => [i.reference, i.assignee_name, i.step_th, i.step_en, i.site_name]);
  const late = shown.filter((i) => i.late).length;
  const open = shown.length < LIMITS.team ? shown.length : `${shown.length}+`;
  return (
    <>
      {message}
      {failed}
      <MayBeCut count={items.length} limit={LIMITS.team} />
      {items.length > 0 && (
        <div className="flex flex-wrap gap-2" role="group" aria-label={tx("กรองตามการรับงาน", "Filter by assignment")}>
          {[false, true].map((queuedOnly) => (
            <button key={String(queuedOnly)} type="button" aria-pressed={onlyQueued === queuedOnly} onClick={() => setOnlyQueued(queuedOnly)}
              className={`cl-btn min-h-[44px]! min-w-[44px]! flex-auto justify-center! ${onlyQueued === queuedOnly ? "border-[var(--ring)]! bg-[var(--card)]! underline underline-offset-4" : ""}`}>
              {queuedOnly ? `${tx("ยังไม่มีคนรับ", "Unassigned")} (${queued.length})` : tx("ทั้งหมด", "All")}
            </button>
          ))}
        </div>
      )}
      {(items.length > MANY || (items.length > 0 && wanted)) && <Find label={tx("หาเลขที่ ชื่อคน หรือขั้นตอน", "Find a number, person or step")} value={wanted} onChange={setWanted} list={cards} />}
      <p role="status" className="cl-page-sub m-0!">{!items.length ? tx("ทีมไม่มีงานค้าง", "Your team has no open work.")
        : onlyQueued && !queued.length ? tx("งานในรายการนี้มีคนรับครบแล้ว", "No unassigned work in this list.")
        : wanted.trim() && !shown.length ? tx("ไม่พบงานในรายการนี้", "No matching work in this list.")
        : tx(`งานค้าง ${open} งาน ช้า ${late} งาน`, `Open: ${open}. Late: ${late}.`)}
        {unnumbered && ` ${tx("เลขที่แสดงเฉพาะงานที่คุณทำเองได้", "Numbers show only on work you may do yourself.")}`}</p>
      <ul ref={cards} className="m-0 list-none space-y-3 p-0" aria-label={tx("งานของทีม", "My team's work")}>
        {shown.map((i) => <TeamCard key={`${i.id}-${i.attempt}-${i.can_pass}`} item={i} asOf={as_of} old={list.isError}
          onMissing={(id, text) => { setWanted(""); onMissing(id, text); }} onPassed={(text) => { void list.refetch(); onPassed(text); }} />)}
      </ul>
    </>
  );
}

function TeamCard({ item, asOf, old, onPassed, onMissing }: PassResult & { item: TeamItem; asOf: string; old: boolean }) {
  const th = useI18n().locale === "th";
  const ids = useId();
  const [passing, setPassing] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const was = useRef(false);
  useEffect(() => {
    if (!passing && was.current) button.current?.focus();
    was.current = passing;
  }, [passing]);
  return (
    <li tabIndex={-1} className="cl-card min-w-0 grid gap-3" aria-labelledby={`${ids}-step ${ids}-ref`} data-testid={`team-${item.id}`}>
      <ItemHead item={item} id={ids} />
      <ItemFlags item={item} />
      <DueLine item={item} asOf={asOf} old={old} />
      {!passing && <HolderLine item={item} />}
      {passing ? <PassOn item={item} onMissing={onMissing} onPassed={(text) => { was.current = false; setPassing(false); onPassed(text); }} onBack={() => setPassing(false)} />
        : item.can_pass ? (
          <button ref={button} type="button" className="cl-btn w-full! justify-center!" aria-describedby={`${ids}-step ${ids}-ref`} onClick={() => setPassing(true)}>
            {th ? "ส่งต่อ" : "Hand over"}
          </button>
        ) : <p className="cl-page-sub m-0!">{workflowErrorText({ code: "own_recheck" }, th)}</p>}
    </li>
  );
}
