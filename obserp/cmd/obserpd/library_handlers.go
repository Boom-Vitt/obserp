package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

// Item #334 Slice 2: PostgreSQL RLS-backed Data Library, Vector Coverage & Knowledge Graph API.
// Hard invariant: every read and write runs through rt.erpStore.Read / rt.erpStore.Write as the
// signed-in caller (SECURITY INVOKER + PostgreSQL RLS). Admin-only SQLite graph stores, kb_indexer
// counts, and medical/health records are never queried or exposed here.

const (
	libKindKBArticle = "kb_article"
	libKindNote      = "knowledge_note"
	libKindOCR       = "ocr_document"
	libKindERP       = "erp_record"
)

var (
	libValidKinds              = []string{libKindKBArticle, libKindNote, libKindOCR, libKindERP}
	libValidRelations          = []string{"related", "references", "supersedes", "derived_from", "applies_to"}
	libraryNodeNeighborTimeout = 2500 * time.Millisecond
)

type libraryItem struct {
	ID          string `json:"id"`
	NodeID      string `json:"node_id"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Subtitle    string `json:"subtitle,omitempty"`
	Category    string `json:"category"`
	Subcategory string `json:"subcategory,omitempty"`
	ACLBadge    string `json:"acl_badge"`
	Embedded    bool   `json:"embedded"`
	ChunkCount  int    `json:"chunk_count"`
	UpdatedAt   string `json:"updated_at"`
	Href        string `json:"href,omitempty"`
}

type librarySubcategory struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type libraryLockedSource struct {
	ID       string `json:"id"`
	TitleTH  string `json:"title_th"`
	TitleEN  string `json:"title_en"`
	ReasonTH string `json:"reason_th"`
	ReasonEN string `json:"reason_en"`
}

type libraryCategory struct {
	ID                string                `json:"id"`
	TitleTH           string                `json:"title_th"`
	TitleEN           string                `json:"title_en"`
	DescriptionTH     string                `json:"description_th"`
	DescriptionEN     string                `json:"description_en"`
	TotalSources      int                   `json:"total_sources"`
	EmbeddedSources   int                   `json:"embedded_sources"`
	VectorCoveragePct int                   `json:"vector_coverage_pct"`
	LastSyncedAt      string                `json:"last_synced_at,omitempty"`
	ACLBadge          string                `json:"acl_badge"`
	ACLLabelTH        string                `json:"acl_label_th"`
	ACLLabelEN        string                `json:"acl_label_en"`
	Locked            bool                  `json:"locked"`
	Subcategories     []librarySubcategory  `json:"subcategories,omitempty"`
	LockedSources     []libraryLockedSource `json:"locked_sources,omitempty"`
	Items             []libraryItem         `json:"items"`
}

type libraryCategoriesResponse struct {
	Categories []libraryCategory `json:"categories"`
	Summary    struct {
		TotalSources      int    `json:"total_sources"`
		EmbeddedSources   int    `json:"embedded_sources"`
		VectorCoveragePct int    `json:"vector_coverage_pct"`
		CanEditLinks      bool   `json:"can_edit_links"`
		SurfaceMode       string `json:"surface_mode"`
	} `json:"summary"`
}

type libraryGraphNode struct {
	ID        string `json:"id"`
	SourceID  string `json:"source_id,omitempty"`
	Kind      string `json:"kind"`
	Type      string `json:"type"`
	Label     string `json:"label"`
	Path      string `json:"path,omitempty"`
	Summary   string `json:"summary,omitempty"`
	Category  string `json:"category,omitempty"`
	ACLBadge  string `json:"acl_badge,omitempty"`
	Degree    int    `json:"degree"`
	UpdatedAt string `json:"updated_at"`
}

type libraryGraphEdge struct {
	ID        string  `json:"id,omitempty"`
	Src       string  `json:"src"`
	Dst       string  `json:"dst"`
	Relation  string  `json:"relation"`
	Weight    float64 `json:"weight"`
	Manual    bool    `json:"manual,omitempty"`
	UpdatedAt string  `json:"updated_at"`
}

type libraryGraphResponse struct {
	Nodes []libraryGraphNode `json:"nodes"`
	Edges []libraryGraphEdge `json:"edges"`
	Total int                `json:"total"`
	Mode  string             `json:"mode"`
}

type libraryChunkSummary struct {
	ID             string `json:"id"`
	Ordinal        int    `json:"ordinal"`
	SpanStart      int    `json:"span_start"`
	SpanEnd        int    `json:"span_end"`
	Preview        string `json:"preview"`
	EmbeddingModel string `json:"embedding_model,omitempty"`
	Status         string `json:"status"`
}

type libraryEdgeRef struct {
	LinkID   string `json:"link_id,omitempty"`
	NodeID   string `json:"node_id"`
	Kind     string `json:"kind"`
	SourceID string `json:"source_id"`
	Label    string `json:"label"`
	Relation string `json:"relation"`
	Manual   bool   `json:"manual"`
}

type libraryVectorNeighbor struct {
	NodeID   string  `json:"node_id"`
	Kind     string  `json:"kind"`
	SourceID string  `json:"source_id"`
	Title    string  `json:"title"`
	Score    float64 `json:"score"`
	Excerpt  string  `json:"excerpt"`
}

type libraryNodeDetailResponse struct {
	Node struct {
		ID           string `json:"id"`
		SourceID     string `json:"source_id"`
		Kind         string `json:"kind"`
		Type         string `json:"type"`
		Title        string `json:"title"`
		Category     string `json:"category"`
		Subcategory  string `json:"subcategory,omitempty"`
		Summary      string `json:"summary,omitempty"`
		ACLBadge     string `json:"acl_badge"`
		ACLDetailTH  string `json:"acl_detail_th"`
		ACLDetailEN  string `json:"acl_detail_en"`
		Href         string `json:"href,omitempty"`
		UpdatedAt    string `json:"updated_at"`
		CanEditLinks bool   `json:"can_edit_links"`
	} `json:"node"`
	Chunks          []libraryChunkSummary   `json:"chunks"`
	Incoming        []libraryEdgeRef        `json:"incoming"`
	Outgoing        []libraryEdgeRef        `json:"outgoing"`
	VectorNeighbors []libraryVectorNeighbor `json:"vector_neighbors"`
}

type chunkCoverage struct {
	chunks   int
	embedded int
	latestAt string
}

type librarySnapshot struct {
	nodes         map[string]libraryGraphNode
	itemByNode    map[string]libraryItem
	kbRows        []erpwire.Row
	noteRows      []erpwire.Row
	ocrRows       []erpwire.Row
	ocrQueueRows  []erpwire.Row
	erpRows       []erpwire.Row
	deptRows      []erpwire.Row
	aclBySource   map[string]string
	noteLinks     []erpwire.Row
	manualLinks   []erpwire.Row
	chunkStats    map[string]*chunkCoverage
	erpVisible    bool
	canEditLinks  bool
}

func (rt *daemonRuntime) canEditLibraryLinks(actor erpwire.Actor) bool {
	return isInboxStaffRole(actor.Role()) || actor.HasPermission("kb:author") || actor.HasPermission("kb:admin")
}

func canonicalLibKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "kb_article", "article":
		return libKindKBArticle
	case "knowledge_note", "note":
		return libKindNote
	case "ocr_document", "ocr":
		return libKindOCR
	case "erp_record", "invoice", "quote", "purchase_order", "data_factory_run":
		return libKindERP
	default:
		return ""
	}
}

func libNodeID(kind, sourceID string) string {
	return kind + ":" + sourceID
}

func splitLibNodeID(raw string) (string, string) {
	parts := strings.SplitN(strings.TrimSpace(raw), ":", 2)
	if len(parts) != 2 {
		return "", ""
	}
	return canonicalLibKind(parts[0]), strings.TrimSpace(parts[1])
}

func libChunkKey(sourceKind, sourceID string) string {
	return canonicalLibKind(sourceKind) + ":" + sourceID
}

func hasVoiceKBTag(row erpwire.Row) bool {
	for _, tag := range parseStringSlice(row["tags"]) {
		if strings.EqualFold(strings.TrimSpace(tag), "voice-kb") {
			return true
		}
	}
	slug := strings.ToLower(stringValue(row["slug"]))
	return strings.Contains(slug, "voice-kb")
}

func safeSelectRows(ctx context.Context, tx erpwire.ReadTx, q erpwire.Select) []erpwire.Row {
	sel, err := tx.Select(ctx, q)
	if err != nil {
		return nil
	}
	return sel.Rows
}

func rowTimestamp(row erpwire.Row) string {
	for _, k := range []string{"updated_at", "created_at"} {
		if v := strings.TrimSpace(stringValue(row[k])); v != "" {
			return v
		}
	}
	return ""
}

func maxTimestamp(a, b string) string {
	if b > a {
		return b
	}
	return a
}

func truncateRunes(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return strings.TrimSpace(string(r[:maxLen])) + "…"
}

func intValue(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int32:
		return int(n)
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	case string:
		i, _ := strconv.Atoi(strings.TrimSpace(n))
		return i
	default:
		return 0
	}
}

var errDuplicateLibraryLink = errors.New("duplicate_library_link")

func isPGUniqueViolation(err error) bool {
	var db interface{ SQLState() string }
	return errors.As(err, &db) && db.SQLState() == "23505"
}

func parseFloat32Slice(v any) []float32 {
	switch vec := v.(type) {
	case []float32:
		if len(vec) == 0 {
			return nil
		}
		out := make([]float32, len(vec))
		for i, f := range vec {
			if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
				return nil
			}
			out[i] = f
		}
		return out
	case []float64:
		if len(vec) == 0 {
			return nil
		}
		out := make([]float32, len(vec))
		for i, f := range vec {
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return nil
			}
			out[i] = float32(f)
		}
		return out
	case []any:
		if len(vec) == 0 {
			return nil
		}
		out := make([]float32, len(vec))
		for i, item := range vec {
			var f float64
			switch n := item.(type) {
			case float64:
				f = n
			case float32:
				f = float64(n)
			case json.Number:
				parsed, err := n.Float64()
				if err != nil {
					return nil
				}
				f = parsed
			case int:
				f = float64(n)
			case int64:
				f = float64(n)
			default:
				return nil
			}
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return nil
			}
			out[i] = float32(f)
		}
		return out
	default:
		return nil
	}
}

func (rt *daemonRuntime) loadLibrarySnapshot(ctx context.Context, tx erpwire.ReadTx, actor erpwire.Actor) *librarySnapshot {
	orgID := actor.OrgID()
	snap := &librarySnapshot{
		nodes:        make(map[string]libraryGraphNode),
		itemByNode:   make(map[string]libraryItem),
		aclBySource:  make(map[string]string),
		chunkStats:   make(map[string]*chunkCoverage),
		erpVisible:   rt.surfaceMode != "harness",
		canEditLinks: rt.canEditLibraryLinks(actor),
	}

	// 1. Chunk coverage (STRICTLY caller-visible chunks via knowledge_chunks RLS).
	chunks := safeSelectRows(ctx, tx, erpwire.Select{
		Table:   "knowledge_chunks",
		Columns: []string{"id", "source_kind", "source_id", "embedding_model", "created_at"},
		Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: orgID}},
		Limit:   2000,
	})
	for _, c := range chunks {
		key := libChunkKey(stringValue(c["source_kind"]), stringValue(c["source_id"]))
		if strings.HasPrefix(key, ":") {
			continue
		}
		st := snap.chunkStats[key]
		if st == nil {
			st = &chunkCoverage{}
			snap.chunkStats[key] = st
		}
		st.chunks++
		if strings.TrimSpace(stringValue(c["embedding_model"])) != "" {
			st.embedded++
		}
		st.latestAt = maxTimestamp(st.latestAt, stringValue(c["created_at"]))
	}

	// 2. Document ACLs (only rows visible to caller).
	acls := safeSelectRows(ctx, tx, erpwire.Select{
		Table:   "knowledge_document_acls",
		Columns: []string{"source_kind", "source_id", "visibility"},
		Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: orgID}},
		Limit:   1000,
	})
	for _, a := range acls {
		key := libChunkKey(stringValue(a["source_kind"]), stringValue(a["source_id"]))
		if !strings.HasPrefix(key, ":") {
			snap.aclBySource[key] = stringValue(a["visibility"])
		}
	}

	// 3. Departments (for macro topology & KB department grouping).
	snap.deptRows = safeSelectRows(ctx, tx, erpwire.Select{
		Table:   "org_departments",
		Columns: []string{"id", "name", "created_at"},
		Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: orgID}},
		Limit:   200,
	})
	deptName := make(map[string]string, len(snap.deptRows))
	for _, d := range snap.deptRows {
		id := stringValue(d["id"])
		name := strings.TrimSpace(stringValue(d["name"]))
		if id != "" && name != "" {
			deptName[id] = name
		}
	}

	// 4. KB Articles (SOP & Policies + Voice-KB tagged articles; published only to match RAG & link RLS).
	snap.kbRows = safeSelectRows(ctx, tx, erpwire.Select{
		Table:   "kb_articles",
		Columns: []string{"id", "title", "body", "category", "tags", "status", "confidentiality", "department_id", "updated_at", "created_at"},
		Where: []erpwire.Predicate{
			{Column: "org_id", Op: erpwire.Equal, Value: orgID},
			{Column: "status", Op: erpwire.Equal, Value: "published"},
		},
		Order: []erpwire.Order{{Column: "updated_at", Descending: true}, {Column: "id"}},
		Limit: 500,
	})
	for _, a := range snap.kbRows {
		id := stringValue(a["id"])
		if id == "" {
			continue
		}
		nid := libNodeID(libKindKBArticle, id)
		title := strings.TrimSpace(stringValue(a["title"]))
		if title == "" {
			title = id
		}
		sub := strings.TrimSpace(stringValue(a["category"]))
		if sub == "" {
			if dn := deptName[stringValue(a["department_id"])]; dn != "" {
				sub = dn
			} else {
				sub = "ทั่วไป"
			}
		}
		acl := strings.TrimSpace(stringValue(a["confidentiality"]))
		if acl == "" {
			acl = "general"
		}
		cat := "sop_policies"
		if hasVoiceKBTag(a) {
			cat = "voice_kb"
		}
		st := snap.chunkStats[nid]
		ts := rowTimestamp(a)
		node := libraryGraphNode{
			ID:        nid,
			SourceID:  id,
			Kind:      libKindKBArticle,
			Type:      "document",
			Label:     title,
			Path:      "/ai?article=" + id,
			Summary:   truncateRunes(stringValue(a["body"]), 180),
			Category:  cat,
			ACLBadge:  acl,
			UpdatedAt: ts,
		}
		snap.nodes[nid] = node
		snap.itemByNode[nid] = libraryItem{
			ID:          id,
			NodeID:      nid,
			Kind:        libKindKBArticle,
			Title:       title,
			Subtitle:    strings.TrimSpace(sub + " · " + stringValue(a["status"])),
			Category:    cat,
			Subcategory: sub,
			ACLBadge:    acl,
			Embedded:    st != nil && st.embedded > 0,
			ChunkCount:  chunkCountOf(st),
			UpdatedAt:   ts,
			Href:        "/ai?article=" + id,
		}
	}

	// 5. Knowledge Notes (Documents & Notes; fallback to fixture "notes" only if knowledge_notes empty).
	snap.noteRows = safeSelectRows(ctx, tx, erpwire.Select{
		Table:   "knowledge_notes",
		Columns: []string{"id", "slug", "title", "body", "kind", "visibility", "updated_at", "created_at"},
		Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: orgID}},
		Order:   []erpwire.Order{{Column: "updated_at", Descending: true}, {Column: "id"}},
		Limit:   500,
	})
	if len(snap.noteRows) == 0 && rt.memERP != nil {
		snap.noteRows = safeSelectRows(ctx, tx, erpwire.Select{
			Table:   "notes",
			Columns: []string{"id", "slug", "title", "body", "kind", "visibility", "updated_at", "created_at"},
			Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: orgID}},
			Limit:   500,
		})
	}
	for _, n := range snap.noteRows {
		id := stringValue(n["id"])
		if id == "" {
			continue
		}
		nid := libNodeID(libKindNote, id)
		title := strings.TrimSpace(stringValue(n["title"]))
		if title == "" {
			title = stringValue(n["slug"])
		}
		if title == "" {
			title = id
		}
		acl := snap.aclBySource[nid]
		if acl == "" {
			acl = strings.TrimSpace(stringValue(n["visibility"]))
		}
		if acl == "" {
			acl = "workspace"
		}
		cat := "documents_notes"
		if hasVoiceKBTag(n) {
			cat = "voice_kb"
		}
		st := snap.chunkStats[nid]
		ts := rowTimestamp(n)
		snap.nodes[nid] = libraryGraphNode{
			ID:        nid,
			SourceID:  id,
			Kind:      libKindNote,
			Type:      "document",
			Label:     title,
			Path:      "/notes",
			Summary:   truncateRunes(stringValue(n["body"]), 180),
			Category:  cat,
			ACLBadge:  acl,
			UpdatedAt: ts,
		}
		snap.itemByNode[nid] = libraryItem{
			ID:          id,
			NodeID:      nid,
			Kind:        libKindNote,
			Title:       title,
			Subtitle:    stringValue(n["kind"]),
			Category:    cat,
			Subcategory: stringValue(n["kind"]),
			ACLBadge:    acl,
			Embedded:    st != nil && st.embedded > 0,
			ChunkCount:  chunkCountOf(st),
			UpdatedAt:   ts,
			Href:        "/notes",
		}
	}

	// 6. Only accounting documents can enter the graph, never private assistant scans.
	snap.ocrRows = safeSelectRows(ctx, tx, erpwire.Select{
		Table:   "ocr_documents",
		Columns: []string{"id", "record_type", "record_id", "model", "page", "total_pages", "created_at"},
		Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: orgID}},
		Order:   []erpwire.Order{{Column: "created_at", Descending: true}, {Column: "id"}},
		Limit:   300,
	})
	snap.ocrQueueRows = safeSelectRows(ctx, tx, erpwire.Select{
		Table:   "ocr_review_queue",
		Columns: []string{"id", "name", "status", "created_at"},
		Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: orgID}},
		Limit:   200,
	})
	for _, o := range snap.ocrRows {
		id := stringValue(o["id"])
		if id == "" {
			continue
		}
		nid := libNodeID(libKindOCR, id)
		recType := strings.TrimSpace(stringValue(o["record_type"]))
		if recType == "" {
			recType = strings.TrimSpace(stringValue(o["doc_type"]))
		}
		if recType == "" {
			recType = "ocr"
		}
		title := strings.TrimSpace(stringValue(o["vendor_name"]))
		if title == "" {
			title = fmt.Sprintf("OCR %s (%s)", recType, id[:min(8, len(id))])
		}
		acl := snap.aclBySource[nid]
		if acl == "" {
			acl = "module_scoped"
		}
		st := snap.chunkStats[nid]
		ts := rowTimestamp(o)
		snap.nodes[nid] = libraryGraphNode{
			ID:        nid,
			SourceID:  id,
			Kind:      libKindOCR,
			Type:      "document",
			Label:     title,
			Path:      "/ocr",
			Summary:   recType,
			Category:  "ocr_documents",
			ACLBadge:  acl,
			UpdatedAt: ts,
		}
		snap.itemByNode[nid] = libraryItem{
			ID:          id,
			NodeID:      nid,
			Kind:        libKindOCR,
			Title:       title,
			Subtitle:    recType,
			Category:    "ocr_documents",
			Subcategory: recType,
			ACLBadge:    acl,
			Embedded:    st != nil && st.embedded > 0,
			ChunkCount:  chunkCountOf(st),
			UpdatedAt:   ts,
			Href:        "/ocr",
		}
	}

	// 7. ERP Knowledge Entities (invoices, quotes, purchase_orders, data_factory_runs).
	// Skipped in harness surface mode; medical/health records are NEVER queried.
	if snap.erpVisible {
		type erpSpec struct {
			table     string
			module    string
			columns   []string
			labelCol  string
			altCol    string
			statusCol string
			subLabel  string
			hrefBase  string
			chunkKind string
		}
		specs := []erpSpec{
			{table: "invoices", module: "finance", columns: []string{"id", "number", "status", "updated_at", "created_at"}, labelCol: "number", altCol: "invoice_number", statusCol: "status", subLabel: "invoice", hrefBase: "/finance", chunkKind: "invoice"},
			{table: "quotes", module: "quotes", columns: []string{"id", "number", "status", "updated_at", "created_at"}, labelCol: "number", altCol: "quote_number", statusCol: "status", subLabel: "quote", hrefBase: "/quotes", chunkKind: "quote"},
			{table: "purchase_orders", module: "purchases", columns: []string{"id", "number", "status", "updated_at", "created_at"}, labelCol: "number", altCol: "po_number", statusCol: "status", subLabel: "purchase_order", hrefBase: "/purchases", chunkKind: "purchase_order"},
			{table: "data_factory_runs", module: "import", columns: []string{"id", "file_name", "dataset", "state", "created_at"}, labelCol: "file_name", altCol: "dataset", statusCol: "state", subLabel: "data_factory_run", hrefBase: "/data-factory", chunkKind: "data_factory_run"},
		}
		for _, sp := range specs {
			if !rt.canReadModule(actor, sp.module) {
				continue
			}
			rows := safeSelectRows(ctx, tx, erpwire.Select{
				Table:   sp.table,
				Columns: sp.columns,
				Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: orgID}},
				Limit:   120,
			})
			for _, r := range rows {
				id := stringValue(r["id"])
				if id == "" {
					continue
				}
				nid := libNodeID(libKindERP, id)
				label := strings.TrimSpace(stringValue(r[sp.labelCol]))
				if label == "" {
					label = strings.TrimSpace(stringValue(r[sp.altCol]))
				}
				if label == "" {
					label = sp.subLabel + " " + id[:min(8, len(id))]
				}
				ts := rowTimestamp(r)
				st := snap.chunkStats[libNodeID(libKindERP, id)]
				if st == nil {
					st = snap.chunkStats[libChunkKey(sp.chunkKind, id)]
				}
				stText := strings.TrimSpace(stringValue(r[sp.statusCol]))
				if stText == "" && sp.statusCol != "status" {
					stText = strings.TrimSpace(stringValue(r["status"]))
				}
				summary := sp.subLabel
				if stText != "" {
					summary += " · " + stText
				}
				snap.erpRows = append(snap.erpRows, r)
				snap.nodes[nid] = libraryGraphNode{
					ID:        nid,
					SourceID:  id,
					Kind:      libKindERP,
					Type:      "erp_record",
					Label:     label,
					Path:      sp.hrefBase,
					Summary:   summary,
					Category:  "erp_entities",
					ACLBadge:  "module_scoped",
					UpdatedAt: ts,
				}
				snap.itemByNode[nid] = libraryItem{
					ID:          id,
					NodeID:      nid,
					Kind:        libKindERP,
					Title:       label,
					Subtitle:    sp.subLabel,
					Category:    "erp_entities",
					Subcategory: sp.subLabel,
					ACLBadge:    "module_scoped",
					Embedded:    st != nil && st.embedded > 0,
					ChunkCount:  chunkCountOf(st),
					UpdatedAt:   ts,
					Href:        sp.hrefBase,
				}
			}
		}
	}

	// 8. Visible relationship tables (note links + manual knowledge_graph_links).
	snap.noteLinks = safeSelectRows(ctx, tx, erpwire.Select{
		Table:   "knowledge_note_links",
		Columns: []string{"id", "source_note_id", "target_kind", "target_id", "display_label", "created_at"},
		Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: orgID}},
		Limit:   500,
	})
	snap.manualLinks = safeSelectRows(ctx, tx, erpwire.Select{
		Table:   "knowledge_graph_links",
		Columns: []string{"id", "src_kind", "src_id", "dst_kind", "dst_id", "relation", "created_at"},
		Where:   []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: orgID}},
		Limit:   1000,
	})

	return snap
}

func chunkCountOf(st *chunkCoverage) int {
	if st == nil {
		return 0
	}
	return st.chunks
}

func (rt *daemonRuntime) handleLibraryCategories(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.clock(), "")
	if !ok {
		return
	}
	var snap *librarySnapshot
	if err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		snap = rt.loadLibrarySnapshot(ctx, tx, actor)
		return nil
	}); err != nil {
		rpcutil.WriteError(w, err)
		return
	}

	type catDef struct {
		id, th, en, descTH, descEN, acl, aclTH, aclEN string
	}
	defs := []catDef{
		{
			id: "sop_policies", th: "นโยบายและคู่มือปฏิบัติงาน", en: "SOP & Policies",
			descTH: "บทความ คู่มือ และระเบียบปฏิบัติขององค์กร", descEN: "Knowledge base articles and standard operating procedures",
			acl: "role_department", aclTH: "กรองตามบทบาทและแผนก", aclEN: "Role & department RLS",
		},
		{
			id: "documents_notes", th: "เอกสารและบันทึกความรู้", en: "Uploaded Documents & Notes",
			descTH: "บันทึกภายในและเอกสารที่จำกัดสิทธิ์ตาม ACL", descEN: "Internal notes and ACL-governed documents",
			acl: "document_acl", aclTH: "สิทธิ์รายเอกสาร (Document ACL)", aclEN: "Per-document ACL",
		},
		{
			id: "ocr_documents", th: "เอกสารจากระบบ OCR", en: "OCR Documents",
			descTH: "เอกสารที่ถอดข้อความและรอตรวจทาน", descEN: "Scanned OCR documents and review queue",
			acl: "module_scoped", aclTH: "ตามสิทธิ์โมดูลเอกสาร", aclEN: "Documents module RLS",
		},
	}
	if snap.erpVisible {
		defs = append(defs, catDef{
			id: "erp_entities", th: "ข้อมูลเอนทิตีระบบ ERP", en: "ERP Knowledge Entities",
			descTH: "ใบแจ้งหนี้ ใบเสนอราคา ใบสั่งซื้อ และชุดนำเข้า (ล็อกเวชระเบียนเสมอ)", descEN: "Invoices, quotes, purchase orders, and data runs (medical records locked)",
			acl: "module_scoped", aclTH: "ตามสิทธิ์โมดูล ERP", aclEN: "ERP module RLS",
		})
	}
	defs = append(defs, catDef{
		id: "voice_kb", th: "ความรู้จากการถอดเสียง", en: "Voice-Captured Knowledge",
		descTH: "บทความที่สร้างจากเสียงโดยไม่เก็บไฟล์เสียงต้นฉบับ", descEN: "Articles captured via voice with zero-audio retention",
		acl: "zero_audio", aclTH: "ไม่เก็บไฟล์เสียง · กรองตามสิทธิ์", aclEN: "Zero audio · RLS filtered",
	})

	byCat := make(map[string][]libraryItem, len(defs))
	for _, it := range snap.itemByNode {
		byCat[it.Category] = append(byCat[it.Category], it)
	}

	var resp libraryCategoriesResponse
	resp.Summary.CanEditLinks = snap.canEditLinks
	resp.Summary.SurfaceMode = rt.surfaceMode
	if resp.Summary.SurfaceMode == "" {
		resp.Summary.SurfaceMode = "full"
	}

	for _, d := range defs {
		items := byCat[d.id]
		sort.Slice(items, func(i, j int) bool {
			if items[i].UpdatedAt != items[j].UpdatedAt {
				return items[i].UpdatedAt > items[j].UpdatedAt
			}
			return items[i].Title < items[j].Title
		})
		embedded := 0
		latest := ""
		subCounts := make(map[string]int)
		for _, it := range items {
			if it.Embedded {
				embedded++
			}
			latest = maxTimestamp(latest, it.UpdatedAt)
			if st := snap.chunkStats[it.NodeID]; st != nil {
				latest = maxTimestamp(latest, st.latestAt)
			}
			if it.Subcategory != "" {
				subCounts[it.Subcategory]++
			}
		}
		if d.id == "ocr_documents" && len(snap.ocrQueueRows) > 0 {
			subCounts["pending_review"] = len(snap.ocrQueueRows)
		}
		subs := make([]librarySubcategory, 0, len(subCounts))
		for name, cnt := range subCounts {
			subs = append(subs, librarySubcategory{Name: name, Count: cnt})
		}
		sort.Slice(subs, func(i, j int) bool {
			if subs[i].Count != subs[j].Count {
				return subs[i].Count > subs[j].Count
			}
			return subs[i].Name < subs[j].Name
		})

		total := len(items)
		pct := 0
		if total > 0 {
			pct = (embedded * 100) / total
		}
		capped := items
		if len(capped) > 80 {
			capped = capped[:80]
		}
		if capped == nil {
			capped = []libraryItem{}
		}
		cat := libraryCategory{
			ID:                d.id,
			TitleTH:           d.th,
			TitleEN:           d.en,
			DescriptionTH:     d.descTH,
			DescriptionEN:     d.descEN,
			TotalSources:      total,
			EmbeddedSources:   embedded,
			VectorCoveragePct: pct,
			LastSyncedAt:      latest,
			ACLBadge:          d.acl,
			ACLLabelTH:        d.aclTH,
			ACLLabelEN:        d.aclEN,
			Subcategories:     subs,
			Items:             capped,
		}
		if d.id == "erp_entities" {
			cat.LockedSources = []libraryLockedSource{{
				ID:       "health_records",
				TitleTH:  "เวชระเบียนและข้อมูลสุขภาพ",
				TitleEN:  "Medical & Health Records",
				ReasonTH: "ล็อกไว้เสมอตามนโยบายคุ้มครองข้อมูลสุขภาพ ไม่นำเข้าคลังหรือกราฟ",
				ReasonEN: "Always locked under clinical data protection and excluded from library & graph",
			}}
		}
		resp.Categories = append(resp.Categories, cat)
		resp.Summary.TotalSources += total
		resp.Summary.EmbeddedSources += embedded
	}
	if resp.Summary.TotalSources > 0 {
		resp.Summary.VectorCoveragePct = (resp.Summary.EmbeddedSources * 100) / resp.Summary.TotalSources
	}

	rpcutil.WriteJSON(w, http.StatusOK, resp)
}

func categoryHubMeta(id string) (string, string) {
	switch id {
	case "sop_policies":
		return "นโยบายและคู่มือปฏิบัติงาน", "SOP & Policies"
	case "documents_notes":
		return "เอกสารและบันทึกความรู้", "Uploaded Documents & Notes"
	case "ocr_documents":
		return "เอกสารจากระบบ OCR", "OCR Documents"
	case "erp_entities":
		return "ข้อมูลเอนทิตีระบบ ERP", "ERP Knowledge Entities"
	case "voice_kb":
		return "ความรู้จากการถอดเสียง", "Voice-Captured Knowledge"
	default:
		return id, id
	}
}

func (rt *daemonRuntime) handleLibraryGraph(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.clock(), "")
	if !ok {
		return
	}
	q := r.URL.Query()
	category := strings.TrimSpace(q.Get("category"))
	egoID := strings.TrimSpace(q.Get("ego_id"))
	if category != "" {
		if status, msg := screenRAGQuery(category); status != "" {
			rpcutil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": string(status), "message": msg})
			return
		}
	}
	limit := 180
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			limit = v
		}
	}
	if limit < 10 {
		limit = 10
	}
	if limit > 200 {
		limit = 200
	}

	var snap *librarySnapshot
	if err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		snap = rt.loadLibrarySnapshot(ctx, tx, actor)
		return nil
	}); err != nil {
		rpcutil.WriteError(w, err)
		return
	}

	// Build complete caller-visible topology graph first (all endpoints guaranteed caller-visible).
	allNodes := make(map[string]libraryGraphNode, len(snap.nodes)+len(snap.deptRows)+8)
	for id, n := range snap.nodes {
		allNodes[id] = n
	}
	catIDs := []string{"sop_policies", "documents_notes", "ocr_documents", "voice_kb"}
	if snap.erpVisible {
		catIDs = append(catIDs, "erp_entities")
	}
	for _, cid := range catIDs {
		th, _ := categoryHubMeta(cid)
		hubID := "category:" + cid
		allNodes[hubID] = libraryGraphNode{
			ID:       hubID,
			Kind:     "category",
			Type:     "category",
			Label:    th,
			Category: cid,
		}
	}
	for _, d := range snap.deptRows {
		did := stringValue(d["id"])
		name := strings.TrimSpace(stringValue(d["name"]))
		if did == "" || name == "" {
			continue
		}
		nid := "dept:" + did
		allNodes[nid] = libraryGraphNode{
			ID:        nid,
			SourceID:  did,
			Kind:      "department",
			Type:      "department",
			Label:     name,
			UpdatedAt: rowTimestamp(d),
		}
	}

	edgeSeen := make(map[string]struct{})
	allEdges := make([]libraryGraphEdge, 0, len(allNodes)*2)
	addEdge := func(e libraryGraphEdge) {
		if e.Src == "" || e.Dst == "" || e.Src == e.Dst {
			return
		}
		if _, okSrc := allNodes[e.Src]; !okSrc {
			return
		}
		if _, okDst := allNodes[e.Dst]; !okDst {
			return
		}
		key := e.Src + "\x00" + e.Dst + "\x00" + e.Relation
		if _, dup := edgeSeen[key]; dup {
			return
		}
		edgeSeen[key] = struct{}{}
		allEdges = append(allEdges, e)
	}

	// Prioritize authored relationships (manualLinks, noteLinks) before structural edges
	// so dense graphs hitting the 400-edge cap never drop user-curated links.
	// Manual knowledge_graph_links (RLS-filtered + verified both ends exist in caller-visible allNodes).
	for _, ml := range snap.manualLinks {
		sk := canonicalLibKind(stringValue(ml["src_kind"]))
		dk := canonicalLibKind(stringValue(ml["dst_kind"]))
		sid := stringValue(ml["src_id"])
		did := stringValue(ml["dst_id"])
		if sk == "" || dk == "" || sid == "" || did == "" {
			continue
		}
		addEdge(libraryGraphEdge{
			ID:        stringValue(ml["id"]),
			Src:       libNodeID(sk, sid),
			Dst:       libNodeID(dk, did),
			Relation:  stringValue(ml["relation"]),
			Weight:    1.5,
			Manual:    true,
			UpdatedAt: stringValue(ml["created_at"]),
		})
	}

	// Knowledge note links (both ends MUST be caller-visible in allNodes).
	for _, nl := range snap.noteLinks {
		if stringValue(nl["target_kind"]) != "note" {
			continue
		}
		src := libNodeID(libKindNote, stringValue(nl["source_note_id"]))
		dst := libNodeID(libKindNote, stringValue(nl["target_id"]))
		addEdge(libraryGraphEdge{
			ID:        stringValue(nl["id"]),
			Src:       src,
			Dst:       dst,
			Relation:  "references",
			Weight:    1.2,
			UpdatedAt: stringValue(nl["created_at"]),
		})
	}

	// Structural edges: source -> category hub, KB article -> department.
	for _, n := range snap.nodes {
		if n.Category != "" {
			addEdge(libraryGraphEdge{
				Src:       n.ID,
				Dst:       "category:" + n.Category,
				Relation:  "belongs_to",
				Weight:    1,
				UpdatedAt: n.UpdatedAt,
			})
		}
	}
	for _, a := range snap.kbRows {
		aid := stringValue(a["id"])
		did := stringValue(a["department_id"])
		if aid != "" && did != "" {
			addEdge(libraryGraphEdge{
				Src:       libNodeID(libKindKBArticle, aid),
				Dst:       "dept:" + did,
				Relation:  "owned_by",
				Weight:    1,
				UpdatedAt: rowTimestamp(a),
			})
		}
	}

	// Rare shared-tag structural hops between caller-visible KB articles (tags on 2..10 articles).
	tagMembers := make(map[string][]string)
	for _, a := range snap.kbRows {
		aid := stringValue(a["id"])
		if aid == "" {
			continue
		}
		nid := libNodeID(libKindKBArticle, aid)
		for _, tag := range parseStringSlice(a["tags"]) {
			t := strings.ToLower(strings.TrimSpace(tag))
			if t == "" || t == "voice-kb" {
				continue
			}
			tagMembers[t] = append(tagMembers[t], nid)
		}
	}
	for _, members := range tagMembers {
		if len(members) < 2 || len(members) > 10 {
			continue
		}
		sort.Strings(members)
		for i := 0; i < len(members)-1 && i < 6; i++ {
			addEdge(libraryGraphEdge{
				Src:      members[i],
				Dst:      members[i+1],
				Relation: "shared_tag",
				Weight:   0.8,
			})
		}
	}

	// Compute degree strictly over caller-visible edges (zero hidden-node degree leakage!).
	deg := make(map[string]int, len(allNodes))
	adj := make(map[string][]string, len(allNodes))
	for _, e := range allEdges {
		deg[e.Src]++
		deg[e.Dst]++
		adj[e.Src] = append(adj[e.Src], e.Dst)
		adj[e.Dst] = append(adj[e.Dst], e.Src)
	}
	for id, n := range allNodes {
		n.Degree = deg[id]
		allNodes[id] = n
	}

	// Resolve selection mode: ego, category, or macro topology.
	picked := make(map[string]struct{})
	mode := "macro"
	if egoID != "" {
		mode = "ego"
		resolved := egoID
		if _, exists := allNodes[resolved]; !exists {
			// Allow raw UUID match across visible nodes.
			for _, k := range libValidKinds {
				cand := libNodeID(k, egoID)
				if _, ok := allNodes[cand]; ok {
					resolved = cand
					break
				}
			}
		}
		if _, exists := allNodes[resolved]; exists {
			picked[resolved] = struct{}{}
			neighbors := append([]string(nil), adj[resolved]...)
			sort.Slice(neighbors, func(i, j int) bool {
				if deg[neighbors[i]] != deg[neighbors[j]] {
					return deg[neighbors[i]] > deg[neighbors[j]]
				}
				return neighbors[i] < neighbors[j]
			})
			maxExpand := min(80, limit-1)
			for i := 0; i < len(neighbors) && i < maxExpand; i++ {
				picked[neighbors[i]] = struct{}{}
			}
		}
	} else if category != "" {
		mode = "category"
		hub := "category:" + category
		if _, ok := allNodes[hub]; ok {
			picked[hub] = struct{}{}
		}
		var cands []libraryGraphNode
		for _, n := range allNodes {
			if n.Category == category && n.ID != hub {
				cands = append(cands, n)
			}
		}
		sort.Slice(cands, func(i, j int) bool {
			if cands[i].Degree != cands[j].Degree {
				return cands[i].Degree > cands[j].Degree
			}
			return cands[i].UpdatedAt > cands[j].UpdatedAt
		})
		for _, c := range cands {
			if len(picked) >= limit {
				break
			}
			picked[c.ID] = struct{}{}
			for _, nb := range adj[c.ID] {
				if len(picked) >= limit {
					break
				}
				picked[nb] = struct{}{}
			}
		}
	} else {
		// Macro topology: category hubs + departments + top visible hubs, <= 150 nodes / <= 400 edges.
		macroLimit := min(limit, 150)
		for _, cid := range catIDs {
			picked["category:"+cid] = struct{}{}
		}
		for _, d := range snap.deptRows {
			did := stringValue(d["id"])
			if did != "" && len(picked) < macroLimit {
				picked["dept:"+did] = struct{}{}
			}
		}
		var ranked []libraryGraphNode
		for id, n := range allNodes {
			if _, already := picked[id]; already {
				continue
			}
			ranked = append(ranked, n)
		}
		sort.Slice(ranked, func(i, j int) bool {
			if ranked[i].Degree != ranked[j].Degree {
				return ranked[i].Degree > ranked[j].Degree
			}
			if ranked[i].UpdatedAt != ranked[j].UpdatedAt {
				return ranked[i].UpdatedAt > ranked[j].UpdatedAt
			}
			return ranked[i].ID < ranked[j].ID
		})
		for _, n := range ranked {
			if len(picked) >= macroLimit {
				break
			}
			picked[n.ID] = struct{}{}
		}
	}

	outNodes := make([]libraryGraphNode, 0, len(picked))
	for id := range picked {
		outNodes = append(outNodes, allNodes[id])
	}
	sort.Slice(outNodes, func(i, j int) bool {
		if outNodes[i].Degree != outNodes[j].Degree {
			return outNodes[i].Degree > outNodes[j].Degree
		}
		return outNodes[i].ID < outNodes[j].ID
	})

	maxEdges := 400
	outEdges := make([]libraryGraphEdge, 0, min(len(allEdges), maxEdges))
	for _, e := range allEdges {
		if _, okS := picked[e.Src]; !okS {
			continue
		}
		if _, okD := picked[e.Dst]; !okD {
			continue
		}
		outEdges = append(outEdges, e)
		if len(outEdges) >= maxEdges {
			break
		}
	}

	rpcutil.WriteJSON(w, http.StatusOK, libraryGraphResponse{
		Nodes: outNodes,
		Edges: outEdges,
		Total: len(allNodes),
		Mode:  mode,
	})
}

func aclDetailStrings(badge string) (string, string) {
	switch badge {
	case "confidential":
		return "ลับเฉพาะกลุ่มผู้รับที่ระบุ (RLS)", "Confidential — explicit audience only (RLS)"
	case "internal":
		return "ภายในตามบทบาท/แผนก/สาขา (RLS)", "Internal — role, department, or branch scoped (RLS)"
	case "owner_private", "private":
		return "ส่วนตัวเฉพาะเจ้าของเอกสาร (RLS)", "Private — document owner only (RLS)"
	case "module_scoped":
		return "จำกัดตามสิทธิ์โมดูล (RLS)", "Restricted by ERP module permission (RLS)"
	default:
		return "ทุกคนในเวิร์กสเปซที่ได้รับสิทธิ์ (RLS)", "Workspace members permitted by RLS"
	}
}

func (rt *daemonRuntime) handleLibraryNode(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.clock(), "")
	if !ok {
		return
	}
	kind := canonicalLibKind(r.URL.Query().Get("kind"))
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if kind == "" && strings.Contains(id, ":") {
		kind, id = splitLibNodeID(id)
	}
	if kind == "" || uuid.Validate(id) != nil {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "invalid_node",
			"message": "Valid node kind and UUID are required.",
		})
		return
	}

	var resp libraryNodeDetailResponse
	var found bool
	var nid string
	var queryVec []float32
	var queryEmbedModel string
	var searchQuery string
	var visibleNodes map[string]libraryGraphNode
	if err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		snap := rt.loadLibrarySnapshot(ctx, tx, actor)
		nid = libNodeID(kind, id)
		node, exists := snap.nodes[nid]
		if !exists {
			return nil
		}
		found = true
		visibleNodes = snap.nodes
		searchQuery = strings.TrimSpace(node.Label)
		item := snap.itemByNode[nid]
		resp.Node.ID = nid
		resp.Node.SourceID = id
		resp.Node.Kind = kind
		resp.Node.Type = node.Type
		resp.Node.Title = node.Label
		resp.Node.Category = node.Category
		resp.Node.Subcategory = item.Subcategory
		resp.Node.Summary = node.Summary
		resp.Node.ACLBadge = node.ACLBadge
		resp.Node.ACLDetailTH, resp.Node.ACLDetailEN = aclDetailStrings(node.ACLBadge)
		resp.Node.Href = node.Path
		resp.Node.UpdatedAt = node.UpdatedAt
		resp.Node.CanEditLinks = snap.canEditLinks

		// Chunks for this source (filtered by knowledge_chunks RLS).
		chunkKinds := []string{kind}
		if kind == libKindNote {
			chunkKinds = append(chunkKinds, "note")
		} else if kind == libKindOCR {
			chunkKinds = append(chunkKinds, "ocr")
		} else if kind == libKindERP {
			chunkKinds = append(chunkKinds, "invoice", "quote", "purchase_order")
		}
		chunkRows := safeSelectRows(ctx, tx, erpwire.Select{
			Table:   "knowledge_chunks",
			Columns: []string{"id", "source_kind", "ordinal", "span_start", "span_end", "content", "embedding_model", "embedding"},
			Where: []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "source_id", Op: erpwire.Equal, Value: id},
			},
			Order: []erpwire.Order{{Column: "ordinal"}},
			Limit: 64,
		})
		resp.Chunks = []libraryChunkSummary{}
		var firstVec []float32
		var sumVec []float64
		var vecCount int
		for _, c := range chunkRows {
			if !slices.Contains(chunkKinds, stringValue(c["source_kind"])) {
				continue
			}
			model := strings.TrimSpace(stringValue(c["embedding_model"]))
			status := "pending"
			if model != "" {
				status = "embedded"
				if vec := parseFloat32Slice(c["embedding"]); len(vec) >= 16 && len(vec) <= 4096 {
					if queryEmbedModel == "" {
						queryEmbedModel = model
						firstVec = vec
						sumVec = make([]float64, len(vec))
					}
					if model == queryEmbedModel && len(vec) == len(sumVec) {
						for i, v := range vec {
							sumVec[i] += float64(v)
						}
						vecCount++
					}
				}
			}
			resp.Chunks = append(resp.Chunks, libraryChunkSummary{
				ID:             stringValue(c["id"]),
				Ordinal:        intValue(c["ordinal"]),
				SpanStart:      intValue(c["span_start"]),
				SpanEnd:        intValue(c["span_end"]),
				Preview:        truncateRunes(stringValue(c["content"]), 160),
				EmbeddingModel: model,
				Status:         status,
			})
		}
		if vecCount == 1 {
			queryVec = firstVec
		} else if vecCount > 1 {
			avg := make([]float32, len(sumVec))
			var normSq float64
			for i, s := range sumVec {
				v := s / float64(vecCount)
				avg[i] = float32(v)
				normSq += v * v
			}
			if normSq > 0 {
				queryVec = avg
			} else {
				queryVec = firstVec
			}
		}

		// Incoming & outgoing caller-visible relationships.
		resp.Incoming = []libraryEdgeRef{}
		resp.Outgoing = []libraryEdgeRef{}
		resp.VectorNeighbors = []libraryVectorNeighbor{}
		for _, ml := range snap.manualLinks {
			sk := canonicalLibKind(stringValue(ml["src_kind"]))
			dk := canonicalLibKind(stringValue(ml["dst_kind"]))
			sid := stringValue(ml["src_id"])
			did := stringValue(ml["dst_id"])
			srcNID := libNodeID(sk, sid)
			dstNID := libNodeID(dk, did)
			srcNode, okS := snap.nodes[srcNID]
			dstNode, okD := snap.nodes[dstNID]
			if !okS || !okD {
				continue
			}
			rel := stringValue(ml["relation"])
			lid := stringValue(ml["id"])
			if srcNID == nid {
				resp.Outgoing = append(resp.Outgoing, libraryEdgeRef{
					LinkID: lid, NodeID: dstNID, Kind: dk, SourceID: did, Label: dstNode.Label, Relation: rel, Manual: true,
				})
			} else if dstNID == nid {
				resp.Incoming = append(resp.Incoming, libraryEdgeRef{
					LinkID: lid, NodeID: srcNID, Kind: sk, SourceID: sid, Label: srcNode.Label, Relation: rel, Manual: true,
				})
			}
		}
		for _, nl := range snap.noteLinks {
			if stringValue(nl["target_kind"]) != "note" {
				continue
			}
			srcNID := libNodeID(libKindNote, stringValue(nl["source_note_id"]))
			dstNID := libNodeID(libKindNote, stringValue(nl["target_id"]))
			srcNode, okS := snap.nodes[srcNID]
			dstNode, okD := snap.nodes[dstNID]
			if !okS || !okD {
				continue
			}
			if srcNID == nid {
				resp.Outgoing = append(resp.Outgoing, libraryEdgeRef{
					LinkID: stringValue(nl["id"]), NodeID: dstNID, Kind: libKindNote, SourceID: dstNode.SourceID, Label: dstNode.Label, Relation: "references", Manual: false,
				})
			} else if dstNID == nid {
				resp.Incoming = append(resp.Incoming, libraryEdgeRef{
					LinkID: stringValue(nl["id"]), NodeID: srcNID, Kind: libKindNote, SourceID: srcNode.SourceID, Label: srcNode.Label, Relation: "references", Manual: false,
				})
			}
		}
		return nil
	}); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if !found {
		rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{
			"error":   "not_found",
			"message": "Knowledge node not found.",
		})
		return
	}

	// On-demand Top-5 vector/lexical neighbors via knowledge_search RPC (RLS-enforced)
	// in an isolated bounded-timeout read transaction so slow vector search cannot
	// block node detail or abort the primary transaction (SQLSTATE 25P02).
	if status, _ := screenRAGQuery(searchQuery); status == "" && (searchQuery != "" || len(queryVec) >= 16) {
		nCtx, cancel := context.WithTimeout(ctx, libraryNodeNeighborTimeout)
		defer cancel()

		terms := tokenizeRAGTerms(searchQuery)
		if len(terms) == 0 && searchQuery != "" {
			terms = []string{strings.ToLower(searchQuery)}
		}
		if terms == nil {
			terms = []string{}
		}
		sourceKinds := append(rt.allowedRAGSourceKinds(actor), kbSourceKind)
		rpcArgs := erpwire.Row{
			"p_org_id":       actor.OrgID(),
			"p_terms":        terms,
			"p_limit":        24,
			"p_source_kinds": sourceKinds,
		}
		if len(queryVec) >= 16 && queryEmbedModel != "" {
			rpcArgs["p_embedding"] = queryVec
			rpcArgs["p_embedding_model"] = queryEmbedModel
		}
		var raw json.RawMessage
		rpcErr := rt.erpStore.Read(nCtx, actor, func(tx erpwire.ReadTx) error {
			var err error
			raw, err = tx.ReadRPC(nCtx, "knowledge_search", rpcArgs)
			return err
		})
		if rpcErr != nil && nCtx.Err() == nil && len(queryVec) > 0 && len(terms) > 0 {
			delete(rpcArgs, "p_embedding")
			delete(rpcArgs, "p_embedding_model")
			rpcErr = rt.erpStore.Read(nCtx, actor, func(tx erpwire.ReadTx) error {
				var err error
				raw, err = tx.ReadRPC(nCtx, "knowledge_search", rpcArgs)
				return err
			})
		}
		if rpcErr == nil && len(bytes.TrimSpace(raw)) > 2 {
			var hits []struct {
				Leg        string  `json:"leg"`
				Score      float64 `json:"score"`
				SourceKind string  `json:"source_kind"`
				SourceID   string  `json:"source_id"`
				Title      string  `json:"title"`
				Content    string  `json:"content"`
			}
			if json.Unmarshal(raw, &hits) == nil {
				// Prioritize cosine vector hits ahead of lexical hits when embeddings are present.
				sort.SliceStable(hits, func(i, j int) bool {
					iv := hits[i].Leg == "vector"
					jv := hits[j].Leg == "vector"
					if iv != jv {
						return iv
					}
					return hits[i].Score > hits[j].Score
				})
				seen := map[string]struct{}{nid: {}}
				for _, h := range hits {
					hk := canonicalLibKind(h.SourceKind)
					if hk == "" || h.SourceID == "" {
						continue
					}
					hnid := libNodeID(hk, h.SourceID)
					if _, dup := seen[hnid]; dup {
						continue
					}
					if _, visible := visibleNodes[hnid]; !visible {
						continue
					}
					seen[hnid] = struct{}{}
					title := strings.TrimSpace(h.Title)
					if title == "" {
						title = visibleNodes[hnid].Label
					}
					resp.VectorNeighbors = append(resp.VectorNeighbors, libraryVectorNeighbor{
						NodeID:   hnid,
						Kind:     hk,
						SourceID: h.SourceID,
						Title:    title,
						Score:    h.Score,
						Excerpt:  truncateRunes(h.Content, 140),
					})
					if len(resp.VectorNeighbors) >= 5 {
						break
					}
				}
			}
		}
	}
	rpcutil.WriteJSON(w, http.StatusOK, resp)
}

func (rt *daemonRuntime) handleLibraryLinks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		rpcutil.RequireMethod(w, r, http.MethodPost)
		return
	}
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, rt.clock(), "")
	if !ok {
		return
	}
	if !rt.canEditLibraryLinks(actor) {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
			"error":   "forbidden",
			"message": "Editing knowledge links requires kb:author, kb:admin, or workspace staff.",
		})
		return
	}

	if r.Method == http.MethodDelete {
		linkID := strings.TrimSpace(r.URL.Query().Get("id"))
		if uuid.Validate(linkID) != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
				"error":   "invalid_id",
				"message": "Valid link UUID is required.",
			})
			return
		}
		var deleted int
		err := rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
			rows, delErr := tx.Delete(ctx, "knowledge_graph_links", []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "id", Op: erpwire.Equal, Value: linkID},
			}, []string{"id"})
			if delErr != nil {
				return delErr
			}
			deleted = len(rows)
			return nil
		})
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if deleted == 0 {
			rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{
				"error":   "not_found",
				"message": "Link not found.",
			})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": linkID})
		return
	}

	// POST: create manual link after verifying both endpoints exist and are visible to caller.
	var req struct {
		SrcKind  string `json:"src_kind"`
		SrcID    string `json:"src_id"`
		DstKind  string `json:"dst_kind"`
		DstID    string `json:"dst_id"`
		Relation string `json:"relation"`
	}
	if err := rpcutil.DecodeJSON(r, 64*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	srcKind := canonicalLibKind(req.SrcKind)
	dstKind := canonicalLibKind(req.DstKind)
	srcID := strings.TrimSpace(req.SrcID)
	dstID := strings.TrimSpace(req.DstID)
	rel := strings.ToLower(strings.TrimSpace(req.Relation))
	if rel == "" {
		rel = "related"
	}
	if !slices.Contains(libValidKinds, srcKind) || !slices.Contains(libValidKinds, dstKind) ||
		uuid.Validate(srcID) != nil || uuid.Validate(dstID) != nil ||
		!slices.Contains(libValidRelations, rel) || (srcKind == dstKind && srcID == dstID) {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "invalid_link",
			"message": "Valid distinct source/destination kinds, UUIDs, and relation are required.",
		})
		return
	}

	var created erpwire.Row
	var missingEndpoint bool
	err := rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		// Verify both endpoints exist and are readable by caller under RLS.
		if !rt.libraryEndpointVisible(ctx, tx, actor, srcKind, srcID) || !rt.libraryEndpointVisible(ctx, tx, actor, dstKind, dstID) {
			missingEndpoint = true
			return nil
		}
		if rt.memERP != nil {
			dupSel, dupErr := tx.Select(ctx, erpwire.Select{
				Table:   "knowledge_graph_links",
				Columns: []string{"id"},
				Where: []erpwire.Predicate{
					{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
					{Column: "src_kind", Op: erpwire.Equal, Value: srcKind},
					{Column: "src_id", Op: erpwire.Equal, Value: srcID},
					{Column: "dst_kind", Op: erpwire.Equal, Value: dstKind},
					{Column: "dst_id", Op: erpwire.Equal, Value: dstID},
					{Column: "relation", Op: erpwire.Equal, Value: rel},
				},
				Limit: 1,
			})
			if dupErr == nil && len(dupSel.Rows) > 0 {
				return errDuplicateLibraryLink
			}
		}
		rows, insErr := tx.Insert(ctx, erpwire.Insert{
			Table: "knowledge_graph_links",
			Rows: []erpwire.Row{{
				"org_id":     actor.OrgID(),
				"src_kind":   srcKind,
				"src_id":     srcID,
				"dst_kind":   dstKind,
				"dst_id":     dstID,
				"relation":   rel,
				"created_by": actor.UserID(),
			}},
			Returning: []string{"id", "src_kind", "src_id", "dst_kind", "dst_id", "relation", "created_at"},
		})
		if insErr != nil {
			return insErr
		}
		if len(rows) > 0 {
			created = rows[0]
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errDuplicateLibraryLink) || isPGUniqueViolation(err) {
			rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{
				"error":   "duplicate_link",
				"message": "This knowledge link already exists.",
			})
			return
		}
		if errors.Is(err, erpwire.ErrForbidden) {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden", "message": "Not permitted to create this link."})
			return
		}
		rpcutil.WriteError(w, err)
		return
	}
	if missingEndpoint {
		rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{
			"error":   "endpoint_not_found",
			"message": "Both linked knowledge nodes must exist and be visible to you.",
		})
		return
	}
	rpcutil.WriteJSON(w, http.StatusCreated, map[string]any{"link": created})
}

func (rt *daemonRuntime) libraryEndpointVisible(ctx context.Context, tx erpwire.WriteTx, actor erpwire.Actor, kind, id string) bool {
	orgID := actor.OrgID()
	hasRow := func(table string, extra ...erpwire.Predicate) bool {
		preds := append([]erpwire.Predicate{
			{Column: "org_id", Op: erpwire.Equal, Value: orgID},
			{Column: "id", Op: erpwire.Equal, Value: id},
		}, extra...)
		sel, err := tx.Select(ctx, erpwire.Select{Table: table, Columns: []string{"id"}, Where: preds, Limit: 1})
		return err == nil && len(sel.Rows) > 0
	}
	switch kind {
	case libKindKBArticle:
		return hasRow("kb_articles", erpwire.Predicate{Column: "status", Op: erpwire.Equal, Value: "published"})
	case libKindNote:
		return hasRow("knowledge_notes") || (rt.memERP != nil && hasRow("notes"))
	case libKindOCR:
		return hasRow("ocr_documents")
	case libKindERP:
		if rt.surfaceMode == "harness" {
			return false
		}
		return (rt.canReadModule(actor, "finance") && hasRow("invoices")) ||
			(rt.canReadModule(actor, "quotes") && hasRow("quotes")) ||
			(rt.canReadModule(actor, "purchases") && hasRow("purchase_orders")) ||
			(rt.canReadModule(actor, "import") && hasRow("data_factory_runs"))
	default:
		return false
	}
}
