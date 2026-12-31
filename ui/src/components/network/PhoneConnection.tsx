import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { useI18n } from "../../lib/i18n";
import { isNativeMobileShell } from "../../lib/platform";

const QrPreview = lazy(() => import("../QrPreview"));
const address = /^https:\/\/[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.ts\.net$/;

export function PhoneAddress() {
  const th = useI18n().locale === "th";
  const [origin, setOrigin] = useState("");
  const [state, setState] = useState<"closed" | "loading" | "open" | "error">("closed");
  if (typeof window === "undefined" || isNativeMobileShell() || !["localhost", "127.0.0.1", "[::1]"].includes(window.location?.hostname)) return null;
  const show = async () => {
    if (state === "open") { setState("closed"); return; }
    setState("loading");
    try {
      const res = await fetch("/api/mobile/phone-address", { method: "POST", credentials: "omit", redirect: "error" });
      const data = res.ok && await res.json();
      if (typeof data.origin !== "string" || !address.test(data.origin)) throw new Error();
      setOrigin(data.origin);
      setState("open");
    } catch { setState("error"); }
  };
  return <div className="cl-auth-field">
    <button type="button" className="cl-btn" disabled={state === "loading"} onClick={() => void show()} data-testid="phone-qr">
      {state === "loading" ? (th ? "กำลังตรวจสอบ…" : "Checking…") : state === "open" ? (th ? "ซ่อน QR" : "Hide QR") : (th ? "แสดง QR เชื่อมต่อโทรศัพท์" : "Show phone connection QR")}
    </button>
    {state === "error" && <p role="alert">{th ? "ยังยืนยันเซิร์ฟเวอร์ไม่ได้ ตรวจสอบ Tailscale และ HTTPS พอร์ต 443 แล้วลองอีกครั้ง" : "Server not verified. Check Tailscale and HTTPS on port 443, then retry."}</p>}
    {state === "open" && <>
      <p className="cl-page-sub">{th ? "สแกนในแอป OBSERP บนโทรศัพท์ ไม่ใช่แอปยืนยันตัวตน" : "Scan in OBSERP on your phone, not in an authenticator app."}</p>
      <code style={{ overflowWrap: "anywhere" }}>{origin}</code>
      <Suspense fallback={null}><QrPreview payload={origin} caption={th ? "QR เชื่อมต่อโทรศัพท์" : "Phone connection QR"} /></Suspense>
    </>}
  </div>;
}

type Scanner = { webkit?: { messageHandlers?: { obserpScanServer?: { postMessage(message: { action: "scan" }): void } } } };

export function RecoverServer({ onBusy, onConnected }: { onBusy: (busy: boolean) => void; onConnected: () => void }) {
  const th = useI18n().locale === "th";
  const scanner = (window as Scanner).webkit?.messageHandlers?.obserpScanServer;
  const [entry, setEntry] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const scanning = useRef(false);
  const invalid = th ? "ใช้ที่อยู่ HTTPS ส่วนตัวจาก QR บน Mac เท่านั้น" : "Use the private HTTPS server address from the Mac QR.";
  useEffect(() => {
    const receive = (event: Event) => {
      if (!scanning.current) return;
      scanning.current = false;
      const data = (event as CustomEvent).detail;
      if (typeof data?.origin === "string" && address.test(data.origin)) {
        setEntry(data.origin);
        setError("");
      } else if (data?.error === "cancelled") {
        setError(th ? "ยกเลิกการสแกนแล้ว" : "Scan cancelled.");
      } else {
        setError(data?.error === "invalid" ? invalid : th ? "เปิดกล้องไม่ได้ ตรวจสิทธิ์กล้องหรือกรอกที่อยู่เอง" : "Camera unavailable. Check permission or enter the address manually.");
      }
    };
    window.addEventListener("obserp-server-scan", receive);
    return () => window.removeEventListener("obserp-server-scan", receive);
  }, [th, invalid]);
  const raw = entry?.trim().toLowerCase() ?? "";
  const origin = raw.startsWith("https://") ? raw : "https://" + raw;
  const connect = async () => {
    if (!address.test(origin)) { setError(invalid); return; }
    setBusy(true);
    onBusy(true);
    setError("");
    try {
      const res = await fetch("/api/mobile/server", {
        method: "POST", credentials: "omit", redirect: "error",
        headers: { "Content-Type": "application/json" }, body: JSON.stringify({ origin }),
      });
      if (!res.ok || (await res.json()).server_origin !== origin) throw new Error();
      onConnected();
    } catch {
      setError(th ? "ยังเชื่อมต่อไม่ได้ ตรวจที่อยู่และ Tailscale แล้วลองใหม่" : "Connection failed. Check the address and Tailscale, then retry.");
      setBusy(false);
      onBusy(false);
    }
  };
  return <div className="cl-auth-field">
    {scanner && <button type="button" className="cl-btn" data-testid="mobile-scan-server" disabled={busy} onClick={() => {
      scanning.current = true;
      setError("");
      try { scanner.postMessage({ action: "scan" }); }
      catch { scanning.current = false; setError(th ? "เปิดกล้องไม่ได้ กรุณากรอกที่อยู่" : "Camera unavailable. Enter the address manually."); }
    }}>{th ? "สแกน QR อีกครั้ง" : "Scan QR again"}</button>}
    <button type="button" className="cl-btn" disabled={busy} data-testid="mobile-manual-server" onClick={() => {
      scanning.current = false; setError(""); setEntry(entry === null ? "" : null);
    }}>{entry === null ? (th ? "เชื่อมต่อใหม่ด้วยที่อยู่เซิร์ฟเวอร์" : "Reconnect with server address") : (th ? "ยกเลิก" : "Cancel")}</button>
    {entry !== null && <>
      <label htmlFor="server-address">{th ? "ที่อยู่เซิร์ฟเวอร์จาก Mac" : "Server address from your Mac"}</label>
      <input id="server-address" className="cl-input" inputMode="url" autoComplete="off" autoCapitalize="none" spellCheck={false}
        value={entry} disabled={busy} onChange={event => { setEntry(event.target.value); setError(""); }} placeholder="https://mac.example.ts.net" />
      <p className="cl-page-sub">{th ? "ตรวจชื่อให้ตรงกับ Mac ที่คุณเชื่อถือก่อนเชื่อมต่อ" : "Match the address to your trusted Mac before connecting."}</p>
      {address.test(origin) && <code style={{ overflowWrap: "anywhere" }}>{origin}</code>}
      <button type="button" className="cl-btn" disabled={busy || !raw} onClick={() => void connect()} data-testid="mobile-confirm-server">
        {busy ? (th ? "กำลังตรวจสอบ…" : "Checking…") : (th ? "ยืนยันการเชื่อมต่อ" : "Confirm connection")}
      </button>
    </>}
    {error && <p role="alert">{error}</p>}
  </div>;
}
