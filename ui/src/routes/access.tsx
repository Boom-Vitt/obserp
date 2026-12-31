import { fitFigure } from "../lib/fitFigure";
import { useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Ban, Bot, CheckCircle2, ChevronDown, KeyRound, Pencil, Search, ShieldCheck, UserPlus, Users } from "lucide-react";
import { lazy, Suspense, useId, useRef, useState, type ReactNode } from "react";
import { useAuthSession } from "../components/AuthGate";
import { displayName, useAccountChoices } from "../components/access/choices";
import {
  accountsQueryRoot, baseRoleOptions, loadAccounts, resetAccountPassword, setAccountStatus, updateAccountRoles,
  type AccountMember, type AccountRole, type AccountsDirectory, type Credential, type CredentialMode,
} from "../lib/accountsApi";
import { assignableRoles, roleTag, roleTone } from "../lib/access-roles";
import { useI18n } from "../lib/i18n";
import { canManageRole, loadCustomRoles, type RoleCatalog } from "../lib/customRolesApi";

export type Member = AccountMember & {
  site_codes?: string[];
  custom_role_ids?: string[];
  custom_roles?: (string | { id: string })[];
};

export { displayName, unnamed } from "../components/access/choices";

// Everything past the member list loads on demand, so the access page adds no weight to the entry bundle.
const AccessDiagram = lazy(() => import("./ops/AccessDiagram"));
const BotAccessMatrix = lazy(() => import("../components/access/BotAccessMatrix"));
const ItGovernancePanel = lazy(() => import("../components/access/ItGovernancePanel"));
const CreateAccountModal = lazy(() => import("../components/access/CreateAccountModal"));
const CredentialCard = lazy(() => import("../components/access/CreateAccountModal").then((m) => ({ default: m.CredentialCard })));

const RoleAssignment = lazy(() => import("../components/access/CustomRolesPanel").then(m => ({ default: m.RoleAssignment })));
const CustomRolesPanel = lazy(() => import("../components/access/CustomRolesPanel"));

type Tab = "members" | "bots" | "it" | "custom";
const isOwnerSeat = (m: AccountMember) => m.base_role === "owner" || m.roles.includes("owner");
const governs = (m: AccountMember) => isOwnerSeat(m) || m.base_role === "admin" || m.roles.some((r) => r === "admin" || r === "technology_ops");
const loading = (th: boolean) => <p role="status">{th ? "กำลังโหลด…" : "Loading…"}</p>;

function Kpi({ id, label, value, tone, icon }: { id: string; label: string; value: number; tone: string; icon: ReactNode }) {
  return (
    <div className="cl-card min-w-0 space-y-1">
      <p className="cl-kpi-label flex items-center gap-1.5">{icon}{label}</p>
      <p ref={fitFigure} className={`cl-kpi-value tabular-nums ${tone}`} data-testid={id}>{value}</p>
    </div>
  );
}

function RoleChips({ keys, roles, th }: { keys: string[]; roles: AccountRole[]; th: boolean }) {
  // Only roles the reply lists get a chip: an unknown key is never shown raw.
  const shown = keys.flatMap((key) => roles.filter((r) => r.key === key));
  return (
    <span className="flex flex-wrap gap-1">
      {shown.map((r) => (
        <span key={r.key} className={`cl-badge border ${roleTone(r.key)}`}>{th ? r.th : r.en}</span>
      ))}
    </span>
  );
}

function RoleEditor({ member, directory, isOwner, th, onDone }: { member: AccountMember; directory: AccountsDirectory; isOwner: boolean; th: boolean; onDone: (reason: "cancel" | "saved") => void }) {
  const qc = useQueryClient();
  const bases = baseRoleOptions(directory.roles, isOwner);
  const jobRoles = assignableRoles(directory.roles, isOwner);
  const [base, setBase] = useState(member.base_role);
  const [roles, setRoles] = useState(member.roles);
  const [branches, setBranches] = useState(member.branches ?? []);
  const mutationKey = [...accountsQueryRoot, "edit-roles", member.id];
  const pending = useIsMutating({ mutationKey }) > 0;
  const save = useMutation({
    mutationKey,
    mutationFn: () => updateAccountRoles(member.id, { base_role: base, roles, branches }),
    onSuccess: () => void qc.invalidateQueries({ queryKey: accountsQueryRoot }),
  });
  const flip = (list: string[], key: string) => (list.includes(key) ? list.filter((k) => k !== key) : [...list, key]);
  const choices = useAccountChoices(th, jobRoles, directory.branches ?? []);
  const box = "flex min-h-11 items-center gap-2 px-1";
  return (
    <form className="flex max-h-[85dvh] flex-col gap-3 overflow-y-auto border-t border-[var(--border)] pt-3" onSubmit={(e) => {
      e.preventDefault();
      // Check before the disabled state renders. Only this mounted editor may close on success.
      if (!qc.isMutating({ mutationKey })) save.mutate(undefined, { onSuccess: () => onDone("saved") });
    }}>
      <div className="min-h-24 space-y-3 overflow-y-auto p-1">
        <label className="cl-auth-field">
          <span className="cl-auth-label">{th ? "ระดับบัญชีหลัก (เลือกหนึ่งระดับ)" : "Base role (choose one)"}</span>
          <select className="cl-select min-h-11" value={base} onChange={(e) => setBase(e.target.value)}>
            {bases.map((r) => <option key={r.key} value={r.key}>{th ? r.th : r.en}</option>)}
          </select>
        </label>
        {choices.search}
        {choices.groups.length > 0 && <fieldset className="min-w-0">
          <legend className="mb-1 text-sm font-semibold">{th ? "ตำแหน่งงาน (เลือกได้หลายข้อ)" : "Job roles (select any)"}</legend>
          {jobRoles.some((r) => r.key === "technology_ops") && (
            <p className="col-span-full text-sm text-[var(--muted-ink)]">
              {th
                ? "นโยบาย IT แยกสิทธิ์งานบอท API ภายนอก บัญชีและแชตพนักงาน ใช้เฉพาะเมื่อบทบาทฝ่ายปฏิบัติการ IT มีผลอยู่ ยกเว้นบัญชีที่มีระดับหลักเป็นเจ้าของหรือผู้ดูแลระบบ"
                : "IT policy sets separate permissions for bot tasks, external APIs, staff accounts and chats only when the IT Operations role is active. It does not apply to accounts with the Owner or Admin base role."}
            </p>
          )}
          {choices.groups.map(group => (
            <div key={group.en} role="group" aria-label={th ? group.th : group.en} className="grid gap-1 sm:grid-cols-2">
              <p className="col-span-full pt-2 text-sm text-[var(--muted-ink)]">{th ? group.th : group.en}</p>
              {group.items.map((r) => (
                <label key={r.key} className={box}>
                  <input type="checkbox" className="size-5" checked={roles.includes(r.key)} onChange={() => setRoles((l) => flip(l, r.key))} />
                  {th ? r.th : r.en}
                </label>
              ))}
            </div>
          ))}
        </fieldset>}
        {choices.branches.length > 0 && (
          <fieldset className="grid gap-1 sm:grid-cols-2">
            <legend className="mb-1 text-sm font-semibold">{th ? "สาขาที่มอบหมาย (เลือกได้หลายสาขา)" : "Assigned branches (select any)"}</legend>
            {choices.branches.map((b) => (
              <label key={b.code} className={box}>
                <input type="checkbox" className="size-5" checked={branches.includes(b.code)} onChange={() => setBranches((l) => flip(l, b.code))} />
                {b.name}
              </label>
            ))}
          </fieldset>
        )}
      </div>
      <footer className="shrink-0 space-y-2">
        {choices.summary(bases.find(r => r.key === base), roles, branches)}
        {save.isError && <p className="cl-auth-alert" role="alert">{save.error.message}</p>}
        {pending && <p role="status">{th ? "กำลังบันทึกสิทธิ์…" : "Saving access…"}</p>}
        <div className="flex flex-wrap gap-2">
          <button type="submit" className="cl-btn cl-btn-primary min-h-11" disabled={pending}>{th ? "บันทึกสิทธิ์" : "Save access"}</button>
          <button type="button" className="cl-btn min-h-11" disabled={pending} onClick={() => {
            if (!qc.isMutating({ mutationKey })) onDone("cancel");
          }}>{th ? "ยกเลิก" : "Cancel"}</button>
        </div>
      </footer>
    </form>
  );
}

function Inspector({ member, directory, th }: { member: AccountMember; directory: AccountsDirectory; th: boolean }) {
  const branchName = (code: string) => directory.branches?.find((b) => b.code === code)?.name ?? code;
  const bots = (directory.bots ?? []).filter((b) => b.visibility === "org" || member.bot_ids?.includes(b.id));
  const row = (label: string, value: ReactNode) => (
    <div className="flex flex-wrap gap-x-3 gap-y-1 py-1">
      <dt className="w-32 shrink-0 text-[var(--muted-ink)]">{label}</dt>
      <dd className="min-w-0 flex-1">{value}</dd>
    </div>
  );
  return (
    <dl className="border-t border-[var(--border)] pt-2 text-sm" data-testid="access-inspector">
      {row(th ? "ระดับบัญชีหลัก" : "Base role", <RoleChips keys={[member.base_role]} roles={directory.roles} th={th} />)}
      {row(th ? "ตำแหน่งที่มอบหมาย" : "Assigned job roles", member.roles.length ? <RoleChips keys={member.roles} roles={directory.roles} th={th} /> : "-")}
      {row(th ? "สาขาที่มอบหมาย" : "Assigned branches", member.branches?.length ? member.branches.map(branchName).join(", ") : th ? "ไม่ได้ระบุสาขา" : "No branches listed")}
      {directory.bots && row(th ? "บอทที่ใช้ได้" : "Bots", bots.length ? bots.map((b) => b.name).join(", ") : th ? "ยังไม่มี" : "None")}
      {member.mfa_mode && row("MFA", th ? "ต้องใช้ TOTP" : "TOTP required")}
      {member.must_change_password && row(th ? "รหัสผ่าน" : "Password", th ? "รอเปลี่ยนรหัสผ่านครั้งแรก" : "Waiting for first change")}
      {member.last_sign_in_at && row(th ? "เข้าใช้ล่าสุด" : "Last sign-in", new Date(member.last_sign_in_at).toLocaleString(th ? "th-TH" : "en-GB"))}
    </dl>
  );
}

function MemberCard({ member, directory, canManage, isOwner, lastOwner, th, catalog }: {
  catalog?: RoleCatalog | null; member: Member; directory: AccountsDirectory; canManage: boolean; isOwner: boolean; lastOwner: boolean; th: boolean;
}) {
  const qc = useQueryClient();
  const editTrigger = useRef<HTMLButtonElement>(null);
  const [panel, setPanel] = useState<"inspect" | "edit" | "custom" | "reset" | "status" | null>(null);
  const [credential, setCredential] = useState<Credential | null>(null);
  const name = displayName(member.name, th);
  const done = () => void qc.invalidateQueries({ queryKey: accountsQueryRoot });
  const status = useMutation({ mutationFn: () => setAccountStatus(member.id, !member.active), onSuccess: () => { setPanel(null); done(); } });
  const reset = useMutation({
    mutationFn: (mode: CredentialMode) => resetAccountPassword(member.id, mode),
    onSuccess: (reply) => { setCredential(reply); done(); },
  });
  const branchName = (code: string) => directory.branches?.find((b) => b.code === code)?.name ?? code;
  // Only the owner may change another owner, admin or IT seat; the server checks again.
  const botCount = new Set([...(member.bot_ids ?? []), ...(directory.bots ?? []).filter(bot => bot.visibility === "org").map(bot => bot.id)]).size;
  const editable = canManage && (isOwner || !governs(member));
  const open = (next: typeof panel) => setPanel((p) => (p === next ? null : next));
  const closeEditor = (reason: "cancel" | "saved") => {
    setPanel(null);
    if (reason === "cancel") editTrigger.current?.focus();
  };
  const error = status.error ?? reset.error;
  const ids = member.custom_role_ids ?? member.custom_roles?.map(role => typeof role === "string" ? role : role.id) ?? [];
  const choices = catalog?.items.filter(role => canManageRole(catalog, role)) ?? [];

  return (
    <li className={`cl-card min-w-0 space-y-2 ${member.active ? "" : "opacity-90"}`}>
      <div className="flex flex-wrap items-start justify-between gap-2">
        <button type="button" className="min-h-11 min-w-0 flex-1 rounded-lg text-left" aria-label={th ? `ดูสิทธิ์ของ ${name}` : `Inspect ${name}`} aria-expanded={panel === "inspect"} onClick={() => open("inspect")}>
          <strong className="block break-words">{name}</strong>
          {member.email && <span className="block break-all text-sm text-[var(--muted-ink)]">{member.email}</span>}
        </button>
        <span className={`cl-badge border ${member.active ? "border-[var(--ok)] text-[var(--ok)]" : "border-[var(--danger)] text-[var(--danger)]"}`}>
          {member.active ? <CheckCircle2 size={14} aria-hidden /> : <Ban size={14} aria-hidden />}
          {member.active ? (th ? "ใช้งานอยู่" : "Active") : th ? "ระงับแล้ว" : "Suspended"}
        </span>
      </div>
      <div className="flex flex-wrap items-center gap-1 text-sm">
        <RoleChips keys={[...new Set([member.base_role, ...member.roles])]} roles={directory.roles} th={th} />
        {catalog?.items.filter(role => ids.includes(role.id)).map(role => (
          <span className="cl-badge max-w-full break-words" key={role.id}>{th ? role.name_th : role.name_en}</span>
        ))}
        {member.branches?.map((code) => <span key={code} className="cl-badge">{branchName(code)}</span>)}
        {member.site_codes?.map(code => <span key={`site-${code}`} className="cl-badge">{code}</span>)}
        {(member.bot_ids || botCount > 0) && <span className="cl-badge"><Bot size={14} aria-hidden />{th ? `เข้าถึง ${botCount} บอท` : `${botCount} bots`}</span>}
        {member.must_change_password && <span className="cl-badge border border-[var(--warn)] text-[var(--warn)]">{th ? "รอตั้งรหัสผ่าน" : "Password pending"}</span>}
      </div>
      {editable && (
        <div className="flex flex-wrap gap-2">
          <button ref={editTrigger} type="button" className="cl-btn min-h-11" aria-label={`${th ? "แก้สิทธิ์/ตำแหน่ง" : "Edit roles"} ${name}`} aria-expanded={panel === "edit"} onClick={() => open("edit")}>
            <Pencil size={16} aria-hidden />{th ? "แก้สิทธิ์/ตำแหน่ง" : "Edit roles"}
          </button>
          {choices.length > 0 && (
            <button type="button" className="cl-btn min-h-11" data-testid={`assign-roles-${member.id}`}
              aria-expanded={panel === "custom"} onClick={() => open("custom")}>
              <ShieldCheck size={16} aria-hidden />{th ? "มอบหมายบทบาท" : "Assign roles"}
            </button>
          )}
          <button type="button" className="cl-btn min-h-11" aria-label={`${th ? "รีเซ็ตรหัส" : "Reset password"} ${name}`} aria-expanded={panel === "reset"} onClick={() => open("reset")}>
            <KeyRound size={16} aria-hidden />{th ? "รีเซ็ตรหัส" : "Reset password"}
          </button>
          <button
            type="button"
            className="cl-btn min-h-11"
            aria-label={`${member.active ? (th ? "ระงับบัญชี" : "Suspend") : th ? "เปิดใช้งานบัญชี" : "Reactivate"} ${name}`}
            disabled={member.active && lastOwner}
            title={member.active && lastOwner ? (th ? "ต้องมีเจ้าของที่ใช้งานอยู่อย่างน้อย 1 คน" : "At least one active owner must remain") : undefined}
            onClick={() => open("status")}
          >
            {member.active ? <Ban size={16} aria-hidden /> : <CheckCircle2 size={16} aria-hidden />}
            {member.active ? (th ? "ระงับบัญชี" : "Suspend") : th ? "เปิดใช้งานบัญชี" : "Reactivate"}
          </button>
        </div>
      )}
      {error && <p className="cl-auth-alert" role="alert">{error.message}</p>}
      {editable && panel === "status" && (
        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-[var(--warn)] p-2" role="group">
          <span className="min-w-0 flex-1">
            {member.active
              ? th ? "ระงับแล้วจะออกจากระบบทุกอุปกรณ์ทันที" : "Suspending signs this person out everywhere."
              : th ? "เปิดให้บัญชีนี้เข้าใช้งานได้อีกครั้ง" : "This person can sign in again."}
          </span>
          <button type="button" className="cl-btn cl-btn-primary min-h-11" disabled={status.isPending} onClick={() => status.mutate()}>
            {member.active ? (th ? "ยืนยันระงับบัญชี" : "Confirm suspend") : th ? "ยืนยันเปิดใช้งาน" : "Confirm reactivate"}
          </button>
          <button type="button" className="cl-btn min-h-11" onClick={() => setPanel(null)}>{th ? "ยกเลิก" : "Cancel"}</button>
        </div>
      )}
      {editable && panel === "reset" && (credential ? (
        <Suspense fallback={loading(th)}><CredentialCard email={member.email ?? ""} credential={credential} th={th} /></Suspense>
      ) : (
        <div className="flex flex-wrap gap-2" role="group" aria-label={th ? "วิธีรีเซ็ตรหัสผ่าน" : "Reset method"}>
          <button type="button" className="cl-btn min-h-11" disabled={reset.isPending} onClick={() => reset.mutate("temp_password")}>{th ? "รหัสผ่านชั่วคราว 1 ครั้ง" : "One-time password"}</button>
          <button type="button" className="cl-btn min-h-11" disabled={reset.isPending} onClick={() => reset.mutate("invite_link")}>{th ? "Invite Link 24 ชม." : "Invite link (24 h)"}</button>
        </div>
      ))}
      {panel === "custom" && editable && choices.length > 0 && (
        <Suspense fallback={loading(th)}>
          <RoleAssignment memberId={member.id} choices={choices} ids={ids} th={th} onDone={() => setPanel(null)} />
        </Suspense>
      )}
      {editable && panel === "edit" && <RoleEditor member={member} directory={directory} isOwner={isOwner} th={th} onDone={closeEditor} />}
      {panel === "inspect" && <Inspector member={member} directory={directory} th={th} />}
    </li>
  );
}

function MembersTab({ directory, canManage, isOwner, th, catalog }: { catalog?: RoleCatalog | null; directory: AccountsDirectory; canManage: boolean; isOwner: boolean; th: boolean }) {
  const [term, setTerm] = useState("");
  const activeOwners = directory.members.filter((m) => m.active && isOwnerSeat(m)).length;
  const needle = term.trim().toLowerCase();
  const shown = needle
    ? directory.members.filter((m) => {
      const labels = directory.roles.filter((r) => m.roles.includes(r.key) || r.key === m.base_role).flatMap((r) => [r.th, r.en]);
      return [displayName(m.name, th), m.email ?? "", ...labels].some((v) => v.toLowerCase().includes(needle));
    })
    : directory.members;
  return (
    <div className="space-y-3">
      <label className="relative block">
        <Search size={16} aria-hidden className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-[var(--muted-ink)]" />
        <input type="search" className="cl-input min-h-11 w-full text-base" style={{ paddingInlineStart: 36 }} aria-label={th ? "ค้นหาสมาชิก" : "Search members"} placeholder={th ? "ค้นหาชื่อ อีเมล หรือตำแหน่ง" : "Search name, email or role"} value={term} onChange={(e) => setTerm(e.target.value)} />
      </label>
      <h2 className="text-base font-semibold" aria-live="polite">
        {needle
          ? th ? `พบสมาชิก ${shown.length} จากทั้งหมด ${directory.members.length} คน` : `Workspace members (${shown.length} of ${directory.members.length})`
          : th ? `สมาชิกบริษัท ${directory.members.length} คน` : `Workspace members (${directory.members.length})`}
      </h2>
      {shown.length === 0 && <p className="text-[var(--muted-ink)]">{th ? "ไม่พบสมาชิกที่ตรงกับคำค้น" : "No member matches"}</p>}
      <ul className="grid gap-3 lg:grid-cols-2">
        {shown.map((m) => (
          <MemberCard key={m.id} member={m} catalog={catalog} directory={directory} canManage={canManage} isOwner={isOwner} lastOwner={isOwnerSeat(m) && activeOwners <= 1} th={th} />
        ))}
      </ul>
    </div>
  );
}

export function AccessPage() {
  const { session, ready } = useAuthSession();
  const { locale } = useI18n();
  const th = locale === "th";
  const panelId = useId();
  const [tab, setTab] = useState<Tab>("members");
  const [diagram, setDiagram] = useState(false);
  const [creating, setCreating] = useState(false);
  const query = useQuery({
    queryKey: [...accountsQueryRoot, session?.org_id, session?.user_id, session?.session_id],
    queryFn: loadAccounts,
    enabled: ready,
    refetchOnWindowFocus: true,
  });
  const directory = query.data;
  const self = directory?.members.find((member) => member.id === session?.user_id);
  const isOwner = directory?.is_owner ?? session?.role === "owner";
  const isItAdmin = Boolean(directory?.is_it_admin) || Boolean(self?.roles.includes("technology_ops") || session?.roles?.includes("technology_ops") || session?.role === "technology_ops");
  const canManage = Boolean(directory && !directory.legacy && (isOwner || (!isItAdmin && directory.can_create_accounts)));
  const canCreate = Boolean(directory && !directory.legacy && (directory.can_create_accounts ?? isOwner));
  const catalog = useQuery({
    queryKey: [...accountsQueryRoot, "custom-roles", session?.org_id, session?.user_id, session?.session_id],
    queryFn: loadCustomRoles,
    enabled: ready && canCreate,
    retry: false,
  });
  const available = canCreate ? catalog.data : null;
  const assignable = available?.items.filter(role => canManageRole(available, role));
  const assignableBots = (directory?.bots ?? []).filter((b) => b.visibility !== "private");
  const tagKey = isOwner ? "owner" : isItAdmin ? "technology_ops" : self?.base_role === "admin" || self?.roles.includes("admin") ? "admin" : (self?.base_role ?? "");
  const tagLabel = directory?.roles.find((r) => r.key === tagKey);
  const tabs: [Tab, string, ReactNode][] = [
    ["members", th ? "บัญชีผู้ใช้" : "Accounts", <Users key="i" size={16} aria-hidden />],
    ["bots", th ? "สิทธิ์เข้าถึงบอท" : "Bot access", <Bot key="i" size={16} aria-hidden />],
    ...(isOwner && !directory?.legacy ? [["it", th ? "ควบคุมสิทธิ์ IT" : "IT controls", <ShieldCheck key="i" size={16} aria-hidden />] as [Tab, string, ReactNode]] : []),
  ];
  if (available) tabs.push(["custom", th ? "บทบาทกำหนดเอง" : "Custom Roles", <ShieldCheck key="i" size={16} aria-hidden />]);

  return (
    <section aria-labelledby="acl-title" className="min-w-0 space-y-4">
      <header className="flex flex-wrap items-end justify-between gap-3">
        <div className="min-w-0">
          <h1 className="cl-page-title" id="acl-title" data-testid="page-title">{th ? "บัญชีและสิทธิ์" : "Accounts & Access"}</h1>
          <p className="cl-page-sub">{session?.org_name}</p>
        </div>
        {canCreate && (
          <button type="button" className="cl-btn cl-btn-primary min-h-11" aria-label={th ? "สร้างบัญชีใหม่" : "Create account"} onClick={() => setCreating(true)}>
            <UserPlus size={18} aria-hidden />{th ? "สร้างบัญชีใหม่" : "Create account"}
          </button>
        )}
      </header>
      {query.isError ? (
        <div className="cl-card cl-row" role="alert">
          {th ? "โหลดรายชื่อไม่ได้" : "Could not load the member list"}
          <button className="cl-btn min-h-11" onClick={() => void query.refetch()}>{th ? "ลองอีกครั้ง" : "Retry"}</button>
        </div>
      ) : query.isPending ? (
        <p role="status">{th ? "กำลังโหลดรายชื่อ…" : "Loading members…"}</p>
      ) : !directory ? (
        <div className="cl-card space-y-2">
          <strong>{th ? "บัญชีของคุณ" : "Your account"}</strong>
          <p>{displayName(undefined, th)}</p>
          <p>{th ? "คุณไม่มีสิทธิ์ดูรายชื่อสมาชิกของพื้นที่ทำงานนี้" : "You do not have permission to view this workspace’s member directory."}</p>
        </div>
      ) : (
        <>
          <div className="cl-card space-y-3">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
              <span className="min-w-0 break-words text-lg font-bold">{displayName(self?.name, th)}</span>
              {(tagLabel || roleTag(tagKey, th)) && (
                <span className={`rounded-lg border-2 px-3 py-1 text-base font-bold tracking-wide ${roleTone(tagKey)}`} data-testid="role-tag">
                  {roleTag(tagKey, th, tagLabel?.[locale])}
                </span>
              )}
            </div>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <Kpi id="kpi-active" label={th ? "สมาชิกที่ใช้งานอยู่" : "Active members"} value={directory.members.filter((m) => m.active).length} tone="text-[var(--ok)]" icon={<Users size={14} aria-hidden />} />
              <Kpi id="kpi-restricted" label={th ? "บอทที่จำกัดสิทธิ์" : "Restricted bots"} value={(directory.bots ?? []).filter((b) => b.visibility !== "org").length} tone="text-[var(--ink-strong)]" icon={<Bot size={14} aria-hidden />} />
              <Kpi id="kpi-pending" label={th ? "รอตั้งรหัสผ่าน/รับคำเชิญ" : "Pending password / invite"} value={directory.members.filter((m) => m.must_change_password).length} tone="text-[var(--warn)]" icon={<KeyRound size={14} aria-hidden />} />
            </div>
          </div>
          <div role="tablist" aria-label={th ? "หมวดสิทธิ์" : "Access sections"} className="flex gap-1 overflow-x-auto border-b border-[var(--border)]">
            {tabs.map(([key, label, icon]) => (
              <button
                key={key}
                type="button"
                role="tab"
                aria-selected={tab === key}
                aria-controls={panelId}
                className={`flex min-h-11 shrink-0 items-center gap-1.5 border-b-2 px-3 font-medium ${tab === key ? "border-[var(--ring)] text-[var(--ink-strong)]" : "border-transparent text-[var(--muted-ink)]"}`}
                onClick={() => setTab(key)}
              >
                {icon}{label}
              </button>
            ))}
          </div>
          {canCreate && catalog.isError && <button type="button" className="cl-btn min-h-11" onClick={() => void catalog.refetch()}>
            {th ? "โหลดบทบาทกำหนดเองอีกครั้ง" : "Retry loading custom roles"}
          </button>}
          <div role="tabpanel" id={panelId} className="min-w-0">
            <Suspense fallback={loading(th)}>
              {(tab === "members" || (tab === "custom" && !available)) && <MembersTab catalog={available} directory={directory} canManage={canManage} isOwner={isOwner} th={th} />}
              {tab === "bots" && (
                <div className="space-y-4">
                  <BotAccessMatrix bots={directory.bots ?? []} roles={directory.roles} members={directory.members} canEdit={canManage} th={th} />
                  <section className="cl-card space-y-3">
                    {assignableBots.length > 0 && (
                      <p className="text-sm text-[var(--muted-ink)]">
                        {th
                          ? "สีแดงหมายถึงบอทที่ตั้งค่าให้ใช้ได้ทั้งบริษัท บอทที่จำกัดสิทธิ์แสดงจำนวนรายการให้สิทธิ์ หนึ่งบทบาทนับเป็นหนึ่งรายการ เช่นเดียวกับการให้สิทธิ์รายบุคคล จึงสรุปจำนวนผู้ที่ใช้งานได้จริงจากยอดนี้ไม่ได้"
                          : "Red marks workspace-wide bots. Restricted bots show configured grants. One role counts as one entry, as does each direct grant. These counts do not show how many people can actually use a bot."}
                      </p>
                    )}
                    <button type="button" className="flex min-h-11 w-full items-center justify-between gap-2 font-semibold" aria-expanded={diagram} onClick={() => setDiagram((v) => !v)}>
                      {th ? "แผนภาพสิทธิ์ (Diagram)" : "Access diagram"}
                      <ChevronDown size={18} aria-hidden className={diagram ? "rotate-180" : ""} />
                    </button>
                    {diagram && (
                      <AccessDiagram
                        key={`${session?.org_id}/${session?.user_id}/${session?.session_id}`}
                        roles={directory.roles}
                        members={directory.members}
                        self={self ? directory.members.indexOf(self) : -1}
                        th={th}
                      />
                    )}
                  </section>
                </div>
              )}
              {tab === "it" && isOwner && <ItGovernancePanel th={th} />}
              {tab === "custom" && available && <CustomRolesPanel catalog={available} bots={assignableBots} th={th} />}
            </Suspense>
          </div>
          {creating && canCreate && (
            <Suspense fallback={null}>
              <CreateAccountModal customRoles={assignable} roles={directory.roles} branches={directory.branches ?? []} bots={canManage ? assignableBots : []} isOwner={isOwner} th={th} onClose={() => setCreating(false)} />
            </Suspense>
          )}
        </>
      )}
    </section>
  );
}
