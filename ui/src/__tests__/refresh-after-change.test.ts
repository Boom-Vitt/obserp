import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { refreshAfterChange } from "../lib/refreshAfterChange";

// A server whose answer depends on its data version; each request answers with the version it arrived at.
function server() {
  let version = 0;
  const pending: Array<() => void> = [];
  const fetchFn = () => {
    const v = version;
    return new Promise<string>((resolve) => pending.push(() => resolve(`v${v}`)));
  };
  const land = async (order: "oldest-first" | "newest-first" = "oldest-first") => {
    const all = pending.splice(0);
    for (const r of order === "oldest-first" ? all : all.reverse()) r();
    await new Promise((r) => setTimeout(r, 0));
  };
  return { fetchFn, land, change: () => void (version += 1), calls: () => version };
}

type Step = "watch" | "land" | "land-newest-first" | "refetch" | "change" | "refresh" | "unwatch" | "rewatch";
const KEY = ["ai", "rag", "ลาพักร้อน", 1] as const;

async function run(steps: Step[], enabled = true) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 10_000 } } });
  const s = server();
  let calls = 0;
  const queryFn = () => ((calls += 1), s.fetchFn());
  let observer: { refetch: () => Promise<unknown> } | null = null;
  let stop = () => {};
  const watch = () => {
    const o = new QueryObserver(qc, { queryKey: KEY, queryFn, enabled });
    observer = o;
    stop = o.subscribe(() => {});
  };
  for (const step of steps) {
    if (step === "watch" || step === "rewatch") watch();
    if (step === "unwatch") stop();
    if (step === "land") await s.land();
    if (step === "land-newest-first") await s.land("newest-first");
    if (step === "refetch") void observer!.refetch();
    if (step === "change") s.change();
    if (step === "refresh") void refreshAfterChange(qc, ["ai", "rag"]); // it settles when the refetch lands
    await new Promise((r) => setTimeout(r, 0));
  }
  stop();
  return { data: qc.getQueryData<string>(KEY), calls, version: s.calls() };
}

describe("a refresh after a change always ends on a result from after the change", () => {
  const fresh: Array<[string, Step[], number]> = [
    ["first fetch still running (no data yet)", ["watch", "change", "refresh", "land"], 2],
    ["first fetch still running, the old answer lands last", ["watch", "change", "refresh", "land-newest-first"], 2],
    ["refetch running over older data", ["watch", "land", "refetch", "change", "refresh", "land"], 3],
    ["settled result", ["watch", "land", "change", "refresh", "land"], 2],
    ["two changes during one running fetch", ["watch", "change", "refresh", "change", "refresh", "land"], 3],
    ["change lands before the refresh is asked for", ["watch", "change", "land", "refresh", "land"], 2],
  ];
  it.each(fresh)("%s", async (_name, steps, calls) => {
    const r = await run(steps);
    expect(r.data).toBe(`v${r.version}`);
    expect(r.calls).toBe(calls);
  });

  // Inputs that must still pass: no fetch nobody asked for.
  it("fetches nothing for a disabled query (no words typed yet)", async () => {
    const r = await run(["watch", "change", "refresh"], false);
    expect(r.calls).toBe(0);
    expect(r.data).toBeUndefined();
  });

  it("leaves a query nobody watches until it is opened again, then fetches it fresh", async () => {
    expect((await run(["watch", "land", "unwatch", "change", "refresh"])).calls).toBe(1);
    const reopened = await run(["watch", "land", "unwatch", "change", "refresh", "rewatch", "land"]);
    expect(reopened.data).toBe("v1");
    expect(reopened.calls).toBe(2);
  });

  it("leaves queries outside the key alone", async () => {
    const qc = new QueryClient();
    let calls = 0;
    const other = new QueryObserver(qc, { queryKey: ["ai", "memories"], queryFn: async () => ((calls += 1), "m") });
    const stop = other.subscribe(() => {});
    await new Promise((r) => setTimeout(r, 0));
    await refreshAfterChange(qc, ["ai", "rag"]);
    expect(calls).toBe(1);
    stop();
  });
});

describe("every knowledge refresh after a change goes through refreshAfterChange", () => {
  // One row per place that refreshes after a change; a new place is a new row.
  const places: Array<[string, string]> = [
    ["../components/ai/RagSearchPanel.tsx", `["ai", "rag"]`],
    ["../components/ai/OcrWorkbenchPanel.tsx", `["ai", "rag"]`],
    ["../lib/aiHome.ts", "OCR_HISTORY_QUERY_KEY"],
    ["../components/ai/KnowledgePage.tsx", "SEARCH_KEY"],
    ["../components/ai/MemoryKnowledgePanel.tsx", `["ai", "memories"]`],
    ["../routes/kb-manage.tsx", `["kb", "manage"]`],
  ];
  it.each(places)("%s refreshes %s fresh", (file, key) => {
    const src = readFileSync(new URL(file, import.meta.url), "utf8");
    expect(src).not.toContain(`invalidateQueries({ queryKey: ${key} })`);
    expect(src).toMatch(new RegExp(`refreshAfterChange\\(\\w+, ${key.replace(/[[\]]/g, "\\$&")}\\)`));
  });
});
