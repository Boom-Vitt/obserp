// Package envcompat lets an install set up before cleanup 266 keep its environment.
package envcompat

import (
	"os"
	"strings"
)

const oldPrefix, newPrefix = "BOOMBIGNOSE_", "OBSERP_"

// shortcut: old BOOMBIGNOSE_ names still read until the demo and prod are reinstalled, then delete
// init copies every BOOMBIGNOSE_X to OBSERP_X unless OBSERP_X is already set, so every later read
// (os.Getenv, os.Environ filters, child processes) sees the new name first and the old one second.
func init() { apply() }

func apply() {
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(name, oldPrefix) {
			continue
		}
		newName := newPrefix + strings.TrimPrefix(name, oldPrefix)
		if _, set := os.LookupEnv(newName); !set {
			os.Setenv(newName, value)
		}
	}
}
