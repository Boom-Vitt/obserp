package main

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/harnessdb"
	"github.com/google/uuid"
)

type personalScanLink struct {
	ID         string `json:"id"`
	SourceKind string `json:"source_kind"`
	SourceID   string `json:"source_id"`
	Title      string `json:"title"`
	Href       string `json:"href"`
}

type personalScanResult struct {
	Query           string             `json:"query"`
	GuardrailStatus string             `json:"guardrail_status"`
	Hits            []personalScanLink `json:"hits"`
}

// The staff picker reads only the existing private scan index. Even a general
// search with auto_index=false would refresh memories and consult other sources.
func (rt *daemonRuntime) searchPersonalScans(ctx context.Context, actor erpwire.Actor, req ragSearchRequest) (personalScanResult, error) {
	out := personalScanResult{Query: strings.TrimSpace(req.Query), GuardrailStatus: "ok", Hits: []personalScanLink{}}
	if status, _ := screenRAGQuery(out.Query); status != "" {
		out.GuardrailStatus = string(status)
		return out, nil
	}
	if out.Query == "" || rt.harnessDB == nil || actor.AuthorizeScope("assistant", "access", actor.SiteSelection().Site, "", rt.clock()) != nil {
		return out, nil
	}
	if rt.erpStore == nil {
		return out, erpwire.ErrAuthUnavailable
	}
	if req.Limit <= 0 || req.Limit > 30 {
		req.Limit = 8
	}
	ns := ocrHarnessNamespace(actor.OrgID(), actor.UserID())
	// Match a complete reference, not a component of another receipt number.
	pattern := regexp.QuoteMeta(out.Query)
	if strings.IndexFunc(out.Query, unicode.IsDigit) >= 0 {
		pattern = `(^|[^\pL\pN_./-])` + pattern + `($|[^\pL\pN_./-])`
	}
	exact, err := regexp.Compile("(?i)" + pattern)
	if err != nil {
		return out, erpwire.ErrBadArguments
	}
	err = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		const size = 32
		for offset := 0; ; offset += size {
			recs, err := rt.harnessDB.SearchFTSPage(ctx, ns, out.Query, size, offset)
			if err != nil {
				return err
			}
			page, err := rt.hydrateRAGFTSPage(ctx, actor, tx, "ocr", recs, exact)
			if err != nil {
				return err
			}
			for _, h := range page {
				title := strings.Map(func(r rune) rune {
					if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
						return ' '
					}
					return r
				}, h.Title)
				title = clipSnippet(strings.Join(strings.Fields(title), " "), 96)
				if title == "" {
					title = "OCR"
				}
				out.Hits = append(out.Hits, personalScanLink{
					ID: h.ID, SourceKind: h.SourceKind, SourceID: h.SourceID, Href: h.Href,
					Title: title,
				})
				if len(out.Hits) == req.Limit {
					return nil
				}
			}
			if len(recs) < size {
				return nil
			}
		}
	})
	return out, err
}

// FTS indexes span users and sites. Hydrate each page as the current actor,
// continuing past invisible rows until the per-term recall limit is reached.
func (rt *daemonRuntime) visibleRAGFTSHits(ctx context.Context, actor erpwire.Actor, terms []string) []ragHit {
	var hits []ragHit
	err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		for _, ns := range []struct{ namespace, kind string }{
			{"rag:" + actor.OrgID(), "chunk"}, {"rag_user:" + actor.OrgID() + ":" + actor.UserID(), "chunk"},
			{ocrHarnessNamespace(actor.OrgID(), actor.UserID()), "ocr"}, {memoryHarnessNamespace(actor.OrgID(), actor.UserID()), "memory"},
		} {
			// Personal memory mirrors remain unclassified. OCR has a live
			// capture site on its source row, never inferred from the index.
			if ns.kind == "memory" && actor.SiteSelection().Site != "" {
				continue
			}
			seen := make(map[string]bool)
			for _, term := range terms[:min(5, len(terms))] {
				const pageSize = 32
				remaining := 6
				for offset := 0; remaining > 0; offset += pageSize {
					recs, err := rt.harnessDB.SearchFTSPage(ctx, ns.namespace, term, pageSize, offset)
					if err != nil {
						return err
					}
					page, err := rt.hydrateRAGFTSPage(ctx, actor, tx, ns.kind, recs, nil)
					if err != nil {
						return err
					}
					for _, h := range page[:min(remaining, len(page))] {
						remaining--
						if !seen[h.CitationID] {
							seen[h.CitationID] = true
							hits = append(hits, h)
						}
					}
					if len(recs) < pageSize {
						break
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil
	}
	return hits
}

func (rt *daemonRuntime) hydrateRAGFTSPage(ctx context.Context, actor erpwire.Actor, tx erpwire.ReadTx, kind string, records []harnessdb.MemoryRecord, exactOCR *regexp.Regexp) ([]ragHit, error) {
	type group struct {
		kind    string
		ordinal int // -1 for an actor's directly mirrored memory or OCR record
	}
	type candidate struct {
		group
		id string
	}
	var order []candidate
	batches := make(map[group][]string)
	indexed := make(map[candidate]harnessdb.MemoryRecord)
	for _, rec := range records {
		c := candidate{group: group{kind, -1}, id: rec.ID}
		switch kind {
		case "chunk":
			parts := strings.Split(rec.ID, ":")
			if len(parts) != 3 {
				continue
			}
			n, err := strconv.Atoi(parts[2])
			if err != nil || n < 0 || n >= ragMaxChunksPerDoc {
				continue
			}
			c.kind, c.id, c.ordinal = parts[0], parts[1], n
		case "ocr":
			c.id = strings.TrimPrefix(rec.ID, "ocr:")
		}
		if chatOCRSource(c.kind, c.id) {
			continue
		}
		if _, exists := indexed[c]; c.id == "" || exists || (rt.appPool != nil && uuid.Validate(c.id) != nil) {
			continue
		}
		// Same rule as allowedRAGSourceKinds: the FTS mirror still holds ERP chunks indexed in full mode.
		if mod := ragSourceKindModule(c.kind); mod != "" && (rt.surfaceMode == "harness" || !rt.canReadModule(actor, mod)) {
			continue
		}
		order = append(order, c)
		batches[c.group] = append(batches[c.group], c.id)
		indexed[c] = rec
	}
	visible := make(map[candidate]ragHit)
	for g, ids := range batches {
		idCol := "source_id"
		q := erpwire.Select{Table: "knowledge_chunks", Columns: []string{"id", "source_id", "module", "title", "content", "href", "created_at"},
			Where: []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}}, Limit: len(ids)}
		if g.ordinal >= 0 {
			q.Where = append(q.Where, erpwire.Predicate{Column: "source_kind", Op: erpwire.Equal, Value: g.kind}, erpwire.Predicate{Column: "ordinal", Op: erpwire.Equal, Value: g.ordinal})
		} else {
			idCol = "id"
			q.Where = append(q.Where, erpwire.Predicate{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()})
			switch g.kind {
			case "memory":
				q.Table, q.Columns = "agent_memories", []string{"id", "agent_id", "kind", "content", "created_at"}
			case "ocr":
				q.Table, q.Columns = "agent_ocr_results", []string{"id", "site_code", "result", "created_at"}
			}
		}
		q.Where = append(q.Where, erpwire.Predicate{Column: idCol, Op: erpwire.In, Value: ids})
		rows, err := tx.Select(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, row := range rows.Rows {
			id := stringValue(row[idCol])
			c := candidate{g, id}
			if g.kind == "memory" && (stringValue(row["agent_id"]) != "" || rt.isMemorySuperseded(actor.OrgID(), actor.UserID(), id)) {
				continue
			}
			h := ragHit{ID: stringValue(row["id"]), SourceKind: g.kind, SourceID: id, Title: stringValue(row["title"]),
				Module: stringValue(row["module"]), Content: stringValue(row["content"]), Href: stringValue(row["href"]),
				MatchKind: "fts5", CreatedAt: stringValue(row["created_at"])}
			if g.ordinal < 0 {
				h.Module, h.Href = "assistant", "/assistant"
				if g.kind == "ocr" {
					// Old NULL sites remain searchable only with no selection.
					if stringValue(row["site_code"]) != actor.SiteSelection().Site || uuid.Validate(id) != nil {
						continue
					}
					h.Title, h.Content = ocrRowSearchSummary(row)
					// Before 524 the on-save mirror held only the vendor/filename
					// and raw transcript. Compare that exact live text below, without
					// adding fields absent from the mirror or reviving a held row.
					if row["site_code"] == nil && h.Content != "" && h.Content != indexed[c].Body && h.Title == indexed[c].Title {
						h.Content = stringValue(ocrResultMap(row)["raw_text"])
					}
					// FTS tokenization treats different punctuation as equivalent.
					// Check the entire reference on the source before clipping text.
					if exactOCR != nil && (len(id) != 36 || id[14] != '4' ||
						!exactOCR.MatchString(h.Title) && !exactOCR.MatchString(h.Content)) {
						continue
					}
					h.Href, h.UnverifiedOCR = "/ocr?scan="+id, true
				} else {
					h.Title = stringValue(row["kind"])
				}
			}
			current := h.Content
			legacy := current
			if g.ordinal >= 0 {
				_, current = prependContextualHeader(g.kind+" · "+id, chunkLabel(g.ordinal, h.Content), h.Content)
				// Rows mirrored before heading labels carry the plain "chunk N" header.
				_, legacy = prependContextualHeader(g.kind+" · "+id, "chunk "+strconv.Itoa(g.ordinal+1), h.Content)
			}
			if h.Content == "" || (current != indexed[c].Body && legacy != indexed[c].Body) {
				continue
			}
			h.Content = clipSnippet(h.Content, 420)
			h.CitationID = "fts5:" + g.kind + ":" + id
			if g.ordinal >= 0 {
				h.CitationID += "#" + strconv.Itoa(g.ordinal)
			}
			visible[c] = h
		}
	}
	var hits []ragHit
	for _, c := range order {
		if h, ok := visible[c]; ok {
			hits = append(hits, h)
		}
	}
	return hits, nil
}
