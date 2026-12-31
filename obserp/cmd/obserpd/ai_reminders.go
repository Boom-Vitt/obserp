package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/erpmodules"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Chat reminders (db/migrations/20261231094000_chat_reminders.sql). The AI only stages a
// create_reminder proposal; the maker confirms it on a card, which stores a 'reminder' row in
// report_schedules. The poller below fires it as an in-app notification, which /ws pushes to the
// desktop app's native notification.

// Thailand keeps UTC+7 all year.
var bangkokTime = time.FixedZone("Asia/Bangkok", 7*60*60)

// reminderFromPayload checks a staged reminder: exactly text and remind_at, 1-200 characters without
// control characters, due after now and within 366 days. public.save_reminder checks the same again.
func reminderFromPayload(payload map[string]any, now time.Time) (string, time.Time, bool) {
	text, _ := payload["text"].(string)
	raw, _ := payload["remind_at"].(string)
	at, err := time.Parse(time.RFC3339, raw)
	n := utf8.RuneCountInString(text)
	if len(payload) != 2 || err != nil || n < 1 || n > 200 || text != strings.TrimSpace(text) ||
		strings.IndexFunc(text, unicode.IsControl) >= 0 || !at.After(now) || at.After(now.AddDate(0, 0, 366)) {
		return "", time.Time{}, false
	}
	return text, at, true
}

func (rt *daemonRuntime) proposeReminder(ctx context.Context, actor erpwire.Actor, tracker *agent.TaintTracker, text, remindAt string, now time.Time) (string, string, map[string]any, bool) {
	text = strings.TrimSpace(composeThaiNormalized(text))
	payload := map[string]any{"text": text, "remind_at": ""}
	if at, err := time.ParseInLocation("2006-01-02T15:04", strings.TrimSpace(remindAt), bangkokTime); err == nil {
		payload["remind_at"] = at.Format(time.RFC3339)
	}
	proposal, code, _ := rt.stageERPActionProposal(actor, tracker, false, false, "create_reminder", payload, "เตือน: "+text, now)
	if code != "" {
		rt.auditAgentTool(ctx, actor, "propose_reminder", "refused", "Refused an AI reminder proposal: "+code, "")
		return boundedToolJSON(map[string]any{"error": code}), code, map[string]any{"type": "approval_event", "action": "rejected", "reason": code}, false
	}
	rt.auditAgentTool(ctx, actor, "propose_reminder", "staged", "Proposed an AI reminder for the maker to confirm", strings.TrimPrefix(proposal.ID, "apr-"))
	return stagedProposalResult(map[string]any{"status": proposal.Status}), "staged reminder", map[string]any{
		"type":     "approval_event",
		"action":   "staged",
		"approval": proposal,
	}, true
}

// decideReminder stores a confirmed reminder as the maker (public.save_reminder takes them from
// auth.uid()), so only the maker decides it. The proposal UUID is the row id: a retry stores one.
func (rt *daemonRuntime) decideReminder(ctx context.Context, actor erpwire.Actor, p erpActionProposal, approve bool, note string, now time.Time) (erpmodules.ApprovalResult, error) {
	if actor.UserID() != p.ProposedByUserID {
		return erpmodules.ApprovalResult{}, erpwire.ErrForbidden
	}
	key := strings.TrimPrefix(p.ID, "apr-")
	result := erpmodules.ApprovalResult{ID: p.ID, Approved: approve, Checker: actor.UserID(), Note: note, DecidedAt: now.UTC()}
	if !approve {
		rt.auditAgentTool(ctx, actor, "propose_reminder", "rejected", "The maker declined an AI reminder", key)
		return result, nil
	}
	if rt.erpStore == nil {
		return result, erpwire.ErrAuthUnavailable
	}
	text, _ := p.Payload["text"].(string)
	at, _ := p.Payload["remind_at"].(string)
	err := rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		_, err := tx.Command(ctx, "save_reminder", erpwire.Row{"p_org_id": actor.OrgID(), "p_id": key, "p_text": text, "p_at": at})
		return err
	})
	if err != nil {
		return result, err
	}
	result.RecordRef = key
	return result, nil
}

// auditAgentTool writes the public.audit_log agent_tool row for a step that does not reach the database
// as the maker. Confirm, cancel and fire write theirs in SQL.
func (rt *daemonRuntime) auditAgentTool(ctx context.Context, actor erpwire.Actor, tool, result, summary, entity string) {
	if rt.appPool == nil {
		return
	}
	var entityArg any
	if entity != "" {
		entityArg = entity
	}
	if err := rt.asDBRole(ctx, "ai_action_worker", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "select public.record_agent_tool_call($1::uuid, $2::uuid, $3, $4, $5, $6::uuid)",
			actor.OrgID(), actor.UserID(), tool, result, summary, entityArg)
		return err
	}); err != nil {
		log.Printf("agent tool audit %s/%s: %v", tool, result, err)
	}
}

// runReminderPoller fires due reminders until ctx ends. Report email kinds stay unclaimed here.
func (rt *daemonRuntime) runReminderPoller(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		if _, err := rt.fireDueReminders(ctx); err != nil && ctx.Err() == nil {
			log.Printf("reminders: %v", err)
		}
		if err := rt.fireDueAIRoutines(ctx); err != nil && ctx.Err() == nil {
			log.Printf("assistant routines: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// fireDueReminders claims due reminders under the report delivery lease and delivers each in its own
// transaction. A claim whose delivery never ran (a crash) is claimed again once its lease expires.
func (rt *daemonRuntime) fireDueReminders(ctx context.Context) (int, error) {
	var claimed []struct {
		ID    string `json:"id"`
		Lease string `json:"leaseToken"`
	}
	if err := rt.asDBRole(ctx, "ai_action_worker", func(tx pgx.Tx) error {
		var raw []byte
		if err := tx.QueryRow(ctx, "select public.claim_report_deliveries(array['reminder'])").Scan(&raw); err != nil {
			return err
		}
		return json.Unmarshal(raw, &claimed)
	}); err != nil {
		return 0, err
	}
	fired := 0
	for _, c := range claimed {
		var status *string
		if err := rt.asDBRole(ctx, "ai_action_worker", func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "select public.deliver_reminder($1::uuid, $2::uuid)->>'status'", c.ID, c.Lease).Scan(&status)
		}); err != nil {
			return fired, err
		}
		if status != nil && *status != "skipped" {
			fired++
		}
	}
	return fired, nil
}

// GET /api/v2/ai/reminders lists the caller's own reminders.
func (rt *daemonRuntime) handleAIReminders(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		if rt.erpStore == nil {
			rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
			return
		}
		var items json.RawMessage
		err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
			var err error
			items, err = tx.ReadRPC(ctx, "my_reminders", erpwire.Row{"p_org_id": actor.OrgID()})
			return err
		})
		if err != nil {
			writeERPError(w, err)
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
	}
}

// POST /api/v2/ai/reminders/cancel {"id"} cancels one of the caller's own reminders.
func (rt *daemonRuntime) handleAIReminderCancel(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		var req struct {
			ID string `json:"id"`
		}
		if err := rpcutil.DecodeJSON(r, 1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if uuid.Validate(req.ID) != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "reminder_id_required"})
			return
		}
		if rt.erpStore == nil {
			rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
			return
		}
		err := rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
			_, err := tx.Command(ctx, "cancel_reminder", erpwire.Row{"p_org_id": actor.OrgID(), "p_id": req.ID})
			return err
		})
		if err != nil {
			writeERPError(w, err)
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}
