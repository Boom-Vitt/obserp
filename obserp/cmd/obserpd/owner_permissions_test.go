package main

import (
	"slices"
	"strings"
	"testing"
)

// A new in-memory workspace owner matches the Postgres owner role: 59 modules
// with all five actions, and no clinic (db/tests/builtin_role_matrix.sql).
func TestNewWorkspaceOwnerPermissionsMatchPostgresOwner(t *testing.T) {
	t.Parallel()
	got := newWorkspaceOwnerPermissions()
	if len(got) != 59*5 {
		t.Fatalf("owner permissions = %d, want %d", len(got), 59*5)
	}
	if i := slices.IndexFunc(got, func(p string) bool { return strings.HasPrefix(p, "clinic:") }); i >= 0 {
		t.Fatalf("new owner holds %s; patient records stay with clinical roles", got[i])
	}
	if !slices.Contains(got, "dashboard:access") || !slices.Contains(demoOwnerMembership().Permissions, "clinic:access") {
		t.Fatal("owner lost dashboard access, or the demo owner lost clinic")
	}
}
