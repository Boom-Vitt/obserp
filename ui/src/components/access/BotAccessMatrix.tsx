import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Bot, Globe2, Users } from "lucide-react";
import { useState } from "react";
import { accountsQueryRoot, type AccountBot, type AccountMember, type AccountRole } from "../../lib/accountsApi";
import { botErrorText, fetchBot, putBotAcl, type AiBot, type BotAclEntry } from "../../lib/aiBotsApi";
import { displayName } from "./choices";

type Level = "" | "use" | "manage";
const toneClass = { danger: "text-[var(--danger)]", warn: "text-[var(--warn)]", ok: "text-[var(--ok)]" } as const;

/** Restricted access_count counts grants. Comparing it with active staff is only a review cue. */
export function reachTone(bot: AccountBot, staff: number): keyof typeof toneClass {
  if (bot.visibility === "org") return "danger";
  return bot.access_count * 2 > staff ? "warn" : "ok";
}

function LevelSelect({ name, label, value, disabled, onChange, th }: { name: string; label: string; value: Level; disabled: boolean; onChange: (v: Level) => void; th: boolean }) {
  return (
    <li className="flex min-h-11 flex-wrap items-center justify-between gap-2 border-b border-[var(--border)] py-1 last:border-b-0">
      <span className="min-w-0 break-words">{name}</span>
      <select aria-label={label} className="cl-select min-h-11" value={value} disabled={disabled} onChange={(e) => onChange(e.target.value as Level)}>
        <option value="">{th ? "ไม่มีสิทธิ์" : "No access"}</option>
        <option value="use">{th ? "ใช้งาน" : "Use"}</option>
        <option value="manage">{th ? "จัดการ" : "Manage"}</option>
      </select>
    </li>
  );
}

function BotAcl({ botId, roles, members, canEdit, th }: { botId: string; roles: AccountRole[]; members: AccountMember[]; canEdit: boolean; th: boolean }) {
  const qc = useQueryClient();
  const key = ["ai-bots", "item", botId] as const;
  const detail = useQuery({ queryKey: key, queryFn: () => fetchBot(botId) });
  const entries = detail.data?.acl ?? [];
  const save = useMutation({
    mutationFn: (next: BotAclEntry[]) => putBotAcl(botId, next),
    onSuccess: (reply) => {
      qc.setQueryData<AiBot>(key, (bot) => (bot ? { ...bot, acl: reply.entries } : bot));
      void qc.invalidateQueries({ queryKey: key, exact: true });
      void qc.invalidateQueries({ queryKey: accountsQueryRoot });
    },
  });
  const level = (type: BotAclEntry["subject_type"], id: string): Level =>
    entries.find((e) => e.subject_type === type && e.subject_id === id)?.access_level ?? "";
  const change = (type: BotAclEntry["subject_type"], id: string, value: Level) => {
    // The PUT replaces the whole list, so send every other subject unchanged and this one at its new level.
    const rest = entries
      .filter((e) => !(e.subject_type === type && e.subject_id === id))
      .map(({ subject_type, subject_id, access_level }) => ({ subject_type, subject_id, access_level }));
    save.mutate(value ? [...rest, { subject_type: type, subject_id: id, access_level: value }] : rest);
  };

  if (detail.isPending) return <p role="status">{th ? "กำลังโหลดสิทธิ์บอท…" : "Loading bot access…"}</p>;
  if (detail.isError) return <p className="cl-auth-alert" role="alert">{botErrorText(detail.error, th)}</p>;
  if (!detail.data?.acl) return null;
  const busy = !canEdit || detail.data.can_manage === false || save.isPending;
  return (
    <div className="space-y-3">
      {save.isError && <p className="cl-auth-alert" role="alert">{botErrorText(save.error, th)}</p>}
      <section className="space-y-1">
        <h4 className="font-semibold">{th ? "ตามตำแหน่งงาน" : "By job role"}</h4>
        <ul>
          {roles.map((r) => (
            <LevelSelect key={r.key} th={th} name={th ? r.th : r.en} label={th ? `สิทธิ์ของบทบาท ${r.th}` : `Access for ${r.en}`} value={level("role", r.key)} disabled={busy} onChange={(v) => change("role", r.key, v)} />
          ))}
        </ul>
      </section>
      <section className="space-y-1">
        <h4 className="font-semibold">{th ? "รายบุคคล" : "By person"}</h4>
        <ul>
          {members.map((m) => (
            <LevelSelect key={m.id} th={th} name={displayName(m.name, th)} label={th ? `สิทธิ์ของ ${displayName(m.name, th)}` : `Access for ${displayName(m.name, th)}`} value={level("user", m.id)} disabled={busy} onChange={(v) => change("user", m.id, v)} />
          ))}
        </ul>
      </section>
    </div>
  );
}

export default function BotAccessMatrix({ bots, roles, members, canEdit, th }: {
  bots: AccountBot[]; roles: AccountRole[]; members: AccountMember[]; canEdit: boolean; th: boolean;
}) {
  const [selected, setSelected] = useState<string | null>(null);
  const active = members.filter((m) => m.active);
  const visible = bots.filter(bot => bot.visibility !== "private");
  if (visible.length === 0) return <p className="cl-card text-[var(--muted-ink)]">{th ? "ยังไม่มีบอทในบริษัทนี้" : "No bots in this workspace yet."}</p>;
  return (
    <ul className="grid gap-3 lg:grid-cols-2">
      {visible.map((bot) => {
        const tone = reachTone(bot, active.length);
        const open = selected === bot.id;
        return (
          <li key={bot.id} className={`cl-card min-w-0 space-y-2 ${open ? "lg:col-span-2" : ""}`}>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <button type="button" aria-pressed={open} className="cl-btn min-h-11 min-w-0 max-w-full" onClick={() => setSelected(open ? null : bot.id)}>
                <Bot size={16} aria-hidden className="shrink-0" />
                <span className="truncate">{bot.name}</span>
              </button>
              <span className="flex items-center gap-1 text-sm text-[var(--muted-ink)]">
                {bot.visibility === "org" ? <Globe2 size={14} aria-hidden /> : <Users size={14} aria-hidden />}
                {bot.visibility === "org" ? (th ? "ทุกคนในบริษัท" : "Whole workspace") : th ? "จำกัดสิทธิ์" : "Restricted"}
              </span>
            </div>
            <p className={`text-2xl font-bold tabular-nums ${toneClass[tone]}`} data-tone={tone}>
              {bot.visibility === "org"
                ? th ? `สมาชิกที่ใช้งานอยู่ ${active.length} คน` : `Active members ${active.length}`
                : th ? `สิทธิ์ที่ตั้งไว้ ${bot.access_count} รายการ` : `${bot.access_count} grant ${bot.access_count === 1 ? "entry" : "entries"}`}
            </p>
            {tone === "warn" && <p className="text-sm">{th
              ? "ควรตรวจสอบสิทธิ์ เพราะจำนวนรายการเกินครึ่งหนึ่งของจำนวนสมาชิกที่ใช้งานอยู่"
              : "Review grants. The entry count exceeds half the active member count."}</p>}
            {open && <BotAcl botId={bot.id} roles={roles} members={active} canEdit={canEdit} th={th} />}
          </li>
        );
      })}
    </ul>
  );
}
