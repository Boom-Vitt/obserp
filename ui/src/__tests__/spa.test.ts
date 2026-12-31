import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  buildVirtualLedgerDataset,
  displayBaht,
  fetchJSON,
  MAX_SAFE_SATANG,
  parseNonNegativeSatangInput,
  type ModuleListResponse,
} from "../lib/api";
import { buildAccess, ROUTE_ALIASES, ROUTE_MODULES } from "../lib/access";
import { I18nProvider, ROUTES_DICTIONARY } from "../lib/i18n";
import { AuthContext } from "../components/AuthGate";
import { ToastProvider } from "../components/ToastProvider";
import { VirtualLedgerTable } from "../components/VirtualLedgerTable";
import { FinancePage } from "../routes/finance/index";
import { parseGenericChatExport, profileAndAnalyzeDataset, buildJsonlAndDataCard } from "../lib/dataFactory";
import { detectNativeMobileShell, requestNativeMediaPermissions } from "../lib/platform";
import { parseThemePreference, resolveThemePreference } from "../lib/theme";
import {
  formatAgentToolLabel,
  hubItemState,
  localAIProviderName,
  localModelLabel,
  pullHFModel,
  resolveLiveAgentStatus,
  streamAIChat,
  selectableChatModels,
  type AIModelsResponse,
} from "../components/ai/streamClient";
import { mapPointerToNormalized } from "../components/remote/remoteClient";
import { summarizeWorkerPipeline } from "../routes/commercial/index";
import { formatSatangTHB } from "../lib/money";
import { OFFICE_ZONES, officeZoneFor } from "../lib/office-world";
import { DisplayModeStore, displayStorageKey } from "../lib/display-mode";
import { canShow3d, worldPanelWidth } from "../components/AppShell";

describe("obserp Cream Ledger SPA", () => {
  it("only offers completion checkpoints for direct MLX chat", () => {
    const chat = { name: "local-chat", size: 10, capabilities: ["completion", "tools"] };
    const embed = { name: "local-embed", size: 2, capabilities: ["embedding"] };
    expect(selectableChatModels([embed, chat], true)).toEqual([chat]);
    expect(selectableChatModels([embed, chat], false)).toEqual([embed, chat]);
  });

  it("registers every domain route in Thai and English", () => {
    const keys = Object.keys(ROUTES_DICTIONARY);
    expect(keys.sort()).toEqual(Object.keys(ROUTE_MODULES).map((path) => path.slice(1)).sort());
    expect(ROUTES_DICTIONARY.remote.en).toBe("Server Control");
    expect(ROUTES_DICTIONARY["data-factory"].en).toBe("Data Factory");
    for (const key of keys) {
      const entry = ROUTES_DICTIONARY[key as keyof typeof ROUTES_DICTIONARY];
      expect(entry.th.length).toBeGreaterThan(0);
      expect(entry.en.length).toBeGreaterThan(0);
    }
  });

  it("opens the desktop on the 3D office: old 3D pages redirect home, a saved 2D choice wins", () => {
    for (const old of ["/3d", "/company-world", "/blueprint"]) expect(ROUTE_ALIASES[old]).toBe("/");
    expect(ROUTE_ALIASES["/network"]).toBe("/settings");
    expect(OFFICE_ZONES.overview.route).toBe("/");
    expect(officeZoneFor("/")).toBe("overview");
    expect(officeZoneFor("/finance?tab=1")).toBe("accounting");
    // An old 3D link is checked like the home page, never as an unknown page.
    expect(buildAccess({ role: "member", permissions: ["dashboard:access"] }).canPath("/blueprint")).toBe(true);

    expect(new DisplayModeStore("a@example.test").getSnapshot()).toMatchObject({ preferred: "3d", effective: "2d", status: "checking" });
    expect(new DisplayModeStore("a@example.test", "2d").getSnapshot()).toMatchObject({ preferred: "2d", status: "idle" });
    const store = new DisplayModeStore("a@example.test");
    const saved = new Map([[displayStorageKey("a@example.test"), "2d"]]);
    store.connect({ getItem: (k) => saved.get(k) ?? null, setItem: (k, v) => void saved.set(k, v) });
    expect(store.getSnapshot().preferred).toBe("2d");
    store.select("3d");
    expect(saved.get(displayStorageKey("a@example.test"))).toBe("3d");
    store.ready();
    expect(store.getSnapshot()).toMatchObject({ effective: "3d", status: "ready" });
    // No WebGL or a lost context drops back to 2D without changing the saved choice.
    store.fail("webgl-unavailable");
    expect(store.getSnapshot()).toMatchObject({ preferred: "3d", effective: "2d", status: "webgl-unavailable" });

    // A module panel leaves a strip of office on the left, and fits a 1024 window.
    expect(worldPanelWidth(1440)).toBe(1100);
    expect(worldPanelWidth(1280)).toBe(940);
    expect(worldPanelWidth(1024)).toBe(720);
    expect(worldPanelWidth(769)).toBe(720);

    // Mobile native shells stay 2D (chat-first); desktop > 768 with WebGL2 gets 3D, narrow desktop and no WebGL2 stay 2D.
    expect(canShow3d(true, true, 402, 402)).toBe(false);
    expect(canShow3d(true, true, 874, 402)).toBe(false); // phone turned sideways
    expect(canShow3d(true, false, 402, 402)).toBe(false);
    expect(canShow3d(true, false, 1440, 900)).toBe(true);
    expect(canShow3d(false, true, 402, 402)).toBe(false);
    // An iPad (11" 834 pt, mini 744 pt) or Android tablet shell keeps the 2D shell and its tab bar.
    expect(canShow3d(true, true, 1194, 834)).toBe(false);
    expect(canShow3d(true, true, 744, 744)).toBe(false);
    expect(formatSatangTHB(250000)).toBe("฿2,500.00");
  });

  it("formats pre-computed server Baht strings without client float math", () => {
    expect(displayBaht({ net_baht: "10400.00" }, "net_baht")).toBe("฿10,400.00");
    expect(displayBaht({}, "net_baht")).toBe("฿0.00");
  });

  it("constructs a 50,000-row virtualized ledger dataset cleanly", () => {
    const rows = buildVirtualLedgerDataset(50_000, [
      {
        id: "led-custom",
        doc_no: "JV-2026-99999",
        posted_at: "2026-11-25",
        account_code: "4100-REV",
        description: "Server verified",
        subtotal_baht: "1000.00",
        vat_baht: "70.00",
        net_baht: "1070.00",
      },
    ]);
    expect(rows.length).toBe(50_000);
    expect(rows[0].doc_no).toBe("JV-2026-99999");
    expect(rows[49_999].doc_no).toBe("JV-2026-50000");
  });

  it("parses exact non-negative integer satang inputs without floats or unsafe overflow", () => {
    expect(parseNonNegativeSatangInput("0")).toBe(0);
    expect(parseNonNegativeSatangInput(" 1000000 ")).toBe(1_000_000);
    expect(parseNonNegativeSatangInput(String(MAX_SAFE_SATANG))).toBe(MAX_SAFE_SATANG);

    for (const invalid of ["", "   ", "-1", "100.5", "1e5", "9007199254740992", "abc"]) {
      expect(parseNonNegativeSatangInput(invalid)).toBeNull();
    }
  });

  it("resolves persisted and system dark mode theme preferences cleanly", () => {
    expect(parseThemePreference(null)).toBe("system");
    expect(parseThemePreference("DARK")).toBe("dark");
    expect(parseThemePreference("light")).toBe("light");
    expect(parseThemePreference("unexpected")).toBe("system");

    expect(resolveThemePreference("system", true)).toBe("dark");
    expect(resolveThemePreference("system", false)).toBe("light");
    expect(resolveThemePreference("dark", false)).toBe("dark");
    expect(resolveThemePreference("light", true)).toBe("light");
  });

  it("parses Data Factory chat exports, computes deterministic profiles/insights, and detects mobile bridges", () => {
    const parsed = parseGenericChatExport(
      "2026-10-05 09:00 Somchai: Order confirmed\nbad-line-without-timestamp\n",
      "sales.txt",
    );
    expect(parsed.parser).toBe("chat_text");
    expect(parsed.rows.length).toBe(2);
    expect(parsed.rows[0].cleaned?.author).toBe("Somchai");
    expect(parsed.rows[1].issues?.length).toBe(1);

    const ds = {
      generated_at: "2026-11-26T10:00:00Z",
      include_pii: false,
      truncated: false,
      runs: [
        {
          id: "run-1",
          dataset: "ocr_document",
          parser: "ocr_review",
          file_sha256: "a".repeat(64),
          file_bytes: 1200,
          counts: { raw: 5, cleaned: 5, rejected: 0, duplicates: 0 },
          created_at: "2026-11-26T10:00:00Z",
        },
      ],
      fields: {
        ocr_document: [
          { field: "document_date", kind: "date", classification: "internal", pii: false, included: true },
          { field: "vendor", kind: "text", classification: "personal", pii: true, included: false },
          { field: "total_satang", kind: "satang", classification: "internal", pii: false, included: true },
        ],
      },
      rows: [
        { run: "run-1", row: 1, dataset: "ocr_document", data: { document_date: "2026-11-01", total_satang: 10000 }, modeled: { on: "2026-11-01", amount_satang: 10000, segment: "Siam" } },
        { run: "run-1", row: 2, dataset: "ocr_document", data: { document_date: "2026-11-02", total_satang: 20000 }, modeled: { on: "2026-11-02", amount_satang: 20000, segment: "Siam" } },
        { run: "run-1", row: 3, dataset: "ocr_document", data: { document_date: "2026-11-03", total_satang: 30000 }, modeled: { on: "2026-11-03", amount_satang: 30000, segment: "Siam" } },
        { run: "run-1", row: 4, dataset: "ocr_document", data: { document_date: "2026-11-04", total_satang: 5000 }, modeled: { on: "2026-11-04", amount_satang: 5000, segment: "Other" } },
        { run: "run-1", row: 5, dataset: "ocr_document", data: { document_date: "2026-11-05", total_satang: 5000 }, modeled: { on: "2026-11-05", amount_satang: 5000, segment: "Other" } },
      ],
    };
    const { profiles, insights } = profileAndAnalyzeDataset(ds);
    expect(profiles[0].rows).toBe(5);
    expect(profiles[0].fields[1].included).toBe(false);
    expect(insights.some((i) => i.kind === "segment")).toBe(true);

    const exp = buildJsonlAndDataCard(ds);
    expect(exp.jsonl.split("\n").length).toBe(5);
    expect(exp.dataCardJson).toContain('"row_count": 5');

    expect(detectNativeMobileShell({})).toBe(false);
    expect(detectNativeMobileShell({ webkit: { messageHandlers: { obserpNative: {} } } })).toBe(true);
    expect(detectNativeMobileShell({ obserpNativeAndroid: {} })).toBe(true);
  });

  it("multiplexes requestNativeMediaPermissions over obserpNative and preserves prior reply handlers", async () => {
    expect(await requestNativeMediaPermissions(["microphone"])).toBeNull();

    const priorCalls: Array<[string, unknown]> = [];
    const posted: Array<Record<string, unknown>> = [];
    const fakeWin: Record<string, unknown> = {
      __obserpNativeReply: (id: string, payload: unknown) => {
        priorCalls.push([id, payload]);
      },
      webkit: {
        messageHandlers: {
          obserpNative: {
            postMessage(msg: Record<string, unknown>) {
              posted.push(msg);
            },
          },
        },
      },
    };
    vi.stubGlobal("window", fakeWin);

    try {
      const p1 = requestNativeMediaPermissions(["microphone"], { openSettingsIfDenied: true });
      const p2 = requestNativeMediaPermissions(["camera"]);
      expect(posted).toHaveLength(2);
      expect(posted[0]).toMatchObject({
        action: "requestMediaPermissions",
        types: ["microphone"],
        openSettingsIfDenied: true,
      });
      expect(posted[1]).toMatchObject({
        action: "requestMediaPermissions",
        types: ["camera"],
        openSettingsIfDenied: false,
      });
      expect(typeof posted[0].id).toBe("string");
      expect(posted[0].id).not.toBe(posted[1].id);

      const replyFn = fakeWin.__obserpNativeReply as (id: string, payload: unknown) => void;
      replyFn("other-req", { ok: true, version: "2.2.0" });
      expect(priorCalls).toEqual([["other-req", { ok: true, version: "2.2.0" }]]);

      replyFn(String(posted[1].id), { ok: true, microphone: "not_determined", camera: "authorized" });
      replyFn(String(posted[0].id), { ok: true, microphone: "authorized", camera: "not_determined" });

      expect(await p2).toEqual({ ok: true, microphone: "not_determined", camera: "authorized" });
      expect(await p1).toEqual({ ok: true, microphone: "authorized", camera: "not_determined" });

      // Safety timeout returns null if native never answers.
      vi.useFakeTimers();
      try {
        const pTimeout = requestNativeMediaPermissions(["microphone"]);
        await vi.advanceTimersByTimeAsync(60_000);
        expect(await pTimeout).toBeNull();
      } finally {
        vi.useRealTimers();
      }
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("summarizes sales worker pipeline and formats AI agent tool labels for C-level observation", () => {
    const reps = summarizeWorkerPipeline([
      { owner_name: "Nok", stage: "proposal", value_satang: 250000 },
      { owner_name: "Nok", stage: "won", value_satang: 100000 },
      { owner_name: "Somchai", stage: "negotiation", value_satang: 900000 },
      { owner_name: "", stage: "lost", value_satang: 50000 },
    ]);
    expect(reps[0].owner).toBe("Somchai");
    expect(reps[0].openSatang).toBe(900000);
    expect(reps[1].owner).toBe("Nok");
    expect(reps[1].openCount).toBe(1);
    expect(reps[1].wonCount).toBe(1);
    expect(reps[2].owner).toBe("Unassigned");
    expect(reps[2].lostCount).toBe(1);

    expect(formatAgentToolLabel("observe_sales_team", false)).toBe("Sales Team Pipeline");
    expect(formatAgentToolLabel("save_memory", true)).toContain("ความจำ");
    expect(formatAgentToolLabel("custom_future_tool", false)).toBe("custom future tool");

    expect(resolveLiveAgentStatus([], false, false)).toBeNull();
    expect(
      resolveLiveAgentStatus(
        [{ role: "assistant", content: "", tool_events: [{ name: "observe_sales_team", status: "running" }] }],
        true,
        false,
      ),
    ).toBe("Running Sales Team Pipeline...");
    expect(
      resolveLiveAgentStatus([{ role: "assistant", content: "", thinking: "Checking AR" }], true, true),
    ).toBe("กำลังวิเคราะห์ข้อมูล...");
    expect(
      resolveLiveAgentStatus([{ role: "assistant", content: "Revenue is up 12%" }], true, false),
    ).toBe("Drafting response...");
    const empty = [{ role: "assistant" as const, content: "" }];
    expect(resolveLiveAgentStatus(empty, true, false, true)).toContain("Loading the AI model");
    expect(resolveLiveAgentStatus(empty, true, false)).toBe("Checking company data...");
    expect(resolveLiveAgentStatus([{ role: "assistant", content: "Hi" }], true, false, true)).toBe("Drafting response...");
    // D5: a turn waiting for its AI seat says where it stands, ahead of the cold-model line.
    const queued = [{ role: "assistant" as const, content: "", queue_position: 2 }];
    expect(resolveLiveAgentStatus(queued, true, true, true)).toBe("คิวที่ 2 — กำลังตอบผู้ใช้ก่อนหน้า");
    expect(resolveLiveAgentStatus(queued, true, false)).toBe("Queue position 2: answering earlier users first");
  });

  it("clamps remote screen pointer coordinates into [0, 1] across zoomed boxes", () => {
    const rect = { left: 100, top: 200, width: 400, height: 250 };
    expect(mapPointerToNormalized(300, 325, rect)).toEqual({ x: 0.5, y: 0.5 });
    expect(mapPointerToNormalized(20, 100, rect)).toEqual({ x: 0, y: 0 });
    expect(mapPointerToNormalized(900, 900, rect)).toEqual({ x: 1, y: 1 });
    expect(mapPointerToNormalized(10, 10, { left: 0, top: 0, width: 0, height: 0 })).toEqual({ x: 0.5, y: 0.5 });
  });
});

describe("Local AI model hub client", () => {
  afterEach(() => vi.unstubAllGlobals());

  const respond = (status: number, body: string, contentType = "application/json") =>
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response(body, { status, headers: { "Content-Type": contentType } })),
    );

  it("surfaces the server's own reason instead of a bare HTTP status", async () => {
    respond(403, JSON.stringify({ error: "forbidden", message: "Only owners or admins can download local AI models." }));
    await expect(pullHFModel({ catalog_id: "nomic-embed-gguf" })).rejects.toThrow(
      "Only owners or admins can download local AI models. (HTTP 403)",
    );

    respond(503, JSON.stringify({ error: "llamacpp_not_installed" }));
    await expect(fetchJSON("/api/v2/ai/runtime/start")).rejects.toThrow("llamacpp_not_installed (HTTP 503)");

    // The kernel CSRF guard answers in plain text, not JSON.
    respond(403, "cross-origin request blocked\n", "text/plain");
    await expect(fetchJSON("/api/v2/ai/models/pull")).rejects.toThrow("cross-origin request blocked (HTTP 403)");

    // HTML error pages and empty bodies fall back to status + URL, never raw markup.
    respond(502, "<html><body>Bad Gateway</body></html>", "text/html");
    await expect(fetchJSON("/api/v2/ai/models")).rejects.toThrow("HTTP 502 on /api/v2/ai/models");
    respond(500, "");
    await expect(fetchJSON("/api/v2/ai/status")).rejects.toThrow("HTTP 500 on /api/v2/ai/status");
    respond(500, "null");
    await expect(fetchJSON("/api/v2/ai/status")).rejects.toThrow("HTTP 500 on /api/v2/ai/status");
  });

  it("keeps the server's error code for callers that recover from it", async () => {
    respond(409, JSON.stringify({ error: "duplicate_document" }));
    await expect(fetchJSON("/api/v2/finance/invoices", { method: "POST" })).rejects.toMatchObject({
      status: 409,
      code: "duplicate_document",
      message: "duplicate_document (HTTP 409)",
    });
  });

  it("keeps the JSON content type when a caller adds its own headers", async () => {
    const spy = vi.fn(async (_url: string, _init?: RequestInit) => new Response("{}", { status: 200 }));
    vi.stubGlobal("fetch", spy);
    await fetchJSON("/api/v2/ai/models", { method: "POST", headers: { "X-Trace": "1" } });
    const init = spy.mock.calls[0][1] as RequestInit;
    expect(init.method).toBe("POST");
    expect(init.credentials).toBe("same-origin");
    expect(init.headers).toEqual({ "Content-Type": "application/json", "X-Trace": "1" });
  });

  it("reports why a chat stream could not start", async () => {
    respond(503, JSON.stringify({ error: "tailscale_ai_unavailable", message: "Cannot reach the desktop AI." }));
    await expect(
      streamAIChat({ scope: "erp", message: "hi" }, { onEvent: () => undefined }),
    ).rejects.toThrow("Cannot reach the desktop AI. (HTTP 503)");
  });

  // D1 F01: a stream cut before its done or error event resolved as a finished answer, blank or partial, and an
  // exception in the caller's event handler was swallowed with the event.
  it("fails a chat stream that ends without done or error, and passes on a handler's own exception", async () => {
    const line = (ev: object) => `${JSON.stringify(ev)}\n`;
    const token = line({ type: "token", delta: "ยอดขาย" });
    const run = () => streamAIChat({ scope: "erp", message: "hi" }, { onEvent: () => undefined });
    for (const cut of ["", token, `${token}{"type":"do`]) {
      respond(200, cut, "application/x-ndjson");
      await expect(run(), JSON.stringify(cut)).rejects.toThrow("chat stream ended without done or error");
    }
    for (const whole of [`${token}${line({ type: "done", saved: true })}`, `${token}${line({ type: "error", code: "x" })}`, `${token}{"type":"done"}`]) {
      respond(200, whole, "application/x-ndjson");
      await expect(run(), whole).resolves.toBeUndefined();
    }
    respond(200, `${token}${line({ type: "done" })}`, "application/x-ndjson");
    const broken = streamAIChat({ scope: "erp", message: "hi" }, { onEvent: () => { throw new Error("render failed"); } });
    await expect(broken).rejects.toThrow("render failed");
  });

  it("names the active provider and tracks each catalog item's download state", () => {
    expect(localAIProviderName("llamacpp")).toBe("llama.cpp");
    expect(localAIProviderName("mlx")).toBe("MLX");
    expect(localAIProviderName("vllm")).toBe("vLLM");
    expect(localAIProviderName(undefined)).toBe("Local AI");
    const mlx = { runtimes: { direct_mlx_only: true }, default_model: "mlx-community/Qwen3.8-27B-4bit" } as const;
    expect(localModelLabel(mlx as never)).toBe("MLX · Qwen3.8-27B-4bit");
    expect(localModelLabel({ ...mlx, default_model: "" } as never)).toBe("MLX");
    expect(localModelLabel({ default_model: "qwen3:8b" } as never)).toBe("llama.cpp / MLX");

    const job = (id: string, status: "downloading" | "verifying" | "ready" | "failed", done: number, total: number, error?: string) => ({
      id, provider: "llamacpp", role: "chat", hf_repo: "o/r", status, bytes_downloaded: done, total_bytes: total, error, updated_at: "",
    });
    const hub: Pick<AIModelsResponse, "installed" | "downloads"> = {
      installed: [{ id: "qwen3.8-27b-gguf", provider: "llamacpp", role: "chat", path: "/m/q.gguf", size_bytes: 1 }],
      downloads: [
        job("qwen3.8-27b-gguf", "ready", 1, 1),
        job("gemma4-12b-gguf", "downloading", 3_190_000_000, 7_600_000_000),
        job("nomic-embed-gguf", "downloading", 4096, -1),
        job("gemma4-e4b-gguf", "failed", 100, 200, "download stalled (no data for 2m0s); retry to resume"),
      ],
    };
    expect(hubItemState("qwen3.8-27b-mlx", { ...hub, cached_ids: ["qwen3.8-27b-mlx"] })).toEqual({ state: "installed", pct: 100 });
    expect(hubItemState("qwen3.8-27b-gguf", hub)).toEqual({ state: "installed", pct: 100 });
    expect(hubItemState("gemma4-12b-gguf", hub)).toEqual({ state: "downloading", pct: 41 });
    expect(hubItemState("nomic-embed-gguf", hub)).toEqual({ state: "downloading", pct: null });
    expect(hubItemState("gemma4-e4b-gguf", hub)).toEqual({
      state: "failed",
      pct: null,
      error: "download stalled (no data for 2m0s); retry to resume",
    });
    expect(hubItemState("gemma4-26b-a4b-gguf", hub)).toEqual({ state: "idle", pct: null });
  });

  it("shows real row count without hardcoded 50,000 in VirtualLedgerTable header", () => {
    const emptyHtml = renderToStaticMarkup(
      createElement(I18nProvider, null, createElement(VirtualLedgerTable, { entries: [] })),
    );
    expect(emptyHtml).toContain("รายการสมุดรายวัน");
    expect(emptyHtml).toContain('data-testid="virtual-ledger-count">0 แถว</span>');
    expect(emptyHtml).toContain('data-total-rows="0"');
    expect(emptyHtml).toContain("ยังไม่มีข้อมูลในหมวดนี้");
    expect(emptyHtml).not.toContain("50,000");

    const populatedHtml = renderToStaticMarkup(
      createElement(
        I18nProvider,
        null,
        createElement(VirtualLedgerTable, {
          entries: [
            {
              id: "led-1",
              doc_no: "JV-2026-00001",
              posted_at: "2026-12-01",
              account_code: "4100-REV",
              description: "IPD",
              subtotal_baht: "1000.00",
              vat_baht: "0.00",
              net_baht: "1000.00",
            },
            {
              id: "led-2",
              doc_no: "JV-2026-00002",
              posted_at: "2026-12-01",
              account_code: "1120-AR",
              description: "OPD",
              subtotal_baht: "500.00",
              vat_baht: "0.00",
              net_baht: "500.00",
            },
          ],
        }),
      ),
    );
    expect(populatedHtml).toContain("รายการสมุดรายวัน");
    expect(populatedHtml).toContain('data-testid="virtual-ledger-count">2 แถว</span>');
    expect(populatedHtml).toContain('data-total-rows="2"');
    expect(populatedHtml).not.toContain("50,000");

    const pagedHtml = renderToStaticMarkup(
      createElement(
        I18nProvider,
        null,
        createElement(VirtualLedgerTable, {
          entries: [
            {
              id: "led-1",
              doc_no: "JV-2026-00001",
              posted_at: "2026-12-01",
              account_code: "4100-REV",
              description: "IPD",
              subtotal_baht: "1000.00",
              vat_baht: "0.00",
              net_baht: "1000.00",
            },
            {
              id: "led-2",
              doc_no: "JV-2026-00002",
              posted_at: "2026-12-01",
              account_code: "1120-AR",
              description: "OPD",
              subtotal_baht: "500.00",
              vat_baht: "0.00",
              net_baht: "500.00",
            },
          ],
          total: 3482,
        }),
      ),
    );
    expect(pagedHtml).toContain('data-testid="virtual-ledger-count">แสดง 2 จาก 3,482 แถว</span>');
    expect(pagedHtml).toContain('data-total-rows="2"');
  });

  it("does not pad FinancePage ledger rows at >=100 items and shows server total when larger than loaded", () => {
    const emptyResponse: ModuleListResponse = { items: [], total: 0, has_more: false, org_id: "org-1" };
    const makeItems = (n: number) =>
      Array.from({ length: n }, (_, i) => ({
        id: `led-${i + 1}`,
        doc_no: `JV-REAL-${String(i + 1).padStart(5, "0")}`,
        posted_at: "2026-12-01",
        account_code: "4100-REV",
        description: `Real ledger row ${i + 1}`,
        subtotal_baht: "1000.00",
        vat_baht: "0.00",
        net_baht: "1000.00",
      }));
    const renderFinancePage = (ledger: ModuleListResponse) => {
      const client = new QueryClient();
      client.setQueryData(["finance", "invoices"], emptyResponse);
      client.setQueryDefaults(["finance", "ledger"], { initialData: ledger });
      return renderToStaticMarkup(
        createElement(
          QueryClientProvider,
          { client },
          createElement(
            AuthContext.Provider,
            {
              value: {
                status: "authenticated",
                ready: true,
                session: {
                  authenticated: true,
                  org_id: "org-1",
                  role: "owner",
                  permissions: ["finance:access", "finance:read", "finance:create"],
                },
                signOut: async () => undefined,
                landing: false,
                clearLanding: () => undefined,
              },
            },
            createElement(I18nProvider, null, createElement(ToastProvider, null, createElement(FinancePage))),
          ),
        ),
      );
    };

    const html0 = renderFinancePage({ items: [], total: 0, has_more: false, org_id: "org-1" });
    expect(html0).toContain('data-testid="virtual-ledger-count">0 แถว</span>');
    expect(html0).toContain('data-total-rows="0"');

    const loaded120 = makeItems(120);
    const html120 = renderFinancePage({ items: loaded120, total: 120, has_more: false, org_id: "org-1" });
    expect(html120).toContain('data-testid="virtual-ledger-count">120 แถว</span>');
    expect(html120).toContain('data-total-rows="120"');
    expect(html120).not.toContain("50,000");
    expect(html120).not.toContain("Verified Posting");

    const html3482 = renderFinancePage({ items: loaded120, total: 3482, has_more: true, org_id: "org-1" });
    expect(html3482).toContain('data-testid="virtual-ledger-count">แสดง 120 จาก 3,482 แถว</span>');
    expect(html3482).toContain('data-total-rows="120"');
    expect(html3482).not.toContain("50,000");
  });
});

it("resolves all aliases directly to registered pages", async () => {
  const { REGISTERED_ROUTE_PATHS } = await import("../router");
  expect(ROUTE_ALIASES["/workspace"]).toBe("/dashboard");
  for (const target of Object.values(ROUTE_ALIASES)) expect(REGISTERED_ROUTE_PATHS).toContain(target);
});
