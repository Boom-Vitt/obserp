import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  ConfirmedPipelineRootsList,
  emptyPipelineRootsMessage,
  parsePipelineRoots,
  PipelineConfirmRootsPrompt,
  pipelineRootsErrorMessage,
  resolveTypedRootsAfterConfirm,
  unconfirmedPipelineRoots,
} from "../components/ai/DataFactoryPipelineTab";
import {
  confirmDataFactoryPipelineRoots,
  fetchDataFactoryGraphStats,
  removeDataFactoryPipelineRoots,
  runDataFactoryPipeline,
} from "../components/ai/dataFactoryClient";

afterEach(() => vi.unstubAllGlobals());

describe("DataFactoryPipelineTab confirmed roots validation and prompt", () => {
  it("parses deduplicated folders and refuses empty input cleanly", () => {
    expect(parsePipelineRoots("  ")).toEqual([]);
    expect(parsePipelineRoots("/tmp/a, /tmp/b, /tmp/a")).toEqual(["/tmp/a", "/tmp/b"]);
    expect(emptyPipelineRootsMessage(false)).toBe(
      "Enter a path or select at least one confirmed folder to enable indexing.",
    );
    expect(emptyPipelineRootsMessage(true)).toBe(
      "ระบุเส้นทางหรือเลือกโฟลเดอร์ที่ยืนยันแล้วอย่างน้อย 1 โฟลเดอร์ จึงจะเริ่มสร้างดัชนีได้",
    );
  });

  it("maps server roots_required errors to the exact empty-roots UI message", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async () =>
          new Response(
            JSON.stringify({
              error: "roots_required",
              message: "Specify at least one confirmed folder to index; empty roots are not allowed.",
            }),
            { status: 400 },
          ),
      ),
    );
    let caught: unknown;
    try {
      await runDataFactoryPipeline({ roots: [] });
    } catch (err) {
      caught = err;
    }
    expect(pipelineRootsErrorMessage(caught, true, "fallback")).toBe(
      "ระบุเส้นทางหรือเลือกโฟลเดอร์ที่ยืนยันแล้วอย่างน้อย 1 โฟลเดอร์ จึงจะเริ่มสร้างดัชนีได้",
    );
    expect(pipelineRootsErrorMessage(caught, false, "fallback")).toBe(
      "Enter a path or select at least one confirmed folder to enable indexing.",
    );
    expect(pipelineRootsErrorMessage(new Error("other error"), false, "fallback")).toBe("other error");
    expect(pipelineRootsErrorMessage(new Error("other error"), true, "fallback")).toMatch(/^[^A-Za-z]+$/);
  });

  it("identifies folders missing from confirmed_roots and names each in the confirmation prompt", () => {
    const missing = unconfirmedPipelineRoots(["/data/docs", "/data/notes"], ["/data/docs"]);
    expect(missing).toEqual(["/data/notes"]);

    const emptyHtml = renderToStaticMarkup(
      <PipelineConfirmRootsPrompt
        th={false}
        roots={[]}
        isPending={false}
        onConfirm={() => undefined}
        onCancel={() => undefined}
      />,
    );
    expect(emptyHtml).toBe("");

    const promptHtml = renderToStaticMarkup(
      <PipelineConfirmRootsPrompt
        th={false}
        roots={["/data/notes", "/data/specs"]}
        isPending={false}
        onConfirm={() => undefined}
        onCancel={() => undefined}
      />,
    );
    expect(promptHtml).toContain("data-testid=\"df-confirm-roots\"");
    expect(promptHtml).toContain("data-testid=\"df-confirm-roots-btn\"");
    expect(promptHtml).toContain("/data/notes");
    expect(promptHtml).toContain("/data/specs");

    expect(
      resolveTypedRootsAfterConfirm(
        "~/Docs, /Users/alice/Notes",
        ["~/Docs", "/Users/alice/Notes"],
        ["/Users/alice/Docs", "/Users/alice/Notes"],
        ["/Users/alice/Docs", "/Users/alice/Notes"],
      ),
    ).toEqual(["/Users/alice/Docs", "/Users/alice/Notes"]);

    const confirmedHtml = renderToStaticMarkup(
      <ConfirmedPipelineRootsList
        th={false}
        roots={["/Users/alice/Docs"]}
        isRemoving={false}
        onSelect={() => undefined}
        onRemove={() => undefined}
      />,
    );
    expect(confirmedHtml).toContain("data-testid=\"df-confirmed-roots-list\"");
    expect(confirmedHtml).toContain("data-testid=\"df-remove-root-btn\"");
    expect(confirmedHtml).toContain("/Users/alice/Docs");
  });

  it("sends explicit confirm payload to /pipeline/roots and roots to /pipeline/run", async () => {
    const fetchMock = vi.fn(async (url: string) => {
      if (url.endsWith("/pipeline/roots")) {
        return new Response(JSON.stringify({ confirmed_roots: ["/tmp/docs"] }), { status: 200 });
      }
      if (url.endsWith("/graph/stats")) {
        return new Response(
          JSON.stringify({
            stats: {
              db_path: "",
              db_bytes: 0,
              total_nodes: 0,
              total_edges: 0,
              vectors_indexed: 0,
              embed_mode: "hash256",
              nodes_by_kind: {},
              top_communities: [],
            },
            local_ai: { available: false, models: [], embedding_models: [] },
            pipeline_running: false,
            active_task_ids: [],
            confirmed_roots: ["/tmp/docs"],
          }),
          { status: 200 },
        );
      }
      return new Response(JSON.stringify({ started: true, running: true, stats: {} }), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchMock);

    const statsRes = await fetchDataFactoryGraphStats();
    expect(statsRes.confirmed_roots).toEqual(["/tmp/docs"]);

    const confirmRes = await confirmDataFactoryPipelineRoots(["/tmp/docs"]);
    expect(confirmRes.confirmed_roots).toEqual(["/tmp/docs"]);
    const [, confirmInit] = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    expect(JSON.parse(String(confirmInit.body))).toEqual({ roots: ["/tmp/docs"], confirm: true });

    await runDataFactoryPipeline({ roots: ["/tmp/docs"], include_disk: true });
    const [runUrl, runInit] = fetchMock.mock.calls[2] as unknown as [string, RequestInit];
    expect(runUrl).toBe("/api/v2/ai/data-factory/pipeline/run");
    expect(JSON.parse(String(runInit.body))).toEqual({ roots: ["/tmp/docs"], include_disk: true });

    await removeDataFactoryPipelineRoots(["/tmp/docs"]);
    const [removeUrl, removeInit] = fetchMock.mock.calls[3] as unknown as [string, RequestInit];
    expect(removeUrl).toBe("/api/v2/ai/data-factory/pipeline/roots");
    expect(JSON.parse(String(removeInit.body))).toEqual({ roots: ["/tmp/docs"], remove: true });
  });
});
