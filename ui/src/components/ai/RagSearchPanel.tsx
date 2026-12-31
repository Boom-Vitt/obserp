import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState, type FormEvent } from "react";
import { Database, ExternalLink, RefreshCw, Search, Sparkles } from "lucide-react";
import { useAccess, useAuthSession } from "../AuthGate";
import { useToast } from "../ToastProvider";
import { useI18n } from "../../lib/i18n";
import { isScanHit, searchRAG, triggerRAGIndex, type RAGHit } from "./streamClient";
import { SearchWaitLine } from "./KnowledgePage";
import { refreshAfterChange } from "../../lib/refreshAfterChange";

const SOURCES = new Map<string, { th: string; en: string; page?: "/ocr" | "/finance" | "/quotes" | "/purchases" }>([
  ["kb_article", { th: "บทความ", en: "Article" }],
  ["note", { th: "บันทึก", en: "Note" }],
  ["memory", { th: "ความจำ", en: "Memory" }],
  ["ocr", { th: "เอกสารสแกน", en: "Scanned document", page: "/ocr" }],
  ["invoice", { th: "ใบแจ้งหนี้", en: "Invoice", page: "/finance" }],
  ["quote", { th: "ใบเสนอราคา", en: "Quote", page: "/quotes" }],
  ["purchase_order", { th: "ใบสั่งซื้อ", en: "Purchase order", page: "/purchases" }],
]);

function sourceTitle(hit: RAGHit) {
  const title = typeof hit.title === "string" ? hit.title.trim() : "";
  const { source_kind: kind, source_id: id } = hit;
  const identifiers = [id, hit.id, kind, hit.module, hit.href, hit.match_kind, `${kind}:${id}`, `${kind} · ${id}`];
  if (!title || identifiers.includes(title) || /^(?:\/|https?:\/\/)/i.test(title)) return "";
  if (/[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}/i.test(title)) return "";
  return title;
}

function sourceExcerpt({ content, contextual_header: header }: RAGHit & { contextual_header?: string }) {
  // Only remove the exact prefix supplied with this hit. Bracketed text can be part of the document.
  if (!header) return content;
  if (content === header) return "";
  return content.startsWith(`${header}\n`) ? content.slice(header.length + 1) : content;
}

function RagSourceLink({ hit, th }: { hit: RAGHit; th: boolean }) {
  const { canPath } = useAccess();
  const { source_id: id, source_kind: kind, href } = hit;
  const label = <><ExternalLink size={16} aria-hidden />{th ? "เปิดต้นทาง" : "Open source"}</>;
  if (typeof id === "string" && /^[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}$/i.test(id)) {
    if (kind === "kb_article" && (href === `/kb/articles/${id}` || href === `/ai?article=${id}`) && canPath("/ai")) {
      return <Link to="/ai" search={{ article: id } as never} className="cl-btn">{label}</Link>;
    }
    if (kind === "note" && (href === "/notes" || href === `/notes/${id}`) && canPath("/notes")) {
      return <Link to="/notes/$noteId" params={{ noteId: id }} className="cl-btn">{label}</Link>;
    }
    if (isScanHit(hit) && canPath("/ocr")) {
      return <Link to="/ocr" search={{ scan: id } as never} className="cl-btn">{label}</Link>;
    }
    const page = SOURCES.get(kind)?.page;
    if (page && href === page && canPath(page)) {
      return <Link to={page} className="cl-btn">{label}</Link>;
    }
  }
  return <span className="text-sm">{th ? "เปิดต้นทางไม่ได้ในพื้นที่ทำงานนี้" : "The source cannot be opened in this workspace."}</span>;
}

export function RagSearchPanel() {
  const { locale } = useI18n();
  const th = locale === "th";
  const { ready, session } = useAuthSession();
  const { pushToast } = useToast();
  const queryClient = useQueryClient();
  // Legacy sessions can reuse a client. Keep both the last submission and its results in this workspace only.
  const scope = [session?.org_id, session?.user_id, session?.session_id, session?.operating_site];
  const lastSearch = ["ai", "last-rag-search", ...scope];
  const [submitted, setSubmitted] = useState(() => queryClient.getQueryData<{ q: string; n: number }>(lastSearch) ?? { q: "", n: 0 });
  const [queryInput, setQueryInput] = useState(submitted.q);
  // Each submit is its own request: the same words after a failure search again, and the wait line times one request.
  const submittedQ = submitted.q;

  const searchQuery = useQuery({
    queryKey: ["ai", "rag", ...scope, submittedQ, submitted.n],
    queryFn: async () => {
      const response = await searchRAG(submittedQ, 12);
      if (response.query && response.query !== submittedQ) throw new Error("Unexpected search response");
      return response;
    },
    enabled: ready && submittedQ.trim().length > 0,
    staleTime: 10_000,
    retry: false,
    retryOnMount: false,
  });

  const reindexMutation = useMutation({
    mutationFn: () => triggerRAGIndex(30),
    onSuccess: (res) => {
      pushToast(
        th
          ? `สร้างดัชนีใหม่แล้ว (${res.indexed_sources} เอกสาร · ${res.indexed_chunks} ส่วน)`
          : `Indexed ${res.indexed_sources} sources (${res.indexed_chunks} chunks)`,
        "success",
      );
      // Every cached search predates the new index; only one the user made refetches (refetch() would send an empty query).
      void refreshAfterChange(queryClient, ["ai", "rag"]);
    },
    onError: () =>
      pushToast(th ? "สร้างดัชนีไม่สำเร็จ ลองกดอีกครั้งในอีกสักครู่" : "Indexing failed. Try again in a moment.", "error"),
  });

  const handleSubmit = (e: FormEvent) => {
    e.preventDefault();
    const q = queryInput.trim();
    if (!q || (q === submittedQ && searchQuery.isFetching)) return; // empty, or already on its way
    const next = { q, n: submitted.n + 1 };
    queryClient.setQueryData(lastSearch, next);
    setSubmitted(next);
  };

  const data = searchQuery.isError ? undefined : searchQuery.data;
  const draftNotice = queryInput.trim() !== submittedQ ? (
    <span className="block text-sm font-semibold" role="status">
      {th ? "ยังไม่ได้ค้นหาใหม่ ข้อมูลนี้อ้างอิงคำค้นที่ส่งล่าสุด" : "Changes have not been submitted. This still refers to your last search."}
    </span>
  ) : null;
  const searchText = submittedQ.toLowerCase();
  const matchFeedback = (title: string, excerpt: string, knownMethod: boolean) => {
    // A retrieval method or rank alone cannot establish a literal match.
    if ([title, excerpt].some(text => text?.toLowerCase().includes(searchText))) {
      return th ? "พบคำค้นเต็มในชื่อหรือข้อความที่แสดง" : "Search text appears in the title or excerpt";
    }
    const missing = th ? "ไม่พบคำค้นเต็มในชื่อหรือข้อความที่แสดงจากต้นทาง" : "Search text does not appear in the source title or excerpt";
    return knownMethod ? `${th ? "อาจเป็นผลใกล้เคียง" : "Possible near match"} · ${missing}` : missing;
  };

  return (
    <div className="min-w-0 space-y-3" data-testid="rag-search-panel">
      <div className="cl-card space-y-3">
        <div className="cl-page-head">
          <h2 className="cl-brand-mark text-lg font-bold">
            <Database size={18} aria-hidden />
            {th ? "ค้นหาความรู้ในพื้นที่ทำงาน" : "Search workspace knowledge"}
          </h2>
          <div className="cl-row flex-wrap">
            <button
              type="button"
              className="cl-btn cl-btn-primary"
              data-testid="rag-reindex-btn"
              disabled={reindexMutation.isPending}
              onClick={() => reindexMutation.mutate()}
            >
              <RefreshCw size={14} />
              {reindexMutation.isPending
                ? th
                  ? "กำลังสร้างดัชนี..."
                  : "Indexing..."
                : th
                  ? "สร้างดัชนีเอกสารทันที"
                  : "Re-index Workspace"}
            </button>
          </div>
        </div>

        <form onSubmit={handleSubmit} className="cl-row flex-wrap" data-testid="rag-search-form">
          <input
            name="rag_query"
            data-testid="rag-search-input"
            aria-label={th ? "คำค้น" : "Search terms"}
            className="cl-input min-h-11 min-w-0 flex-[1_1_14rem] text-base"
            placeholder={
              th
                ? "ค้นหาด้วยภาษาไทยหรืออังกฤษ เช่น ภาษีหัก ณ ที่จ่าย, INV-, Sukhumvit, Siam Coffee..."
                : "Search in Thai or English, e.g. VAT, PND53, INV-, coffee..."
            }
            value={queryInput}
            onChange={(e) => setQueryInput(e.target.value)}
          />
          <button type="submit" className="cl-btn cl-btn-primary" data-testid="rag-search-submit">
            <Search size={14} />
            {th ? "ค้นหา" : "Search"}
          </button>
        </form>
      </div>

      <div className="cl-card min-w-0 space-y-2 [overflow-wrap:anywhere]">
        {submittedQ && <p className="text-sm font-semibold" role="status">{th ? "คำค้น" : "Search for"} “{submittedQ}”</p>}
        {data?.notice ? (
          <p className="cl-page-sub text-xs" role="status" data-testid="rag-search-notice">
            {data.notice}
          </p>
        ) : null}
        {!submittedQ ? (
          <p className="text-sm">{th ? "พิมพ์คำที่ต้องการค้น แล้วกดค้นหา" : "Type what to look for, then press Search."}</p>
        ) : searchQuery.isError ? (
          <p className="cl-page-sub text-xs" role="alert" data-testid="rag-search-error">
            {draftNotice}
            {th ? "ค้นหาไม่สำเร็จ ลองค้นหาอีกครั้ง หากยังไม่ได้ให้แจ้งผู้ดูแลระบบ" : "The search failed. Try again; if it still fails, tell your administrator."}
          </p>
        ) : searchQuery.isPending ? (
          <p className="cl-page-sub text-xs">
            {draftNotice}
            {th ? "กำลังค้นหา..." : "Searching..."} <SearchWaitLine request={submitted.n} th={th} />
          </p>
        ) : !data || data.hits.length === 0 ? (
          <p className="cl-page-sub text-xs">
            {draftNotice}
            {th ? "การค้นหาครั้งนี้ไม่มีผลลัพธ์ ลองใช้คำค้นอื่น" : "This search returned no results. Try another query."}
          </p>
        ) : (
          <div className="space-y-2">
            {draftNotice}
            {data.hits.map((hit, idx) => {
              const title = sourceTitle(hit);
              const excerpt = sourceExcerpt(hit);
              const methods = hit.match_kind?.split("+").filter(kind =>
                ["lexical", "vector", "graph", "fts5", "hospital_sop_bm25", "bm25"].includes(kind),
              ) ?? [];
              return (
                <article
                  key={`${hit.source_kind}-${hit.source_id}-${idx}`}
                  data-testid="rag-hit-card"
                  className="min-w-0 space-y-2 rounded-lg border border-[var(--border)] bg-[var(--stage)] p-3 text-[var(--ink)] [overflow-wrap:anywhere]"
                >
                  <div className="text-sm font-semibold">
                    {idx + 1}. {SOURCES.get(hit.source_kind)?.[th ? "th" : "en"] ?? (th ? "แหล่งข้อมูล" : "Source")}
                  </div>
                  <h3 className="text-lg font-bold">{title || (th ? "ไม่มีชื่อ" : "Untitled")}</h3>
                  <p className="text-sm font-semibold">{matchFeedback(title, excerpt, methods.length > 0)}</p>
                  {excerpt && <p className="whitespace-pre-wrap text-base leading-relaxed">{excerpt}</p>}
                  <div className="cl-row flex-wrap">
                    <RagSourceLink hit={hit} th={th} />
                    <button
                      type="button"
                      className="cl-btn"
                      onClick={() =>
                        window.dispatchEvent(
                          new CustomEvent("obserp:ask-ai", {
                            detail: {
                              prompt: th
                                ? `ช่วยสรุปและตรวจสอบข้อมูลจากแหล่ง [${hit.source_kind}: ${hit.title}]:\n${hit.content.slice(0, 400)}`
                                : `Summarize and verify insights from [${hit.source_kind}: ${hit.title}]:\n${hit.content.slice(0, 400)}`,
                            },
                          }),
                        )
                      }
                    >
                      <Sparkles size={16} aria-hidden />
                      {th ? "ถาม AI เกี่ยวกับแหล่งนี้ (เปิดฉบับร่าง)" : "Ask AI about this source (opens a draft)"}
                    </button>
                  </div>
                  {Number.isFinite(hit.score) && (
                    <details className="text-sm">
                      <summary className="cursor-pointer font-semibold">{th ? "รายละเอียดการจัดอันดับ" : "Ranking details"}</summary>
                      <p className="tabular-nums">RRF {hit.score.toFixed(4)}{methods.length > 0 && ` · ${methods.join(" + ")}`}</p>
                      <p>{th
                        ? "คะแนนรวมอันดับจากวิธีค้นหาต่าง ๆ ช่วยจัดลำดับผลลัพธ์ ไม่ใช่ค่าความมั่นใจ"
                        : "RRF combines ranks from search methods to help order results. It does not measure confidence."}</p>
                    </details>
                  )}
                </article>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
