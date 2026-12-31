import { fetchJSON } from "./api";
import type { GraphViewEdge, GraphViewNode, GraphViewResult } from "../components/ai/dataFactoryClient";

export type LibrarySourceKind = "kb_article" | "knowledge_note" | "ocr_document" | "erp_record";
export type LibraryLinkRelation = "related" | "references" | "supersedes" | "derived_from" | "applies_to";

export interface LibraryItem {
  id: string;
  node_id: string;
  kind: LibrarySourceKind;
  title: string;
  subtitle?: string;
  category: string;
  subcategory?: string;
  acl_badge: string;
  embedded: boolean;
  chunk_count: number;
  updated_at: string;
  href?: string;
}

export interface LibrarySubcategory {
  name: string;
  count: number;
}

export interface LibraryLockedSource {
  id: string;
  title_th: string;
  title_en: string;
  reason_th: string;
  reason_en: string;
}

export interface LibraryCategory {
  id: string;
  title_th: string;
  title_en: string;
  description_th: string;
  description_en: string;
  total_sources: number;
  embedded_sources: number;
  vector_coverage_pct: number;
  last_synced_at?: string;
  acl_badge: string;
  acl_label_th: string;
  acl_label_en: string;
  locked: boolean;
  subcategories?: LibrarySubcategory[];
  locked_sources?: LibraryLockedSource[];
  items: LibraryItem[];
}

export interface LibraryCategoriesResponse {
  categories: LibraryCategory[];
  summary: {
    total_sources: number;
    embedded_sources: number;
    vector_coverage_pct: number;
    can_edit_links: boolean;
    surface_mode: string;
  };
}

export interface LibraryGraphNode extends GraphViewNode {
  source_id?: string;
  category?: string;
  acl_badge?: string;
}

export interface LibraryGraphEdge extends GraphViewEdge {
  id?: string;
  manual?: boolean;
}

export interface LibraryGraphResult extends GraphViewResult {
  nodes: LibraryGraphNode[];
  edges: LibraryGraphEdge[];
  mode: "macro" | "category" | "ego";
}

export interface LibraryChunkSummary {
  id: string;
  ordinal: number;
  span_start: number;
  span_end: number;
  preview: string;
  embedding_model?: string;
  status: "embedded" | "pending";
}

export interface LibraryEdgeRef {
  link_id?: string;
  node_id: string;
  kind: LibrarySourceKind;
  source_id: string;
  label: string;
  relation: string;
  manual: boolean;
}

export interface LibraryVectorNeighbor {
  node_id: string;
  kind: LibrarySourceKind;
  source_id: string;
  title: string;
  score: number;
  excerpt: string;
}

export interface LibraryNodeDetail {
  node: {
    id: string;
    source_id: string;
    kind: LibrarySourceKind;
    type: string;
    title: string;
    category: string;
    subcategory?: string;
    summary?: string;
    acl_badge: string;
    acl_detail_th: string;
    acl_detail_en: string;
    href?: string;
    updated_at: string;
    can_edit_links: boolean;
  };
  chunks: LibraryChunkSummary[];
  incoming: LibraryEdgeRef[];
  outgoing: LibraryEdgeRef[];
  vector_neighbors: LibraryVectorNeighbor[];
}

export function fetchLibraryCategories() {
  return fetchJSON<LibraryCategoriesResponse>("/api/v2/library/categories");
}

export function fetchLibraryGraph(opts: { category?: string; egoId?: string; hops?: number; limit?: number } = {}) {
  const params = new URLSearchParams();
  if (opts.category) params.set("category", opts.category);
  if (opts.egoId) params.set("ego_id", opts.egoId);
  if (opts.hops) params.set("hops", String(opts.hops));
  if (opts.limit) params.set("limit", String(opts.limit));
  const qs = params.toString();
  return fetchJSON<LibraryGraphResult>(`/api/v2/library/graph${qs ? `?${qs}` : ""}`);
}

export function fetchLibraryNode(kind: LibrarySourceKind, id: string) {
  const params = new URLSearchParams({ kind, id });
  return fetchJSON<LibraryNodeDetail>(`/api/v2/library/node?${params.toString()}`);
}

export function createLibraryLink(input: {
  src_kind: LibrarySourceKind;
  src_id: string;
  dst_kind: LibrarySourceKind;
  dst_id: string;
  relation: LibraryLinkRelation;
}) {
  return fetchJSON<{ link: { id: string } }>("/api/v2/library/links", {
    method: "POST",
    body: JSON.stringify(input),
  });
}

export function deleteLibraryLink(id: string) {
  return fetchJSON<{ deleted: boolean; id: string }>(`/api/v2/library/links?id=${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}
