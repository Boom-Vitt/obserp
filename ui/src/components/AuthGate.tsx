import { PhoneAddress, RecoverServer } from "./network/PhoneConnection";
import { useQueryClient } from "@tanstack/react-query";
import { Moon, Sun } from "lucide-react";
import { createContext, lazy, Suspense, useCallback, useContext, useEffect, useMemo, useRef, useState, type FormEvent, type ReactNode } from "react";
import { buildAccess, type AccessAction, type AccessSession } from "../lib/access";
import { passwordChecks } from "../lib/accountsApi";
import { UNAUTHORIZED_EVENT, notifyUnauthorized } from "../lib/api";
import { authRetryText } from "../lib/authRetry";
import { setActiveBotId } from "../lib/aiBotsApi";
import { useI18n } from "../lib/i18n";
import { isNativeMobileShell } from "../lib/platform";
import { useTheme } from "../lib/theme";
import { ObserpBrandMark } from "./BrandMarks";
import type { BranchView } from "./OrganizationBranches";
import { BranchWorkspace } from "./BranchWorkspace";
import { TwoStepCard, type TotpSetup } from "./TwoStepCard";

export interface SessionInfo extends AccessSession {
  custom_role_label?: string;
  custom_roles?: (string | { id: string; name_th: string; name_en: string })[];
  effective_tools?: string[];
  operating_site?: string | null;
  authenticated: boolean;
  user_id?: string;
  email?: string;
  org_id?: string;
  org_name?: string;
  role?: string;
  inbox_access?: boolean;
  session_id?: string;
  aal?: string;
  needs_mfa?: boolean;
  /** Signed in with a temporary password: the app stays closed until a new one is set. */
  must_change_password?: boolean;
  mfa_mode?: string;
}

export function BotAssignmentEmpty() {
  const { locale } = useI18n();
  return (
    <p className="cl-progress-card" role="status" data-testid="bot-assignment-empty">
      {locale === "th" ? "ยังไม่มีผู้ช่วย AI ที่ได้รับมอบหมาย — กรุณาติดต่อทีม AI หรือเจ้าขององค์กร" : "No AI assistant assigned yet. Contact the AI team or your workspace owner."}
    </p>
  );
}

// The gates are rare screens, so they load on demand and stay out of the entry bundle.
const ForcePasswordChangeGate = lazy(() => import("./access/PasswordGates").then((m) => ({ default: m.ForcePasswordChangeGate })));
const InviteRedeemCard = lazy(() => import("./access/PasswordGates").then((m) => ({ default: m.InviteRedeemCard })));

/** The token of an invite link (/invite#token=… or #invite=…, else the older ?token= / ?invite= query); "" on /invite without one; null otherwise. */
function readInviteToken(): string | null {
  const location = typeof window === "undefined" ? undefined : window.location;
  if (!location) return null;
  // The fragment comes first: browsers never send it to the server, so it stays out of logs and Referer headers.
  const hash = new URLSearchParams((location.hash ?? "").replace(/^#/, ""));
  const query = new URLSearchParams(location.search ?? "");
  return hash.get("token") ?? hash.get("invite") ?? query.get("invite") ?? query.get("token") ?? (location.pathname === "/invite" ? "" : null);
}

type AuthStatus = "checking" | "authenticated" | "unauthenticated" | "unavailable";
type AuthMode = "signin" | "signup";

interface AuthContextValue {
  branches?: BranchView;
  status: AuthStatus;
  ready: boolean;
  session: SessionInfo | null;
  signOut: () => Promise<void>;
  /** True right after a sign-in in this tab, until the shell has sent the user to their home page. */
  landing: boolean;
  clearLanding: () => void;
}

export const AuthContext = createContext<AuthContextValue>({
  status: "checking",
  ready: false,
  session: null,
  signOut: async () => {},
  landing: false,
  clearLanding: () => {},
});

export function useAuthSession() {
  return useContext(AuthContext);
}

/** What the signed-in user may open; fallbackRole covers servers that omit session.role. */
export function useAccess(fallbackRole?: string) {
  const { session } = useAuthSession();
  return useMemo(
    () => buildAccess(session && { ...session, role: session.role ?? fallbackRole }),
    [session, fallbackRole],
  );
}

/** Renders children only when the user holds module:action. */
export function Can({ module, action = "access", children }: { module: string; action?: AccessAction; children: ReactNode }) {
  return useAccess().can(module, action) ? <>{children}</> : null;
}

function mapAuthError(code: string | undefined, message: string | undefined, t: ReturnType<typeof useI18n>["t"]): string {
  switch (code) {
    case "invalid_credentials":
    case "user_suspended":
    case "email_and_password_required":
      return t("authInvalidCredentials");
    case "mfa_verification_failed":
    case "mfa_replay_detected":
    case "totp_code_required":
    case "factor_not_found":
      return t("authMfaFailed");
    case "signup_closed":
      return message || t("signUpClosedBody");
    case "email_already_exists":
    case "weak_password":
    case "invalid_email":
    case "invalid_org_name":
    case "mfa_required":
      return message || t("authServerError");
    default:
      return message || (code ? `${t("authServerError")} (${code})` : t("authServerError"));
  }
}

export function AuthGate({ children }: { children: ReactNode }) {
  const { locale, toggleLocale, t } = useI18n();
  const { resolvedTheme, toggleTheme } = useTheme();
  const queryClient = useQueryClient();
  const [status, setStatus] = useState<AuthStatus>("checking");
  const [session, setSession] = useState<SessionInfo | null>(null);
  const [mode, setMode] = useState<AuthMode>("signin");
  const modeTouchedRef = useRef(false);
  const [signupOpen, setSignupOpen] = useState<boolean | null>(null);

  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const emailRef = useRef<HTMLInputElement>(null);
  const [emailIssue, setEmailIssue] = useState<"missing" | "format" | null>(null);
  const [passwordMissing, setPasswordMissing] = useState(false);
  const emailProblem = ({ valueMissing, typeMismatch }: ValidityState) =>
    valueMissing ? "missing" : typeMismatch ? "format" : null;

  useEffect(() => {
    if (mode !== "signin") {
      setEmailIssue(null);
      setPasswordMissing(false);
    }
  }, [mode]);

  const [signupOrg, setSignupOrg] = useState("");
  const [signupSegment, setSignupSegment] = useState("business");
  const [signupEmail, setSignupEmail] = useState("");
  const [signupPassword, setSignupPassword] = useState("");
  const [signupConfirm, setSignupConfirm] = useState("");

  const [setup, setSetup] = useState<TotpSetup | null>(null);
  const [invite, setInvite] = useState(readInviteToken);
  const [pending, setPending] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [landing, setLanding] = useState(false);
  const clearLanding = useCallback(() => setLanding(false), []);

  const [mainServerUnavailable, setMainServerUnavailable] = useState(false);
  const sessionProbe = useRef<AbortController | null>(null);
  const changingServer = useRef(false);
  const [switching, setSwitching] = useState(false);
  const [retryGeneration, setRetryGeneration] = useState(0);
  const checkSession = useCallback(async () => {
    if (changingServer.current) return false;
    sessionProbe.current?.abort();
    const probe = new AbortController();
    sessionProbe.current = probe;
    const timeout = setTimeout(() => probe.abort(), 8000);
    const unavailable = (mainServer: boolean) => {
      setMainServerUnavailable(mainServer);
      setStatus("unavailable");
      setRetryGeneration(n => n + 1);
      return false;
    };
    try {
      const res = await fetch("/api/auth/session", { credentials: "same-origin", signal: probe.signal });
      if (sessionProbe.current !== probe) return;
      if (res.status >= 500) {
        const failure = res.status === 502 && isNativeMobileShell() ? await res.json().catch(() => null) : null;
        if (sessionProbe.current !== probe) return;
        return unavailable(failure?.error === "main_server_unreachable");
      }
      if (!res.ok) {
        setSession(null);
        setStatus("unauthenticated");
        return;
      }
      const data = (await res.json()) as SessionInfo;
      if (sessionProbe.current !== probe) return;
      if (data.authenticated) {
        setSession(data);
        setStatus("authenticated");
      } else {
        setSession(null);
        setStatus("unauthenticated");
      }
    } catch {
      if (sessionProbe.current !== probe) return;
      return unavailable(false);
    } finally {
      clearTimeout(timeout);
      if (sessionProbe.current === probe) sessionProbe.current = null;
    }
  }, []);

  useEffect(() => {
    if (status !== "unavailable" || switching) return;
    // Only the latest failed probe schedules a retry. Never interrupt a manual attempt.
    const timer = setTimeout(() => {
      if (!sessionProbe.current) void checkSession();
    }, 2000);
    return () => clearTimeout(timer);
  }, [status, checkSession, switching, retryGeneration]);

  // The phone's WebView talks to a loopback proxy, so ask the shell which server answers.
  const [serverHost, setServerHost] = useState<string | null>(null);
  useEffect(() => {
    if (!isNativeMobileShell()) return;
    let active = true;
    fetch("/api/mobile/version", { credentials: "same-origin" })
      .then((res) => (res.ok ? (res.json() as Promise<{ mode?: string; server_origin?: string }>) : null))
      .then((v) => {
        if (active && v?.mode === "shared_tailscale_server" && v.server_origin) setServerHost(new URL(v.server_origin).host);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, []);

  useEffect(() => {
    if (status !== "authenticated") return;
    modeTouchedRef.current = true;
    try {
      window.localStorage.setItem("obserp.returning-user", "1");
    } catch {
      // Storage can be disabled in an embedded browser.
    }
  }, [status]);

  useEffect(() => {
    void checkSession();
    return () => {
      sessionProbe.current?.abort();
      sessionProbe.current = null;
    };
  }, [checkSession]);

  const needsSignupPolicy = status === "unauthenticated" && signupOpen === null && !setup;
  useEffect(() => {
    if (!needsSignupPolicy) return;
    let active = true;
    void fetch("/api/auth/signup-status", { credentials: "same-origin" })
      .then((res) => (res.ok ? res.json() : null))
      .then((data: { open?: boolean } | null) => {
        if (!active || !data || typeof data.open !== "boolean") return;
        setSignupOpen(data.open);
        if (data.open && !modeTouchedRef.current) {
          try {
            if (window.localStorage.getItem("obserp.returning-user") === "1") return;
          } catch {
            // The in-memory preference still applies in this window.
          }
          setMode("signup");
        }
      })
      .catch(() => {
        // Keep null if unreachable; backend validates authoritatively on submit.
      });
    return () => {
      active = false;
    };
  }, [needsSignupPolicy]);

  const handleLoginSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!email.trim() || !password) {
      setErrorMsg(t("authInvalidCredentials"));
      return;
    }
    setPending(true);
    setErrorMsg(null);
    try {
      const res = await fetch("/api/auth/login", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ email: email.trim(), password }),
      });
      const data = (await res.json().catch(() => ({}))) as SessionInfo & { error?: string; message?: string; setup_key?: string; otpauth_uri?: string; retry_after?: number };
      if (res.status === 429) {
        setPassword("");
        setErrorMsg(authRetryText(data?.retry_after ?? Number(res.headers?.get("Retry-After")), locale));
        return;
      }
      if (res.status === 403 && data.error === "mfa_required" && data.setup_key) {
        setPassword("");
        setSetup({ key: data.setup_key, uri: data.otpauth_uri });
        return;
      }
      if (!res.ok || !data.authenticated) {
        setErrorMsg(mapAuthError(data.error, data.message, t));
        return;
      }
      setPassword("");
      setLanding(true);
      await checkSession();
    } catch {
      setErrorMsg(t("authSessionError"));
    } finally {
      setPending(false);
    }
  };

  const { length: hasLen, cases: hasCase, digitSymbol: hasDigitSymbol, match: matchesConfirm } = passwordChecks(signupPassword, signupConfirm);

  const handleSignupSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!signupOrg.trim() || !signupEmail.trim() || !hasLen || !hasCase || !hasDigitSymbol || !matchesConfirm) {
      setErrorMsg(t("authSessionError"));
      return;
    }
    setPending(true);
    setErrorMsg(null);
    try {
      const res = await fetch("/api/auth/signup", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          org_name: signupOrg.trim(),
          segment: signupSegment,
          email: signupEmail.trim(),
          password: signupPassword,
        }),
      });
      const data = (await res.json().catch(() => ({}))) as SessionInfo & { error?: string; message?: string; setup_key?: string; otpauth_uri?: string };
      if (res.status === 403 && data.error === "mfa_required" && data.setup_key) {
        setSignupPassword("");
        setSignupConfirm("");
        setSetup({ key: data.setup_key, uri: data.otpauth_uri });
        return;
      }
      if (!res.ok || !data.authenticated) {
        if (data.error === "signup_closed") {
          setSignupOpen(false);
        }
        setErrorMsg(mapAuthError(data.error, data.message, t));
        return;
      }
      setSignupPassword("");
      setSignupConfirm("");
      setLanding(true);
      await checkSession();
    } catch {
      setErrorMsg(t("authSessionError"));
    } finally {
      setPending(false);
    }
  };

  const finishTwoStep = (data: SessionInfo) => {
    setSetup(null);
    setSession(data);
    setStatus("authenticated");
    void queryClient.invalidateQueries();
    // The two-step reply has no operating_site, so the branch picker stayed hidden until a relaunch.
    void checkSession();
  };

  const resetToSignIn = useCallback(() => {
    sessionProbe.current?.abort();
    sessionProbe.current = null;
    queryClient.clear();
    setActiveBotId(null);
    try {
      const pointers = ["obserp.kb.conversation_id", "obserp.ai.erp_conversation_id", "obserp.ai.turn_order"];
      for (let i = localStorage.length - 1; i >= 0; i--) {
        const key = localStorage.key(i);
        if (key && (key.startsWith("obserp:pending-chat:") || pointers.includes(key.split(":", 1)[0]))) {
          localStorage.removeItem(key);
        }
      }
    } catch { /* storage blocked */ }
    modeTouchedRef.current = true;
    // A pending enrollment means an account exists (a first-owner signup has reserved the installation).
    setSignupOpen(setup ? false : null);
    setSetup(null);
    setSession(null);
    setErrorMsg(null);
    setMode("signin");
    setStatus("unauthenticated");
  }, [queryClient, setup]);

  const signOut = useCallback(async () => {
    try {
      await fetch("/api/auth/logout", {
        method: "POST",
        credentials: "same-origin",
      });
    } finally {
      notifyUnauthorized(); // Also stop background chat streams before they can rewrite local data.
    }
  }, []);

  // Any API 401 means the session is gone: show Sign-In instead of raw "(HTTP 401)" banners.
  useEffect(() => {
    window.addEventListener(UNAUTHORIZED_EVENT, resetToSignIn);
    return () => window.removeEventListener(UNAUTHORIZED_EVENT, resetToSignIn);
  }, [resetToSignIn]);

  const showInvite = status === "unauthenticated" && !setup && invite !== null;
  const showLogin = status === "unauthenticated" && !setup && invite === null;
  const showMfa = Boolean(setup) || (status === "authenticated" && Boolean(session?.needs_mfa));
  const showPasswordChange = status === "authenticated" && !session?.needs_mfa && Boolean(session?.must_change_password);
  const ready = status === "authenticated" && !session?.needs_mfa && !session?.must_change_password;

  const nativeShell = isNativeMobileShell();
  const serverLabel = `${locale === "th" ? "เชื่อมต่อแล้ว · " : "Connected · "}${serverHost ?? (locale === "th" ? "เครื่องนี้" : "this device")}`;
  const mobileConnectedChip = nativeShell ? (
    <div>
      <span className="cl-badge" data-testid="mobile-server-chip" title={serverLabel}>
        <span className="cl-badge-dot" aria-hidden />
        <span className="cl-badge-text">{serverLabel}</span>
      </span>
    </div>
  ) : null;

  // Only an unreachable server gets the connection guidance; a signed-out user on a reachable server sees the chip.
  const mobileConnectionHint = nativeShell ? (
    <div className="cl-invite-box" data-testid="mobile-connect-hint">
      {mainServerUnavailable ? (
        <p className="cl-page-sub">
          {locale === "th"
            ? "ตรวจสอบว่า Tailscale เชื่อมต่ออยู่และเซิร์ฟเวอร์หลักเปิดอยู่ แอปจะลองใหม่อัตโนมัติ"
            : "Check that Tailscale is connected and the main server is running. The app will retry automatically."}
        </p>
      ) : (
        <p className="cl-page-sub">
          {locale === "th"
            ? "แอปนี้ทำงานกับเซิร์ฟเวอร์ obserp ของคุณ ลงชื่อเข้าใช้ด้วยบัญชีเวิร์กสเปซ หรือตรวจสอบเซิร์ฟเวอร์ในเครื่อง (127.0.0.1) หรือเชื่อมต่อ Tailscale (*.ts.net) แล้วลองอีกครั้ง"
            : "This app runs against your obserp server. Sign in with your workspace account, or check the local server (127.0.0.1) or connect Tailscale (*.ts.net), then retry."}
        </p>
      )}
      <button type="button" className="cl-btn" data-testid="mobile-connect-retry" disabled={switching} onClick={() => void checkSession()}>
        {locale === "th" ? "ลองเชื่อมต่ออีกครั้ง" : "Retry connection"}
      </button>
      <RecoverServer onBusy={busy => {
        changingServer.current = busy;
        setSwitching(busy);
        sessionProbe.current?.abort();
        sessionProbe.current = null;
      }} onConnected={() => {
        resetToSignIn();
        window.location.replace("/");
      }} />
    </div>
  ) : null;

  return (
    <AuthContext.Provider value={{ status, ready, session, signOut, landing, clearLanding }}>
      {/* Children unmount while signed out so stale protected data and error banners leave the DOM. */}
      {ready && session && (Object.hasOwn(session, "operating_site") && session.org_id ? (
        <BranchWorkspace key={JSON.stringify([session.org_id, session.user_id, session.session_id])} initial={session} checkSession={checkSession}>
          {(effective, branches) => <AuthContext.Provider value={{ status, ready, session: effective, branches, signOut, landing, clearLanding }}>
            {children}
          </AuthContext.Provider>}
        </BranchWorkspace>
      ) : children)}
      {status === "unavailable" && (
        <div className="cl-auth-backdrop">
          <div className="cl-auth-card">
            <p role="status">
              {mainServerUnavailable
                ? (locale === "th" ? "ไม่สามารถเชื่อมต่อเซิร์ฟเวอร์หลักได้" : "Cannot reach the main server.")
                : t("authSessionError")}
            </p>
            {mobileConnectionHint}
          </div>
        </div>
      )}

      {showLogin ? (
        <div
          className="cl-auth-backdrop"
          role="dialog"
          aria-modal="true"
          aria-labelledby="auth-login-title"
          data-testid="login-screen"
        >
          <div className="cl-auth-card">
            <div className="cl-page-head">
              <ObserpBrandMark size="md" showWordmark />
              <div className="cl-row">
                <button
                  type="button"
                  className="cl-btn"
                  aria-label={t("toggleTheme")}
                  data-testid="auth-theme-toggle"
                  onClick={toggleTheme}
                >
                  {resolvedTheme === "light" ? <Moon size={15} aria-hidden /> : <Sun size={15} aria-hidden />}
                </button>
                <button type="button" className="cl-btn" aria-label={t("switchLanguage")} title={t("switchLanguage")} onClick={toggleLocale}>
                  {locale.toUpperCase()}
                </button>
              </div>
            </div>

            <div className="cl-auth-tabs" role="tablist">
              <button
                type="button"
                role="tab"
                aria-selected={mode === "signin"}
                className={`cl-auth-tab${mode === "signin" ? " is-active" : ""}`}
                data-testid="auth-tab-signin"
                onClick={() => {
                  modeTouchedRef.current = true;
                  setErrorMsg(null);
                  setMode("signin");
                }}
              >
                {t("authTabSignIn")}
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={mode === "signup"}
                className={`cl-auth-tab${mode === "signup" ? " is-active" : ""}`}
                data-testid="auth-tab-signup"
                onClick={() => {
                  modeTouchedRef.current = true;
                  setErrorMsg(null);
                  setMode("signup");
                }}
              >
                {t("authTabSignUp")}
              </button>
            </div>

            {mobileConnectedChip}
            {!nativeShell && <PhoneAddress />}

            {mode === "signin" ? (
              <>
                <form className="cl-auth-form" onSubmit={handleLoginSubmit}>
                <div>
                  <h2 id="auth-login-title" className="cl-page-title">
                    {t("signInTitle")}
                  </h2>
                </div>

                {errorMsg ? (
                  <div className="cl-auth-alert" role="alert" data-testid="login-error">
                    {errorMsg}
                  </div>
                ) : null}

                <div className="cl-auth-field">
                  <label htmlFor="auth-email" className="cl-auth-label">
                    {t("authEmailLabel")}
                  </label>
                  <input
                    ref={emailRef}
                    id="auth-email"
                    name="email"
                    type="email"
                    autoComplete="username"
                    className="cl-input border-[var(--muted-ink)]! aria-[invalid=true]:border-[var(--danger)]!"
                    aria-invalid={emailIssue ? true : undefined}
                    aria-describedby={emailIssue ? "auth-email-error" : undefined}
                    value={email}
                    onInvalid={(e) => {
                      const issue = emailProblem(e.currentTarget.validity);
                      if (!issue) return;
                      e.preventDefault();
                      setEmailIssue(issue);
                      e.currentTarget.focus();
                    }}
                    onFocus={() => {
                      modeTouchedRef.current = true;
                    }}
                    onChange={(e) => {
                      modeTouchedRef.current = true;
                      setEmail(e.target.value);
                      if (emailIssue) setEmailIssue(emailProblem(e.currentTarget.validity));
                    }}
                    required
                  />
                  {emailIssue && (
                    <p id="auth-email-error" role="alert" className="text-[var(--danger)]">
                      {emailIssue === "missing"
                        ? (locale === "th" ? "กรุณากรอกอีเมล" : "Enter your email address.")
                        : (locale === "th" ? "กรุณากรอกอีเมลให้ถูกต้อง" : "Enter a valid email address.")}
                    </p>
                  )}
                </div>

                <div className="cl-auth-field">
                  <label htmlFor="auth-password" className="cl-auth-label">
                    {t("authPasswordLabel")}
                  </label>
                  <input
                    id="auth-password"
                    name="password"
                    type="password"
                    autoComplete="current-password"
                    className="cl-input border-[var(--muted-ink)]! aria-[invalid=true]:border-[var(--danger)]!"
                    aria-invalid={passwordMissing || undefined}
                    aria-describedby={passwordMissing ? "auth-password-error" : undefined}
                    value={password}
                    onInvalid={(e) => {
                      if (!e.currentTarget.validity.valueMissing) return;
                      e.preventDefault();
                      setPasswordMissing(true);
                      if (emailRef.current?.validity.valid) e.currentTarget.focus();
                    }}
                    onFocus={() => {
                      modeTouchedRef.current = true;
                    }}
                    onChange={(e) => {
                      modeTouchedRef.current = true;
                      setPassword(e.target.value);
                      if (passwordMissing) setPasswordMissing(e.currentTarget.validity.valueMissing);
                    }}
                    required
                  />
                  {passwordMissing && (
                    <p id="auth-password-error" role="alert" className="text-[var(--danger)]">
                      {locale === "th" ? "กรุณากรอกรหัสผ่าน" : "Enter your password."}
                    </p>
                  )}
                </div>

                <button
                  type="submit"
                  className="cl-btn cl-btn-primary justify-center"
                  data-testid="login-submit"
                  disabled={pending}
                >
                  {pending ? t("signingIn") : t("signInSubmit")}
                </button>
              </form>
              <p className="cl-page-sub text-[var(--ink)]!" data-testid="signin-session-note">
                {t("signInSessionNote")}
              </p>
            </>
            ) : signupOpen === false ? (
              <div className="cl-invite-box" data-testid="signup-closed-notice">
                <h2 id="auth-login-title" className="cl-page-title text-xl! text-balance wrap-anywhere whitespace-normal">
                  {t("signUpClosedTitle")}
                </h2>
                <p className="cl-page-sub text-[var(--ink)]!">{t("signUpClosedBody")}</p>
                <button
                  type="button"
                  className="cl-btn cl-btn-primary justify-center"
                  onClick={() => {
                    setErrorMsg(null);
                    setMode("signin");
                  }}
                >
                  {t("backToSignIn")}
                </button>
              </div>
            ) : (
              <form className="cl-auth-form" onSubmit={handleSignupSubmit}>
                <div>
                  <h2 id="auth-login-title" className="cl-page-title">
                    {t("signUpTitle")}
                  </h2>
                  <p className="cl-page-sub">{t("signUpSubtitle")}</p>
                </div>

                {errorMsg ? (
                  <div className="cl-auth-alert" role="alert" data-testid="signup-error">
                    {errorMsg}
                  </div>
                ) : null}

                <div className="cl-auth-field">
                  <label htmlFor="signup-org" className="cl-auth-label">
                    {t("signUpOrgLabel")}
                  </label>
                  <input
                    id="signup-org"
                    name="org_name"
                    type="text"
                    className="cl-input"
                    placeholder={t("signUpOrgPlaceholder")}
                    value={signupOrg}
                    onChange={(e) => setSignupOrg(e.target.value)}
                    required
                    maxLength={100}
                  />
                </div>

                <div className="cl-auth-field">
                  <label htmlFor="signup-segment" className="cl-auth-label">
                    {t("signUpSegmentLabel")}
                  </label>
                  <select
                    id="signup-segment"
                    name="segment"
                    className="cl-select"
                    value={signupSegment}
                    onChange={(e) => setSignupSegment(e.target.value)}
                  >
                    <option value="business">{t("segmentBusiness")}</option>
                    <option value="individual">{t("segmentIndividual")}</option>
                    <option value="clinic">{t("segmentClinic")}</option>
                    <option value="agency">{t("segmentAgency")}</option>
                  </select>
                </div>

                <div className="cl-auth-field">
                  <label htmlFor="signup-email" className="cl-auth-label">
                    {t("authEmailLabel")}
                  </label>
                  <input
                    id="signup-email"
                    name="email"
                    type="email"
                    autoComplete="email"
                    className="cl-input"
                    value={signupEmail}
                    onChange={(e) => setSignupEmail(e.target.value)}
                    required
                  />
                </div>

                <div className="cl-auth-field">
                  <label htmlFor="signup-password" className="cl-auth-label">
                    {t("authPasswordLabel")}
                  </label>
                  <input
                    id="signup-password"
                    name="password"
                    type="password"
                    autoComplete="new-password"
                    className="cl-input"
                    value={signupPassword}
                    onChange={(e) => setSignupPassword(e.target.value)}
                    required
                  />
                </div>

                <div className="cl-auth-field">
                  <label htmlFor="signup-confirm" className="cl-auth-label">
                    {t("authConfirmPasswordLabel")}
                  </label>
                  <input
                    id="signup-confirm"
                    name="confirm_password"
                    type="password"
                    autoComplete="new-password"
                    className="cl-input"
                    value={signupConfirm}
                    onChange={(e) => setSignupConfirm(e.target.value)}
                    required
                  />
                </div>

                <ul className="cl-pw-checklist">
                  <li className={`cl-pw-rule${hasLen ? " is-ok" : ""}`}>{t("pwRuleLength")}</li>
                  <li className={`cl-pw-rule${hasCase ? " is-ok" : ""}`}>{t("pwRuleCase")}</li>
                  <li className={`cl-pw-rule${hasDigitSymbol ? " is-ok" : ""}`}>
                    {t("pwRuleDigitSymbol")}
                  </li>
                  <li className={`cl-pw-rule${matchesConfirm ? " is-ok" : ""}`}>
                    {t("pwRuleMatch")}
                  </li>
                </ul>

                <button
                  type="submit"
                  className="cl-btn cl-btn-primary"
                  data-testid="signup-submit"
                  disabled={pending || !hasLen || !hasCase || !hasDigitSymbol || !matchesConfirm}
                >
                  {pending ? t("signingUp") : t("signUpSubmit")}
                </button>
              </form>
            )}
          </div>
        </div>
      ) : null}

      {showInvite || showPasswordChange ? (
        <Suspense fallback={null}>
          {showInvite ? (
            <InviteRedeemCard
              token={invite ?? ""}
              onDone={(redeemedEmail) => {
                if (redeemedEmail) setEmail(redeemedEmail);
                setInvite(null);
                modeTouchedRef.current = true;
                setMode("signin");
                // Drop the spent token (query and fragment) from the address bar so a reload shows sign-in.
                try {
                  window.history?.replaceState(null, "", "/");
                } catch {
                  // An embedded browser may refuse history writes.
                }
              }}
            />
          ) : (
            <ForcePasswordChangeGate onDone={checkSession} onSignOut={() => void signOut()} />
          )}
        </Suspense>
      ) : null}

      {showMfa ? (
        <div
          className="cl-auth-backdrop"
          role="dialog"
          aria-modal="true"
          aria-labelledby="auth-mfa-title"
          data-testid="mfa-screen"
        >
          <TwoStepCard
            locale={locale}
            setup={setup}
            onDone={finishTwoStep}
            onBack={() => void signOut()}
            onExpired={() => {
              resetToSignIn();
              setErrorMsg(locale === "th" ? "การตั้งค่าหมดเวลา กรุณาเข้าสู่ระบบอีกครั้ง" : "Setup expired. Sign in again to continue.");
            }}
          />
        </div>
      ) : null}
    </AuthContext.Provider>
  );
}
