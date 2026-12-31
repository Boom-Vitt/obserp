import { lazy, Suspense, useEffect, useRef, useState, type FormEvent } from "react";
import { UNAUTHORIZED_EVENT } from "../lib/api";
import type { Locale } from "../lib/i18n";
import type { SessionInfo } from "./AuthGate";

const QrPreview = lazy(() => import("./QrPreview"));

export interface TotpSetup {
  key: string;
  uri?: string;
}

type Reply = SessionInfo & { error?: string; message?: string; retry_after?: number; recovery_codes?: string[] };

const TEXT = {
  th: {
    enrollTitle: "ตั้งค่าการยืนยันตัวตนสองขั้นตอน",
    enrollSub: "บัญชีนี้ต้องใช้แอปยืนยันตัวตน (เช่น Google Authenticator) ก่อนเข้าใช้งาน",
    step1: "1. เพิ่มบัญชีในแอปยืนยันตัวตน",
    addToApp: "เพิ่มลงในแอปยืนยันตัวตน",
    orKey: "หรือคัดลอกคีย์ตั้งค่าไปวางในแอป (แบบอิงเวลา)",
    copy: "คัดลอก",
    copied: "คัดลอกแล้ว",
    qrCaption: "สแกนจากอุปกรณ์เครื่องอื่น",
    step2: "2. กรอกรหัส 6 หลักที่แอปแสดง",
    verifyTitle: "ยืนยันตัวตนสองขั้นตอน",
    verifySub: "กรอกรหัส 6 หลักจากแอปยืนยันตัวตนของคุณ",
    codeLabel: "รหัส 6 หลัก",
    nextCode: (n: number) => `รหัสใหม่ในอีก ${n} วินาที`,
    verify: "ยืนยันรหัส",
    useRecovery: "ใช้รหัสกู้คืนแทน",
    useApp: "ใช้รหัสจากแอปแทน",
    recoveryLabel: "รหัสกู้คืน (เช่น ABCDE-23456)",
    recoverySubmit: "ใช้รหัสกู้คืน",
    back: "กลับไปหน้าเข้าสู่ระบบ",
    lostPhone: "ทำโทรศัพท์หาย และไม่มีรหัสกู้คืน? ให้เจ้าของหรือผู้ดูแลระบบรีเซ็ตการยืนยันสองขั้นตอนบนเครื่องเซิร์ฟเวอร์ด้วยคำสั่ง obserp-cli reset-two-step <รหัสผู้ใช้> ระบบจะบันทึกการรีเซ็ตไว้ในบันทึกความปลอดภัย",
    wrong: "รหัสไม่ถูกต้อง ตรวจสอบว่าเวลาบนโทรศัพท์ตั้งเป็นอัตโนมัติ แล้วกรอกรหัสล่าสุดจากแอป",
    reused: (n: number) => `รหัสนี้ถูกใช้ไปแล้ว รอรหัสถัดไปในแอป (อีก ${n} วินาที)`,
    tooMany: (n: number) => `ลองผิดหลายครั้งเกินไป ลองใหม่ได้ในอีก ${Math.max(1, Math.ceil(n / 60))} นาที`,
    wrongRecovery: "รหัสกู้คืนไม่ถูกต้อง หรือถูกใช้ไปแล้ว",
    expired: "การตั้งค่าหมดเวลา กรุณาเข้าสู่ระบบอีกครั้ง",
    failed: "ยืนยันไม่สำเร็จ กรุณาลองใหม่อีกครั้ง",
    offline: "เชื่อมต่อเซิร์ฟเวอร์ไม่ได้ กรุณาลองใหม่",
    codesTitle: "เก็บรหัสกู้คืนไว้",
    codesSub: "ใช้แทนรหัสจากแอปได้ครั้งละหนึ่งรหัส เมื่อเปลี่ยนหรือทำโทรศัพท์หาย รหัสจะแสดงเพียงครั้งนี้ครั้งเดียว",
    copyAll: "คัดลอกทั้งหมด",
    saved: "บันทึกรหัสกู้คืนไว้ในที่ปลอดภัยแล้ว",
    continue: "เข้าสู่พื้นที่ทำงาน",
  },
  en: {
    enrollTitle: "Set up two-step sign-in",
    enrollSub: "This account needs an authenticator app (such as Google Authenticator) before it can sign in.",
    step1: "1. Add the account to your authenticator",
    addToApp: "Add to Authenticator",
    orKey: "Or copy the setup key into the app (time-based)",
    copy: "Copy",
    copied: "Copied",
    qrCaption: "Scan from another device",
    step2: "2. Enter the 6-digit code the app shows",
    verifyTitle: "Two-step verification",
    verifySub: "Enter the 6-digit code from your authenticator app",
    codeLabel: "6-digit code",
    nextCode: (n: number) => `New code in ${n} s`,
    verify: "Verify code",
    useRecovery: "Use a recovery code instead",
    useApp: "Use the app code instead",
    recoveryLabel: "Recovery code (like ABCDE-23456)",
    recoverySubmit: "Use recovery code",
    back: "Back to sign-in",
    lostPhone: "Lost your phone and your recovery codes? An owner or admin resets two-step on the server with obserp-cli reset-two-step <user id>. The reset is recorded in the security log.",
    wrong: "Wrong code. Set your phone's time to automatic and enter the latest code from the app.",
    reused: (n: number) => `That code was already used. Wait for the next one (${n} s).`,
    tooMany: (n: number) => `Too many wrong codes. Try again in ${Math.max(1, Math.ceil(n / 60))} min.`,
    wrongRecovery: "That recovery code is wrong or already used.",
    expired: "Setup expired. Sign in again to continue.",
    failed: "Verification failed. Try again.",
    offline: "Cannot reach the server. Try again.",
    codesTitle: "Save your recovery codes",
    codesSub: "Each code replaces an app code once, if you change or lose your phone. They are shown only this once.",
    copyAll: "Copy all",
    saved: "I saved the recovery codes somewhere safe",
    continue: "Continue to workspace",
  },
};

function secondsToNextCode() {
  return 30 - (Math.floor(Date.now() / 1000) % 30);
}

/** Two-step sign-in: first-time enrollment (setup present) or the code step, with recovery codes and a way out. */
export function TwoStepCard({
  locale,
  setup,
  onDone,
  onBack,
  onExpired,
}: {
  locale: Locale;
  setup: TotpSetup | null;
  onDone: (session: SessionInfo) => void;
  onBack: () => void;
  onExpired: () => void;
}) {
  const tx = TEXT[locale];
  const [code, setCode] = useState("");
  const [recovery, setRecovery] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState<"key" | "codes" | null>(null);
  const [issued, setIssued] = useState<{ codes: string[]; session: SessionInfo } | null>(null);
  const [saved, setSaved] = useState(false);
  const [tick, setTick] = useState(secondsToNextCode);
  const submitRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    const id = window.setInterval(() => setTick(secondsToNextCode()), 1000);
    return () => window.clearInterval(id);
  }, []);

  // Keep the submit button on screen while the code field has focus, including when the on-screen
  // keyboard shrinks the visual viewport.
  const showSubmit = () => submitRef.current?.scrollIntoView({ block: "nearest" });
  useEffect(() => {
    const vv = window.visualViewport;
    if (!vv) return;
    const keepVisible = () => {
      if (document.activeElement?.id === "auth-totp-code") submitRef.current?.scrollIntoView({ block: "nearest" });
    };
    vv.addEventListener("resize", keepVisible);
    return () => vv.removeEventListener("resize", keepVisible);
  }, []);

  const copy = async (text: string, what: "key" | "codes") => {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(what);
    } catch {
      setCopied(null);
    }
  };

  const explain = (data: Reply) => {
    switch (data.error) {
      case "mfa_verification_failed":
      case "totp_code_required":
      case "recovery_code_required":
        return recovery ? tx.wrongRecovery : tx.wrong;
      case "mfa_replay_detected":
        return tx.reused(secondsToNextCode());
      case "too_many_attempts":
        return tx.tooMany(data.retry_after ?? 300);
      default:
        return tx.failed;
    }
  };

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    const value = code.trim();
    if (!value) return;
    setPending(true);
    setError(null);
    try {
      const path = setup ? "/api/auth/mfa/totp/enroll" : recovery ? "/api/auth/mfa/recovery" : "/api/auth/mfa/totp";
      const res = await fetch(path, {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ code: value }),
      });
      const data = (await res.json().catch(() => ({}))) as Reply;
      if (!res.ok || !data.authenticated) {
        // The session is gone: AuthGate returns to Sign-In, as for any other API 401.
        if (res.status === 401 && (data.error === "session_revoked" || data.error === "authentication_required" || data.error === "invalid_credentials")) {
          window.dispatchEvent(new Event(UNAUTHORIZED_EVENT));
          return;
        }
        if (setup && (data.error === "enrollment_expired" || data.error === "too_many_attempts")) {
          onExpired();
          return;
        }
        setCode("");
        setError(explain(data));
        return;
      }
      setCode("");
      if (data.recovery_codes?.length) {
        setIssued({ codes: data.recovery_codes, session: data });
        return;
      }
      onDone(data);
    } catch {
      setError(tx.offline);
    } finally {
      setPending(false);
    }
  };

  if (issued) {
    return (
      <div className="cl-auth-card cl-two-step min-w-0 max-w-full [overflow-wrap:anywhere]" data-testid="recovery-codes">
        <div>
          <h2 id="auth-mfa-title" className="cl-page-title">{tx.codesTitle}</h2>
          <p className="cl-page-sub">{tx.codesSub}</p>
        </div>
        <ol className="cl-recovery-list">
          {issued.codes.map((c) => (
            <li key={c} className="tabular-nums">{c}</li>
          ))}
        </ol>
        <button type="button" className="cl-btn" onClick={() => void copy(issued.codes.join("\n"), "codes")}>
          {copied === "codes" ? tx.copied : tx.copyAll}
        </button>
        <label className="cl-two-step-check">
          <input type="checkbox" checked={saved} onChange={(e) => setSaved(e.target.checked)} />
          <span>{tx.saved}</span>
        </label>
        <button type="button" className="cl-btn cl-btn-primary cl-two-step-wide" disabled={!saved} onClick={() => onDone(issued.session)}>
          {tx.continue}
        </button>
      </div>
    );
  }

  const groupedKey = setup?.key.match(/.{1,4}/g)?.join(" ") ?? "";

  return (
    <form className="cl-auth-card cl-two-step min-w-0 max-w-full [overflow-wrap:anywhere]" onSubmit={submit} noValidate>
      <div>
        <h2 id="auth-mfa-title" className="cl-page-title">{setup ? tx.enrollTitle : tx.verifyTitle}</h2>
        <p className="cl-page-sub">{setup ? tx.enrollSub : recovery ? tx.recoveryLabel : tx.verifySub}</p>
      </div>

      {setup ? (
        <section className="cl-two-step-setup" aria-label={tx.step1}>
          <strong className="cl-auth-label">{tx.step1}</strong>
          {setup.uri ? (
            <a className="cl-btn cl-btn-primary cl-two-step-wide" href={setup.uri} data-testid="totp-add-to-app">
              {tx.addToApp}
            </a>
          ) : null}
          <span className="cl-page-sub">{tx.orKey}</span>
          <div className="cl-two-step-key">
            <code data-testid="totp-setup-key" data-key={setup.key}>{groupedKey}</code>
            <button type="button" className="cl-btn cl-two-step-copy" onClick={() => void copy(setup.key, "key")}>
              <span aria-hidden={copied === "key"}>{tx.copy}</span>
              <span aria-hidden={copied !== "key"}>{tx.copied}</span>
            </button>
          </div>
          {setup.uri ? (
            // The fallback is QrPreview's frame at full size, so the code field below never moves when the chunk arrives.
            <Suspense
              fallback={
                <div className="flex flex-col items-center gap-2" aria-hidden="true">
                  <div className="cl-qr-box">
                    <div className="h-[180px] w-[180px]" />
                  </div>
                  <span className="cl-page-sub text-xs tabular-nums">{tx.qrCaption}</span>
                </div>
              }
            >
              <QrPreview payload={setup.uri} caption={tx.qrCaption} />
            </Suspense>
          ) : null}
          <strong className="cl-auth-label">{tx.step2}</strong>
        </section>
      ) : null}

      {error ? (
        <div className="cl-auth-alert" role="alert" data-testid="mfa-error">{error}</div>
      ) : null}

      <div className="cl-auth-field">
        <label htmlFor="auth-totp-code" className="cl-auth-label">
          {recovery ? tx.recoveryLabel : tx.codeLabel}
        </label>
        {recovery ? (
          <input
            key="recovery"
            id="auth-totp-code"
            name="recovery"
            type="text"
            autoComplete="off"
            autoCapitalize="characters"
            spellCheck={false}
            className="cl-input cl-two-step-code min-h-11 min-w-0 max-w-full text-base tabular-nums"
            value={code}
            onChange={(e) => setCode(e.target.value.toUpperCase())}
            autoFocus
            onFocus={showSubmit}
          />
        ) : (
          <input
            key="totp"
            id="auth-totp-code"
            name="code"
            type="text"
            inputMode="numeric"
            pattern="[0-9]*"
            maxLength={6}
            autoComplete="one-time-code"
            className="cl-input cl-two-step-code min-h-11 min-w-0 max-w-full text-base tabular-nums"
            value={code}
            onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))}
            autoFocus={!setup}
            onFocus={showSubmit}
          />
        )}
        {!recovery ? (
          <span className="cl-page-sub tabular-nums" aria-live="off" data-testid="totp-countdown">{tx.nextCode(tick)}</span>
        ) : null}
      </div>

      <button
        ref={submitRef}
        type="submit"
        className="cl-btn cl-btn-primary cl-two-step-wide"
        data-testid="mfa-submit"
        disabled={pending || (recovery ? code.trim().length < 10 : code.length !== 6)}
      >
        {recovery ? tx.recoverySubmit : tx.verify}
      </button>

      {!setup ? (
        <button
          type="button"
          className="cl-btn cl-two-step-wide"
          data-testid="mfa-toggle-recovery"
          onClick={() => {
            setRecovery(!recovery);
            setCode("");
            setError(null);
          }}
        >
          {recovery ? tx.useApp : tx.useRecovery}
        </button>
      ) : null}
      <button type="button" className="cl-btn cl-two-step-wide" data-testid="mfa-back" onClick={onBack}>
        {tx.back}
      </button>
      {!setup ? <p className="cl-page-sub cl-two-step-help">{tx.lostPhone}</p> : null}
    </form>
  );
}
