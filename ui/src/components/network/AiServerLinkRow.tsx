import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link2, RefreshCw, Unlink } from "lucide-react";
import { type FormEvent, useState } from "react";
import { useI18n } from "../../lib/i18n";
import { fetchJSON, HttpError } from "../../lib/api";
import { authRetryText } from "../../lib/authRetry";
import { useToast } from "../ToastProvider";

/** GET /api/mobile/ai-link on a phone kernel (404 elsewhere, so the row hides on desktop). */
export interface AiLinkStatus {
  local_only: boolean;
  linked: boolean;
  reachable?: boolean;
  reason?: string;
  server_origin: string;
  email?: string;
  org_name?: string;
}

export function aiLinkBadge(s: AiLinkStatus | undefined, th = true): { text: string; linked: boolean; hint?: string } {
  if (!s) return { text: th ? "กำลังตรวจ…" : "Checking…", linked: false };
  if (s.linked === true && s.reachable !== false) return { text: th ? "เชื่อมต่อแล้ว" : "Linked", linked: true, hint: s.email ? `${s.email}${s.org_name ? ` · ${s.org_name}` : ""}` : undefined };
  if (s.reachable === false) return { text: th ? "ยังไม่เชื่อมต่อ" : "Not linked", linked: false, hint: th ? "ติดต่อเซิร์ฟเวอร์ไม่ได้ ตรวจสอบ Tailscale" : "Server unreachable. Check Tailscale." };
  if (s.reason === "server_session_expired") return { text: th ? "ยังไม่เชื่อมต่อ" : "Not linked", linked: false, hint: th ? "เซสชันบนเซิร์ฟเวอร์หมดอายุ ลงชื่อเข้าใช้ใหม่" : "Session expired. Sign in again." };
  return { text: th ? "ยังไม่เชื่อมต่อ" : "Not linked", linked: false };
}

const LINK_ERRORS_TH: Record<string, string> = {
  ai_link_signin_failed: "อีเมลหรือรหัสผ่านบนเซิร์ฟเวอร์ไม่ถูกต้อง",
  ai_link_totp_required: "บัญชีนี้ใช้ 2FA ใส่รหัส 6 หลักแล้วกดเชื่อมต่ออีกครั้ง",
  ai_link_totp_failed: "รหัส 2FA ไม่ถูกต้อง",
  ai_server_unreachable: "ติดต่อเซิร์ฟเวอร์ไม่ได้ ตรวจสอบ Tailscale",
  invalid_tailscale_origin: "ที่อยู่เซิร์ฟเวอร์ต้องเป็น https://<เครื่อง>.ts.net",
};

export function aiLinkErrorText(message: string, th = true): string {
  if (!th) {
    if (message.includes("ai_link_totp")) return "Enter a valid six-digit 2FA code.";
    if (message.includes("invalid_tailscale_origin")) return "Use https://<machine>.ts.net";
    if (message.includes("ai_server_unreachable")) return "Server unreachable. Check Tailscale.";
    return "Connection failed. Check your account and retry.";
  }
  const code = Object.keys(LINK_ERRORS_TH).find((k) => message.includes(k));
  return code ? LINK_ERRORS_TH[code] : `เชื่อมต่อไม่สำเร็จ (${message})`;
}

const LINK_PATH = "/api/mobile/ai-link";

/** ตั้งค่า › เชื่อมต่อ: the organisation AI server this phone asks, signed in as the user's own server account. */
export function AiServerLinkRow() {
  const { locale, t } = useI18n();
  const th = locale === "th";
  const { pushToast } = useToast();
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const [needsCode, setNeedsCode] = useState(false);
  const [form, setForm] = useState({ origin: "", email: "", password: "", code: "" });

  const statusQuery = useQuery({
    queryKey: ["mobile", "ai-link"],
    queryFn: () => fetchJSON<AiLinkStatus>(LINK_PATH),
    retry: false,
    staleTime: 10_000,
  });
  const done = (data: AiLinkStatus) => queryClient.setQueryData(["mobile", "ai-link"], data);

  const linkMutation = useMutation({
    mutationFn: () =>
      fetchJSON<AiLinkStatus>(LINK_PATH, {
        method: "POST",
        body: JSON.stringify({ ...form, origin: form.origin || statusQuery.data?.server_origin || "" }),
      }),
    onSuccess: (data) => {
      if (data?.linked !== true || data.reachable === false) {
        pushToast(th ? "ยังไม่เชื่อมต่อ" : "Not linked", "error");
        void statusQuery.refetch();
        return;
      }
      done(data);
      setOpen(false);
      setNeedsCode(false);
      setForm((f) => ({ ...f, password: "", code: "" }));
      pushToast(th ? "เชื่อมต่อเซิร์ฟเวอร์ AI แล้ว" : "AI server linked", "success");
    },
    onError: (err: Error) => {
      if (err instanceof HttpError && err.status === 429) {
        setForm(f => ({ ...f, password: "", code: "" }));
        pushToast(authRetryText(err.retryAfterSeconds, locale), "error");
        return;
      }
      if (err.message.includes("ai_link_totp_required")) setNeedsCode(true);
      pushToast(aiLinkErrorText(err.message, th), "error");
    },
  });
  const unlinkMutation = useMutation({
    mutationFn: () => fetchJSON<AiLinkStatus>(LINK_PATH, { method: "DELETE" }),
    onSuccess: (data) => {
      done(data);
      setOpen(false);
      setNeedsCode(false);
      setForm({ origin: "", email: "", password: "", code: "" });
    },
    onError: (err: Error) => pushToast(aiLinkErrorText(err.message, th), "error"),
  });

  if (statusQuery.error instanceof HttpError && statusQuery.error.status === 404) return null;
  const s = statusQuery.isError ? undefined : statusQuery.data;
  const badge = statusQuery.isError
    ? { text: th ? "ตรวจสถานะไม่ได้" : "Status unavailable", linked: false }
    : aiLinkBadge(s, th);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    linkMutation.mutate();
  };

  return (
    <div className="cl-card min-w-0 max-w-full [overflow-wrap:anywhere] space-y-3" data-testid="ai-link-row">
      <div className="cl-page-head flex-wrap [&>*]:min-w-0">
        <div className="space-y-1">
          <strong className="text-sm">{th ? "เซิร์ฟเวอร์ AI ขององค์กร" : "Organisation AI server"}</strong>
          <p className="cl-page-sub text-xs">{s?.server_origin}</p>
          {badge.hint ? <p className="cl-page-sub text-xs" data-testid="ai-link-hint">{badge.hint}</p> : null}
        </div>
        <div className="cl-row min-w-0 flex-wrap">
          <span className="cl-badge" role="status" data-testid="ai-link-status" data-linked={badge.linked ? "true" : "false"}>
            <span className="cl-badge-dot" aria-hidden="true" style={badge.linked ? undefined : { background: "var(--warn)" }} />
            {statusQuery.isFetching ? (th ? "กำลังตรวจ…" : "Checking…") : badge.text}
          </span>
          <button type="button" className="cl-btn" data-testid="ai-link-refresh" disabled={statusQuery.isFetching} aria-label={t(statusQuery.isError ? "retry" : "refresh")} onClick={() => void statusQuery.refetch()}>
            <RefreshCw size={14} aria-hidden />
            {statusQuery.isError && t("retry")}
          </button>
        </div>
      </div>

      {s?.local_only ? (
        <div className="cl-row min-w-0 flex-wrap">
          <button type="button" className="cl-btn cl-btn-primary" data-testid="ai-link-relink" onClick={() => setOpen((v) => !v)}>
            <Link2 size={14} aria-hidden />
            <span>{badge.linked ? (th ? "เชื่อมต่อใหม่" : "Relink") : (th ? "เชื่อมต่อ" : "Link")}</span>
          </button>
          {badge.linked ? (
            <button type="button" className="cl-btn" data-testid="ai-link-unlink" disabled={unlinkMutation.isPending || linkMutation.isPending} onClick={() => unlinkMutation.mutate()}>
              <Unlink size={14} aria-hidden />
              <span>{th ? "ยกเลิกการเชื่อมต่อ" : "Unlink"}</span>
            </button>
          ) : null}
        </div>
      ) : null}

      {open && s?.local_only ? (
        <form className="space-y-2" onSubmit={submit} data-testid="ai-link-form">
          <p className="cl-page-sub text-xs">{th ? "ลงชื่อเข้าใช้ด้วยบัญชีองค์กร เซิร์ฟเวอร์นี้จะประมวลผลคำถามและเสียง" : "Sign in with your organisation account. This server processes your questions and voice."}</p>
          <input
            className="cl-input min-h-11 min-w-0 max-w-full text-base"
            aria-label={th ? "ที่อยู่เซิร์ฟเวอร์" : "Server address"}
            placeholder={s.server_origin}
            value={form.origin}
            onChange={(e) => setForm({ ...form, origin: e.target.value })}
            autoCapitalize="none"
            inputMode="url"
          />
          <input
            className="cl-input min-h-11 min-w-0 max-w-full text-base"
            aria-label={th ? "อีเมล" : "Email"}
            placeholder={th ? "อีเมล" : "Email"}
            type="email"
            autoComplete="username"
            required
            value={form.email}
            onChange={(e) => setForm({ ...form, email: e.target.value })}
          />
          <input
            className="cl-input min-h-11 min-w-0 max-w-full text-base"
            aria-label={th ? "รหัสผ่าน" : "Password"}
            placeholder={th ? "รหัสผ่าน" : "Password"}
            type="password"
            autoComplete="current-password"
            required
            value={form.password}
            onChange={(e) => setForm({ ...form, password: e.target.value })}
          />
          {needsCode ? (
            <input
              className="cl-input min-h-11 min-w-0 max-w-full text-base tabular-nums"
              aria-label={th ? "รหัส 2FA" : "2FA code"}
              placeholder={th ? "รหัส 2FA 6 หลัก" : "Six-digit 2FA code"}
              inputMode="numeric"
              autoComplete="one-time-code"
              value={form.code}
              onChange={(e) => setForm({ ...form, code: e.target.value })}
            />
          ) : null}
          <button type="submit" className="cl-btn cl-btn-primary" data-testid="ai-link-submit" disabled={linkMutation.isPending || unlinkMutation.isPending}>
            {linkMutation.isPending ? (th ? "กำลังเชื่อมต่อ…" : "Linking…") : (th ? "เชื่อมต่อ" : "Link")}
          </button>
        </form>
      ) : null}
    </div>
  );
}
