import { onlineManager, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Ban, Plus, UserRoundX } from "lucide-react";
import { useCallback, useContext, useEffect, useId, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { useAccess, useAuthSession } from "../../components/AuthGate";
import { HttpError } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import {
  BACK_REASONS, CANCEL_REASONS, clock, confirmCancelledWork, fetchStartOptions, finishWork, PAUSE_REASONS, PROBLEM_REASONS, releaseAllWork, releaseWork, reportWorkProblem,
  returnWork, REVERSE_REASONS, takeWork, undoWork, workflowErrorText, type BackReason, type ProblemReason, type TeamItem, type WorkItem, type WorkList,
} from "../../lib/workflow";
import { MyWorkCases, staffingWarning } from "./MyWorkCases";
import { DueLine, Find, finding, Flag, HolderLine, ItemFlags, ItemHead, itemName, LIMITS, MANY, MayBeCut, PassOn, UndoDone, useWorkDenied } from "./MyWorkParts";
import { MyWorkStart } from "./MyWorkStart";
import { MyWorkTeam } from "./MyWorkTeam";
import { actionable, InboxWork, inOrder, MY_WORK_KEY as LIST_KEY, useMyWork, workScope } from "./useMyWork";

const isOnline = () => onlineManager.isOnline() && navigator.onLine !== false;

export default function MyWorkPage({ startOpen = false }: { startOpen?: boolean } = {}) {
  const { ready, session } = useAuthSession();
  const access = useAccess();
  if (!ready || !session || !access.canPath("/my-work")) return null;
  // Another person, branch or role never sees this list: the key starts the page again.
  const scope = workScope(session);
  return <MyWork startOpen={startOpen} key={scope} scope={scope} lateFirst={!!access.work?.lateFirst} />;
}

interface Notice {
  id?: string;
  ok: boolean;
  text: string;
  /** A case just started, to cancel from here. */
  caseId?: string;
  startedAt?: { key: string; site: string | null };
  /** Finished a moment ago, to undo from here. */
  undo?: WorkItem;
  /** True only until the signal is back. */
  offline?: boolean;
}
/** What the server answered decides some of the words. */
type Success = string | ((next: WorkItem) => string);
type Action = () => Promise<WorkItem | void>;

function MyWork({ scope, lateFirst, startOpen }: { scope: string; lateFirst: boolean; startOpen: boolean }) {
  const { locale, routeTitle } = useI18n();
  const th = locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const queryClient = useQueryClient();
  const online = useSyncExternalStore((notify) => onlineManager.subscribe(notify), isOnline, () => true);
  const [view, setView] = useState<"all" | "mine" | "team" | "cases">("all");
  const onlyMine = view === "mine";
  const [cancelling, setCancelling] = useState<string | null>(null); // the case whose question opens with the list of cases
  const takenHere = useRef(new Set<string>());
  const [starting, setStarting] = useState(startOpen);
  const [acting, setActing] = useState<string | null>(null);
  const [received, writeNotice] = useState<Notice | null>(null);
  const busy = useRef(false);
  const mainButtons = useRef(new Map<string, HTMLElement>());
  const noticeLine = useRef<HTMLParagraphElement>(null);
  const [wanted, setWanted] = useState("");
  const cards = useRef<HTMLUListElement>(null);

  const list = useMyWork(scope);
  const target = useContext(InboxWork);
  const site = useAuthSession().session?.operating_site;
  const options = useQuery({
    queryKey: ["workflow", "start-options", scope], queryFn: ({ signal }) => fetchStartOptions(signal),
    networkMode: "always", retry: false, staleTime: 0, gcTime: 0, refetchInterval: starting || received?.startedAt ? 30_000 : 300_000, refetchOnReconnect: "always",
  });
  const denied = useWorkDenied(list);
  const optionsDenied = useWorkDenied(options);
  const data = list.data;
  const old = !!data && (!online || list.isError);
  // A reply from a tab that has closed must not restore a number or an Undo.
  const generation = useRef(0);
  const lastDenied = useRef(-1);
  const [receivedOn, setReceivedOn] = useState(0);
  const forget = useCallback(() => {
    setReceivedOn(++generation.current);
    writeNotice(null);
  }, []);
  const setNotice: typeof writeNotice = (next) => { if (receivedOn === generation.current) writeNotice(next); };
  // A pause omits branch access. Hide details before a late receipt can reach the screen reader.
  const start = received?.startedAt;
  const available = options.data;
  const hideStart = !!start && !!available && (!available.workflows.some(w => w.key === start.key) ||
    (start.site === null ? available.sites.length > 0 : !available.sites.some(s => s.site_code === start.site)));
  const notice = hideStart ? null : received;
  useEffect(() => {
    if (!hideStart) return;
    forget();
    if (!available.paused.some(w => w.key === start.key)) return;
    const text = received.caseId ? tx("เริ่มเคสแล้ว", "Case started.") : tx("มีเคสอยู่แล้ว ไม่ได้สร้างซ้ำ", "A case already existed. No second case was made.");
    writeNotice({ ok: received.ok, text: received.ok ? text : text + tx(
      " ตอนที่ตรวจล่าสุดมีขั้นตอนที่ขาดคนรับงาน ดู “เคสที่เปิดอยู่” และแจ้งหัวหน้าเวรให้ประสานหาผู้รับงาน",
      " Some steps needed cover at last check. Review Open cases and ask your supervisor to arrange cover.") });
  }, [hideStart, available, start, received, forget, th]);

  useEffect(() => {
    const undo = notice?.undo;
    if (data && list.isSuccess && undo && !data.items.some((i) => i.id === undo.id && i.attempt === undo.attempt && i.undo_until)) {
      setNotice(notice.ok ? null : { ...notice, undo: undefined });
    }
  }, [data, list.isSuccess, notice]);

  // Keep the thumb and the screen reader where they were; go to the message only when the card has left the list.
  useEffect(() => {
    if (!notice) return;
    const target = (notice.id && mainButtons.current.get(notice.id)) || noticeLine.current;
    target?.closest?.("li")?.scrollIntoView?.({ block: "nearest" }); // the buttons under the main one, too, stay above the bar
    target?.focus();
  }, [notice]);
  const doneText = (item: WorkItem) => `${itemName(item, th)}: ${tx("เสร็จแล้ว", "done")}`;
  useEffect(() => { if (online) setNotice((prior) => (!prior?.offline ? prior : prior.undo ? { id: prior.id, ok: true, text: doneText(prior.undo), undo: prior.undo } : null)); }, [online]);

  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: ["personal-inbox"] }); // its alerts are read once the work moves on
    return queryClient.invalidateQueries({ queryKey: LIST_KEY });
  };

  const missing = (id: string, text: string) => {
    // Losing one supervisory role can return 404 while other work remains accessible.
    queryClient.setQueryData<WorkList>([...LIST_KEY, scope], (prior) => prior && { ...prior, items: prior.items.filter((i) => i.id !== id) });
    queryClient.setQueryData<{ items: TeamItem[] }>(["workflow", "team", scope], (prior) => prior && { ...prior, items: prior.items.filter((i) => i.id !== id) });
    setNotice({ ok: false, text });
    setWanted("");
    void queryClient.invalidateQueries({ queryKey: ["workflow", "start-options", scope] });
    void queryClient.invalidateQueries({ queryKey: ["workflow", "team", scope] });
    void refresh();
  };

  async function act(item: WorkItem, run: Action, success: Success) {
    if (busy.current) return; // a double press sends one request
    if (!isOnline()) {
      setNotice({ id: item.id, ok: false, offline: true, undo: item.undo_until ? item : undefined, text: tx("ไม่มีสัญญาณ ยังไม่ได้บันทึก ลองอีกครั้งเมื่อกลับมาออนไลน์", "You are offline. Nothing was saved. Try again when you are back online.") });
      return;
    }
    busy.current = true;
    setActing(item.id);
    setNotice(null);
    try {
      await queryClient.cancelQueries({ queryKey: LIST_KEY }); // an older list must not overwrite this result
      const next = await run();
      if (receivedOn !== generation.current) { void refresh(); return; }
      if (!next) {
        // Got it also succeeds for an obsolete notice. Only the refreshed list can retire it.
        await refresh();
        const current = queryClient.getQueryData<WorkList>([...LIST_KEY, scope])?.items.find((i) => i.id === item.id);
        if (current?.moved || current?.cancelled) return;
        if (!current) setWanted("");
        if (typeof success === "string") setNotice({ id: item.id, ok: true, text: success });
        return;
      }
      if (next.mine && !item.mine) takenHere.current.add(next.id);
      const stays = !!next.undo_until || ((next.status === "queued" || next.status === "taken") && (next.mine || next.can_take));
      queryClient.setQueryData<WorkList>([...LIST_KEY, scope], (prior) =>
        prior && { ...prior, items: [...prior.items.flatMap((i) => (i.id !== next.id ? [i] : stays ? [next] : [])),
          ...(stays && !prior.items.some((i) => i.id === next.id) ? [next] : [])] });
      if (!stays) setWanted("");
      setNotice({ id: item.id, ok: true, text: typeof success === "string" ? success : success(next), undo: next.undo_until ? next : undefined });
      void refresh();
    } catch (error) {
      // A cache write would otherwise clear the denial while a retry is pending.
      if (receivedOn <= lastDenied.current) { void refresh(); return; }
      const changed = error instanceof HttpError && error.code === "work_changed";
      // Retire this attempt even if the tab changed or the follow-up GET fails.
      // A queued item can already have a move notice. Protect only a later one.
      if (changed) queryClient.setQueryData<WorkList>([...LIST_KEY, scope], (prior) =>
        prior && { ...prior, items: prior.items.flatMap((i) => {
          if (i.id !== item.id || i.attempt !== item.attempt || i.status !== item.status ||
              (i.moved && i.moved.event_id !== item.moved?.event_id) || i.cancelled ||
              (i.undo_until ?? null) !== (item.undo_until ?? null)) return [i];
          if (item.undo_until) return [];
          return [{ ...i, can_take: false, can_finish: false, can_pass: false, link: null, needsRefresh: true }];
        }) });
      if (receivedOn !== generation.current) { void refresh(); return; }
      if (error instanceof HttpError && ([401, 403].includes(error.status) || error.code === "work_not_found")) return missing(item.id, workflowErrorText(error, th));
      // After a refusal the list itself has changed, so show the new one with the reason.
      if (error instanceof HttpError) await refresh();
      // A failed Undo keeps its button while time is left, by the server's clock: whoever has the next work may give it back.
      const now = queryClient.getQueryData<WorkList>([...LIST_KEY, scope])?.as_of;
      const left = !changed && !!item.undo_until && (!now || Date.parse(item.undo_until) > Date.parse(now));
      setNotice({ id: item.id, ok: false, text: workflowErrorText(error, th, item), undo: left ? item : undefined });
    } finally {
      busy.current = false;
      setActing(null);
    }
  }

  const giveBackAll = useMutation({
    networkMode: "always", mutationFn: releaseAllWork,
    onSuccess: ({ released, alone }) => setNotice({ ok: true, text: tx(`คืนงานให้ทีมแล้ว ${released} งาน`, `Given back to the team: ${released}.`) +
      (alone ? tx(` มี ${alone} งานที่ไม่มีคนอื่นในสาขานี้ทำได้ แจ้งหัวหน้า`, ` Nobody else at this branch can do ${alone} of them. Tell your supervisor.`) : "") }),
    onError: (error) => setNotice({ ok: false, text: workflowErrorText(error, th) }),
    onSettled: () => { setGivingBack(false); void refresh(); },
  });
  const [givingBack, setGivingBack] = useState(false);

  useEffect(() => {
    if (!denied && !optionsDenied && !(view === "team" && options.data?.leads === false)) return;
    if (denied || optionsDenied) lastDenied.current = generation.current;
    forget();
    setCancelling(null);
    setStarting(false);
    setGivingBack(false);
    setWanted("");
    setView("all");
  }, [denied, optionsDenied, view, options.data?.leads, forget]);
  useEffect(() => {
    if (!target || target.scope !== scope) return;
    if (denied || optionsDenied) { target.consume(); return; }
    let closed = false;
    void list.refetch().then(reply => {
      if (closed) return;
      target.consume();
      if (!reply.isSuccess) return;
      const match = reply.data.items.find(i => i.id === target.id && i.attempt === target.attempt && actionable(i, site));
      setView("all");
      setWanted("");
      setGivingBack(false);
      setCancelling(null);
      writeNotice(match
        ? { id: match.id, ok: true, text: tx("เปิดจากกล่องข้อความ", "Opened from inbox") }
        : { ok: false, text: tx("งานนี้เปลี่ยนไปแล้ว ตรวจรายการล่าสุด", "This task has changed. Check the latest list.") });
    });
    return () => { closed = true; };
  }, [target, scope, site, denied, optionsDenied, list.refetch, th]);
  if (denied || optionsDenied) return (
    <div className="cl-card cl-row" role="alert">
      <span>{tx("คุณไม่มีสิทธิ์ดูรายการงาน", "You cannot see this work list.")}</span>
      <button type="button" className="cl-btn" onClick={() => { void list.refetch(); void options.refetch(); }}>{tx("ลองใหม่", "Try again")}</button>
    </div>
  );

  // Work finished a moment ago is only under Only mine, where its Done can still be undone after a reload.
  const listed = inOrder(data?.items ?? [], lateFirst, takenHere.current).filter((i) => (onlyMine ? i.mine : !i.undo_until));
  const items = finding(listed, wanted, (i) => [i.reference]);
  const held = listed.filter((i) => i.can_finish).length;
  const undo = (item: WorkItem, notDone: boolean) => void act(item, () => undoWork(item, notDone), tx("เลิกทำแล้ว งานนี้ยังเป็นของคุณ", "Undone. You still have this work."));
  const noticeOnCard = !!notice?.id && items.some((i) => i.id === notice.id);
  const banner = notice && !noticeOnCard && <NoticeLine ref={noticeLine} notice={notice} />;
  const tabs = [["all", tx("งานทั้งหมด", "All work")], ["mine", tx("เฉพาะของฉัน", "Only mine")],
    ...(options.data?.leads ? [["team", tx("งานของทีม", "My team")] as const] : []), ["cases", tx("เคสที่เปิดอยู่", "Open cases")]] as const;
  const show = (next: typeof view, caseId: string | null = null) => {
    forget(); setView(next); setCancelling(caseId); setWanted(""); setGivingBack(false);
  };

  return (
    <section className="mx-auto w-full max-w-2xl min-w-0 grid gap-3" aria-labelledby="my-work-title">
      <div className="cl-page-head">
        <h1 id="my-work-title" className="cl-page-title" data-testid="page-title">{routeTitle("my-work")}</h1>
        {!starting && ((!options.data && options.isError) || !!options.data?.workflows.length) && (
          <button type="button" className="cl-btn" onClick={() => { setNotice(null); setStarting(true); void options.refetch(); }}>
            <Plus size={16} aria-hidden />{tx("เริ่มเคส", "Start a case")}
          </button>
        )}
      </div>

      {options.data?.paused.map((w) => (
        <p key={w.key} role="status" className="cl-card m-0" data-testid="workflow-paused">
          <strong>{tx(`${w.name_th} หยุดชั่วคราว`, `${w.name_en} is paused`)}{w.reason && `: ${PAUSE_REASONS[w.reason][locale]}`}{th ? "" : "."}</strong>{" "}
          {tx("เคสที่เปิดอยู่ทำต่อได้ตามปกติ เคสใหม่ให้ตรวจว่ายังไม่ได้เปิดในระบบก่อนเริ่มด้วยวิธีเดิม", "Open cases continue as usual. For new cases, check that no case was opened before starting manually.")}
        </p>
      ))}
      {(!!options.data?.paused.length || (starting && options.data && options.isError)) && <>
        {options.isError && <p role="alert" className="cl-auth-alert m-0">{workflowErrorText(options.error, th)}</p>}
        <button type="button" disabled={options.isFetching} className="cl-btn" onClick={() => void options.refetch()}>{tx("ตรวจสอบอีกครั้ง", "Check again")}</button>
      </>}

      {starting && (
        <MyWorkStart
          options={options}
          onClose={() => setStarting(false)}
          onStarted={({ created, case_id, needs_staff }, { reference, site_code, key }, site) => {
            if (receivedOn !== generation.current) { void refresh(); return; }
            setStarting(false);
            setView("all");
            const text = created
              ? tx(`เริ่มเคส ${reference}${site && ` ที่${site}`} แล้ว`, `Case ${reference} started${site && ` at ${site}`}.`)
              : tx(`เคยเปิดเคส ${reference}${site && ` ที่${site}`} แล้ว ไม่ได้สร้างซ้ำ`, `A case for ${reference} already existed${site && ` at ${site}`}. No second case was made.`);
            setNotice({ ok: !needs_staff?.length, caseId: created ? case_id : undefined, startedAt: { key, site: site_code },
              text: needs_staff?.length ? `${text} ${staffingWarning(needs_staff, th)}` : text });
            void refresh();
          }}
        />
      )}

      <div className={tabs.length > 3 ? "grid grid-cols-2 gap-2" : "flex flex-wrap gap-2"} role="group" aria-label={tx("เลือกรายการ", "Choose a list")}>
        {tabs.map(([value, label]) => (
          <button key={value} type="button" aria-pressed={view === value} onClick={() => show(value)}
            className={`cl-btn flex-auto justify-center! ${view === value ? "border-[var(--ring)]! bg-[var(--card)]! underline underline-offset-4" : ""}`}>
            {label}
          </button>
        ))}
      </div>

      {view !== "team" && banner}
      {notice?.undo && !noticeOnCard && <UndoDone key={`${notice.undo.id}-${notice.undo.attempt}`} item={notice.undo} disabled={!!acting} onUndo={(notDone) => undo(notice.undo!, notDone)} />}
      {notice?.caseId && (
        <button type="button" className="cl-btn w-full! justify-center!" onClick={() => show("cases", notice.caseId)}>{tx("ยกเลิกเคสนี้", "Cancel this case")}</button>
      )}

      {view === "cases" ? (
        <MyWorkCases key={cancelling} scope={scope} first={cancelling} asOf={data?.as_of} onDenied={forget} onResult={(text, ok) => {
          if (receivedOn !== generation.current) { void refresh(); return; }
          setCancelling(null);
          setNotice({ ok, text });
          void queryClient.invalidateQueries({ queryKey: ["workflow", "cases"] });
          void refresh();
        }} />
      ) : view === "team" ? (
        <MyWorkTeam scope={scope} message={banner} onDenied={forget} onMissing={missing} onPassed={(text) => { setNotice({ ok: true, text }); void refresh(); }} />
      ) : <>
      {old && (
        <div className="cl-auth-alert cl-row justify-between" role="status" data-testid="my-work-old">
          <span>
            <strong>{tx("รายการนี้อาจไม่ใช่ล่าสุด", "This list may be out of date.")}</strong>{" "}
            {tx(`ข้อมูลเมื่อ ${clock(data.as_of, data.as_of, th)}`, `Last updated ${clock(data.as_of, data.as_of, th)}.`)}{" "}
            {!online && tx("ตอนนี้ไม่มีสัญญาณ", "You are offline.")}
          </span>
          <button type="button" className="cl-btn" onClick={() => void list.refetch()}>{tx("ลองใหม่", "Try again")}</button>
        </div>
      )}

      {!data ? (
          list.isError ? (
            <div className="cl-card cl-row" role="alert">
              <span>{tx("โหลดรายการงานไม่ได้", "Could not load your work.")}</span>
              <button type="button" className="cl-btn" onClick={() => void list.refetch()}>{tx("ลองใหม่", "Try again")}</button>
            </div>
          ) : <p role="status" className="cl-page-sub">{tx("กำลังโหลดงาน…", "Loading work…")}</p>
        )
        : <>
        <MayBeCut count={data.items.length} limit={LIMITS.work} />
        {(listed.length > MANY || (!!listed.length && options.data?.many_cases)) && <Find label={tx("หาเลขที่", "Find a number")} value={wanted} onChange={setWanted} list={cards} />}
        {onlyMine && held > 1 && (givingBack ? (
          <GiveBackAll count={held} busy={giveBackAll.isPending} onYes={() => giveBackAll.mutate()} onNo={() => setGivingBack(false)} />
        ) : (
          <button type="button" className="cl-btn w-full! justify-center!" onClick={() => { setNotice(null); setGivingBack(true); }}>
            {tx(`คืนงานทั้งหมดของฉัน (${held})`, `Give back all my work (${held})`)}
          </button>
        ))}
        {wanted && !items.length && listed.length ? <p role="status" className="cl-card m-0">{tx("ไม่พบเลขนี้ในงานของคุณ", "None of your work has this number.")}</p>
        : !items.length ? (
          <div className="cl-card grid gap-3" data-testid="my-work-empty">
            <p className="m-0" role="status">{onlyMine
              ? tx("คุณยังไม่ได้รับงานไว้", "You have not taken any work.")
              : tx("ตอนนี้ไม่มีงานรอ", "Nothing is waiting right now.")}</p>
            {onlyMine && <button type="button" className="cl-btn" onClick={() => show("all")}>{tx("ดูงานทั้งหมด", "See all work")}</button>}
          </div>
        )
        : (
          <ul ref={cards} className="m-0 list-none space-y-3 p-0" aria-label={tabs[onlyMine ? 1 : 0][1]}>
            {items.map((item) => (
              <WorkCard key={`${item.id}-${item.attempt}-${item.can_pass}-${item.can_finish}-${item.handover?.reversed?.reason}-${item.moved?.event_id ?? !!item.cancelled}`} item={item} asOf={data.as_of} old={old} saving={acting === item.id}
                message={noticeOnCard && notice?.id === item.id ? <NoticeLine notice={notice} /> : null}
                onMissing={missing}
                mainRef={(el) => { if (el) mainButtons.current.set(item.id, el); else mainButtons.current.delete(item.id); }}
                onPassed={(text) => { setNotice({ id: item.id, ok: true, text }); void refresh(); }}
                act={(run, success) => void act(item, run, success)} />
            ))}
          </ul>
        )}
        </>}
      {data && !old && <p className="cl-page-sub">{tx("อัปเดต", "Updated")} {clock(data.as_of, data.as_of, th)}</p>}
      </>}
    </section>
  );
}

function NoticeLine({ notice, ref }: { notice: Notice; ref?: React.Ref<HTMLParagraphElement> }) {
  return (
    <p ref={ref} tabIndex={-1} role={notice.ok ? "status" : "alert"} className="cl-auth-alert m-0 text-[length:var(--fs-body)]!" data-testid="my-work-notice">
      {notice.text}
    </p>
  );
}

function GiveBackAll({ count, busy, onYes, onNo }: { count: number; busy: boolean; onYes: () => void; onNo: () => void }) {
  const th = useI18n().locale === "th";
  const id = useId();
  const question = useRef<HTMLParagraphElement>(null);
  useEffect(() => question.current?.focus(), []);
  return (
    <div role="group" aria-labelledby={id} className="cl-card grid gap-2">
      <p ref={question} id={id} tabIndex={-1} className="m-0 font-semibold">{th ? `คืนงานที่คุณรับไว้ทั้ง ${count} งานให้ทีมใช่ไหม` : `Give all ${count} pieces of work you hold back to the team?`}</p>
      <p className="m-0">{th ? "ผู้รับงานต่อจะต้องตรวจการรับเงินและการส่งเคลมใน HIS" : "The next person must check the HIS for payments and claims."}</p>
      <button type="button" aria-disabled={busy} className="cl-btn w-full! justify-center!" onClick={() => { if (!busy) onYes(); }}>{th ? `ใช่ คืน ${count} งาน` : `Yes, give back ${count}`}</button>
      <button type="button" className="cl-btn w-full! justify-center! border-dashed!" onClick={onNo}>{th ? "ย้อนกลับ" : "Back"}</button>
    </div>
  );
}

function WorkCard({ item, asOf, old, saving, message, mainRef, onPassed, onMissing, act }: {
  item: WorkItem & { needsRefresh?: boolean };
  asOf: string;
  old: boolean;
  saving: boolean;
  message: ReactNode;
  mainRef: (el: HTMLElement | null) => void;
  onPassed: (text: string) => void;
  onMissing: (id: string, text: string) => void;
  act: (run: Action, success: Success) => void;
}) {
  const { locale } = useI18n();
  const access = useAccess();
  const th = locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const [asking, setAsking] = useState<"back" | "problem" | "pass" | "release" | null>(null);
  const question = useRef<HTMLParagraphElement>(null);
  const main = useRef<HTMLElement | null>(null);
  const closed = useRef(false);
  const ids = useId();
  useEffect(() => {
    if (asking) question.current?.focus(); // "pass" focuses its own question
    else if (closed.current) main.current?.focus();
    closed.current = !!asking;
  }, [asking]);

  // Only a person holding the item, or able to take it, acts on it; a supervisor sees a late item to follow it up.
  const holds = item.mine && item.can_finish;
  // With several results the results are the buttons: no Done to press first.
  const results = holds && item.outcomes.length > 1;
  const canReturn = !!item.problem_reason && !item.link && (holds || item.can_take);
  const setMain = (el: HTMLElement | null) => { main.current = el; mainRef(el); };
  const sendBack = item.recheck ? item.outcomes.find((o) => o.key === "send_back") : undefined;
  const finish = (outcome?: WorkItem["outcomes"][number], why?: BackReason) => {
    if (outcome && outcome === sendBack && !why) return setAsking("back");
    setAsking(null);
    const result = outcome && item.outcomes.length > 1 ? (th ? outcome.name_th : outcome.name_en) : tx("เสร็จแล้ว", "done");
    act(() => finishWork(item, outcome?.key, why), ({ passed_to }) => `${itemName(item, th)}: ${result}${passed_to
      ? tx(` งานกลับมาเกินจำนวนรอบ จึงส่งให้${passed_to.role_th}แล้ว`, `. It has come back too often, so it went to: ${passed_to.role_en}.`) : ""}`);
  };
  const report = (reason: ProblemReason) => {
    setAsking(null);
    act(() => reportWorkProblem(item, reason), tx("แจ้งปัญหาแล้ว ส่งให้หัวหน้าแล้ว", "Problem reported. It has gone to the supervisor."));
  };

  const handover = item.handover;
  const reversedWhy = REVERSE_REASONS[item.step_key]?.[handover?.reversed?.reason ?? ""]?.[locale];
  const person = (name: string | null) => name ?? tx("ไม่มีชื่อในระบบ", "no name on record");
  const describedBy = `${ids}-step ${ids}-ref`;
  const gone = item.cancelled;
  const { moved } = item;
  const payment = item.step_key === "collect";
  const financial = !gone && !moved && !item.link && (payment || item.step_key === "send");
  const reason = handover?.reversed?.reason;
  const checkFirst = financial && (holds || item.can_take) && item.attempt > 0;
  const actionDescription = checkFirst ? `${describedBy} ${ids}-check` : describedBy;
  const correction = financial && reason === "to_correct";
  const giveBack = (notDone?: boolean) => {
    setAsking(null);
    act(() => releaseWork(item, notDone), ({ alone }) => alone
      ? tx("คืนงานแล้ว แต่ไม่มีคนอื่นในสาขานี้ทำได้ แจ้งหัวหน้า", "Given back, but nobody else at this branch can do it. Tell your supervisor.")
      : tx("คืนงานให้ทีมแล้ว", "Given back to the team."));
  };
  const choices = asking === "release" ? [
    { key: "checked", label: payment ? tx("ตรวจ HIS แล้ว ยังไม่ได้รับเงิน", "I checked the HIS. No money was taken.") : tx("ตรวจ HIS แล้ว ยังไม่ได้ส่งเคลม", "I checked the HIS. The claim was not sent."), pick: () => giveBack(true) },
    { key: "unchecked", label: tx("คืนงานให้ทีมตรวจ HIS", "Give back for the team to check the HIS"), pick: () => giveBack(false) },
  ] : asking === "back"
    ? (Object.keys(BACK_REASONS) as BackReason[]).map((key) => ({ key, label: BACK_REASONS[key][locale], pick: () => finish(sendBack, key) }))
    : (Object.keys(PROBLEM_REASONS) as ProblemReason[]).map((key) => ({ key, label: PROBLEM_REASONS[key][locale], pick: () => report(key) }));

  if (item.needsRefresh) return (
    <li className="cl-card min-w-0 grid gap-3" aria-labelledby={describedBy} data-testid={`work-${item.id}`}>
      <ItemHead item={item} id={ids} />
      <p ref={setMain} tabIndex={-1} role="alert" className="cl-auth-alert m-0">
        {tx("หยุดทำงานนี้ไว้ก่อน รอให้โหลดรายการล่าสุดได้แล้วตรวจอีกครั้ง", "Stop this work for now. Check the latest list once it loads.")}
      </p>
    </li>
  );

  if (item.undo_until) return (
    <li tabIndex={-1} className="cl-card min-w-0 grid gap-3" aria-labelledby={describedBy} aria-busy={saving} data-testid={`work-${item.id}`}>
      <ItemHead item={item} id={ids} />
      <p className="m-0">{tx(`คุณกดเสร็จแล้ว เลิกทำได้ถึง ${clock(item.undo_until, asOf, th)}`, `You finished this. You can undo this until ${clock(item.undo_until, asOf, th)}.`)}</p>
      {message}
      <UndoDone item={item} disabled={saving} onUndo={(notDone) => act(() => undoWork(item, notDone), tx("เลิกทำแล้ว งานนี้ยังเป็นของคุณ", "Undone. You still have this work."))} />
    </li>
  );

  return (
    <li tabIndex={-1} className="cl-card min-w-0 grid gap-3" aria-labelledby={describedBy} aria-busy={saving} data-testid={`work-${item.id}`}>
      <ItemHead item={item} id={ids} />

      {gone && (
        <div className="grid gap-1 [overflow-wrap:anywhere]">
          <ul className="m-0 list-none p-0"><Flag icon={<Ban size={14} aria-hidden />} tone="text-[var(--danger)]!">{tx("เคสนี้ยกเลิกแล้ว", "This case was cancelled")}</Flag></ul>
          <p className="m-0"><strong>{tx(`ยกเลิกโดย ${person(gone.name)} เวลา ${clock(gone.at, asOf, th)}`, `Cancelled by ${person(gone.name)}, ${clock(gone.at, asOf, th)}`)}</strong>
            {` · ${CANCEL_REASONS[gone.reason][locale]}`}</p>
          <p className="m-0">{item.step_key === "collect" ? tx("ถ้ารับเงินแล้ว ตรวจเรื่องคืนเงินใน HIS", "If money was taken, check the refund in the HIS.")
            : item.status === "done" ? tx("เคลมนี้ส่งไปแล้ว ตรวจว่าต้องแจ้งบริษัทประกันหรือไม่", "This claim was sent. Check whether the insurer must be told.")
            : tx("หยุดทำงานนี้ได้เลย", "You can stop this work.")}</p>
        </div>
      )}
      {!gone && <ItemFlags item={item} />}

      {moved && (
        <div className="grid gap-1 [overflow-wrap:anywhere]">
          <ul className="m-0 list-none p-0"><Flag icon={<UserRoundX size={14} aria-hidden />}>{tx("งานนี้ไม่ได้อยู่กับคุณแล้ว", "You no longer have this work")}</Flag></ul>
          <p className="m-0">{moved.waits_for
            ? tx(`หยุดทำงานนี้ไว้ก่อน ${person(moved.name)} ย้อนขั้น “${moved.waits_for.step_th}” เวลา ${clock(moved.at, asOf, th)} งานจะกลับมาเมื่อขั้นนั้นเสร็จ`,
              `Stop this work for now. ${person(moved.name)} reversed “${moved.waits_for.step_en}”, ${clock(moved.at, asOf, th)}. It comes back when that step is done.`)
            : moved.to === null
            ? tx(`${person(moved.name)} คืนงานนี้ให้ทีม เวลา ${clock(moved.at, asOf, th)}`, `${person(moved.name)} gave this back to the team, ${clock(moved.at, asOf, th)}`)
            : tx(`${person(moved.name)} ส่งต่อให้ ${moved.to || "คนอื่น"} เวลา ${clock(moved.at, asOf, th)}`, `${person(moved.name)} handed this to ${moved.to || "someone else"}, ${clock(moved.at, asOf, th)}`)}</p>
        </div>
      )}
      {!gone && !moved && handover && (handover.reversed || handover.given || handover.answers.length > 0 || handover.back || handover.from.length > 0) && (
        <div className="grid gap-1 [overflow-wrap:anywhere]" data-testid="handover">
          {handover.reversed && <p className="m-0"><strong>{tx(`${person(handover.reversed.name)} ย้อนงานที่กดเสร็จไว้ เวลา ${clock(handover.reversed.at, asOf, th)}`, `${person(handover.reversed.name)} reversed Done, ${clock(handover.reversed.at, asOf, th)}`)}</strong>
            {reversedWhy && ` · ${reversedWhy}`}</p>}
          {handover.given && <p className="m-0"><strong>{tx(`${person(handover.given.name)} ส่งต่อให้คุณ เวลา ${clock(handover.given.at, asOf, th)}`, `Handed to you by ${person(handover.given.name)}, ${clock(handover.given.at, asOf, th)}`)}</strong></p>}
          {handover.answers.map((a) => <p key={a.name_en} className="m-0">{th ? a.name_th : a.name_en}: <strong>{a.value ? tx("ใช่", "yes") : tx("ไม่ใช่", "no")}</strong></p>)}
          {handover.back && (
            <p className="m-0">
              <strong>{tx(`ส่งกลับโดย ${person(handover.back.name)} เวลา ${clock(handover.back.at, asOf, th)}`, `Sent back by ${person(handover.back.name)}, ${clock(handover.back.at, asOf, th)}`)}</strong>
              {" · "}{[th ? handover.back.step_th : handover.back.step_en, th ? handover.back.outcome_th : handover.back.outcome_en].filter(Boolean).join(": ")}
              {handover.back.reason && ` · ${tx("เหตุผล", "Reason")}: ${BACK_REASONS[handover.back.reason][locale]}`}
            </p>
          )}
          {handover.from.length > 0 && <>
            <p id={`${ids}-from`} className="cl-page-sub m-0!">{tx("ขั้นก่อนหน้า ทำเสร็จโดย", "Finished before this")}</p>
            <ul className="m-0 list-none p-0" aria-labelledby={`${ids}-from`}>
              {handover.from.map((f, i) => <li key={i}>{th ? f.step_th : f.step_en}: {person(f.name)}, {clock(f.at, asOf, th)}</li>)}
            </ul>
          </>}
        </div>
      )}

      {!gone && (!moved || item.can_take) && <DueLine item={item} asOf={asOf} old={old} />}
      {!item.mine && !item.link && !item.can_take && !item.moved && <HolderLine item={item} />}
      {checkFirst ? (
        <p id={`${ids}-check`} className="m-0 font-semibold">{correction
          ? tx("ตรวจรายการเดิมใน HIS ก่อนแก้ไข", "Check the original record in the HIS before correcting it.")
          : payment
          ? tx("ตรวจใน HIS ก่อนว่ารับเงินแล้วหรือยัง เพื่อไม่ให้รับเงินซ้ำ", "Check the HIS before collecting payment to avoid charging twice.")
          : tx("ตรวจใน HIS ก่อนว่าส่งเคลมแล้วหรือยัง เพื่อไม่ให้ส่งเคลมซ้ำ", "Check the HIS before sending the claim to avoid sending it twice.")}</p>
      ) : item.place === "his" && holds && <p className="cl-page-sub">{tx("ทำใน HIS ก่อน แล้วกดเสร็จที่นี่", "Do it in the HIS first, then press Done here.")}</p>}

      {message}

      {asking === "pass" ? <PassOn item={item} onMissing={onMissing} onPassed={(text) => { closed.current = false; setAsking(null); onPassed(text); }} onBack={() => setAsking(null)} />
      : asking ? (
        <div role="group" aria-labelledby={`${ids}-ask`} className="grid gap-2">
          <p ref={question} id={`${ids}-ask`} tabIndex={-1} className="m-0 font-semibold">
            {asking === "release" ? tx(`คืนงาน ${item.reference} ให้ทีมอย่างไร`, `How should ${item.reference} go back to the team?`)
              : asking === "back" ? tx("ส่งกลับเพราะอะไร", "Why is it going back?") : tx("ติดปัญหาอะไร", "What is the problem?")}
          </p>
          {choices.map((c) => <button key={c.key} type="button" className="cl-btn w-full! justify-center!" onClick={c.pick}>{c.label}</button>)}
          <button type="button" className="cl-btn w-full! justify-center! border-dashed!" onClick={() => setAsking(null)}>{asking === "release" ? tx("ยกเลิก", "Cancel") : tx("ย้อนกลับ", "Back")}</button>
        </div>
      ) : (
        <div className="grid gap-2">
          {item.link ? (access.canPath(item.link) ? (
            <Link ref={setMain as never} to={item.link as never} aria-describedby={describedBy}
              className="cl-btn cl-btn-primary min-h-[52px]! w-full! justify-center!">{tx("เปิดรายการ", "Open record")}</Link>
          ) : <p className="m-0">{tx("คุณยังไม่มีสิทธิ์เปิดรายการนี้ แจ้งผู้ดูแลระบบ", "You cannot open this record yet. Ask an administrator.")}</p>
          ) : gone ? (
            <button ref={setMain} type="button" aria-describedby={describedBy} aria-disabled={saving} className="cl-btn w-full! justify-center!"
              onClick={() => act(() => confirmCancelledWork(item), tx("รับทราบแล้ว", "Confirmed."))}>{tx("รับทราบ", "Got it")}</button>
          ) : results ? (
            <div role="group" aria-labelledby={`${ids}-ask`} className="grid gap-2">
              <p ref={setMain} id={`${ids}-ask`} tabIndex={-1} className="m-0 font-semibold">{tx("ผลเป็นอย่างไร", "What was the result?")}</p>
              {item.outcomes.map((o) => (
                <button key={o.key} type="button" aria-describedby={actionDescription} aria-disabled={saving} className="cl-btn min-h-[52px]! w-full! justify-center! [overflow-wrap:anywhere]" onClick={() => finish(o)}>
                  {th ? o.name_th : o.name_en}
                </button>
              ))}
            </div>
          ) : (item.can_take || holds) && (
            <button key="main" ref={setMain} type="button" aria-describedby={actionDescription} aria-disabled={saving}
              className="cl-btn cl-btn-primary min-h-[52px]! w-full! justify-center!"
              onClick={() => holds
                ? finish(item.outcomes[0])
                : act(() => takeWork(item), tx("รับงานแล้ว", "You have this work."))}>
              {saving ? tx("กำลังบันทึก…", "Saving…") : holds ? tx("เสร็จแล้ว", "Done") : tx("รับงาน", "Take")}
            </button>
          )}
          {moved && !gone && (
            <button ref={item.can_take ? undefined : setMain} type="button" aria-describedby={describedBy} aria-disabled={saving} className="cl-btn w-full! justify-center!"
              onClick={() => act(() => confirmCancelledWork(item), tx("รับทราบแล้ว", "Confirmed."))}>{tx("รับทราบ", "Got it")}</button>
          )}
          {!item.link && !gone && !moved && (holds || canReturn || item.can_pass) && (
            <div className="flex flex-wrap gap-2">
              {canReturn ? (
                <button type="button" className="cl-btn flex-auto justify-center!" aria-describedby={describedBy}
                  onClick={() => act(() => returnWork(item), tx("ส่งกลับทีมเดิมแล้ว", "Sent back to the first team."))}>
                  {tx("ส่งกลับทีมเดิม", "Send back")}
                </button>
              ) : holds && (
                <button type="button" className="cl-btn flex-auto justify-center!" aria-describedby={describedBy}
                  onClick={() => setAsking("problem")}>{tx("ติดปัญหา", "Problem")}</button>
              )}
              {holds && (
                <button type="button" className="cl-btn flex-auto justify-center!" aria-describedby={correction ? `${describedBy} ${ids}-release` : describedBy}
                  onClick={() => financial && !correction ? setAsking("release") : giveBack()}>
                  {tx("คืนงาน", "Give back")}
                </button>
              )}
              {item.can_pass && <button type="button" className="cl-btn flex-auto justify-center!" aria-describedby={describedBy} onClick={() => setAsking("pass")}>{tx("ส่งต่อ", "Hand over")}</button>}
            </div>
          )}
          {correction && holds && <p id={`${ids}-release`} className="cl-page-sub m-0!">{tx("คืนงานเพื่อให้ทีมแก้ไขรายการเดิม", "Give back sends this item to the team for correction.")}</p>}
        </div>
      )}
    </li>
  );
}
