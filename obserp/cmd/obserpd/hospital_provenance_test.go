package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/hospital"
)

// The page labels each section by where it came from: real stock must say so even when the book is seeded.
func TestPharmacyProvenanceFlag(t *testing.T) {
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	real, _ := json.Marshal(pharmacyFromStock([]stockRow{{SKU: "P1", Name: "Para", QtyOnHand: 3, Unit: "tab"}}, now))
	if !strings.Contains(string(real), `"real_stock":true`) {
		t.Fatalf("stock from inventory not marked real: %s", real)
	}
	book, err := hospital.NewDemoBook(now)
	if err != nil {
		t.Fatal(err)
	}
	ov, err := book.Overview(now)
	if err != nil {
		t.Fatal(err)
	}
	seeded, _ := json.Marshal(ov.Pharmacy)
	// Every answer says which stock it carries, so a client never has to guess from a missing field.
	if !ov.Demo || !strings.Contains(string(seeded), `"real_stock":false`) {
		t.Fatalf("seeded pharmacy must say real_stock false (demo=%v): %s", ov.Demo, seeded)
	}
}
