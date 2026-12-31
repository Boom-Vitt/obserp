package erpcore

import (
	"errors"
	"testing"
)

func TestFunctionUnavailable(t *testing.T) {
	fn := functionSchema{arguments: []string{"id"}, required: 1}
	schema := publicSchema{functions: map[string][]functionSchema{"known": {fn}, "ambiguous": {fn, fn}}}
	if _, err := schema.function("missing", nil); !errors.Is(err, ErrFunctionUnavailable) {
		t.Fatal("expected unavailable for absent function")
	}
	for _, name := range []string{"known", "bad-name", "ambiguous"} {
		args := map[string]any{}
		if name == "ambiguous" {
			args["id"] = 1
		}
		if _, err := schema.function(name, args); err == nil || errors.Is(err, ErrFunctionUnavailable) {
			t.Fatalf("%s must preserve lookup error", name)
		}
	}
}
