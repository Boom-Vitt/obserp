package main

import (
	"context"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kbsec"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

// answerStat is the last completed AI answer on this kernel, for the Home's engine row.
type answerStat struct {
	ms int64
	at time.Time
}

func (rt *daemonRuntime) recordAnswer(d time.Duration) {
	rt.lastAnswer.Store(&answerStat{ms: d.Milliseconds(), at: time.Now()})
}

// warmWindow: a model that answered this recently is still resident in memory.
const warmWindow = 15 * time.Minute

// handleAIHome serves the Local AI & Data Factory Home: read-only, actor-scoped
// live status. Model paths and origins are disclosed to owners and admins only.
// hasRoute tells the Home whether this kernel serves the KB history, so it never probes a 404.
func (rt *daemonRuntime) handleAIHome(defaultModel string, nowFn func() time.Time, hasRoute func(string) bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		backend, models, _, reason, err := rt.resolveAIBackendAndModels(ctx)
		model := ""
		modelNames := []string{}
		if err == nil {
			models = rt.filterModelsForActor(ctx, actor, models)
			for _, m := range models {
				modelNames = append(modelNames, shortModelName(m.Name))
			}
			model, _, _ = rt.resolveVerifiedModel(ctx, actor, "", defaultModel, models, false)
		}
		egress := homeEgress(rt.mobileMode, backend.Origin, reason, rt.getTailscaleAIOrigin())
		device := "desktop"
		if rt.mobileMode {
			device = "phone"
		}
		engine := map[string]any{"models": modelNames, "provider": backend.Provider, "model": shortModelName(model), "ready": err == nil && model != "", "warm": false, "last_answer_ms": nil}
		if last := rt.lastAnswer.Load(); last != nil {
			engine["last_answer_ms"] = last.ms
			engine["warm"] = time.Since(last.at) < warmWindow
		}
		out := map[string]any{
			"org_id": actor.OrgID(),
			"security": map[string]any{
				"local_only": egress != "remote_blocked",
				"egress":     egress,
				"audit_log":  rt.harnessDB != nil,
			},
			"edge":         map[string]any{"this_device": device, "linked_devices": nil},
			"engine":       engine,
			"data_factory": nil,
			"ocr_pending":  nil,
			"kb_history":   hasRoute("/api/v2/ai/kb/conversations"),
		}
		if rt.erpStore != nil {
			// Each section reads under the caller's own scope; one unavailable table hides only its figure.
			_ = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
				out["data_factory"] = knowledgeFigures(ctx, tx, actor)
				if rt.surfaceMode == "harness" {
					return nil // the expense OCR queue is ERP data; ocr_pending stays null so the screen keeps its shape
				}
				if n, ok := pendingOCR(ctx, tx, actor); ok {
					out["ocr_pending"] = n
				}
				return nil
			})
		}
		// Linked devices are the companions paired with this desktop (pair/redeem); a phone pairs with a Mac and keeps none.
		if !rt.mobileMode && (actor.Role() == erpwire.Owner || actor.Role() == erpwire.Admin || actor.HoldsModuleBeyond("network", string(erpwire.Member))) {
			if devices, err := rt.listPairedDevices(ctx, actor.OrgID()); err == nil {
				out["edge"].(map[string]any)["linked_devices"] = len(devices)
			} else {
				warnHomeFigureOnce("paired_devices")
			}
		}
		if role := actor.Role(); role == erpwire.Owner || role == erpwire.Admin {
			out["admin"] = map[string]any{"model_path": model, "origin": backend.Origin}
		}
		rpcutil.WriteJSON(w, http.StatusOK, out)
	}
}

// homeEgress says where this kernel's AI answers are computed. The desktop resolver returns only
// loopback origins or the daemon's own managed runtime, which has no origin until it is first served
// (direct MLX), and refuses anything else; a phone may reach only its linked Mac.
func homeEgress(mobile bool, origin, reason, linkedOrigin string) string {
	switch {
	case kbsec.CheckLocalModelURL(origin) == nil:
		return "local"
	case !mobile && origin == "" && reason != "non_loopback_origin_refused":
		return "local"
	case mobile && origin != "" && origin == linkedOrigin:
		return "linked_mac"
	}
	return "remote_blocked"
}

// shortModelName turns ".../mlx-community--Qwen3.8-27B-4bit" into "Qwen3.8-27B-4bit".
func shortModelName(model string) string {
	model = model[strings.LastIndex(model, "/")+1:]
	if _, after, found := strings.Cut(model, "--"); found {
		return after
	}
	return model
}

func orgOnly(actor erpwire.Actor) []erpwire.Predicate {
	return []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()}}
}

// countRows counts the caller's rows; PostgreSQL returns a total only when asked (Count).
func countRows(ctx context.Context, tx erpwire.ReadTx, table string, actor erpwire.Actor) (int64, bool) {
	sel, err := tx.Select(ctx, erpwire.Select{Table: table, Columns: []string{"id"}, Where: orgOnly(actor), Limit: 1, Count: true})
	if err != nil || sel.Total == nil {
		warnHomeFigureOnce(table)
		return 0, false
	}
	return *sel.Total, true
}

// homeFigureWarned: a Home figure that cannot be read is logged once per source, by name only.
var homeFigureWarned sync.Map

func warnHomeFigureOnce(source string) {
	if _, seen := homeFigureWarned.LoadOrStore(source, true); !seen {
		log.Printf("obserpd: warning: ai/home figure unavailable: %s", source)
	}
}

func knowledgeFigures(ctx context.Context, tx erpwire.ReadTx, actor erpwire.Actor) any {
	sel, err := tx.Select(ctx, erpwire.Select{
		Table: "knowledge_chunks", Columns: []string{"source_kind", "source_id", "created_at"}, Where: orgOnly(actor), Limit: 10000,
	})
	if err != nil {
		return nil
	}
	// shortcut: documents and last ingest come from the first 10000 chunks; count in SQL past that.
	sources := map[string]bool{}
	last := ""
	for _, row := range sel.Rows {
		sources[stringValue(row["source_kind"])+":"+stringValue(row["source_id"])] = true
		if at := dateTimeString(row["created_at"]); at > last {
			last = at
		}
	}
	chunks := int64(len(sel.Rows))
	if sel.Total != nil {
		chunks = *sel.Total
	}
	figures := map[string]any{"documents": len(sources), "chunks": chunks, "graph_links": nil, "last_ingest_at": nil}
	if last != "" {
		figures["last_ingest_at"] = last
	}
	if n, ok := countRows(ctx, tx, "knowledge_note_links", actor); ok {
		figures["graph_links"] = n
	}
	return figures
}

func dateTimeString(v any) string {
	if t, ok := v.(time.Time); ok {
		return t.UTC().Format(time.RFC3339)
	}
	s, _ := v.(string)
	return s
}

// pendingOCR counts my scans not yet saved into the ERP as an expense receipt.
func pendingOCR(ctx context.Context, tx erpwire.ReadTx, actor erpwire.Actor) (int, bool) {
	scans, err := tx.Select(ctx, erpwire.Select{
		Table: "agent_ocr_results", Columns: []string{"id"},
		Where: append(orgOnly(actor), erpwire.Predicate{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()}),
		Order: []erpwire.Order{{Column: "created_at", Descending: true}}, Limit: 200,
	})
	if err != nil {
		return 0, false
	}
	ids := []erpwire.Predicate{}
	for _, row := range scans.Rows {
		ids = append(ids, erpwire.Predicate{Column: "receipt_client_key", Op: erpwire.Equal, Value: stringValue(row["id"])})
	}
	if len(ids) == 0 {
		return 0, true
	}
	saved, err := tx.Select(ctx, erpwire.Select{
		Table: "expenses", Columns: []string{"receipt_client_key"}, Where: orgOnly(actor), Any: [][]erpwire.Predicate{ids}, Limit: 200,
	})
	if err != nil {
		return 0, false
	}
	done := []string{}
	for _, row := range saved.Rows {
		done = append(done, stringValue(row["receipt_client_key"]))
	}
	pending := 0
	for _, row := range scans.Rows {
		if !slices.Contains(done, stringValue(row["id"])) {
			pending++
		}
	}
	return pending, true
}
