package main

import (
	"context"
	"slices"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/commercial"
)

var (
	crmClients = siteKeys("ลูกค้า", "clients", "client", "customers", "customer")
	crmDeals   = siteKeys("ดีล", "deal", "deals", "pipeline")
	crmSummary = siteKeys("สรุป", "ยอด", "รวม", "summary", "summarize", "count", "value", "pipeline", "total")
)

// siteCRMContext is a numeric supplement, never an org summary or a tool grant.
func (rt *daemonRuntime) siteCRMContext(ctx context.Context, actor erpwire.Actor, bot aiBotItem, ask string, asksForAction func() bool) map[string]any {
	if rt.surfaceMode == "harness" || rt.erpStore == nil || ctx.Err() != nil {
		return nil
	}
	if bot.ID != "" && (!bot.IsSystemDefault || (bot.Slug != "obserp-general" && bot.Slug != "erp-assistant") || bot.RAGScope.IncludeERP == nil || !*bot.RAGScope.IncludeERP || len(bot.RAGScope.SourceKinds) > 0) {
		return nil
	}
	words, asTyped := siteWords(wordTokens(composeThaiNormalized(ask)))
	runs := wordRuns(words)
	has := func(keys []string) bool { return slices.ContainsFunc(keys, func(k string) bool { return runs[k] }) }
	clients, deals := has(crmClients), has(crmDeals) || strings.Contains(ask, "ดีล")

	if !clients && !deals || has(siteAllBranchAsks) || (!has(crmSummary) && !has(siteQuantityWords) && !siteFigureWords(words, asTyped)) {
		return nil
	}
	if asksForAction() {
		return nil
	}
	access, err := rt.toolRoleAccess(ctx, actor)
	if err != nil || access.botOnly || len(access.roles) > 0 {
		return nil
	}
	return commercial.SiteFigures(ctx, rt.erpStore, actor, rt.clock(), clients, deals)
}
