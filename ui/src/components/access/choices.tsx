import { useRef, useState } from "react";
import { groupAccessRoles } from "../../lib/access-roles";
import type { AccountRole, AccountsDirectory } from "../../lib/accountsApi";

// The server fills an unset name with the sign-in email, so a name holding "@" is treated as no name at all.
export const unnamed = (name?: string | null) => !name?.trim() || name.includes("@");
export const displayName = (name: string | null | undefined, th: boolean) =>
  unnamed(name) ? (th ? "ผู้ใช้ไม่มีชื่อแสดง" : "User without a display name") : name!.trim();

export function ChoiceCountNote({ th }: { th: boolean }) {
  return <p className="text-sm text-[var(--muted-ink)]">{th
    ? "นับเฉพาะตัวเลือกในรายการก่อนค้นหา หากมีตัวเลือกอื่นที่เลือกไว้ ระบบจะเก็บไว้ตามเดิม"
    : "Counts cover listed choices before filtering. Any unlisted selections are retained."}</p>;
}

export function useChoiceSearch(th: boolean, label: string) {
  const [query, setQuery] = useState("");
  const input = useRef<HTMLInputElement>(null);
  const needle = query.trim().toLowerCase();
  const clear = () => setQuery("");
  const field = (
    <div className="flex items-center gap-2">
      <input ref={input} type="search" autoComplete="off" className="cl-input min-h-11 min-w-0! flex-1" aria-label={label} placeholder={label}
        value={query} onChange={e => setQuery(e.target.value)}
        onKeyDown={e => {
          if (e.key === "Enter") e.preventDefault();
          if (e.key === "Escape" && query) {
            e.preventDefault();
            e.stopPropagation();
            clear();
          }
        }} />
      {query && <button type="button" className="cl-btn min-h-11 shrink-0" onClick={() => { clear(); input.current?.focus(); }}>
        {th ? "ล้างคำค้น" : "Clear search"}
      </button>}
    </div>
  );
  const empty = <p role="status" className="text-sm">{needle
    ? th ? "ไม่พบตัวเลือกที่ตรงกับคำค้น" : "No matching choices"
    : th ? "ไม่มีตัวเลือกในรายการนี้" : "No choices available"}</p>;
  return { field, empty, clear, matches: (text: string) => text.toLowerCase().includes(needle) };
}

export function useAccountChoices(th: boolean, jobRoles: AccountRole[], branches: NonNullable<AccountsDirectory["branches"]>,
  bots: NonNullable<AccountsDirectory["bots"]> = []) {
  const categories = [
    jobRoles.length > 0 && (th ? "ตำแหน่งงาน" : "job roles"),
    branches.length > 0 && (th ? "สาขา" : "branches"),
    bots.length > 0 && (th ? "บอท" : "bots"),
  ].filter(Boolean);
  const { field, matches, empty } = useChoiceSearch(th, (th ? "ค้นหา" : "Search ") + categories.join(th ? " " : ", "));
  const groups = groupAccessRoles(jobRoles.filter(r => matches(r.th) || matches(r.en)));
  const shownBranches = branches.filter(b => matches(b.name));
  const shownBots = bots.filter(b => matches(b.name));
  // Count choices from the full allowed lists. A filter never changes the draft.
  function summary(base: AccountRole | undefined, picked: string[], codes: string[], botIds: string[] = [], custom?: string) {
    const selected = [
      base && (th ? `ระดับบัญชีหลัก ${base.th}` : `Base role ${base.en}`),
      custom && (th ? `บทบาทกำหนดเอง ${custom}` : `Custom role ${custom}`),
      jobRoles.length > 0 && `${th ? "ตำแหน่งงาน" : "Job roles"} ${jobRoles.filter(r => picked.includes(r.key)).length}`,
      branches.length > 0 && `${th ? "สาขา" : "Branches"} ${branches.filter(b => codes.includes(b.code)).length}`,
      bots.length > 0 && `${th ? "บอท" : "Bots"} ${bots.filter(b => botIds.includes(b.id)).length}`,
    ].filter(Boolean);
    return selected.length > 0 && <>
      <output className="block wrap-anywhere text-sm">{th ? "เลือกไว้" : "Selected"} · {selected.join(" · ")}</output>
      <ChoiceCountNote th={th} />
    </>;
  }
  const search = <>{categories.length > 0 && field}{!groups.length && !shownBranches.length && !shownBots.length && empty}</>;
  return { search, groups, branches: shownBranches, bots: shownBots, summary };
}
