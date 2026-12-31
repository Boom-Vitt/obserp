// Discovery stays available during reconciliation. Legacy sessions have no confirmed context.
export const SCOPE_CHANGED = "obserp:scope-changed";
interface WorkspaceContext { orgId: string; site: string | null }
let workspace: WorkspaceContext | undefined;
let generation = 0;
export const workspaceGeneration = () => generation;
let locked = false;
const writes = new Set<Promise<Response>>();

export function setWorkspace(context?: WorkspaceContext) {
  workspace = context;
  generation++;
  locked = false;
}

export async function lockWorkspace() {
  locked = true;
  await Promise.allSettled([...writes]);
}

export async function workspaceFetch(url: string, init?: RequestInit): Promise<Response> {
  if (!url.startsWith("/api/v2/")) return fetch(url, init);
  if (locked) throw new DOMException("Workspace is changing", "AbortError");
  if (!workspace) return fetch(url, init);
  const started = generation;
  const headers = new Headers(init?.headers);
  headers.set("X-Obserp-Operating-Org", workspace.orgId);
  headers.set("X-Obserp-Operating-Site", workspace.site ?? "*");
  const pending = fetch(url, { ...init, headers, cache: "no-store" });
  const write = !["GET", "HEAD"].includes((init?.method ?? "GET").toUpperCase());
  if (write) writes.add(pending);
  try {
    const response = await pending;
    if (response.status === 409 && generation === started) {
      const reason = await response.clone().json().catch(() => null);
      if (reason?.error === "identity_changed" || reason?.error === "operating_site_changed") {
        window.dispatchEvent(new Event(SCOPE_CHANGED));
      }
    }
    if (generation !== started || locked) throw new DOMException("Workspace changed", "AbortError");
    return response;
  } finally {
    if (write) writes.delete(pending);
  }
}
