package datafactory

import (
	"context"
	"fmt"
	"testing"
)

// Class N (nil context): store reads called with a nil context keep the old fallback, which was
// context.Background(), the local owner. None may panic in the owner-only check.
func TestNilContextKeepsOwnerFallback(t *testing.T) {
	store := NewStore(safeTempDir(t))
	var nilCtx context.Context
	rows := []struct {
		name string
		call func() error
	}{
		{"OwnerView", func() error {
			if !OwnerView(nilCtx) {
				return fmt.Errorf("nil context must read as the owner")
			}
			return nil
		}},
		{"RequireOwnerView", func() error { return RequireOwnerView(nilCtx) }},
		{"ListLongTermTasks", func() error { _, err := store.ListLongTermTasks(nilCtx, 5); return err }},
		{"GetLongTermTask", func() error { _, _, err := store.GetLongTermTask(nilCtx, "missing"); return err }},
		{"GraphView", func() error { _, err := store.GraphView(nilCtx, GraphViewOptions{}); return err }},
		{"GraphStats", func() error { _, err := store.GraphStats(nilCtx); return err }},
		{"GraphViewStats", func() error { _, err := store.GraphViewStats(nilCtx); return err }},
		{"BuildContextPack", func() error { _, err := store.BuildContextPack(nilCtx, "x", ContextPackOptions{}); return err }},
		{"ListBenchmarkRuns", func() error { _, err := store.ListBenchmarkRuns(nilCtx, "", 5); return err }},
		{"BuildRoleDataset", func() error { _, err := store.BuildRoleDataset(nilCtx, "erp_accountant"); return err }},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("nil context panicked: %v", r)
				}
			}()
			if err := row.call(); err != nil {
				t.Logf("returned %v", err)
				if row.name == "OwnerView" || row.name == "RequireOwnerView" {
					t.Fatal(err)
				}
			}
		})
	}
}
