package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"regexp"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpcore"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/workpush"
	"github.com/jackc/pgx/v5"
)

const workPushPath = "/api/v2/workflow/push"

var workPushToken = regexp.MustCompile(`^([a-f0-9]{2}){32,100}$`)

type workPushWorker struct {
	environment string
	send        func(context.Context, string, string, string) (string, error)
}

func (rt *daemonRuntime) registerWorkPush(routes map[string]http.Handler, nowFn func() time.Time) *workPushWorker {
	var worker *workPushWorker
	environment := ""
	if rt.appPool != nil {
		if sender, err := workpush.FromEnv(); err != nil {
			log.Print("workflow push disabled: invalid configuration")
		} else if sender != nil {
			environment = sender.Environment()
			worker = &workPushWorker{environment: environment, send: sender.Send}
		}
	}
	// Status and self-removal stay available if the operator disables APNs.
	routes[workPushPath] = rt.handleWorkPush(nowFn, environment)
	return worker
}

func (rt *daemonRuntime) handleWorkPush(nowFn func() time.Time, environment string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost, http.MethodDelete) {
			return
		}
		now := nowFn()
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
		if !ok {
			return
		}
		if actor.Assurance() != erpwire.AAL2 {
			rpcutil.WriteError(w, erpwire.ErrStepUpRequired)
			return
		}
		if r.Method != http.MethodDelete && (actor.AuthorizeModule("work", "access", now) != nil ||
			actor.AuthorizeModule("notifications", "access", now) != nil) {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}
		if r.URL.RawQuery != "" || r.Method != http.MethodPost && r.ContentLength != 0 {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		args := erpwire.Row{"p_org_id": actor.OrgID()}
		route := workflowRoute{}
		switch r.Method {
		case http.MethodGet:
			route.function, route.readOnly = "workflow_push_registered", true
			args["p_environment"] = environment
		case http.MethodDelete:
			route.function = "unregister_workflow_push"
		case http.MethodPost:
			if environment == "" {
				rpcutil.WriteError(w, &rpcutil.Refusal{Status: http.StatusServiceUnavailable, Code: "push_unavailable"})
				return
			}
			var in struct {
				SessionID   string `json:"session_id"`
				Token       string `json:"device_token"`
				Language    string `json:"language"`
				Topic       string `json:"topic"`
				Environment string `json:"environment"`
			}
			if rpcutil.DecodeJSON(r, 1024, &in) != nil || !workPushToken.MatchString(in.Token) ||
				(in.Language != "th" && in.Language != "en") || in.Topic != "org.boombignose.bbnMobile.app" || in.Environment != environment {
				rpcutil.WriteError(w, erpwire.ErrBadArguments)
				return
			}
			// Consent may arrive after the shared phone changed accounts.
			session, ok := kernel.SessionFromContext(r.Context())
			if !ok || session.SessionID == "" || session.SessionID != in.SessionID || session.UserID != actor.UserID() {
				rpcutil.WriteError(w, erpwire.ErrIdentityChanged)
				return
			}
			route.function = "register_mobile_push"
			args["p_device_token"], args["p_language"], args["p_environment"] = in.Token, in.Language, environment
		}
		answer, err := rt.callWorkflow(ctx, actor, route, r.Method, args)
		if err != nil {
			if errors.Is(err, erpcore.ErrConflict) {
				err = &rpcutil.Refusal{Status: http.StatusConflict, Code: "push_conflict"}
			}
			rpcutil.WriteError(w, err)
			return
		}
		// Never forward arbitrary RPC output, database errors or credentials.
		if string(answer) != "true" && string(answer) != "false" {
			rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"configured": environment != "", "environment": environment, "registered": string(answer) == "true"})
	}
}

func (rt *daemonRuntime) runWorkPushPoller(ctx context.Context, worker *workPushWorker, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := rt.deliverWorkPush(ctx, worker); err != nil && ctx.Err() == nil {
			log.Print("workflow push: queue unavailable")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Claim one at a time, then check the live session, site and assignment again.
// Never hold database locks across a network call. A crash leaves a bounded lease.
func (rt *daemonRuntime) deliverWorkPush(ctx context.Context, worker *workPushWorker) error {
	for range 10 {
		var id, lease, token, language, event string
		err := rt.asDBRole(ctx, "ai_action_worker", func(tx pgx.Tx) error {
			err := tx.QueryRow(ctx, "select id, lease_token from public.claim_workflow_push($1)", worker.environment).Scan(&id, &lease)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // Commit expiry cleanup even when no delivery remains.
			}
			return err
		})
		if err != nil || id == "" {
			return err
		}
		err = rt.asDBRole(ctx, "ai_action_worker", func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "select device_token, language, event from public.workflow_push_destination($1,$2,$3)", id, lease, worker.environment).Scan(&token, &language, &event)
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		outcome := "cancelled"
		if err == nil {
			outcome = worker.outcome(ctx, token, language, event)
		}
		if err = rt.asDBRole(ctx, "ai_action_worker", func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "select public.finish_workflow_push($1,$2,$3)", id, lease, outcome)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

func (worker *workPushWorker) outcome(ctx context.Context, token, language, event string) string {
	switch event {
	case "work_queued", "work_assigned", "work_late", "work_moved", "work_cancelled":
	default:
		return "cancelled"
	}
	if ctx.Err() != nil || !workPushToken.MatchString(token) || (language != "th" && language != "en") {
		return "retry"
	}
	outcome, err := worker.send(ctx, token, language, event)
	if err != nil || (outcome != "delivered" && outcome != "invalid_device") {
		return "retry"
	}
	return outcome
}
