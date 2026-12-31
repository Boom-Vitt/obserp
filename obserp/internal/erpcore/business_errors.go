package erpcore

// Only reviewed, static SQL-authored rejection text may cross the database
// boundary. No formatted RAISE arguments, server details, hints or query text.
// Sources: 20261025100000_quotes_subscriptions.sql, 20261024130000_expenses.sql
// and 20261231090100_hr_leave_type_balances.sql.
// WorkflowRefusals pairs each refusal the workflow functions raise with the one SQLSTATE it is raised under.
var WorkflowRefusals = map[string]string{
	"work_not_found":         "P0002",
	"work_forbidden":         "42501",
	"work_already_taken":     "55000",
	"work_changed":           "55000",
	"draft_changed":          "55000",
	"workflow_paused":        "55000",
	"case_facts_differ":      "55000",
	"case_in_progress":       "55000",
	"case_money_taken":       "55000",
	"undo_too_late":          "55000",
	"next_finished":          "55000",
	"settle_later_work":      "55000",
	"patient_released":       "55000",
	"own_reversal":           "22023",
	"undo_unconfirmed":       "22023",
	"invalid_person":         "22023",
	"work_decided_elsewhere": "22023",
	"invalid_outcome":        "22023",
	"invalid_reason":         "22023",
	"invalid_reference":      "22023",
	"invalid_facts":          "22023",
	"invalid_definition":     "22023",
	"workflow_untested":      "22023",
	"workflow_incomplete":    "22023",
	"own_change":             "22023",
	"own_recheck":            "22023",
}

func businessMessage(state, message string) string {
	if want, ok := WorkflowRefusals[message]; ok && want == state {
		return message
	}
	if state == "22023" && message == "Choose an operating site before creating this record" {
		return message
	}
	if state != "P0001" && state != "P0002" {
		return ""
	}
	switch message {
	case "Billed subscription must be retained",
		"Billed subscription scope and cadence require a new agreement",
		"Schedule changes require the subscription command",
		"Only staff may manage subscriptions",
		"Invalid subscription changes",
		"Invalid start date",
		"Invalid subscription name",
		"Subscription unavailable",
		"Product unavailable",
		"Only staff may bill subscriptions",
		"Scheduled occurrence required",
		"Invalid scheduled billing occurrence",
		"Occurrence does not match cadence",
		"Occurrence does not match anchor date",
		"Subscription project customer mismatch",
		"Expense claim unavailable",
		"Expense claim is not open for changes",
		"Reverse the previous posting before changing this claim",
		"Expense claim has no single receipt",
		"Only draft expense lines are editable",
		"Expense total exceeds safe satang bounds",
		"Expense costs follow their claim",
		"Workspace membership required",
		"Invalid expense transition",
		"Only owners and admins may decide expense claims",
		"Nobody may decide their own expense claim",
		"Only the claimant may submit, withdraw or reopen an expense claim",
		"Add expense lines first",
		"Only the assigned manager may decide expense claims",
		"Ask an administrator to assign your manager for this year",
		"Rejection reason required",
		"HR administrator access required",
		"Choose an active leave manager",
		"Choose someone who can approve expenses",
		"Invalid leave request",
		"Ask an administrator to set your annual leave allowance",
		"Leave request retry conflict",
		"Leave type unavailable",
		"Leave dates are outside the employment period",
		"Leave dates overlap another request",
		"Choose at least one working date",
		"No leave quota remaining",
		"Ask another administrator to set your own leave days",
		"Ask another administrator to set your own approver",
		"Ask another administrator to pay your own claim",
		"Quota cannot be below reserved days",
		"Set an approver first",
		"Invalid leave quota",
		"Invalid leave type",
		"Only pending leave may change",
		"Leave request unavailable",
		"Only the assigned manager may decide leave",
		"Only the employee may cancel leave",
		"The request is no longer open for this change",
		"HR request unavailable",
		"Only the assigned manager may decide the request",
		"Only the employee may cancel the request",
		"บัญชีนี้ยังไม่ได้กำหนดสาขาปฏิบัติงานและแผนกสังกัด จึงยังส่งใบขอซื้อไม่ได้",
		"บัญชีนี้ยังไม่ได้กำหนดสาขาปฏิบัติงาน จึงยังส่งใบขอซื้อไม่ได้",
		"บัญชีนี้ยังไม่ได้กำหนดแผนกสังกัด จึงยังส่งใบขอซื้อไม่ได้":
		return message
	}
	return ""
}
