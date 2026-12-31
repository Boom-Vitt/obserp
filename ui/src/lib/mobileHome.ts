// Pure helpers for the Local AI Home and the phone branch picker. Money stays in integer satang.
import { useSyncExternalStore } from "react";

/** Masked text never contains the amount, so it cannot leak into the DOM or logs. */
export function maskedBaht(value: number, revealed: boolean): string {
  if (!revealed) return "฿•••••";
  return `฿${Math.floor(value / 100).toLocaleString("en-US")}.${String(value % 100).padStart(2, "0")}`;
}

export function thaiDay(date: string): string {
  const parts = Object.fromEntries(
    new Intl.DateTimeFormat("th-TH", { weekday: "long", day: "numeric", month: "short", year: "numeric", timeZone: "UTC" })
      .formatToParts(new Date(date + "T12:00:00Z"))
      .map((p) => [p.type, p.value]),
  );
  return `${parts.weekday}ที่ ${parts.day} ${parts.month} ${parts.year}`;
}

/** Today's business date in Bangkok. */
export function bangkokToday(now = Date.now()): string {
  return new Date(now + 7 * 3_600_000).toISOString().slice(0, 10);
}

export function needsBranchPicker(sites: { selectable: boolean }[], remembered: boolean, pickedThisSession: boolean): boolean {
  return !remembered && !pickedThisSession && sites.filter((s) => s.selectable).length > 1;
}

// Per-session reveal for the 👁 toggle and the "picked this session" mark. Storage can be
// unavailable (private mode); then the state lives only in memory for this page.
const memory = new Map<string, string>();
const listeners = new Set<() => void>();
function sessionFlag(key: string): boolean {
  try {
    return sessionStorage.getItem(key) === "1";
  } catch {
    return memory.get(key) === "1";
  }
}
export function setSessionFlag(key: string, on: boolean) {
  memory.set(key, on ? "1" : "0");
  try {
    if (on) sessionStorage.setItem(key, "1");
    else sessionStorage.removeItem(key);
  } catch {
    /* memory fallback above */
  }
  listeners.forEach((l) => l());
}
export function useSessionFlag(key: string): [boolean, (on: boolean) => void] {
  const value = useSyncExternalStore(
    (l) => (listeners.add(l), () => listeners.delete(l)),
    () => sessionFlag(key),
    () => false,
  );
  return [value, (on) => setSessionFlag(key, on)];
}
export const REVEAL_AMOUNTS = "obserp-reveal-amounts";
export const pickedBranchKey = (sessionId: string) => "obserp-branch-picked:" + sessionId;
