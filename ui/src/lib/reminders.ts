// Chat reminders: the AI proposes, the maker confirms the card, obserpd fires it as an in-app
// notification. The desktop app's hidden window keeps this page alive and turns it into a native
// macOS notification through the obserpNotify message handler (obserp/cmd/obserp).
import { useEffect, useRef } from "react";
import { fetchJSON } from "./api";

export type ReminderStatus = "pending" | "sent" | "missed" | "not_sent" | "cancelled";
export interface Reminder {
  id: string;
  text: string;
  remind_at: string;
  sent_at?: string | null;
  status: ReminderStatus;
}

export const REMINDER_STATUS_TH: Record<ReminderStatus, string> = {
  pending: "รอเตือน",
  sent: "เตือนแล้ว",
  missed: "เตือนช้า เพราะแอปปิดอยู่",
  not_sent: "ไม่ได้เตือน",
  cancelled: "ยกเลิกแล้ว",
};

export function reminderKeys(session: { org_id?: string; user_id?: string } | null) {
  return {
    list: ["reminders", session?.org_id, session?.user_id],
    hub: ["erp", "hub-summary", session?.org_id, session?.user_id],
  };
}

export async function listReminders(): Promise<Reminder[]> {
  return (await fetchJSON<{ items: Reminder[] | null }>("/api/v2/ai/reminders")).items ?? [];
}

export async function cancelReminder(id: string): Promise<void> {
  await fetchJSON("/api/v2/ai/reminders/cancel", { method: "POST", body: JSON.stringify({ id }) });
}

type NativeBridge = { messageHandlers?: { obserpNotify?: { postMessage: (m: unknown) => void } } };

/** Posts a native notification when running inside the obserp desktop app; a browser does nothing. */
function notifyNative(title: string, body: string) {
  try {
    (window as unknown as { webkit?: NativeBridge }).webkit?.messageHandlers?.obserpNotify?.postMessage({ title, body });
  } catch {
    // not in the desktop app
  }
}

const SEEN_KEY = "obserp.reminders.alerted";
function readSeen(): Set<string> {
  try {
    return new Set(JSON.parse(localStorage.getItem(SEEN_KEY) ?? "[]") as string[]);
  } catch {
    return new Set();
  }
}
function writeSeen(seen: Set<string>) {
  try {
    localStorage.setItem(SEEN_KEY, JSON.stringify([...seen].slice(-200)));
  } catch {
    // a private window keeps no record; a reminder may then alert again on the next open
  }
}

/** Reminders that fired (on time or late) in the last week and have not alerted on this device. */
export function newlyFired(items: Reminder[], seen: Set<string>, now = Date.now()): Reminder[] {
  return items.filter(
    (r) => (r.status === "sent" || r.status === "missed") && !seen.has(r.id) && r.sent_at && now - Date.parse(r.sent_at) < 7 * 864e5,
  );
}

/**
 * Alerts the signed-in user when one of their reminders fires: a toast in the app and a native
 * notification in the desktop app. It checks on open (reminders that fired while the app was quit
 * show as late, never dropped) and again on every notifications event from /ws.
 */
export function useReminderAlerts(enabled: boolean, toast: (title: string) => void) {
  const toastRef = useRef(toast);
  toastRef.current = toast;
  useEffect(() => {
    if (!enabled) return;
    let alive = true;
    let socket: WebSocket | null = null;
    let retry: number | undefined;
    const check = async () => {
      let items: Reminder[];
      try {
        items = await listReminders();
      } catch {
        return;
      }
      if (!alive) return;
      const seen = readSeen();
      for (const r of newlyFired(items, seen)) {
        seen.add(r.id);
        const title = r.status === "missed" ? "เตือนช้า เพราะแอปปิดอยู่" : "เตือนความจำ";
        toastRef.current(`${title}: ${r.text}`);
        notifyNative(title, r.text);
      }
      writeSeen(seen);
    };
    const connect = () => {
      if (!alive || typeof WebSocket === "undefined") return;
      socket = new WebSocket(`${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/ws`);
      socket.onopen = () => void check(); // catch up on anything that fired while disconnected
      socket.onmessage = (e) => {
        try {
          if ((JSON.parse(String(e.data)) as { channel?: string }).channel === "db.notifications") void check();
        } catch {
          // not an event
        }
      };
      socket.onclose = () => {
        if (alive) retry = window.setTimeout(connect, 15_000);
      };
    };
    connect();
    return () => {
      alive = false;
      window.clearTimeout(retry);
      socket?.close();
    };
  }, [enabled]);
}
