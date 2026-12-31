package erpcore

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func databaseErrorFromPostgres(err *pgconn.PgError) error {
	if err == nil {
		return nil
	}
	return databaseError(err)
}

func TestWorkflowRefusalNeedsItsExactCodeAndState(t *testing.T) {
	message := func(code, msg string) string {
		var dbErr *DatabaseError
		if !errors.As(databaseError(&pgconn.PgError{Code: code, Message: msg, Detail: "reference AN-1"}), &dbErr) {
			t.Fatalf("(%s, %q): not a *DatabaseError", code, msg)
		}
		return dbErr.BusinessMessage()
	}
	for state, codes := range map[string][]string{
		"P0002": {"work_not_found"},
		"42501": {"work_forbidden"},
		"55000": {"work_already_taken", "work_changed", "draft_changed", "workflow_paused", "case_facts_differ", "case_in_progress", "case_money_taken", "undo_too_late", "next_finished", "settle_later_work", "patient_released"},
		"22023": {"work_decided_elsewhere", "invalid_outcome", "invalid_reason", "invalid_reference", "invalid_facts",
			"invalid_definition", "workflow_untested", "workflow_incomplete", "own_change", "own_reversal", "undo_unconfirmed", "invalid_person"},
	} {
		for _, code := range codes {
			if got := message(state, code); got != code {
				t.Errorf("(%s, %s) = %q", state, code, got)
			}
			if got := message("XX000", code); got != "" {
				t.Errorf("%s leaked under another state: %q", code, got)
			}
		}
		for _, text := range []string{"permission denied for table work_items", "work_not_found AN-1", ""} {
			if got := message(state, text); got != "" {
				t.Errorf("(%s, %q) leaked %q", state, text, got)
			}
		}
	}
}

func TestExpenseDecisionMessagesAreAllowed(t *testing.T) {
	for _, msg := range []string{"Expense claim unavailable", "Only the assigned manager may decide expense claims",
		"Only the claimant may submit, withdraw or reopen an expense claim", "Invalid expense transition", "Rejection reason required",
		"Ask an administrator to assign your manager for this year", "Add expense lines first",
		"Expense claim is not open for changes", "Expense claim has no single receipt",
		"Reverse the previous posting before changing this claim",
		"HR administrator access required", "Choose an active leave manager", "Choose someone who can approve expenses"} {
		if got := businessMessage("P0001", msg); got != msg {
			t.Errorf("%q = %q", msg, got)
		}
	}
}

func TestLeaveRefusalBusinessMessageAllowlist(t *testing.T) {
	allowed := []string{
		"Invalid leave request",
		"Ask an administrator to set your annual leave allowance",
		"Leave request retry conflict",
		"Leave type unavailable",
		"Leave dates are outside the employment period",
		"Leave dates overlap another request",
		"Choose at least one working date",
		"No leave quota remaining",
	}
	if got := databaseErrorFromPostgres(nil); got != nil {
		t.Fatalf("databaseErrorFromPostgres(nil) = %v, want nil", got)
	}
	for _, msg := range allowed {
		err := databaseErrorFromPostgres(&pgconn.PgError{Code: "P0001", Message: msg})
		var dbErr *DatabaseError
		if !errors.As(err, &dbErr) {
			t.Fatalf("%q: expected *DatabaseError, got %T", msg, err)
		}
		if dbErr.SQLState() != "P0001" {
			t.Fatalf("%q: SQLState = %q, want P0001", msg, dbErr.SQLState())
		}
		if dbErr.BusinessMessage() != msg {
			t.Fatalf("%q: BusinessMessage = %q, want %q", msg, dbErr.BusinessMessage(), msg)
		}
		if dbErr.Error() != "database operation could not be completed" {
			t.Fatalf("%q: Error() leaked %q", msg, dbErr.Error())
		}
	}

	blocked := []struct {
		code string
		msg  string
		want error
	}{
		{"P0001", "HR access required", nil},
		{"P0001", "SELECT * FROM hr_leave_requests", nil},
		{"23514", "new row for relation \"hr_leave_requests\" violates check constraint", ErrInvalidInput},
		{"22007", "invalid input syntax for type date: \"bad-date\"", ErrInvalidInput},
		{"22008", "date/time field value out of range: \"2026-99-99\"", ErrInvalidInput},
		{"OBL01", "employee link missing", nil},
		{"OBL03", "allowance missing", nil},
	}
	for _, tc := range blocked {
		err := databaseError(&pgconn.PgError{Code: tc.code, Message: tc.msg})
		var dbErr *DatabaseError
		if !errors.As(err, &dbErr) {
			t.Fatalf("(%s, %q): expected *DatabaseError, got %T", tc.code, tc.msg, err)
		}
		if dbErr.SQLState() != tc.code {
			t.Fatalf("(%s, %q): SQLState = %q", tc.code, tc.msg, dbErr.SQLState())
		}
		if dbErr.BusinessMessage() != "" {
			t.Fatalf("(%s, %q): unexpected BusinessMessage %q", tc.code, tc.msg, dbErr.BusinessMessage())
		}
		if dbErr.Error() != "database operation could not be completed" {
			t.Fatalf("(%s, %q): Error() leaked %q", tc.code, tc.msg, dbErr.Error())
		}
		if tc.want != nil && !errors.Is(err, tc.want) {
			t.Fatalf("(%s, %q): expected errors.Is(%v), got %v", tc.code, tc.msg, tc.want, err)
		}
	}
}
