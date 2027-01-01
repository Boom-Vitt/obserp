package main

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Boom-Vitt/obserp/internal/dynorm"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

const (
	ormMaxBody = 1 << 20
	maxORMOrgs = 1024
)

type dynamicORMAPI struct {
	rt       *daemonRuntime
	seedDemo bool

	mu     sync.Mutex
	stores map[string]dynorm.Backend
}

func registerDynamicORMRoutes(routes map[string]http.Handler, rt *daemonRuntime, seedDemo bool) {
	a := &dynamicORMAPI{
		rt:       rt,
		seedDemo: seedDemo || (rt != nil && rt.env.HospitalDemo == "1"),
		stores:   make(map[string]dynorm.Backend),
	}
	if rt != nil {
		rt.dynamicORM = a
	}

	routes["/api/v2/orm/models"] = http.HandlerFunc(a.handleModels)
	routes["/api/v2/orm/models/fields"] = http.HandlerFunc(a.handleModelFields)
	routes["/api/v2/orm/templates/install"] = http.HandlerFunc(a.handleInstallTemplate)
	routes["/api/v2/orm/records/search"] = http.HandlerFunc(a.handleSearchRecords)
	routes["/api/v2/orm/records/group"] = http.HandlerFunc(a.handleGroupRecords)
	routes["/api/v2/orm/records"] = http.HandlerFunc(a.handleRecords)
	routes["/api/v2/orm/audit"] = http.HandlerFunc(a.handleAudit)
}

func (a *dynamicORMAPI) authorize(w http.ResponseWriter, r *http.Request, capability erpwire.Capability, methods ...string) (erpwire.Actor, bool) {
	if !rpcutil.RequireMethod(w, r, methods...) {
		return erpwire.Actor{}, false
	}
	if a == nil || a.rt == nil || a.rt.now == nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return erpwire.Actor{}, false
	}
	_, actor, ok := rpcutil.RequireActor(w, r, a.rt.actorResolver, a.rt.now(), capability)
	return actor, ok
}

func (a *dynamicORMAPI) store(ctx context.Context, orgID string) (dynorm.Backend, error) {
	if orgID == "" {
		return nil, erpwire.ErrUnauthenticated
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if s, ok := a.stores[orgID]; ok {
		return s, nil
	}
	if len(a.stores) >= maxORMOrgs {
		return nil, &dynorm.Error{Kind: dynorm.ErrFull, Code: "orgs_limit", Msg: "this daemon holds as many organisation stores as it can"}
	}
	now := a.rt.now()
	if a.rt.appPool != nil {
		pg, err := dynorm.OpenPGStore(ctx, a.rt.appPool, orgID, a.seedDemo, now)
		if err != nil {
			return nil, err
		}
		a.stores[orgID] = pg
		return pg, nil
	}
	mem, err := dynorm.NewMemoryStore(a.seedDemo, now)
	if err != nil {
		return nil, err
	}
	a.stores[orgID] = mem
	return mem, nil
}

func writeORMError(w http.ResponseWriter, err error) {
	if errors.Is(err, erpwire.ErrUnauthenticated) {
		rpcutil.WriteError(w, err)
		return
	}
	var derr *dynorm.Error
	if !errors.As(err, &derr) {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error", "message": "Dynamic ORM operation failed."})
		return
	}
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, dynorm.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, dynorm.ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, dynorm.ErrForbidden):
		status = http.StatusForbidden
	case errors.Is(err, dynorm.ErrFull):
		status = http.StatusInsufficientStorage
	}
	rpcutil.WriteJSON(w, status, map[string]string{"error": derr.Code, "message": derr.Msg})
}

func (a *dynamicORMAPI) handleModels(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		actor, ok := a.authorize(w, r, "record:write", http.MethodGet)
		if !ok {
			return
		}
		store, err := a.store(r.Context(), actor.OrgID())
		if err != nil {
			writeORMError(w, err)
			return
		}
		all, err := store.ListModels(r.Context())
		if err != nil {
			writeORMError(w, err)
			return
		}
		visible := make([]dynorm.ModelWithFields, 0, len(all))
		for _, m := range a.rt.shownModels(all) {
			if erpwire.Can(actor.Role(), erpwire.Capability(m.ReadCap)) {
				visible = append(visible, m)
			}
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":                 true,
			"models":             visible,
			"templates":          a.rt.starterTemplates(),
			"extensible_targets": a.rt.studioChoices(dynorm.ExtensibleTargets),
			"field_types":        dynorm.ValidFieldTypes,
			"modules":            a.rt.studioChoices(dynorm.ValidModules),
			"capabilities":       dynorm.ValidCapabilities,
			"persistence":        store.Persistence(),
			"can_manage_schema":  erpwire.Can(actor.Role(), "settings:manage"),
			"role":               string(actor.Role()),
		})
	case http.MethodPost:
		actor, ok := a.authorize(w, r, "settings:manage", http.MethodPost)
		if !ok {
			return
		}
		var req dynorm.ModelUpsert
		if err := rpcutil.DecodeJSON(r, ormMaxBody, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if a.rt.hiddenHospitalModel(req.ModelKey) {
			writeORMError(w, dynorm.ErrModelNotFound)
			return
		}
		if a.rt.hiddenStudioChoice(req.Module) || a.rt.hiddenStudioChoice(req.ExtendsTarget) {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
				"error":   "hospital_module_off",
				"message": "The hospital module is turned off on this obserp server.",
			})
			return
		}
		store, err := a.store(r.Context(), actor.OrgID())
		if err != nil {
			writeORMError(w, err)
			return
		}
		if a.isHiddenORMModel(r.Context(), store, req.ModelKey) {
			writeORMError(w, dynorm.ErrModelNotFound)
			return
		}
		model, err := store.UpsertModel(r.Context(), req, actor.UserID(), a.rt.now())
		if err != nil {
			writeORMError(w, err)
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "model": model})
	default:
		rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost)
	}
}

func (a *dynamicORMAPI) handleModelFields(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.authorize(w, r, "settings:manage", http.MethodPost)
	if !ok {
		return
	}
	var req dynorm.FieldUpsert
	if err := rpcutil.DecodeJSON(r, ormMaxBody, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if a.rt.hiddenHospitalModel(req.ModelKey) || (req.TargetModel != "" && a.rt.hiddenHospitalModel(req.TargetModel)) {
		writeORMError(w, dynorm.ErrModelNotFound)
		return
	}
	store, err := a.store(r.Context(), actor.OrgID())
	if err != nil {
		writeORMError(w, err)
		return
	}
	if a.isHiddenORMModel(r.Context(), store, req.ModelKey) || (req.TargetModel != "" && a.isHiddenORMModel(r.Context(), store, req.TargetModel)) {
		writeORMError(w, dynorm.ErrModelNotFound)
		return
	}
	var model dynorm.ModelWithFields
	if strings.EqualFold(strings.TrimSpace(req.Action), "archive") {
		model, err = store.ArchiveField(r.Context(), req.ModelKey, req.FieldKey, actor.UserID(), a.rt.now())
	} else {
		model, err = store.UpsertField(r.Context(), req, actor.UserID(), a.rt.now())
	}
	if err != nil {
		writeORMError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "model": model})
}

func (a *dynamicORMAPI) handleInstallTemplate(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.authorize(w, r, "settings:manage", http.MethodPost)
	if !ok {
		return
	}
	var req struct {
		TemplateID string `json:"template_id"`
	}
	if err := rpcutil.DecodeJSON(r, 8*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	id := strings.TrimSpace(req.TemplateID)
	if !slices.ContainsFunc(a.rt.starterTemplates(), func(t dynorm.TemplateMeta) bool { return t.ID == id }) {
		writeORMError(w, dynorm.ErrTemplateNotFound)
		return
	}
	store, err := a.store(r.Context(), actor.OrgID())
	if err != nil {
		writeORMError(w, err)
		return
	}
	model, err := store.InstallTemplate(r.Context(), id, actor.UserID(), a.rt.now())
	if err != nil {
		writeORMError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "model": model})
}

func (a *dynamicORMAPI) isHiddenORMModel(ctx context.Context, store dynorm.Backend, modelKey string) bool {
	if a.rt.hospitalOn() {
		return false
	}
	if a.rt.hiddenHospitalModel(modelKey) {
		return true
	}
	m, err := store.GetModel(ctx, modelKey)
	if err != nil {
		return !errors.Is(err, dynorm.ErrNotFound)
	}
	return a.rt.hiddenStudioChoice(m.ExtendsTarget)
}

// hiddenORMModels lists the keys that isHiddenORMModel hides, for reads that span every model.
func (a *dynamicORMAPI) hiddenORMModels(ctx context.Context, store dynorm.Backend) ([]string, error) {
	if a.rt.hospitalOn() {
		return nil, nil
	}
	var keys []string
	for _, t := range dynorm.Templates() {
		if a.rt.hiddenHospitalModel(t.ModelKey) {
			keys = append(keys, t.ModelKey)
		}
	}
	models, err := store.ListModels(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range models {
		if a.rt.hiddenStudioChoice(m.ExtendsTarget) {
			keys = append(keys, m.ModelKey)
		}
	}
	return keys, nil
}

func (a *dynamicORMAPI) loadModelAndAuthorizeCap(ctx context.Context, w http.ResponseWriter, store dynorm.Backend, modelKey string, actor erpwire.Actor, write bool) (dynorm.ModelWithFields, bool) {
	if a.rt.hiddenHospitalModel(modelKey) {
		writeORMError(w, dynorm.ErrModelNotFound)
		return dynorm.ModelWithFields{}, false
	}
	m, err := store.GetModel(ctx, modelKey)
	if err != nil {
		writeORMError(w, err)
		return dynorm.ModelWithFields{}, false
	}
	if a.rt.hiddenStudioChoice(m.ExtendsTarget) {
		writeORMError(w, dynorm.ErrModelNotFound)
		return dynorm.ModelWithFields{}, false
	}
	capName := m.ReadCap
	if write {
		capName = m.WriteCap
	}
	if !erpwire.Can(actor.Role(), erpwire.Capability(capName)) {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
			"error":   "forbidden",
			"message": "Your role lacks " + capName + " for model " + m.ModelKey + ".",
		})
		return dynorm.ModelWithFields{}, false
	}
	return m, true
}

func (a *dynamicORMAPI) handleSearchRecords(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.authorize(w, r, "record:write", http.MethodPost)
	if !ok {
		return
	}
	var req dynorm.SearchRequest
	if err := rpcutil.DecodeJSON(r, ormMaxBody, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	store, err := a.store(r.Context(), actor.OrgID())
	if err != nil {
		writeORMError(w, err)
		return
	}
	if _, ok := a.loadModelAndAuthorizeCap(r.Context(), w, store, req.ModelKey, actor, false); !ok {
		return
	}
	res, err := store.SearchRecords(r.Context(), req)
	if err != nil {
		writeORMError(w, err)
		return
	}
	if !a.rt.hospitalOn() && len(res.Expanded) > 0 {
		for targetKey := range res.Expanded {
			if a.rt.hiddenHospitalModel(targetKey) {
				delete(res.Expanded, targetKey)
				continue
			}
			targetModel, mErr := store.GetModel(r.Context(), targetKey)
			if mErr != nil || a.rt.hiddenStudioChoice(targetModel.ExtendsTarget) {
				delete(res.Expanded, targetKey)
			}
		}
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"model_key":   res.ModelKey,
		"items":       res.Items,
		"total":       res.Total,
		"has_more":    res.HasMore,
		"expanded":    res.Expanded,
		"persistence": store.Persistence(),
	})
}

func (a *dynamicORMAPI) handleGroupRecords(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.authorize(w, r, "record:write", http.MethodPost)
	if !ok {
		return
	}
	var req dynorm.GroupRequest
	if err := rpcutil.DecodeJSON(r, ormMaxBody, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	store, err := a.store(r.Context(), actor.OrgID())
	if err != nil {
		writeORMError(w, err)
		return
	}
	if _, ok := a.loadModelAndAuthorizeCap(r.Context(), w, store, req.ModelKey, actor, false); !ok {
		return
	}
	res, err := store.GroupRecords(r.Context(), req)
	if err != nil {
		writeORMError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"result":      res,
		"persistence": store.Persistence(),
	})
}

func (a *dynamicORMAPI) handleRecords(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		actor, ok := a.authorize(w, r, "record:write", http.MethodPost)
		if !ok {
			return
		}
		var req dynorm.RecordUpsert
		if err := rpcutil.DecodeJSON(r, ormMaxBody, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		store, err := a.store(r.Context(), actor.OrgID())
		if err != nil {
			writeORMError(w, err)
			return
		}
		if _, ok := a.loadModelAndAuthorizeCap(r.Context(), w, store, req.ModelKey, actor, true); !ok {
			return
		}
		rec, err := store.UpsertRecord(r.Context(), req, actor.UserID(), a.rt.now())
		if err != nil {
			writeORMError(w, err)
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "record": rec})
	case http.MethodDelete:
		actor, ok := a.authorize(w, r, "record:write", http.MethodDelete)
		if !ok {
			return
		}
		modelKey := strings.TrimSpace(r.URL.Query().Get("model"))
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		var expectedRev int64
		if rawRev := strings.TrimSpace(r.URL.Query().Get("expected_revision")); rawRev != "" {
			if n, pErr := strconv.ParseInt(rawRev, 10, 64); pErr == nil && n > 0 {
				expectedRev = n
			}
		}
		store, err := a.store(r.Context(), actor.OrgID())
		if err != nil {
			writeORMError(w, err)
			return
		}
		if _, ok := a.loadModelAndAuthorizeCap(r.Context(), w, store, modelKey, actor, true); !ok {
			return
		}
		rec, err := store.ArchiveRecord(r.Context(), modelKey, id, actor.UserID(), expectedRev, a.rt.now())
		if err != nil {
			writeORMError(w, err)
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "record": rec})
	default:
		rpcutil.RequireMethod(w, r, http.MethodPost, http.MethodDelete)
	}
}

func (a *dynamicORMAPI) handleAudit(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.authorize(w, r, "audit:view", http.MethodGet)
	if !ok {
		return
	}
	store, err := a.store(r.Context(), actor.OrgID())
	if err != nil {
		writeORMError(w, err)
		return
	}
	modelKey := strings.TrimSpace(r.URL.Query().Get("model"))
	if modelKey != "" && a.isHiddenORMModel(r.Context(), store, modelKey) {
		writeORMError(w, dynorm.ErrModelNotFound)
		return
	}
	limit := 50
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, pErr := strconv.Atoi(rawLimit); pErr == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	hidden, err := a.hiddenORMModels(r.Context(), store)
	if err != nil {
		writeORMError(w, err)
		return
	}
	events, err := store.ListAudit(r.Context(), modelKey, limit, hidden...)
	if err != nil {
		writeORMError(w, err)
		return
	}
	if events == nil {
		events = []dynorm.AuditEvent{}
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "items": events})
}

func (a *dynamicORMAPI) overviewForTool(ctx context.Context, actor erpwire.Actor) (map[string]any, error) {
	if a == nil {
		return map[string]any{"available": false}, nil
	}
	store, err := a.store(ctx, actor.OrgID())
	if err != nil {
		return nil, err
	}
	models, err := store.ListModels(ctx)
	if err != nil {
		return nil, err
	}
	summaries := make([]map[string]any, 0, len(models))
	for _, m := range a.rt.shownModels(models) {
		if !erpwire.Can(actor.Role(), erpwire.Capability(m.ReadCap)) {
			continue
		}
		summaries = append(summaries, map[string]any{
			"model_key":      m.ModelKey,
			"label_en":       m.LabelEN,
			"module":         m.Module,
			"extends_target": m.ExtendsTarget,
			"zero_phi":       m.ZeroPHI,
			"field_count":    len(m.Fields),
			"record_count":   m.RecordCount,
			"states":         m.States,
		})
	}
	return map[string]any{
		"available":          true,
		"persistence":        store.Persistence(),
		"models_count":       len(summaries),
		"models":             summaries,
		"starter_templates":  len(a.rt.starterTemplates()),
		"extensible_targets": a.rt.studioChoices(dynorm.ExtensibleTargets),
	}, nil
}
