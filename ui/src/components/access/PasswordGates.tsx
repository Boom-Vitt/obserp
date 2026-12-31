import { KeyRound, LogOut } from "lucide-react";
import { useState, type FormEvent, type ReactNode } from "react";
import { changePassword, passwordChecks, redeemInvite } from "../../lib/accountsApi";
import { HttpError } from "../../lib/api";
import { authRetryText } from "../../lib/authRetry";
import { useI18n } from "../../lib/i18n";

function Field({ name, label, value, onChange, autoComplete }: { name: string; label: string; value: string; onChange: (v: string) => void; autoComplete: string }) {
  return (
    <label className="cl-auth-field">
      <span className="cl-auth-label">{label}</span>
      <input name={name} type="password" autoComplete={autoComplete} className="cl-input min-h-11 min-w-0 max-w-full text-base" value={value} onChange={(e) => onChange(e.target.value)} required />
    </label>
  );
}

/** New password + confirmation with the live rule checklist; children go above the fields. */
function NewPasswordForm({ testid, submitLabel, onSubmit, children }: {
  testid: string; submitLabel: string; onSubmit: (password: string) => Promise<void>; children?: ReactNode;
}) {
  const { t, locale } = useI18n();
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const checks = passwordChecks(password, confirm);
  const valid = checks.length && checks.cases && checks.digitSymbol && checks.match;
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!valid || pending) return;
    setPending(true);
    setError(null);
    try {
      await onSubmit(password);
    } catch (err) {
      if (err instanceof HttpError && err.status === 429) setError(authRetryText(err.retryAfterSeconds, locale));
      else setError(err instanceof Error && err.message ? err.message : locale === "th" ? "ไม่สำเร็จ ลองอีกครั้ง" : "That did not work. Try again.");
    } finally {
      setPending(false);
    }
  };
  const rule = (ok: boolean, key: Parameters<typeof t>[0]) => <li className={`cl-pw-rule${ok ? " is-ok" : ""}`}>{t(key)}</li>;
  return (
    <form className="cl-auth-form" data-testid={testid} onSubmit={submit}>
      {children}
      {error && <div className="cl-auth-alert" role="alert">{error}</div>}
      <Field name="new_password" label={locale === "th" ? "รหัสผ่านใหม่" : "New password"} value={password} onChange={setPassword} autoComplete="new-password" />
      <Field name="confirm_password" label={t("authConfirmPasswordLabel")} value={confirm} onChange={setConfirm} autoComplete="new-password" />
      <ul className="cl-pw-checklist">
        {rule(checks.length, "pwRuleLength")}
        {rule(checks.cases, "pwRuleCase")}
        {rule(checks.digitSymbol, "pwRuleDigitSymbol")}
        {rule(checks.match, "pwRuleMatch")}
      </ul>
      <button type="submit" className="cl-btn cl-btn-primary min-h-11" disabled={!valid || pending}>{submitLabel}</button>
    </form>
  );
}

function Shell({ testid, title, sub, children }: { testid: string; title: string; sub: string; children: ReactNode }) {
  return (
    <div className="cl-auth-backdrop" role="dialog" aria-modal="true" aria-labelledby={`${testid}-title`} data-testid={testid}>
      <div className="cl-auth-card space-y-3">
        <h2 id={`${testid}-title`} className="cl-page-title flex items-center gap-2"><KeyRound size={20} aria-hidden />{title}</h2>
        <p className="cl-page-sub">{sub}</p>
        {children}
      </div>
    </div>
  );
}

/** First sign-in with a temporary password: the app stays closed until a new password is set. */
export function ForcePasswordChangeGate({ onDone, onSignOut }: { onDone: () => Promise<unknown> | void; onSignOut: () => void }) {
  const { locale } = useI18n();
  const th = locale === "th";
  const [current, setCurrent] = useState("");
  return (
    <Shell
      testid="force-password-gate"
      title={th ? "ตั้งรหัสผ่านใหม่ก่อนเริ่มใช้งาน" : "Set a new password to continue"}
      sub={th ? "บัญชีนี้ใช้รหัสผ่านชั่วคราว กรุณาตั้งรหัสผ่านของคุณเอง" : "This account uses a temporary password. Choose your own."}
    >
      <NewPasswordForm
        testid="force-password-form"
        submitLabel={th ? "เปลี่ยนรหัสผ่าน" : "Change password"}
        onSubmit={async (password) => {
          await changePassword({ ...(current ? { current_password: current } : {}), new_password: password });
          await onDone();
        }}
      >
        <Field name="current_password" label={th ? "รหัสผ่านชั่วคราว" : "Temporary password"} value={current} onChange={setCurrent} autoComplete="current-password" />
      </NewPasswordForm>
      <button type="button" className="cl-btn min-h-11 w-full" onClick={onSignOut}>
        <LogOut size={16} aria-hidden /> {th ? "ออกจากระบบ" : "Sign out"}
      </button>
    </Shell>
  );
}

/** Opened from an invite link while signed out: set a password, then sign in with it. */
export function InviteRedeemCard({ token, onDone }: { token: string; onDone: (email: string) => void }) {
  const { locale } = useI18n();
  const th = locale === "th";
  const [code, setCode] = useState(token);
  const [email, setEmail] = useState<string | null>(null);
  return (
    <Shell
      testid="invite-redeem-card"
      title={th ? "รับคำเชิญเข้าใช้งาน" : "Accept your invite"}
      sub={email !== null
        ? (th ? "ตั้งรหัสผ่านเรียบร้อย เข้าสู่ระบบด้วยอีเมลและรหัสผ่านใหม่" : "Password set. Sign in with your email and new password.")
        : (th ? "ตั้งรหัสผ่านสำหรับบัญชีของคุณ ลิงก์นี้ใช้ได้ครั้งเดียวภายใน 24 ชม." : "Choose a password for your account. This link works once, within 24 hours.")}
    >
      {email !== null ? (
        <button type="button" className="cl-btn cl-btn-primary min-h-11 w-full" onClick={() => onDone(email)}>
          {th ? "ไปหน้าเข้าสู่ระบบ" : "Go to sign-in"}
        </button>
      ) : (
        <NewPasswordForm
          testid="invite-redeem-form"
          submitLabel={th ? "ตั้งรหัสผ่าน" : "Set password"}
          onSubmit={async (password) => setEmail((await redeemInvite(code.trim(), password)).email ?? "")}
        >
          {!token && (
            <label className="cl-auth-field">
              <span className="cl-auth-label">{th ? "รหัสคำเชิญ" : "Invite code"}</span>
              <input name="token" autoComplete="off" className="cl-input min-h-11 min-w-0 max-w-full text-base" value={code} onChange={(e) => setCode(e.target.value)} required />
            </label>
          )}
        </NewPasswordForm>
      )}
      {email === null && (
        <button type="button" className="cl-btn min-h-11 w-full" onClick={() => onDone("")}>{th ? "กลับไปหน้าเข้าสู่ระบบ" : "Back to sign-in"}</button>
      )}
    </Shell>
  );
}
