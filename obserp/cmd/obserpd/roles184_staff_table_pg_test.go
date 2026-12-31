package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Item 184 G1, G2, G10 (owner-approved staff table, 2026-12-11): a plain member holds only the staff table (no CRM,
// stock, products or project editing), edits only its own notes, calendar entries and the tickets it reported or is
// assigned, and sees only the projects a project editor assigned it (owner or task assignee); a department manager views stock.
func TestRoles184StaffTablePG(t *testing.T) {
	t.Parallel()
	ctx, _, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/roles184_staff_table.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, string(seed)); err != nil {
		t.Fatal(err)
	}
	id := func(n int) string { return fmt.Sprintf("c1840000-0000-4000-8000-%012d", n) }
	users := map[string]int{"owner": 10, "member": 11, "colleague": 12, "manager": 13}
	// asUser runs fn as the user under RLS and the module guard; an error rolls the transaction back.
	asUser := func(who string, fn func(tx pgx.Tx) error) error {
		t.Helper()
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		claims := fmt.Sprintf(`{"sub":%q,"role":"authenticated","aal":"aal1"}`, id(users[who]))
		if _, err := tx.Exec(ctx, "select set_config('request.jwt.claims',$1,true),set_config('request.jwt.claim.sub',$2,true)", claims, id(users[who])); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "set local role authenticated"); err != nil {
			t.Fatal(err)
		}
		if err := fn(tx); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	count := func(who, query string) int {
		t.Helper()
		n := -1
		if err := asUser(who, func(tx pgx.Tx) error { return tx.QueryRow(ctx, query).Scan(&n) }); err != nil {
			t.Fatalf("%s %q: %v", who, query, err)
		}
		return n
	}
	// write runs a statement as the user, then reports whether the stored value (read as the superuser) changed.
	write := func(who, stmt, check string, n int) bool {
		t.Helper()
		var before, after string
		if err := db.QueryRow(ctx, check, id(n)).Scan(&before); err != nil {
			t.Fatal(err)
		}
		_ = asUser(who, func(tx pgx.Tx) error { _, err := tx.Exec(ctx, stmt, id(n)); return err })
		if err := db.QueryRow(ctx, check, id(n)).Scan(&after); err != nil {
			after = "<deleted>"
		}
		return before != after
	}
	perms := func(who string) []string {
		t.Helper()
		var p []string
		if err := asUser(who, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "select public.my_permissions($1::uuid)", id(1)).Scan(&p)
		}); err != nil {
			t.Fatal(err)
		}
		return p
	}

	member, manager := perms("member"), perms("manager")
	for _, p := range []string{"clients:access", "deals:access", "inventory:access", "products:access", "telesale:access",
		"automation:access", "reports:access", "vendors:access", "projects:edit", "notes:approve", "tickets:approve", "chat:delete"} {
		if slices.Contains(member, p) {
			t.Errorf("plain member holds %s", p)
		}
	}
	for _, p := range []string{"notes:edit", "tickets:edit", "calendar:edit", "projects:access", "expenses:create", "leave:create"} {
		if !slices.Contains(member, p) {
			t.Errorf("plain member lacks staff-table %s", p)
		}
	}
	if !slices.Contains(manager, "inventory:access") {
		t.Errorf("dept_manager cannot view stock: %v", manager)
	}

	note := "select title from public.knowledge_notes where id=$1"
	if write("member", "update public.knowledge_notes set title='EDITED' where id=$1", note, 31) {
		t.Error("member edited a colleague's note")
	}
	if !write("member", "update public.knowledge_notes set title='EDITED' where id=$1", note, 30) {
		t.Error("member cannot edit its own note")
	}
	ticket := "select title from public.tickets where id=$1"
	if write("member", "update public.tickets set title='EDITED' where id=$1", ticket, 22) {
		t.Error("member edited a ticket it neither reported nor is assigned")
	}
	if !write("member", "update public.tickets set title='EDITED' where id=$1", ticket, 21) {
		t.Error("member cannot edit the ticket it reported")
	}
	entry := "select body from public.activities where id=$1"
	if write("member", "update public.activities set body='EDITED' where id=$1", entry, 41) {
		t.Error("member edited a colleague's calendar entry")
	}
	if !write("member", "update public.activities set body='EDITED' where id=$1", entry, 40) {
		t.Error("member cannot edit its own calendar entry")
	}
	if !write("owner", "update public.activities set body='OWNER-EDITED' where id=$1", entry, 41) {
		t.Error("owner cannot manage a staff calendar entry")
	}
	if write("member", "update public.projects set name='EDITED' where id=$1", "select name from public.projects where id=$1", 20) {
		t.Error("member edited a project")
	}
	if !write("member", "delete from public.chat_sections where id=$1", "select name from public.chat_sections where id=$1", 50) {
		t.Error("member cannot delete its own chat section")
	}

	// A ticket the member filed does not assign it to project 20; only the task a project editor gave it (24) does.
	projects := "select count(*) from public.projects where org_id='" + id(1) + "'"
	if got := count("member", projects+" and id='"+id(24)+"'"); got != 1 || count("member", projects) != 1 {
		t.Errorf("member sees %d projects, want only the one with its assigned task", count("member", projects))
	}
	if got := count("owner", projects); got != 3 {
		t.Errorf("owner sees %d projects, want 3", got)
	}
}
