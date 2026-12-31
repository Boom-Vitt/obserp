import { ShellPortal } from "../Portal";
import { useMutation, useMutationState, useQuery, useQueryClient, type UseMutationResult } from "@tanstack/react-query";
import { Archive, Plus, Trash2, X } from "lucide-react";
import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type RefObject } from "react";
import { HttpError } from "../../lib/api";
import {
  addBotMemory,
  botErrorText,
  botsQueryKey,
  deleteBot,
  editBotMemory,
  fetchBot,
  fetchBotCatalog,
  forgetBotMemory,
  getActiveBotId,
  listBotMemories,
  patchBot,
  putBotAcl,
  setActiveBotId,
  type AiBot,
  type BotAclEntry,
  type BotCatalog,
  type BotDraft,
  type BotMemory,
  type BotMemoryScope,
  type BotVisibility,
} from "../../lib/aiBotsApi";
import { useI18n } from "../../lib/i18n";
import { BotBadge, botAvatar } from "./BotIcon";
import { BotAppearance } from "./BotAppearance";
import { formatAgentToolLabel } from "./streamClient";
import { toggleItem, validBotName, VISIBILITY_LABELS, visibilityOptions } from "./botBuilderForm";
import "../../styles/bot-builder.css";

type Tab = "soul" | "memory" | "tools" | "rag" | "access";
const botItemKey = (id: string) => ["ai-bots", "item", id] as const;
const isConflict = (error: Error) => error instanceof HttpError && error.code === "revision_conflict";
type PatchVars = { fields: Partial<BotDraft>; revision: number; targetId: string };
type PatchMut = UseMutationResult<AiBot, Error, PatchVars>;
type Tx = (a: string, b: string) => string;
interface TabProps {
  bot: AiBot;
  catalog?: BotCatalog;
  ro: boolean;
  th: boolean;
  tx: Tx;
  patch: PatchMut;
}

function saveLabel(patch: PatchMut, bot: AiBot, tx: Tx, idle = tx("บันทึก", "Save")) {
  if (!patch.isPending) return idle;
  return patch.variables.targetId === bot.id && patch.variables.revision === bot.revision
    ? tx("กำลังบันทึก…", "Saving…")
    : tx("รอการบันทึกก่อนหน้า…", "Waiting for the previous save…");
}

const TABS: { key: Tab; th: string; en: string }[] = [
  { key: "soul", th: "SOUL", en: "SOUL" },
  { key: "memory", th: "ความจำ", en: "Memory" },
  { key: "tools", th: "เครื่องมือ", en: "Tools" },
  { key: "rag", th: "คลังความรู้/RAG", en: "Knowledge/RAG" },
  { key: "access", th: "สิทธิ์เข้าถึง", en: "Access" },
];

type ForgetFailure = { botId: string; scope: BotMemoryScope; id: string; denied: boolean };

export default function BotInspectorDrawer({ botId, onClose, onCloseSearch }: {
  botId: string; onClose: () => void; onCloseSearch?: () => void;
}) {
  const { locale } = useI18n();
  const th = locale === "th";
  const tx: Tx = (a, b) => (th ? a : b);
  const queryClient = useQueryClient();
  const [tab, setTab] = useState<Tab>("soul");
  const panel = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (panel.current) panel.current.scrollTop = 0;
  }, [tab]);

  const botQuery = useQuery({ queryKey: botItemKey(botId), queryFn: () => fetchBot(botId), retry: false });
  const catalogQuery = useQuery({ queryKey: ["ai-bots", "catalog"], queryFn: fetchBotCatalog });

  const cancelForget = useRef<(() => void) | null>(null);
  // The Memory tab unmounts while a request can still settle. Keep only safe, scoped feedback.
  const [failures, setFailures] = useState<ForgetFailure[]>([]);
  function reportFailure(scope: BotMemoryScope, failure?: Pick<ForgetFailure, "id" | "denied">) {
    setFailures(current => {
      const rest = current.filter(f => f.botId !== botId || f.scope !== scope);
      return failure ? [...rest, { botId, scope, ...failure }] : rest;
    });
  }
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      if (!cancelForget.current) return onClose();
      e.preventDefault();
      e.stopImmediatePropagation();
      if (onCloseSearch) onCloseSearch();
      else cancelForget.current();
    };
    // Let a memory prompt handle Escape before the shell dismisses chat.
    const options = { capture: tab === "memory" };
    window.addEventListener("keydown", onKey, options);
    return () => window.removeEventListener("keydown", onKey, options);
  }, [onClose, onCloseSearch, tab]);

  // Drafts and pending checks stay local so a failed save never rolls back a newer read.
  const patch: PatchMut = useMutation({
    mutationFn: ({ fields, revision, targetId }: PatchVars) => patchBot(targetId, { ...fields, revision }),
    onError: (err, { targetId }) => {
      if (isConflict(err)) void queryClient.invalidateQueries({ queryKey: botItemKey(targetId), exact: true });
    },
    onSuccess: (item, { targetId, revision }) => {
      const key = botItemKey(targetId);
      const current = queryClient.getQueryState<AiBot>(key);
      if (current?.status === "success" && current.data?.id === targetId && current.data.can_manage &&
          current.data.revision === revision && item.id === targetId && item.revision === revision + 1) {
        queryClient.setQueryData(key, item);
      }
      void queryClient.invalidateQueries({ queryKey: key, exact: true });
      void queryClient.invalidateQueries({ queryKey: botsQueryKey, exact: true });
    },
  });

  const bot = botQuery.data?.id === botId ? botQuery.data : undefined;
  const props = bot && { bot, catalog: catalogQuery.data, ro: !bot.can_manage || botQuery.isError, th, tx, patch };

  return (
    <ShellPortal><div className="cl-drawer-backdrop" onClick={(e) => e.target === e.currentTarget && onClose()}>
      <aside
        className="cl-drawer bb-drawer"
        role="dialog"
        aria-modal="true"
        aria-label={tx("ตั้งค่าบอท", "Bot settings")}
        data-testid="bot-inspector"
      >
        <div className="bb-head">
          {bot ? <BotBadge bot={bot} /> : null}
          <strong className="bb-title">{bot?.name || tx("รายละเอียดบอท", "Bot details")}</strong>
          <button type="button" className="cl-btn" onClick={onClose} aria-label={tx("ปิด", "Close")} data-testid="bot-inspector-close">
            <X size={14} aria-hidden />
          </button>
        </div>

        <div className="bb-tabs" role="tablist" aria-label={tx("แท็บตั้งค่าบอท", "Bot settings tabs")}>
          {TABS.map((t) => (
            <button
              key={t.key}
              type="button"
              role="tab"
              id={`bot-tab-${t.key}`}
              aria-controls="bot-settings-panel"
              aria-selected={tab === t.key}
              className={`cl-btn${tab === t.key ? " bb-tab-on" : ""}`}
              onClick={() => setTab(t.key)}
              data-testid={`bot-tab-${t.key}`}
            >
              {th ? t.th : t.en}
            </button>
          ))}
        </div>

        {bot && !bot.can_manage ? <p className="bb-muted">{tx("คุณดูได้อย่างเดียว ไม่มีสิทธิ์แก้ไขบอทนี้", "Read-only: you cannot manage this bot.")}</p> : null}
        {bot && botQuery.isError ? (
          <p className="bb-error" role="alert">
            {tx("โหลดการตั้งค่าบอทล่าสุดไม่สำเร็จ กรุณาเปิดการตั้งค่าอีกครั้ง", "Could not refresh bot settings. Reopen settings to try again.")}
          </p>
        ) : null}
        {patch.isError && patch.variables.targetId === botId && bot?.can_manage &&
          (patch.variables.revision === bot.revision || isConflict(patch.error)) ? (
          <p className="bb-error" role="alert">
            {botErrorText(patch.error, th)}
          </p>
        ) : null}

        <div className="bb-body" ref={panel} id="bot-settings-panel" role="tabpanel" aria-labelledby={`bot-tab-${tab}`} tabIndex={0}>
          {/* Keep the two unsaved forms mounted without loading memory or access data on other tabs. */}
          {props && <div hidden={tab !== "soul"}><SoulTab key={botId} {...props} /></div>}
          {props && <div hidden={tab !== "rag"}><RagTab key={botId} {...props} /></div>}
          {botQuery.isLoading ? (
            <p className="bb-muted">{tx("กำลังโหลด…", "Loading…")}</p>
          ) : !props ? (
            <p className="bb-error" role="alert">
              {tx("ไม่พบบอทนี้หรือคุณไม่มีสิทธิ์เข้าถึง", "This bot was not found or is outside your access.")}
            </p>
          ) : tab === "soul" || tab === "rag" ? null : tab === "memory" ? (
            <MemoryTab
              key={botId} botId={botId} th={th} tx={tx} cancelForget={cancelForget}
              failures={failures} reportFailure={reportFailure}
            />
          ) : tab === "tools" ? (
            <ToolsTab key={botId} {...props} />
          ) : (
            <AccessTab key={botId} {...props} onClose={onClose} />
          )}
        </div>
      </aside>
    </div></ShellPortal>
  );
}

function SoulTab({ bot, catalog, ro, tx, patch }: TabProps) {
  const [name, setName] = useState(bot.name);
  const [description, setDescription] = useState(bot.description);
  const [avatar, setAvatar] = useState(botAvatar(bot) ?? "");
  const [soul, setSoul] = useState(bot.soul_md);
  const [modelId, setModelId] = useState(bot.model_id ?? "");
  const save = () =>
    patch.mutate({
      targetId: bot.id,
      fields: { name: name.trim(), description: description.trim(), icon_key: bot.icon_key, avatar_key: avatar || undefined, soul_md: soul, model_id: modelId },
      revision: bot.revision,
    });

  return (
    <fieldset className="bb-stack" disabled={ro}>
      <label className="bb-field">
        <span>{tx("ชื่อบอท", "Name")} *</span>
        <input className="cl-input" value={name} onChange={(e) => setName(e.target.value)} maxLength={80} required />
      </label>
      <label className="bb-field">
        <span>{tx("คำอธิบาย", "Description")}</span>
        <input className="cl-input" value={description} onChange={(e) => setDescription(e.target.value)} maxLength={500} />
      </label>
      <BotAppearance avatar={avatar} setAvatar={setAvatar} model={modelId} setModel={setModelId} catalog={catalog} tx={tx} />
      <label className="bb-field">
        <span>SOUL.md</span>
        <textarea className="cl-input bb-textarea" rows={12} value={soul} onChange={(e) => setSoul(e.target.value)} maxLength={16000} />
      </label>
      {!ro ? (
        <div className="bb-foot">
          <button
            type="button"
            className="cl-btn cl-btn-primary"
            onClick={save}
            disabled={!validBotName(name) || patch.isPending}
            data-testid="bot-soul-save"
          >
            {saveLabel(patch, bot, tx)}
          </button>
        </div>
      ) : null}
    </fieldset>
  );
}

type MemoryProps = {
  botId: string; th: boolean; tx: Tx; cancelForget: RefObject<(() => void) | null>;
  failures: ForgetFailure[];
  reportFailure: (scope: BotMemoryScope, failure?: Pick<ForgetFailure, "id" | "denied">) => void;
};

function MemoryTab(props: MemoryProps) {
  const [choice, setChoice] = useState<BotMemory | null>(null);
  function choose(mem: BotMemory | null) {
    props.cancelForget.current = null;
    setChoice(mem);
  }
  const section = { ...props, choice, choose };
  return (
    <div className="bb-stack">
      <MemorySection {...section} scope="user_private" title={props.tx("ความจำส่วนตัวของฉัน", "My private memory")} />
      <MemorySection {...section} scope="bot_shared" title={props.tx("ความจำร่วมของบอท", "Shared bot memory")} />
    </div>
  );
}

function MemorySection({ botId, scope, th, tx, title, choice, choose, cancelForget, failures, reportFailure }: MemoryProps & {
  scope: BotMemoryScope; title: string; choice: BotMemory | null; choose: (mem: BotMemory | null) => void;
}) {
  const queryClient = useQueryClient();
  const key = ["ai-bots", "memories", botId, scope];
  const q = useQuery({ queryKey: key, queryFn: () => listBotMemories(botId, scope) });
  const canEdit = scope === "user_private" || !!q.data?.can_curate_shared;
  const [draft, setDraft] = useState("");
  const [editing, setEditing] = useState<{ id: string; text: string } | null>(null);

  const done = () => void queryClient.invalidateQueries({ queryKey: key });
  const addMut = useMutation({ mutationFn: () => addBotMemory(botId, scope, draft.trim()), onSuccess: () => (setDraft(""), done()) });
  const editMut = useMutation({
    mutationFn: ({ mem, text }: { mem: BotMemory; text: string }) => editBotMemory(botId, mem, text),
    onSuccess: () => (setEditing(null), done()),
  });
  const forgetMut = useMutation({
    mutationKey: key,
    mutationFn: (id: string) => forgetBotMemory(botId, id),
    retry: false,
    onError: (error, id) => reportFailure(scope, { id, denied: error instanceof HttpError && error.status === 403 }),
    // Even a lost response can mean the item is gone. Recheck this list even when the tab is closed.
    onSettled: () => queryClient.invalidateQueries({ queryKey: key, exact: true, refetchType: "all" }),
  });
  const [removing] = useMutationState({ filters: { mutationKey: key, exact: true, status: "pending" }, select: m => m.state.variables });
  const err = addMut.error ?? editMut.error;
  const busy = addMut.isPending || editMut.isPending || removing !== undefined;
  const ready = canEdit && !busy && q.isSuccess && q.fetchStatus === "idle";
  const failure = failures.find(f => f.botId === botId && f.scope === scope);
  const retryRow = failure && !failure.denied && ready && editing?.id !== failure.id
    ? q.data.items?.find(m => m.id === failure.id && m.bot_id === botId && m.scope === scope)
    : undefined;
  const selected = choice?.scope === scope && choice.bot_id === botId ? choice : null;
  const trigger = useRef<HTMLButtonElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const decision = useRef<HTMLDivElement | null>(null);
  // Ref detachment runs before the focused buttons disappear from the DOM.
  const trackDecision = useCallback((node: HTMLDivElement | null) => {
    if (!node && decision.current?.contains(document.activeElement)) heading.current?.focus();
    decision.current = node;
  }, []);
  const questionId = useId();
  const cancel = () => {
    choose(null);
    if (decision.current?.contains(document.activeElement)) trigger.current?.focus();
  };
  useLayoutEffect(() => {
    if (!selected) return;
    // A replaced row (even with the same ID) needs a new decision.
    if (!ready || !q.data?.items?.includes(selected)) {
      choose(null);
      return;
    }
    cancelForget.current = cancel;
    return () => { cancelForget.current = null; };
  });

  function confirmForget() {
    // Only the visible prompt can submit, once, even before React renders again.
    if (!selected || cancelForget.current !== cancel) return;
    choose(null);
    const live = queryClient.getQueryState(key);
    if (live?.status !== "success" || live.fetchStatus !== "idle" || live.data !== q.data || live.isInvalidated) return;
    forgetMut.mutate(selected.id);
  }

  return (
    <section className="bb-section" aria-label={title}>
      <h3 className="bb-section-title" ref={heading} tabIndex={-1}>{title}</h3>
      {failure && !retryRow ? (
        <p className="bb-error" role="alert">
          {failure.denied
            ? tx("คุณไม่มีสิทธิ์ทำรายการนี้", "You do not have permission.")
            : tx("ยืนยันผลการลืมไม่ได้ โปรดตรวจสอบรายการความจำล่าสุด", "Couldn’t confirm removal. Check the latest memory list.")}
        </p>
      ) : null}
      {!canEdit ? <p className="bb-muted">{tx("อ่านได้อย่างเดียว เฉพาะผู้ดูแลบอทแก้ไขได้", "Read-only; only bot curators can edit.")}</p> : null}
      {q.isLoading ? <p className="bb-muted">{tx("กำลังโหลด…", "Loading…")}</p> : null}
      {q.isError ? (
        <p className="bb-error" role="alert">
          {q.isRefetchError && !(q.error instanceof HttpError && q.error.status === 403)
            ? tx("โหลดความจำล่าสุดไม่สำเร็จ เปิดแท็บความจำอีกครั้งเพื่อโหลดรายการล่าสุด", "Couldn’t refresh memories. Reopen the Memory tab to reload the list.")
            : botErrorText(q.error, th)}
        </p>
      ) : null}
      {q.data && !q.data.items?.length ? <p className="bb-muted">{tx("ยังไม่มีความจำ", "No memories yet.")}</p> : null}
      <ul className="bb-list">
        {q.data?.items?.map((mem) => (
          <li key={mem.id} className="bb-memory" data-testid="bot-memory-item">
            {editing?.id === mem.id ? (
              <>
                <textarea
                  className="cl-input bb-textarea"
                  rows={3}
                  aria-label={tx("แก้ไขความจำ", "Edit memory")}
                  value={editing.text}
                  onChange={(e) => setEditing({ id: mem.id, text: e.target.value })}
                />
                <div className="bb-row">
                  <button
                    type="button"
                    className="cl-btn cl-btn-primary"
                    disabled={busy || !editing.text.trim()}
                    onClick={() => { choose(null); editMut.mutate({ mem, text: editing.text.trim() }); }}
                  >
                    {editMut.isPending ? tx("กำลังบันทึก…", "Saving…") : tx("บันทึก", "Save")}
                  </button>
                  <button type="button" className="cl-btn" onClick={() => { choose(null); setEditing(null); }}>
                    {tx("ยกเลิก", "Cancel")}
                  </button>
                </div>
              </>
            ) : (
              <>
                {"site_codes" in mem && Array.isArray(mem.site_codes) && mem.site_codes.length > 0 && (
                  <span className="cl-badge">{tx("สาขา", "Site")} {mem.site_codes.join(", ")}</span>
                )}
                <p className="bb-memory-text">{mem.content}</p>
                {canEdit ? (
                  <div className="bb-row">
                    <button type="button" className="cl-btn" disabled={busy} onClick={() => {
                      choose(null);
                      setEditing({ id: mem.id, text: mem.content });
                    }}>
                      {tx("แก้ไข", "Edit")}
                    </button>
                    <button
                      type="button"
                      className="cl-btn"
                      ref={selected === mem ? trigger : null}
                      disabled={!ready || mem.bot_id !== botId || mem.scope !== scope}
                      aria-expanded={selected === mem}
                      onClick={() => {
                        if (selected === mem) return cancel();
                        if (failure) reportFailure(scope);
                        choose(mem);
                      }}
                    >
                      {removing === mem.id ? tx("กำลังลบ…", "Removing…") : tx("ลืม", "Forget")}
                    </button>
                    {selected === mem && ready ? (
                      <div className="bb-row" role="group" aria-labelledby={questionId} ref={trackDecision}>
                        <span id={questionId} className="w-full">
                          {scope === "user_private"
                            ? tx("ให้บอทลืมความจำส่วนตัวรายการนี้ไหม", "Forget this private memory?")
                            : tx("ให้บอทลืมความจำร่วมรายการนี้ไหม", "Forget this shared bot memory?")}
                        </span>
                        <button type="button" className="cl-btn" autoFocus onClick={cancel}>
                          {tx("ยกเลิก", "Cancel")}
                        </button>
                        <button type="button" className="cl-btn bb-danger" onClick={confirmForget}>
                          {tx("ยืนยันให้ลืม", "Yes, forget it")}
                        </button>
                      </div>
                    ) : null}
                  </div>
                ) : null}
                {retryRow === mem ? (
                  <p className="bb-error" role="alert">
                    {tx("ยืนยันผลการลืมไม่ได้ โปรดตรวจสอบความจำก่อนลองใหม่", "Couldn’t confirm removal. Check this memory before you try again.")}
                  </p>
                ) : null}
              </>
            )}
          </li>
        ))}
      </ul>
      {canEdit ? (
        <div className="bb-stack">
          <textarea
            className="cl-input bb-textarea"
            rows={2}
            aria-label={tx(`เพิ่ม${title}`, `Add to ${title}`)}
            placeholder={tx("สิ่งที่ต้องการให้บอทจำ", "Something the bot should remember")}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
          />
          <button type="button" className="cl-btn" disabled={busy || !draft.trim()} onClick={() => { choose(null); addMut.mutate(); }}>
            <Plus size={14} aria-hidden />
            {addMut.isPending ? tx("กำลังเพิ่ม…", "Adding…") : tx("เพิ่มความจำ", "Add memory")}
          </button>
        </div>
      ) : null}
      {err ? (
        <p className="bb-error" role="alert">
          {botErrorText(err, th)}
        </p>
      ) : null}
    </section>
  );
}

function capabilityDescription(capability: string, th: boolean) {
  switch (capability) {
    case "read_only": return th ? "อ่านข้อมูลเท่านั้น" : "Read only";
    case "memory_write": return th ? "แก้ไขความจำเมื่อผู้ใช้ขอ" : "Changes memory on request";
    case "proposal_stage": return th ? "เตรียมรายการให้ตรวจสอบ" : "Prepares a proposal for review";
    default: return th ? "ไม่ระบุประเภทเครื่องมือ" : "Unknown capability";
  }
}

export function BotToolDetails({ tool, th, active, selected }: {
  tool: BotCatalog["tools"][number]; th: boolean; active?: boolean; selected?: boolean;
}) {
  const label = formatAgentToolLabel(tool.name, th);
  const known = label && label !== tool.name.replace(/_/g, " ");
  return (
    <span>
      {known && <strong>{label}</strong>}
      {active && <span className="bb-badge is-on">{th ? "ใช้งานจริง" : "Active"}</span>}
      {tool.capability === "proposal_stage" ? (
        <span className="bb-badge">{th ? "ต้องยืนยันก่อนทำรายการ" : "Needs confirmation"}</span>
      ) : null}
      <span className="bb-muted bb-block">{capabilityDescription(tool.capability, th)}</span>
      <code className="bb-block">{tool.name}</code>
      {!known && tool.description && <span className="bb-muted bb-block">{tool.description}</span>}
      {selected && !active && <span className="bb-muted bb-block">{th ? "เลือกไว้แต่ยังไม่พร้อมใช้" : "Selected · Currently unavailable"}</span>}
    </span>
  );
}

function ToolsTab({ bot, catalog, ro, th, tx, patch }: TabProps) {
  const [filter, setFilter] = useState("all");
  const tools = catalog?.tools ?? [];
  const groups = new Map([
    ["read_only", tx("อ่านข้อมูลเท่านั้น", "Read only")],
    ["memory_write", tx("แก้ไขความจำ", "Change memory")],
    ["proposal_stage", tx("เตรียมรายการให้ตรวจสอบ", "Prepare proposals")],
    ["unknown", tx("ไม่ระบุประเภท", "Unknown capability")],
  ]);
  const groupOf = (tool: BotCatalog["tools"][number]) => groups.has(tool.capability) ? tool.capability : "unknown";
  const present = new Set<string>(tools.map(groupOf));
  const group = present.has(filter) ? filter : "all";
  const visible = group === "all" ? tools : tools.filter(tool => groupOf(tool) === group);

  const disabled = ro || patch.isPending;
  const requested = patch.variables?.targetId === bot.id ? patch.variables.fields.tools : undefined;
  const pending = !ro && patch.isPending && patch.variables.revision === bot.revision ? requested : undefined;
  const saved = requested && patch.isSuccess && patch.data.id === bot.id && patch.data.can_manage &&
    patch.data.revision === patch.variables.revision + 1 && bot.revision === patch.data.revision &&
    [patch.data.tools, bot.tools].every(list => list.length === requested.length && list.every((name, i) => name === requested[i]));
  return <>
    <label className="bb-field">
      <span>{tx("ประเภทเครื่องมือ", "Tool type")}</span>
      <select className="cl-input" value={group} onChange={e => setFilter(e.target.value)}>
        <option value="all">{tx("ทั้งหมด", "All tools")}</option>
        {Array.from(groups, ([value, label]) => present.has(value) && <option key={value} value={value}>{label}</option>)}
      </select>
    </label>
    {!ro && <p className="bb-muted" role="status">
      {pending ? tx("กำลังบันทึกเครื่องมือ…", "Saving tools…")
        : patch.isPending ? tx("รอให้การบันทึกเสร็จก่อนแก้ไข", "Wait for the current save to finish before editing.")
        : saved ? tx("บันทึกเครื่องมือแล้ว", "Tools saved.")
        : tx("เมื่อเลือกหรือยกเลิกเครื่องมือ ระบบจะบันทึกทันที", "Checkbox changes are saved immediately.")}
    </p>}
    <fieldset className="bb-stack" disabled={disabled}>
      <legend className="bb-muted">
        {tx(
          "เครื่องหมายถูกแสดงเครื่องมือที่เลือกให้บอท การใช้งานขึ้นอยู่กับสิทธิ์ของผู้ใช้และการตั้งค่า",
          "Checked tools are selected for the bot. Availability depends on the user's permissions and settings.",
        )}
      </legend>
      {visible.map((tool) => {
        const on = (pending ?? bot.tools).includes(tool.name);
        const live = bot.effective_tools.includes(tool.name);
        return (
          <label key={tool.name} className="bb-check">
            <input
              type="checkbox"
              checked={on}
              onChange={() => {
                if (disabled) return;
                patch.mutate({ targetId: bot.id, fields: { tools: toggleItem(bot.tools, tool.name) }, revision: bot.revision });
              }}
            />
            <BotToolDetails tool={tool} th={th} active={live} selected={on} />
          </label>
        );
      })}
    </fieldset>
  </>;
}

export function BotSourceHint({ tx }: { tx: Tx }) {
  return <p className="bb-muted">{tx(
    "คลังความรู้ใช้ค้นหาบทความและบันทึก ส่วน ERP ใช้ค้นหาข้อมูลธุรกิจที่จัดทำดัชนีไว้ การเลือกแหล่งข้อมูลไม่เพิ่มสิทธิ์ให้ผู้ใช้",
    "Search articles and notes in the knowledge base or indexed business records in ERP. Selecting a source does not grant access.",
  )}</p>;
}

function RagTab({ bot, catalog, ro, tx, patch }: TabProps) {
  const r = bot.rag_scope ?? {};
  const [includeKb, setIncludeKb] = useState(!!r.include_kb);
  const [includeErp, setIncludeErp] = useState(!!r.include_erp);
  const [cats, setCats] = useState<string[]>(r.kb_categories ?? []);
  const [depts, setDepts] = useState<string[]>(r.kb_department_ids ?? []);
  const [hops, setHops] = useState(r.include_graph_hops ?? 0);
  const sources = includeKb
    ? includeErp ? tx("คลังความรู้และ ERP", "Knowledge base and ERP") : tx("เฉพาะคลังความรู้", "Knowledge base only")
    : includeErp ? tx("เฉพาะ ERP", "ERP only") : tx("ยังไม่ได้เลือกแหล่งข้อมูล", "No sources selected");

  const save = () =>
    patch.mutate({
      targetId: bot.id,
      fields: {
        rag_scope: { ...r, include_kb: includeKb, include_erp: includeErp, kb_categories: cats, kb_department_ids: depts, include_graph_hops: hops },
      },
      revision: bot.revision,
    });

  return (
    <fieldset className="bb-stack" disabled={ro}>
      <legend>{tx("แหล่งข้อมูลที่เลือกสำหรับค้นหา", "Selected search sources")}</legend>
      <p className="bb-muted" role="status">
        <strong>{sources}</strong>
        {includeKb && (
          <span className="bb-block">
            {tx("บทความในคลังความรู้", "Knowledge base articles")} · {cats.length
              ? tx(`เลือก ${cats.length} หมวด`, `Categories selected: ${cats.length}`)
              : tx("หากไม่เลือกหมวด จะไม่กรองตามหมวด", "No category filter when none are selected")} · {depts.length
              ? tx(`เลือก ${depts.length} แผนก`, `Departments selected: ${depts.length}`)
              : tx("ไม่กรองตามแผนก", "No department filter")}
          </span>
        )}
      </p>
      <BotSourceHint tx={tx} />
      <label className="bb-check">
        <input type="checkbox" checked={includeKb} onChange={(e) => setIncludeKb(e.target.checked)} />
        <span>{tx("ใช้คลังความรู้ (KB)", "Use knowledge base")}</span>
      </label>
      <label className="bb-check">
        <input type="checkbox" checked={includeErp} onChange={(e) => setIncludeErp(e.target.checked)} />
        <span>{tx("ใช้ข้อมูล ERP", "Use ERP data")}</span>
      </label>
      {catalog?.kb_categories?.length ? (
        <fieldset className="bb-field">
          <legend>{tx("หมวดคลังความรู้", "KB categories")}</legend>
          {catalog.kb_categories.map((c) => (
            <label key={c} className="bb-check">
              <input type="checkbox" checked={cats.includes(c)} onChange={() => setCats((x) => toggleItem(x, c))} />
              <span>{c}</span>
            </label>
          ))}
        </fieldset>
      ) : null}
      {catalog?.kb_departments?.length ? (
        <fieldset className="bb-field">
          <legend>{tx("แผนก", "Departments")}</legend>
          {catalog.kb_departments.map((d) => (
            <label key={d.id} className="bb-check">
              <input type="checkbox" checked={depts.includes(d.id)} onChange={() => setDepts((x) => toggleItem(x, d.id))} />
              <span>{d.name}</span>
            </label>
          ))}
        </fieldset>
      ) : null}
      <label className="bb-field">
        <span>{tx("ขยายผ่านกราฟความสัมพันธ์ (hops)", "Graph hops")}</span>
        <select className="cl-input" value={hops} onChange={(e) => setHops(Number(e.target.value))}>
          {[0, 1, 2].map((n) => (
            <option key={n} value={n}>
              {n}
            </option>
          ))}
        </select>
      </label>
      {!ro ? (
        <div className="bb-foot">
          <button type="button" className="cl-btn cl-btn-primary" onClick={save} disabled={patch.isPending}>
            {saveLabel(patch, bot, tx)}
          </button>
        </div>
      ) : null}
    </fieldset>
  );
}

const SUBJECT_TYPES: { value: BotAclEntry["subject_type"]; th: string; en: string }[] = [
  { value: "role", th: "บทบาท", en: "Role" },
  { value: "branch", th: "สาขา", en: "Branch" },
  { value: "department", th: "แผนก", en: "Department" },
  { value: "user", th: "ผู้ใช้", en: "User" },
];

function AccessTab({ bot, catalog, ro, th, tx, patch, onClose }: TabProps & { onClose: () => void }) {
  const queryClient = useQueryClient();
  const [visibility, setVisibility] = useState<BotVisibility>(bot.visibility);
  const [acl, setAcl] = useState<BotAclEntry[]>(bot.acl ?? []);
  const setEntry = (i: number, change: Partial<BotAclEntry>) => setAcl((a) => a.map((e, j) => (j === i ? { ...e, ...change } : e)));

  const aclMut = useMutation({
    mutationFn: () => putBotAcl(bot.id, acl.filter((e) => e.subject_id.trim()).map((e) => ({ ...e, subject_id: e.subject_id.trim() }))),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["ai-bots", "item", bot.id], exact: true }),
  });
  const removeMut = useMutation({
    mutationFn: (archive: boolean) => deleteBot(bot.id, archive),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: botsQueryKey, exact: true });
      if (getActiveBotId() === bot.id) setActiveBotId(null);
      onClose();
    },
  });
  const [confirmDelete, setConfirmDelete] = useState(false);
  const busy = patch.isPending || aclMut.isPending || removeMut.isPending;
  const err = aclMut.error ?? removeMut.error;

  return (
    <div className="bb-stack">
      <fieldset className="bb-stack" disabled={ro || busy}>
        <label className="bb-field">
          <span>{tx("การมองเห็น", "Visibility")}</span>
          <select className="cl-input" value={visibility} onChange={(e) => setVisibility(e.target.value as BotVisibility)}>
            {visibilityOptions(!!catalog?.can_publish, bot.visibility).map((v) => (
              <option key={v} value={v}>
                {th ? VISIBILITY_LABELS[v][0] : VISIBILITY_LABELS[v][1]}
              </option>
            ))}
          </select>
        </label>
        {!ro ? (
          <button
            type="button"
            className="cl-btn"
            disabled={visibility === bot.visibility || patch.isPending}
            onClick={() => patch.mutate({ targetId: bot.id, fields: { visibility }, revision: bot.revision })}
          >
            {saveLabel(patch, bot, tx, tx("บันทึกการมองเห็น", "Save visibility"))}
          </button>
        ) : null}

        {catalog?.can_assign !== false && bot.acl && <fieldset className="bb-field">
          <legend>{tx("รายการสิทธิ์ (ACL)", "Access list (ACL)")}</legend>
          {acl.length === 0 ? <p className="bb-muted">{tx("ยังไม่มีรายการสิทธิ์", "No entries.")}</p> : null}
          {acl.map((e, i) => (
            <div key={i} className="bb-acl-row">
              <select
                className="cl-input"
                aria-label={tx("ประเภท", "Subject type")}
                value={e.subject_type}
                onChange={(ev) => setEntry(i, { subject_type: ev.target.value as BotAclEntry["subject_type"] })}
              >
                {SUBJECT_TYPES.map((s) => (
                  <option key={s.value} value={s.value}>
                    {th ? s.th : s.en}
                  </option>
                ))}
              </select>
              <input
                className="cl-input"
                aria-label={tx("รหัสผู้ได้รับสิทธิ์", "Subject ID")}
                value={e.subject_id}
                onChange={(ev) => setEntry(i, { subject_id: ev.target.value })}
              />
              <select
                className="cl-input"
                aria-label={tx("ระดับสิทธิ์", "Access level")}
                value={e.access_level}
                onChange={(ev) => setEntry(i, { access_level: ev.target.value as BotAclEntry["access_level"] })}
              >
                <option value="use">{tx("ใช้งาน", "Use")}</option>
                <option value="manage">{tx("จัดการ", "Manage")}</option>
              </select>
              <button type="button" className="cl-btn" aria-label={tx("ลบรายการ", "Remove entry")} onClick={() => setAcl((a) => a.filter((_, j) => j !== i))}>
                <X size={14} aria-hidden />
              </button>
            </div>
          ))}
          {!ro ? (
            <div className="bb-row">
              <button type="button" className="cl-btn" onClick={() => setAcl((a) => [...a, { subject_type: "role", subject_id: "", access_level: "use" }])}>
                <Plus size={14} aria-hidden />
                {tx("เพิ่มรายการ", "Add entry")}
              </button>
              <button type="button" className="cl-btn cl-btn-primary" disabled={aclMut.isPending} onClick={() => aclMut.mutate()}>
                {aclMut.isPending ? tx("กำลังบันทึก…", "Saving…") : tx("บันทึกสิทธิ์", "Save access")}
              </button>
            </div>
          ) : null}
        </fieldset>}
      </fieldset>

      {!ro && !bot.is_system_default ? (
        <div className="bb-row bb-danger-zone">
          {confirmDelete ? (
            <>
              <span role="alert" className="w-full [overflow-wrap:anywhere]">
                {tx(`ลบบอท "${bot.name}" ถาวร? การลบนี้ย้อนกลับไม่ได้`, `Delete "${bot.name}" permanently? This cannot be undone.`)}
              </span>
              <button type="button" className="cl-btn" disabled={busy} onClick={() => setConfirmDelete(false)}>
                {tx("ยกเลิก", "Cancel")}
              </button>
              <button type="button" className="cl-btn bb-danger" disabled={busy} onClick={() => removeMut.mutate(false)}>
                {removeMut.isPending ? tx("กำลังลบ…", "Deleting…") : tx("ยืนยันการลบ", "Confirm deletion")}
              </button>
            </>
          ) : (
            <>
              <button type="button" className="cl-btn" disabled={busy} onClick={() => removeMut.mutate(true)}>
                <Archive size={14} aria-hidden />
                {removeMut.isPending ? tx("กำลังเก็บ…", "Archiving…") : tx("เก็บเข้าคลัง", "Archive")}
              </button>
              <button type="button" className="cl-btn bb-danger" disabled={busy} onClick={() => setConfirmDelete(true)}>
                <Trash2 size={14} aria-hidden />
                {tx("ลบบอท", "Delete bot")}
              </button>
            </>
          )}
        </div>
      ) : null}
      {aclMut.isSuccess ? <p className="bb-muted" role="status">{tx("บันทึกสิทธิ์แล้ว", "Access saved.")}</p> : null}
      {err ? (
        <p className="bb-error" role="alert">
          {botErrorText(err, th)}
        </p>
      ) : null}
    </div>
  );
}
