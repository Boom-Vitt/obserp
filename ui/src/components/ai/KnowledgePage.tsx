import { ShellPortal } from "../Portal";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Camera,
  Database,
  FileText,
  Filter,
  FolderOpen,
  Library,
  Lock,
  Network,
  Search,
  ShieldCheck,
  SlidersHorizontal,
  Sparkles,
  Trash2,
  Upload,
  X,
} from "lucide-react";
import { lazy, Suspense, useEffect, useLayoutEffect, useMemo, useRef, useState, type DragEvent, type FormEvent, type ReactNode } from "react";
import { DataFactoryPage } from "../../routes/workspace/DataFactoryPage";
import { ObserpBrandMark } from "../BrandMarks";
import { GRAPH_WHY_KEY } from "./dataFactoryGraphModel";
import { LibraryInspectorDrawer, useDismissedLinks, type LibraryInspectorTarget } from "./LibraryInspectorDrawer";
import { AccessLink } from "../AccessLink";
import { useAccess, useAuthSession } from "../AuthGate";
import { HttpError } from "../../lib/api";
import { AttachmentRejected, attachmentErrorText, fileReviewMessage } from "../../lib/storageFilesApi";
import {
  addKnowledge,
  fetchKnowledge,
  forgetKnowledge,
  LEARNABLE_EXTENSIONS,
  MAX_FILE_BYTES,
  pickedFromDrop,
  pickedFromInput,
  retryKnowledge,
  searchKnowledge,
  type KnowledgeHit,
  type KnowledgeResponse,
  type KnowledgeStatus,
  type LearnedFile,
  type LearnedFileState,
  type PickedFile,
} from "../../lib/aiKnowledge";
import { fetchLibraryCategories, type LibraryCategory, type LibraryGraphNode, type LibraryItem, type LibrarySourceKind } from "../../lib/libraryApi";
import { ROUTES_DICTIONARY, useI18n, type RouteKey } from "../../lib/i18n";
import "../../styles/ai-knowledge.css";
import { refreshAfterChange } from "../../lib/refreshAfterChange";

// Lazy-loaded so d3-force and Ops panels stay out of the main entry chunk (< 250 KB gzip).
const LazyLibraryGraphView = lazy(() => import("./DataFactoryGraphView").then((m) => ({ default: m.DataFactoryGraphView })));
const LazyDataFactoryPanel = lazy(() => import("./DataFactoryPanel"));
const LazyRagSearchPanel = lazy(() => import("./RagSearchPanel").then((m) => ({ default: m.RagSearchPanel })));

const KNOWLEDGE_KEY = ["ai", "knowledge"] as const;
const LIBRARY_CATEGORIES_KEY = ["library", "categories"] as const;
const SEARCH_KEY = ["ai", "knowledge-search"] as const;
const INSPECTABLE_KINDS = new Set<string>(["kb_article", "knowledge_note", "ocr_document", "erp_record"]);
type Tx = (th: string, en: string) => string;

function useTx() {
  const { locale } = useI18n();
  const tx: Tx = (th, en) => (locale === "th" ? th : en);
  const when = (iso?: string) =>
    iso
      ? new Intl.DateTimeFormat(locale === "th" ? "th-TH" : "en-GB", { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" }).format(
          new Date(iso),
        )
      : "";
  return { tx, when, locale };
}

function hasPendingGraphWhy(): boolean {
  try {
    return Boolean(window.sessionStorage.getItem(GRAPH_WHY_KEY));
  } catch {
    return false;
  }
}

function aclBadgeLabel(badge: string, tx: Tx): string {
  switch (badge) {
    case "general":
      return tx("ทุกคนในองค์กร", "All members");
    case "role_department":
      return tx("ตามบทบาทและแผนก", "Role & dept");
    case "document_acl":
      return tx("สิทธิ์รายเอกสาร", "Document ACL");
    case "module_scoped":
      return tx("ตามสิทธิ์โมดูล", "Module scoped");
    case "zero_audio":
      return tx("ไม่เก็บไฟล์เสียง", "Zero audio");
    case "restricted":
      return tx("จำกัดสิทธิ์", "Restricted");
    default:
      return badge.replace(/_/g, " ");
  }
}

function isNarrowViewport(): boolean {
  try {
    return typeof window !== "undefined" && typeof window.matchMedia === "function" && window.matchMedia("(max-width: 900px)").matches;
  } catch {
    return false;
  }
}

/**
 * คลังความรู้ของ AI & Data Library: RLS-governed bookshelf, vector coverage, top-level
 * interactive knowledge graph, and node relationship inspector.
 */
export default function KnowledgePage() {
  const { tx, when, locale } = useTx();
  const { ready, session } = useAuthSession();
  const access = useAccess();
  const queryClient = useQueryClient();
  const isIT = session?.role === "technology_ops" || session?.roles?.includes("technology_ops");
  const isHarness = session?.surface_mode === "harness";

  const [view, setView] = useState<"bookshelf" | "graph">(() => (hasPendingGraphWhy() ? "graph" : "bookshelf"));
  const [activeCategory, setActiveCategory] = useState<string>("");
  const [selection, setSelection] = useState<LibraryInspectorTarget | "unsupported" | null>(null);
  const inspected = selection === "unsupported" ? null : selection;
  const dismissedLinks = useDismissedLinks(!!inspected);
  const [uploadOpen, setUploadOpen] = useState<boolean | null>(null);

  function selectItem({ kind, id }: LibraryInspectorTarget) {
    setSelection(INSPECTABLE_KINDS.has(kind) && /^[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}$/i.test(id) ? { kind, id } : "unsupported");
  }

  function selectGraphNode(node: LibraryGraphNode) {
    const id = node.source_id ?? node.id?.split(":")[1];
    if (!id || node.id !== `${node.kind}:${id}`) {
      setSelection("unsupported");
      return;
    }
    selectItem({ kind: node.kind as LibrarySourceKind, id });
  }

  function clearGraphNode(id: string) {
    // The inspector may have navigated to a different document independently.
    if (selection === "unsupported" || (inspected && id === `${inspected.kind}:${inspected.id}`)) setSelection(null);
  }

  function showLibrary(next: typeof view, category = activeCategory) {
    if (next !== view || category !== activeCategory) setSelection(null);
    setView(next);
    setActiveCategory(category);
  }

  // Live PostgreSQL RLS library categories & vector coverage (accessible to every signed-in member).
  const libraryQuery = useQuery({
    queryKey: LIBRARY_CATEGORIES_KEY,
    queryFn: fetchLibraryCategories,
    enabled: ready,
    retry: false,
    staleTime: 20_000,
  });

  // The server decides who manages machine-bound documents; only owners and admins pass its check.
  const knowledge = useQuery({
    queryKey: KNOWLEDGE_KEY,
    queryFn: async () => {
      const prev = queryClient.getQueryData<KnowledgeResponse>(KNOWLEDGE_KEY);
      const next = await fetchKnowledge();
      if (prev?.status.state === "learning" && next.status.state !== "learning") {
        void refreshAfterChange(queryClient, SEARCH_KEY);
        void refreshAfterChange(queryClient, LIBRARY_CATEGORIES_KEY);
      }
      return next;
    },
    enabled: ready && access.full,
    retry: false,
    refetchInterval: (q) => (q.state.data?.status.state === "learning" ? 1000 : false),
  });
  const status = access.full ? knowledge.data?.status : undefined;
  const empty = !status?.files?.length;
  const setStatus = (res: KnowledgeResponse) => {
    queryClient.setQueryData(KNOWLEDGE_KEY, res);
    void refreshAfterChange(queryClient, SEARCH_KEY);
    void refreshAfterChange(queryClient, LIBRARY_CATEGORIES_KEY);
  };

  const categories = useMemo(() => {
    const raw = libraryQuery.data?.categories ?? [];
    return isHarness ? raw.filter((c) => c.id !== "erp_entities") : raw;
  }, [libraryQuery.data?.categories, isHarness]);

  const allItems = useMemo(() => {
    const list: LibraryItem[] = [];
    for (const cat of categories) {
      for (const it of cat.items ?? []) list.push(it);
    }
    return list;
  }, [categories]);

  const activeShelf = useMemo(
    () => categories.find((c) => c.id === activeCategory) ?? null,
    [categories, activeCategory],
  );

  const visibleItems = useMemo(
    () => (activeShelf ? activeShelf.items ?? [] : allItems),
    [activeShelf, allItems],
  );

  const summary = libraryQuery.data?.summary;
  const shelvesLoaded = Array.isArray(libraryQuery.data?.categories);
  const displayedTotal = categories.every((cat) => cat.total_sources != null)
    ? categories.reduce((sum, cat) => sum + cat.total_sources, 0)
    : undefined;
  const offerFirstUpload = Boolean(status && empty && !status.articles && !status.documents &&
    shelvesLoaded && (summary?.total_sources ?? displayedTotal) === 0);
  const isUploadOpen = uploadOpen ?? offerFirstUpload;
  const displayedShelves = tx("ทุกหมวด", "All categories");
  function loadedCount(loaded: number, total?: number) {
    return total == null
      ? tx(`โหลดแล้ว ${loaded} รายการ`, `Loaded ${loaded} ${loaded === 1 ? "item" : "items"}`)
      : tx(`โหลดแล้ว ${loaded} จาก ${total} แหล่งข้อมูล`, `Loaded ${loaded} of ${total} ${total === 1 ? "source" : "sources"}`);
  }
  const allCount = shelvesLoaded ? loadedCount(allItems.length, displayedTotal) : null;
  const shelfLimit = 80; // library_handlers.go caps items after counting sources.
  const hasCappedShelf = (activeShelf ? [activeShelf] : categories).some((cat) => cat.total_sources > shelfLimit);

  return (
    <section aria-labelledby="title-data-factory" className="ak-page" data-testid="data-factory-page">
      <header className="ak-toolbar" data-testid="library-header">
        <div className="ak-library-brand">
          <ObserpBrandMark size="sm" />
          <div>
            <h1 id="title-data-factory" className="cl-page-title" data-testid="page-title">{tx("คลังความรู้ของ AI", "AI knowledge base")}</h1>
            {summary?.total_sources != null ? (
              <span className="ak-meta" data-testid="library-vector-summary">
                {tx(
                  `เข้าถึงได้ ${summary.total_sources} แหล่งข้อมูล`,
                  `${summary.total_sources} accessible ${summary.total_sources === 1 ? "source" : "sources"}`,
                )}
                {summary.vector_coverage_pct != null && tx(` · เวกเตอร์ ${summary.vector_coverage_pct}%`, ` · ${summary.vector_coverage_pct}% vector coverage`)}
              </span>
            ) : null}
          </div>
        </div>
        <div className="cl-row ak-view-switch" data-testid="library-toolbar">
          <div className="cl-row" role="tablist" aria-label={tx("มุมมองคลังความรู้", "Library views")}>
            <button
              type="button"
              role="tab"
              aria-selected={view === "bookshelf"}
              className={`cl-btn${view === "bookshelf" ? " cl-btn-primary" : ""}`}
              onClick={() => showLibrary("bookshelf")}
              data-testid="library-tab-bookshelf"
            >
              <Library size={14} aria-hidden />
              {tx("หมวดหมู่", "Categories")}
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={view === "graph"}
              className={`cl-btn${view === "graph" ? " cl-btn-primary" : ""}`}
              onClick={() => showLibrary("graph")}
              data-testid="library-tab-graph"
            >
              <Network size={14} aria-hidden />
              {tx("กราฟ", "Graph")}
            </button>
          </div>
          {access.full ? (
            <button
              type="button"
              className="cl-btn"
              aria-expanded={!!status && isUploadOpen}
              aria-busy={knowledge.isLoading}
              onClick={() => {
                if (!status) {
                  setUploadOpen(true);
                  if (knowledge.isError) void knowledge.refetch();
                } else setUploadOpen(!isUploadOpen);
              }}
              data-testid="library-upload-toggle"
            >
              <Upload size={14} aria-hidden />
              {!status && knowledge.isError ? tx("ลองโหลดคลังอีกครั้ง", "Retry loading library")
                : !status && uploadOpen ? tx("กำลังเปิดคลัง…", "Opening library…")
                : tx("อัปโหลด", "Upload")}
            </button>
          ) : null}
        </div>
      </header>

      <KnowledgeSearch primary={!status} />
      {libraryQuery.isError ? (
        <div role="alert" className="cl-row">
          {tx("โหลดหมวดหมู่ไม่สำเร็จ", "Could not load shelves.")}
          <button type="button" className="cl-btn" data-testid="library-retry" onClick={() => void libraryQuery.refetch()}>
            {tx("ลองอีกครั้ง", "Retry")}
          </button>
        </div>
      ) : null}

      {access.full && knowledge.isError ? <KnowledgeProblem error={knowledge.error} /> : null}
      {status ? (
        <>
          <KnowledgeStatusLine status={status} onRetried={setStatus} />
          <details
            className="ak-upload-drawer"
            open={isUploadOpen}
            onToggle={(e) => {
              const open = e.currentTarget.open;
              setUploadOpen((prev) => ((prev ?? offerFirstUpload) === open ? prev : open));
            }}
          >
            <summary className="sr-only">{tx("อัปโหลดเอกสารเข้าคลังความรู้", "Upload knowledge documents")}</summary>
            <KnowledgeDrop
              empty={empty}
              onAdded={(res) => {
                // Keep the first upload's result visible when the library stops being empty.
                setUploadOpen((open) => open ?? true);
                setStatus(res);
              }}
            />
          </details>
        </>
      ) : null}

      <div className={`ak-workspace${inspected ? " has-inspector" : ""}`} data-testid="library-workspace">
        {view === "graph" && (
          <nav className="ak-shelf-rail" aria-label={tx("หมวดหมู่ฐานข้อมูล", "Database categories")} data-testid="library-shelf-rail">
            <div role="list" style={{ display: "contents" }}>
              <div role="listitem" style={{ display: "contents" }}>
                <button
                  type="button"
                  className={`ak-rail-item${activeCategory === "" ? " is-active" : ""}`}
                  onClick={() => showLibrary(view, "")}
                  data-testid="library-shelf-all"
                >
                  <span className="ak-rail-head">
                    <span className="min-w-0 flex items-center gap-1.5">
                      <Database size={14} aria-hidden className="shrink-0" />
                      <strong className="truncate">{displayedShelves}</strong>
                    </span>
                  </span>
                  {allCount && <span className="ak-muted">{allCount}</span>}
                </button>
              </div>
              {categories.map((cat) => (
                <div key={cat.id} role="listitem" style={{ display: "contents" }}>
                  <button
                    type="button"
                    className={`ak-rail-item${activeCategory === cat.id ? " is-active" : ""}`}
                    onClick={() => showLibrary(view, activeCategory === cat.id ? "" : cat.id)}
                    data-testid={`library-shelf-rail-${cat.id}`}
                  >
                    <span className="ak-rail-head">
                      <strong style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", minWidth: 0 }}>
                        {locale === "th" ? cat.title_th : cat.title_en}
                      </strong>
                    </span>
                    <span className="ak-muted">{loadedCount(cat.items?.length ?? 0, cat.total_sources)}</span>
                    <span className="ak-coverage-bar" aria-label={`${cat.vector_coverage_pct}%`}>
                      <span style={{ width: `${cat.vector_coverage_pct}%` }} />
                    </span>
                    <span className="ak-rail-meta">
                      <span style={{ whiteSpace: "nowrap", flexShrink: 0 }}>
                        {tx(`เวกเตอร์ ${cat.vector_coverage_pct}%`, `${cat.vector_coverage_pct}% vector`)}
                      </span>
                      <span style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", minWidth: 0 }}>
                        {locale === "th" ? cat.acl_label_th : cat.acl_label_en}
                      </span>
                    </span>
                  </button>
                </div>
              ))}
            </div>
          </nav>
        )}

        <div className="ak-main-pane">
          {view === "bookshelf" ? (
            <div className="ak-bookshelf-pane" data-testid="library-bookshelf">
              {categories.length > 0 ? (
                <ul className="ak-shelf-list" aria-label={tx("หมวดหมู่", "Categories")} data-testid="library-shelf-list">
                  {categories.map((cat) => (
                    <CategoryShelfRow
                      key={cat.id}
                      cat={cat}
                      active={activeCategory === cat.id}
                      onSelect={() => showLibrary(view, activeCategory === cat.id ? "" : cat.id)}
                      onOpenGraph={() => showLibrary("graph", cat.id)}
                    />
                  ))}
                </ul>
              ) : libraryQuery.isLoading ? (
                <p className="ak-muted">{tx("กำลังโหลดหมวดหมู่ฐานข้อมูล…", "Loading database shelves…")}</p>
              ) : null}

              <section className="cl-card ak-docs-card" aria-labelledby="ak-docs-heading" data-testid="library-docs-list">
                <div className="ak-docs-head">
                  <h2 id="ak-docs-heading" className="ak-h2">
                    {activeShelf ? tx(activeShelf.title_th, activeShelf.title_en) : displayedShelves}
                  </h2>
                  {shelvesLoaded && (
                    <span className="ak-muted" role="status">
                      {activeShelf ? loadedCount(visibleItems.length, activeShelf.total_sources) : allCount}
                      {hasCappedShelf && tx(` · โหลดได้สูงสุด ${shelfLimit} รายการต่อหมวด`, ` · Lists load up to ${shelfLimit} items per shelf.`)}
                    </span>
                  )}
                </div>
                {activeShelf && (
                  <div className="ak-muted">
                    {tx(activeShelf.description_th, activeShelf.description_en)}
                    {activeShelf.last_synced_at && tx(` · ซิงก์ล่าสุด ${when(activeShelf.last_synced_at)}`, ` · Last sync ${when(activeShelf.last_synced_at)}`)}
                  </div>
                )}
                {visibleItems.length === 0 ? (
                  shelvesLoaded && <p className="ak-muted">{tx("ไม่มีรายการที่โหลดมาแสดง", "No items loaded for this view.")}</p>
                ) : (
                  <ul className="ak-item-list">
                    {visibleItems.map((it) => {
                      const selected = inspected?.kind === it.kind && inspected?.id === it.id;
                      return (
                        <li key={it.node_id}>
                          <button
                            type="button"
                            className={`ak-item-row${selected ? " is-selected" : ""}`}
                            onClick={() => selectItem(it)}
                            data-testid={`library-item-${it.id}`}
                          >
                            <span className="ak-item-main">
                              <strong className="ak-name" data-wrap-ok>{it.title}</strong>
                              <span className="ak-badges">
                                {it.subcategory ? <span className="ak-chip">{it.subcategory}</span> : null}
                                <span className="ak-chip is-role">
                                  <ShieldCheck size={11} aria-hidden /> {aclBadgeLabel(it.acl_badge, tx)}
                                </span>
                                <span className={`ak-badge is-${it.embedded ? "ready" : "learning"}`}>
                                  {it.embedded ? tx(`เวกเตอร์พร้อม (${it.chunk_count})`, `Embedded (${it.chunk_count})`) : tx("รอฝังเวกเตอร์", "Pending")}
                                </span>
                              </span>
                            </span>
                            {it.updated_at ? <span className="ak-muted ak-item-date">{when(it.updated_at)}</span> : null}
                          </button>
                        </li>
                      );
                    })}
                  </ul>
                )}
              </section>
            </div>
          ) : (
            <div className="ak-graph-pane" data-testid="library-graph-pane">
              <Suspense fallback={<div className="cl-card ak-muted">{tx("กำลังโหลดกราฟความสัมพันธ์…", "Loading knowledge graph…")}</div>}>
                <LazyLibraryGraphView
                  key={activeCategory}
                  source="library"
                  category={activeCategory}
                  defaultListOpen={activeCategory === "erp_entities" || isNarrowViewport()}
                  onSelectNode={selectGraphNode}
                  onClearNode={clearGraphNode}
                />
              </Suspense>
            </div>
          )}
          {selection === "unsupported" && (
            <p role="status" className="ak-muted" data-testid="library-node-unavailable">
              {tx("รายการนี้ไม่มีรายละเอียดให้เปิด เลือกเอกสารอื่นเพื่อดูรายละเอียด", "No details are available for this item. Select another document.")}
            </p>
          )}
        </div>

        {inspected ? (
          <LibraryInspectorDrawer
            key={`${inspected.kind}:${inspected.id}`}
            target={inspected}
            dismissedLinks={dismissedLinks}
            allItems={allItems}
            canReindex={access.full}
            onSelect={selectItem}
            onClose={() => setSelection(null)}
          />
        ) : null}
      </div>

      {status && !empty ? <LearnedList status={status} onChanged={setStatus} /> : null}
      {access.full ? <KnowledgeAdvanced /> : isIT ? (
        <Suspense fallback={null}><LazyDataFactoryPanel /></Suspense>
      ) : null}
    </section>
  );
}

function CategoryShelfRow({
  cat,
  active,
  onSelect,
  onOpenGraph,
}: {
  cat: LibraryCategory;
  active: boolean;
  onSelect: () => void;
  onOpenGraph: () => void;
}) {
  const { tx } = useTx();
  const title = tx(cat.title_th, cat.title_en);
  const graphLabel = tx(`เปิดกราฟ ${title}`, `Open graph for ${title}`);
  const loaded = cat.items?.length ?? 0;
  const locked = cat.locked_sources?.[0];
  return (
    <li className={`ak-shelf-row${active ? " is-active" : ""}`} data-testid={`library-shelf-card-${cat.id}`}>
      <button
        type="button"
        className="ak-shelf-filter"
        aria-pressed={active}
        title={active ? tx("แสดงทุกหมวด", "Show all") : tx("กรองหมวดนี้", "Filter category")}
        onClick={onSelect}
        data-testid={`library-shelf-filter-${cat.id}`}
      >
        {active ? <X size={16} aria-hidden /> : <Filter size={15} aria-hidden />}
        <strong>{title}</strong>
        {active && <span>{tx("แสดงทุกหมวด", "Show all")}</span>}
      </button>
      <div className="ak-shelf-count">
        {cat.total_sources != null && (
          <strong>{cat.total_sources} {tx("แหล่งข้อมูล", cat.total_sources === 1 ? "source" : "sources")}</strong>
        )}
        {(cat.total_sources == null || loaded < cat.total_sources) && (
          <span className="ak-muted">{tx(`โหลดแล้ว ${loaded}`, `${loaded} loaded`)}</span>
        )}
      </div>
      {cat.vector_coverage_pct != null && (
        <div className="ak-shelf-vector">
          <span>{tx("เวกเตอร์", "Vector")} {cat.vector_coverage_pct}%</span>
          <div className="ak-coverage-bar" role="progressbar" aria-label={tx(`ความครอบคลุมเวกเตอร์ ${title}`, `Vector coverage for ${title}`)}
            aria-valuenow={cat.vector_coverage_pct} aria-valuemin={0} aria-valuemax={100}>
            <span style={{ width: `${cat.vector_coverage_pct}%` }} />
          </div>
        </div>
      )}
      <span className="ak-shelf-acl">
        <ShieldCheck size={14} aria-hidden /> {tx(cat.acl_label_th, cat.acl_label_en)}
      </span>
      <button type="button" className="ak-shelf-graph" aria-label={graphLabel} title={graphLabel}
        onClick={onOpenGraph} data-testid={`library-shelf-graph-${cat.id}`}>
        <Network size={17} aria-hidden />
      </button>
      {locked && (
        <div className="ak-locked-note" data-testid="library-locked-health">
          <Lock size={12} aria-hidden />
          <span>{tx(locked.title_th, locked.title_en)} · {tx(locked.reason_th, locked.reason_en)}</span>
        </div>
      )}
    </li>
  );
}

/** Why the library could not load, in place of the list: a refusal names the machine binding (requireDataFactoryAdmin). */
export function KnowledgeProblem({ error }: { error: unknown }) {
  const { tx } = useTx();
  return (
    <p className="cl-card cl-page-sub" role="alert" data-testid="knowledge-problem">
      {error instanceof HttpError && error.status === 403
        ? tx(
            "ผู้ดูแลเครื่องต้องเชื่อม Data Factory กับเวิร์กสเปซนี้ก่อน เจ้าของหรือผู้ดูแลเวิร์กสเปซจึงจะเห็นและเพิ่มเอกสารในคลังได้",
            "A machine administrator must bind Data Factory to this workspace before its owners and admins can see and add documents.",
          )
        : tx(
            "โหลดคลังความรู้ไม่สำเร็จ ลองรีเฟรชหน้านี้อีกครั้ง หากยังไม่ได้ให้แจ้งผู้ดูแลระบบ",
            "The library could not be loaded. Refresh this page; if it still fails, tell your administrator.",
          )}
    </p>
  );
}

export function KnowledgeStatusLine({ status, onRetried }: { status: KnowledgeStatus; onRetried: (res: KnowledgeResponse) => void }) {
  const { tx, when } = useTx();
  const retry = useMutation({ mutationFn: retryKnowledge, onSuccess: onRetried });
  let label: string;
  let detail = "";
  const articlesCount = status.articles ?? 0;
  const flaggedCount = status.flagged ?? 0;
  const failedCount = status.failed ?? 0;
  if (status.state === "learning") {
    label = status.total > 0 ? tx(`กำลังเรียนรู้ ${status.done} จาก ${status.total} ไฟล์`, `Learning ${status.done} of ${status.total} files`) : tx("กำลังเรียนรู้…", "Learning…");
  } else if (status.state === "problem") {
    label = tx("มีปัญหา", "Problem");
    detail =
      status.problem === "stopped"
        ? tx("การเรียนรู้หยุดก่อนเสร็จ", "Learning stopped before it finished.")
        : [
            failedCount > 0 ? tx(`อ่านไม่สำเร็จ ${failedCount} รายการ`, `${failedCount} failed`) : "",
            flaggedCount > 0 ? tx(`ต้องตรวจสอบ ${flaggedCount} รายการ`, `${flaggedCount} flagged for review`) : "",
          ]
            .filter(Boolean)
            .join(" · ") || tx("เรียนรู้เอกสารไม่สำเร็จ", "The documents could not be learned.");
  } else {
    const needsCheck = !articlesCount && !status.documents && flaggedCount > 0;
    label = needsCheck ? tx("ต้องตรวจสอบ", "Needs check") : tx("พร้อมใช้", "Ready");
    const parts: string[] = [];
    if (status.articles != null) parts.push(tx(`${articlesCount} บทความ`, `${articlesCount} ${articlesCount === 1 ? "article" : "articles"}`));
    if (status.documents != null) {
      parts.push(needsCheck
        ? tx("0 เอกสารที่อัปโหลดพร้อมใช้", "0 uploaded documents ready")
        : tx(`${status.documents} เอกสารที่อัปโหลด`, `${status.documents} uploaded ${status.documents === 1 ? "document" : "documents"}`));
    }
    if (status.updated_at) parts.push(tx(`อัปเดต ${when(status.updated_at)}`, `updated ${when(status.updated_at)}`));
    if (failedCount > 0) parts.push(tx(`อ่านไม่สำเร็จ ${failedCount} รายการ`, `${failedCount} failed`));
    if (flaggedCount > 0) parts.push(tx(`ต้องตรวจสอบ ${flaggedCount} รายการ`, `${flaggedCount} flagged for review`));
    detail = parts.join(" · ");
  }
  return (
    <div className="cl-card ak-status" role="status" aria-live="polite" data-testid="knowledge-status" data-state={status.state}>
      <span className={`ak-dot is-${status.state}`} aria-hidden />
      <strong>{label}</strong>
      {detail ? <span className="ak-muted">{detail}</span> : null}
      {retry.isError && <span role="alert">{tx("ลองใหม่ไม่สำเร็จ โปรดลองอีกครั้ง", "Retry failed. Please try again.")}</span>}
      {status.state === "problem" || failedCount > 0 ? (
        <button type="button" className="cl-btn" disabled={retry.isPending} onClick={() => retry.mutate()} data-testid="knowledge-retry">
          {tx("ลองใหม่", "Try again")}
        </button>
      ) : null}
    </div>
  );
}

function KnowledgeDrop({ empty, onAdded }: { empty: boolean; onAdded: (res: KnowledgeResponse) => void }) {
  const { tx, locale } = useTx();
  const camera = useRef<HTMLInputElement>(null);
  const upload = useRef<AbortController | null>(null);
  useLayoutEffect(() => () => upload.current?.abort(), []);
  const limit = `${MAX_FILE_BYTES / (1024 * 1024)} MiB`;
  const videoHint = tx("ไม่รองรับวิดีโอ เช่น .mov และ .mp4", "Videos are not supported (.mov, .mp4).");
  const files = useRef<HTMLInputElement>(null);
  const folder = useRef<HTMLInputElement>(null);
  const [over, setOver] = useState(false);
  const [role, setRole] = useState("");
  const [note, setNote] = useState<string | null>(null);
  const add = useMutation({
    retry: false,
    mutationFn: async ({ picked, role: targetRole, signal }: { picked: PickedFile[] | Promise<PickedFile[]>; role: string; signal: AbortSignal }) => {
      const selection = await picked;
      signal.throwIfAborted();
      if (selection.length) return addKnowledge(selection, targetRole, signal);
    },
    onSettled: () => { upload.current = null; },
    onSuccess: (res, { signal }) => {
      if (!res || signal.aborted) return;
      if (res.status) onAdded({ status: res.status, added: res.added, skipped: res.skipped, duplicate: res.duplicate });
      const { added, duplicate, unsupported, tooLarge } = res;
      const serverSkipped = res.skipped - unsupported - tooLarge;
      const count = (n: number) => `${n} file${n === 1 ? "" : "s"}`;
      const messages = [
        added > 0 && tx(`เพิ่ม ${added} ไฟล์แล้ว`, `Added ${count(added)}`),
        duplicate > 0 && tx(`ข้ามไฟล์ซ้ำ ${duplicate} ไฟล์`, `Skipped ${duplicate} duplicate${duplicate === 1 ? "" : "s"}`),
        unsupported > 0 && tx(
          `ข้าม ${unsupported} ไฟล์ที่นามสกุลไม่รองรับ ${videoHint}`,
          `Skipped ${count(unsupported)} with unsupported extensions. ${videoHint}`,
        ),
        tooLarge > 0 && tx(`ข้าม ${tooLarge} ไฟล์ที่มีขนาดเกิน ${limit}`, `Skipped ${count(tooLarge)} over ${limit}`),
        serverSkipped > 0 && tx(`เซิร์ฟเวอร์ข้าม ${serverSkipped} ไฟล์`, `Server skipped ${count(serverSkipped)}`),
        ...new Set(res.reviewIssues.map(code => fileReviewMessage(code, locale === "th"))),
        !res.status && !res.reviewIssues.length && tx("เลือกเอกสารหรือภาพสแกนอื่นที่ตรงตามเงื่อนไข", "Choose another supported document or scan."),
      ];
      setNote(messages.filter(Boolean).join(" · ") || tx("ไม่มีไฟล์ที่เพิ่มใหม่", "No files were added."));
    },
    onError: (error, { signal }) => !signal.aborted && setNote(error instanceof AttachmentRejected ? attachmentErrorText(error, locale === "th")
      : error instanceof HttpError && error.status === 403
      ? tx("ไม่มีสิทธิ์เพิ่มเอกสาร โปรดติดต่อผู้ดูแลระบบ", "Permission denied. Contact your administrator.")
      : tx("เพิ่มเอกสารไม่สำเร็จ ลองอีกครั้ง", "Could not add the documents. Try again.")),
  });
  const take = (source: PickedFile[] | DataTransfer) => {
    if (upload.current || (Array.isArray(source) && !source.length)) return;
    setNote(null);
    upload.current = new AbortController();
    const { signal } = upload.current;
    // Capture the drop synchronously, under the same lock as the eventual upload.
    const picked = Array.isArray(source) ? source : pickedFromDrop(source, signal);
    add.mutate({ picked, role, signal });
  };
  const onDrop = (e: DragEvent) => {
    e.preventDefault();
    setOver(false);
    take(e.dataTransfer);
  };

  return (
    <div
      className={`ak-drop${empty ? "" : " is-compact"}${over ? " is-active" : ""}`}
      data-testid="knowledge-drop"
      onDragOver={(e) => {
        e.preventDefault();
        setOver(true);
      }}
      onDragLeave={() => setOver(false)}
      onDrop={onDrop}
    >
      {empty ? <strong className="ak-drop-title">{tx("อัปโหลดเอกสารให้ AI เรียนรู้", "Upload documents for the AI to learn from")}</strong> : null}
      <span className="ak-muted" id="knowledge-upload-hint">
        {tx(
          `ลากไฟล์หรือโฟลเดอร์มาวางที่นี่ เลือกเอกสารหรือภาพสแกน เช่น .pdf, .docx, .xlsx, .csv, .txt, .jpg, .png หรือ .heic ขนาดไม่เกิน ${limit} ต่อไฟล์`,
          `Drop files or folders here. Choose documents or scans such as .pdf, .docx, .xlsx, .csv, .txt, .jpg, .png or .heic up to ${limit} per file.`,
        )} {videoHint}
      </span>
      <div className="cl-row ak-drop-actions">
        <label className="ak-role-field">
          <span className="ak-muted">{tx("สิทธิ์การเข้าถึง", "Access role")}</span>
          <select
            className="cl-input"
            value={role}
            disabled={add.isPending}
            onChange={(e) => setRole(e.target.value)}
            aria-label={tx("สิทธิ์การเข้าถึงเอกสาร", "Document access role")}
            data-testid="knowledge-role-select"
          >
            <option value="">{tx("ทุกคนในองค์กร", "Everyone in workspace")}</option>
            <option value="accountant">{tx("เฉพาะฝ่ายบัญชีและการเงิน", "Accounting & Finance only")}</option>
            <option value="hr">{tx("เฉพาะฝ่ายบุคคล", "HR & Payroll only")}</option>
            <option value="pharmacy">{tx("เฉพาะฝ่ายคลังและเวชภัณฑ์", "Inventory & Pharmacy only")}</option>
            <option value="admin">{tx("เฉพาะผู้ดูแลระบบ", "Admins only")}</option>
          </select>
        </label>
        <button type="button" className="cl-btn cl-btn-primary" aria-describedby="knowledge-upload-hint" disabled={add.isPending} onClick={() => files.current?.click()} data-testid="knowledge-pick">
          <Upload size={14} aria-hidden />
          {add.isPending ? tx("กำลังเพิ่ม…", "Adding…") : tx("เลือกไฟล์", "Choose files")}
        </button>
        <button type="button" className="cl-btn" aria-describedby="knowledge-upload-hint" disabled={add.isPending} onClick={() => camera.current?.click()} data-testid="knowledge-camera-pick">
          <Camera size={14} aria-hidden />{tx("ถ่ายรูป", "Take photo")}
        </button>
        <button type="button" className="ak-link ak-folder-link" aria-describedby="knowledge-upload-hint" disabled={add.isPending} onClick={() => folder.current?.click()}>
          <FolderOpen size={14} aria-hidden />
          {tx("หรือเลือกทั้งโฟลเดอร์", "or a whole folder")}
        </button>
      </div>
      <input ref={camera} type="file" hidden accept="image/*" capture="environment" data-testid="knowledge-camera"
        onChange={(e) => {
          take(pickedFromInput(e.currentTarget.files ?? []));
          e.currentTarget.value = "";
        }} />
      <input
        ref={files}
        type="file"
        multiple
        hidden
        accept={LEARNABLE_EXTENSIONS.join(",")}
        data-testid="knowledge-file-input"
        onChange={(e) => {
          take(pickedFromInput(e.currentTarget.files ?? []));
          e.currentTarget.value = "";
        }}
      />
      <input
        ref={folder}
        type="file"
        multiple
        hidden
        {...({ webkitdirectory: "" } as Record<string, string>)}
        onChange={(e) => {
          take(pickedFromInput(e.currentTarget.files ?? []));
          e.currentTarget.value = "";
        }}
      />
      {note ? (
        <span className="ak-muted" role="status" data-testid="knowledge-drop-note">
          {note}
        </span>
      ) : null}
    </div>
  );
}

const KIND_LABEL: Record<KnowledgeHit["kind"], [string, string]> = {
  article: ["คลังความรู้", "Knowledge base"],
  document: ["เอกสารที่ AI เรียนรู้", "Learned document"],
  record: ["ข้อมูลในระบบ", "Workspace data"],
};

function askAI(prompt: string) {
  window.dispatchEvent(new CustomEvent("obserp:ask-ai", { detail: { prompt } }));
}

function KnowledgeSearch({ primary }: { primary: boolean }) {
  const { tx } = useTx();
  const [draft, setDraft] = useState("");
  // Each submit is its own request: the same words after a failure search again, and the wait line times one request.
  const [search, setSearch] = useState({ query: "", n: 0 });
  const { query } = search;
  const [reading, setReading] = useState<KnowledgeHit | null>(null);
  const results = useQuery({
    queryKey: [...SEARCH_KEY, query, search.n],
    queryFn: () => searchKnowledge(query),
    enabled: query !== "",
    retry: false,
    staleTime: 10_000,
  });
  const searching = results.isFetching && query === draft.trim();
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const next = draft.trim();
    if (next === query && results.isFetching) return; // already on its way
    setSearch({ query: next, n: search.n + 1 });
  };

  return (
    <div className="ak-search-block" data-testid="knowledge-search">
      <form className="ak-search" role="search" onSubmit={submit}>
        <input
          className="cl-input"
          type="search"
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          placeholder={tx("ค้นหาความรู้ เช่น ลาพักร้อน", "Search knowledge, e.g. annual leave")}
          aria-label={tx("ค้นหาความรู้", "Search knowledge")}
          data-testid="knowledge-search-input"
        />
        <button type="submit" className={`cl-btn${primary ? " cl-btn-primary" : ""}`} disabled={!draft.trim() || searching} aria-busy={searching} data-testid="knowledge-search-btn">
          <Search size={14} aria-hidden />
          {searching ? tx("กำลังค้นหา…", "Searching…") : tx("ค้นหา", "Search")}
        </button>
      </form>
      {query ? (
        <KnowledgeResults
          query={query}
          hits={results.data?.hits}
          notice={results.data?.notice}
          loading={results.isFetching}
          request={search.n}
          failed={results.isError}
          onRead={setReading}
        />
      ) : null}
      {reading ? (
        <Dialog title={reading.title} onClose={() => setReading(null)}>
          <p className="ak-reader">{reading.text || reading.excerpt}</p>
        </Dialog>
      ) : null}
    </div>
  );
}

// A search after an idle release reloads the embedder (AU4: 20-30 s on a busy Mac); past 10 s say so instead of a silent wait.
// Shown while a search runs; the 10 s belong to that request, so a new or replaced one starts again.
export function SearchWaitLine({ request, th }: { request?: number; th: boolean }) {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setSlow(true), 10_000);
    return () => {
      clearTimeout(timer);
      setSlow(false);
    };
  }, [request]);
  if (!slow) return null;
  return (
    <span role="status" data-testid="search-wait">
      {th ? "ยังค้นหาอยู่ ระบบกำลังเตรียมโมเดล อาจใช้เวลาสักครู่ ไม่ต้องกดค้นหาซ้ำ" : "Still searching: the model is being prepared. No need to search again."}
    </span>
  );
}

export function KnowledgeResults({
  query,
  hits,
  notice,
  loading,
  request,
  failed,
  onRead,
}: {
  query: string;
  hits?: KnowledgeHit[];
  notice?: string;
  loading?: boolean;
  request?: number;
  failed?: boolean;
  onRead: (hit: KnowledgeHit) => void;
}) {
  const { tx, locale } = useTx();
  if (failed) return <p className="ak-muted">{tx("ค้นหาไม่สำเร็จ ลองอีกครั้ง", "Search failed. Try again.")}</p>;
  if (!hits)
    return loading ? (
      <p className="ak-muted">
        {tx("กำลังค้นหา…", "Searching…")} <SearchWaitLine request={request} th={locale === "th"} />
      </p>
    ) : null;
  const sourceOf = (hit: KnowledgeHit) => {
    if (hit.kind === "record" && hit.source && Object.hasOwn(ROUTES_DICTIONARY, hit.source)) return ROUTES_DICTIONARY[hit.source as RouteKey][locale];
    if (hit.kind === "record") return "";
    return hit.source ?? "";
  };
  return (
    <div className="ak-results-block">
      {notice ? <p className="ak-muted">{notice}</p> : null}
      {hits.length === 0 ? (
        <div className="cl-row">
          <span className="ak-muted">{tx("ไม่พบคำตอบที่ตรงกัน ลองใช้คำอื่น หรือถาม AI", "Nothing matched. Try other words, or ask the AI.")}</span>
          <button type="button" className="cl-btn" onClick={() => askAI(query)}>
            <Sparkles size={14} aria-hidden />
            {tx("ถาม AI", "Ask AI")}
          </button>
        </div>
      ) : (
        <ul className="ak-results" data-testid="knowledge-results">
          {hits.map((hit, i) => {
            const source = sourceOf(hit);
            return (
              <li key={`${hit.kind}-${hit.article_id ?? hit.href ?? ""}-${i}`} className="cl-card ak-hit" data-kind={hit.kind}>
                <span className="ak-meta">
                  {tx(...KIND_LABEL[hit.kind])}
                  {source ? ` · ${source}` : ""}
                </span>
                <h3>{hit.title}</h3>
                <p>{hit.excerpt}</p>
                <div className="cl-row">
                  {hit.kind === "article" && hit.article_id ? (
                    <AccessLink to="/ai" search={{ article: hit.article_id } as never} className="cl-btn">
                      {tx("เปิด", "Open")}
                    </AccessLink>
                  ) : hit.kind === "record" && hit.href ? (
                    <AccessLink to={hit.href as never} className="cl-btn">
                      {tx("เปิด", "Open")}
                    </AccessLink>
                  ) : hit.kind === "document" ? (
                    <button type="button" className="cl-btn" onClick={() => onRead(hit)}>
                      <FileText size={14} aria-hidden />
                      {tx("เปิด", "Open")}
                    </button>
                  ) : null}
                  <button
                    type="button"
                    className="cl-btn"
                    onClick={() =>
                      askAI(
                        hit.kind === "document"
                          ? tx(`${query}\n\nจากเอกสาร "${hit.title}":\n${(hit.text || hit.excerpt).slice(0, 600)}`, `${query}\n\nFrom the document "${hit.title}":\n${(hit.text || hit.excerpt).slice(0, 600)}`)
                          : tx(`${query}\n(จาก "${hit.title}")`, `${query}\n(from "${hit.title}")`),
                      )
                    }
                  >
                    <Sparkles size={14} aria-hidden />
                    {tx("ถาม AI ต่อ", "Ask AI")}
                  </button>
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}

const STATE_LABEL: Record<LearnedFileState, [string, string]> = {
  ready: ["พร้อมใช้", "Ready"],
  learning: ["กำลังเรียนรู้", "Learning"],
  flagged: ["ต้องตรวจสอบ", "Needs check"],
  failed: ["อ่านไม่สำเร็จ", "Failed"],
};

export function LearnedList({ status, onChanged }: { status: KnowledgeStatus; onChanged: (res: KnowledgeResponse) => void }) {
  const { tx, when, locale } = useTx();
  const [forgetting, setForgetting] = useState<LearnedFile | null>(null);
  const [note, setNote] = useState<string | null>(null);
  const forget = useMutation({
    mutationFn: (id: string) => forgetKnowledge(id),
    onSuccess: (res) => {
      onChanged(res);
      setForgetting(null);
    },
    onError: (err) => {
      setForgetting(null);
      setNote(
        err instanceof HttpError && err.status === 409
          ? tx("รอให้ AI เรียนรู้เสร็จก่อน แล้วลองอีกครั้ง", "Wait until learning finishes, then try again.")
          : tx("ลบไม่สำเร็จ ลองอีกครั้ง", "Could not remove it. Try again."),
      );
    },
  });
  const sourceOf = (f: LearnedFile) => f.source || tx("เพิ่มจากหน้านี้", "Added here");
  const files = status.files ?? [];
  const statusOf = (f: LearnedFile) => {
    const state = f.state ?? "ready";
    if (locale === "th" && f.status_th) return f.status_th;
    return tx(...STATE_LABEL[state]);
  };

  return (
    <section className="cl-card ak-learned" aria-labelledby="ak-learned-title" data-testid="knowledge-learned">
      <h2 id="ak-learned-title" className="ak-h2">
        {tx(`รายการเอกสารในคลังความรู้ (${files.length})`, `Knowledge documents (${files.length})`)}
      </h2>
      {note ? <p className="ak-muted">{note}</p> : null}
      <table className="cl-table ak-list">
        <thead>
          <tr>
            <th scope="col">{tx("ชื่อเอกสาร", "Document")}</th>
            <th scope="col" className="ak-col-wide">
              {tx("สถานะ", "Status")}
            </th>
            <th scope="col" className="ak-col-wide">
              {tx("วันที่", "Date")}
            </th>
            <th scope="col">
              <span className="sr-only">{tx("ลบ", "Remove")}</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {files.map((f) => {
            const state = f.state ?? "ready";
            const statusText = statusOf(f);
            return (
              <tr key={f.id} data-state={state}>
                <td>
                  <span className="ak-name">{f.name}</span>
                  <div className="ak-badges">
                    {f.kind_label?.includes("OCR ยังไม่ยืนยัน") ? (
                      <strong className="ak-reason" role="note">
                        {locale === "th" ? f.kind_label : f.kind_label.replace("OCR ยังไม่ยืนยัน", "Unverified OCR")}
                      </strong>
                    ) : f.kind_label ? <span className="ak-chip">{f.kind_label}</span> : null}
                    {f.role && f.role_th ? <span className="ak-chip is-role">{f.role_th}</span> : null}
                    <span className={`ak-badge is-${state} ak-meta-inline`}>{statusText}</span>
                    <span className="ak-muted ak-meta-inline">
                      {sourceOf(f)} · {when(f.updated_at)}
                    </span>
                  </div>
                  {f.reason_th ? (
                    <p className="ak-reason" role="note" data-testid={`knowledge-reason-${f.id}`}>
                      {f.reason_th}
                    </p>
                  ) : null}
                </td>
                <td className="ak-col-wide">
                  <span className={`ak-badge is-${state}`}>{statusText}</span>
                </td>
                <td className="ak-col-wide">{when(f.updated_at)}</td>
                <td className="ak-remove">
                  <button type="button" className="cl-btn" onClick={() => setForgetting(f)} aria-label={tx(`ลบ ${f.name}`, `Remove ${f.name}`)}>
                    <Trash2 size={14} aria-hidden />
                    <span className="ak-remove-label" style={{ whiteSpace: "nowrap", flexShrink: 0 }}>{tx("ลบ", "Remove")}</span>
                  </button>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
      {status.documents > files.length ? (
        <p className="ak-muted">{tx(`แสดง ${files.length} รายการล่าสุด`, `Showing the latest ${files.length}`)}</p>
      ) : null}
      {forgetting ? (
        <Dialog title={tx(`ให้ AI ลืม "${forgetting.name}"?`, `Make the AI forget "${forgetting.name}"?`)} onClose={() => setForgetting(null)}>
          <p className="ak-muted">{tx("AI จะไม่ใช้เอกสารนี้ค้นหาหรือตอบคำถามอีก", "The AI will no longer search or answer from this document.")}</p>
          <div className="cl-row ak-dialog-actions">
            <button type="button" className="cl-btn" onClick={() => setForgetting(null)}>
              {tx("ยกเลิก", "Cancel")}
            </button>
            <button type="button" className="cl-btn cl-btn-primary" disabled={forget.isPending} onClick={() => forget.mutate(forgetting.id)} data-testid="knowledge-forget-confirm">
              {tx("ลบ", "Remove")}
            </button>
          </div>
        </Dialog>
      ) : null}
    </section>
  );
}

function Dialog({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  const { tx } = useTx();
  return (
    <ShellPortal><div className="cl-modal-backdrop" role="presentation" onClick={onClose} onKeyDown={(e) => e.key === "Escape" && onClose()}>
      <div className="cl-modal" role="dialog" aria-modal="true" aria-labelledby="ak-dialog-title" onClick={(e) => e.stopPropagation()}>
        <div className="cl-row ak-dialog-head">
          <h2 id="ak-dialog-title" className="ak-h2">
            {title}
          </h2>
          <button type="button" className="cl-btn" aria-label={tx("ปิด", "Close")} autoFocus onClick={onClose}>
            <X size={14} aria-hidden />
          </button>
        </div>
        {children}
      </div>
    </div></ShellPortal>
  );
}

function KnowledgeAdvanced() {
  const { tx } = useTx();
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const { session } = useAuthSession();
  const searchOpen = ["ai", "advanced-search-open", session?.org_id, session?.user_id, session?.session_id, session?.operating_site];
  const [open, setOpen] = useState(() => queryClient.getQueryData<boolean>(searchOpen) ?? false);
  const [tab, setTab] = useState<"factory" | "erp" | "search">(open ? "search" : "factory");
  function showTools(visible: boolean, next = tab) {
    queryClient.setQueryData(searchOpen, visible && next === "search");
    setOpen(visible);
    setTab(next);
  }
  const tabs: [typeof tab, string][] = [
    ["factory", tx("โรงงานข้อมูล", "AI data factory")],
    ["erp", tx("ข้อมูลระบบและที่มา", "ERP data and lineage")],
    ["search", tx("ค้นหาแบบละเอียด", "Detailed search")],
  ];
  return (
    <details className="cl-card ak-advanced" data-testid="knowledge-advanced" open={open} onToggle={(e) => showTools(e.currentTarget.open)}>
      <summary>
        <SlidersHorizontal size={14} aria-hidden style={{ marginRight: 8 }} />
        {tx("เครื่องมือโรงงาน / Ops", "Factory tools / Ops")}
      </summary>
      {open ? (
        <div className="ak-advanced-body">
          <div className="cl-row" role="tablist" aria-label={tx("เครื่องมือโรงงาน", "Factory tools")}>
            {tabs.map(([id, label]) => (
              <button key={id} type="button" role="tab" aria-selected={tab === id} className={`cl-btn${tab === id ? " ak-tab-on" : ""}`} onClick={() => showTools(true, id)}>
                {label}
              </button>
            ))}
          </div>
          <Suspense fallback={<div className="ak-muted">{t("loadingWorkspace")}</div>}>
            {tab === "factory" ? <LazyDataFactoryPanel /> : tab === "erp" ? <DataFactoryPage embedded /> : <LazyRagSearchPanel />}
          </Suspense>
        </div>
      ) : null}
    </details>
  );
}
