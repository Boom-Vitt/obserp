import { useEffect, useRef, useState } from "react";
import { isWorkEvent, unread, type InboxItem } from "../../lib/personalInbox";

type Notice = { action: "reset" } | { action: "enable"; scope: string } | { action: "notify"; scope: string; count: number };

function nativeBridge() {
  if (typeof window === "undefined") return;
  const host = window as Window & {
    webkit?: { messageHandlers?: { obserpInbox?: { postMessage(m: Notice): void } } };
    obserpNativeAndroid?: { inbox?(s: string): void };
  };
  const ios = host.webkit?.messageHandlers?.obserpInbox;
  const android = host.obserpNativeAndroid;
  if (ios?.postMessage) return (m: Notice) => ios.postMessage(m);
  if (android?.inbox) return (m: Notice) => android.inbox!(JSON.stringify(m));
}

export function useInboxAlerts(items: InboxItem[] | undefined, th: boolean, denied: boolean, pushedWork = false) {
  const [send] = useState(nativeBridge);
  const [status, setStatus] = useState<"off"|"asking"|"on"|"denied">("off");
  const scope = useRef("");
  const seen = useRef(new Set<string>());
  useEffect(() => {
    if (!send) return;
    if (denied) {
      setStatus("off");
      return;
    }
    const reply = (event: Event) => {
      const detail = (event as CustomEvent).detail;
      if (scope.current && detail?.scope === scope.current) {
        setStatus(detail.enabled === true ? "on" : "denied");
      }
    };
    window.addEventListener("obserp:inbox-consent", reply);
    return () => {
      window.removeEventListener("obserp:inbox-consent", reply);
      scope.current = "";
      try { send({ action: "reset" }); } catch { /* host detached */ }
    };
  }, [send, denied]);

  useEffect(() => {
    if (!send || !items) return;
    let count = 0;
    for (const item of items) {
      if (!unread(item) || item.link === "/reminders" || seen.current.has(item.id)) continue;
      seen.current.add(item.id);
      if (!pushedWork || !isWorkEvent(item)) count++;
    }
    if (status === "on" && count) {
      try { send({ action: "notify", scope: scope.current, count: Math.min(count, 200) }); }
      catch { setStatus("denied"); }
    }
  }, [items, send, status, pushedWork]);

  if (!send || !items) return null;
  const active = status === "on" || status === "asking";
  return <div>
    <button type="button" className="cl-btn" aria-pressed={status === "on"} onClick={() => {
      scope.current = active ? "" : crypto.randomUUID();
      setStatus(active ? "off" : "asking");
      try { send(active ? { action: "reset" } : { action: "enable", scope: scope.current }); }
      catch { setStatus("denied"); }
    }}>
      {active ? (th ? "ปิดการแจ้งเตือน" : "Turn off alerts") : (th ? "แจ้งเตือนระหว่างใช้งานครั้งนี้" : "Enable alerts for this session")}
    </button>
    {status === "denied" && <p role="status">{th ? "เปิดไม่ได้ ตรวจสิทธิ์การแจ้งเตือน" : "Alerts unavailable. Check device permissions."}</p>}
  </div>;
}
