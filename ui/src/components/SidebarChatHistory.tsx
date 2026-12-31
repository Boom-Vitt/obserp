import { ChatActions, ChatTime } from "./ai/ChatActions";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Pin, PinOff, Plus, Search } from "lucide-react";
import { memo, useEffect, useId, useMemo, useState } from "react";
import { botsQueryKey, filterBots, listBots, pinBot, type AiBot } from "../lib/aiBotsApi";
import { useI18n } from "../lib/i18n";
import { BotBadge } from "./ai/BotIcon";
import { historyListQuery, scopedRunKey, type ChatHistoryEntry } from "./ai/chatHistory";

const MAX_RECENT_ITEMS = 15;

export interface GroupedChatHistory {
  today: ChatHistoryEntry[];
  earlier: ChatHistoryEntry[];
}

export function groupChatHistoryByRecency(
  entries: readonly ChatHistoryEntry[],
  now = new Date(),
): GroupedChatHistory {
  const startOfToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const today: ChatHistoryEntry[] = [];
  const earlier: ChatHistoryEntry[] = [];
  for (const entry of entries.slice(0, MAX_RECENT_ITEMS)) {
    const ts = entry.updated_at ? Date.parse(entry.updated_at) : Number.NaN;
    if (!Number.isNaN(ts) && ts >= startOfToday) today.push(entry);
    else earlier.push(entry);
  }
  return { today, earlier };
}

/** Conversation keys streaming right now, from chatStreamStore's window event (keeps the store out of the entry chunk). */
export function useActiveStreamKeys(): ReadonlySet<string> {
  const [keys, setKeys] = useState<ReadonlySet<string>>(() => new Set());
  useEffect(() => {
    const onChange = (e: Event) => {
      const next = (e as CustomEvent<{ activeKeys?: string[] }>).detail?.activeKeys;
      setKeys(new Set(Array.isArray(next) ? next : []));
    };
    window.addEventListener("obserp:ai-streams-changed", onChange);
    return () => window.removeEventListener("obserp:ai-streams-changed", onChange);
  }, []);
  return keys;
}

/** The shell's bot list (system defaults, personal and shared bots). */
export function useAiBots(enabled: boolean) {
  return useQuery({ queryKey: botsQueryKey, queryFn: listBots, enabled, staleTime: 30_000, retry: false });
}

/** A bot shows the live dot while its last thread streams, or while the bot on screen has any run going. */
export function botIsStreaming(bot: AiBot, activeBotId: string | null, keys: ReadonlySet<string>): boolean {
  if ([...keys].some(key => key.endsWith("@" + bot.id))) return true;
  if (bot.last_thread && keys.has(`erp:${bot.last_thread.id}`)) return true;
  return bot.id === activeBotId && [...keys].some(key => !key.includes("@"));
}

interface HistoryProps {
  enabled: boolean;
  canErp: boolean;
  onSelectEntry: (entry: ChatHistoryEntry) => void;
  /** With a bot, only that bot's threads (GET /conversations?bot_id=). */
  botId?: string | null;
}

export const SidebarChatHistory = memo(function SidebarChatHistory(props: HistoryProps) {
  const activeStreams = useActiveStreamKeys();
  return <RecentChats {...props} activeStreams={activeStreams} />;
});

function RecentChats({
  enabled, canErp, onSelectEntry, botId = null, activeStreams, query, pinnedOut,
}: HistoryProps & {
  activeStreams: ReadonlySet<string>;
  query?: string;
  pinnedOut?: boolean;
}) {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const [selectedKey, setSelectedKey] = useState<string | null>(null);

  const historyQuery = useQuery({ ...historyListQuery(canErp, botId), enabled, staleTime: 30_000 });

  useEffect(() => {
    const onActiveChat = (e: Event) => {
      const key = (e as CustomEvent<{ key?: string | null }>).detail?.key ?? null;
      setSelectedKey(key);
    };
    const onNewChat = () => setSelectedKey(null);
    window.addEventListener("obserp:ai-active-chat", onActiveChat);
    window.addEventListener("obserp:ai-new-chat", onNewChat);
    return () => {
      window.removeEventListener("obserp:ai-active-chat", onActiveChat);
      window.removeEventListener("obserp:ai-new-chat", onNewChat);
    };
  }, []);

  const entries = historyQuery.data ?? [];
  const untitled = th ? "แชทไม่มีชื่อ" : "Untitled chat";
  const term = query?.trim().toLowerCase();
  const grouped = useMemo(() => groupChatHistoryByRecency(
    term ? entries.filter(entry => (entry.title.trim() || untitled).toLowerCase().includes(term)) : entries,
  ), [entries, term, untitled]);

  if (pinnedOut) return null;

  const desktop = query !== undefined;
  let status;
  if (desktop && historyQuery.isError) {
    status = th ? "โหลดแชทไม่สำเร็จ" : "Could not load chats";
  } else if (historyQuery.isLoading) {
    if (desktop) status = th ? "กำลังโหลดแชท…" : "Loading chats…";
  } else if (entries.length === 0) {
    status = t("noRecentChats");
  } else if (!grouped.today.length && !grouped.earlier.length) {
    status = th ? "ไม่พบชื่อแชทที่ตรงกัน" : "No matching chat titles";
  }

  const renderGroup = (label: string, items: ChatHistoryEntry[]) => {
    if (items.length === 0) return null;
    return (
      <div className="cl-sidebar-chat-group">
        <p className="cl-sidebar-chat-label">{label}</p>
        <ul className="cl-sidebar-chat-list">
          {items.map((entry) => {
            const title = entry.title.trim() || untitled;
            const streaming = activeStreams.has(scopedRunKey(entry.key, botId));
            const active = selectedKey === entry.key;
            return (
              <li key={entry.key} className="cl-chat-history-line">
                <button
                  type="button"
                  className={`cl-sidebar-chat-item${active ? " is-active" : ""}`}
                  data-testid="sidebar-chat-item"
                  data-chat-key={entry.key}
                  aria-current={active ? "true" : undefined}
                  title={title}
                  onClick={() => {
                    setSelectedKey(entry.key);
                    onSelectEntry(entry);
                  }}
                >
                  {streaming ? (
                    <span
                      className="cl-chat-live-dot"
                      data-testid="sidebar-chat-live-dot"
                      aria-label={th ? "กำลังตอบกลับ" : "Streaming"}
                    />
                  ) : null}
                  <span className="cl-sidebar-chat-title">{title}<ChatTime value={entry.updated_at} /></span>
                </button>
                <ChatActions entry={entry} botId={botId} canErp={canErp} streaming={streaming} />
              </li>
            );
          })}
        </ul>
      </div>
    );
  };

  return (
    <section
      className="cl-sidebar-chats"
      data-testid="sidebar-chat-history"
      aria-label={t("recentChats")}
    >
      {status ? <p className="cl-sidebar-chat-empty" role={desktop ? "status" : undefined}>{status}</p> : null}
      {renderGroup(t("today"), grouped.today)}
      {renderGroup(t("earlier"), grouped.earlier)}
    </section>
  );
}

/** Pins or unpins a bot, flipping the cached row first so the star answers at once. */
export function useBotPin() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (bot: AiBot) => pinBot(bot.id, !bot.pinned, bot.sort_order),
    onMutate: (bot) => {
      client.setQueryData<{ items: AiBot[] }>(botsQueryKey, (prev) =>
        prev ? { ...prev, items: prev.items.map((b) => (b.id === bot.id ? { ...b, pinned: !bot.pinned } : b)) } : prev,
      );
    },
    onSettled: () => void client.invalidateQueries({ queryKey: botsQueryKey }),
  });
}

/** One bot row: icon badge, bold name, one-line preview of its last thread, live dot and pin toggle. */
export function BotRow({
  bot,
  active,
  streaming,
  onSelect,
  onTogglePin,
  meta,
}: {
  bot: AiBot;
  active: boolean;
  streaming: boolean;
  onSelect: () => void;
  onTogglePin?: () => void;
  meta?: string;
}) {
  const { locale } = useI18n();
  const th = locale === "th";
  const preview = bot.last_thread?.preview?.trim() || bot.description?.trim() || (th ? "เริ่มแชทใหม่" : "Start a new chat");
  return (
    <div className={`cl-bot-row${active ? " is-active" : ""}`} data-testid="bot-row" data-bot-id={bot.id}>
      <button type="button" className="cl-bot-row-main" aria-current={active ? "true" : undefined} title={bot.name} onClick={onSelect}>
        <BotBadge bot={bot} />
        <span className="cl-bot-row-text">
          <span className="cl-bot-row-name">{bot.name}</span>
          <span className="cl-bot-row-preview">{preview}</span>
        </span>
        {meta ? <span className="cl-bot-row-meta">{meta}</span> : null}
        {streaming ? <span className="cl-chat-live-dot" data-testid="bot-live-dot" aria-label={th ? "กำลังตอบกลับ" : "Streaming"} /> : null}
      </button>
      {onTogglePin ? (
        <button
          type="button"
          className={`cl-bot-pin${bot.pinned ? " is-pinned" : ""}`}
          data-testid="bot-pin-toggle"
          aria-pressed={bot.pinned}
          aria-label={bot.pinned ? (th ? `เลิกปักหมุด ${bot.name}` : `Unpin ${bot.name}`) : th ? `ปักหมุด ${bot.name}` : `Pin ${bot.name}`}
          onClick={onTogglePin}
        >
          {bot.pinned ? <PinOff size={13} aria-hidden /> : <Pin size={13} aria-hidden />}
        </button>
      ) : null}
    </div>
  );
}

/** Desktop /ai side panel: searchable bots (all or pinned) with the active bot's recent threads beneath it. */
export function BotThreadPanel({
  enabled,
  canErp,
  activeBotId,
  onSelectBot,
  onSelectEntry,
  onNewChat,
  onCreateBot,
}: {
  enabled: boolean;
  canErp: boolean;
  activeBotId: string | null;
  onSelectBot: (bot: AiBot) => void;
  onSelectEntry: (entry: ChatHistoryEntry) => void;
  onNewChat: () => void;
  /** Absent when the member may not create bots. */
  onCreateBot?: () => void;
}) {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const [query, setQuery] = useState("");
  const scopeId = useId();
  const [pinnedOnly, setPinnedOnly] = useState(false);
  const bots = useAiBots(enabled);
  const keys = useActiveStreamKeys();
  const pin = useBotPin();
  const items = bots.data?.items ?? [];
  const shown = new Set(filterBots(items, query, pinnedOnly));
  const active = items.find(bot => activeBotId === null ? bot.is_system_default : bot.id === activeBotId);
  const pinnedOut = pinnedOnly && !active?.pinned;
  const searchLabel = th ? "ค้นหาบอทหรือชื่อแชท" : "Search bots or chat titles";
  let scope = activeBotId === null
    ? (th ? "ค้นเฉพาะชื่อแชทเริ่มต้นที่โหลดแล้ว" : "Only loaded titles from default chats")
    : (th ? "ค้นเฉพาะชื่อแชทที่โหลดแล้วของบอทปัจจุบัน" : "Only loaded chat titles for the current bot");
  if (!active && (pinnedOnly || activeBotId !== null)) {
    scope = th ? "เลือกบอทเพื่อค้นหาชื่อแชทที่โหลดแล้ว" : "Select a bot to search its loaded chat titles";
  } else if (pinnedOut) {
    scope = th ? "บอทปัจจุบันไม่ได้ปักหมุด เลือกทั้งหมดเพื่อดูแชท" : "Current bot is not pinned. Choose All to see its chats.";
  }
  let botStatus;
  if (bots.isError) botStatus = th ? "โหลดบอทไม่สำเร็จ" : "Could not load bots";
  else if (bots.isLoading) botStatus = th ? "กำลังโหลดบอท…" : "Loading bots…";
  else if (!items.length) botStatus = th ? "ยังไม่มีบอท" : "No bots yet";
  else if (pinnedOnly && !items.some(bot => bot.pinned)) botStatus = th ? "ยังไม่มีบอทที่ปักหมุด" : "No pinned bots yet";
  else if (!shown.size) botStatus = pinnedOnly
    ? (th ? "ไม่พบบอทที่ปักหมุดที่ตรงกัน" : "No matching pinned bots")
    : (th ? "ไม่พบบอทที่ตรงกัน" : "No matching bots");

  const threads = (
    <RecentChats key={activeBotId ?? "default"} enabled={enabled} canErp={canErp} botId={activeBotId}
      onSelectEntry={onSelectEntry} activeStreams={keys} query={query} pinnedOut={pinnedOut} />
  );

  return (
    <section className="cl-bot-panel" data-testid="bot-thread-panel" aria-label={th ? "บอทและแชท" : "Bots and chats"}>
      <div className="cl-bot-panel-head">
        <label className="cl-bot-search">
          <Search size={14} aria-hidden />
          <input
            type="search"
            data-testid="bot-search"
            value={query}
            placeholder={searchLabel}
            aria-label={searchLabel}
            aria-describedby={scopeId}
            onChange={(e) => setQuery(e.target.value)}
          />
        </label>
        <button type="button" className="cl-bot-panel-plus" data-testid="sidebar-new-chat" aria-label={t("newChat")} title={t("newChat")} onClick={onNewChat}>
          <Plus size={16} aria-hidden />
        </button>
      </div>
      <div className="cl-bot-tabs" role="tablist" aria-label={th ? "ตัวกรองบอท" : "Bot filter"}>
        {[false, true].map((pinned) => (
          <button
            key={String(pinned)}
            type="button"
            role="tab"
            aria-selected={pinnedOnly === pinned}
            data-testid={pinned ? "bot-tab-pinned" : "bot-tab-all"}
            className={`cl-bot-tab${pinnedOnly === pinned ? " is-active" : ""}`}
            onClick={() => setPinnedOnly(pinned)}
          >
            {pinned ? (th ? "ปักหมุด" : "Pinned") : th ? "ทั้งหมด" : "All"}
          </button>
        ))}
      </div>
      <p id={scopeId} className="cl-sidebar-chat-empty">{scope}</p>
      <div className="cl-bot-list" data-testid="bot-list">
        {botStatus ? <p className="cl-sidebar-chat-empty" role="status">{botStatus}</p> : null}
        {items.map(bot => {
          // Keep history mounted under the same key across filters for selection, streams and stale queries.
          if (bot !== active && !shown.has(bot)) return null;
          return (
            <div key={bot.id} className="cl-bot-list-item">
              {shown.has(bot) ? (
                <BotRow
                  bot={bot}
                  active={bot === active}
                  streaming={botIsStreaming(bot, active?.id ?? null, keys)}
                  onSelect={() => onSelectBot(bot)}
                  onTogglePin={() => pin.mutate(bot)}
                />
              ) : null}
              {bot === active ? threads : null}
            </div>
          );
        })}
        {!active && activeBotId === null ? threads : null}
      </div>
      {onCreateBot ? (
        <button type="button" className="cl-bot-create" data-testid="bot-create-trigger" onClick={onCreateBot}>
          <Plus size={14} aria-hidden />
          <span>{th ? "สร้างบอทใหม่" : "New bot"}</span>
        </button>
      ) : null}
    </section>
  );
}
