package phiguard_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/phiguard/phiguardtest"
	"github.com/Boom-Vitt/obserp/internal/phiguard/phiguardtest/integrationgate"
)

// r10 root rule: this gate refuses at least every file name and document text the local/integration gate
// (d029b21f0, copied as integrationgate) refuses, at every place a name is checked or stored.
func TestR10NeverWeakerThanIntegrationGate(t *testing.T) {
	dir := t.TempDir()
	places := []struct {
		name string
		pass func(string) bool
	}{
		{"Check", func(s string) bool { return phiguard.Check(phiguard.Field{Name: "filename", Text: s}) == nil }},
		{"WriteFile", func(s string) bool {
			return !errors.Is(phiguard.WriteFile(dir, s, []byte("ok"), 0o600), phiguard.ErrBlocked)
		}},
		{"WriteDerived", func(s string) bool {
			return !errors.Is(phiguard.WriteDerived(dir, s, []byte("ok"), 0o600, "ok"), phiguard.ErrBlocked)
		}},
	}
	oracle := func(s string) bool {
		return integrationgate.Check(integrationgate.Field{Name: "filename", Text: s}) == nil
	}
	refused := 0
	for _, place := range places {
		fails := 0
		for _, name := range phiguardtest.DiffNames() {
			if !oracle(name) && place.pass(name) {
				if fails++; fails <= 20 {
					t.Errorf("%s: integration refuses %q, this gate passes it", place.name, name)
				}
			}
		}
		if fails > 20 {
			t.Errorf("%s: %d more", place.name, fails-20)
		}
		for _, name := range phiguardtest.MustPassNames() {
			if !oracle(name) || !place.pass(name) {
				t.Errorf("%s: must pass %q (integration passes: %v)", place.name, name, oracle(name))
			}
		}
	}
	for _, name := range phiguardtest.ReviewNames() {
		if oracle(name) {
			t.Errorf("oracle: integration should refuse the reviewer's %q", name)
		}
	}
	// The spelling corpus and the part texts are document text: same rule, read by Check.
	var texts []string
	for _, r := range append(phiguardtest.Blocked(), phiguardtest.Allowed()...) {
		texts = append(texts, r.Text)
	}
	// r11: the paired-label rows are OCR text as well as file names.
	for _, s := range slices.Concat(texts, phiguardtest.DiffPartTexts(), phiguardtest.PairedRows()) {
		if integrationgate.Check(integrationgate.Field{Name: "text", Text: s}) != nil {
			refused++
			if phiguard.Check(phiguard.Field{Name: "text", Text: s}) == nil {
				t.Errorf("text: integration refuses %q, this gate passes it", s)
			}
		}
	}
	for _, s := range phiguardtest.MustPassPartTexts() {
		if integrationgate.Check(integrationgate.Field{Name: "text", Text: s}) != nil || phiguard.Check(phiguard.Field{Name: "text", Text: s}) != nil {
			t.Errorf("text: must pass %q", s)
		}
	}
	if refused == 0 {
		t.Fatal("the oracle refused no text; the table is not being read")
	}
}
