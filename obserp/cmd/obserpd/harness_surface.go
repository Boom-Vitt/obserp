package main

import (
	"net/http"
	"strings"
)

// harnessBlockedFamilies are the route families that hold ERP data or ERP actions; the AI harness surface
// answers every request under them with erp_surface_disabled.
var harnessBlockedFamilies = []string{
	"/api/v2/erp/", "/api/v2/hospital/", "/api/v2/commercial/", "/api/v2/finance/", "/api/v2/ops/",
	"/api/v2/orm/", "/api/v2/sync/", "/api/v2/ai/approvals/", "/api/v2/ai/plan/",
	"/api/v2/workspace/blueprint/", "/api/v2/workspace/company-world/", "/oauth/meta/", "/api/v2/workflow/",
}

// harnessAgentTools are the only chat tools the harness offers or runs; none of them reads ERP data.
var harnessAgentTools = map[string]bool{
	"search_knowledge_rag": true, "search_data_factory": true, "recall_memory": true,
	"save_memory": true, "forget_memory": true, "think": true,
}

// harnessBlocked answers every method before auth, with the body of the old Next.js harness gate.
var harnessBlocked = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"error":"ERP modules are disabled on this obserp AI harness server.","code":"erp_surface_disabled","surfaceMode":"harness","erpEnabled":false}`))
})

// blockFamilies replaces every route of the families and never deletes one: in the kernel a missing route falls
// through to the SPA and answers 200.
func blockFamilies(families []string, blocked http.Handler, routes, prefixes map[string]http.Handler) {
	for _, p := range families {
		for k := range routes {
			if strings.HasPrefix(k+"/", p) { // the added slash keeps /ai/plan/ from catching /ai/planner
				routes[k] = blocked
			}
		}
		routes[strings.TrimSuffix(p, "/")] = blocked
		prefixes[p] = blocked // longer than /api/v2/workspace/ or /api/v2/commercial/, so it wins there
	}
}
