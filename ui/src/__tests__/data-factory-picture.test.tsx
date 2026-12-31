import { readFileSync } from "node:fs";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AuthContext, type SessionInfo } from "../components/AuthGate";
import { ToastProvider } from "../components/ToastProvider";
import DataFactoryPanel from "../components/ai/DataFactoryPanel";
import DataFactoryPipelinePicture, { CAPTION, STORES } from "../components/ai/DataFactoryPipelinePicture";
import type { PipelineRun } from "../components/ai/dataFactoryClient";
import { neutralAiSource, neutralAiText } from "../lib/aiNames";
import { I18nProvider } from "../lib/i18n";
import { OUTPUTS, PILL_H, SOURCES, STACK_HEIGHT, STAGES, formatCount, liveFlows, pictureLayout, reachedStage, stackedLayout, type Box, type Layout } from "../components/ai/pipelinePicture";

// Wire identifiers the server still uses (an MCP client key, a benchmark track, a source mapping that hides the vendor).
const WIRE = ['"claude-desktop"', '"gemini_4_carbon"', '"Claude.ai / general"'];
const VENDOR = /claude|gemini|codex|chat\s*gpt|openai|anthropic|antigravity|copilot/i;
const FILES = [
  "components/ai/DataFactoryAdvisorTab.tsx",
  "components/ai/DataFactoryGraphView.tsx",
  "components/ai/DataFactoryPanel.tsx",
  "components/ai/DataFactoryPipelinePicture.tsx",
  "components/ai/DataFactoryPipelineTab.tsx",
  "components/ai/DataFactoryRolesTab.tsx",
  "components/ai/PipelinePictureScene.tsx",
  "components/ai/dataFactoryClient.ts",
  "components/ai/dataFactoryGraphModel.ts",
  "components/ai/pipelinePicture.ts",
  "lib/dataFactory.ts",
  "routes/workspace/DataFactoryPage.tsx",
];

describe("Data Factory names no AI tool", () => {
  it("has no AI tool or vendor name in any Data Factory UI file", () => {
    for (const file of FILES) {
      let text = readFileSync(new URL(`../${file}`, import.meta.url), "utf8");
      for (const token of WIRE) text = text.replaceAll(token, "");
      const hits = text.split("\n").flatMap((line, i) => (VENDOR.test(line) ? [`${file}:${i + 1}: ${line.trim()}`] : []));
      expect(hits).toEqual([]);
    }
  });

  it("draws the company's stores, not chats, and says it all in plain words", () => {
    for (const { th, en } of [...SOURCES, ...STAGES, ...OUTPUTS]) {
      expect(`${th} ${en}`).not.toMatch(/chat|แชท|สนทนา/i);
      expect(`${th} ${en}`).not.toMatch(VENDOR);
    }
    expect(CAPTION.th).not.toMatch(/[A-Za-z]/);
  });

  it("shows a neutral name for an AI tool the server names, and leaves other words alone", () => {
    expect(neutralAiText("Claude Code or Codex")).toBe("AI assistant");
    expect(neutralAiText("Claude.ai / general")).toBe("AI assistant / general");
    expect(neutralAiText("GitHub Copilot, gemini_4_carbon")).toBe("AI assistant");
    expect(neutralAiText("ใช้ Claude Code หรือ Codex")).toBe("ใช้ ผู้ช่วย AI");
    expect(neutralAiText("coworker notes, Gemma 4 E2B")).toBe("coworker notes, Gemma 4 E2B");
    expect(neutralAiSource("claude-code", "Claude Code", true)).toBe("ผู้ช่วย AI 1");
    expect(neutralAiSource("gemini", "Gemini CLI", false)).toBe("AI assistant 3");
    expect(neutralAiSource("notes", "notes", false)).toBe("notes");
  });
});

const session = (permissions: string[]): SessionInfo => ({ authenticated: true, email: "staff@example.com", role: "member", roles: ["staff"], permissions });

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
const REPLIES: Record<string, unknown> = {
  "/api/v2/workspace/drive": { items: [], total: 1234 },
  "/api/v2/ops/hr": { items: [{}, {}, {}], has_more: false },
  "/api/v2/finance/invoices": { items: [], total: 0 },
  "/api/v2/ai/data-factory/graph/stats": {
    stats: { total_nodes: 40, total_edges: 90, nodes_by_kind: { chunk: 321, file: 5, dataset: 2 } },
    pipeline_running: false,
    active_task_ids: [],
    confirmed_roots: ["/docs"],
  },
};

// What a machine that logged AI tools sends: every name the first tab must never show.
const agent = (source: string, label: string) => ({ source, label, sessions: 4, messages: 120, color: "#888" });
const OVERVIEW = {
  updated_at: "",
  platform: "darwin",
  store_dir: "/store",
  sessions: 12,
  messages: 340,
  pairs: 7,
  train_pairs: 5,
  brief_pairs: 2,
  sources_count: 3,
  media_count: 0,
  agents: [agent("claude-code", "Claude Code"), agent("gemini", "Gemini CLI"), agent("codex", "Codex"), agent("chatgpt", "ChatGPT")],
  recent: [{ source: "claude-code", label: "Claude Code", session: "s1", color: "#888", mtime: 0, snippet: "ask Anthropic or OpenAI" }],
  profile: { asked: 1, thai: 1, steer: 0, brief: 0, review: 0, summary: 0, ocr: 0, ocr_pairs: 0, ocr_test: 0 },
  recommendations: [
    { id: "r1", title: "Train like Claude Code", what: "ChatGPT and Gemini history", have: 1, target: 2, status: "prep", status_label: "prep", model: "gemini_4_carbon", next_step: "GitHub Copilot, Antigravity" },
  ],
  excluded: [],
  mcp_clients: [{ name: "Claude Desktop", key: "claude-desktop", installed: true, configured: false }],
  train_ready: true,
  briefs_ready: false,
};

async function render(permissions: string[], ui: ReactNode = <DataFactoryPipelinePicture th pairs={7} onOpenTab={() => {}} />) {
  const fetched: string[] = [];
  // The scene's daylight reads the clock from the page address; pin noon.
  vi.stubGlobal("window", { location: { search: "?clock=12:00" } });
  vi.stubGlobal("fetch", async (url: string) => {
    fetched.push(url);
    return url in REPLIES ? json(REPLIES[url]) : new Response("{}", { status: 404 });
  });
  // A server render never fetches, so an error from the prefetch must stand instead of reading as "fetching again".
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, retryOnMount: false } } });
  const access = (await import("../lib/access")).buildAccess(session(permissions));
  // Read what the page would read, through its own readers, into the cache the server render then shows.
  await Promise.all(
    SOURCES.filter(({ id }) => STORES[id].read && STORES[id].route && access.canPath(STORES[id].route!)).map(({ id }) =>
      client.prefetchQuery({ queryKey: ["data-factory-picture", id], queryFn: STORES[id].read! }),
    ),
  );
  await client.prefetchQuery({
    queryKey: ["ai", "data-factory", "graph", "stats"],
    queryFn: async () => REPLIES["/api/v2/ai/data-factory/graph/stats"],
  });
  client.setQueryData(["ai", "status"], { data_factory_enabled: true });
  client.setQueryData(["ai", "data-factory", "overview"], OVERVIEW);
  const root = createRootRoute({
    component: () => (
      <QueryClientProvider client={client}>
        <AuthContext.Provider value={{ status: "authenticated", ready: true, session: session(permissions), signOut: async () => {}, landing: false, clearLanding: () => {} }}>
          <I18nProvider>
            <ToastProvider>{ui}</ToastProvider>
          </I18nProvider>
        </AuthContext.Provider>
      </QueryClientProvider>
    ),
  });
  const router = createRouter({ routeTree: root, history: createMemoryHistory({ initialEntries: ["/"] }) });
  await router.load();
  const html = renderToStaticMarkup(<RouterProvider router={router} />);
  const pill = (id: string) => html.match(new RegExp(`<button[^>]*data-node="${id}"[^>]*>(.*?)</button>`))?.[0] ?? "";
  const figure = (id: string) => pill(id).match(/data-figure="([^"]*)"/)?.[1] ?? null;
  return { html, pill, figure, fetched };
}

// Demo-only: the demo carries #1016, where the HR directory (/hr) needs hr:edit or hr:approve, not hr:access alone.
const HR_STAFF = ["drive:access", "hr:access", "hr:edit", "finance:access"];

describe("Data Factory picture counts", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("keeps the HR store locked and uncounted for hr:access alone (#1016 directory rule)", async () => {
    const { html, pill, figure, fetched } = await render(["drive:access", "hr:access", "finance:access"], <DataFactoryPanel />);
    expect(pill("hr")).toContain("is-locked");
    expect(figure("hr")).toBeNull();
    expect(fetched).not.toContain("/api/v2/ops/hr");
    expect(html.slice(html.indexOf('data-testid="df-store-tiles"'))).toContain("3 / 9");
  });

  it("shows each store's server count, 0 as 0, and locks a store the user may not read with no count", async () => {
    const { html, pill, figure, fetched } = await render(HR_STAFF);
    expect(html).toContain('data-mode="list"');
    expect(figure("documents")).toBe("1,234");
    expect(figure("hr")).toBe("3");
    expect(figure("finance")).toBe("0");
    expect(figure("imports")).toBe("7");
    expect(figure("passages")).toBe("321");
    expect(figure("map")).toBe("40 · 90");
    expect(figure("pairs")).toBe("7");
    // No access: locked, no count, never asked for.
    for (const id of ["purchasing", "stores", "knowledge", "scans"]) {
      expect(pill(id), id).toContain("is-locked");
      expect(figure(id), id).toBeNull();
    }
    expect(fetched).not.toContain("/api/v2/finance/purchases");
    // Medical records: locked behind the patient-data gate, never counted or read.
    expect(pill("records")).toContain("is-locked");
    expect(figure("records")).toBeNull();
    expect(html).toContain("ข้อมูลผู้ป่วยอยู่หลังประตูข้อมูลผู้ป่วย");
    expect(html).toContain(CAPTION.th);
  });

  it("opens on the company's stores and numbers: no AI tool name and no chat on the first tab", async () => {
    const { html } = await render(HR_STAFF, <DataFactoryPanel />);
    const at = (testId: string) => html.indexOf(`data-testid="${testId}"`);
    expect(at("df-picture")).toBeGreaterThan(-1);
    expect(at("df-picture")).toBeLessThan(at("df-lead"));
    expect(at("df-lead")).toBeLessThan(at("df-store-tiles"));
    expect(html).toContain("หน้านี้เตรียมข้อมูลของบริษัทเอง");
    const tiles = html.slice(at("df-store-tiles"));
    expect(tiles).toContain("4 / 9");
    expect(tiles).toContain("321");
    expect(tiles).toContain("40 · 90");
    // The conversation parts wait behind their own tab.
    expect(html).toContain('data-testid="df-tab-assistant"');
    expect(html).not.toContain('data-testid="df-collect-btn"');
    const text = html.replace(/<[^>]*>/g, " ");
    expect(text).not.toMatch(VENDOR);
    expect(text).not.toMatch(/บทสนทนา|แชท/);
  });

  it("locks a store whose list the server refuses", async () => {
    const { pill, figure } = await render(["drive:access", "purchases:access"]);
    expect(figure("documents")).toBe("1,234");
    expect(pill("purchasing")).toContain("is-locked");
    expect(figure("purchasing")).toBeNull();
  });
});

describe("Data Factory picture layout", () => {
  // Widest pill per column as 16 px Thai measures it (name, count and padding); the picture's width at a 1280, 1440
  // and 1920 px window.
  const widths = { source: 232, stage: 152, output: 284 };
  const inside = (a: Box, W: number, H: number) => a.x >= 0 && a.y >= 0 && a.x + a.w <= W && a.y + a.h <= H;
  const overlaps = (a: Box, b: Box) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;

  // Every label whole, inside, apart, clear of the frame's top edge (room for the first row's roofs), and no flow line
  // through a label.
  function check(layout: Layout | null, W: number, H: number, pillH = PILL_H) {
    expect(layout).not.toBeNull();
    const boxes = Object.entries(layout!.pills);
    expect(boxes.length).toBe(SOURCES.length + STAGES.length + OUTPUTS.length);
    for (const [i, [id, a]] of boxes.entries()) {
      expect(inside(a, W, H), `${id} inside`).toBe(true);
      expect(a.y, `${id} below the roofs`).toBeGreaterThanOrEqual(40);
      expect(a.h).toBe(pillH);
      for (const [other, b] of boxes.slice(i + 1)) expect(overlaps(a, b), `${id}/${other}`).toBe(false);
    }
    for (const { id, points } of layout!.paths) {
      for (const [k, [x1, y1]] of points.slice(1).entries()) {
        const [x0, y0] = points[k];
        const seg = { x: Math.min(x0, x1), y: Math.min(y0, y1), w: Math.abs(x1 - x0) || 0.01, h: Math.abs(y1 - y0) || 0.01 };
        for (const [pid, box] of boxes) expect(overlaps(seg, box), `${id} crosses ${pid}`).toBe(false);
      }
    }
    expect(layout!.paths.some((p) => p.id === "src:records")).toBe(false);
  }

  for (const W of [892, 1052, 1132]) {
    it(`places every label whole and apart, and no flow line through a label, at ${W} px`, () => {
      check(pictureLayout(W, 560, widths), W, 560);
    });
  }

  it("stacks the picture for a phone in portrait with 44 px labels", () => {
    const layout = stackedLayout(340, { source: 190, stage: 150, output: 210 }, 44);
    check(layout, 340, STACK_HEIGHT, 44);
    expect(layout!.height).toBe(STACK_HEIGHT);
    // Stores, then steps, then outputs, top to bottom.
    const y = (id: string) => layout!.pills[id].y;
    expect(y("records")).toBeLessThan(y("ingest"));
    expect(y("graph")).toBeLessThan(y("passages"));
    expect(stackedLayout(240, { source: 190, stage: 150, output: 210 }, 44)).toBeNull();
  });

  it("gives up for a list when the labels do not fit", () => {
    expect(pictureLayout(600, 560, widths)).toBeNull();
    expect(pictureLayout(1132, 300, widths)).toBeNull();
  });
});

describe("Data Factory picture flow", () => {
  const run = (stage: PipelineRun["stage"]) => ({ id: "r1", status: "completed", stage }) as PipelineRun;

  it("keeps every line still with no run", () => {
    expect(reachedStage(null)).toBe(-1);
    expect(liveFlows(-1, { imports: true, scans: true }).size).toBe(0);
  });

  it("moves only the paths the latest run travelled", () => {
    expect([...liveFlows(reachedStage(run("discover")), { imports: true, scans: false })]).toEqual(["src:imports"]);
    const split = liveFlows(reachedStage(run("chunk_graph")), { imports: true, scans: true });
    expect([...split].sort()).toEqual(["out:passages", "src:imports", "src:scans", "stage:0", "stage:1"]);
    const done = liveFlows(reachedStage(run("done")), { imports: true, scans: false });
    expect(done.has("out:map") && done.has("stage:4")).toBe(true);
    expect(done.has("out:pairs") || done.has("out:datasets") || done.has("out:runs") || done.has("src:documents")).toBe(false);
  });

  it("writes counts short", () => {
    expect(formatCount(0)).toBe("0");
    expect(formatCount(9_999)).toBe("9,999");
    expect(formatCount(12_400)).toBe("12.4K");
    expect(formatCount(200, true)).toBe("200+");
  });
});
