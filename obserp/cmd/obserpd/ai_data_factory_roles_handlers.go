package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

func (rt *daemonRuntime) handleDataFactoryRoles(nowFn func() time.Time) http.HandlerFunc {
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
			roles, err := rt.dataFactory.ListBotRoles(ctx)
			if err != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "roles_list_failed", "message": datafactory.PublicError(err)})
				return
			}
			_, _, localAI := rt.inspectLocalAIForAdvisor(ctx, actor)
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
				"roles":        roles,
				"capabilities": rt.dataFactory.DetectFineTuneCapabilities(),
				"local_ai":     localAI,
			})
		case http.MethodPost:
			var req datafactory.CreateRoleInput
			if err := rpcutil.DecodeJSON(r, 32*1024, &req); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			role, err := rt.dataFactory.UpsertBotRole(ctx, req)
			if err != nil {
				writeRoleError(w, "role_save_failed", err)
				return
			}
			roles, _ := rt.dataFactory.ListBotRoles(ctx)
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"role": role, "roles": roles})
		case http.MethodDelete:
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			if id == "" {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "id_required"})
				return
			}
			if err := rt.dataFactory.DeleteBotRole(ctx, id); err != nil {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "role_delete_failed", "message": datafactory.PublicError(err)})
				return
			}
			roles, _ := rt.dataFactory.ListBotRoles(ctx)
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "roles": roles})
		}
	})
}

func (rt *daemonRuntime) handleDataFactoryRoleDataset(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		var req struct {
			RoleID string `json:"role_id"`
		}
		if err := rpcutil.DecodeJSON(r, 8*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		summary, err := rt.dataFactory.BuildRoleDataset(ctx, req.RoleID)
		if err != nil {
			writeRoleError(w, "dataset_build_failed", err)
			return
		}
		role, _, _ := rt.dataFactory.GetBotRole(ctx, req.RoleID)
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"summary": summary, "role": role})
	})
}

func (rt *daemonRuntime) handleDataFactoryRoleFineTune(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		if r.Method == http.MethodGet {
			roleID := strings.TrimSpace(r.URL.Query().Get("role_id"))
			runs, err := rt.dataFactory.ListFineTuneRuns(ctx, roleID, 20)
			if err != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "finetune_list_failed", "message": datafactory.PublicError(err)})
				return
			}
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
				"runs":         runs,
				"capabilities": rt.dataFactory.DetectFineTuneCapabilities(),
			})
			return
		}

		var req datafactory.FineTuneOptions
		if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		method := strings.TrimSpace(req.Method)
		if method == "" && bundle.DirectMLXOnly() {
			method = "mlx_lora"
			req.Method = method
		}
		if bundle.DirectMLXOnly() && method != "mlx_lora" {
			rpcutil.WriteJSON(w, 422, map[string]string{"error": "mlx_lora_required", "message": "Choose MLX LoRA and a trusted installed local base model."})
			return
		}

		ftCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		run, role, err := rt.dataFactory.RunRoleFineTune(ftCtx, req)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "finetune_failed",
				"message": datafactory.PublicError(err),
				"run":     run,
				"role":    role,
			})
			return
		}
		roles, _ := rt.dataFactory.ListBotRoles(ctx)
		runs, _ := rt.dataFactory.ListFineTuneRuns(ctx, "", 20)
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"run":   run,
			"role":  role,
			"roles": roles,
			"runs":  runs,
		})
	})
}

func (rt *daemonRuntime) handleDataFactoryRoleFeedback(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, _, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		var req struct {
			RoleID   string `json:"role_id"`
			Prompt   string `json:"prompt"`
			Response string `json:"response"`
			Model    string `json:"model"`
		}
		if err := rpcutil.DecodeJSON(r, 2*1024*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		role, err := rt.dataFactory.RecordRoleFeedback(ctx, req.RoleID, req.Prompt, req.Response, req.Model)
		if err != nil {
			writeRoleError(w, "feedback_failed", err)
			return
		}
		roles, _ := rt.dataFactory.ListBotRoles(ctx)
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":    true,
			"role":  role,
			"roles": roles,
		})
	})
}

func (rt *daemonRuntime) handleDataFactoryBenchmark(nowFn func() time.Time) http.HandlerFunc {
	return phiguard.Respond(func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
			return
		}
		ctx, actor, ok := rt.requireDataFactoryAdmin(w, r, nowFn())
		if !ok {
			return
		}
		if r.Method == http.MethodGet {
			roleID := strings.TrimSpace(r.URL.Query().Get("role_id"))
			runs, err := rt.dataFactory.ListBenchmarkRuns(ctx, roleID, 10)
			if err != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "benchmark_list_failed", "message": datafactory.PublicError(err)})
				return
			}
			var latest *datafactory.BenchmarkReport
			if len(runs) > 0 {
				cp := runs[0]
				latest = &cp
			}
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
				"latest": latest,
				"runs":   runs,
			})
			return
		}

		var req datafactory.BenchmarkOptions
		if r.ContentLength != 0 {
			if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
		}
		roleID := strings.TrimSpace(req.RoleID)
		if roleID == "" {
			roleID = "erp_accountant"
		}
		var chatFn datafactory.BenchmarkChatFunc
		if mlxRun, isMLX := rt.dataFactory.FindCompletedMLXAdapterRun(ctx, roleID, req.FineTunedModel); isMLX {
			req.RoleID = roleID
			if bundle.DirectMLXOnly() && req.BaseModel != "" {
				plan, _ := rt.localRolePlan(ctx, true)
				if m, ok := datafactory.DirectChatChoice(plan, req.BaseModel, false); ok {
					req.BaseModel = m.Path
				}
			}
			req.FineTunedModel = mlxRun.ArtifactPath
			req.RequireInventory = false
			chatFn = func(cCtx context.Context, model, sysP, usrP string, temp float64) (string, error) {
				adapter := ""
				if model == mlxRun.ArtifactPath {
					adapter = mlxRun.ArtifactPath
				}
				return rt.dataFactory.CallMLXChat(cCtx, roleID, mlxRun.BaseModel, adapter, sysP, usrP, temp)
			}
		} else {
			if bundle.DirectMLXOnly() {
				rpcutil.WriteJSON(w, 422, map[string]string{"error": "mlx_adapter_required", "message": "Complete a local MLX LoRA run for this role before benchmarking it."})
				return
			}
			backend, models, _ := rt.inspectLocalAIForAdvisor(ctx, actor)
			if backend.Origin == "" {
				rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{
					"error":   "local_ai_unavailable",
					"message": "Start llama.cpp, vLLM or MLX on 127.0.0.1 to run live benchmarks.",
				})
				return
			}
			if strings.TrimSpace(req.FineTunedModel) != "" {
				resolvedFT, ftErrStatus, ftErrCode := rt.resolveVerifiedModel(ctx, actor, req.FineTunedModel, "", models, true)
				if ftErrStatus != 0 {
					rpcutil.WriteJSON(w, ftErrStatus, map[string]string{
						"error":   ftErrCode,
						"message": "Fine-tuned model is unauthorized or not present in verified local inventory.",
					})
					return
				}
				req.FineTunedModel = resolvedFT
			}
			resolvedBase, errStatus, errCode := rt.resolveVerifiedModel(ctx, actor, req.BaseModel, "", models, false)
			if errStatus != 0 {
				rpcutil.WriteJSON(w, errStatus, map[string]string{
					"error":   errCode,
					"message": "Base model is unauthorized or not present in verified local inventory.",
				})
				return
			}
			req.BaseModel = resolvedBase
			req.VerifiedModels = modelNameList(rt.filterModelsForActor(ctx, actor, models))
			req.RequireInventory = true
			chatFn = func(cCtx context.Context, model, sysP, usrP string, temp float64) (string, error) {
				return rt.callLocalAITextBudgeted(cCtx, backend, model, sysP, usrP, 420)
			}
		}

		bCtx, cancel := context.WithTimeout(ctx, 6*time.Minute)
		defer cancel()
		report, err := rt.dataFactory.RunThreeWayBenchmark(bCtx, req, chatFn)
		if err != nil {
			writeRoleError(w, "benchmark_failed", err)
			return
		}
		runs, _ := rt.dataFactory.ListBenchmarkRuns(ctx, "", 10)
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"report": report,
			"runs":   runs,
		})
	})
}

// writeRoleError answers a patient-data refusal as 422 with a Thai sentence the UI shows as is; anything else as 400.
func writeRoleError(w http.ResponseWriter, code string, err error) {
	if errors.Is(err, phiguard.ErrBlocked) {
		rpcutil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "patient_data_blocked", "message": "ข้อความนี้มีข้อมูลระบุตัวผู้ป่วย จึงไม่ได้ใช้ฝึกหรือส่งให้ AI ลบเลขหรือชื่อผู้ป่วยออกแล้วลองใหม่"})
		return
	}
	rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": code, "message": datafactory.PublicError(err)})
}
