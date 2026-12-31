import { ChevronDown, MessageSquarePlus, Plus, Search, X } from "lucide-react";
import { useState } from "react";
import { botFolder, filterBots, type AiBot, type BotFolder } from "../../lib/aiBotsApi";
import { useI18n } from "../../lib/i18n";
import { BotRow, botIsStreaming, useActiveStreamKeys, useAiBots, useBotPin } from "../SidebarChatHistory";
import { BotBadge } from "./BotIcon";

const FOLDERS: { id: BotFolder; th: string; en: string }[] = [
  { id: "system", th: "ผู้ช่วยหลัก", en: "Main assistants" },
  { id: "personal", th: "บอทส่วนตัว", en: "My bots" },
  { id: "shared", th: "บอทองค์กร/แผนก", en: "Organization bots" },
];

/** "@ภาษี" and "ภาษี" search the same; the @ only says "start a chat with this bot". */
export const hubQuery = (raw: string) => raw.trim().replace(/^@+/, "");

/** Mobile /ai root: pinned bot tiles, bots in three folders, and a floating search pill. Tapping a bot opens its chat. */
export function MobileBotHub({
  enabled,
  activeBotId,
  onOpenBot,
  onNewChat,
  onCreateBot,
}: {
  enabled: boolean;
  activeBotId: string | null;
  onOpenBot: (bot: AiBot) => void;
  onNewChat: () => void;
  onCreateBot?: () => void;
}) {
  const { locale } = useI18n();
  const th = locale === "th";
  const [raw, setRaw] = useState("");
  const bots = useAiBots(enabled);
  const keys = useActiveStreamKeys();
  const pin = useBotPin();
  const items = (bots.data?.items ?? []).map(bot =>
    !th && bot.is_system_default && bot.name === "ผู้ช่วยกลาง obserp" ? { ...bot, name: "obserp Assistant" } : bot,
  );
  const query = hubQuery(raw);
  const shown = filterBots(items, query);
  const pinned = shown.filter((b) => b.pinned);
  const highlighted = activeBotId ?? items.find((b) => b.is_system_default)?.id ?? null;
  const date = (iso?: string) =>
    iso ? new Date(iso).toLocaleDateString(th ? "th-TH" : "en-GB", { day: "numeric", month: "short" }) : undefined;

  return (
    <section className="cl-bot-hub" data-testid="mobile-bot-hub" aria-label={th ? "บอทและแชท" : "Bots and chats"}>
      <div className="cl-bot-hub-tiles" data-testid="hub-pinned-row">
        {pinned.map((bot) => (
          <button key={bot.id} type="button" className="cl-bot-hub-tile" data-testid="hub-pinned-tile" onClick={() => onOpenBot(bot)}>
            <BotBadge bot={bot} size={36} />
            <span>{bot.name}</span>
          </button>
        ))}
        {onCreateBot ? (
          <button type="button" className="cl-bot-hub-tile is-create" data-testid="hub-create-bot" onClick={onCreateBot}>
            <span className="cl-bot-icon" aria-hidden style={{ width: 32, height: 32 }}>
              <Plus size={20} strokeWidth={1.75} />
            </span>
            <span>{th ? "สร้างบอท" : "New bot"}</span>
          </button>
        ) : null}
      </div>

      {query && !bots.isLoading && !shown.length ? (
        <p className="cl-bot-hub-empty" role="status">{th ? "ไม่พบบอทที่ตรงกัน" : "No matching bots"}</p>
      ) : items.length === 0 ? (
        <button type="button" className="cl-bot-hub-empty" data-testid="hub-new-chat" onClick={onNewChat}>
          <MessageSquarePlus size={18} aria-hidden />
          <span>{bots.isLoading ? (th ? "กำลังโหลดบอท..." : "Loading bots...") : th ? "เริ่มแชทใหม่กับผู้ช่วย AI" : "Start a new chat with the AI assistant"}</span>
        </button>
      ) : null}

      {FOLDERS.map((folder) => {
        const rows = shown.filter((b) => botFolder(b) === folder.id);
        if (rows.length === 0) return null;
        return (
          <details key={folder.id} className="cl-bot-hub-folder" data-testid={`hub-folder-${folder.id}`} open>
            <summary>
              <span>{th ? folder.th : folder.en}</span>
              <span className="cl-bot-hub-count">{rows.length}</span>
              <ChevronDown size={14} aria-hidden className="cl-nav-chevron" />
            </summary>
            {rows.map((bot) => (
              <BotRow
                key={bot.id}
                bot={bot}
                active={bot.id === highlighted}
                streaming={botIsStreaming(bot, highlighted, keys)}
                meta={date(bot.last_thread?.updated_at)}
                onSelect={() => onOpenBot(bot)}
                onTogglePin={() => pin.mutate(bot)}
              />
            ))}
          </details>
        );
      })}

      <form
        className="cl-bot-hub-pill"
        role="search"
        onSubmit={(e) => {
          e.preventDefault();
          if (query && !shown.length) return;
          const first = shown[0];
          if (first) onOpenBot(first);
          else onNewChat();
        }}
      >
        <Search size={16} aria-hidden />
        <input
          type="search"
          data-testid="hub-search"
          enterKeyHint="go"
          value={raw}
          placeholder={th ? "ค้นหาหรือพิมพ์ @ เพื่อเริ่มแชท..." : "Search or type @ to start a chat..."}
          aria-label={th ? "ค้นหาบอท" : "Search bots"}
          onChange={(e) => setRaw(e.target.value)}
        />
        {raw && <button type="button" className="cl-btn" data-testid="hub-search-clear" aria-label={th ? "ล้างการค้นหา" : "Clear search"} onClick={() => setRaw("")}>
          <X size={16} aria-hidden />
        </button>}
      </form>
    </section>
  );
}
