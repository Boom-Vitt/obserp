import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { fetchJSON, UNAUTHORIZED_EVENT } from "../lib/api";
import { ErpAuthError, fetchErpOverview } from "../lib/erpSuiteApi";
import { fetchHospitalOverview, HospitalAuthError } from "../lib/hospitalApi";
import { streamAIChat } from "../components/ai/streamClient";
import { AuthGate, useAuthSession } from "../components/AuthGate";
import { I18nProvider } from "../lib/i18n";
import { byTestId, FakeDocument, fire, settle } from "./fakeDom";

vi.mock("../lib/theme", () => ({ useTheme: () => ({ resolvedTheme: "light", toggleTheme: () => {} }) }));

const RAW_401 = "authentication_required (HTTP 401)";

type Responder = (url: string) => Response | undefined;
const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

let doc: FakeDocument;
let win: EventTarget & Record<string, unknown>;
let createRoot: typeof import("react-dom/client").createRoot;

function stubFetch(responder: Responder) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string) => {
      const url = String(input);
      return responder(url) ?? (url === "/api/auth/signup-status" ? json(200, { open: false }) : json(404, { error: "not_found" }));
    }),
  );
}

const authenticated: Responder = (url) =>
  url === "/api/auth/session" ? json(200, { authenticated: true, email: "owner@creamledger.local" }) : undefined;

function countUnauthorizedEvents() {
  const seen = { count: 0 };
  const listener = () => seen.count++;
  win.addEventListener(UNAUTHORIZED_EVENT, listener);
  return { seen, stop: () => win.removeEventListener(UNAUTHORIZED_EVENT, listener) };
}

beforeAll(async () => {
  doc = new FakeDocument();
  win = Object.assign(new EventTarget() as EventTarget & Record<string, unknown>, {
    document: doc,
    HTMLIFrameElement: class {},
  });
  doc.defaultView = win;
  vi.stubGlobal("window", win);
  vi.stubGlobal("document", doc);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  // react-dom/client probes `window` when it loads, so import it only after the shim exists.
  ({ createRoot } = await import("react-dom/client"));
});

afterEach(() => {
  delete win.webkit;
});

afterAll(() => {
  vi.unstubAllGlobals();
});

describe("HTTP 401 emits obserp:unauthorized; HTTP 403 never does", () => {
  const cases: Array<[string, () => Promise<unknown>]> = [
    ["fetchJSON", () => fetchJSON("/api/v2/crm/clients")],
    ["fetchErpOverview", () => fetchErpOverview()],
    ["fetchHospitalOverview", () => fetchHospitalOverview()],
    ["streamAIChat", () => streamAIChat({ scope: "erp", message: "hi" }, { onEvent: () => {} })],
  ];

  for (const [name, call] of cases) {
    it(`${name}: 401 signals once, 403 stays silent`, async () => {
      const events = countUnauthorizedEvents();
      try {
        stubFetch(() => json(401, { error: "authentication_required" }));
        await expect(call()).rejects.toThrow("HTTP 401");
        expect(events.seen.count).toBe(1);

        stubFetch(() => json(403, { error: "forbidden" }));
        await expect(call()).rejects.toThrow("HTTP 403");
        expect(events.seen.count).toBe(1);
      } finally {
        events.stop();
      }
    });
  }

  it("keeps the typed auth errors for callers that render inline 403 refusals", async () => {
    stubFetch(() => json(403, { error: "forbidden" }));
    await expect(fetchErpOverview()).rejects.toBeInstanceOf(ErpAuthError);
    await expect(fetchHospitalOverview()).rejects.toBeInstanceOf(HospitalAuthError);
  });
});

// Mirrors real panels: protected queries run only once AuthGate reports a ready session.
function ProtectedPanel({ url }: { url: string }) {
  const { ready } = useAuthSession();
  const q = useQuery({ queryKey: ["protected", url], queryFn: () => fetchJSON(url), retry: false, enabled: ready });
  return (
    <div data-testid="protected-panel">
      {q.error ? <div role="alert">{q.error.message}</div> : null}
      ledger
    </div>
  );
}

async function mountGate(children: ReactNode) {
  const queryClient = new QueryClient();
  queryClient.setQueryData(["cached-ledger"], { secret: "satang" });
  const container = doc.body.appendChild(doc.createElement("div"));
  const root = createRoot(container as unknown as HTMLElement);
  await act(async () => {
    root.render(
      <QueryClientProvider client={queryClient}>
        <I18nProvider>
          <AuthGate>{children}</AuthGate>
        </I18nProvider>
      </QueryClientProvider>,
    );
  });
  // Let fetch mocks, query errors and the unauthorized event settle.
  await settle();
  return { container, queryClient, unmount: () => act(async () => root.unmount()) };
}

describe("AuthGate recovers from a mid-session 401", () => {
  it("swaps the app for a clean Sign-In screen with no raw 401 banner and no cached data", async () => {
    const keys = new Set(["obserp:pending-chat:alpha:c", "obserp.ai.turn_order:alpha", "obserp.kb.conversation_id:beta", "obserp.ai.erp_conversation_id:alpha", "theme"]);
    vi.stubGlobal("localStorage", {
      get length() { return keys.size; },
      key: (n: number) => [...keys][n],
      removeItem: (key: string) => keys.delete(key),
    });
    stubFetch((url) => authenticated(url) ?? (url === "/api/v2/crm/clients" ? json(401, { error: "authentication_required" }) : undefined));
    const { container, queryClient, unmount } = await mountGate(<ProtectedPanel url="/api/v2/crm/clients" />);

    expect(byTestId(container, "login-screen")).not.toBeNull();
    expect(byTestId(container, "protected-panel")).toBeNull();
    expect(byTestId(container, "login-error")).toBeNull();
    expect(container.textContent).not.toContain(RAW_401);
    expect(container.textContent).not.toContain("HTTP 401");
    expect(queryClient.getQueryData(["cached-ledger"])).toBeUndefined();
    expect([...keys]).toEqual(["theme"]);
    expect(byTestId(container, "mobile-connect-hint")).toBeNull();
    await unmount();
  });

  it("keeps a returning user on Sign-In after a reload even when registrations are open", async () => {
    const storage = new Map<string, string>();
    win.localStorage = { getItem: (k: string) => storage.get(k), setItem: (k: string, v: string) => storage.set(k, v) };
    try {
      stubFetch(authenticated);
      const first = await mountGate(null);
      await first.unmount();
      stubFetch((url) => url === "/api/auth/session" ? json(401, {}) : json(200, { open: true }));
      const second = await mountGate(null);
      expect(byTestId(second.container, "auth-tab-signin")?.getAttribute("aria-selected")).toBe("true");
      await second.unmount();
    } finally {
      delete win.localStorage;
    }
  });

  it("keeps the protected view closed during an outage and retries the session", async () => {
    let available = false;
    stubFetch((url) => available ? authenticated(url) : json(503, { error: "auth_unavailable" }));
    const { container, unmount } = await mountGate(<ProtectedPanel url="/ok" />);
    expect(byTestId(container, "login-screen")).toBeNull();
    expect(byTestId(container, "protected-panel")).toBeNull();
    available = true;
    await act(async () => { await new Promise((r) => setTimeout(r, 2150)); });
    expect(byTestId(container, "protected-panel")).not.toBeNull();
    await unmount();
  });

  it("resumes one retry chain after a manual retry supersedes a stalled phone probe", async () => {
    vi.useFakeTimers();
    win.webkit = { messageHandlers: { obserpNative: {} } };
    let attempts = 0;
    let stalled!: AbortSignal;
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      if (url !== "/api/auth/session") return json(404, {});
      if (++attempts === 2) {
        stalled = init.signal!;
        return new Promise<Response>((_, reject) => stalled.addEventListener("abort", () => reject(stalled.reason)));
      }
      return attempts < 4 ? json(502, { error: "main_server_unreachable" }) : authenticated(url);
    });
    const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
    const { container, unmount } = await mountGate(<div data-testid="protected-panel" />);
    try {
      await tick(2000);
      expect(attempts).toBe(2);
      await fire(byTestId(container, "mobile-connect-retry")!, "onClick");
      expect(stalled.aborted).toBe(true);
      await tick(1999);
      expect(attempts).toBe(3);
      expect(byTestId(container, "protected-panel")).toBeNull();
      await tick(1);
      expect(attempts).toBe(4);
      expect(byTestId(container, "protected-panel")).not.toBeNull();
      await tick(10000);
      expect(attempts).toBe(4);
    } finally {
      await unmount();
      vi.useRealTimers();
    }
  });

  it("lets a slow manual phone probe finish past the old timer and aborts on unmount", async () => {
    vi.useFakeTimers();
    win.webkit = { messageHandlers: { obserpNative: {} } };
    const probes: AbortSignal[] = [];
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      if (url !== "/api/auth/session") return json(404, {});
      probes.push(init.signal!);
      if (probes.length === 1) return json(503, {});
      return new Promise<Response>((_, reject) => init.signal!.addEventListener("abort", () => reject(init.signal!.reason)));
    });
    const { container, unmount } = await mountGate(null);
    try {
      await fire(byTestId(container, "mobile-connect-retry")!, "onClick");
      await act(async () => { await vi.advanceTimersByTimeAsync(3000); });
      expect(probes).toHaveLength(2);
      expect(probes[1].aborted).toBe(false);
    } finally {
      await unmount();
      vi.useRealTimers();
    }
    expect(probes[1].aborted).toBe(true);
  });

  it("keeps the session and shows the 403 refusal inline", async () => {
    stubFetch((url) => authenticated(url) ?? (url === "/api/v2/acl/roles" ? json(403, { error: "forbidden" }) : undefined));
    const { container, queryClient, unmount } = await mountGate(<ProtectedPanel url="/api/v2/acl/roles" />);

    expect(byTestId(container, "login-screen")).toBeNull();
    expect(byTestId(container, "protected-panel")).not.toBeNull();
    expect(container.textContent).toContain("forbidden (HTTP 403)");
    expect(queryClient.getQueryData(["cached-ledger"])).toEqual({ secret: "satang" });
    await unmount();
  });

  it("shows a connected chip, not connection guidance, when the server answers a signed-out phone", async () => {
    win.webkit = { messageHandlers: { obserpNative: {} } };
    stubFetch((url) => (url === "/api/auth/session" ? json(401, { error: "authentication_required" }) : undefined));
    const { container, unmount } = await mountGate(<ProtectedPanel url="/api/v2/crm/clients" />);

    expect(byTestId(container, "login-screen")).not.toBeNull();
    expect(byTestId(container, "mobile-server-chip")).not.toBeNull();
    expect(byTestId(container, "mobile-connect-hint")).toBeNull();
    expect(container.textContent).not.toContain(RAW_401);
    await unmount();
  });

  it.each([
    ["th", "ไม่สามารถเชื่อมต่อเซิร์ฟเวอร์หลัก", "เซิร์ฟเวอร์ในเครื่อง"],
    ["en", "Cannot reach the main server", "local server"],
  ])("identifies an upstream outage on mobile launch (%s)", async (locale, message, misleading) => {
    win.webkit = { messageHandlers: { obserpNative: {}, obserpScanServer: { postMessage: vi.fn() } } };
    win.localStorage = { getItem: (key: string) => key === "obserp:locale" ? locale : null };
    stubFetch((url) => url === "/api/auth/session" ? json(502, { error: "main_server_unreachable" }) : undefined);
    const { container, unmount } = await mountGate(<ProtectedPanel url="/ok" />);
    try {
      expect(container.textContent).toContain(message);
      expect(container.textContent).not.toContain(misleading);
      expect(container.textContent).not.toContain("127.0.0.1");
      expect(byTestId(container, "mobile-connect-retry")).not.toBeNull();
      expect(byTestId(container, "mobile-scan-server")).not.toBeNull();
      expect(byTestId(container, "mobile-manual-server")).not.toBeNull();
      expect(byTestId(container, "protected-panel")).toBeNull();
      expect(byTestId(container, "login-screen")).toBeNull();
    } finally {
      delete win.localStorage;
      await unmount();
    }
  });

  it("shows server-connection guidance on the phone only when the server cannot be reached", async () => {
    win.webkit = { messageHandlers: { obserpNative: {} } };
    stubFetch(() => json(503, { error: "auth_unavailable" }));
    const { container, unmount } = await mountGate(<ProtectedPanel url="/api/v2/crm/clients" />);

    expect(byTestId(container, "login-screen")).toBeNull();
    expect(byTestId(container, "mobile-connect-hint")?.textContent).toContain("127.0.0.1");
    expect(byTestId(container, "mobile-connect-retry")).not.toBeNull();
    expect(byTestId(container, "mobile-server-chip")).toBeNull();
    await unmount();
  });

  it("shows the 24-hour re-authentication note in Thai under the sign-in form", async () => {
    stubFetch((url) => (url === "/api/auth/session" ? json(401, { error: "authentication_required" }) : undefined));
    const { container, unmount } = await mountGate(<ProtectedPanel url="/api/v2/crm/clients" />);

    expect(byTestId(container, "login-screen")).not.toBeNull();
    expect(byTestId(container, "signin-session-note")?.textContent).toBe(
      "เพื่อความปลอดภัย ระบบจะให้เข้าสู่ระบบใหม่ทุก 24 ชั่วโมง",
    );
    await unmount();
  });
});
