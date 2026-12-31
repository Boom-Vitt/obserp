import {
  BookOpen, Briefcase, Building2, Calculator, Cpu, Database, FileText, Package, Shield, Sparkles,
  Stethoscope, Users, type LucideIcon,
} from "lucide-react";
import { BOT_AVATAR_KEYS, type AiBot, type BotIconKey } from "../../lib/aiBotsApi";

/** The 13 stroke icons behind a bot's icon_key; "monogram" draws the name's first letter instead. */
export const BOT_ICONS: Record<Exclude<BotIconKey, "monogram">, LucideIcon> = {
  bot: Cpu,
  sparkles: Sparkles,
  "book-open": BookOpen,
  briefcase: Briefcase,
  "building-2": Building2,
  shield: Shield,
  calculator: Calculator,
  package: Package,
  users: Users,
  stethoscope: Stethoscope,
  database: Database,
  cpu: Cpu,
  "file-text": FileText,
};

export function botAvatar(bot: AiBot) {
  if (bot.avatar_key) return bot.avatar_key;
  switch (bot.slug) {
    case "erp-assistant": case "obserp-general": return "orbi-eye";
    case "knowledge-sop": case "kb-librarian": case "knowledge-librarian": return "luma-owl";
    case "ocr-analyst": case "document-analyst": return "kora-fox";
  }
}

export function BotBadge({ bot, size = 28 }: { bot: AiBot; size?: number }) {
  const avatarKey = botAvatar(bot);
  return <BotIcon avatarKey={avatarKey} iconKey={bot.icon_key} name={bot.name} size={avatarKey ? size : size - 12} />;
}

export function BotIcon({ avatarKey, iconKey, name = "", size = 16 }: { avatarKey?: string; iconKey?: string; name?: string; size?: number }) {
  if (BOT_AVATAR_KEYS.some(key => key === avatarKey)) {
    return (
      <img className="cl-bot-emblem ob-mascot-img" src={`/mascots/${avatarKey}.svg`} alt={name}
        width={size} height={size} style={{ padding: size * 0.09 }} loading="lazy" />
    );
  }
  const Icon = iconKey && Object.hasOwn(BOT_ICONS, iconKey) ? BOT_ICONS[iconKey as keyof typeof BOT_ICONS] : null;
  return (
    <span className="cl-bot-icon" aria-hidden style={{ width: size + 12, height: size + 12, fontSize: size * 0.8 }}>
      {Icon ? <Icon size={size} strokeWidth={1.75} /> : iconKey === "monogram" ? (name.trim()[0] ?? "B").toUpperCase() : <Cpu size={size} strokeWidth={1.75} />}
    </span>
  );
}
