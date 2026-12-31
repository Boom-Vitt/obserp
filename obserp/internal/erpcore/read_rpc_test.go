package erpcore

import (
	"context"
	"errors"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestReadRPCAllowsRankingButNeverArcadeCommands(t *testing.T) {
	for _, name := range []string{"expense_approval_assignments", "hr_approvers", "hr_leave_quotas", "read_financial_settings", "company_arcade_snapshot", "ops_health_snapshot", "recent_flows", "scene_counts", "assistant_invoice_snapshot", "assistant_finance_snapshot", "assistant_workspace_profiles", "list_finance_lock_reopen_requests", "record_activity_assignees", "audit_crosscheck_assignees", "audit_ocr_attachment", "customer_segments_overview", "customer_segment_preview", "customer_broadcast_list", "customer_broadcast_status", "learning_catalog", "list_clinic_charts", "clinic_appointment_command", "knowledge_index_candidates", "knowledge_search", "knowledge_vector_available", "kb_article_neighbours", "kb_suggestions", "kb_manage_context", "kb_article_history", "kb_audit_feed"} {
		if !readRPCAllowed(name) {
			t.Fatalf("read projection denied: %s", name)
		}
	}
	for _, cmd := range []string{"", "create", "cancel", "queue_reminders", "claim_reminders", "finish_reminder", "save_settings"} {
		_, err := (&readTransaction{}).ReadRPC(context.Background(), "clinic_appointment_command", erpwire.Row{"p_command": cmd})
		if !errors.Is(err, erpwire.ErrForbidden) {
			t.Fatalf("non-workspace clinic_appointment_command %q reached database: %v", cmd, err)
		}
	}
	for _, name := range []string{"hr_set_leave_allowance", "hr_set_leave_quota", "hr_set_leave_type", "update_financial_settings", "company_arcade_command", "retry_ops_job", "retry_ops_queue_job", "record_ops_runtime_run", "record_ops_agent_run", "confirm_ocr_document", "save_audit_crosschecks", "update_audit_crosscheck", "grant_points", "create_customer_segment", "update_customer_segment", "delete_customer_segment", "unsubscribe_marketing_contact", "set_customer_contact_tags", "export_customer_broadcast_list", "record_customer_marketing_consent", "create_customer_broadcast", "claim_customer_broadcast", "prepare_customer_broadcast", "finish_customer_broadcast", "unknown", ""} {
		if readRPCAllowed(name) {
			t.Fatalf("non-read RPC allowed: %s", name)
		}
		_, err := (&readTransaction{}).ReadRPC(context.Background(), name, erpwire.Row{})
		if !errors.Is(err, erpwire.ErrForbidden) {
			t.Fatalf("mutator reached database: %v", err)
		}
	}
}

func TestWorkspaceChatReadRPCs(t *testing.T) {
	if !readRPCAllowed("chat_discover") || readRPCAllowed("chat_create_channel") {
		t.Fatal("chat discovery must be read-only")
	}
}

func TestPersonalAIInboxReadRPCs(t *testing.T) {
	for _, name := range []string{"ai_inbox", "my_ai_routines"} {
		if !readRPCAllowed(name) {
			t.Errorf("missing read RPC %s", name)
		}
	}
	for _, name := range []string{"read_ai_inbox", "read_all_ai_inbox", "save_ai_routine", "cancel_ai_routine", "set_ai_routine_state", "due_ai_routines", "deliver_ai_routine"} {
		if readRPCAllowed(name) {
			t.Errorf("worker or write RPC in read store: %s", name)
		}
	}
}

// start_options, workflow_setup and workflow_draft may create an organization's rows on first use, so they
// are commands, not reads.
func TestWorkflowReadRPCs(t *testing.T) {
	for _, name := range []string{"my_work", "team_work", "hand_over_options", "my_cases", "workflow_live", "workflow_metrics", "workflow_today", "workflow_push_registered", "my_expense_approver", "expense_picture", "expense_seen_before"} {
		if !readRPCAllowed(name) {
			t.Errorf("missing read RPC %s", name)
		}
	}
	for _, name := range []string{"take_work", "finish_work", "start_case", "cancel_case", "confirm_cancelled_work", "hand_over_work", "release_all_work", "undo_work", "reverse_work", "discard_workflow_draft", "start_options", "workflow_setup", "workflow_draft",
		"save_workflow_draft", "test_workflow", "publish_workflow", "pause_workflow", "fire_late_work",
		"register_mobile_push", "unregister_workflow_push", "claim_workflow_push", "workflow_push_destination", "finish_workflow_push"} {
		if readRPCAllowed(name) {
			t.Errorf("worker or write RPC in read store: %s", name)
		}
	}
}
