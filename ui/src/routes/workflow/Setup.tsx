import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useAccess, useAuthSession } from "../../components/AuthGate";
import { accountsQueryRoot, loadAccounts } from "../../lib/accountsApi";
import type { AccessRole } from "../../lib/access-roles";
import { useI18n } from "../../lib/i18n";
import { holdReload } from "../../lib/servedBuild";
import {
  clock, discardWorkflowDraft, fetchWorkflowDraft, fetchWorkflowSetup, PAUSE_REASONS, pauseWorkflow, publishWorkflow, saveWorkflowDraft, testWorkflow, workflowErrorText,
  type PauseReason, type WorkflowDefinition, type WorkflowDraft, type WorkflowRow, type WorkflowStep,
} from "../../lib/workflow";
import { SetupDesign } from "./SetupDesign";
import { SetupLive } from "./SetupLive";
import { SetupMeasure } from "./SetupMeasure";
import { nameOf, sameDefinition } from "./SetupModel";
import { SetupTest } from "./SetupTest";
import { workScope } from "./useMyWork";
import "./setup.css";

const LOAD = { networkMode: "always", retry: false } as const;
const isConflict = (error: unknown) => (error as { code?: unknown } | null)?.code === "draft_changed";

export default function WorkflowSetupPage() {
  const { ready, session } = useAuthSession();
  const access = useAccess();
  if (!ready || !session || !access.canPath("/workflows")) return null;
  const scope = workScope(session);
  return <WorkflowSetup key={scope} scope={scope} me={session.user_id ?? ""} />;
}

function WorkflowSetup({ scope, me }: { scope: string; me: string }) {
  const { locale, routeTitle } = useI18n();
  const th = locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const [chosen, setChosen] = useState("");
  const [dirty, setDirty] = useState(false);
  const [leaving, setLeaving] = useState<string | null>(null);
  const picker = useId();
  const setup = useQuery({
    queryKey: ["workflow", "setup", scope], queryFn: ({ signal }) => fetchWorkflowSetup(signal), ...LOAD, staleTime: 0,
  });
  const rows = setup.data?.workflows ?? [];
  const row = rows.find((w) => w.key === chosen) ?? rows[0];
  const choose = (key: string) => { setDirty(false); setChosen(key); };

  return (
    <section className="wfs-page grid min-w-0 gap-3" aria-labelledby="workflow-setup-title">
      <div className="cl-page-head">
        <h1 id="workflow-setup-title" className="cl-page-title" data-testid="page-title">{routeTitle("workflows")}</h1>
        {rows.length > 1 && row && (
          <div className="cl-row">
            <label htmlFor={picker}>{tx("ขั้นตอนงาน", "Workflow")}</label>
            <select id={picker} className="cl-select min-h-[44px]" value={row.key} data-testid="workflow-picker"
              onChange={(e) => (dirty ? setLeaving(e.target.value) : choose(e.target.value))}>
              {rows.map((w) => <option key={w.key} value={w.key}>{nameOf(w, th)}</option>)}
            </select>
          </div>
        )}
      </div>
      {row ? <Workflow key={row.key} row={row} scope={scope} me={me} onDirty={setDirty} />
        : setup.isPending ? <p role="status" className="cl-page-sub">{tx("กำลังโหลด…", "Loading…")}</p>
        : setup.isError ? <Failed error={setup.error} retry={() => void setup.refetch()} />
        : <p role="status" className="cl-card m-0">{tx("ยังไม่มีขั้นตอนงานให้ตั้งค่า", "There is no workflow to set up yet.")}</p>}
      {leaving && <Discard onDecision={(yes) => { if (yes) choose(leaving); setLeaving(null); }} />}
    </section>
  );
}

const TABS = [["design", "ออกแบบ", "Design"], ["test", "ทดสอบ", "Test"], ["live", "ใช้งานจริง", "Live"], ["measure", "วัดผล", "Measure"]] as const;

function Workflow({ row, scope, me, onDirty }: { row: WorkflowRow; scope: string; me: string; onDirty: (dirty: boolean) => void }) {
  const th = useI18n().locale === "th";
  const tx = (thai: string, english: string) => (th ? thai : english);
  const access = useAccess();
  const { session } = useAuthSession();
  const canEdit = access.can("workflows", "edit");
  const canApprove = access.can("workflows", "approve");
  const client = useQueryClient();
  const ids = useId();
  const [tab, setTab] = useState<(typeof TABS)[number][0]>("design");
  const [asking, setAsking] = useState<"publish" | "pause" | "discard" | "drop" | null>(null);
  const [why, setWhy] = useState<PauseReason | "">("");
  const [notice, setNotice] = useState<{ ok: boolean; text: string } | null>(null);
  // The draft the edits started from travels with them, so a newer draft is never overwritten unseen.
  const [edit, setEdit] = useState<{ base: string; definition: WorkflowDefinition } | null>(null);

  const draftKey = ["workflow", "draft", scope, row.key];
  const draft = useQuery({
    queryKey: draftKey, queryFn: ({ signal }) => fetchWorkflowDraft(row.key, signal), ...LOAD,
    staleTime: Infinity, refetchOnMount: "always", refetchOnWindowFocus: false, refetchOnReconnect: false,
  });
  const roles = useQuery({
    queryKey: [...accountsQueryRoot, session?.org_id, session?.user_id, session?.session_id],
    queryFn: loadAccounts, ...LOAD, select: (d): AccessRole[] | undefined => d?.roles,
  });
  const refreshRows = () => void client.invalidateQueries({ queryKey: ["workflow", "setup"] });
  const accept = (next: WorkflowDraft) => { client.setQueryData(draftKey, next); refreshRows(); };

  const test = useMutation({
    networkMode: "always", mutationFn: testWorkflow,
    onSettled: () => void draft.refetch(), // the server says whether this exact version now counts as tested
  });
  const save = useMutation({
    networkMode: "always",
    mutationFn: (e: { base: string; definition: WorkflowDefinition }) => saveWorkflowDraft(row.key, e.definition, e.base),
    onSuccess: (next) => {
      accept(next); setEdit(null); test.reset();
      setNotice({ ok: true, text: next.problems.length
        ? tx(`บันทึกร่างแล้ว ยังมี ${next.problems.length} ข้อที่ต้องแก้`, `Draft saved. Problems to fix: ${next.problems.length}.`)
        : tx("บันทึกร่างแล้ว ทดสอบต่อได้เลย", "Draft saved. You can test it now.") });
    },
  });
  const publish = useMutation({
    networkMode: "always", mutationFn: publishWorkflow,
    onSuccess: (next) => { accept(next); setNotice({ ok: true, text: tx(`เผยแพร่รุ่น ${next.version} แล้ว เคสใหม่ใช้รุ่นนี้`, `Version ${next.version} is live. New cases use it.`) }); },
  });
  const pause = useMutation({
    networkMode: "always", mutationFn: (paused: boolean) => pauseWorkflow(row.key, paused, (paused && why) || undefined),
    onSuccess: (next) => {
      client.setQueriesData<{ workflows: WorkflowRow[] }>({ queryKey: ["workflow", "setup", scope] }, (prior) =>
        prior && { workflows: prior.workflows.map((w) => (w.key === next.key ? next : w)) });
      setNotice({ ok: true, text: next.paused ? tx("หยุดชั่วคราวแล้ว", "Paused.") : tx("เปิดใช้ต่อแล้ว", "Running again.") });
    },
  });

  const drop = useMutation({
    networkMode: "always", mutationFn: discardWorkflowDraft,
    onSuccess: (next) => { accept(next); test.reset(); setNotice({ ok: true, text: tx("ทิ้งร่างแล้ว ให้คนหนึ่งแก้ใหม่ แล้วให้อีกคนเผยแพร่", "Draft discarded. Let one person make the change and another publish it.") }); },
  });

  const data = draft.data;
  const definition = edit?.definition ?? data?.definition;
  const dirty = !!edit;
  useEffect(() => onDirty(dirty), [dirty, onDirty]);
  useEffect(() => (dirty ? holdReload() : undefined), [dirty]);
  // Every person who may publish has edited it, so nobody may: the way out is a new draft.
  const stuck = data?.status === "draft" && !dirty && data.editors.length > 0 && data.publishers === 0;
  const everyone = tx("ทุกคนที่เผยแพร่ได้แก้ร่างนี้แล้ว จึงไม่มีใครเผยแพร่ได้", "Everyone who may publish has edited this draft, so nobody may publish it.");
  const busy = save.isPending || drop.isPending || publish.isPending || test.isPending;
  const change = (steps: WorkflowStep[]) => {
    if (!data || !definition || !canEdit || busy) return;
    const next = { ...definition, steps };
    setNotice(null);
    // Back to what is saved means nothing to save, unless the saved draft has moved on since.
    setEdit(sameDefinition(next, data.definition) ? null : { base: edit?.base ?? data.version_id, definition: next });
  };
  const act = (run: () => void) => { setNotice(null); for (const m of [save, publish, pause, drop]) m.reset(); run(); };
  const runTest = () => {
    if (!data || !canEdit || busy || dirty) return;
    setTab("test");
    act(() => test.mutate(data.version_id));
  };
  const reload = () => act(() => { setEdit(null); test.reset(); void draft.refetch(); });

  const names = (key: string, fallback?: string) => {
    const step = [data?.live, definition].flatMap((d) => d?.steps ?? []).find((s) => s.key === key);
    return step ? nameOf(step, th) : fallback || tx(`ขั้นตอนจากรุ่นเก่า (${key})`, `Step from an older version (${key})`);
  };
  // Without the role list, only the roles this workflow already uses can be shown and chosen.
  const roleList = roles.data ?? [...new Set((definition?.steps ?? []).flatMap((s) => [s.role, s.escalate_role]))].filter((k) => k !== null)
    .map((key) => ({ key, th: key.replaceAll("_", " "), en: key.replaceAll("_", " ") }));
  const roleName = (key: string | null) => {
    const role = key ? roleList.find((r) => r.key === key) : undefined;
    return role ? (th ? role.th : role.en) : key?.replaceAll("_", " ") ?? "";
  };

  const blocked = !data ? [] : data.status !== "draft" && !dirty
    ? [tx("รุ่นนี้ใช้งานอยู่แล้ว ไม่มีร่างใหม่ให้เผยแพร่", "This version is already live. There is no new draft to publish.")]
    : [
        dirty && tx("บันทึกร่างก่อน", "Save the draft first."),
        !!data.problems.length && tx(`แก้ปัญหา ${data.problems.length} ข้อก่อน`, `Fix the open problems first (${data.problems.length}).`),
        (dirty || !data.tested_at) && tx("ต้องทดสอบรุ่นนี้ให้ผ่านก่อน", "This exact version must pass a test first."),
        stuck ? everyone : (dirty || data.editors.includes(me)) && tx("คุณแก้ร่างนี้ ต้องให้อีกคนเป็นผู้เผยแพร่", "You edited this draft. Someone else must publish it."),
      ].filter((reason) => reason !== false);
  const failure = [save, publish, pause, drop].find((m) => m.isError)?.error ?? (isConflict(test.error) ? test.error : null);
  // Who changed it, without replacing what is on the screen.
  const newer = useQuery({
    queryKey: [...draftKey, "newer"], queryFn: ({ signal }) => fetchWorkflowDraft(row.key, signal), ...LOAD, enabled: isConflict(failure), staleTime: 0, gcTime: 0,
  }).data;

  return (
    <>
      <div className="wfs-head">
        <div>
          <p className="m-0 text-lg font-bold">{nameOf(row, th)}</p>
          <p className="cl-page-sub m-0!" data-testid="workflow-version">
            {row.draft_version !== null && `${tx(`ฉบับร่าง ${row.draft_version}`, `Draft ${row.draft_version}`)}, `}
            {row.live_version === null ? tx("ยังไม่เคยเผยแพร่", "never published") : tx(`ใช้งานจริง รุ่น ${row.live_version}`, `live version ${row.live_version}`)}
            {row.paused && <strong className="text-[var(--warn)]"> {tx("หยุดชั่วคราวอยู่", "Paused")}{row.paused_reason && `: ${PAUSE_REASONS[row.paused_reason][th ? "th" : "en"]}`}</strong>}
          </p>
        </div>
        {(canApprove || canEdit) && (
          <div className="cl-row">
            {row.live_version !== null && (
              <button type="button" className="cl-btn" disabled={pause.isPending} data-testid="pause" onClick={() => act(() => setAsking("pause"))}>
                {row.paused ? tx("เปิดใช้ต่อ", "Resume") : tx("หยุดชั่วคราว", "Pause")}
              </button>
            )}
            {canApprove && <button type="button" className="cl-btn cl-btn-primary" data-testid="publish" disabled={!data || busy || blocked.length > 0}
              aria-describedby={blocked.length ? `${ids}-blocked` : undefined} onClick={() => act(() => setAsking("publish"))}>
              {publish.isPending ? tx("กำลังเผยแพร่…", "Publishing…") : tx("เผยแพร่", "Publish")}
            </button>}
          </div>
        )}
        {stuck && (canApprove || canEdit) && (
          <div className="wfs-why grid gap-2">
            {!canApprove && <p className="m-0" data-testid="publish-blocked">{everyone}</p>}
            <button type="button" className="cl-btn justify-self-start" disabled={busy} data-testid="discard-draft" onClick={() => act(() => setAsking("drop"))}>{tx("ทิ้งร่างนี้ แล้วเริ่มใหม่", "Discard this draft and start again")}</button>
          </div>
        )}
        {!canApprove && !stuck && canEdit && data?.status === "draft" && !dirty && !data.problems.length && !!data.tested_at && (
          <p className="wfs-why" data-testid="ask-approver">{tx("ร่างนี้ทดสอบผ่านแล้ว ให้เจ้าของหรือผู้ดูแลระบบที่ไม่ได้แก้ร่างนี้เป็นผู้เผยแพร่", "This draft has passed its test. An owner or admin who did not edit it must publish it.")}</p>
        )}
        {canApprove && blocked.length > 0 && (
          <p id={`${ids}-blocked`} className="wfs-why cl-page-sub" data-testid="publish-blocked">
            <strong>{tx("ยังเผยแพร่ไม่ได้:", "Not ready to publish:")}</strong> {blocked.join(" ")}
          </p>
        )}
      </div>

      {notice && <p role="status" className="cl-auth-alert m-0" data-testid="setup-notice">{notice.text}</p>}
      {!!failure && (
        <div role="alert" className="cl-auth-alert cl-row justify-between" data-testid="setup-failed">
          <span>
            {workflowErrorText(failure, th)}
            {isConflict(failure) && newer?.updated_by && ` ${tx(`แก้โดย ${newer.updated_by} เวลา ${clock(newer.updated_at, new Date().toISOString(), th)}`, `Changed by ${newer.updated_by}, ${clock(newer.updated_at, new Date().toISOString(), th)}.`)}`}
            {isConflict(failure) && dirty && ` ${tx("สิ่งที่คุณแก้ยังอยู่บนหน้านี้ แต่ยังไม่ได้บันทึก", "Your changes are still on this page but are not saved.")}`}
          </span>
          {isConflict(failure) && (
            <button type="button" className="cl-btn" data-testid="load-newer" onClick={() => (dirty ? setAsking("discard") : reload())}>
              {tx("โหลดร่างล่าสุด", "Load the newer draft")}
            </button>
          )}
        </div>
      )}

      <div role="tablist" aria-label={tx("มุมมอง", "Views")} className="flex gap-1 overflow-x-auto border-b border-[var(--border)]">
        {TABS.map(([key, thai, english], i) => (
          <button key={key} id={`${ids}-${key}`} type="button" role="tab" aria-selected={tab === key} aria-controls={`${ids}-panel`} tabIndex={tab === key ? 0 : -1}
            data-testid={`tab-${key}`}
            className={`flex min-h-11 shrink-0 items-center border-b-2 px-3 font-medium ${tab === key ? "border-[var(--ring)] text-[var(--ink-strong)]" : "border-transparent text-[var(--muted-ink)]"}`}
            onKeyDown={(e) => {
              const to = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: TABS.length - 1 }[e.key];
              if (to === undefined) return;
              e.preventDefault();
              const next = TABS[(to + TABS.length) % TABS.length][0];
              setTab(next);
              document.getElementById(`${ids}-${next}`)?.focus();
            }}
            onClick={() => setTab(key)}>
            {tx(thai, english)}
          </button>
        ))}
      </div>
      <div role="tabpanel" id={`${ids}-panel`} aria-labelledby={`${ids}-${tab}`} className="min-w-0">
        {tab === "live" ? <SetupLive workflow={row.key} scope={scope} steps={(data?.live ?? definition)?.steps ?? []} stepName={names} roleName={roleName} />
          : tab === "measure" ? <SetupMeasure workflow={row.key} scope={scope} steps={(data?.live ?? definition)?.steps ?? []} stepName={names} />
          : !data || !definition ? (draft.isError ? <Failed error={draft.error} retry={() => void draft.refetch()} />
            : <p role="status" className="cl-page-sub">{tx("กำลังโหลด…", "Loading…")}</p>)
          : tab === "test" ? (
            <SetupTest definition={definition} result={test.variables === data.version_id ? test.data : undefined} error={isConflict(test.error) ? null : test.error} running={test.isPending} canRun={canEdit} dirty={dirty}
              tested={!!data.tested_at} stepName={names} roleName={roleName} onRun={runTest} />
          ) : (
            <SetupDesign onRun={runTest} definition={definition} problems={data.problems} canEdit={canEdit} busy={busy} dirty={dirty} saving={save.isPending}
              roles={roleList} rolesKnown={!!roles.data || roles.isPending} roleName={roleName} onChange={change}
              onSave={() => edit && act(() => save.mutate(edit))} onDiscard={() => setAsking("discard")} />
          )}
      </div>

      {dirty && <LeaveGuard />}
      {asking === "discard" && <Discard onDecision={(yes) => { setAsking(null); if (yes) reload(); }} />}
      {asking === "publish" && data && (
        <Confirm title={tx(`เผยแพร่ "${nameOf(row, th)}" รุ่น ${data.version}`, `Publish "${nameOf(row, th)}", version ${data.version}`)}
          body={[tx("เคสใหม่จะใช้รุ่นนี้ทันที", "New cases use this version at once."), tx("เคสที่เปิดอยู่ใช้รุ่นเดิมจนจบ", "Open cases finish on their old version.")]}
          proceed={tx("เผยแพร่", "Publish")} onDecision={(yes) => { setAsking(null); if (yes) publish.mutate(data.version_id); }} />
      )}
      {asking === "pause" && (
        <Confirm title={row.paused ? tx(`เปิดใช้ "${nameOf(row, th)}" ต่อ`, `Resume "${nameOf(row, th)}"`) : tx(`หยุด "${nameOf(row, th)}" ชั่วคราว`, `Pause "${nameOf(row, th)}"`)}
          body={row.paused
            ? [tx("เริ่มเคสใหม่และการเตือนงานช้าจะกลับมาทำงาน", "New cases and late alerts start working again."), tx("งานที่ช้าอยู่จะเตือนหนึ่งครั้ง", "Work that is already late alerts once.")]
            : [tx("หยุด: การเริ่มเคสใหม่ การเตือนงานช้า และคำแนะนำจาก AI", "Stops: new cases, late alerts and AI suggestions."),
              tx(`ทำต่อ: เคสที่เปิดอยู่ ${row.cases_open} เคสยังรับงานและส่งต่อได้ตามปกติ`, `Continues: the ${row.cases_open} open cases. People still take, finish and hand over work.`)]}
          proceed={row.paused ? tx("เปิดใช้ต่อ", "Resume") : tx("หยุดชั่วคราว", "Pause")}
          onDecision={(yes) => { setAsking(null); if (yes) pause.mutate(!row.paused); }}>
          {!row.paused && (
            <label className="mb-3 grid gap-1">
              <span className="cl-auth-label">{tx("เหตุผล พนักงานจะเห็นข้อความนี้", "Reason. Staff will see it")}</span>
              <select className="cl-select min-h-[44px] w-full" value={why} data-testid="pause-reason" onChange={(e) => setWhy(e.target.value as PauseReason | "")}>
                <option value="">{tx("ไม่ระบุ", "Not given")}</option>
                {(Object.keys(PAUSE_REASONS) as PauseReason[]).map((key) => <option key={key} value={key}>{PAUSE_REASONS[key][th ? "th" : "en"]}</option>)}
              </select>
            </label>
          )}
        </Confirm>
      )}
      {asking === "drop" && data && (
        <Confirm title={tx(`ทิ้งร่าง ${data.version}`, `Discard draft ${data.version}`)}
          body={[tx("ทุกอย่างที่แก้ในร่างนี้จะไม่ถูกใช้ เคสที่เปิดอยู่ไม่เปลี่ยน", "None of the changes in this draft will be used. Open cases do not change."),
            data.live ? tx("ร่างใหม่เริ่มจากรุ่นที่ใช้งานจริง", "The next draft starts from the live version.") : tx("ร่างใหม่เริ่มจากขั้นตอนที่มากับระบบ", "The next draft starts from the built-in steps."),
            tx("จากนั้นให้คนหนึ่งแก้ แล้วให้อีกคนเผยแพร่", "Then one person makes the change and another publishes it.")]}
          proceed={tx("ทิ้งร่าง", "Discard draft")} onDecision={(yes) => { setAsking(null); if (yes) drop.mutate(data.version_id); }} />
      )}
    </>
  );
}

function Failed({ error, retry }: { error: unknown; retry: () => void }) {
  const th = useI18n().locale === "th";
  return (
    <div className="cl-card cl-row" role="alert" data-testid="load-failed">
      <span>{th ? "โหลดข้อมูลไม่ได้" : "Could not load this."} {workflowErrorText(error, th)}</span>
      <button type="button" className="cl-btn" onClick={retry}>{th ? "ลองใหม่" : "Try again"}</button>
    </div>
  );
}

function Discard({ onDecision }: { onDecision: (yes: boolean) => void }) {
  const th = useI18n().locale === "th";
  return <Confirm title={th ? "ทิ้งสิ่งที่ยังไม่บันทึก" : "Discard unsaved changes"} body={[th ? "สิ่งที่คุณแก้ไว้จะหายและเอากลับมาไม่ได้" : "Your changes will be lost. This cannot be undone."]}
    proceed={th ? "ทิ้งการแก้ไข" : "Discard changes"} onDecision={onDecision} />;
}

/** Asks before another page, the back button or a closed tab throws away unsaved changes. */
function LeaveGuard() {
  const history = useRouter({ warn: false })?.history;
  const [asking, setAsking] = useState(false);
  const answer = useRef<((stay: boolean) => void) | null>(null);
  useLayoutEffect(() => {
    if (!history) return;
    const unblock = history.block({
      enableBeforeUnload: true,
      blockerFn: () => answer.current ? true : new Promise<boolean>((resolve) => { answer.current = resolve; setAsking(true); }),
    });
    return () => { unblock(); answer.current?.(true); answer.current = null; };
  }, [history]);
  if (!asking) return null;
  return <Discard onDecision={(yes) => { setAsking(false); answer.current?.(!yes); answer.current = null; }} />;
}

function Confirm({ title, body, proceed, children, onDecision }: { title: string; body: string[]; proceed: string; children?: ReactNode; onDecision: (yes: boolean) => void }) {
  const th = useI18n().locale === "th";
  const id = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const el = dialog.current!;
    if (!el.open) el.showModal?.();
    return () => { if (el.open) el.close(); }; // closing gives focus back to the button that asked
  }, []);
  return (
    <dialog ref={dialog} className="cl-card cl-record p-4" aria-labelledby={id} aria-describedby={`${id}-body`} data-testid="setup-confirm"
      onCancel={(e) => { e.preventDefault(); onDecision(false); }}>
      <h2 id={id} className="m-0 text-lg font-bold">{title}</h2>
      <div id={`${id}-body`} className="my-3 grid gap-2">{body.map((line) => <p key={line} className="m-0">{line}</p>)}</div>
      {children}
      <div className="cl-row justify-end">
        <button type="button" className="cl-btn" autoFocus data-testid="confirm-no" onClick={() => onDecision(false)}>{th ? "ยกเลิก" : "Cancel"}</button>
        <button type="button" className="cl-btn cl-btn-primary" data-testid="confirm-yes" onClick={() => onDecision(true)}>{proceed}</button>
      </div>
    </dialog>
  );
}
