package erpcore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/jackc/pgx/v5"
)

type auditRPCTx struct {
	pgx.Tx
	sql   string
	args  []any
	calls int
}

func (f *auditRPCTx) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	f.sql = sql
	f.args = args
	f.calls++
	return auditRPCRow{}
}

type auditRPCRow struct{}

func (auditRPCRow) Scan(values ...any) error {
	if len(values) != 1 {
		return errors.New("unexpected projection")
	}
	target, ok := values[0].(*[]byte)
	if !ok {
		return errors.New("unexpected projection")
	}
	*target = []byte(`[]`)
	return nil
}

func auditRPCTransaction(t *testing.T) (*transaction, *auditRPCTx) {
	t.Helper()
	now := time.Now()
	a, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: "11111111-1111-4111-8111-111111111111", Assurance: erpwire.AAL2, FactorStateKnown: true, ExpiresAt: now.Add(time.Hour)}, erpwire.Membership{UserID: "11111111-1111-4111-8111-111111111111", OrgID: "22222222-2222-4222-8222-222222222222", Role: erpwire.Accountant}, false, now)
	if err != nil {
		t.Fatal(err)
	}
	functions := map[string][]functionSchema{}
	for name, args := range map[string][]string{
		"audit_crosscheck_assignees": {"p_org_id"}, "audit_ocr_attachment": {"p_org_id", "p_attachment_id"},
		"confirm_ocr_document": {"p_org_id", "p_document", "p_attachment"}, "save_audit_crosschecks": {"p_org_id", "p_results"}, "update_audit_crosscheck": {"p_org_id", "p_id", "p_status", "p_note", "p_assigned_to", "p_expected_fingerprint"},
	} {
		functions[name] = []functionSchema{{name: name, arguments: args, required: len(args), returnsSet: strings.HasPrefix(name, "audit_")}}
	}
	fake := &auditRPCTx{}
	return &transaction{tx: fake, store: &Store{schema: publicSchema{functions: functions}}, actor: a, deadline: now.Add(time.Hour)}, fake
}

func TestAuditReadRPCAllowlistPreservesReadOnlyAndOrganizationBoundaries(t *testing.T) {
	transaction, fake := auditRPCTransaction(t)
	reader := &readTransaction{transaction: transaction}
	for _, test := range []struct {
		name string
		args erpwire.Row
	}{
		{"audit_crosscheck_assignees", erpwire.Row{"p_org_id": transaction.actor.OrgID()}},
		{"audit_ocr_attachment", erpwire.Row{"p_org_id": transaction.actor.OrgID(), "p_attachment_id": "33333333-3333-4333-8333-333333333333"}},
	} {
		if _, err := reader.ReadRPC(context.Background(), test.name, test.args); err != nil {
			t.Fatalf("read-only audit RPC refused %s %v", test.name, err)
		}
		if !strings.Contains(fake.sql, `"public"."`+test.name+`"`) || fake.args[0] != transaction.actor.OrgID() {
			t.Fatalf("wrong read invocation %s %#v", fake.sql, fake.args)
		}
		before := fake.calls
		test.args["p_org_id"] = "44444444-4444-4444-8444-444444444444"
		if _, err := reader.ReadRPC(context.Background(), test.name, test.args); !errors.Is(err, erpwire.ErrForbidden) || fake.calls != before {
			t.Fatal("cross-workspace RPC reached database driver")
		}
	}
	for _, name := range []string{"confirm_ocr_document", "save_audit_crosschecks", "update_audit_crosscheck"} {
		before := fake.calls
		if _, err := reader.ReadRPC(context.Background(), name, erpwire.Row{}); !errors.Is(err, erpwire.ErrForbidden) || fake.calls != before {
			t.Fatalf("write command entered read RPC %s", name)
		}
	}
}

func TestAuditHumanCommandsUseExactCatalogSignatures(t *testing.T) {
	transaction, fake := auditRPCTransaction(t)
	writer := &writeTransaction{transaction: transaction}
	for _, test := range []struct {
		name string
		args erpwire.Row
	}{
		{"confirm_ocr_document", erpwire.Row{"p_org_id": transaction.actor.OrgID(), "p_document": erpwire.Row{"id": "synthetic"}, "p_attachment": erpwire.Row{}}},
		{"save_audit_crosschecks", erpwire.Row{"p_org_id": transaction.actor.OrgID(), "p_results": json.RawMessage(`[]`)}},
		{"update_audit_crosscheck", erpwire.Row{"p_org_id": transaction.actor.OrgID(), "p_id": "33333333-3333-4333-8333-333333333333", "p_status": "resolved", "p_note": "checked", "p_assigned_to": nil, "p_expected_fingerprint": strings.Repeat("a", 64)}},
	} {
		if _, err := writer.Command(context.Background(), test.name, test.args); err != nil {
			t.Fatalf("catalog-backed command refused %s %v", test.name, err)
		}
		if !strings.Contains(fake.sql, `"public"."`+test.name+`"`) {
			t.Fatalf("unexpected command SQL %s", fake.sql)
		}
		before := fake.calls
		test.args["unrecognized"] = true
		if _, err := writer.Command(context.Background(), test.name, test.args); err == nil || fake.calls != before {
			t.Fatal("unknown command argument reached driver")
		}
	}
}
