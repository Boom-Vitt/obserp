import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { AuthContext } from "../components/AuthGate";
import { ToastProvider } from "../components/ToastProvider";
import { DataFactoryPipelineTab } from "../components/ai/DataFactoryPipelineTab";
import type { GraphStatsResponse } from "../components/ai/dataFactoryClient";
import { I18nProvider } from "../lib/i18n";

describe("DataFactoryPipelineTab Thai graph UI", () => {
  it("renders real Thai entities and relations without raw IDs or English plumbing jargon", () => {
    const qc = new QueryClient();
    const stats: GraphStatsResponse = {
      stats: {
        db_path: "/Users/demo/.data-factory/graph_vector.db",
        db_bytes: 3_640_000,
        total_nodes: 215,
        total_edges: 520,
        vectors_indexed: 215,
        embed_mode: "neural:mlx-community/Qwen3-Embedding-4B-4bit-DWQ",
        nodes_by_kind: { file: 128, community: 9, entity: 78 },
        last_run: {
          id: "pipe-1",
          status: "completed",
          stage: "done",
          roots: ["/Users/demo/docs"],
          total_items: 128,
          processed_items: 128,
          skipped_unchanged: 0,
          nodes_written: 215,
          edges_written: 520,
          vectors_indexed: 215,
          embed_mode: "neural:mlx-community/Qwen3-Embedding-4B-4bit-DWQ",
          duration_ms: 14500,
          started_at: "2026-12-07T00:00:00Z",
          updated_at: "2026-12-07T00:00:14Z",
        },
        top_communities: [
          { id: "community:cat:1", label: "จัดซื้อและการเงิน", node_count: 14, summary: "หมวดความรู้" },
          { id: "community:folder1", label: "data-factory-docs", node_count: 129, summary: "folder hub" },
        ],
        top_entities: [
          { id: "entity:dept:fin", label: "ฝ่ายการเงินและบัญชี", node_count: 12, summary: "หน่วยงานเจ้าของระเบียบ" },
          { id: "entity:form:fin01", label: "แบบฟอร์มใบเบิกเงินสดย่อย", node_count: 4, summary: "แบบฟอร์มปฏิบัติงาน" },
        ],
        sample_edges: [
          {
            src_id: "file:pur001",
            src_label: "HDG-PUR-001.md",
            relation: "BELONGS_TO",
            dst_id: "community:folder1",
            dst_label: "data-factory-docs",
            weight: 1.0,
          },
          {
            src_id: "file:pur001",
            src_label: "ขั้นตอนขอซื้อสินค้าและบริการ",
            relation: "อ้างอิงระเบียบ",
            dst_id: "file:fin007",
            dst_label: "อำนาจอนุมัติการเบิกจ่าย",
            weight: 1.0,
          },
          {
            src_id: "file:pur001-dup",
            src_label: "ขั้นตอนขอซื้อสินค้าและบริการ",
            relation: "อ้างอิงระเบียบ",
            dst_id: "file:fin007-dup",
            dst_label: "อำนาจอนุมัติการเบิกจ่าย",
            weight: 0.9,
          },
        ],
      },
      local_ai: {
        available: true,
        provider: "mlx",
        origin: "mlx://local",
        models: [{ name: "mlx-community/Qwen3.8-27B-4bit" }],
        default_model: "mlx-community/Qwen3.8-27B-4bit",
      },
      pipeline_running: false,
      active_task_ids: [],
    };
    qc.setQueryData(["ai", "data-factory", "graph", "stats"], stats);
    // Simulate /pipeline/status polling GraphStats without view-only top_entities/sample_edges.
    qc.setQueryData(["ai", "data-factory", "pipeline", "status"], {
      running: false,
      runs: stats.stats.last_run ? [stats.stats.last_run] : [],
      stats: { ...stats.stats, top_entities: undefined, sample_edges: undefined },
    });

    const html = renderToStaticMarkup(
      <QueryClientProvider client={qc}>
        <I18nProvider>
          <AuthContext.Provider
            value={{
              status: "authenticated",
              ready: true,
              session: { authenticated: true, role: "owner", email: "owner@demo-hospital.example" },
              signOut: async () => {},
              landing: false,
              clearLanding: () => {},
            }}
          >
            <ToastProvider>
              <DataFactoryPipelineTab />
            </ToastProvider>
          </AuthContext.Provider>
        </I18nProvider>
      </QueryClientProvider>,
    );

    expect(html).toContain("ฝ่ายการเงินและบัญชี");
    expect(html).toContain("แบบฟอร์มใบเบิกเงินสดย่อย");
    expect(html).toContain("จัดซื้อและการเงิน");
    expect(html).toContain("ขั้นตอนขอซื้อสินค้าและบริการ — อ้างอิงระเบียบ → อำนาจอนุมัติการเบิกจ่าย");
    expect(html).toContain("ดัชนีความหมายในเครื่อง");
    expect(html).toContain("ตั้งค่าขั้นสูง");
    expect(html).toContain("แผนทบทวนระเบียบจัดซื้อและงบประมาณประจำไตรมาส");

    // Duplicate sample edge must appear once cleanly.
    const matches = html.match(/ขั้นตอนขอซื้อสินค้าและบริการ — อ้างอิงระเบียบ → อำนาจอนุมัติการเบิกจ่าย/g) ?? [];
    expect(matches).toHaveLength(1);

    expect(html).not.toContain("data-factory-docs");
    expect(html).not.toContain("HDG-");
    expect(html).not.toContain("mlx-community");
    expect(html).not.toContain("SQLite WAL");
    expect(html).not.toContain("Graph-Vector");
    expect(html).not.toContain("Map-Reduce");
    expect(html).not.toContain("tok / step");
    expect(html).not.toContain("Codex");
    expect(html).not.toContain("Claude");
    expect(html).not.toContain("Token");
    expect(html).not.toContain("CONTAINS");
    expect(html).not.toContain("BELONGS_TO");
    expect(html).not.toContain("SIMILAR_TO");
    expect(html).not.toContain('data-testid="df-pipeline-advanced"');
  });
});
