package phiguard_test

import (
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/phiguard/phiguardtest"
)

// D3f: the gate itself refuses every blocked spelling and passes every allowed one. The same rows run at
// each store and send point in internal/datafactory and cmd/obserpd.
func TestVariantCorpusAtTheGate(t *testing.T) {
	for _, row := range phiguardtest.Blocked() {
		if phiguard.Check(phiguard.Field{Name: "text", Text: row.Text}) == nil {
			t.Errorf("passed: %s", row.Name)
		}
	}
	for _, row := range phiguardtest.Allowed() {
		if err := phiguard.Check(phiguard.Field{Name: "text", Text: row.Text}); err != nil {
			t.Errorf("refused: %s: %v", row.Name, err)
		}
	}
}
