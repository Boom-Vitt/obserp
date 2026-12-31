package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

func (rt *daemonRuntime) canAccessDataFactory(ctx context.Context, actor erpwire.Actor) bool {
	if rt.dataFactory == nil {
		return false
	}
	switch governanceRole(actor) {
	case "owner", "admin":
	case "technology_ops":
		p, err := rt.itPolicy(ctx, actor)
		if err != nil || p["it_can_train_bots"] != true || p["it_can_view_staff_chats_redacted"] != true {
			return false
		}
	default:
		return false
	}
	bound, err := rt.dataFactory.BoundToWorkspace(ctx, actor.OrgID())
	return err == nil && bound
}

// dataFactoryForbiddenText is the refusal a user sees: what is needed and whom to ask.
const dataFactoryForbiddenText = "ส่วนนี้เปิดได้เฉพาะเจ้าของหรือผู้ดูแลของเวิร์กสเปซที่ผู้ดูแลเครื่องเชื่อมกับ Data Factory ไว้ หากต้องใช้ ให้ขอสิทธิ์จากเจ้าของเวิร์กสเปซ"

func (rt *daemonRuntime) requireDataFactoryAdmin(w http.ResponseWriter, r *http.Request, now time.Time) (context.Context, erpwire.Actor, bool) {
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return nil, erpwire.Actor{}, false
	}
	if !rt.canAccessDataFactory(ctx, actor) {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
			"error":   "forbidden",
			"message": dataFactoryForbiddenText,
		})
		return nil, erpwire.Actor{}, false
	}
	return dataFactoryViewer(ctx, actor), actor, true
}

func resolveObserpCLIBinary() string {
	return datafactory.ResolveCLIBinary("")
}

func (rt *daemonRuntime) dataFactoryOverview(ctx context.Context) (datafactory.Overview, error) {
	return rt.dataFactory.Overview(ctx, resolveObserpCLIBinary())
}

func (rt *daemonRuntime) collectObserpAIConversations(ctx context.Context, actor erpwire.Actor) (datafactory.CollectSourceStats, error) {
	stats := datafactory.CollectSourceStats{
		Source: "obserp",
		Label:  datafactory.NiceName("obserp"),
	}
	if rt.erpStore == nil {
		return stats, nil
	}
	var sel erpwire.Selection
	if err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var txErr error
		sel, txErr = tx.Select(ctx, erpwire.Select{
			Table:   "agent_conversations",
			Columns: []string{"id", "messages", "updated_at", "bot_id", "site_code"},
			Where: []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()},
			},
			Order: []erpwire.Order{{Column: "updated_at", Descending: true}},
			Limit: 200,
		})
		if txErr != nil {
			return txErr
		}
		for i, row := range sel.Rows {
			if _, hidden, err := erpHistoryFiles(ctx, tx, actor, row, false); err != nil {
				return err
			} else if hidden {
				sel.Rows[i] = nil
			}
		}
		return txErr
	}); err != nil {
		return stats, err
	}

	for _, row := range sel.Rows {
		convID := stringValue(row["id"])
		if convID == "" {
			continue
		}
		var rawMsgs []map[string]any
		switch m := row["messages"].(type) {
		case []any:
			for _, item := range m {
				if obj, ok := item.(map[string]any); ok {
					rawMsgs = append(rawMsgs, obj)
				}
			}
		case []map[string]any:
			rawMsgs = m
		case json.RawMessage:
			_ = json.Unmarshal(m, &rawMsgs)
		case string:
			_ = json.Unmarshal([]byte(m), &rawMsgs)
		}
		if len(rawMsgs) == 0 {
			continue
		}
		stats.Found++
		var tsPtr *string
		if ts := stringValue(row["updated_at"]); ts != "" {
			tsPtr = &ts
		}
		parsed := make([]datafactory.ParsedMessage, 0, len(rawMsgs))
		for _, m := range rawMsgs {
			role := strings.TrimSpace(stringValue(m["role"]))
			content := stringValue(m["content"])
			// Turns an edit or rewind superseded are not part of the thread the user kept.
			if role == "" || strings.TrimSpace(content) == "" || m["superseded_at"] != nil {
				continue
			}
			msgTS := tsPtr
			if mts := stringValue(m["created_at"]); mts != "" {
				msgTS = &mts
			}
			parsed = append(parsed, datafactory.ParsedMessage{
				Role: role,
				Text: content,
				TS:   msgTS,
			})
		}
		if n, saveErr := rt.dataFactory.Save("obserp", convID, parsed); saveErr == nil && n > 0 {
			stats.Updated++
			stats.Messages += n
		} else if datafactory.IsHeldPatientData(saveErr) {
			stats.SkippedPatientData++
		} else if saveErr != nil {
			stats.Failed++
		}
	}
	return stats, nil
}

func (rt *daemonRuntime) handleDataFactoryOverview(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		ov, err := rt.dataFactoryOverview(ctx)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "overview_failed", "message": datafactory.PublicError(err)})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, ov)
	})
}

func (rt *daemonRuntime) handleDataFactoryCollect(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, actor, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		col, err := rt.dataFactory.Collect(rt.dataFactoryHome)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "collect_failed", "message": datafactory.PublicError(err)})
			return
		}
		obsStats, obsErr := rt.collectObserpAIConversations(ctx, actor)
		if obsErr != nil {
			// The sweep still answers, but an unread obserp history shows as a failed source.
			col.Sources = append(col.Sources, datafactory.CollectSourceStats{Source: "obserp", Label: "obserp AI", Failed: 1})
		} else if obsStats.Found > 0 {
			col.Sources = append(col.Sources, obsStats)
			if _, err := rt.dataFactory.Profile(); err != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "profile_failed", "message": datafactory.PublicError(err)})
				return
			}
			exp, err := rt.dataFactory.Export()
			if err != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "export_failed", "message": datafactory.PublicError(err)})
				return
			}
			col.Export = exp
		}
		ov, err := rt.dataFactoryOverview(ctx)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "overview_failed", "message": datafactory.PublicError(err)})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"collect":  col.ForView(ctx),
			"overview": ov,
		})
	})
}

func (rt *daemonRuntime) handleDataFactorySearch(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if q == "" {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "query_required"})
			return
		}
		source := strings.TrimSpace(r.URL.Query().Get("source"))
		limit := 25
		if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
			if n, err := strconv.Atoi(rawLim); err == nil {
				limit = max(1, min(100, n))
			}
		}
		hits, err := rt.dataFactory.Search(ctx, q, source, limit)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "search_failed", "message": datafactory.PublicError(err)})
			return
		}
		if hits == nil {
			hits = []datafactory.SearchHit{}
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"query":  q,
			"source": source,
			"hits":   hits,
		})
	})
}

func (rt *daemonRuntime) handleDataFactorySession(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		source := strings.TrimSpace(r.URL.Query().Get("source"))
		session := strings.TrimSpace(r.URL.Query().Get("session"))
		msgs, err := rt.dataFactory.ReadSession(ctx, source, session, 200)
		if err != nil {
			if os.IsNotExist(err) {
				rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "session_not_found"})
				return
			}
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_session", "message": datafactory.PublicError(err)})
			return
		}
		if msgs == nil {
			msgs = []datafactory.Record{}
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"source":   source,
			"label":    datafactory.NiceName(source),
			"session":  session,
			"messages": msgs,
		})
	})
}

func (rt *daemonRuntime) handleDataFactoryImport(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}

		var (
			imp datafactory.ImportResult
			err error
		)
		ct := strings.ToLower(r.Header.Get("Content-Type"))
		if strings.HasPrefix(ct, "multipart/form-data") {
			// read in memory, never spilled to a temp file before the screen (D3i)
			parts, _, readErr := phiguard.ReadUpload(w, r, 100<<20, 101<<20)
			i := slices.IndexFunc(parts, func(p phiguard.Part) bool { return p.Field == "file" })
			switch {
			case errors.Is(readErr, phiguard.ErrUploadTooLarge), readErr == nil && i >= 0 && parts[i].Over:
				rpcutil.WriteJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "file_too_large", "message": uploadTooLargeTH})
				return
			case readErr != nil:
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_upload", "message": datafactory.PublicError(readErr)})
				return
			case i < 0:
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "file_required"})
				return
			}
			imp, err = rt.dataFactory.ImportBytes(parts[i].Name, parts[i].Data)
		} else {
			var req struct {
				Path string `json:"path"`
			}
			if decErr := rpcutil.DecodeJSON(r, 8*1024, &req); decErr != nil {
				rpcutil.WriteError(w, decErr)
				return
			}
			path := strings.TrimSpace(req.Path)
			if path == "" || strings.IndexByte(path, 0) >= 0 {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "path_required"})
				return
			}
			imp, err = rt.dataFactory.ImportFile(path)
		}
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "import_failed", "message": datafactory.PublicError(err)})
			return
		}
		ov, ovErr := rt.dataFactoryOverview(ctx)
		if ovErr != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "overview_failed", "message": datafactory.PublicError(ovErr)})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"import":   imp.ForView(ctx),
			"overview": ov,
		})
	})
}

func (rt *daemonRuntime) handleDataFactoryOCR(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		var req struct {
			Folder string `json:"folder"`
		}
		if err := rpcutil.DecodeJSON(r, 8*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		folder := strings.TrimSpace(req.Folder)
		if folder == "" || strings.IndexByte(folder, 0) >= 0 {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "folder_required"})
			return
		}
		// The same home boundary as the Advisor scan: no folder outside the configured home (D3 F18).
		roots, err := datafactory.WebScanRoots(rt.dataFactoryHome, []string{folder})
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_root"})
			return
		}
		res, err := rt.dataFactory.AddOCRContext(r.Context(), roots[0])
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "ocr_index_failed", "message": datafactory.PublicError(err)})
			return
		}
		ov, ovErr := rt.dataFactoryOverview(ctx)
		if ovErr != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "overview_failed", "message": datafactory.PublicError(ovErr)})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"ocr":      res,
			"overview": ov,
		})
	})
}

func (rt *daemonRuntime) handleDataFactoryExport(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		res, err := rt.dataFactory.Export()
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "export_failed", "message": datafactory.PublicError(err)})
			return
		}
		ov, ovErr := rt.dataFactoryOverview(ctx)
		if ovErr != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "overview_failed", "message": datafactory.PublicError(ovErr)})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"export":   res.ForView(ctx),
			"overview": ov,
		})
	})
}

func (rt *daemonRuntime) handleDataFactoryDownload(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		// Training pairs are the owner's transcripts.
		if err := datafactory.RequireOwnerView(ctx); err != nil {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "owner_only"})
			return
		}
		var path, filename string
		switch strings.TrimSpace(r.URL.Query().Get("kind")) {
		case "train":
			path = rt.dataFactory.TrainFile()
			filename = "train.jsonl"
		case "train_briefs":
			path = rt.dataFactory.TrainBriefsFile()
			filename = "train_briefs.jsonl"
		default:
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_kind"})
			return
		}
		f, err := os.Open(path)
		if err != nil {
			if os.IsNotExist(err) {
				rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "export_not_ready"})
				return
			}
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "download_failed", "message": datafactory.PublicError(err)})
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || info.IsDir() {
			rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "export_not_ready"})
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, filename, info.ModTime(), f)
	})
}

func (rt *daemonRuntime) handleDataFactoryExclude(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost, http.MethodDelete) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		switch r.Method {
		case http.MethodGet:
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"excluded": rt.dataFactory.Excluded()})
		case http.MethodPost:
			var req struct {
				Folder string `json:"folder"`
				Remove bool   `json:"remove"`
			}
			if err := rpcutil.DecodeJSON(r, 8*1024, &req); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			folder := strings.TrimSpace(req.Folder)
			if folder == "" || strings.IndexByte(folder, 0) >= 0 {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "folder_required"})
				return
			}
			res, err := rt.dataFactory.Exclude(folder, req.Remove)
			if err != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "exclude_failed", "message": datafactory.PublicError(err)})
				return
			}
			ov, ovErr := rt.dataFactoryOverview(ctx)
			if ovErr != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "overview_failed", "message": datafactory.PublicError(ovErr)})
				return
			}
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
				"result":   res,
				"overview": ov,
			})
		case http.MethodDelete:
			folder := strings.TrimSpace(r.URL.Query().Get("folder"))
			if folder == "" || strings.IndexByte(folder, 0) >= 0 {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "folder_required"})
				return
			}
			res, err := rt.dataFactory.Exclude(folder, true)
			if err != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "exclude_failed", "message": datafactory.PublicError(err)})
				return
			}
			ov, ovErr := rt.dataFactoryOverview(ctx)
			if ovErr != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "overview_failed", "message": datafactory.PublicError(ovErr)})
				return
			}
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
				"result":   res,
				"overview": ov,
			})
		}
	})
}

func (rt *daemonRuntime) handleDataFactoryLog(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		var req struct {
			Source   string `json:"source"`
			Prompt   string `json:"prompt"`
			Response string `json:"response"`
			Model    string `json:"model"`
		}
		if err := rpcutil.DecodeJSON(r, 2*1024*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if strings.TrimSpace(req.Source) == "" || strings.TrimSpace(req.Prompt) == "" || strings.TrimSpace(req.Response) == "" {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "source_prompt_response_required"})
			return
		}
		outPath, err := rt.dataFactory.Log(req.Source, req.Prompt, req.Response, req.Model)
		if errors.Is(err, phiguard.ErrBlocked) {
			rpcutil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "patient_data_blocked", "counts": map[string]int{"patient_data": 1}})
			return
		}
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "log_failed", "message": datafactory.PublicError(err)})
			return
		}
		ov, ovErr := rt.dataFactoryOverview(ctx)
		if ovErr != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "overview_failed", "message": datafactory.PublicError(ovErr)})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"path":     outPath,
			"overview": ov,
		})
	})
}

func (rt *daemonRuntime) handleDataFactoryMCP(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
			return
		}
		if _, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn()); !ok {
			return
		}
		cli := resolveObserpCLIBinary()
		switch r.Method {
		case http.MethodGet:
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
				"clients":    rt.dataFactory.DetectMCPClients(cli),
				"cli_binary": cli,
			})
		case http.MethodPost:
			var req struct {
				Only []string `json:"only"`
			}
			if r.ContentLength != 0 {
				if err := rpcutil.DecodeJSON(r, 8*1024, &req); err != nil {
					rpcutil.WriteError(w, err)
					return
				}
			}
			results := rt.dataFactory.InstallMCP(req.Only, cli)
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
				"results":    results,
				"clients":    rt.dataFactory.DetectMCPClients(cli),
				"cli_binary": cli,
			})
		}
	})
}

func (rt *daemonRuntime) handleDataFactoryReveal(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		if _, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn()); !ok {
			return
		}
		var req struct {
			Target string `json:"target"`
		}
		if err := rpcutil.DecodeJSON(r, 4*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		path, err := rt.dataFactory.RevealInFinder(strings.TrimSpace(req.Target))
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "reveal_failed", "message": datafactory.PublicError(err)})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":   true,
			"path": path,
		})
	})
}

func toAdvisorHardware(h bundle.Hardware) datafactory.HardwareSummary {
	runtimes := h.Runtimes
	if runtimes == nil {
		runtimes = []string{}
	}
	return datafactory.HardwareSummary{
		OS:       h.OS,
		Arch:     h.Arch,
		Chip:     h.Chip,
		RAMGB:    h.RAMGB,
		DiskGB:   h.DiskGB,
		Runtimes: runtimes,
	}
}

func (rt *daemonRuntime) inspectLocalAIForAdvisor(ctx context.Context, actor erpwire.Actor) (localAIBackend, []localModelInfo, map[string]any) {
	backend, err := rt.resolveLocalAIBackend(ctx)
	if err != nil {
		return localAIBackend{}, nil, map[string]any{
			"available":     false,
			"provider":      "",
			"origin":        "",
			"default_model": "",
			"models":        []localModelInfo{},
			"reason":        datafactory.PublicError(err),
		}
	}
	models, mErr := rt.fetchBackendModels(ctx, backend)
	if mErr != nil {
		return backend, nil, map[string]any{
			"available":     false,
			"provider":      backend.Provider,
			"origin":        backend.Origin,
			"default_model": "",
			"models":        []localModelInfo{},
			"reason":        datafactory.PublicError(mErr),
		}
	}
	models = rt.filterModelsForActor(ctx, actor, models)
	completionModels := make([]localModelInfo, 0, len(models))
	for _, m := range models {
		if len(m.Capabilities) == 0 || slices.Contains(m.Capabilities, "completion") {
			completionModels = append(completionModels, m)
		}
	}
	if len(completionModels) == 0 && !bundle.DirectMLXOnly() {
		completionModels = models
	}
	verifiedDefault, _, _ := rt.resolveVerifiedModel(ctx, actor, "", "", completionModels, false)
	return backend, completionModels, map[string]any{
		"available":     len(completionModels) > 0,
		"provider":      backend.Provider,
		"origin":        backend.Origin,
		"default_model": verifiedDefault,
		"models":        completionModels,
	}
}

func (rt *daemonRuntime) callLocalAIText(ctx context.Context, backend localAIBackend, model, systemPrompt, userPrompt string) (string, error) {
	return rt.callLocalAITextBudgeted(ctx, backend, model, systemPrompt, userPrompt, 1400)
}

func (rt *daemonRuntime) callLocalAITextBudgeted(ctx context.Context, backend localAIBackend, model, systemPrompt, userPrompt string, maxTokens int) (string, error) {
	return phiguard.Call([]string{systemPrompt, userPrompt}, func() (string, error) {
		return rt.callLocalAITextWithTemp(ctx, backend, model, systemPrompt, userPrompt, maxTokens, 0.3)
	})
}

func (rt *daemonRuntime) advisorDiskDirectory() string {
	dir, err := rt.dataFactory.CheckedRoot()
	if err != nil {
		return ""
	}
	return dir
}

func (rt *daemonRuntime) handleDataFactoryAdvisorGet(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		ctx, actor, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		hw := toAdvisorHardware(bundle.DetectHardwareAt(ctx, rt.advisorDiskDirectory()))
		_, _, localAI := rt.inspectLocalAIForAdvisor(ctx, actor)
		rep, hasReport := rt.dataFactory.LoadAdvisorReport(ctx)
		var reportPtr *datafactory.AdvisorReport
		if hasReport {
			reportPtr = &rep
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"has_report": hasReport,
			"report":     reportPtr,
			"hardware":   hw,
			"local_ai":   localAI,
		})
	})
}

func (rt *daemonRuntime) handleDataFactoryAdvisorAnalyze(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, actor, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		var req struct {
			Roots           []string `json:"roots"`
			IncludeInternet *bool    `json:"include_internet"`
			UseLocalAI      *bool    `json:"use_local_ai"`
			Model           string   `json:"model"`
			Locale          string   `json:"locale"`
		}
		if r.ContentLength != 0 {
			if err := rpcutil.DecodeJSON(r, 32*1024, &req); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
		}
		var cleanRoots []string
		if len(req.Roots) > 0 {
			var err error
			cleanRoots, err = datafactory.WebScanRoots(rt.dataFactoryHome, req.Roots)
			if err != nil {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_root"})
				return
			}
		}
		includeInternet := req.IncludeInternet == nil || *req.IncludeInternet
		useLocalAI := req.UseLocalAI == nil || *req.UseLocalAI
		locale := "en"
		if strings.EqualFold(strings.TrimSpace(req.Locale), "th") {
			locale = "th"
		}

		hw := toAdvisorHardware(bundle.DetectHardwareAt(ctx, rt.advisorDiskDirectory()))
		opts := datafactory.AdvisorOptions{
			HomeDir:         rt.dataFactoryHome,
			Roots:           cleanRoots,
			IncludeInternet: includeInternet,
			Hardware:        hw,
			ArXivBaseURL:    rt.advisorArXivURL,
			HFBaseURL:       rt.advisorHFURL,
		}

		scanCtx, cancelScan := context.WithTimeout(ctx, 15*time.Second)
		evidence, err := rt.dataFactory.ScanDiskEvidence(scanCtx, opts)
		cancelScan()
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "scan_failed", "message": datafactory.PublicError(err)})
			return
		}

		resCtx, cancelRes := context.WithTimeout(ctx, 12*time.Second)
		research := datafactory.FetchResearchTrends(resCtx, evidence, opts)
		cancelRes()

		proposals := datafactory.BuildStrategyProposals(evidence, research)

		refusal := ""
		if useLocalAI {
			_, refusal, _ = modelLoadRefused(rt.demandLocalChat(ctx, actor, req.Model))
		}
		backend, models, localAIInfo := rt.inspectLocalAIForAdvisor(ctx, actor)
		if strings.TrimSpace(req.Model) == "" {
			if rb, inv, rm, _ := rt.routedChatDefault(ctx, actor); rm != "" {
				backend, models, req.Model = rb, inv, rm
				localAIInfo["routed_model"] = rm
			}
		}
		analysis := datafactory.LocalAIAnalysis{Locale: locale}
		if useLocalAI {
			chosenModel, errStatus, errCode := rt.resolveVerifiedModel(ctx, actor, req.Model, "", models, true)
			if errStatus == http.StatusForbidden {
				rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
					"error":   errCode,
					"message": "Selected advisor model is unauthorized or not present in verified local inventory.",
				})
				return
			}
			if errStatus != 0 || chosenModel == "" {
				analysis.Error = "No active Local AI model found on 127.0.0.1 (llama.cpp / vLLM / MLX)."
			} else if refusal != "" { // ai_busy or a refused load: the report keeps its proposals, without a model call
				analysis.Error = refusal
			} else {
				sysP, usrP := datafactory.BuildAdvisorPrompt(evidence, research, proposals, locale)
				if gStats, gErr := rt.dataFactory.GraphStats(ctx); gErr == nil && gStats.TotalNodes > 0 {
					if gPack, pErr := rt.dataFactory.BuildContextPack(ctx, "cost savings fine-tune train from scratch top projects", datafactory.ContextPackOptions{
						BudgetTokens: 600,
						MaxHops:      2,
					}); pErr == nil && gPack.FormattedPrompt != "" {
						usrP += "\n\n## Graph-Vector Workspace Context\n" + gPack.FormattedPrompt
					}
				}
				aiCtx, cancelAI := context.WithTimeout(ctx, 90*time.Second)
				md, aiErr := rt.callLocalAIText(aiCtx, backend, chosenModel, sysP, usrP)
				cancelAI()
				analysis.Provider = backend.Provider
				analysis.Model = chosenModel
				if aiErr != nil {
					analysis.Error = datafactory.PublicError(aiErr)
				} else {
					analysis.Used = true
					analysis.Markdown = md
					analysis.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
				}
			}
		}

		report := datafactory.AdvisorReport{
			GeneratedAt: time.Now().UTC().Format(time.RFC3339),
			Evidence:    evidence,
			Research:    research,
			Proposals:   proposals,
			LocalAI:     analysis,
		}
		if err := rt.dataFactory.SaveAdvisorReport(report); err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "advisor_save_failed", "message": datafactory.PublicError(err)})
			return
		}

		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"report":   report,
			"hardware": hw,
			"local_ai": localAIInfo,
		})
	})
}
