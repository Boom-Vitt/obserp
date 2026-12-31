// Package phiguardtest holds the one spelling corpus that tests at every store and send point run.
// Only tests import it.
package phiguardtest

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

//go:embed variants.json
var variantsJSON []byte

// Row is one spelling; Name says which table and form it came from.
type Row struct{ Name, Text string }

// Blocked rows must be refused, or screened out, wherever they are stored or sent.
func Blocked() []Row { return rows("blocked") }

// Allowed rows must pass wherever they are stored or sent.
func Allowed() []Row { return rows("allowed") }

// AllowedInJSON is Allowed without the rows whose break is real: a JSON-encoding store writes that break
// as a backslash escape, which the strict gate (r10, commander A1) reads as two characters, not a break,
// so the label after it is no label. Known false block where a JSON store is read as written; item 271 A2
// reads application/json replies and json.RawMessage columns decoded, so those pass it.
func AllowedInJSON() []Row {
	var out []Row
	for _, r := range Allowed() {
		if !strings.HasPrefix(r.Name, "allowed labelled_tax_id_after_real_break ") {
			out = append(out, r)
		}
	}
	return out
}

func rows(table string) []Row {
	var c map[string]json.RawMessage
	var forms map[string][]string
	if err := json.Unmarshal(variantsJSON, &c); err != nil {
		panic(err)
	}
	if err := json.Unmarshal(c[table], &forms); err != nil {
		panic(err)
	}
	var out []Row
	for form, texts := range forms {
		for _, text := range texts {
			out = append(out, Row{Name: fmt.Sprintf("%s %s %q", table, form, text), Text: text})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
