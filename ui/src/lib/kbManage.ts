import { useQuery } from "@tanstack/react-query";
import { fetchJSON } from "./api";

// Item 72 W15: the caller's knowledge-base capabilities (from the role catalog, server-checked).
export interface KbManageContext {
  permissions: string[];
  departments: { id: string; name: string }[];
  // Audience choices for authors, approvers and admins: what private.kb_audience_allows checks.
  // reviewers: approvers an author may name for a confidential article.
  audience?: { departments: { id: string; name: string }[]; branches: { code: string; name: string }[]; roles: string[]; reviewers: { id: string; name: string }[] };
}

export const KB_MANAGE_API = "/api/v2/kb/manage";

export function useKbManageContext(enabled = true) {
  return useQuery({
    queryKey: ["kb", "manage", "context"],
    queryFn: () => fetchJSON<KbManageContext>(`${KB_MANAGE_API}/context`),
    enabled,
    staleTime: 60_000,
    retry: false,
  });
}

/** True when the page or menu should be offered: authors, approvers, KB admins and auditors. */
export function canOpenKbManage(ctx: KbManageContext | undefined): boolean {
  return (ctx?.permissions ?? []).some((p) => ["kb:author", "kb:publish", "kb:admin", "kb:audit"].includes(p));
}

export function saveKbDraft(title: string, body: string, tags: string[], department_id?: string) {
  return fetchJSON<Record<string, unknown>>(`${KB_MANAGE_API}/articles`, {
    method: "POST",
    body: JSON.stringify({ title: title.slice(0, 180), body, category: "operations", tags, department_id: department_id || undefined, confidentiality: "general" }),
  });
}
