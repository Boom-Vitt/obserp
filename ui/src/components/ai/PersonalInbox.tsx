import { lazy, Suspense, useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Inbox, RefreshCw, X } from "lucide-react";
import { fetchJSON, HttpError } from "../../lib/api";
import { counted, displayTitle, inboxRows, isWorkEvent, itemKey, pending, unread, type InboxItem, type Routine } from "../../lib/personalInbox";
import type { WorkItem } from "../../lib/workflow";
import { MY_WORK_KEY, type WorkTarget } from "../../routes/workflow/useMyWork";
import { useWorkPush } from "./WorkPush";
import { useInboxAlerts } from "./InboxAlerts";
import "./personalInbox.css";

const Schedule = lazy(() => import("./RoutineSchedule"));
const Approval = lazy(() => import("./ApprovalCard").then(m => ({default: m.AiApprovalQueue})));
const base = "/api/v2/ai/";
type Props = {
  th: boolean;
  bots: { id: string; name: string }[];
  active?: string;
  harness: boolean;
  reminders?: () => void;
  aiInbox?: boolean;
  myWork?: (item?: WorkTarget) => void;
  work?: WorkItem[];
  leave?: () => void;
  /** Open work in My work that this person can act on. */
  workWaiting?: number;
  routineSearch?: string;
  openAssistant?: (id: string) => void;
};

function useItems<T>(scope: string, path: string, enabled = true) {
  return useQuery({
    queryKey: ["personal-inbox", scope, path],
    queryFn: async ({ signal }) => {
      const result = await fetchJSON<{items: T[]}>(base + path, { signal, cache: "no-store" });
      if (!Array.isArray(result.items)) throw new Error("Invalid inbox");
      return result.items;
    },
    enabled, retry: false, gcTime: 0, staleTime: 0,
    refetchInterval: 60000, refetchOnReconnect: "always", refetchOnWindowFocus: "always",
  });
}

// Compare attempts, not totals. Taking a queued task retains its attempt, a handoff changes it.
function useArrivals(work: WorkItem[] | undefined, open: boolean) {
  const previous = useRef<Map<string, number> | undefined>(undefined);
  const [fresh, setFresh] = useState<WorkTarget[]>([]);
  useEffect(() => {
    const prior = previous.current;
    previous.current = work && new Map(work.map(i => [i.id, i.attempt]));
    if (!work || !prior || open) { setFresh([]); return; }
    setFresh(old => work.filter(i => prior.get(i.id) !== i.attempt || old.some(t => t.id === i.id && t.attempt === i.attempt))
      .map(({id, attempt}) => ({id, attempt})));
  }, [work, open]);
  return { fresh, dismiss: () => setFresh([]) };
}

export default function PersonalInbox({ th, bots, active, harness, reminders, aiInbox = true, myWork, work, workWaiting = work?.length ?? 0, leave, routineSearch, openAssistant }: Props) {
  const scope = useId();
  const cache = useQueryClient();
  const tx = (thai: string, english: string) => th ? thai : english;
  const label = tx("กล่องข้อความ", "Inbox");
  const routines = tx("งานประจำ", "Routines");
  const [open, setOpen] = useState(false);
  const [schedule, setSchedule] = useState<{bot?: string; id?: string}>();
  const [approval, setApproval] = useState("");
  const dialog = useRef<HTMLDialogElement>(null);
  const inbox = useItems<InboxItem>(scope, "inbox", aiInbox);
  const { fresh, dismiss } = useArrivals(work, open);
  const [checking, setChecking] = useState(false);
  const runs = useItems<Routine>(scope, "routines", open && !!schedule);
  const denied = inbox.error instanceof HttpError && [401, 403].includes(inbox.error.status);
  const personal = aiInbox && !denied;
  const push = useWorkPush(th, myWork ? item => {
    dialog.current?.close();
    setOpen(false);
    myWork(item);
  } : undefined);
  const alerts = useInboxAlerts(personal && inbox.isSuccess ? inbox.data : work ? [] : undefined, th, denied && !work, push.enrolled);
  useEffect(() => { if (!personal) setSchedule(undefined); }, [personal]);
  // A URL alone cannot choose an assistant. Require both a visible digest and current assignment.
  const opened = useRef("");
  useEffect(() => {
    if (!routineSearch) { opened.current = ""; return; }
    if (!personal || !openAssistant || opened.current === routineSearch || !inbox.isSuccess) return;
    const params = new URLSearchParams(routineSearch);
    const bot = params.get("bot_id");
    const id = params.get("routine_id");
    if (bot && id && bots.some(b => b.id === bot) &&
        inbox.data.some(i => i.kind === "routine" && i.bot_id === bot && i.routine_id === id)) {
      opened.current = routineSearch;
      openAssistant(bot);
    }
  }, [personal, routineSearch, openAssistant, bots, inbox.data, inbox.isSuccess]);
  const query = schedule ? runs : inbox;
  const rows = personal && inbox.isSuccess ? inboxRows(inbox.data) : [];
  const unreadRows = rows.filter(unread);
  const waiting = rows.filter(pending).length + workWaiting;
  const approvals = rows.filter(i => i.kind === "approval").length;
  const tasks = waiting - approvals;
  const count = rows.filter(counted).length + waiting;
  const summary = [
    tx(`ยังไม่อ่าน ${unreadRows.length}`, `${unreadRows.length} unread`),
    tasks && tx(`งานค้าง ${tasks}`, `${tasks} pending ${tasks === 1 ? "task" : "tasks"}`),
    approvals && tx(`คำขอ AI รออนุมัติ ${approvals}`, `${approvals} AI ${approvals === 1 ? "request" : "requests"} awaiting approval`),
  ].filter(Boolean).join(" · ");
  const loading = tx("กำลังโหลด…", "Loading…");
  const refresh = tx("โหลดใหม่", "Refresh");
  const read = useMutation({
    networkMode: "always",
    mutationFn: (id: string) => fetchJSON(base + "inbox/read", {method:"POST", body: JSON.stringify({id})}),
    onSuccess: () => inbox.refetch(),
  });
  // Only up to the newest one on the screen: what arrives meanwhile stays unread.
  const readAll = useMutation({
    networkMode: "always",
    mutationFn: () => fetchJSON(base + "inbox/read-all", {method:"POST", body: JSON.stringify({
      until: unreadRows.reduce((a, b) => Date.parse(a.created_at) >= Date.parse(b.created_at) ? a : b).created_at})}),
    onSuccess: () => inbox.refetch(),
  });
  function reload() {
    if (personal) void inbox.refetch();
    if (myWork) {
      setChecking(true);
      void cache.refetchQueries({ queryKey: MY_WORK_KEY, type: "active" }).finally(() => setChecking(false));
    }
  }
  function showInbox() {
    setSchedule(undefined);
    setApproval("");
    read.reset();
    readAll.reset();
    setOpen(true);
    reload();
  }
  useEffect(() => {
    const back = (e: Event) => {
      if (!dialog.current?.open) return;
      e.preventDefault();
      dialog.current.close();
    };
    window.addEventListener("obserp:open-inbox", showInbox);
    window.addEventListener("obserp:native-back", back, true);
    return () => {
      window.removeEventListener("obserp:open-inbox", showInbox);
      window.removeEventListener("obserp:native-back", back, true);
    };
  }, [personal, myWork]);
  useEffect(() => { if (open) dialog.current?.showModal(); }, [open]);
  const date = (iso: string) => new Date(iso).toLocaleString(th ? "th-TH" : "en-GB",
    {timeZone:"Asia/Bangkok", dateStyle:"medium", timeStyle:"short"});
  const labels = {
    approval: tx("อนุมัติ", "Approval"), notification: tx("แจ้งเตือน", "Notification"),
    routine: routines, work: tx("งานของฉัน", "My work"), reminder: tx("เตือนความจำ", "Reminder"),
  };
  const buttonLabel = (personal && inbox.isSuccess) || work ? label + " · " + summary : label;
  if (!personal && !work) return null;
  const arrival = fresh.filter(t => work?.some(i => i.id === t.id && i.attempt === t.attempt));
  return <>
    <button type="button" className="cl-exec-icon-btn cl-personal-trigger" aria-label={buttonLabel}
      title={buttonLabel} aria-haspopup="dialog" onClick={showInbox}>
      <Inbox size={20} aria-hidden />
      {count > 0 && <b>{count > 99 ? "99+" : count}</b>}
    </button>
    {!open && arrival.length > 0 && myWork && createPortal(
      <div className="cl-toast-stack" role="status">
        <div className="cl-toast flex items-center gap-2">
          <button type="button" className="cl-btn min-h-11" onClick={() => {
            dismiss();
            if (arrival.length === 1) myWork(arrival[0]); else showInbox();
          }}>
            {tx(`มีงานใหม่ ${arrival.length} งาน`, `New work (${arrival.length})`)} · {arrival.length === 1 ? tx("เปิดงาน", "Open task") : label}
          </button>
          <button type="button" className="cl-btn min-h-11 min-w-11" aria-label={tx("ปิดการแจ้งเตือนนี้", "Dismiss alert")} onClick={dismiss}><X size={18}/></button>
        </div>
      </div>, document.body)}
    {open && createPortal(<dialog className="cl-personal" aria-label={label} ref={dialog}
      onClose={() => setOpen(false)}>
      <header>
        <div className="pi-actions">
          <button type="button" aria-pressed={!schedule} onClick={showInbox}>{label}</button>
          {personal && <button type="button" aria-pressed={!!schedule} onClick={() => setSchedule({bot:active})}>{routines}</button>}
          <button type="button" aria-label={refresh} disabled={query.isFetching || checking} onClick={() => schedule ? void runs.refetch() : reload()}><RefreshCw size={17}/></button>
          <button type="button" aria-label={tx("ปิด","Close")} onClick={() => dialog.current?.close()}><X size={19}/></button>
        </div>
        <small>{work || (personal && inbox.isSuccess) ? summary + " · " : ""}{tx("เวลากรุงเทพฯ", "Bangkok time")}</small>
      </header>
      <section key={schedule ? "schedule" : "inbox"}>
        {!schedule && <>
          {alerts}
          {push.controls}
          {!checking && myWork && !work && <p role="status">{tx("ยังโหลดงานไม่ได้ ลองโหลดใหม่", "Could not load your work. Try refreshing.")}</p>}
          {checking ? <p role="status">{loading}</p> : work?.map(i =>
            <button key={i.id} type="button" className="cl-btn" onClick={() => { dialog.current?.close(); myWork?.(i); }}>
              {tx("เปิดงาน", "Open task")} · {th ? i.step_th : i.step_en} · {i.reference}
            </button>)}
          {myWork && workWaiting > 0 && <button type="button" className="cl-btn" onClick={() => {dialog.current?.close(); myWork();}}>
            {tx(`งานของฉัน ${workWaiting} งานรอคุณ`, `My work: ${workWaiting} waiting for you`)}</button>}
          {!checking && (!myWork || work) && !workWaiting && !rows.length && (!personal || inbox.isSuccess) && <p role="status">{tx("ไม่มีรายการในขณะนี้", "Your inbox is empty.")}</p>}
        </>}
        {!personal ? null : query.isPending ? <p role="status">{query.isPaused ? tx("รอเชื่อมต่อ", "Waiting for connection") : loading}</p>
        : query.isError ? <p role="alert">{tx("โหลดไม่ได้ ลองโหลดใหม่", "Could not load. Try refreshing.")}</p>
        : schedule ? <Suspense fallback={loading}>
          <Schedule th={th} bots={bots} initial={schedule} items={runs.data ?? []} harness={harness}
            date={date} refresh={() => Promise.all([runs.refetch(), inbox.refetch()])}/>
        </Suspense> : <>
          {leave && rows.some(i => i.link === "/self-service") && <small>
            {tx("กด “เปิดคำขอ” เพื่อดูรายการที่ยังรอคุณพิจารณาและสถานะคำขอของคุณ", "Open requests to see decisions still waiting for you and the status of your own requests.")}
          </small>}
          {unreadRows.length > 1 && <button type="button" className="cl-btn" aria-disabled={readAll.isPending}
            onClick={() => { if (!readAll.isPending) readAll.mutate(); }}>{tx(`อ่านแล้วทั้งหมด (${unreadRows.length})`, `Mark all read (${unreadRows.length})`)}</button>}
          {readAll.isError && <p role="alert">{tx("บันทึกไม่ได้ ลองอีกครั้ง", "Could not mark as read. Try again.")}</p>}
          {rows.map(i => {
            const bot = bots.find(b => b.id === i.bot_id);
            return <article key={itemKey(i)} data-unread={unread(i)}>
              <small>{labels[i.kind]}{bot && " · " + bot.name} · {date(i.due_at || i.created_at)}
                {unread(i) && tx(" · ยังไม่อ่าน", " · Unread")}{i.read_at && tx(" · อ่านแล้ว", " · Read")}</small>
              <strong>{displayTitle(i, th)}</strong>
              <div className="pi-actions">
                {i.kind === "approval" && !harness && <button className="cl-btn" aria-expanded={approval === i.id}
                  onClick={() => setApproval(approval === i.id ? "" : i.id)}>{tx("ดูคำขอ", "Review request")}</button>}
                {bot && i.kind === "routine" && openAssistant && <button className="cl-btn"
                  onClick={() => {dialog.current?.close(); openAssistant(bot.id);}}>{tx("เปิดผู้ช่วย", "Open assistant")}</button>}
                {bot && i.kind === "routine" && <button className="cl-btn" onClick={() => setSchedule({bot:bot.id,id:i.routine_id})}>{routines}</button>}
                {myWork && isWorkEvent(i) && <button className="cl-btn" onClick={() => {dialog.current?.close(); myWork();}}>{tx("เปิดงานของฉัน", "Open my work")}</button>}
                {leave && i.link === "/self-service" && <button className="cl-btn" onClick={() => {
                  dialog.current?.close();
                  void cache.invalidateQueries({ queryKey: ["ess", "me"] });
                  leave();
                }}>{tx("เปิดคำขอ", "Open requests")}</button>}
                {reminders && i.link === "/reminders" && <button className="cl-btn" onClick={() => {dialog.current?.close(); reminders();}}>{tx("เปิดรายการเตือน", "View reminders")}</button>}
                {unread(i) && <button className="cl-btn" disabled={read.isPending}
                  onClick={() => read.mutate(i.id)}>{tx("ทำเครื่องหมายว่าอ่านแล้ว", "Mark as read")}</button>}
              </div>
              {read.isError && read.variables === i.id && <p role="alert">{tx("บันทึกไม่ได้ ลองอีกครั้ง", "Could not mark as read. Try again.")}</p>}
              {approval === i.id && i.kind === "approval" && !harness && <Suspense fallback={loading}>
                <Approval onlyId={i.id} onDecided={() => void inbox.refetch()}/>
              </Suspense>}
            </article>;
          })}
        </>}
      </section>
    </dialog>, document.body)}
  </>;
}
