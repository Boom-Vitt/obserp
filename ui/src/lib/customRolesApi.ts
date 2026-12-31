import { fetchJSON, HttpError } from "./api";

const base = "/api/v2/workspace/custom-roles";

export interface RoleDraft {
  name_th: string;
  name_en: string;
  category: string;
  base_preset: string;
  allowed_tabs: string[];
  allowed_tools: string[];
  assigned_bot_ids: string[];
  erp_read_only: boolean;
  slug?: string;
}

export interface CustomRole extends RoleDraft {
  id: string;
}

export interface CustomRolePreset extends Partial<RoleDraft> {
  slug?: string;
  key?: string;
  category: string;
  label_th?: string;
  label_en?: string;
}

interface Option {
  key: string;
  label_th: string;
  label_en: string;
}

export interface RoleCatalog {
  items: CustomRole[];
  presets: CustomRolePreset[];
  available_tabs: Option[];
  available_tools: (Option & { group: string })[];
  is_owner: boolean;
  can_manage_all: boolean;
  can_manage_bot_only: boolean;
}

export async function loadCustomRoles({ signal }: { signal: AbortSignal }): Promise<RoleCatalog | null> {
  try {
    const data = await fetchJSON<RoleCatalog>(base, { signal });
    if (!Array.isArray(data?.items) || !Array.isArray(data.presets)) throw new Error("Invalid custom roles reply");
    return data;
  } catch (error) {
    if (error instanceof HttpError && [403, 404, 405].includes(error.status)) return null;
    throw error;
  }
}

export function canManageRole(catalog: RoleCatalog, role: CustomRolePreset | CustomRole) {
  return catalog.can_manage_all || (catalog.can_manage_bot_only && role.category === "bot_only" && !role.allowed_tabs?.length);
}

export function saveCustomRole(draft: RoleDraft, id?: string) {
  return fetchJSON<{ role: CustomRole }>(id ? `${base}/${encodeURIComponent(id)}` : base, {
    method: id ? "PATCH" : "POST", body: JSON.stringify(draft),
  });
}

export const deleteCustomRole = (id: string) =>
  fetchJSON<{ ok: true }>(`${base}/${encodeURIComponent(id)}`, { method: "DELETE" });

export const assignCustomRoles = (userId: string, ids: string[]) =>
  fetchJSON<{ user_id: string; custom_role_ids: string[] }>(`/api/v2/workspace/accounts/${encodeURIComponent(userId)}/custom-roles`, {
    method: "PUT", body: JSON.stringify({ custom_role_ids: ids }),
  });
