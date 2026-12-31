package commercial

import (
	"context"
	"math"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/money"
)

// SiteFigures reports only records explicitly assigned to the selected branch.
// Shared (NULL site) records can appear on the lists but do not belong to a branch total.
func SiteFigures(ctx context.Context, store erpwire.ReadStore, actor erpwire.Actor, now time.Time, clients, deals bool) map[string]any {
	site := actor.SiteSelection().Site
	if site == "" || store == nil || ctx.Err() != nil {
		return nil
	}
	clients = clients && actor.AuthorizeScope("clients", "access", site, "", now) == nil
	deals = deals && actor.AuthorizeScope("deals", "access", site, "", now) == nil
	if !clients && !deals {
		return nil
	}
	var result map[string]any
	err := store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		result = map[string]any{}
		selectSite := func(table string, cols []string, limit int) (erpwire.Selection, error) {
			q := rpcutil.OrgSelect(table, cols, actor, []erpwire.Predicate{{Column: "site_code", Op: erpwire.Equal, Value: site}}, nil, limit, 0, true)
			q.Any = ownerScope(actor, table, table, now)
			if table == "clients" && len(q.Any) > 0 {
				ids, err := assignedClients(ctx, tx, actor)
				if err != nil {
					return erpwire.Selection{}, err
				}
				if len(ids) > 0 {
					q.Any[0] = append(q.Any[0], erpwire.Predicate{Column: "id", Op: erpwire.In, Value: ids})
				}
			}
			return tx.Select(ctx, q)
		}
		if clients {
			rows, err := selectSite("clients", []string{"id"}, 1)
			if err != nil {
				return err
			}
			if rows.Total != nil {
				result["client_count"] = *rows.Total
			}
		}
		if deals {
			rows, err := selectSite("deals", []string{"stage", "value_satang"}, 500)
			if err != nil {
				return err
			}
			if rows.Total != nil && !rows.HasMore && *rows.Total == int64(len(rows.Rows)) {
				var pipeline money.Satang
				open := 0
				for _, row := range rows.Rows {
					stage, _ := row["stage"].(string)
					if stage == "won" || stage == "lost" {
						continue
					}
					value, ok := rpcutil.SatangFromRow(row, "value_satang")
					if _, valid := validDealStage(stage); !valid || !ok || value < 0 || value > math.MaxInt64-pipeline {
						return erpwire.ErrBadArguments
					}
					pipeline += value
					open++
				}
				result["deal_count"] = *rows.Total
				result["open_deal_count"] = open
				result["pipeline_baht"] = money.FormatBaht(pipeline)
			}
		}
		return nil
	})
	if err != nil || ctx.Err() != nil || len(result) == 0 {
		return nil
	}
	return result
}
