export interface InboxItem {
  id: string;
  kind: "approval" | "work" | "reminder" | "notification" | "routine";
  title: string;
  created_at: string;
  due_at?: string;
  read_at?: string;
  bot_id?: string;
  routine_id?: string;
  link?: string;
  event?: string;
}

/** Workflow alerts: fixed words with no record details, and they open /my-work only. */
export const WORK_EVENTS: Record<string, { th: string; en: string }> = {
  work_queued: { th: "คุณมีงานใหม่", en: "You have new work." },
  work_late: { th: "มีงานเกินเวลา", en: "Work is late." },
  work_cancelled: { th: "งานของคุณถูกยกเลิก", en: "Work you had was cancelled." },
  work_moved: { th: "งานของคุณไม่ได้อยู่กับคุณแล้ว", en: "Work you had is no longer with you." },
};
export const isWorkEvent = (i: InboxItem) => i.kind === "notification" && !!i.event && Object.hasOwn(WORK_EVENTS, i.event);

export interface Routine {
  revision: string;
  id: string;
  bot_id: string;
  title: string;
  cadence: "once" | "daily" | "weekdays" | "weekly";
  kind: "briefing" | "approvals" | "due";
  next_run_at: string;
  enabled: boolean;
  last_run_at?: string;
}

export const itemKey = (i: InboxItem) => i.kind + ":" + i.id;
export const unread = (i: InboxItem) => !i.read_at && (i.kind === "notification" || i.kind === "routine");
/** New to the person and for them to act on. A sign-in notice is there to look up, and an alert about work is already counted as work. */
export const counted = (i: InboxItem) => unread(i) && i.event !== "new_sign_in" && !isWorkEvent(i);
export const pending = (i: InboxItem) => i.kind === "approval" || i.kind === "work";
export const finished = (r: Routine) => r.cadence === "once" && !!r.last_run_at;

export function inboxRows(items: InboxItem[]) {
  const unique = new Map(items.map(i => [itemKey(i), i]));
  return [...unique.values()].sort((a,b) => Number(!!a.read_at) - Number(!!b.read_at));
}

export function displayTitle(i: InboxItem, th: boolean) {
  if (isWorkEvent(i)) return WORK_EVENTS[i.event!][th ? "th" : "en"];
  if (i.kind === "notification" && i.event === "hr_approval_requested" && i.link === "/self-service")
    return th ? "มีการส่งคำขอฝ่ายบุคคลให้คุณพิจารณา" : "An HR request was sent to you for review.";
  if (th) return i.title;
  if (i.kind === "approval") return "Pending approval";
  if (i.kind !== "routine") return i.title;
  return i.title.replace(/ · คำขอของฉันรออนุมัติ (\d+)$/, " · My pending approvals $1")
    .replace(/ · (?:รออนุมัติ (\d+) · )?เตือนใน 24 ชม\. (\d+) · (?:แจ้งเตือนที่)?ยังไม่อ่าน (\d+)$/,
      (_, a, r, n) => (a ? " · Pending approvals " + a : "") + " · Reminders in 24h " + r + " · Unread " + n);
}

export function bangkokInput(ms: number) {
  return new Date(ms + 7 * 3600000).toISOString().slice(0, 16);
}

export function scheduleTime(input: string, cadence: Routine["cadence"], now: number) {
  const at = Date.parse(input + ":00+07:00");
  if (!(at > now && at <= now + 366 * 86400000) || bangkokInput(at) !== input) return;
  if (cadence === "weekdays" && [0, 6].includes(new Date(input.slice(0, 10)).getUTCDay())) return;
  return new Date(at).toISOString();
}
