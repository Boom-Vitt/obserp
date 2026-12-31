import { onlineManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import OcrWorkbenchPanel from "../components/ai/OcrWorkbenchPanel";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { setWorkspace } from "../lib/workspaceFetch";
import { ExecutiveHome, HomeAskDraft, OfficeHome } from "../routes/dashboard";
import { ErpHubPage } from "../routes/erp-hub";
import { byTestId, FakeDocument, FakeElement, type FakeNode, fire, settle } from "./fakeDom";

vi.mock("@tanstack/react-router", async (importActual) => ({
  ...await importActual<typeof import("@tanstack/react-router")>(),
  useNavigate: () => vi.fn(),
  useRouterState: ({ select }: { select: (state: { location: { pathname: string } }) => unknown }) =>
    select({ location: { pathname } }),
  useSearch: () => ({}),
  Link: ({ to, search, children, ...props }: {
    to: string; search?: Record<string, string>; children?: ReactNode;
  }) => <a href={to + (search ? "?" + new URLSearchParams(search) : "")} {...props}>{children}</a>,
}));
vi.mock("../components/ai/attachments", async (importActual) => ({
  ...await importActual<typeof import("../components/ai/attachments")>(),
  prepareAttachment: async (file: File) => ({ kind: "image", name: file.name, dataUrl: "data:image/png;base64,AAAA" }),
}));

const endpoint = {
  ocr: "/api/v2/ai/home",
  ai: "/api/v2/ai/approvals",
  invoices: "/api/v2/finance/invoices",
  expenses: "/api/v2/finance/expenses",
  requisitions: "/api/v2/erp/procurement/requisitions",
  kpis: "/api/v2/finance/overview",
};
const list = (items: object[]) => ({ items, total: items.length, has_more: false });
const home = (ocr_pending: number | null) => ({
  security: { local_only: true }, edge: { this_device: "desktop" }, engine: { ready: false }, ocr_pending,
});
const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });
const doc = new FakeDocument();
let createRoot: typeof import("react-dom/client").createRoot;
let root: ReturnType<typeof createRoot> | undefined;
let client: QueryClient;
let pathname: string;
let replies: (path: string, site: string | null, method?: string) => Response | Promise<Response>;
const request = vi.fn((path: string, init?: RequestInit) =>
  replies(path, new Headers(init?.headers).get("X-Obserp-Operating-Site"), init?.method));

const member = (...grants: string[]): SessionInfo => ({
  authenticated: true, role: "member", user_id: "me", org_id: "fixture", session_id: "test",
  permissions: ["dashboard:access", ...grants],
});
const executive = { ...member(), role: "owner" };
const reqs = { requisitions: [
  { status: "submitted", requested_by: "me" },
  { status: "submitted", requested_by: "another-user" },
] };

beforeAll(async () => {
  const win = Object.assign(new EventTarget(), { document: doc, HTMLIFrameElement: class {} });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("fetch", request);
  vi.stubGlobal("requestAnimationFrame", (callback: FrameRequestCallback) => setTimeout(() => callback(0), 0));
  vi.stubGlobal("cancelAnimationFrame", clearTimeout);
  ({ createRoot } = await import("react-dom/client"));
});

beforeEach(() => {
  request.mockClear();
  pathname = "/dashboard";
  doc.activeElement = null;
  replies = (path) => {
    switch (path) {
      case endpoint.ocr: return json(200, home(2));
      case endpoint.ai: return json(200, { items: [] });
      case endpoint.expenses: return json(200, list([{ status: "submitted" }]));
      case endpoint.invoices: return json(200, list([{ status: "overdue" }]));
      case endpoint.requisitions: return json(200, reqs);
      case endpoint.kpis: return json(200, {});
      default: return json(404, {});
    }
  };
  client = new QueryClient({ defaultOptions: { queries: { gcTime: Infinity } } });
});

afterEach(async () => {
  if (root) await act(async () => root?.unmount());
  root = undefined;
  client.clear();
  onlineManager.setOnline(true);
  setWorkspace();
});
afterAll(() => vi.unstubAllGlobals());

async function render(session: SessionInfo | null, content: ReactNode = <ExecutiveHome />) {
  root ??= createRoot(doc.body as unknown as HTMLElement);
  await act(async () => root?.render(
    <QueryClientProvider client={client}>
      <I18nProvider>
        <AuthContext.Provider value={{
          status: session ? "authenticated" : "unauthenticated", ready: Boolean(session), session,
          signOut: async () => {}, landing: false, clearLanding: () => {},
        }}>
          {content}
        </AuthContext.Provider>
      </I18nProvider>
    </QueryClientProvider>,
  ));
  await settle();
}

function firstLink(node: FakeNode | null | undefined): FakeElement | undefined {
  if (node instanceof FakeElement && node.tagName === "A") return node;
  for (const child of node?.childNodes ?? []) {
    const result = firstLink(child);
    if (result) return result;
  }
}

const work = () => byTestId(doc.body, "home-todo");
const todo = (key: string) => byTestId(doc.body, `todo-${key}`);
const workStatus = (status: string) => byTestId(doc.body, `home-todo-${status}`);
function heldResponse() {
  let release!: (response: Response) => void;
  const response = new Promise<Response>((resolve) => { release = resolve; });
  return { response, release };
}

it("distinguishes the pipeline total from the deals link for the selected branch", async () => {
  const defaults = replies;
  replies = (path, site, method) => path === endpoint.kpis ? json(200, { snapshot: { pipeline_satang: 623450 } }) : defaults(path, site, method);
  const card = () => byTestId(doc.body, "kpi-pipeline");
  await render({ ...executive, operating_site: "HQ" });
  expect(card()?.textContent).toContain("6,235");
  expect(card()?.textContent).toMatch(/รวมทั้งบริษัท|Company total/);
  expect(card()?.textContent).toMatch(/ดูดีลสาขาที่เลือก|View selected branch deals/);
  expect(card()?.getAttribute("href")).toBe("/deals");
  await render(member("finance:access", "deals:access"));
  expect(card()?.textContent).toMatch(/ยอดตามสิทธิ์|Authorized total/);
  expect(card()?.textContent).not.toMatch(/สาขาที่เลือก|selected branch/);
  await render(member("finance:access"));
  expect(card()).toBeNull();
});

const countedSources = [
  { to: "expenses", path: endpoint.expenses, key: ["module", endpoint.expenses], grant: "expenses:access", body: (n: number) => list(Array(n).fill({ status: "submitted" })) },
  { to: "requisitions", path: endpoint.requisitions, key: [endpoint.requisitions], grant: "requisitions:access", body: (n: number) => ({ requisitions: Array(n).fill({ can_approve: true }) }) },
  { to: "ai", path: endpoint.ai, key: ["ai-harness", "approvals"], grant: "assistant:access", body: (n: number) => ({ items: Array(n).fill({ status: "PENDING_APPROVAL" }) }) },
  { to: "finance", path: endpoint.invoices, key: ["finance", "invoices"], grant: "finance:access", body: (n: number) => list(Array(n).fill({ status: "overdue" })) },
  { to: "ocr", path: endpoint.ocr, key: ["ai", "home"], grant: "ocr:access", body: home },
];

describe.each([
  ["executive home", <ExecutiveHome />],
  ["office home", <OfficeHome />],
  ["ERP hub", <ErpHubPage />],
] as const)("%s queue freshness", (_surface, page) => {
  it.each(countedSources)("withholds the $to count during active and paused remount reads", async ({ to, path, key, grant, body }) => {
    const session = member(grant, "drive:access");
    const fallback = replies;
    let read = Promise.resolve(json(200, body(1)));
    replies = (url, site) => url === path ? read : fallback(url, site);
    const expectLoading = () => {
      expect(workStatus("loading")).not.toBeNull();
      expect(workStatus("empty")).toBeNull();
      expect(todo(to)).toBeNull();
      expect(todo("drive")?.getAttribute("href")).toBe("/drive");
    };

    await render(session, page);
    expect(todo(to)?.textContent).toContain("1");
    expect(workStatus("loading")).toBeNull();

    const refresh = heldResponse();
    read = refresh.response;
    await act(async () => { void client.invalidateQueries({ queryKey: key }); });
    await settle();
    expect(request.mock.calls.filter(([url]) => url === path)).toHaveLength(2);
    expectLoading();
    refresh.release(json(200, body(2)));
    await settle();
    expect(todo(to)?.textContent).toContain("2");
    expect(workStatus("loading")).toBeNull();

    await render(session, null);
    await act(async () => onlineManager.setOnline(false));
    const remount = heldResponse();
    read = remount.response;
    await client.invalidateQueries({ queryKey: key });
    await render(session, page);
    expect(request.mock.calls.filter(([url]) => url === path)).toHaveLength(2);
    expectLoading();
    await act(async () => onlineManager.setOnline(true));
    await settle();
    expect(request.mock.calls.filter(([url]) => url === path)).toHaveLength(3);
    expectLoading();
    remount.release(json(403, {}));
    await settle();
    expect(workStatus("error")).not.toBeNull();
    expect(workStatus("loading")).toBeNull();
    expect(workStatus("empty")).toBeNull();
    expect(todo(to)).toBeNull();
    expect(todo("drive")?.getAttribute("href")).toBe("/drive");
  });
});

const scan = {
  id: "receipt-1", raw_text: "ใบเสร็จ", warnings: [],
  fields: { vendor: "ร้านซื้อของ", date: "2026-12-12", totalSatang: 12550 },
};
const receiptHistory = { items: [{ id: scan.id, created_at: "2026-12-12T00:00:00Z", result: scan }] };

describe("role work on the homes", () => {
  it.each([
    ["U1 scans", member("ocr:access"), "/ocr"],
    ["U2 accounting", member("finance:access", "expenses:access"), "/finance"],
    ["U3 clerical", member("assistant:access", "drive:access"), "/reminders"],
    ["U4 supplies", member("requisitions:access", "inventory:access"), "/requisitions"],
    ["U5 ward nurse", { ...member("clinic:access", "kb:ask"), has_published_documents: true }, "/drive"],
    ["Executive decisions", executive, "/expenses"],
  ] as const)("%s has one compact entry and uses the same first action on both homes", async (_tier, session, path) => {
    await render(session);
    expect(firstLink(work())?.getAttribute("href")).toBe(path);
    await render(session, <HomeAskDraft.Provider value={{ current: "" }}><OfficeHome /></HomeAskDraft.Provider>);
    expect(byTestId(doc.body, "office-work-entry")?.tagName).toBe("SUMMARY");
    expect(firstLink(work())?.getAttribute("href")).toBe(path);
    expect(byTestId(doc.body, "exec-home")).toBeNull();
  });

  it("reuses the prioritized inbox in the hub and only links to receiving for permitted stock access", async () => {
    const buyer = member("purchases:access", "requisitions:access");
    await render(buyer, <ErpHubPage />);
    expect(firstLink(work())?.getAttribute("href")).toBe("/requisitions");
    expect(todo("erp-suite")).toBeNull();
    await render({ ...buyer, permissions: [...buyer.permissions!, "inventory:access"] }, <ErpHubPage />);
    expect(todo("erp-suite")?.getAttribute("href")).toBe("/erp-suite?tab=supply");
    expect(todo("erp-suite")?.textContent).not.toMatch(/\d/);
  });

  it("puts a delegated decision before overdue work and only badges counts for complete reads", async () => {
    const fallback = replies;
    replies = (path, site) => {
      if (path === endpoint.requisitions) return json(200, { requisitions: [
        { status: "submitted", requested_by: "another-user", can_approve: true },
        { status: "submitted", requested_by: "me", can_approve: false },
      ] });
      if (path === endpoint.invoices) return json(200, { ...list([{ status: "overdue" }]), has_more: true });
      return fallback(path, site);
    };
    await render(member("requisitions:access", "requisitions:approve", "finance:access"));
    expect(firstLink(work())?.getAttribute("href")).toBe("/requisitions");
    expect(todo("requisitions")?.textContent).toContain("1");
    expect(todo("finance")?.textContent).not.toMatch(/\d/);
  });

  it("offers a clinic shortcut only with the existing desk grant", async () => {
    const nurse = { ...member("clinic:access"), hospital: true };
    await render(nurse);
    expect(work()).toBeNull();
    await render({ ...nurse, roles: ["pos_clinic_desk"], hospital: false });
    expect(work()).toBeNull();
    await render({ ...nurse, roles: ["pos_clinic_desk"] });
    expect(firstLink(work())?.getAttribute("href")).toBe("/clinic");
    expect(todo("clinic")?.textContent).not.toMatch(/\d/);
    expect(request).not.toHaveBeenCalled();
  });

  it("shows loading for a readable source with an unanswered count", async () => {
    replies = () => new Promise<Response>(() => {});
    await render(member("ocr:access"));
    expect(request.mock.calls.map(([path]) => path)).toEqual([endpoint.ocr]);
    expect(byTestId(doc.body, "home-todo-loading")).not.toBeNull();
    expect(byTestId(doc.body, "home-todo-empty")).toBeNull();
  });

  it("reports a refused count without showing a badge, a shortcut to the refused queue, or all clear", async () => {
    replies = () => json(403, {});
    await render(member("ocr:access", "drive:access"));
    expect(byTestId(doc.body, "home-todo-error")).not.toBeNull();
    expect(todo("ocr")).toBeNull();
    expect(todo("drive")?.getAttribute("href")).toBe("/drive");
    expect(byTestId(doc.body, "home-todo-empty")).toBeNull();
  });

  it("reports a malformed OCR-only response instead of all clear", async () => {
    replies = () => json(200, null);
    await render(member("ocr:access"));
    expect(byTestId(doc.body, "home-todo-error")).not.toBeNull();
    expect(byTestId(doc.body, "home-todo-empty")).toBeNull();
    expect(todo("ocr")).toBeNull();
  });

  it("shows an empty state only after a known zero and leaves a missing count unbadged", async () => {
    replies = () => json(200, home(0));
    const session = member("ocr:access");
    await render(session);
    expect(byTestId(doc.body, "home-todo-empty")).not.toBeNull();
    replies = () => json(200, home(null));
    await act(async () => { await client.invalidateQueries(); });
    await settle();
    expect(todo("ocr")?.getAttribute("href")).toBe("/ocr");
    expect(todo("ocr")?.textContent).not.toMatch(/\d/);
    expect(byTestId(doc.body, "home-todo-empty")).toBeNull();
  });

  it("refreshes a cached zero on returning from a successful scan, without assistant access", async () => {
    const session = member("ocr:access");
    let pending = 0;
    const refresh = heldResponse();
    const fallback = replies;
    replies = (path, site, method) => {
      if (path === endpoint.ocr) return pending ? refresh.response : json(200, home(0));
      if (path === "/api/v2/ai/ocr/scan" && method === "POST") {
        pending++;
        return json(200, scan);
      }
      if (path === "/api/v2/ai/ocr/history") return json(200, pending ? receiptHistory : { items: [] });
      return fallback(path, site);
    };
    await render(session);
    expect(byTestId(doc.body, "home-todo-empty")).not.toBeNull();
    await render(session, <OcrWorkbenchPanel />);
    const input = byTestId(doc.body, "ocr-dropzone")!.firstChild as FakeElement;
    await fire(input, "onChange", { target: { files: [new File(["receipt"], "receipt.png")] } });
    expect(byTestId(doc.body, "ocr-history-row")).not.toBeNull();
    await render(session);
    expect(workStatus("loading")).not.toBeNull();
    expect(workStatus("empty")).toBeNull();
    refresh.release(json(200, home(pending)));
    await settle();
    expect(todo("ocr")?.textContent ?? "").toContain("1");
    expect(byTestId(doc.body, "home-todo-empty")).toBeNull();
  });

  it("clears the last OCR badge on returning after saving a reviewed receipt, including after a refused save", async () => {
    let pending = 1;
    let saveAllowed = false;
    const refresh = heldResponse();
    const fallback = replies;
    replies = (path, site, method) => {
      if (path === endpoint.ocr) return pending ? json(200, home(pending)) : refresh.response;
      if (path === "/api/v2/ai/ocr/history" || path === `/api/v2/ai/ocr/history?id=${scan.id}`) return json(200, receiptHistory);
      if (path === endpoint.expenses && method === "POST") {
        if (!saveAllowed) return json(403, {});
        pending--;
        return json(201, { item: { id: "expense-1", claim_no: "RC-1", receipt_replayed: false } });
      }
      return fallback(path, site);
    };
    const office = <OfficeHome />;
    const ocr = <OcrWorkbenchPanel />;
    const editReceipt = async () => {
      await render(executive, ocr);
      await fire(byTestId(doc.body, "ocr-history-row")!.firstChild as FakeElement, "onClick");
      await fire(byTestId(doc.body, "ocr-category")!, "onChange", { target: { value: "ค่าวัสดุสำนักงาน" } });
      await fire(byTestId(doc.body, "ocr-confirm-checkbox")!, "onChange", { target: { checked: true } });
    };
    await render(executive, office);
    expect(todo("ocr")?.textContent).toContain("1");
    await editReceipt();
    await fire(byTestId(doc.body, "ocr-save-expense")!, "onClick");
    expect(doc.body.textContent).toContain("บัญชีนี้ไม่มีสิทธิ์บันทึกใบเบิก");
    await render(executive, office);
    expect(todo("ocr")?.textContent).toContain("1");
    expect(request.mock.calls.filter(([path]) => path === endpoint.ocr)).toHaveLength(1);

    saveAllowed = true;
    await editReceipt();
    await fire(byTestId(doc.body, "ocr-save-expense")!, "onClick");
    expect(doc.body.textContent).toContain("RC-1");
    await render(executive, office);
    expect(workStatus("loading")).not.toBeNull();
    expect(workStatus("empty")).toBeNull();
    expect(todo("ocr")).toBeNull();
    refresh.release(json(200, home(pending)));
    await settle();
    expect(workStatus("loading")).toBeNull();
    expect(todo("ocr")).toBeNull();
  });

  it("refreshes the inbox and history after an earlier scan finishes despite a newer scan owning the form", async () => {
    const session = member("ocr:access");
    let pending = 0;
    let completeEarlier!: () => void;
    const earlier = { ...scan, id: "earlier-receipt", fields: { ...scan.fields, vendor: "ร้านแรก" } };
    const fallback = replies;
    replies = (path, site, method) => {
      if (path === endpoint.ocr) return json(200, home(pending));
      if (path === "/api/v2/ai/ocr/history") return json(200, { items: receiptHistory.items.slice(0, pending).concat(
        pending === 2 ? [{ ...receiptHistory.items[0], id: earlier.id, result: earlier }] : [],
      ) });
      if (path === "/api/v2/ai/ocr/scan" && method === "POST") {
        if (!completeEarlier) return new Promise((resolve) => {
          completeEarlier = () => {
            pending++;
            resolve(json(200, earlier));
          };
        });
        pending++;
        return json(200, scan);
      }
      return fallback(path, site);
    };
    await render(session, <OcrWorkbenchPanel />);
    const input = byTestId(doc.body, "ocr-dropzone")!.firstChild as FakeElement;
    for (const name of ["earlier.png", "later.png"]) {
      await fire(input, "onChange", { target: { files: [new File(["receipt"], name)] } });
    }
    await render(session);
    expect(todo("ocr")?.textContent).toContain("1");
    completeEarlier();
    await settle();
    expect(todo("ocr")?.textContent).toContain("2");
    await render(session, <OcrWorkbenchPanel />);
    expect(doc.body.textContent).toContain("ร้านแรก");
  });

  it("drops a removed scan from the inbox on return", async () => {
    const session = member("ocr:access");
    let pending = 1;
    const refresh = heldResponse();
    const fallback = replies;
    replies = (path, site, method) => {
      if (path === endpoint.ocr) return pending ? json(200, home(pending)) : refresh.response;
      if (path === "/api/v2/ai/ocr/history") return json(200, pending ? receiptHistory : { items: [] });
      if (path === `/api/v2/ai/ocr/history?id=${scan.id}` && method === "DELETE") {
        pending = 0;
        return json(200, { ok: true, id: scan.id });
      }
      return fallback(path, site);
    };
    await render(session);
    expect(todo("ocr")?.textContent).toContain("1");
    await render(session, <OcrWorkbenchPanel />);
    const remove = byTestId(doc.body, "ocr-history-row")!.childNodes[1] as FakeElement;
    await fire(remove, "onClick");
    expect(byTestId(doc.body, "ocr-history-row")).toBeNull();
    await render(session);
    expect(workStatus("loading")).not.toBeNull();
    expect(todo("ocr")).toBeNull();
    refresh.release(json(200, home(pending)));
    await settle();
    expect(workStatus("empty")?.textContent).toBe("ไม่มีงานค้าง");
  });

  it("reopens and focuses the compact inbox on return only once", async () => {
    const session = member("ocr:access");
    const draft = { current: "" };
    const office = <HomeAskDraft.Provider value={draft}><OfficeHome /></HomeAskDraft.Provider>;
    const details = () => byTestId(doc.body, "office-work-entry")!.parentNode as FakeElement;
    pathname = "/";
    await render(session, office);
    expect(details().hasAttribute("open")).toBe(false);
    await fire(todo("ocr")!, "onClick", { button: 0 });
    // The shell has switched from the 3D HUD to the outlet, which still holds the old page.
    pathname = "/ocr";
    await render(session, <HomeAskDraft.Provider value={draft}><ExecutiveHome /></HomeAskDraft.Provider>);
    expect(doc.activeElement).toBeNull();
    await render(session, null);
    pathname = "/";
    await render(session, office);
    expect(details().hasAttribute("open")).toBe(true);
    expect(doc.activeElement).toBe(todo("ocr"));

    await render(session, null);
    doc.activeElement = doc.body;
    await render(session, office);
    expect(details().hasAttribute("open")).toBe(false);
    expect(doc.activeElement).toBe(doc.body);
  });

  it("does not remember an inbox link opened in another tab", async () => {
    const session = member("ocr:access");
    const draft = { current: "" };
    const office = <HomeAskDraft.Provider value={draft}><OfficeHome /></HomeAskDraft.Provider>;
    await render(session, office);
    await fire(todo("ocr")!, "onClick", { button: 0, metaKey: true });
    await render(session, null);
    await render(session, office);
    const details = byTestId(doc.body, "office-work-entry")!.parentNode as FakeElement;
    expect(details.hasAttribute("open")).toBe(false);
  });

  it("hides the inbox and never probes its sources for denied and revoked sessions", async () => {
    await render(member());
    expect(work()).toBeNull();
    await render(member("ocr:access"));
    expect(todo("ocr")).not.toBeNull();
    request.mockClear();
    await render(null);
    expect(work()).toBeNull();
    expect(request).not.toHaveBeenCalled();
  });

  it("replaces a previous branch's count while the new scope loads", async () => {
    let reply!: (value: Response) => void;
    const delayed = new Promise<Response>((resolve) => { reply = resolve; });
    replies = (_path, site) => site === "A" ? json(200, home(2)) : delayed;
    const session = member("ocr:access");
    setWorkspace({ orgId: "fixture", site: "A" });
    await render({ ...session, operating_site: "A" });
    expect(todo("ocr")?.textContent).toContain("2");
    // BranchWorkspace clears the old cache and mounts a new provider after it verifies the new scope.
    client.clear();
    client = new QueryClient({ defaultOptions: { queries: { gcTime: Infinity } } });
    setWorkspace({ orgId: "fixture", site: "B" });
    await render({ ...session, operating_site: "B" });
    expect(todo("ocr")).toBeNull();
    expect(byTestId(doc.body, "home-todo-loading")).not.toBeNull();
    reply(json(200, home(5)));
    await settle();
    expect(todo("ocr")?.textContent).toContain("5");
  });
});
