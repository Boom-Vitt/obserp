import { fetchJSON } from "./api";
import { assignableRoles, withItLabel, type AccessRole } from "./access-roles";
import { workspaceFetch } from "./workspaceFetch";

const BASE = "/api/v2/workspace/accounts";

export interface AccountRole extends AccessRole {
  base_role?: string;
}

export interface AccountMember {
  id: string;
  name: string | null;
  email?: string;
  base_role: string;
  roles: string[];
  branches?: string[];
  active: boolean;
  must_change_password?: boolean;
  mfa_mode?: string;
  bot_ids?: string[];
  last_sign_in_at?: string;
}

export interface AccountBot {
  id: string;
  name: string;
  visibility: string;
  access_count: number;
}

export interface AccountsDirectory {
  org_id?: string;
  is_owner?: boolean;
  is_it_admin?: boolean;
  can_create_accounts?: boolean;
  roles: AccountRole[];
  branches?: { code: string; name: string }[];
  bots?: AccountBot[];
  members: AccountMember[];
  /** Read from the older /acl endpoint: show the directory, but no account actions. */
  legacy?: boolean;
}

export type CredentialMode = "temp_password" | "invite_link";
export type MfaMode = "enroll_first_login";

export interface Credential {
  temp_password?: string;
  invite_token?: string;
  invite_path?: string;
  invite_expires_at?: string;
}

export interface NewAccount {
  name: string;
  email: string;
  base_role: string;
  roles: string[];
  branches?: string[];
  bot_ids?: string[];
  custom_role_ids?: string[];
  credential_mode: CredentialMode;
  mfa_mode: MfaMode;
}

export const IT_POLICY_KEYS = [
  "it_can_create_bots",
  "it_can_train_bots",
  "it_can_publish_bots_without_owner",
  "it_can_manage_external_apis",
  "it_can_create_staff_accounts",
  "it_can_view_staff_chats_redacted",
] as const;
export type ItPolicy = Record<(typeof IT_POLICY_KEYS)[number], boolean>;

export interface ItAuditItem {
  id: string;
  actor_user_id: string;
  actor_name: string;
  actor_role: string;
  action: string;
  target_type: string;
  target_id: string;
  summary: string;
  created_at: string;
}

/** Every account query starts with this, so one invalidation refreshes the directory after a write. */
export const accountsQueryRoot = ["workspace", "acl"] as const;

async function read(url: string, signal: AbortSignal) {
  return workspaceFetch(url, { credentials: "same-origin", signal });
}

/** The account directory; null when this account may not see it. Falls back to /acl on a server without accounts. */
export async function loadAccounts({ signal }: { signal: AbortSignal }): Promise<AccountsDirectory | null> {
  let response = await read(BASE, signal);
  const legacy = response.status === 404 || response.status === 405;
  if (legacy) response = await read("/api/v2/workspace/acl", signal);
  if (response.status === 403) return null;
  if (!response.ok) throw new Error("Accounts unavailable");
  const body = (await response.json()) as { data?: AccountsDirectory } & AccountsDirectory;
  const data = body.data ?? body;
  if (!Array.isArray(data?.members) || !Array.isArray(data?.roles)) throw new Error("Invalid accounts reply");
  return { ...data, roles: data.roles.map(withItLabel), legacy: legacy || undefined };
}

const send = (method: string, body: unknown): RequestInit => ({ method, body: JSON.stringify(body) });
const one = (id: string) => `${BASE}/${encodeURIComponent(id)}`;

export const createAccount = (draft: NewAccount) => fetchJSON<{ member: AccountMember } & Credential>(BASE, send("POST", draft));
export const updateAccountRoles = (id: string, change: { base_role: string; roles: string[]; branches?: string[] }) =>
  fetchJSON<{ member: AccountMember }>(`${one(id)}/roles`, send("PATCH", change));
export const setAccountStatus = (id: string, active: boolean) =>
  fetchJSON<{ member: AccountMember; sessions_revoked: number }>(`${one(id)}/status`, send("PATCH", { active }));
export const resetAccountPassword = (id: string, credential_mode: CredentialMode) =>
  fetchJSON<Credential>(`${one(id)}/reset-password`, send("POST", { credential_mode }));
export const fetchItPolicy = () => fetchJSON<ItPolicy>("/api/v2/workspace/it-policy");
export const patchItPolicy = (policy: ItPolicy) => fetchJSON<ItPolicy>("/api/v2/workspace/it-policy", send("PATCH", policy));
export const fetchItAudit = () => fetchJSON<{ items: ItAuditItem[] }>("/api/v2/workspace/it-audit?limit=50");

export const changePassword = (body: { current_password?: string; new_password: string }) =>
  fetchJSON<{ ok: boolean }>("/api/auth/change-password", send("POST", body));
export const redeemInvite = (token: string, new_password: string) =>
  fetchJSON<{ ok: boolean; email: string }>("/api/auth/invite/redeem", send("POST", { token, new_password }));

/** Base-role choices: the roles other roles build on (owner, admin, member), limited to what this creator may grant. */
export function baseRoleOptions(roles: AccountRole[], isOwner: boolean) {
  const keys = new Set(roles.map((role) => role.base_role).filter(Boolean));
  return assignableRoles(keys.size ? roles.filter((role) => keys.has(role.key)) : roles, isOwner);
}

/** The account-password rules the server enforces, so the form can say which are met. */
export function passwordChecks(password: string, confirm: string) {
  return {
    length: password.length >= 10 && password.length <= 128,
    cases: /[A-Z]/.test(password) && /[a-z]/.test(password),
    digitSymbol: /\d/.test(password) && /[^A-Za-z0-9]/.test(password),
    match: password.length > 0 && password === confirm,
  };
}
