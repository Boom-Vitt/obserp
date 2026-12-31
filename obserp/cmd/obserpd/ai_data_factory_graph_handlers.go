package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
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

func (rt *daemonRuntime) cancelDataFactoryJobs() {
	rt.dfJobMu.Lock()
	if rt.dfPipelineStop != nil {
		rt.dfPipelineStop()
		rt.dfPipelineStop = nil
	}
	rt.dfPipelineRun = false
	rt.dfClosed = true
	rt.dfActiveOrg = ""
	rt.dfLearnQueue = nil
	rt.dfActorCreds = nil
	rt.dfMemoryRetryOrg = ""
	if rt.dfMemoryRetryTimer != nil {
		rt.dfMemoryRetryTimer.Stop()
		rt.dfMemoryRetryTimer = nil
	}
	for id, cancel := range rt.dfTaskCancels {
		if cancel != nil {
			cancel()
		}
		delete(rt.dfTaskCancels, id)
	}
	rt.dfJobMu.Unlock()
}

func (rt *daemonRuntime) activeDataFactoryTaskIDs(ctx context.Context) []string {
	if !datafactory.OwnerView(ctx) {
		return []string{}
	}
	rt.dfJobMu.Lock()
	defer rt.dfJobMu.Unlock()
	out := make([]string, 0, len(rt.dfTaskCancels))
	for id := range rt.dfTaskCancels {
		out = append(out, id)
	}
	return out
}

func (rt *daemonRuntime) isDataFactoryPipelineRunning() bool {
	rt.dfJobMu.Lock()
	defer rt.dfJobMu.Unlock()
	return rt.dfPipelineRun
}

// startDataFactoryPipelineLocked runs the indexing pipeline in the background; the caller holds dfJobMu.
func (rt *daemonRuntime) startDataFactoryPipelineLocked(ctx context.Context, opts datafactory.PipelineOptions) {
	bgCtx, cancel := context.WithTimeout(phiguard.Gate(ctx), 10*time.Minute) // pipeline sends are screened whole (D3i)
	rt.dfPipelineRun = true
	rt.dfPipelineStop = cancel
	rt.dfJobWG.Add(1)
	go func() {
		defer rt.dfJobWG.Done()
		defer cancel()
		defer func() {
			rt.dfJobMu.Lock()
			rt.dfPipelineRun = false
			rt.dfPipelineStop = nil
			rt.dfJobMu.Unlock()
			// A knowledge upload queued while the pipeline held the job slot starts now.
			rt.startNextKnowledgeLearn()
		}()
		_, _ = rt.dataFactory.RunWorkflowPipeline(bgCtx, opts)
	}()
}

func (rt *daemonRuntime) makeDataFactoryEmbedder(ctx context.Context) datafactory.EmbedderFunc {
	backend, embedCall, embedModel := rt.embeddingRoute(ctx)
	if embedCall == "" {
		return nil
	}
	return func(callCtx context.Context, texts []string) ([][]float32, string, bool) {
		var vecs [][]float32
		var ok bool
		if phiguard.Do(texts, func() error { vecs, ok = rt.embedTextsBackend(callCtx, backend, embedCall, texts); return nil }) != nil {
			return nil, embedModel, false
		}
		return vecs, embedModel, ok
	}
}

func (rt *daemonRuntime) resolveLocalAIModelFn(ctx context.Context, actor erpwire.Actor, requestedModel string, allowLocalAI bool) (datafactory.TaskLLMFunc, datafactory.EmbedderFunc, int, string) {
	embedder := rt.makeDataFactoryEmbedder(ctx)
	if !allowLocalAI {
		return nil, embedder, 0, ""
	}
	backend, models, _ := rt.inspectLocalAIForAdvisor(ctx, actor)
	trimmed := strings.TrimSpace(requestedModel)
	chosen, errStatus, errCode := rt.resolveVerifiedModel(ctx, actor, trimmed, "", models, trimmed != "")
	if errStatus != 0 && trimmed != "" {
		return nil, embedder, errStatus, errCode
	}
	if trimmed == "" {
		if rb, inv, rm, _ := rt.routedChatDefault(ctx, actor); rm != "" {
			backend, models, chosen = rb, inv, rm
		}
	}
	if chosen == "" || len(models) == 0 {
		return nil, embedder, 0, ""
	}
	llmFn := func(callCtx context.Context, sysP, usrP string, _, maxTok int) (string, error) {
		// The seat lasts until its ctx ends: a call-sized ctx frees it between calls of a long task.
		callCtx, cancel := context.WithCancel(callCtx)
		defer cancel()
		if !rt.canUseModel(callCtx, actor, chosen) {
			return "", errors.New("model access denied for bound workspace")
		}
		current := backend
		if bundle.DirectMLXOnly() {
			// A refused seat or load (ai_busy past the user's places or the cap) stops the call, as in chat.
			if _, msg, refused := modelLoadRefused(rt.demandLocalChat(callCtx, actor, chosen)); refused {
				return "", errors.New(msg)
			}
			current, _ = rt.resolveLocalAIBackend(callCtx)
			if current.Origin == "" {
				return "", errors.New("the authorized direct MLX chat runtime could not start")
			}
		}
		return rt.callLocalAITextBudgeted(callCtx, current, chosen, sysP, usrP, maxTok)
	}
	return llmFn, embedder, 0, ""
}

func (rt *daemonRuntime) handleDataFactoryGraphStats(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		ctx, actor, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		stats, err := rt.dataFactory.GraphViewStats(ctx)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "graph_stats_failed", "message": datafactory.PublicError(err)})
			return
		}
		confirmedRoots, err := rt.dataFactory.ConfirmedWorkspaceRoots(ctx)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "confirmed_roots_failed", "message": datafactory.PublicError(err)})
			return
		}
		_, _, localAI := rt.inspectLocalAIForAdvisor(ctx, actor)
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"stats":            stats,
			"local_ai":         localAI,
			"pipeline_running": rt.isDataFactoryPipelineRunning(),
			"active_task_ids":  rt.activeDataFactoryTaskIDs(ctx),
			"confirmed_roots":  confirmedRoots,
		})
	})
}

func (rt *daemonRuntime) appDataFactoryDocsDir() (string, bool) {
	home := strings.TrimSpace(rt.dataFactoryHome)
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			return "", false
		}
	}
	physicalHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return "", false
	}
	dataDir := strings.TrimSpace(rt.dataDir)
	if dataDir == "" || !filepath.IsAbs(dataDir) {
		return "", false
	}
	physicalParent, err := filepath.EvalSymlinks(filepath.Dir(filepath.Clean(dataDir)))
	if err != nil {
		return "", false
	}
	candidate := filepath.Join(physicalParent, "data-factory-docs")
	info, err := os.Lstat(candidate)
	if err != nil || !info.IsDir() {
		return "", false
	}
	rel, err := filepath.Rel(physicalHome, candidate)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", false
	}
	return candidate, true
}

// webPipelineRoots validates web/UI scan roots against the home boundary while allowing the app's own data-factory-docs folder.
// A stored confirmed root gets the same check on every run: one that fails it (missing, redirected, or confirmed
// outside the home rules, e.g. by the CLI or an older build) is skipped and logged, so the other roots still run.
// When every requested root is such a skipped one the run fails closed with ErrScanRootUnavailable.
func (rt *daemonRuntime) webPipelineRoots(requested, confirmed []string) ([]string, error) {
	if len(requested) == 0 {
		return nil, datafactory.ErrScanRootsRequired
	}
	home := strings.TrimSpace(rt.dataFactoryHome)
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	appDocs, hasAppDocs := rt.appDataFactoryDocsDir()
	roots := make([]string, 0, len(requested))
	skipped := 0
	for _, input := range requested {
		cand := strings.TrimSpace(input)
		if strings.HasPrefix(cand, "~/") && home != "" {
			cand = filepath.Join(home, cand[2:])
		}
		if hasAppDocs {
			if filepath.IsAbs(cand) {
				cleanCand := filepath.Clean(cand)
				if filepath.Base(cleanCand) == "data-factory-docs" {
					if info, lErr := os.Lstat(cleanCand); lErr == nil && info.IsDir() {
						if pDir, pErr := filepath.EvalSymlinks(filepath.Dir(cleanCand)); pErr == nil && filepath.Join(pDir, "data-factory-docs") == appDocs {
							roots = append(roots, appDocs)
							continue
						}
					}
				}
			}
		}
		res, err := datafactory.WebScanRoots(rt.dataFactoryHome, []string{input})
		if err != nil {
			if filepath.IsAbs(cand) && slices.Contains(confirmed, filepath.Clean(cand)) {
				log.Printf("data factory: skipping confirmed root that fails the home check: %v", err)
				skipped++
				continue
			}
			return nil, err
		}
		roots = append(roots, res[0])
	}
	if len(roots) == 0 && skipped > 0 {
		return nil, datafactory.ErrScanRootUnavailable
	}
	return roots, nil
}

func (rt *daemonRuntime) handleDataFactoryPipelineRoots(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		if r.Method == http.MethodGet {
			confirmed, err := rt.dataFactory.ConfirmedWorkspaceRoots(ctx)
			if err != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "confirmed_roots_failed", "message": datafactory.PublicError(err)})
				return
			}
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"confirmed_roots": confirmed})
			return
		}
		var req struct {
			Roots   []string `json:"roots"`
			Confirm bool     `json:"confirm"`
			Remove  bool     `json:"remove"`
		}
		if err := rpcutil.DecodeJSON(r, 32*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if req.Confirm && req.Remove {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
				"error":   "invalid_request",
				"message": "Specify either confirm or remove, not both.",
			})
			return
		}
		if req.Remove {
			if len(req.Roots) == 0 {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
					"error":   "roots_required",
					"message": datafactory.PublicError(datafactory.ErrScanRootsRequired),
				})
				return
			}
			home := strings.TrimSpace(rt.dataFactoryHome)
			if home == "" {
				home, _ = os.UserHomeDir()
			}
			expanded := make([]string, 0, len(req.Roots))
			for _, input := range req.Roots {
				name := strings.TrimSpace(input)
				if strings.HasPrefix(name, "~/") && home != "" {
					name = filepath.Join(home, name[2:])
				}
				if name == "" || strings.IndexByte(name, 0) >= 0 || !filepath.IsAbs(name) {
					rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_root", "message": "Scan folder is invalid."})
					return
				}
				expanded = append(expanded, name)
			}
			confirmed, err := rt.dataFactory.RemoveConfirmedWorkspaceRoots(ctx, expanded)
			if err != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "remove_roots_failed", "message": datafactory.PublicError(err)})
				return
			}
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"confirmed_roots": confirmed})
			return
		}
		if !req.Confirm {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
				"error":   "confirm_required",
				"message": "Folder confirmation requires confirm=true naming each folder to index.",
			})
			return
		}
		cleanRoots, err := rt.webPipelineRoots(req.Roots, nil)
		if err != nil {
			code := "invalid_root"
			if errors.Is(err, datafactory.ErrScanRootsRequired) {
				code = "roots_required"
			}
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": code, "message": datafactory.PublicError(err)})
			return
		}
		if _, err := rt.dataFactory.ConfirmWorkspaceRoots(ctx, cleanRoots); err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "confirm_roots_failed", "message": datafactory.PublicError(err)})
			return
		}
		confirmed, err := rt.dataFactory.ConfirmedWorkspaceRoots(ctx)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "confirmed_roots_failed", "message": datafactory.PublicError(err)})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"confirmed_roots": confirmed,
			"resolved_roots":  cleanRoots,
		})
	})
}

// dataFactoryViewer marks ctx with who reads the Data Factory store: the owner sees their own AI
// work (sessions, transcripts, agents, tasks), everyone else the business data (datafactory/owner_only.go).
func dataFactoryViewer(ctx context.Context, actor erpwire.Actor) context.Context {
	return datafactory.ViewAs(ctx, actor.Role() == erpwire.Owner)
}

// handleDataFactoryGraphView serves the nodes and links of the graph page. ?id= (repeatable)
// returns those nodes with their direct neighbours; without it, the most linked nodes up to ?limit=.
func (rt *daemonRuntime) handleDataFactoryGraphView(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		opts := datafactory.GraphViewOptions{IDs: r.URL.Query()["id"]}
		opts.Limit, _ = strconv.Atoi(r.URL.Query().Get("limit"))
		view, err := rt.dataFactory.GraphView(ctx, opts)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "graph_view_failed", "message": datafactory.PublicError(err)})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, view)
	})
}

func (rt *daemonRuntime) handleDataFactoryGraphQuery(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		var req struct {
			Query        string   `json:"query"`
			BudgetTokens int      `json:"budget_tokens"`
			Hops         int      `json:"hops"`
			IncludeKinds []string `json:"include_kinds"`
		}
		if r.Method == http.MethodPost {
			if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
		} else {
			req.Query = r.URL.Query().Get("q")
			if rawB := strings.TrimSpace(r.URL.Query().Get("budget")); rawB != "" {
				if n, err := strconv.Atoi(rawB); err == nil {
					req.BudgetTokens = n
				}
			}
			if rawH := strings.TrimSpace(r.URL.Query().Get("hops")); rawH != "" {
				if n, err := strconv.Atoi(rawH); err == nil {
					req.Hops = n
				}
			}
		}
		req.Query = strings.TrimSpace(req.Query)
		if req.Query == "" {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "query_required"})
			return
		}
		if req.BudgetTokens <= 0 {
			req.BudgetTokens = 3072
		}
		if req.Hops <= 0 {
			req.Hops = 2
		}
		pack, err := rt.dataFactory.BuildContextPack(ctx, req.Query, datafactory.ContextPackOptions{
			BudgetTokens: req.BudgetTokens,
			MaxHops:      req.Hops,
			IncludeKinds: req.IncludeKinds,
			Embedder:     rt.makeDataFactoryEmbedder(ctx),
		})
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "graph_query_failed", "message": datafactory.PublicError(err)})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, pack)
	})
}

func (rt *daemonRuntime) handleDataFactoryPipelineRun(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, actor, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		var req struct {
			Roots                []string `json:"roots"`
			MaxFiles             int      `json:"max_files"`
			IncludeDisk          *bool    `json:"include_disk"`
			IncludeSessions      *bool    `json:"include_sessions"`
			IncludeOCR           *bool    `json:"include_ocr"`
			SummarizeCommunities bool     `json:"summarize_communities"`
			Model                string   `json:"model"`
			Sync                 bool     `json:"sync"`
		}
		if r.ContentLength != 0 {
			if err := rpcutil.DecodeJSON(r, 32*1024, &req); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
		}

		includeDisk := req.IncludeDisk == nil || *req.IncludeDisk
		includeSessions := req.IncludeSessions == nil || *req.IncludeSessions
		includeOCR := req.IncludeOCR == nil || *req.IncludeOCR
		if !includeDisk && !includeSessions && !includeOCR {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "no_pipeline_sources"})
			return
		}

		stored, _ := rt.dataFactory.ConfirmedWorkspaceRoots(ctx)
		cleanRoots, err := rt.webPipelineRoots(req.Roots, stored)
		if err != nil {
			code := "invalid_root"
			msg := "Scan folder is invalid."
			if errors.Is(err, datafactory.ErrScanRootsRequired) {
				code = "roots_required"
				msg = "Specify at least one confirmed folder to index; empty roots are not allowed."
			}
			if errors.Is(err, datafactory.ErrScanRootUnavailable) {
				rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "root_unavailable", "message": datafactory.PublicError(err)})
				return
			}
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": code, "message": msg})
			return
		}
		confirmedRoots, err := rt.dataFactory.RequireConfirmedRoots(ctx, cleanRoots)
		if err != nil {
			if errors.Is(err, datafactory.ErrUnconfirmedScanRoot) {
				rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "unconfirmed_root", "message": datafactory.PublicError(err)})
				return
			}
			if errors.Is(err, datafactory.ErrScanRootUnavailable) {
				rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "root_unavailable", "message": datafactory.PublicError(err)})
				return
			}
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "confirm_check_failed", "message": datafactory.PublicError(err)})
			return
		}

		llmFn, embedder, errStatus, errCode := rt.resolveLocalAIModelFn(ctx, actor, req.Model, req.SummarizeCommunities)
		if errStatus != 0 {
			rpcutil.WriteJSON(w, errStatus, map[string]string{
				"error":   errCode,
				"message": "Selected model is unauthorized or not present in verified local inventory.",
			})
			return
		}
		var sumFn func(ctx context.Context, systemPrompt, userPrompt string) (string, error)
		sumTop := 0
		if req.SummarizeCommunities && llmFn != nil {
			sumTop = 6
			sumFn = func(sCtx context.Context, sysP, usrP string) (string, error) {
				return phiguard.Call([]string{sysP, usrP}, func() (string, error) { return llmFn(sCtx, sysP, usrP, 3072, 400) })
			}
		}

		opts := datafactory.PipelineOptions{
			Roots:              confirmedRoots,
			MaxFiles:           req.MaxFiles,
			IncludeDisk:        includeDisk,
			IncludeSessions:    includeSessions,
			IncludeOCR:         includeOCR,
			BuildSemanticLinks: true,
			SummarizeTopN:      sumTop,
			Embedder:           embedder,
			SummarizeFunc:      sumFn,
		}

		rt.dfJobMu.Lock()
		if rt.dfPipelineRun {
			rt.dfJobMu.Unlock()
			runs, _ := rt.dataFactory.ListPipelineRuns(ctx, 3)
			rpcutil.WriteJSON(w, http.StatusConflict, map[string]any{
				"error":   "pipeline_already_running",
				"running": true,
				"runs":    runs,
			})
			return
		}

		if req.Sync {
			runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			rt.dfPipelineRun = true
			rt.dfPipelineStop = cancel
			rt.dfJobMu.Unlock()

			defer func() {
				cancel()
				rt.dfJobMu.Lock()
				rt.dfPipelineRun = false
				rt.dfPipelineStop = nil
				rt.dfJobMu.Unlock()
				rt.startNextKnowledgeLearn()
			}()

			run, err := rt.dataFactory.RunWorkflowPipeline(runCtx, opts)
			stats, sErr := rt.dataFactory.GraphStats(ctx)
			if err != nil {
				errPayload := map[string]any{
					"error":   "pipeline_failed",
					"message": datafactory.PublicError(err),
					"run":     run,
				}
				if sErr == nil {
					errPayload["stats"] = stats
				}
				rpcutil.WriteJSON(w, http.StatusInternalServerError, errPayload)
				return
			}
			if sErr != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "graph_stats_failed", "message": datafactory.PublicError(sErr)})
				return
			}
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
				"running": false,
				"run":     run,
				"stats":   stats,
			})
			return
		}

		rt.startDataFactoryPipelineLocked(context.Background(), opts)
		rt.dfJobMu.Unlock()

		stats, sErr := rt.dataFactory.GraphStats(ctx)
		if sErr != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "graph_stats_failed", "message": datafactory.PublicError(sErr)})
			return
		}
		rpcutil.WriteJSON(w, http.StatusAccepted, map[string]any{
			"started": true,
			"running": true,
			"stats":   stats,
		})
	})
}

func (rt *daemonRuntime) handleDataFactoryPipelineStatus(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		runs, err := rt.dataFactory.ListPipelineRuns(ctx, 8)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "pipeline_status_failed", "message": datafactory.PublicError(err)})
			return
		}
		stats, err := rt.dataFactory.GraphStats(ctx)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "graph_stats_failed", "message": datafactory.PublicError(err)})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"running": rt.isDataFactoryPipelineRunning(),
			"runs":    runs,
			"stats":   stats,
		})
	})
}

func (rt *daemonRuntime) startLongTermTask(ctx context.Context, actor erpwire.Actor, taskID, model string, useLocalAI, sync bool) (datafactory.LongTermTask, bool, int, string) {
	llmFn, embedder, errStatus, errCode := rt.resolveLocalAIModelFn(ctx, actor, model, useLocalAI)
	if errStatus != 0 {
		return datafactory.LongTermTask{}, false, errStatus, errCode
	}

	rt.dfJobMu.Lock()
	if _, active := rt.dfTaskCancels[taskID]; active {
		rt.dfJobMu.Unlock()
		tk, _, _ := rt.dataFactory.GetLongTermTask(ctx, taskID)
		return tk, true, http.StatusConflict, "task_already_running"
	}
	if sync {
		runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		rt.dfTaskCancels[taskID] = cancel
		rt.dfJobMu.Unlock()

		defer func() {
			cancel()
			rt.dfJobMu.Lock()
			delete(rt.dfTaskCancels, taskID)
			rt.dfJobMu.Unlock()
		}()

		tk, err := rt.dataFactory.RunLongTermTask(runCtx, taskID, llmFn, embedder)
		if err != nil {
			return tk, false, http.StatusInternalServerError, datafactory.PublicError(err)
		}
		return tk, false, http.StatusOK, ""
	}

	bgCtx, cancel := context.WithTimeout(phiguard.Gate(datafactory.ViewAs(context.Background(), datafactory.OwnerView(ctx))), 15*time.Minute)
	rt.dfTaskCancels[taskID] = cancel
	rt.dfJobWG.Add(1)
	rt.dfJobMu.Unlock()

	go func() {
		defer rt.dfJobWG.Done()
		defer cancel()
		defer func() {
			rt.dfJobMu.Lock()
			delete(rt.dfTaskCancels, taskID)
			rt.dfJobMu.Unlock()
		}()
		_, _ = rt.dataFactory.RunLongTermTask(bgCtx, taskID, llmFn, embedder)
	}()

	tk, _, _ := rt.dataFactory.GetLongTermTask(ctx, taskID)
	return tk, true, http.StatusAccepted, ""
}

func (rt *daemonRuntime) handleDataFactoryTasks(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost, http.MethodDelete) {
			return
		}
		ctx, actor, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}

		switch r.Method {
		case http.MethodGet:
			if id := strings.TrimSpace(r.URL.Query().Get("id")); id != "" {
				tk, found, err := rt.dataFactory.GetLongTermTask(ctx, id)
				if err != nil {
					rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "task_load_failed", "message": datafactory.PublicError(err)})
					return
				}
				if !found {
					rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "task_not_found"})
					return
				}
				rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"task": tk})
				return
			}
			tasks, err := rt.dataFactory.ListLongTermTasks(ctx, 25)
			if err != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "tasks_list_failed", "message": datafactory.PublicError(err)})
				return
			}
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
				"tasks":           tasks,
				"active_task_ids": rt.activeDataFactoryTaskIDs(ctx),
			})

		case http.MethodPost:
			var req struct {
				Title               string                      `json:"title"`
				Goal                string                      `json:"goal"`
				Steps               []datafactory.TaskStepInput `json:"steps"`
				Model               string                      `json:"model"`
				Locale              string                      `json:"locale"`
				ContextBudgetTokens int                         `json:"context_budget_tokens"`
				UseLocalAI          *bool                       `json:"use_local_ai"`
				AutoStart           bool                        `json:"auto_start"`
				Sync                bool                        `json:"sync"`
			}
			if err := rpcutil.DecodeJSON(r, 64*1024, &req); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			if strings.TrimSpace(req.Goal) == "" {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "goal_required"})
				return
			}
			useLocalAI := req.UseLocalAI == nil || *req.UseLocalAI
			llmFn, embedder, errStatus, errCode := rt.resolveLocalAIModelFn(ctx, actor, req.Model, useLocalAI)
			if errStatus != 0 {
				rpcutil.WriteJSON(w, errStatus, map[string]string{
					"error":   errCode,
					"message": "Selected model is unauthorized or not present in verified local inventory.",
				})
				return
			}
			task, err := rt.dataFactory.CreateLongTermTask(ctx, datafactory.CreateTaskInput{
				Title:               req.Title,
				Goal:                req.Goal,
				Steps:               req.Steps,
				Model:               req.Model,
				Locale:              req.Locale,
				ContextBudgetTokens: req.ContextBudgetTokens,
			}, llmFn, embedder)
			if err != nil {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "task_create_failed", "message": datafactory.PublicError(err)})
				return
			}
			if !req.AutoStart {
				rpcutil.WriteJSON(w, http.StatusCreated, map[string]any{"task": task})
				return
			}
			startedTask, running, code, errMsg := rt.startLongTermTask(ctx, actor, task.ID, req.Model, useLocalAI, req.Sync)
			if errMsg != "" {
				rpcutil.WriteJSON(w, code, map[string]any{"error": "task_run_failed", "message": errMsg, "task": startedTask})
				return
			}
			statusOut := code
			if !req.Sync && code == http.StatusAccepted {
				statusOut = http.StatusCreated
			}
			rpcutil.WriteJSON(w, statusOut, map[string]any{
				"task":    startedTask,
				"running": running,
			})

		case http.MethodDelete:
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			if id == "" {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "id_required"})
				return
			}
			rt.dfJobMu.Lock()
			if cancel, ok := rt.dfTaskCancels[id]; ok {
				if cancel != nil {
					cancel()
				}
				delete(rt.dfTaskCancels, id)
			}
			rt.dfJobMu.Unlock()
			if err := rt.dataFactory.DeleteLongTermTask(ctx, id); err != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "task_delete_failed", "message": datafactory.PublicError(err)})
				return
			}
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
		}
	})
}

func (rt *daemonRuntime) handleDataFactoryTaskRun(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, actor, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		var req struct {
			ID         string `json:"id"`
			Model      string `json:"model"`
			UseLocalAI *bool  `json:"use_local_ai"`
			Sync       bool   `json:"sync"`
		}
		if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		id := strings.TrimSpace(req.ID)
		if id == "" {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "id_required"})
			return
		}
		tk, found, err := rt.dataFactory.GetLongTermTask(ctx, id)
		if err != nil || !found {
			rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "task_not_found"})
			return
		}
		model := strings.TrimSpace(req.Model)
		if model == "" {
			model = tk.Model
		}
		useLocalAI := req.UseLocalAI == nil || *req.UseLocalAI
		updated, running, code, errMsg := rt.startLongTermTask(ctx, actor, id, model, useLocalAI, req.Sync)
		if errMsg != "" {
			rpcutil.WriteJSON(w, code, map[string]any{"error": errMsg, "task": updated, "running": running})
			return
		}
		rpcutil.WriteJSON(w, code, map[string]any{
			"task":    updated,
			"running": running,
		})
	})
}

func (rt *daemonRuntime) handleDataFactoryTaskPause(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		var req struct {
			ID string `json:"id"`
		}
		if err := rpcutil.DecodeJSON(r, 8*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		id := strings.TrimSpace(req.ID)
		if id == "" {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "id_required"})
			return
		}
		rt.dfJobMu.Lock()
		if cancel, exists := rt.dfTaskCancels[id]; exists {
			if cancel != nil {
				cancel()
			}
			delete(rt.dfTaskCancels, id)
		}
		rt.dfJobMu.Unlock()

		_ = rt.dataFactory.PauseLongTermTask(ctx, id)
		tk, found, _ := rt.dataFactory.GetLongTermTask(ctx, id)
		if !found {
			rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "task_not_found"})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"task": tk})
	})
}
