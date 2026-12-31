package datafactory

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
)

// D4 r4 class M: admin-visible role metadata (updated_at, base model, status, last fine-tune, counts)
// comes from shared builds only. Each owner write is one row; the admin view must not move.
func TestOwnerRoleWritesLeaveAdminMetadata(t *testing.T) {
	const roleID, old = "erp_accountant", "2000-01-01T00:00:00Z"
	owner, admin := context.Background(), ViewAs(context.Background(), false)
	setup := func(t *testing.T) (*Store, *sql.DB) {
		t.Helper()
		store := NewStore(safeTempDir(t))
		t.Cleanup(func() { _ = store.Close() })
		confirmTestPipelineRoots(t, owner, store, safeTempDir(t))
		if _, err := store.ListBotRoles(owner); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Save("claude-ai", "owner-ledger", []ParsedMessage{
			{Role: "user", Text: "บันทึกบัญชีภาษีมูลค่าเพิ่ม 7% สำหรับใบแจ้งหนี้ ledger invoice VAT อย่างไร"},
			{Role: "assistant", Text: "ลงบัญชีภาษีขาย VAT 7% ในบัญชีแยกประเภท ledger แยกจากยอดขายก่อนภาษี และตรวจใบกำกับภาษี"},
		}); err != nil {
			t.Fatal(err)
		}
		db, err := store.openGraphDB()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE gv_bot_roles SET updated_at = ?`, old); err != nil {
			t.Fatal(err)
		}
		_, _ = db.Exec(`UPDATE gv_bot_roles SET shared_updated_at = ?`, old) // column exists once metadata is split
		return store, db
	}
	view := func(t *testing.T, store *Store, ctx context.Context) (string, BotRole) {
		t.Helper()
		roles, err := store.ListBotRoles(ctx)
		if err != nil {
			t.Fatal(err)
		}
		one, ok, err := store.GetBotRole(ctx, roleID)
		if err != nil || !ok {
			t.Fatalf("GetBotRole: ok=%v err=%v", ok, err)
		}
		return fmt.Sprintf("%+v\n%+v", roles, one), one
	}
	fineTune := func(ctx context.Context, active string) func(t *testing.T, store *Store, db *sql.DB) {
		return func(t *testing.T, store *Store, db *sql.DB) {
			role, _, err := store.GetBotRole(ctx, roleID)
			if err != nil {
				t.Fatal(err)
			}
			role.ActiveModel = active
			recordFineTuneDone(ctx, db, role, "tuned-base-model", "2026-12-12T00:00:00Z")
		}
	}
	breaks := []struct {
		name string
		act  func(t *testing.T, store *Store, db *sql.DB)
	}{
		{"owner dataset build", func(t *testing.T, store *Store, _ *sql.DB) {
			if _, err := store.BuildRoleDataset(owner, roleID); err != nil {
				t.Fatal(err)
			}
		}},
		{"owner feedback", func(t *testing.T, store *Store, _ *sql.DB) {
			if _, err := store.RecordRoleFeedback(owner, roleID, "ภาษีขาย VAT 7% ลงบัญชีอย่างไร", "ลงบัญชีภาษีขายแยกจากยอดขาย", "m"); err != nil {
				t.Fatal(err)
			}
		}},
		{"owner fine-tune of a role without an active model", fineTune(owner, "")},
		{"owner fine-tune of a role with an active model", fineTune(owner, "role-active-model")},
	}
	t.Run("breaks/upgrade from before the split carries owner activity times", func(t *testing.T) {
		const ownerAt = "2001-02-03T04:05:06Z" // an owner fine-tune or feedback before the upgrade
		store, db := setup(t)
		// A pre-split row: the role has an active model, so an owner fine-tune moved only the times.
		if _, err := db.Exec(`UPDATE gv_bot_roles SET active_model='role-active-model', status='ready', last_finetuned_at=?1, updated_at=?1,
			shared_updated_at='', shared_last_finetuned_at='' WHERE id=?2`, ownerAt, roleID); err != nil {
			t.Fatal(err)
		}
		_ = store.Close()
		reopened := NewStore(store.Root) // the upgrade migration runs at open
		t.Cleanup(func() { _ = reopened.Close() })
		if got, _ := view(t, reopened, admin); strings.Contains(got, ownerAt) {
			t.Errorf("admin sees the owner's pre-upgrade activity time:\n%s", got)
		}
		if _, r := view(t, reopened, owner); r.LastFineTunedAt != ownerAt {
			t.Errorf("owner lost its own fine-tune time: %+v", r)
		}
	})
	// Class M: a role from an older build carries owner tuning in its plain columns, and its shared columns are either
	// empty (before the split) or were filled from those owner columns by an earlier upgrade (r4), so shared_updated_at
	// proves nothing. After this build opens it an admin must see none of the owner's base, active model, status or
	// fine-tune time, and the owner keeps all of them. A later finding is one more row in either table.
	priorUpgrades := []struct{ name, sql string }{
		{"never upgraded", `UPDATE gv_bot_roles SET shared_base_model='', shared_status='', shared_updated_at='',
			shared_last_finetuned_at='' WHERE id=?1`},
		{"upgraded by the r4 wip build", `UPDATE gv_bot_roles SET
			shared_base_model = CASE WHEN status = 'adapter_ready' THEN '' ELSE base_model END,
			shared_status = CASE WHEN status = 'adapter_ready' THEN 'ready' ELSE status END,
			shared_last_finetuned_at = CASE WHEN status = 'adapter_ready' THEN '' ELSE last_finetuned_at END,
			shared_updated_at = CASE WHEN updated_at = '' THEN '2001-01-01T00:00:00Z' ELSE updated_at END WHERE id=?1`},
		{"upgraded by the r4 build", `UPDATE gv_bot_roles SET
			shared_base_model = CASE WHEN status = 'adapter_ready' THEN '' ELSE base_model END,
			shared_status = CASE WHEN status = 'adapter_ready' THEN 'ready' ELSE status END,
			shared_last_finetuned_at = '', shared_updated_at = '2001-01-01T00:00:00Z' WHERE id=?1`},
	}
	// asOlderBuild rewrites one role as an older build left it: the owner's columns, then that build's shared columns.
	asOlderBuild := func(t *testing.T, db *sql.DB, prior, id, base, active, status, finetunedAt string) {
		t.Helper()
		if _, err := db.Exec(`UPDATE gv_bot_roles SET base_model=?1, active_model=?2, status=?3, last_finetuned_at=?4
			WHERE id=?5`, base, active, status, finetunedAt, id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(prior, id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`PRAGMA user_version = 0`); err != nil { // older builds never set a schema version
			t.Fatal(err)
		}
	}
	preSplit := []struct {
		name, id, status, active, finetunedAt string
	}{
		{"custom role fine-tuned before the split", "custom", "finetuned", "ft-owner-model", "2001-02-03T04:05:06Z"},
		{"seeded role fine-tuned before the split", roleID, "finetuned", "ft-owner-model", "2001-02-03T04:05:06Z"},
		{"ready role with an owner-activated model", roleID, "ready", "ft-owner-model", ""},
		{"adapter-ready role with an owner-tuned base", roleID, "adapter_ready", "", "2001-02-03T04:05:06Z"},
		{"ready role with an owner fine-tune time", roleID, "ready", "", "2001-02-03T04:05:06Z"},
		{"baseline role with an owner-activated model", roleID, "baseline", "ft-owner-model", ""},
	}
	for _, p := range priorUpgrades {
		for _, c := range preSplit {
			t.Run("breaks/"+p.name+": "+c.name, func(t *testing.T) {
				store, db := setup(t)
				id := c.id
				if id == "custom" {
					r, err := store.UpsertBotRole(owner, CreateRoleInput{Name: "Clinic billing", SystemPrompt: "ตอบเรื่องบัญชีคลินิก", BaseModel: "admin-base"})
					if err != nil {
						t.Fatal(err)
					}
					id = r.ID
				}
				asOlderBuild(t, db, p.sql, id, "owner-base", c.active, c.status, c.finetunedAt)
				_ = store.Close()
				reopened := NewStore(store.Root) // the upgrade migration runs at open
				t.Cleanup(func() { _ = reopened.Close() })
				get := func(ctx context.Context) BotRole {
					r, ok, err := reopened.GetBotRole(ctx, id)
					if err != nil || !ok {
						t.Fatal(id, ok, err)
					}
					return r
				}
				wantStatus := "ready" // a seeded baseline role keeps its configured status; tuned statuses are the owner's
				if c.status == "baseline" {
					wantStatus = "baseline"
				}
				if r := get(admin); r.BaseModel == "owner-base" || r.ActiveModel != "" || r.Status != wantStatus ||
					(c.finetunedAt != "" && r.LastFineTunedAt == c.finetunedAt) {
					t.Errorf("admin sees owner tuning from an older build: base=%q active=%q status=%q finetuned=%q",
						r.BaseModel, r.ActiveModel, r.Status, r.LastFineTunedAt)
				}
				if r := get(owner); r.BaseModel != "owner-base" || r.ActiveModel != c.active || r.Status != c.status || r.LastFineTunedAt != c.finetunedAt {
					t.Errorf("owner lost its own tuning: %+v", r)
				}
			})
		}
		t.Run("holds/"+p.name+": an untuned role keeps its base for admins", func(t *testing.T) {
			store, db := setup(t)
			asOlderBuild(t, db, p.sql, roleID, "admin-base", "", "ready", "")
			_ = store.Close()
			reopened := NewStore(store.Root)
			t.Cleanup(func() { _ = reopened.Close() })
			if _, r := view(t, reopened, admin); r.BaseModel != "admin-base" || r.Status != "ready" {
				t.Errorf("untuned role lost its base for admins: %+v", r)
			}
		})
	}
	t.Run("holds/a shared fine-tune made after the upgrade survives the next open", func(t *testing.T) {
		store, db := setup(t)
		fineTune(admin, "")(t, store, db)
		_ = store.Close()
		reopened := NewStore(store.Root)
		t.Cleanup(func() { _ = reopened.Close() })
		if _, r := view(t, reopened, admin); r.Status != "adapter_ready" || r.BaseModel != "tuned-base-model" || r.LastFineTunedAt == "" {
			t.Errorf("reopening wiped a shared fine-tune: %+v", r)
		}
	})
	for _, f := range breaks {
		t.Run("breaks/"+f.name, func(t *testing.T) {
			store, db := setup(t)
			before, _ := view(t, store, admin)
			f.act(t, store, db)
			if after, _ := view(t, store, admin); after != before {
				t.Errorf("owner write changed admin metadata:\nbefore %s\nafter  %s", before, after)
			}
		})
	}

	t.Run("holds/shared dataset build updates admin metadata", func(t *testing.T) {
		store, _ := setup(t)
		if _, err := store.BuildRoleDataset(admin, roleID); err != nil {
			t.Fatal(err)
		}
		if _, r := view(t, store, admin); r.UpdatedAt == old {
			t.Errorf("shared build left admin updated_at at %s", r.UpdatedAt)
		}
	})
	t.Run("holds/shared fine-tune updates admin metadata", func(t *testing.T) {
		store, db := setup(t)
		fineTune(admin, "")(t, store, db)
		if _, r := view(t, store, admin); r.Status != "adapter_ready" || r.BaseModel != "tuned-base-model" || r.LastFineTunedAt == "" || r.UpdatedAt == old {
			t.Errorf("shared fine-tune not visible to admin: %+v", r)
		}
	})
	t.Run("holds/owner sees its own fine-tune", func(t *testing.T) {
		store, db := setup(t)
		fineTune(owner, "")(t, store, db)
		if _, r := view(t, store, owner); r.Status != "adapter_ready" || r.BaseModel != "tuned-base-model" || r.LastFineTunedAt == "" {
			t.Errorf("owner fine-tune lost for the owner: %+v", r)
		}
	})
}
