import { useIsMutating, useMutation, useQuery, useQueryClient, type Mutation } from "@tanstack/react-query";
import { ExternalLink, GitBranch, Layers, Link2, RefreshCw, ShieldCheck, Sparkles, Unlink, X } from "lucide-react";
import { ShellPortal } from "../Portal";
import { useEffect, useId, useLayoutEffect, useState, type FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { useAccess } from "../AuthGate";
import { HttpError } from "../../lib/api";
import { retryKnowledge } from "../../lib/aiKnowledge";
import { useI18n, type RouteKey } from "../../lib/i18n";
import {
  createLibraryLink,
  deleteLibraryLink,
  fetchLibraryNode,
  type LibraryItem,
  type LibraryLinkRelation,
  type LibraryNodeDetail,
  type LibrarySourceKind,
} from "../../lib/libraryApi";

const RELATIONS: { value: LibraryLinkRelation; th: string; en: string }[] = [
  { value: "related", th: "เกี่ยวข้องกับ", en: "Related to" },
  { value: "references", th: "อ้างอิงถึง", en: "References" },
  { value: "supersedes", th: "แทนที่ฉบับเดิม", en: "Supersedes" },
  { value: "derived_from", th: "ต่อยอดจาก", en: "Derived from" },
  { value: "applies_to", th: "ใช้บังคับกับ", en: "Applies to" },
];

function askAI(prompt: string) {
  window.dispatchEvent(new CustomEvent("obserp:ask-ai", { detail: { prompt } }));
}

function sourcePage({ kind, source_id, href }: LibraryNodeDetail["node"]) {
  switch (kind) {
    case "kb_article": return href === `/ai?article=${source_id}` ? "/ai" : undefined;
    case "knowledge_note": return href === "/notes" ? "/notes" : undefined;
    case "ocr_document": return href === "/ocr" ? "/ocr" : undefined;
    case "erp_record": return (["/finance", "/quotes", "/purchases", "/data-factory"] as const).find(path => path === href);
  }
}

export interface LibraryInspectorTarget {
  kind: LibrarySourceKind;
  id: string;
}

const connectKey = ({ kind, id }: LibraryInspectorTarget) => ["library", "connect", kind, id];

// Switching sources keeps the inspection open. Closing it retires feedback, not the writes.
export function useDismissedLinks(inspecting: boolean) {
  const client = useQueryClient();
  const [dismissed] = useState(() => new WeakSet<Mutation>());
  useLayoutEffect(() => {
    if (inspecting) return;
    const pending = client.getMutationCache().findAll({ mutationKey: ["library", "connect"], status: "pending" });
    for (const request of pending) dismissed.add(request);
  }, [client, dismissed, inspecting]);
  return dismissed;
}

export function LibraryInspectorDrawer({
  target,
  dismissedLinks,
  allItems,
  canReindex,
  onSelect,
  onClose,
}: {
  target: LibraryInspectorTarget;
  dismissedLinks?: WeakSet<Mutation>;
  allItems: LibraryItem[];
  canReindex: boolean;
  onSelect: (next: LibraryInspectorTarget) => void;
  onClose: () => void;
}) {
  const { locale, routeTitle } = useI18n();
  const th = locale === "th";
  const tx = (a: string, b: string) => (th ? a : b);
  const queryClient = useQueryClient();
  const { canPath } = useAccess();

  const [mobile, setMobile] = useState(() => typeof window !== "undefined" && window.innerWidth <= 900);
  useEffect(() => {
    const resize = () => setMobile(window.innerWidth <= 900);
    window.addEventListener("resize", resize);
    return () => window.removeEventListener("resize", resize);
  }, []);

  const [tab, setTab] = useState<"overview" | "vectors" | "relations">("overview");
  const [notice, setNotice] = useState<string | { link: "success" | "error" }>("");

  const matchesTarget = (detail: LibraryNodeDetail) => detail?.node?.kind === target.kind &&
    detail.node.source_id === target.id && detail.node.id === `${target.kind}:${target.id}`;
  const detailQuery = useQuery({
    queryKey: ["library", "node", target.kind, target.id],
    queryFn: async () => {
      const detail = await fetchLibraryNode(target.kind, target.id);
      // Library responses are persisted. Reject an unrelated node before it enters the cache.
      if (!matchesTarget(detail)) throw new Error("Unexpected library node");
      return detail;
    },
    staleTime: 0,
    retry: false,
  });

  const invalidateGraph = () => {
    void queryClient.invalidateQueries({ queryKey: ["library", "node", target.kind, target.id] });
    void queryClient.invalidateQueries({ queryKey: ["library", "graph"] });
    void queryClient.invalidateQueries({ queryKey: ["library", "categories"] });
  };

  const unlinkMut = useMutation({
    mutationFn: (linkId: string) => deleteLibraryLink(linkId),
    onSuccess: () => {
      setNotice(tx("ยกเลิกความสัมพันธ์แล้ว", "Relationship unlinked."));
      invalidateGraph();
    },
    onError: () => setNotice(tx("ยกเลิกความสัมพันธ์ไม่สำเร็จ", "Could not remove link.")),
  });

  const reindexMut = useMutation({
    mutationFn: retryKnowledge,
    onSuccess: () => {
      setNotice(tx("ส่งคำสั่งสร้างดัชนีเวกเตอร์ใหม่แล้ว", "Re-index requested."));
      invalidateGraph();
    },
    onError: () => setNotice(tx("ไม่สามารถสั่ง Re-index ได้ในขณะนี้", "Re-index could not be started.")),
  });

  const result = detailQuery.data;
  const data = !detailQuery.isError && result && matchesTarget(result) ? result : undefined;
  const canConnect = data?.node.can_edit_links;
  // Listen only for live results. The editor unmounts on tab changes and the drawer is keyed by source.
  useLayoutEffect(() => {
    const cache = queryClient.getMutationCache();
    const mutationKey = connectKey(target);
    if (!canConnect) {
      for (const request of cache.findAll({ mutationKey, status: "pending" })) dismissedLinks?.add(request);
      setNotice(current => typeof current === "string" ? current : "");
      return;
    }
    return cache.subscribe(event => {
      if (event.type !== "updated" || (event.action.type !== "success" && event.action.type !== "error")) return;
      // A request removed when the workspace was cleared can still finish.
      if (dismissedLinks?.has(event.mutation) || !cache.findAll({ mutationKey, exact: true }).includes(event.mutation)) return;
      setNotice({ link: event.action.type });
    });
  }, [canConnect, dismissedLinks, queryClient, target.kind, target.id]);
  const message = typeof notice === "string" ? notice : canConnect && {
    success: tx("เชื่อมความสัมพันธ์แล้ว", "Relationship linked."),
    error: tx("เชื่อมความสัมพันธ์ไม่สำเร็จ ตรวจสอบสิทธิ์หรือรายการซ้ำ", "Could not create link. Check permissions or duplicates."),
  }[notice.link];
  const page = data && sourcePage(data.node);
  const destination = page && page !== "/ai" ? routeTitle(page.slice(1) as RouteKey) : undefined;
  const error = detailQuery.error;
  const temporary = detailQuery.isError && (!(error instanceof HttpError) || error.status >= 500 || error.status === 408 || error.status === 429);
  const node = data?.node ?? (detailQuery.isLoading ? allItems.find(it => it.kind === target.kind && it.id === target.id) : undefined);

  const drawer = (
    <aside
      className="cl-card ak-inspector"
      style={mobile ? { paddingTop: 0, background: "var(--card)" } : { position: "sticky", top: 16 }}
      aria-label={tx("ตัวตรวจสอบรายละเอียดโหนด", "Knowledge node inspector")}
      data-testid="library-inspector"
    >
      <div className="ak-inspector-head" style={mobile ? {
        position: "sticky", top: 0, zIndex: 1, background: "var(--card)", alignItems: "center",
        paddingBlock: "calc(12px + env(safe-area-inset-top, 0px)) 12px",
      } : undefined}>
        {mobile && <button type="button" className="cl-btn shrink-0" onClick={onClose}>{tx("← กลับ", "← Back")}</button>}
        <div className="ak-inspector-title-wrap">
          <span className="ak-muted">{tx("กำลังดูรายละเอียด", "Inspecting")}</span>
          <strong className="ak-inspector-title">{node?.title || tx("รายละเอียดเอกสาร", "Node details")}</strong>
          {node?.subcategory ? <span className="ak-chip">{node.subcategory}</span> : null}
        </div>
        <button type="button" className="cl-btn" onClick={onClose} aria-label={tx("ปิดตัวตรวจสอบ", "Close inspector")} data-testid="library-inspector-close">
          <X size={14} aria-hidden />
        </button>
      </div>

      <div className="cl-row ak-inspector-tabs" role="tablist" aria-label={tx("แท็บตัวตรวจสอบ", "Inspector tabs")}>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "overview"}
          className={`cl-btn${tab === "overview" ? " ak-tab-on" : ""}`}
          onClick={() => setTab("overview")}
          data-testid="inspector-tab-overview"
        >
          <ShieldCheck size={14} aria-hidden />
          {tx("ภาพรวม & สิทธิ์", "Overview")}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "vectors"}
          className={`cl-btn${tab === "vectors" ? " ak-tab-on" : ""}`}
          onClick={() => setTab("vectors")}
          data-testid="inspector-tab-vectors"
        >
          <Layers size={14} aria-hidden />
          {tx("เวกเตอร์ & Chunks", "Vectors")}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "relations"}
          className={`cl-btn${tab === "relations" ? " ak-tab-on" : ""}`}
          onClick={() => setTab("relations")}
          data-testid="inspector-tab-relations"
        >
          <GitBranch size={14} aria-hidden />
          {tx("ความสัมพันธ์", "Links")}
        </button>
      </div>

      {message ? (
        <p className="ak-muted" role="status" data-testid="inspector-notice">
          {message}
        </p>
      ) : null}

      {detailQuery.isFetching && !data ? (
        <p className="ak-muted" role="status">{tx("กำลังโหลดรายละเอียด…", "Loading node details…")}</p>
      ) : !data ? (
        <div className="ak-inspector-body">
          <p className="ak-muted" role="alert">
            {temporary
              ? tx("โหลดรายละเอียดไม่สำเร็จ โปรดลองใหม่", "Could not load details. Please retry.")
              : tx("ไม่พบเอกสารนี้หรือบัญชีของคุณไม่มีสิทธิ์เข้าถึง", "This node was not found or is outside your access scope.")}
          </p>
          <div className="cl-row">
            <button type="button" className="cl-btn" onClick={() => void detailQuery.refetch()}>{tx("ลองใหม่", "Retry")}</button>
            <button type="button" className="cl-btn" onClick={onClose}>{tx("ปิด", "Close")}</button>
          </div>
        </div>
      ) : tab === "overview" ? (
        <div className="ak-inspector-body" data-testid="inspector-overview">
          <div className="ak-acl-box">
            <span className="ak-chip is-role">
              <ShieldCheck size={12} aria-hidden /> {data.node.acl_badge}
            </span>
            <p className="ak-muted">{th ? data.node.acl_detail_th : data.node.acl_detail_en}</p>
          </div>
          {data.node.summary ? <p className="ak-inspector-summary">{data.node.summary}</p> : null}
          <div className="cl-row" style={{ flexWrap: "wrap", gap: 8 }}>
            <button
              type="button"
              className="cl-btn cl-btn-primary"
              onClick={() => askAI(tx(`สรุปและอธิบายเนื้อหาจาก "${data.node.title}"`, `Summarize and explain "${data.node.title}"`))}
              data-testid="inspector-ask-ai"
            >
              <Sparkles size={14} aria-hidden />
              {tx(`ถาม AI เกี่ยวกับ ${data.node.title}`, `Ask AI about ${data.node.title}`)}
            </button>
            {page && canPath(page) ? (
              <Link to={page} search={page === "/ai" ? { article: target.id } as never : undefined} className="cl-btn">
                <ExternalLink size={14} aria-hidden />
                {destination
                  ? tx(`เปิดรายการใน${destination} เพื่อค้นหา ${data.node.title}`, `Open the ${destination} list to find ${data.node.title}`)
                  : tx(`เปิดบทความ ${data.node.title}`, `Open article ${data.node.title}`)}
              </Link>
            ) : <span className="ak-muted">{tx("เปิดต้นทางไม่ได้ในพื้นที่ทำงานนี้", "The source cannot be opened in this workspace.")}</span>}
          </div>
        </div>
      ) : tab === "vectors" ? (
        <div className="ak-inspector-body" data-testid="inspector-vectors">
          <div className="cl-row" style={{ justifyContent: "space-between", flexWrap: "wrap" }}>
            <strong>{tx(`ชิ้นส่วนดัชนี (${data.chunks.length})`, `Indexed chunks (${data.chunks.length})`)}</strong>
            {canReindex ? (
              <button
                type="button"
                className="cl-btn"
                disabled={reindexMut.isPending}
                onClick={() => reindexMut.mutate()}
                data-testid="inspector-reindex"
              >
                <RefreshCw size={13} aria-hidden />
                {reindexMut.isPending ? tx("กำลังเริ่ม…", "Starting…") : tx("Re-index", "Re-index")}
              </button>
            ) : null}
          </div>
          {data.chunks.length === 0 ? (
            <p className="ak-muted">{tx("ยังไม่มี chunk ที่สร้างดัชนีสำหรับเอกสารนี้", "No indexed chunks for this source yet.")}</p>
          ) : (
            <ul className="ak-chunk-list">
              {data.chunks.map((c) => (
                <li key={c.id} className="ak-chunk-item">
                  <div className="cl-row" style={{ justifyContent: "space-between", gap: 6 }}>
                    <span className="ak-meta">
                      #{c.ordinal} · {c.span_start}–{c.span_end}
                    </span>
                    <span className={`ak-badge is-${c.status === "embedded" ? "ready" : "learning"}`}>
                      {c.status === "embedded" ? tx("ฝังเวกเตอร์แล้ว", "Embedded") : tx("รอฝังเวกเตอร์", "Pending")}
                    </span>
                  </div>
                  {c.embedding_model ? <span className="ak-chip">{c.embedding_model}</span> : null}
                  <p className="ak-chunk-preview">{c.preview}</p>
                </li>
              ))}
            </ul>
          )}

          <strong>{tx(`เพื่อนบ้านเวกเตอร์ Top-5 (${data.vector_neighbors.length})`, `Top-5 Vector Neighbors (${data.vector_neighbors.length})`)}</strong>
          {data.vector_neighbors.length === 0 ? (
            <p className="ak-muted">{tx("ยังไม่พบเอกสารใกล้เคียงในสิทธิ์ของคุณ", "No similar visible documents found.")}</p>
          ) : (
            <ul className="ak-neighbor-list" data-testid="inspector-vector-neighbors">
              {data.vector_neighbors.map((nb) => (
                <li key={nb.node_id}>
                  <button type="button" className="ak-neighbor-btn" onClick={() => onSelect({ kind: nb.kind, id: nb.source_id })}>
                    <strong style={{ overflowWrap: "anywhere" }}>{tx(`ดูรายละเอียด ${nb.title}`, `Inspect ${nb.title}`)}</strong>
                    <span className="ak-muted">{nb.excerpt}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      ) : (
        <div className="ak-inspector-body" data-testid="inspector-relations">
          <p className="ak-muted">
            {tx(
              "กราฟอาจนับการเชื่อมโยงกับหมวดหมู่ แผนก หรือรายการที่ใช้แท็กเดียวกันด้วย แท็บนี้แสดงเฉพาะลิงก์ขาออกและขาเข้าที่โหลดได้ ทั้งลิงก์ที่สร้างเองและลิงก์ระหว่างบันทึก จึงอาจมียอดต่างกัน",
              "The graph can also count connections to categories, departments and items with shared tags. This tab shows only the incoming and outgoing manual links and links between notes returned for this item, so the counts can differ.",
            )}
          </p>
          <strong>{tx(`เชื่อมออก (${data.outgoing.length})`, `Outgoing (${data.outgoing.length})`)}</strong>
          {data.outgoing.length === 0 ? (
            <p className="ak-muted">{tx("ยังไม่มีความสัมพันธ์ขาออก", "No outgoing links.")}</p>
          ) : (
            <ul className="ak-rel-list">
              {data.outgoing.map((e, i) => (
                <li key={`${e.node_id}-${e.relation}-${i}`} className="ak-rel-row">
                  <button type="button" className="ak-rel-jump" onClick={() => onSelect({ kind: e.kind, id: e.source_id })}>
                    <span style={{ overflowWrap: "anywhere" }}>{tx(`ดูรายละเอียด ${e.label}`, `Inspect ${e.label}`)}</span>
                    <span className="ak-chip">{e.relation}</span>
                  </button>
                  {e.manual && e.link_id && data.node.can_edit_links ? (
                    <button
                      type="button"
                      className="cl-btn"
                      disabled={unlinkMut.isPending}
                      onClick={() => unlinkMut.mutate(e.link_id!)}
                      aria-label={tx(`ยกเลิกเชื่อม ${e.label}`, `Unlink ${e.label}`)}
                      data-testid={`unlink-${e.link_id}`}
                    >
                      <Unlink size={13} aria-hidden />
                    </button>
                  ) : null}
                </li>
              ))}
            </ul>
          )}

          <strong>{tx(`เชื่อมเข้า (${data.incoming.length})`, `Incoming (${data.incoming.length})`)}</strong>
          {data.incoming.length === 0 ? (
            <p className="ak-muted">{tx("ยังไม่มีความสัมพันธ์ขาเข้า", "No incoming links.")}</p>
          ) : (
            <ul className="ak-rel-list">
              {data.incoming.map((e, i) => (
                <li key={`${e.node_id}-${e.relation}-${i}`} className="ak-rel-row">
                  <button type="button" className="ak-rel-jump" onClick={() => onSelect({ kind: e.kind, id: e.source_id })}>
                    <span style={{ overflowWrap: "anywhere" }}>{tx(`ดูรายละเอียด ${e.label}`, `Inspect ${e.label}`)}</span>
                    <span className="ak-chip">{e.relation}</span>
                  </button>
                  {e.manual && e.link_id && data.node.can_edit_links ? (
                    <button
                      type="button"
                      className="cl-btn"
                      disabled={unlinkMut.isPending}
                      onClick={() => unlinkMut.mutate(e.link_id!)}
                      aria-label={tx(`ยกเลิกเชื่อม ${e.label}`, `Unlink ${e.label}`)}
                    >
                      <Unlink size={13} aria-hidden />
                    </button>
                  ) : null}
                </li>
              ))}
            </ul>
          )}

          {data.node.can_edit_links ? (
            <LinkEditor key={data.node.id} target={target} allItems={allItems}
              tx={tx} setNotice={setNotice} invalidateGraph={invalidateGraph} />
          ) : null}
        </div>
      )}
    </aside>
  );
  return mobile ? <ShellPortal>{drawer}</ShellPortal> : drawer;
}

function LinkEditor({ target, allItems, tx, setNotice, invalidateGraph }: {
  target: LibraryInspectorTarget;
  allItems: LibraryItem[];
  tx: (th: string, en: string) => string;
  setNotice: (message: string) => void;
  invalidateGraph: () => void;
}) {
  const hintId = useId();
  const [filter, setFilter] = useState("");
  const [dstValue, setDstValue] = useState("");
  const [relation, setRelation] = useState<LibraryLinkRelation>("references");
  const term = filter.trim().toLowerCase();
  const candidates = allItems.filter(it => (it.kind !== target.kind || it.id !== target.id) &&
    (!term || it.title.toLowerCase().includes(term)));
  const destination = candidates.find(it => `${it.kind}:${it.id}` === dstValue);
  useEffect(() => {
    if (dstValue && !destination) setDstValue("");
  }, [dstValue, destination]);

  const queryClient = useQueryClient();
  const mutationKey = connectKey(target);
  const pending = useIsMutating({ mutationKey }) > 0;
  // Refresh the original source even after navigation. Only clear the submitting editor's draft.
  const connect = useMutation({ mutationKey, mutationFn: createLibraryLink, onSuccess: invalidateGraph });
  const onConnectSubmit = (e: FormEvent) => {
    e.preventDefault();
    if (!destination || queryClient.isMutating({ mutationKey })) return;
    setNotice("");
    connect.mutate({
      src_kind: target.kind, src_id: target.id,
      dst_kind: destination.kind, dst_id: destination.id, relation,
    }, { onSuccess: () => setDstValue("") });
  };

  const label = tx("ค้นหาปลายทางตามชื่อ", "Search targets by title");
  return (
    <div className="ak-link-form min-w-0">
      <strong>
        <Link2 size={14} aria-hidden /> {tx("เชื่อมความสัมพันธ์ใหม่", "Connect to another node")}
      </strong>
      <span id={hintId} className="ak-muted">
        {tx("ค้นหาเฉพาะชื่อรายการที่คุณดูได้และโหลดแล้ว", "Search only the titles of visible items already loaded.")}
      </span>
      <div className="cl-row">
        <input
          type="search"
          className="cl-input min-w-0"
          autoComplete="off"
          aria-label={label}
          placeholder={label}
          aria-describedby={hintId}
          value={filter}
          disabled={pending}
          onChange={e => setFilter(e.target.value)}
          onKeyDown={e => { if (e.key === "Enter") e.preventDefault(); }}
          data-testid="inspector-target-search"
        />
        <button type="button" className="cl-btn" disabled={!filter || pending} onClick={() => setFilter("")}
          aria-label={tx("ล้างคำค้นหาปลายทาง", "Clear target search")} data-testid="inspector-target-clear">
          {tx("ล้าง", "Clear")}
        </button>
      </div>
      {!candidates.length && (
        <span role="status" className="ak-muted">
          {term ? tx("ไม่พบชื่อที่ตรงกัน", "No matching titles.") : tx("ไม่มีปลายทางในรายการที่โหลดแล้ว", "No targets in the loaded items.")}
        </span>
      )}
      <form className="grid min-w-0 gap-2" onSubmit={onConnectSubmit} data-testid="inspector-connect-form">
        <select
          className="cl-input"
          value={relation}
          disabled={pending}
          onChange={e => setRelation(e.target.value as LibraryLinkRelation)}
          aria-label={tx("ประเภทความสัมพันธ์", "Relationship type")}
        >
          {RELATIONS.map(r => <option key={r.value} value={r.value}>{tx(r.th, r.en)}</option>)}
        </select>
        <select
          className="cl-input min-w-0"
          value={destination ? dstValue : ""}
          disabled={pending || !candidates.length}
          onChange={e => setDstValue(e.target.value)}
          aria-label={tx("เลือกเอกสารปลายทาง", "Select target node")}
        >
          <option value="">{tx("เลือกเอกสารปลายทาง…", "Choose a visible target…")}</option>
          {candidates.map(it => <option key={it.node_id} value={`${it.kind}:${it.id}`}>{it.title}</option>)}
        </select>
        <button type="submit" className="cl-btn cl-btn-primary" disabled={!destination || pending} data-testid="inspector-connect-btn">
          <Link2 size={14} aria-hidden />
          {pending ? tx("กำลังเชื่อม…", "Connecting…") : tx("เชื่อมโยง", "Connect")}
        </button>
      </form>
    </div>
  );
}
