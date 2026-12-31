import type { BranchNode } from "../components/OrganizationBranches";
import { HttpError, httpErrorMessage, notifyUnauthorized } from "./api";

export const branchEndpoint = "/api/v2/workspace/branches";
export interface BranchDirectory {
  org_id: string;
  selected_site_code: string | null;
  selection: "saved" | "only_grant" | "revoked" | "none";
  /** The member asked to skip the sign-in branch picker. */
  remembered?: boolean;
  branches: { site_code: string; name: string; parent_site_code: string | null; selectable: boolean; address?: string }[];
}

/** Reject an inconsistent directory instead of rendering a partial grant hierarchy. */
export function branchTree(directory: BranchDirectory): BranchNode[] {
  const nodes = new Map<string, BranchNode>();
  if (!Array.isArray(directory.branches) || !["saved", "only_grant", "revoked", "none"].includes(directory.selection)) {
    throw new Error("Invalid branch directory");
  }
  for (const site of directory.branches) {
    if (typeof site.site_code !== "string" || !/^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$/.test(site.site_code) ||
        typeof site.name !== "string" || !site.name.trim() || typeof site.selectable !== "boolean" || nodes.has(site.site_code)) {
      throw new Error("Invalid branch");
    }
    nodes.set(site.site_code, { id: site.site_code, name: site.name, selectable: site.selectable, children: [] });
  }
  const roots: BranchNode[] = [];
  for (const site of directory.branches) {
    const parent = site.parent_site_code === null ? roots : nodes.get(site.parent_site_code)?.children;
    if (!parent) throw new Error("Branch parent is missing");
    parent.push(nodes.get(site.site_code)!);
  }
  let reached = 0;
  const pending = [...roots];
  while (pending.length) {
    reached++;
    for (const child of pending.pop()!.children) pending.push(child);
  }
  if (reached !== nodes.size || (directory.selected_site_code !== null && !nodes.get(directory.selected_site_code)?.selectable)) {
    throw new Error("Invalid branch hierarchy or selection");
  }
  return roots;
}

// Context and session reads must remain available while ordinary workspace traffic is fenced.
export async function readContext<T>(url: string, init?: RequestInit): Promise<T> {
  const response = await fetch(url, { ...init, credentials: "same-origin", cache: "no-store" });
  if (!response.ok) {
    if (response.status === 401) notifyUnauthorized();
    throw new HttpError(response.status, await httpErrorMessage(response, url));
  }
  return response.json();
}

export function selectBranch(orgId: string, code: string | null, remember?: boolean) {
  return readContext<BranchDirectory>(branchEndpoint + "/current", {
    method: "PUT",
    headers: { "Content-Type": "application/json", "X-Obserp-Operating-Org": orgId },
    body: JSON.stringify(remember === undefined ? { site_code: code } : { site_code: code, remember }),
  });
}
