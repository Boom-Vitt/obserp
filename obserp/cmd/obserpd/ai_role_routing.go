package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// mlxEmbedProtocol marks an embedding backend served in-process from an authorized MLX
// checkpoint (mlx_lm.server has no embeddings endpoint).
const mlxEmbedProtocol = "mlx-embed"

// mlxRerankProtocol marks a reranker served in-process from an authorized MLX checkpoint.
const mlxRerankProtocol = "mlx-rerank"

// mlxVisionProtocol marks OCR and image chat on a trusted vision checkpoint, served by the
// resident MLX server from the same weights as chat.
const mlxVisionProtocol = "mlx-vision"

// mlxSpeechProtocol marks local speech transcription on a trusted MLX checkpoint.
const mlxSpeechProtocol = "mlx-speech"

// Cache local inventory and trust checks across requests.
const rolePlanTTL = 10 * time.Minute

var localAIRoles = []string{"chat", "embedding", "ocr", "vision", "asr", "rerank"}

// rolePlanFor probes this host's authorized weights and loopback inventories. Tests replace it
// so they never reach the developer's real models.
var rolePlanFor = func(ctx context.Context, store *datafactory.Store) []datafactory.LocalRoleBackend {
	return store.InstalledRolePlan(ctx, toAdvisorHardware(bundle.DetectHardware(ctx)))
}

// A fallback lasts for this process only. A fresh start retries the preferred
// model, and an explicit image or alternate selection is never sticky.
func (rt *daemonRuntime) isChatFallback(m *managedAIRuntime, plan []datafactory.LocalRoleBackend) bool {
	if m == nil || m != rt.rolePlans.fallback.Load() || !m.isAlive() {
		return false
	}
	selected, ok := datafactory.DirectChatChoice(plan, m.ModelID, false)
	return ok && selected.Model == m.ModelID
}

type rolePlanCache struct {
	fallback atomic.Pointer[managedAIRuntime]
	mu       sync.Mutex
	plan     []datafactory.LocalRoleBackend
	at       time.Time
	running  chan struct{}
}

// roleRoute is the daemon's serving decision for one role. Model is a repo id or GGUF
// tag, never a host path. Served is false when nothing on this host serves the planned model.
type roleRoute struct {
	Role    string `json:"role"`
	Planned string `json:"planned_backend"`
	Model   string `json:"model,omitempty"`
	Served  bool   `json:"served"`
	Reason  string `json:"reason"`
	backend localAIBackend
	modelID string // the id the serving backend expects
}

// localRolePlan returns the cached plan, starting a refresh when it is missing or stale.
// A stale plan keeps being served during the refresh so ingest and query embeddings agree.
func (rt *daemonRuntime) localRolePlan(ctx context.Context, wait bool) ([]datafactory.LocalRoleBackend, bool) {
	c := &rt.rolePlans
	c.mu.Lock()
	if c.plan != nil && time.Since(c.at) < rolePlanTTL {
		plan := c.plan
		c.mu.Unlock()
		return plan, true
	}
	stale, done := c.plan, c.running
	if done == nil {
		done = make(chan struct{})
		c.running = done
		store := rt.dataFactory
		go func() {
			pctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			plan := rolePlanFor(pctx, store)
			c.mu.Lock()
			c.plan, c.at, c.running = plan, time.Now(), nil
			c.mu.Unlock()
			close(done)
		}()
	}
	c.mu.Unlock()
	if stale != nil {
		return stale, true
	}
	if !wait {
		return nil, false
	}
	select {
	case <-done:
	case <-ctx.Done():
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.plan, c.plan != nil
}

// routeRole maps the role plan onto a server this daemon can reach. wait blocks for the
// first plan; otherwise an unfinished plan reports role_plan_pending.
func (rt *daemonRuntime) routeRole(ctx context.Context, role string, wait bool) roleRoute {
	r := roleRoute{Role: role, Planned: "unavailable"}
	if rt.mobileMode || rt.dataFactory == nil {
		r.Reason = "role_plan_disabled"
		return r
	}
	if bundle.DirectMLXOnly() && bundle.CheckLocalModels() != nil {
		r.Reason = "local_models_disabled"
		return r
	}
	// Images are read on the MLX chat server, which would be a second chat model beside vLLM.
	if (role == "ocr" || role == "vision") && bundle.DirectMLXOnly() && !bundle.DirectMLXChatFor(rt.env.AIProvider) {
		r.Reason = "ai_provider_pinned"
		return r
	}
	// An operator-pinned provider is an explicit choice; per-role routing would override it.
	if !bundle.DirectMLXOnly() && (strings.TrimSpace(rt.env.AIProvider) != "" || strings.TrimSpace(rt.env.AIBaseURL) != "") {
		r.Reason = "ai_provider_pinned"
		return r
	}
	plan, ready := rt.localRolePlan(ctx, wait)
	if !ready {
		r.Reason = "role_plan_pending"
		return r
	}
	var e datafactory.LocalRoleBackend
	for _, c := range plan {
		if c.Role == role {
			e = c
			break
		}
	}
	// Inventory fallbacks must never override the model selected for staff recordings.
	if role == "asr" && bundle.DirectMLXOnly() {
		if e.Backend != "mlx" || !rt.dataFactory.TrustedStaffASR(e.Model, e.Path) {
			r.Reason = "paxa_asr_required"
			if pin := os.Getenv("OBSERP_ASR_MODEL"); pin != "" && pin != datafactory.DefaultMLXASR {
				r.Reason = "pinned_asr_required"
			}
			return r
		}
	}
	if e.Role == "" {
		r.Reason = "no_role_plan"
		return r
	}
	r.Planned, r.Model, r.Reason, r.modelID = e.Backend, e.Model, e.Reason, e.Model
	switch {
	case e.Backend == "mlx" && role == "asr" && e.Path != "":
		r.backend = localAIBackend{Provider: "mlx", Protocol: mlxSpeechProtocol, ModelPath: e.Path}
		r.Served = true
	case e.Backend == "mlx" && (role == "ocr" || role == "vision") && e.Path != "":
		r.backend = localAIBackend{Provider: "mlx", Protocol: mlxVisionProtocol, ModelPath: e.Path}
		r.Served = true
	case e.Backend == "mlx" && role == "rerank" && e.Path != "":
		r.backend = localAIBackend{Provider: "mlx", Protocol: mlxRerankProtocol, ModelPath: e.Path}
		r.Served = true
	case e.Backend == "mlx" && role == "embedding":
		r.backend = localAIBackend{Provider: "mlx", Protocol: mlxEmbedProtocol, ModelPath: e.Path}
		r.Served = true
	case e.Backend == "mlx" && role == "chat":
		if m := rt.aiSeats.resident.Load(); rt.isChatFallback(m, plan) {
			e, _ = datafactory.DirectChatChoice(plan, m.ModelID, false)
			r.Model, r.Reason = e.Model, "mlx_memory_fallback"
		}
		if b, id, ok := rt.mlxServerFor(ctx, e); ok {
			r.backend, r.modelID, r.Served = b, id, true
		} else {
			r.Reason = "mlx_server_not_serving_checkpoint"
		}
	case e.Backend == "mlx":
		r.Reason = "mlx_" + role + "_not_served_by_daemon"
	case e.Backend == "llamacpp":
		r.Reason = "gguf_server_not_running"
	}
	return r
}

// mlxServerFor finds a running mlx_lm.server that loaded exactly the planned checkpoint.
func (rt *daemonRuntime) mlxServerFor(ctx context.Context, e datafactory.LocalRoleBackend) (localAIBackend, string, bool) {
	want := e.Path
	if real, err := filepath.EvalSymlinks(e.Path); err == nil {
		want = real
	}
	if bundle.DirectMLXOnly() {
		m := rt.activeManagedRuntime()
		if m != nil && m.automatic && m.ModelID == e.Model && (m.healthyAt.Load() > time.Now().Add(-aiHealthyFor).UnixNano() || probeLoopbackEndpointOK(ctx, m.Origin+"/health")) {
			return localAIBackend{Provider: "mlx", Protocol: "openai", Origin: m.Origin}, e.Model, true
		}
		return localAIBackend{}, "", false
	}
	var origins []string
	if m := rt.activeManagedRuntime(); m != nil && m.Provider == "mlx" {
		if m.automatic && m.ModelID == e.Model && probeLoopbackEndpointOK(ctx, m.Origin+"/health") {
			return localAIBackend{Provider: "mlx", Protocol: "openai", Origin: m.Origin}, m.ModelID, true
		}
		origins = append(origins, m.Origin)
	}
	if raw := strings.TrimSpace(rt.env.MLXHost); raw != "" {
		if o, err := validateLoopbackAIOrigin(raw, defaultMLXOrigin); err == nil {
			origins = append(origins, o)
		}
	}
	origins = append(origins, defaultMLXOrigin)
	for _, origin := range origins {
		b := localAIBackend{Provider: "mlx", Protocol: "openai", Origin: origin}
		inv, err := rt.fetchBackendModels(ctx, b)
		if err != nil {
			continue
		}
		for _, m := range inv {
			if m.Name == want || m.Name == e.Path {
				return b, m.Name, true
			}
		}
	}
	return localAIBackend{}, "", false
}

func hasModel(models []localModelInfo, name string) bool {
	for _, m := range models {
		if m.Name == name {
			return true
		}
	}
	return false
}

// routedChatDefault returns the planned chat backend, its inventory and model when nothing
// explicit was chosen, the server is up and the actor may use the model. Otherwise model is
// empty and reason says why the caller's existing default applies.
func (rt *daemonRuntime) routedChatDefault(ctx context.Context, actor erpwire.Actor) (localAIBackend, []localModelInfo, string, string) {
	r := rt.routeRole(ctx, "chat", false)
	if !r.Served {
		return localAIBackend{}, nil, "", r.Reason
	}
	inv, err := rt.fetchBackendModels(ctx, r.backend)
	if err != nil {
		return localAIBackend{}, nil, "", "chat_route_inventory_unavailable"
	}
	if chosen, status, _ := rt.resolveVerifiedModel(ctx, actor, r.modelID, "", inv, false); status != 0 || chosen != r.modelID {
		return localAIBackend{}, nil, "", "chat_route_model_not_authorized"
	}
	return r.backend, inv, r.modelID, ""
}

// embeddingRoute is the single embedding decision for RAG ingest, RAG query and the Data
// Factory graph. It returns the backend, the id to call it with, and the stored label.
func (rt *daemonRuntime) embeddingRoute(ctx context.Context) (localAIBackend, string, string) {
	if r := rt.routeRole(ctx, "embedding", true); r.Served {
		return r.backend, r.modelID, r.Model
	}
	b, models, _, _, err := rt.resolveAIBackendAndModels(ctx)
	if err != nil {
		return localAIBackend{}, "", ""
	}
	m := chooseEmbeddingModel(models)
	return b, m, m
}

// ocrReady: Tesseract, or an OCR role served by an installed, trusted checkpoint (the plan only
// lists those), as on a DirectMLXOnly Mac whose discovery skips the model inventory.
func ocrReady(routes []roleRoute, hasTesseract bool) bool {
	return hasTesseract || slices.ContainsFunc(routes, func(r roleRoute) bool { return r.Role == "ocr" && r.Served })
}

// roleRoutingStatus reports every role without blocking on the first plan. ASR is dispatched
// only on MLX (voice input); any other ASR plan is reported, never served.
func (rt *daemonRuntime) roleRoutingStatus(ctx context.Context) []roleRoute {
	out := make([]roleRoute, 0, len(localAIRoles))
	for _, role := range localAIRoles {
		r := rt.routeRole(ctx, role, false)
		if role == "asr" && r.backend.Protocol != mlxSpeechProtocol {
			r.Served = false
			if r.Planned != "unavailable" {
				r.Reason = "asr_not_dispatched_by_daemon"
			}
		}
		out = append(out, r)
	}
	return out
}
