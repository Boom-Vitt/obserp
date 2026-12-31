package bundle

import (
	"strings"
	"testing"
)

func TestAutomaticSelectionHonorsCatalogOptIn(t *testing.T) {
	for _, model := range loadCatalog().Models {
		if RequiresModelOptIn(model.ID) != model.OptIn || RequiresModelOptIn(strings.ToUpper(model.ID)) != model.OptIn {
			t.Fatalf("catalog opt-in mismatch %s", model.ID)
		}
	}
	if RequiresModelOptIn("local/vision:test") {
		t.Fatal("unknown local model acquired an unrelated opt-in flag")
	}
}
