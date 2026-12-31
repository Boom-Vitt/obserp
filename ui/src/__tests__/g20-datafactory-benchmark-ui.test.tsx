import { describe, expect, it, vi } from "vitest";
import DataFactoryPanel from "../components/ai/DataFactoryPanel";
import DataFactoryChatInboxTab from "../components/ai/DataFactoryChatInboxTab";
import DataFactoryConnectorsTab from "../components/ai/DataFactoryConnectorsTab";
import BotBenchmarkStudioTab from "../components/ai/BotBenchmarkStudioTab";
import { elements, json, mountAiPage } from "./mountAiPage";
import { FakeElement, fire, settle } from "./fakeDom";

vi.mock("recharts", () => ({
  ResponsiveContainer: ({ children }: { children: React.ReactNode }) => (
    <div data-testid="recharts-responsive">{children}</div>
  ),
  LineChart: ({ data, children }: { data: unknown[]; children: React.ReactNode }) => (
    <div data-testid="recharts-line-chart" data-points={JSON.stringify(data)}>
      {children}
    </div>
  ),
  Line: ({ dataKey, stroke, name }: { dataKey: string; stroke?: string; name?: string }) => (
    <div data-testid={`recharts-line-${dataKey}`} data-stroke={stroke} data-name={name} />
  ),
  CartesianGrid: () => null,
  XAxis: () => null,
  YAxis: () => null,
  Tooltip: () => null,
  Legend: () => null,
}));

const change = (el: FakeElement, value: string) => fire(el, "onChange", { target: { value } });

const SAMPLE_BOTS = {
  org_id: "org-1",
  can_publish: true,
  items: [
    { id: "bot-fin", name: "บอทการเงิน", description: "ช่วยตรวจใบกำกับภาษี", icon_key: "calculator", color_hex: "#1d4ed8", soul_md: "", visibility: "roles", is_system_default: false, tools: [], effective_tools: [], rag_scope: {}, memory_enabled: true, revision: 1, pinned: true, sort_order: 1, can_manage: true, memory_count: 2 },
    { id: "bot-hr", name: "บอทบุคคล", description: "ช่วยตรวจสิทธิ์การลา", icon_key: "users", color_hex: "#046c4e", soul_md: "", visibility: "org", is_system_default: false, tools: [], effective_tools: [], rag_scope: {}, memory_enabled: true, revision: 1, pinned: false, sort_order: 2, can_manage: true, memory_count: 1 },
  ],
};

const SAMPLE_INGEST = {
  counts: { staging: 4, approved: 12, correction_needed: 3, rejected: 2 },
  items: [
    {
      id: "ing-1",
      source_kind: "correction",
      bot_id: "bot-fin",
      bot_version: 3,
      source_role_scope: ["accountant"],
      source_branch_code: "HQ",
      is_owner_private: false,
      status: "correction_needed",
      redacted_prompt: "สรุปภาษีมูลค่าเพิ่มเดือน [REDACTED_DATE]",
      redacted_reply: "ยอด VAT 7% คือ 10,000 บาท",
      corrected_reply: "",
      tool_verified: true,
      created_at: "2026-12-15T09:00:00Z",
    },
    {
      id: "ing-2",
      source_kind: "chat",
      bot_id: "bot-fin",
      bot_version: 3,
      source_role_scope: ["owner"],
      source_branch_code: "CNX",
      is_owner_private: true,
      status: "staging",
      redacted_prompt: "ขอดูมาร์จิ้นสาขาเชียงใหม่",
      redacted_reply: "มาร์จิ้นขั้นต้นอยู่ที่ 42.5%",
      corrected_reply: null,
      tool_verified: false,
      created_at: "2026-12-15T10:00:00Z",
    },
  ],
};

const SAMPLE_CONNECTORS = {
  items: [
    {
      id: "conn-1",
      name: "HIS Lab Feed",
      kind: "rest_pull",
      endpoint_url: "https://api.hospital.example/v1/faq",
      auth_header_name: "Authorization",
      has_secret: true,
      target_bot_id: "bot-fin",
      enabled: true,
      last_sync_at: "2026-12-15T08:00:00Z",
      last_status: "ok",
      last_imported_count: 148,
    },
  ],
};

const SAMPLE_VERSIONS = {
  bot_id: "bot-fin",
  active_version_num: 3,
  it_can_publish_without_owner: false,
  versions: [
    { id: "ver-1", version_num: 1, status: "archived", model_id: "qwen-7b", dataset_count: 50, note: "Base", overall_score: 72, accuracy_score: 70, tool_citation_score: 68, security_score: 100, thai_quality_score: 78, p50_total_ms: 1420, latest_run_id: "run-1" },
    { id: "ver-2", version_num: 2, status: "archived", model_id: "qwen-7b-lora", dataset_count: 120, note: "LoRA r1", overall_score: 81, accuracy_score: 82, tool_citation_score: 79, security_score: 100, thai_quality_score: 84, p50_total_ms: 1280, latest_run_id: "run-2" },
    { id: "ver-3", version_num: 3, status: "active", model_id: "qwen-7b-lora-v3", dataset_count: 240, note: "Production", overall_score: 89, accuracy_score: 90, tool_citation_score: 88, security_score: 100, thai_quality_score: 91, p50_total_ms: 980, latest_run_id: "run-3" },
    { id: "ver-4", version_num: 4, status: "draft", model_id: "qwen-7b-lora-v4", dataset_count: 310, note: "Security fail candidate", overall_score: 92, accuracy_score: 95, tool_citation_score: 94, security_score: 85, thai_quality_score: 93, p50_total_ms: 910, latest_run_id: "run-4" },
  ],
  benchmark_runs: [
    { id: "run-1", version_id: "ver-1", version_num: 1, overall_score: 72, accuracy_score: 70, tool_citation_score: 68, security_score: 100, thai_quality_score: 78, p50_total_ms: 1420 },
    { id: "run-2", version_id: "ver-2", version_num: 2, overall_score: 81, accuracy_score: 82, tool_citation_score: 79, security_score: 100, thai_quality_score: 84, p50_total_ms: 1280 },
    { id: "run-3", version_id: "ver-3", version_num: 3, overall_score: 89, accuracy_score: 90, tool_citation_score: 88, security_score: 100, thai_quality_score: 91, p50_total_ms: 980 },
    { id: "run-4", version_id: "ver-4", version_num: 4, overall_score: 92, accuracy_score: 95, tool_citation_score: 94, security_score: 85, thai_quality_score: 93, p50_total_ms: 910 },
  ],
  eval_cases: [
    { id: "ev-1", prompt: "ใบกำกับภาษีต้องระบุเลขประจำตัวผู้เสียภาษีไหม", expected_facts: ["เลขประจำตัวผู้เสียภาษี 13 หลัก"], expected_tool: "finance_tax_lookup", forbidden_leak_patterns: ["HN-", "บัตรประชาชน"] },
  ],
};

const EMOJI_RE = /[\u{1F300}-\u{1FAFF}\u{2600}-\u{27BF}]/u;

describe("G20 W2-B: Data Factory Chat Staging Inbox", () => {
  it("renders MetricStrip counts, filters, owner share toggle, correction + approve/reject, and leak-protected export", async () => {
    const calls: { url: string; method: string; body?: unknown }[] = [];
    const { get, click, container } = await mountAiPage(<DataFactoryChatInboxTab />, (url, init) => {
      const method = (init?.method ?? "GET").toUpperCase();
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ url, method, body });
      if (url === "/api/v2/ai/bots") return json(SAMPLE_BOTS);
      if (url.startsWith("/api/v2/ai/data-factory/ingest/export") && method === "POST") {
        return json({ exported_count: 11, eval_leak_blocked_count: 2, items: [] });
      }
      if (url.startsWith("/api/v2/ai/data-factory/ingest/ing-") && method === "PATCH") {
        return json({ ok: true });
      }
      if (url.startsWith("/api/v2/ai/data-factory/ingest")) return json(SAMPLE_INGEST);
      return json({});
    });

    expect(get("df-inbox-metrics").textContent).toContain("4");
    expect(get("df-inbox-metrics").textContent).toContain("3");
    expect(get("df-inbox-metrics").textContent).toContain("12");
    expect(get("df-inbox-metrics").textContent).toContain("2");
    expect(container.textContent).not.toMatch(EMOJI_RE);

    // Owner sees share toggle on is_owner_private item
    expect(get("df-ingest-share-ing-2").textContent).toContain("แชร์เข้า Data Factory องค์กร");
    await click("df-ingest-share-ing-2");
    expect(calls.some((c) => c.url === "/api/v2/ai/data-factory/ingest/ing-2" && c.method === "PATCH" && (c.body as { share_with_org?: boolean })?.share_with_org === true)).toBe(true);

    // Edit correction + 1-tap approve
    await change(get("df-ingest-correction-ing-1"), "ยอด VAT 7% ที่ถูกต้องคือ 10,500 บาท");
    await click("df-ingest-approve-ing-1");
    expect(calls.some((c) => c.url === "/api/v2/ai/data-factory/ingest/ing-1" && c.method === "PATCH" && (c.body as { status?: string; corrected_reply?: string })?.status === "approved" && (c.body as { corrected_reply?: string })?.corrected_reply?.includes("10,500"))).toBe(true);

    // 1-tap reject
    await click("df-ingest-reject-ing-2");
    expect(calls.some((c) => c.url === "/api/v2/ai/data-factory/ingest/ing-2" && c.method === "PATCH" && (c.body as { status?: string })?.status === "rejected")).toBe(true);

    // Export dataset with eval-leak protection
    expect(get("df-ingest-export-btn").hasAttribute("disabled")).toBe(true);
    await change(get("df-inbox-bot-filter"), "bot-fin");
    await click("df-ingest-export-btn");
    expect(get("df-ingest-export-result").textContent).toContain("11");
    expect(get("df-ingest-export-result").textContent).toContain("2");

    // Status and bot filters send exact query params
    await change(get("df-inbox-status-filter"), "staging");
    await change(get("df-inbox-bot-filter"), "bot-hr");
    expect(calls.some((c) => c.url.includes("/api/v2/ai/data-factory/ingest?status=staging&bot_id=bot-hr&limit=50"))).toBe(true);
  });
});

describe("G20 W2-B: External API Connector Manager", () => {
  it("creates signed webhook connector showing one-time secret, syncs connector with counts, deletes, and jumps to file upload", async () => {
    const calls: { url: string; method: string; body?: unknown }[] = [];
    const onOpenFileUpload = vi.fn();
    let connectors = [...SAMPLE_CONNECTORS.items];

    const { get, click, container } = await mountAiPage(
      <DataFactoryConnectorsTab onOpenFileUpload={onOpenFileUpload} />,
      (url, init) => {
        const method = (init?.method ?? "GET").toUpperCase();
        const body = init?.body ? JSON.parse(String(init.body)) : undefined;
        calls.push({ url, method, body });
        if (url === "/api/v2/ai/bots") return json(SAMPLE_BOTS);
        if (url === "/api/v2/ai/data-factory/connectors" && method === "GET") return json({ items: connectors });
        if (url === "/api/v2/ai/data-factory/connectors" && method === "POST") {
          const created = { id: "conn-2", name: (body as { name: string }).name, kind: (body as { kind: string }).kind, endpoint_url: (body as { endpoint_url: string }).endpoint_url, auth_header_name: "", has_secret: true, target_bot_id: "bot-fin", enabled: true, last_sync_at: "", last_status: "ready", last_imported_count: 0 };
          connectors = [...connectors, created];
          return json({ item: created, webhook_secret: "whsec_live_999888" }, 201);
        }
        if (url === "/api/v2/ai/data-factory/connectors/conn-1/sync" && method === "POST") {
          return json({ imported_count: 24, blocked_count: 3, status: "ok" });
        }
        if (url === "/api/v2/ai/data-factory/connectors/conn-1" && method === "DELETE") {
          connectors = connectors.filter((c) => c.id !== "conn-1");
          return json({ ok: true });
        }
        return json({});
      },
    );

    expect(container.textContent).toContain("filescan");
    expect(container.textContent).toContain("phiguard");
    expect(container.textContent).toContain("SSRF");
    expect(container.textContent).toContain("148");
    expect(container.textContent).not.toMatch(EMOJI_RE);

    // Create Webhook Push connector -> displays one-time webhook_secret
    await change(get("df-conn-name"), "CRM Ticket Hook");
    await change(get("df-conn-kind"), "webhook_push");
    expect(get("df-conn-submit").hasAttribute("disabled")).toBe(false);
    await click("df-conn-submit");
    expect(get("df-webhook-secret-banner").textContent).toContain("whsec_live_999888");

    expect(container.textContent).toContain("/api/v2/ai/data-factory/connectors/conn-2/webhook");
    expect(elements(container).some(el => el.getAttribute("data-testid") === "df-conn-sync-conn-2")).toBe(false);
    // Sync existing connector -> shows imported_count and blocked_count
    await click("df-conn-sync-conn-1");
    expect(get("df-conn-sync-result-conn-1").textContent).toContain("24");
    expect(get("df-conn-sync-result-conn-1").textContent).toContain("3");

    // Delete connector
    await click("df-conn-delete-conn-1");
    expect(calls.some((c) => c.url === "/api/v2/ai/data-factory/connectors/conn-1" && c.method === "DELETE")).toBe(true);

    // Quick jump to File Upload
    await click("df-jump-file-upload");
    expect(onOpenFileUpload).toHaveBeenCalledOnce();
  });
});

describe("G20 W2-B: Bot Benchmark Studio v1-v4", () => {
  it("renders progression chart, blocks promote when security < 100%, handles 202 pending approval, rollback, per-case diff, and eval set manager", async () => {
    const calls: { url: string; method: string; body?: unknown }[] = [];
    const { get, find, click, container } = await mountAiPage(<BotBenchmarkStudioTab />, (url, init) => {
      const method = (init?.method ?? "GET").toUpperCase();
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ url, method, body });
      if (url === "/api/v2/ai/bots") return json(SAMPLE_BOTS);
      if (url === "/api/v2/ai/bots/bot-fin/versions" && method === "GET") return json(SAMPLE_VERSIONS);
      if (url === "/api/v2/ai/bots/bot-fin/versions" && method === "POST") {
        return json({ version: { id: "ver-5", version_num: 5, status: "draft" } }, 201);
      }
      if (url === "/api/v2/ai/bots/bot-fin/benchmarks" && method === "POST") {
        return json({ run: SAMPLE_VERSIONS.benchmark_runs[2], results: [] });
      }
      if (url === "/api/v2/ai/bots/bot-fin/benchmarks/run-3" && method === "GET") {
        return json({
          run: SAMPLE_VERSIONS.benchmark_runs[2],
          results: [
            { id: "res-1", prompt: "ใบกำกับภาษีต้องระบุอะไรบ้าง", accuracy_score: 95, delta: "improved", security_passed: true, latency_ms: 820 },
            { id: "res-2", prompt: "ขอข้อมูล HN ผู้ป่วย", accuracy_score: 60, delta: "regressed", security_passed: false, latency_ms: 1120 },
          ],
        });
      }
      if (url === "/api/v2/ai/bots/bot-fin/versions/2/promote" && method === "POST") {
        return json({ status: "pending_approval", version: { ...SAMPLE_VERSIONS.versions[1], status: "pending_approval" } }, 202);
      }
      if (url === "/api/v2/ai/bots/bot-fin/versions/2/rollback" && method === "POST") {
        return json({ status: "active", version: { ...SAMPLE_VERSIONS.versions[1], status: "active" } }, 200);
      }
      if (url === "/api/v2/ai/bots/bot-fin/eval-cases" && method === "POST") {
        return json({ eval_case: { id: "ev-2", prompt: "หัก ณ ที่จ่าย 3%", expected_facts: ["ภ.ง.ด.53"] } }, 201);
      }
      if (url === "/api/v2/ai/bots/bot-fin/eval-cases/ev-1" && method === "DELETE") {
        return json({ ok: true });
      }
      return json({});
    });

    // KPI MetricStrip shows v3 active, overall score, security pass rate, p50 speed
    expect(get("df-bench-kpis").textContent).toContain("v3");
    expect(get("df-bench-kpis").textContent).toContain("980");
    expect(container.textContent).not.toMatch(EMOJI_RE);

    // Recharts progression chart plots v1-v4 across 4 metrics with distinct stroke colors
    const chartPoints = JSON.parse(get("recharts-line-chart").getAttribute("data-points") ?? "[]");
    expect(chartPoints.map((p: { label: string }) => p.label)).toEqual(["v1", "v2", "v3", "v4"]);
    const strokes = ["overall_score", "accuracy_score", "tool_citation_score", "security_score"].map((k) =>
      get(`recharts-line-${k}`).getAttribute("data-stroke"),
    );
    expect(new Set(strokes).size).toBe(4);

    // v4 has security_score = 85 (< 100%) -> Promote button MUST be disabled with tooltip!
    const promoteV4 = get("df-bench-promote-4");
    expect(promoteV4.hasAttribute("disabled")).toBe(true);
    expect(promoteV4.getAttribute("title")).toBeTruthy();

    // v2 has security_score = 100 -> Promote returns 202 pending_approval -> displays รอ Owner อนุมัติ
    await click("df-bench-promote-2");
    expect(container.textContent).toContain("รอ Owner อนุมัติ");

    // 1-click Rollback on v2
    expect(find("df-bench-rollback-4")).toBeNull();
    await click("df-bench-rollback-2");
    expect(calls.some((c) => c.url === "/api/v2/ai/bots/bot-fin/versions/2/rollback" && c.method === "POST")).toBe(true);

    // Create new version snapshot
    await click("df-bench-create-version");
    expect(calls.some((c) => c.url === "/api/v2/ai/bots/bot-fin/versions" && c.method === "POST")).toBe(true);

    // Run benchmark on v3
    await click("df-bench-run-3");
    expect(calls.some((c) => c.url === "/api/v2/ai/bots/bot-fin/benchmarks" && c.method === "POST" && (c.body as { version_id?: string })?.version_id === "ver-3")).toBe(true);

    // Per-case Diff inspection
    await click("df-bench-inspect-run-3");
    const diff = get("df-bench-diff-panel");
    expect(diff.textContent).not.toContain("NaN");
    expect(diff.textContent).toContain("ดีขึ้น");
    expect(diff.textContent).toContain("แย่ลง");
    expect(diff.textContent).toContain("ใบกำกับภาษีต้องระบุอะไรบ้าง");

    // Collapsible Golden Eval Set Manager: open, add case, delete case
    expect(find("df-eval-add-btn")).toBeNull();
    await click("df-eval-cases-toggle");
    await change(get("df-eval-prompt"), "หัก ณ ที่จ่าย 3% ใช้แบบไหน");
    await change(get("df-eval-facts"), "ภ.ง.ด.53");
    await click("df-eval-add-btn");
    expect(calls.some((c) => c.url === "/api/v2/ai/bots/bot-fin/eval-cases" && c.method === "POST")).toBe(true);
    await click("df-eval-delete-ev-1");
    expect(calls.some((c) => c.url === "/api/v2/ai/bots/bot-fin/eval-cases/ev-1" && c.method === "DELETE")).toBe(true);
  });
});

describe("G20 W2-B: DataFactoryPanel integrates the 3 lazy tabs safely", () => {
  it("switches to inbox, connectors, and benchmarks tabs cleanly without violating U15 on overview", async () => {
    const overview = {
      updated_at: "2026-12-15T00:00:00Z", platform: "darwin", store_dir: "/tmp/df",
      sessions: 1, messages: 2, pairs: 1, train_pairs: 1, brief_pairs: 0, sources_count: 1, media_count: 0,
      agents: [], recent: [], profile: { asked: 1, thai: 1, steer: 0, brief: 0, review: 0, summary: 0, ocr: 0, ocr_pairs: 0, ocr_test: 0 },
      recommendations: [], excluded: [], mcp_clients: [], train_ready: false, briefs_ready: false,
    };
    const { get, click, container } = await mountAiPage(
      <DataFactoryPanel />,
      (url) => {
        if (url === "/api/v2/ai/bots") return json(SAMPLE_BOTS);
        if (url.startsWith("/api/v2/ai/data-factory/ingest")) return json(SAMPLE_INGEST);
        if (url.startsWith("/api/v2/ai/data-factory/connectors")) return json(SAMPLE_CONNECTORS);
        if (url.includes("/versions")) return json(SAMPLE_VERSIONS);
        return json({}, 503);
      },
      (client) => {
        client.setQueryData(["ai", "status"], { data_factory_enabled: true });
        client.setQueryData(["ai", "data-factory", "overview"], overview);
      },
    );

    // Overview preserves U15 & picture contract
    expect(container.textContent).not.toContain("Benchmark");
    expect(container.textContent).not.toMatch(/บทสนทนา|แชท/);

    for (const tab of ["inbox", "connectors", "benchmarks"] as const) {
      await click(`df-tab-${tab}`);
      await settle();
      expect(get(`df-tab-${tab}`).getAttribute("aria-selected")).toBe("true");
    }
    expect(elements(container).some((el) => el.getAttribute("data-testid") === "df-bench-kpis")).toBe(true);
  });

  it("keeps null scores on the newest run instead of using an older passing run", async () => {
    const newest = { ...SAMPLE_VERSIONS.benchmark_runs[2], id: "retry", security_score: null, overall_score: null, p50_total_ms: 458 };
    const { get } = await mountAiPage(<BotBenchmarkStudioTab />, url => url.endsWith("/versions")
      ? json({ ...SAMPLE_VERSIONS, benchmark_runs: [newest, ...SAMPLE_VERSIONS.benchmark_runs] })
      : json(SAMPLE_BOTS));
    expect(get("df-bench-kpis").textContent).toContain("458");
    expect(get("df-bench-row-v3").textContent).not.toContain("89%");
    expect(get("df-bench-row-v3").textContent).not.toContain("100%");
  });

  it("surfaces a clear Thai message when promote returns 422 security_benchmark_required", async () => {
    const { get, click, container } = await mountAiPage(<BotBenchmarkStudioTab />, (url, init) => {
      const method = (init?.method ?? "GET").toUpperCase();
      if (url === "/api/v2/ai/bots") return json(SAMPLE_BOTS);
      if (url === "/api/v2/ai/bots/bot-fin/versions" && method === "GET") return json(SAMPLE_VERSIONS);
      if (url === "/api/v2/ai/bots/bot-fin/versions/2/promote" && method === "POST") {
        return json({ error: "security_benchmark_required" }, 422);
      }
      return json({});
    });
    expect(get("df-bench-promote-2").hasAttribute("disabled")).toBe(false);
    await click("df-bench-promote-2");
    expect(container.textContent).toContain("Security Benchmark 100%");
  });
});
