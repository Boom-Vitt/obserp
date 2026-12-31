package commercial

import (
	"context"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

type figureStore struct {
	erpwire.ReadTx
	rows erpwire.Selection
	err  error
}

func (s figureStore) Read(_ context.Context, _ erpwire.Actor, f func(erpwire.ReadTx) error) error {
	return f(s)
}
func (s figureStore) Select(context.Context, erpwire.Select) (erpwire.Selection, error) {
	return s.rows, s.err
}

func TestSiteFigures(t *testing.T) {
	now := time.Now()
	a := grantActor(t, now, erpwire.RoleGrant{RoleKey: "sales", SiteCodes: []string{"NORTH"}, Permissions: []string{"deals:access"}})
	n := int64(3)
	rows := erpwire.Selection{Total: &n, Rows: []erpwire.Row{{"stage": "won", "value_satang": 500}, {"stage": "lost", "value_satang": 400}, {"stage": "proposal", "value_satang": 375}}}
	s := figureStore{rows: rows}
	got := SiteFigures(t.Context(), s, a, now, true, true)
	if got["client_count"] != nil || got["open_deal_count"] != 1 || got["pipeline_baht"] != "3.75" {
		t.Fatalf("wrong scope or value %v", got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if SiteFigures(ctx, s, a, now, true, true) != nil {
		t.Fatal("cancelled read produced figures")
	}
	for _, bad := range []figureStore{{err: erpwire.ErrForbidden}, {}, {rows: erpwire.Selection{Total: &n, HasMore: true}}} {
		if SiteFigures(t.Context(), bad, a, now, true, true) != nil {
			t.Fatal("unavailable or truncated read produced figures")
		}
	}
	rows.Rows[2]["value_satang"] = 3.75
	if SiteFigures(t.Context(), s, a, now, true, true) != nil {
		t.Fatal("approximate satang accepted")
	}
}
