import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Check, Copy, KeyRound, X } from "lucide-react";
import { useEffect, useId, useState, type FormEvent, type ReactNode } from "react";
import {
  accountsQueryRoot, baseRoleOptions, createAccount,
  type AccountBot, type AccountRole, type Credential, type CredentialMode,
} from "../../lib/accountsApi";
import { assignableRoles } from "../../lib/access-roles";
import type { CustomRole } from "../../lib/customRolesApi";
import { ShellPortal } from "../Portal";
import { useAccountChoices } from "./choices";

const origin = () => (typeof window !== "undefined" && window.location?.origin) || "";

/** The one-time sign-in details for a new or reset account: copy text and a QR code, shown once. */
export function CredentialCard({ email, credential, th }: { email: string; credential: Credential; th: boolean }) {
  const invite = credential.invite_path ?? (credential.invite_token ? `/invite#token=${encodeURIComponent(credential.invite_token)}` : "");
  const text = invite ? origin() + invite : [origin(), email, credential.temp_password ?? ""].filter(Boolean).join("\n");
  const [qr, setQr] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    let active = true;
    void import("qrcode")
      .then((QRCode) => QRCode.toDataURL(text, { width: 200, margin: 2, color: { dark: "#0b1222", light: "#ffffff" } }))
      .then((url) => active && setQr(url))
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, [text]);
  const copy = async () => {
    try {
      await navigator.clipboard?.writeText(text);
      setCopied(true);
    } catch {
      setCopied(false);
    }
  };
  const expires = credential.invite_expires_at ? new Date(credential.invite_expires_at) : null;
  return (
    <div className="cl-invite-box space-y-3" data-testid="credential-card">
      <p className="flex items-start gap-2 font-semibold text-[var(--warn)]" role="status">
        <KeyRound size={16} aria-hidden className="mt-0.5 shrink-0" />
        {th ? "ข้อมูลนี้แสดงครั้งเดียว คัดลอกหรือสแกนเก็บไว้ก่อนปิดหน้าต่าง" : "Shown once. Copy or scan it before you close this window."}
      </p>
      <div className="flex flex-wrap items-start gap-3">
        {qr && <span className="cl-qr-box shrink-0"><img src={qr} width={160} height={160} alt={th ? "คิวอาร์โค้ดสำหรับเข้าสู่ระบบ" : "Sign-in QR code"} /></span>}
        <div className="min-w-0 flex-1 space-y-1">
          {invite ? (
            <>
              <p className="text-sm text-[var(--muted-ink)]">{th ? "ลิงก์เชิญ (ใช้ได้ 24 ชม.)" : "Invite link (valid 24 hours)"}</p>
              <code className="block break-all">{text}</code>
              {expires && !Number.isNaN(expires.getTime()) && (
                <p className="text-sm text-[var(--muted-ink)]">
                  {th ? "หมดอายุ " : "Expires "}
                  <time dateTime={credential.invite_expires_at}>{expires.toLocaleString(th ? "th-TH" : "en-GB")}</time>
                </p>
              )}
            </>
          ) : (
            <>
              <p className="text-sm text-[var(--muted-ink)]">{th ? "อีเมล" : "Email"}</p>
              <code className="block break-all">{email}</code>
              <p className="text-sm text-[var(--muted-ink)]">{th ? "รหัสผ่านชั่วคราว (ต้องเปลี่ยนตอนเข้าครั้งแรก)" : "Temporary password (changed at first sign-in)"}</p>
              <code className="block break-all">{credential.temp_password}</code>
            </>
          )}
        </div>
      </div>
      <button type="button" className="cl-btn min-h-11" onClick={() => void copy()}>
        {copied ? <Check size={16} aria-hidden /> : <Copy size={16} aria-hidden />}
        {copied ? (th ? "คัดลอกแล้ว" : "Copied") : th ? "คัดลอก" : "Copy"}
      </button>
    </div>
  );
}

function Choice({ type, name, value, checked, onChange, children }: {
  type: "checkbox" | "radio"; name: string; value: string; checked: boolean; onChange: () => void; children: ReactNode;
}) {
  return (
    <label className="flex min-h-11 cursor-pointer items-center gap-2 rounded-lg px-2">
      <input type={type} name={name} value={value} checked={checked} onChange={onChange} className="size-5 shrink-0 accent-[var(--primary)]" />
      <span className="min-w-0 break-words">{children}</span>
    </label>
  );
}

const toggle = (list: string[], key: string) => (list.includes(key) ? list.filter((k) => k !== key) : [...list, key]);

export default function CreateAccountModal({ roles, branches, bots, customRoles, isOwner, th, onClose }: {
  customRoles?: CustomRole[];
  roles: AccountRole[];
  branches: { code: string; name: string }[];
  bots: AccountBot[];
  isOwner: boolean;
  th: boolean;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const titleId = useId();
  const bases = baseRoleOptions(roles, isOwner);
  const jobRoles = assignableRoles(roles, isOwner);
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [baseRole, setBaseRole] = useState(bases.find((r) => r.key === "member")?.key ?? bases[0]?.key ?? "member");
  const [picked, setPicked] = useState<string[]>([]);
  const [branchCodes, setBranchCodes] = useState<string[]>([]);
  const [botIds, setBotIds] = useState<string[]>([]);
  const [credentialMode, setCredentialMode] = useState<CredentialMode>("temp_password");
  const [customRole, setCustomRole] = useState("");
  const selectedRole = customRoles?.find(role => role.id === customRole);
  const englishRole = selectedRole?.name_en;
  const shareableBots = bots.filter((b) => b.visibility !== "private");
  const choices = useAccountChoices(th, jobRoles, branches, shareableBots);
  const create = useMutation({
    mutationFn: createAccount,
    onSuccess: () => void qc.invalidateQueries({ queryKey: accountsQueryRoot }),
  });
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!name.trim() || !email.trim() || create.isPending) return;
    create.mutate({
      name: name.trim(), email: email.trim(), base_role: baseRole, roles: picked, branches: branchCodes, bot_ids: botIds,
      custom_role_ids: customRole ? [customRole] : undefined,
      credential_mode: credentialMode, mfa_mode: "enroll_first_login",
    });
  };
  const legend = "mb-1 text-sm font-semibold text-[var(--ink-strong)]";

  return (
    <ShellPortal>
      <div className="cl-modal-backdrop" onClick={(e) => e.target === e.currentTarget && onClose()}>
        <div className={create.data ? "cl-modal max-h-[calc(100dvh-32px)] overflow-y-auto space-y-4"
          : "cl-modal flex max-h-full flex-col gap-3 overflow-y-auto"} role="dialog" aria-modal="true" aria-labelledby={titleId}>
          <div className="flex items-center justify-between gap-2">
            <h2 id={titleId} className="text-lg font-semibold">{th ? "สร้างบัญชีใหม่" : "Create account"}</h2>
            <button type="button" className="cl-btn min-h-11 min-w-11" aria-label={th ? "ปิด" : "Close"} onClick={onClose}>
              <X size={18} aria-hidden />
            </button>
          </div>
          {create.data ? (
            <>
              <CredentialCard email={email.trim()} credential={create.data} th={th} />
              <button type="button" className="cl-btn cl-btn-primary min-h-11 w-full" onClick={onClose}>{th ? "เสร็จสิ้น" : "Done"}</button>
            </>
          ) : (
            <form className="flex min-h-0 flex-col gap-3" data-testid="create-account-form" onSubmit={submit}>
              <div className="min-h-24 space-y-4 overflow-y-auto p-1">
                <label className="cl-auth-field">
                  <span className="cl-auth-label">{th ? "ชื่อที่แสดง" : "Display name"}</span>
                  <input name="name" className="cl-input min-h-11" value={name} maxLength={120} required autoFocus onChange={(e) => setName(e.target.value)} />
                </label>
                <label className="cl-auth-field">
                  <span className="cl-auth-label">{th ? "อีเมลสำหรับเข้าสู่ระบบ" : "Sign-in email"}</span>
                  <input name="email" type="email" autoComplete="off" className="cl-input min-h-11" value={email} required onChange={(e) => setEmail(e.target.value)} />
                </label>
                <label className="cl-auth-field">
                  <span className="cl-auth-label">{th ? "ระดับบัญชีหลัก (เลือกหนึ่งระดับ)" : "Base role (choose one)"}</span>
                  <select name="base_role" className="cl-select min-h-11" value={baseRole} onChange={(e) => setBaseRole(e.target.value)}>
                    {bases.map((r) => <option key={r.key} value={r.key}>{th ? r.th : r.en}</option>)}
                  </select>
                </label>
                {Boolean(customRoles?.length) && (
                  <label className="cl-auth-field">
                    <span className="cl-auth-label">{th ? "บทบาทกำหนดเอง (ไม่บังคับ)" : "Custom role (optional)"}</span>
                    <select name="custom_role" className="cl-select min-h-11 max-w-full" value={customRole} disabled={create.isPending}
                      onChange={event => setCustomRole(event.target.value)}>
                      <option value="">{th ? "ไม่กำหนด" : "None"}</option>
                      {customRoles?.map(role => <option key={role.id} value={role.id}>{th ? role.name_th : role.name_en}</option>)}
                    </select>
                    {th && englishRole && <span className="block text-sm text-[var(--muted-ink)]" lang="en">{englishRole}</span>}
                  </label>
                )}
                {choices.search}
                {choices.groups.length > 0 && <fieldset className="min-w-0">
                  <legend className={legend}>{th ? "ตำแหน่งงาน (เลือกได้หลายข้อ)" : "Job roles (select any)"}</legend>
                  {jobRoles.some((r) => r.key === "technology_ops") && (
                    <p className="text-sm text-[var(--muted-ink)]">
                      {th
                        ? "นโยบาย IT แยกสิทธิ์งานบอท API ภายนอก บัญชีและแชตพนักงาน ใช้เฉพาะเมื่อบทบาทฝ่ายปฏิบัติการ IT มีผลอยู่ ยกเว้นบัญชีที่มีระดับหลักเป็นเจ้าของหรือผู้ดูแลระบบ"
                        : "IT policy sets separate permissions for bot tasks, external APIs, staff accounts and chats only when the IT Operations role is active. It does not apply to accounts with the Owner or Admin base role."}
                    </p>
                  )}
                  {choices.groups.map(group => (
                    <div key={group.en} role="group" aria-label={th ? group.th : group.en} className="grid gap-1 sm:grid-cols-2">
                      <p className="col-span-full pt-2 text-sm text-[var(--muted-ink)]">{th ? group.th : group.en}</p>
                      {group.items.map((r) => (
                        <Choice key={r.key} type="checkbox" name="job_role" value={r.key} checked={picked.includes(r.key)} onChange={() => setPicked((l) => toggle(l, r.key))}>
                          {th ? r.th : r.en}
                        </Choice>
                      ))}
                    </div>
                  ))}
                </fieldset>}
                {choices.branches.length > 0 && (
                  <fieldset>
                    <legend className={legend}>{th ? "สาขาที่มอบหมาย (เลือกได้หลายสาขา)" : "Assigned branches (select any)"}</legend>
                    <div className="grid gap-1 sm:grid-cols-2">
                      {choices.branches.map((b) => (
                        <Choice key={b.code} type="checkbox" name="branch" value={b.code} checked={branchCodes.includes(b.code)} onChange={() => setBranchCodes((l) => toggle(l, b.code))}>
                          {b.name}
                        </Choice>
                      ))}
                    </div>
                  </fieldset>
                )}
                {choices.bots.length > 0 && (
                  <fieldset>
                    <legend className={legend}>{th ? "สิทธิ์ใช้บอทเริ่มต้น" : "Initial bot access"}</legend>
                    <div className="grid gap-1 sm:grid-cols-2">
                      {choices.bots.map((b) => (
                        <Choice key={b.id} type="checkbox" name="bot" value={b.id} checked={botIds.includes(b.id)} onChange={() => setBotIds((l) => toggle(l, b.id))}>
                          {b.name}
                        </Choice>
                      ))}
                    </div>
                  </fieldset>
                )}
                <fieldset>
                  <legend className={legend}>{th ? "วิธีส่งรหัสผ่าน" : "Credential"}</legend>
                  <Choice type="radio" name="credential" value="temp_password" checked={credentialMode === "temp_password"} onChange={() => setCredentialMode("temp_password")}>
                    {th ? "รหัสผ่านชั่วคราว 1 ครั้ง" : "One-time temporary password"}
                  </Choice>
                  <Choice type="radio" name="credential" value="invite_link" checked={credentialMode === "invite_link"} onChange={() => setCredentialMode("invite_link")}>
                    {th ? "Invite Link 24 ชม." : "Invite link (24 hours)"}
                  </Choice>
                </fieldset>
              </div>
              <footer className="shrink-0 space-y-2">
                {choices.summary(bases.find(r => r.key === baseRole), picked, branchCodes, botIds, th ? selectedRole?.name_th : englishRole)}
                {create.isError && (
                  <p className="cl-auth-alert" role="alert">{create.error instanceof Error ? create.error.message : th ? "สร้างบัญชีไม่สำเร็จ" : "Could not create the account"}</p>
                )}
                <div className="grid grid-cols-2 gap-2">
                  <button type="submit" className="cl-btn cl-btn-primary min-h-11 w-full" disabled={create.isPending}>
                    {create.isPending ? (th ? "กำลังสร้าง…" : "Creating…") : th ? "สร้างบัญชี" : "Create account"}
                  </button>
                  <button type="button" className="cl-btn min-h-11 w-full" disabled={create.isPending} onClick={onClose}>
                    {th ? "ยกเลิก" : "Cancel"}
                  </button>
                </div>
              </footer>
            </form>
          )}
        </div>
      </div>
    </ShellPortal>
  );
}
