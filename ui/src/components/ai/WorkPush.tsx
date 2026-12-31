import { useEffect, useRef, useState } from "react";
import { useAuthSession } from "../AuthGate";
import { fetchJSON } from "../../lib/api";
import { actionable, type WorkTarget } from "../../routes/workflow/useMyWork";

type Bridge = { pushEnvironment?: string; postMessage: (notice: object) => void };
type Registration = { configured: boolean; registered: boolean; environment: string };
type Status = "off" | "asking" | "on" | "disabled" | "unavailable" | "denied" | "stopping" | "unknown" | "paused";
const path = "/api/v2/workflow/push";

function iosInbox() {
  if (typeof window === "undefined") return;
  const host = window as Window & { webkit?: { messageHandlers?: { obserpInbox?: Bridge } } };
  const bridge = host.webkit?.messageHandlers?.obserpInbox;
  return bridge?.pushEnvironment && ["production","sandbox"].includes(bridge.pushEnvironment) ? bridge : undefined;
}

// PersonalInbox remounts on a new login, branch, role or permission set.
export function useWorkPush(th: boolean, open?: (item?: WorkTarget) => void) {
  const { session } = useAuthSession();
  const org = session?.org_id, login = session?.session_id, site = session?.operating_site ?? "*";
  const bridge = open && org && login ? iosInbox() : undefined;
  const [status, setStatus] = useState<Status>("disabled");
  const current = useRef<null | ((enable: boolean) => void)>(null);
  const onOpen = useRef(open);
  useEffect(() => { onOpen.current = open; }, [open]);

  useEffect(() => {
    if (!bridge) return;
    const scope = crypto.randomUUID();
    const abort = new AbortController();
    const signal = abort.signal;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let removing = false;
    const send = (action: string, fields = {}) => bridge.postMessage({action, scope, ...fields});
    const enroll = (prompt: boolean) => {
      setStatus("asking");
      clearTimeout(timer);
      timer = setTimeout(() => setStatus("unknown"), 35000);
      try { send("workEnable", {prompt, session:login, org, site, environment:bridge.pushEnvironment}); }
      catch { clearTimeout(timer); setStatus("unavailable"); }
    };
    const remove = async (denied: boolean) => {
      if (removing || signal.aborted) return;
      removing = true;
      setStatus("stopping");
      clearTimeout(timer);
      try {
        const result = await fetchJSON<Registration>(path, {method:"DELETE", cache:"no-store", signal});
        if (!signal.aborted) setStatus(result.registered !== false ? "unknown" :
          !result.configured || result.environment !== bridge.pushEnvironment ? "disabled" : denied ? "denied" : "off");
      } catch { if (!signal.aborted) setStatus("unknown"); }
      finally { removing = false; }
    };
    const showWork = async () => {
      // The lock-screen alert carries no reference. Resolve against live rights only.
      try {
        const { fetchMyWork } = await import("../../lib/workflow");
        const { items } = await fetchMyWork(signal);
        if (signal.aborted) return;
        const available = items.filter(i => !i.moved && !i.cancelled && actionable(i, session?.operating_site));
        onOpen.current?.(available.length === 1 ? {id:available[0].id, attempt:available[0].attempt} : undefined);
      } catch { if (!signal.aborted) onOpen.current?.(); }
    };
    const receive = (e: Event) => {
      const result = (e as CustomEvent).detail;
      if (result?.scope !== scope || signal.aborted || removing) return;
      if (result.status === "tap") { void showWork(); return; }
      clearTimeout(timer);
      if (result.status === "denied") void remove(true);
      else setStatus(result.status === "on" ? "on" : "unknown");
    };
    current.current = enable => { if (enable) enroll(true); else void remove(false); };
    window.addEventListener("obserp:work-push", receive);
    try { send("workReady"); } catch { setStatus("unavailable"); }
    void fetchJSON<Registration>(path, {cache:"no-store", signal}).then(r => {
      if (signal.aborted) return;
      if (!r.configured || r.environment !== bridge.pushEnvironment) setStatus(r.registered ? "paused" : "disabled");
      else if (r.registered === true) enroll(false);
      else setStatus("off");
    }).catch(() => { if (!signal.aborted) setStatus("unavailable"); });
    return () => {
      abort.abort();
      clearTimeout(timer);
      window.removeEventListener("obserp:work-push", receive);
      current.current = null;
      try { send("workStop"); } catch { /* container went away */ }
    };
  }, [bridge, login, org, site, session?.operating_site]);

  if (!bridge) return { controls: null, enrolled: false };
  const tx = (a:string,b:string) => th ? a : b;
  const busy = status === "asking" || status === "stopping";
  const enrolled = status === "on" || status === "paused";
  const controls = <div>
    {(status === "disabled" || status === "paused") && <p role="status">{tx("ยังไม่ได้เปิดบริการแจ้งเตือนหน้าจอล็อก งานยังอยู่ในกล่องงาน", "Lock screen alerts are not configured. Work remains in your inbox.")}</p>}
    {status !== "disabled" && <>
      <button type="button" className="cl-btn" data-testid="work-push-toggle" disabled={busy} aria-pressed={enrolled}
        onClick={() => current.current?.(!enrolled)}>
        {busy ? tx("กำลังตรวจสอบ…", "Checking…") : enrolled ? tx("ปิดแจ้งเตือนหน้าจอล็อก", "Disable lock screen alerts")
          : tx("เปิดแจ้งเตือนหน้าจอล็อก", "Enable lock screen alerts")}
      </button>
      {status === "denied" && <p role="status">{tx("อนุญาตการแจ้งเตือนในตั้งค่า iPhone แล้วลองอีกครั้ง", "Allow notifications in iPhone Settings and try again.")}</p>}
      {(status === "unknown" || status === "unavailable") && <p role="status">
        {tx("ยังยืนยันสถานะไม่ได้ ตรวจเครือข่ายแล้วลองอีกครั้ง", "Could not verify alerts. Check your connection and retry.")}
        <button type="button" className="cl-btn" onClick={() => current.current?.(false)}>{tx("ปิดการแจ้งเตือน", "Disable alerts")}</button>
      </p>}
    </>}
  </div>;
  return { controls, enrolled: status === "on" };
}
