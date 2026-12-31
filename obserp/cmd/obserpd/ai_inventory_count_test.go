package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// AU1 T04: "how many products" was answered from stock rows (28), not the product count.
// AU1c: the count comes from the catalogue total, never the page length, and zero is an answer.
func TestInventoryPayloadKeepsProductTotal(t *testing.T) {
	t.Parallel()
	page := make([]map[string]any, 0, 30)
	for i := range 30 {
		page = append(page, map[string]any{"sku": fmt.Sprintf("SKU-%02d", i), "name": "x"})
	}
	n := func(v int64) *int64 { return &v }
	for _, tc := range []struct {
		name     string
		products []map[string]any
		total    *int64
		want     int // -1: no products_total, the count is unknown
	}{
		{"paginated", page, n(45), 45},
		{"none", nil, n(0), 0},
		{"count unknown", page, nil, -1},
		{"unreadable", nil, nil, -1}, // D1 AU1: a failed read is not "0 products"
	} {
		raw, summary := buildInventoryToolPayload(nil, []map[string]any{{"sku": "SKU-01", "qty_on_hand": "1.000"}}, 28, 28, tc.products, tc.total, nil)
		var p struct {
			Counts map[string]int `json:"counts"`
		}
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			t.Fatal(err)
		}
		if got, has := p.Counts["products_total"]; has != (tc.want >= 0) || has && got != tc.want {
			t.Fatalf("%s: counts.products_total = %d (present %v), want %d: %s", tc.name, got, has, tc.want, raw)
		}
		// Codex AU1 R4 FOLLOW-UP: the stream summary says the same product count as the payload.
		want := fmt.Sprintf("%d products,", tc.want)
		if tc.want < 0 {
			want = "products uncounted,"
		}
		if !strings.HasPrefix(summary, want) {
			t.Errorf("%s: summary %q, want it to start %q", tc.name, summary, want)
		}
	}
}
