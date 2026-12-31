import { afterEach, describe, expect, it, vi } from "vitest";
import { branchEndpoint, branchTree, readContext, selectBranch, type BranchDirectory } from "../lib/branches";
import { lockWorkspace, setWorkspace, SCOPE_CHANGED, workspaceFetch } from "../lib/workspaceFetch";

const org = "72ba11ae-d54c-41a0-86fd-49abe1b49f07";

afterEach(() => { setWorkspace(); vi.unstubAllGlobals(); });

describe("operating site precondition", () => {
  it.each([["DGH1", "DGH1"], [null, "*"], [undefined, null]] as const)("sends only confirmed site %s", async (site, expected) => {
    const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(new Response("{}"));
    vi.stubGlobal("fetch", fetch);
    setWorkspace(site === undefined ? undefined : { orgId: org, site });
    await workspaceFetch("/api/v2/finance/invoices", { method: "POST", headers: { "Content-Type": "application/json" } });
    const headers = new Headers(fetch.mock.calls[0][1]?.headers);
    expect(headers.get("X-Obserp-Operating-Site")).toBe(expected);
    expect(headers.get("X-Obserp-Operating-Org")).toBe(site === undefined ? null : org);
    expect(headers.get("Content-Type")).toBe("application/json");
  });
  it("fences a branch switch by the rendered organization and leaves discovery available", async () => {
    const fetch = vi.fn<typeof globalThis.fetch>().mockImplementation(async () => Response.json({}));
    vi.stubGlobal("fetch", fetch);
    await selectBranch(org, "A");
    await readContext(branchEndpoint);
    await readContext("/api/auth/session");
    const headers = fetch.mock.calls.map(([, init]) => new Headers(init?.headers));
    expect(headers.map(h => h.get("X-Obserp-Operating-Org"))).toEqual([org, null, null]);
    expect(headers.map(h => h.get("X-Obserp-Operating-Site"))).toEqual([null, null, null]);
  });

  it("discards an in-flight reply when the organization changes with the same site", async () => {
    let finish!: (response: Response) => void;
    const fetch = vi.fn<typeof globalThis.fetch>(() => new Promise(resolve => { finish = resolve; }));
    vi.stubGlobal("fetch", fetch);
    setWorkspace({ orgId: org, site: "A" });
    const before = workspaceFetch("/api/v2/workspace/notes");
    setWorkspace({ orgId: "4f476127-eba6-40f1-b389-089ef7295948", site: "A" });
    finish(Response.json({ items: [] }));
    await expect(before).rejects.toThrow("changed");
    expect(new Headers(fetch.mock.calls[0][1]?.headers).get("X-Obserp-Operating-Org")).toBe(org);
  });

  it.each(["identity_changed", "operating_site_changed"])("signals %s without replaying the write", async error => {
    const events = new EventTarget();
    const refresh = vi.fn();
    events.addEventListener(SCOPE_CHANGED, refresh);
    vi.stubGlobal("window", events);
    const fetch = vi.fn().mockResolvedValue(Response.json({ error }, { status: 409 }));
    vi.stubGlobal("fetch", fetch);
    setWorkspace({ orgId: org, site: "A" });
    await workspaceFetch("/api/v2/erp/requisitions", { method: "POST" });
    expect(refresh).toHaveBeenCalledOnce();
    expect(fetch).toHaveBeenCalledOnce();
  });
  it("waits for an existing write and refuses new writes during a switch", async () => {
    let finish!: (response: Response) => void;
    const fetch = vi.fn(() => new Promise<Response>(resolve => { finish = resolve; }));
    vi.stubGlobal("fetch", fetch);
    setWorkspace({ orgId: org, site: "A" });
    const before = workspaceFetch("/api/v2/erp/requisitions", { method: "POST" });
    const settled = vi.fn();
    const barrier = lockWorkspace().then(settled);
    await expect(workspaceFetch("/api/v2/erp/requisitions", { method: "POST" })).rejects.toThrow("changing");
    expect(settled).not.toHaveBeenCalled();
    finish(new Response("{}"));
    await expect(before).rejects.toThrow("changed");
    await barrier;
    expect(fetch).toHaveBeenCalledOnce();
  });
});

describe("server-disclosed hierarchy", () => {
  const directory: BranchDirectory = {
    org_id: "fixture", selected_site_code: "child", selection: "only_grant",
    branches: [{ site_code: "child", name: "East", parent_site_code: "main", selectable: true },
      { site_code: "main", name: "Head office", parent_site_code: null, selectable: false }],
  };
  it("joins child-first responses without extending the child's grant to its parent", () => {
    expect(branchTree(directory)).toEqual([{ id: "main", name: "Head office", selectable: false,
      children: [{ id: "child", name: "East", selectable: true, children: [] }] }]);
  });
  it("rejects an undisclosed parent, a cycle, and selection of a structural-only node", () => {
    expect(() => branchTree({ ...directory, branches: [directory.branches[0]] })).toThrow();
    expect(() => branchTree({ ...directory, branches: [directory.branches[0], { ...directory.branches[1], parent_site_code: "child" }] })).toThrow();
    expect(() => branchTree({ ...directory, selected_site_code: "main" })).toThrow();
  });
});
