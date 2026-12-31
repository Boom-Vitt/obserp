package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (rt *daemonRuntime) handleAIInbox(nowFn func() time.Time, path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		method := http.MethodPost
		if path == "inbox" || (path == "routines" && r.Method == http.MethodGet) {
			method = http.MethodGet
		}
		if !rpcutil.RequireMethod(w, r, method) {
			return
		}
		now := nowFn()
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
		if !ok {
			return
		}
		for _, module := range []string{"assistant", "notifications"} {
			if err := actor.AuthorizeModule(module, "access", now); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
		}
		if rt.erpStore == nil {
			rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
			return
		}
		args := erpwire.Row{"p_org_id": actor.OrgID()}
		harness := rt.surfaceMode == "harness"
		restricted := harness
		if path == "inbox" || path == "inbox/read" || path == "inbox/read-all" {
			access, err := rt.customAccess(ctx, actor)
			if err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			restricted = restricted || access.botOnly || (actor.Role() != erpwire.Owner && len(access.roles) > 0 && !slices.Contains(access.tabs, "erp"))
			args["p_assistant_only"] = restricted
		}
		if method == http.MethodGet {
			name := "my_ai_routines"
			if path == "inbox" {
				name = "ai_inbox"
			}
			items := []erpwire.Row{}
			err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
				raw, err := tx.ReadRPC(ctx, name, args)
				if err != nil {
					return err
				}
				return json.Unmarshal(raw, &items)
			})
			if err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			if path == "inbox" && !harness {
				proposals, err := rt.listApprovalsForActor(ctx, actor, now)
				if err != nil {
					rpcutil.WriteError(w, err)
					return
				}
				for _, p := range proposals {
					if p.Status != "PENDING_APPROVAL" || restricted && (p.ActionType != "create_reminder" || p.ProposedByUserID != actor.UserID()) {
						continue
					}
					items = append(items, erpwire.Row{"id": p.ID, "kind": "approval", "created_at": p.CreatedAt, "title": "คำขอรออนุมัติ", "link": "/ai?approval_id=" + url.QueryEscape(p.ID)})
				}
			}
			rpcutil.WriteJSON(w, 200, erpwire.Row{"items": items})
			return
		}
		name, err := routineCommand(r, path, args)
		if err == nil && rt.appPool == nil {
			err = erpwire.ErrAuthUnavailable
		}
		if err == nil {
			err = rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
				_, err := tx.Command(ctx, name, args)
				return err
			})
		}
		if err != nil {
			var db interface{ SQLState() string }
			if errors.As(err, &db) {
				switch db.SQLState() {
				case "22023":
					err = erpwire.ErrBadArguments
				case "23505":
					rpcutil.WriteJSON(w, 409, erpwire.Row{"error": "conflict"})
					return
				}
			}
			rpcutil.WriteError(w, err)
			return
		}
		rpcutil.WriteJSON(w, 200, erpwire.Row{"ok": true})
	}
}

func routineCommand(r *http.Request, path string, args erpwire.Row) (string, error) {
	var key struct {
		ID string `json:"id"`
	}
	var name string
	switch path {
	case "inbox/read-all":
		var req struct {
			Until string `json:"until"`
		}
		if rpcutil.DecodeJSON(r, 1024, &req) != nil {
			return "", erpwire.ErrBadArguments
		}
		if _, err := time.Parse(time.RFC3339, req.Until); err != nil {
			return "", erpwire.ErrBadArguments
		}
		args["p_until"] = req.Until
		return "read_all_ai_inbox", nil
	case "routines":
		var req struct {
			ID       string  `json:"id"`
			BotID    string  `json:"bot_id"`
			Revision *string `json:"revision"`
			Title    string  `json:"title"`
			Kind     string  `json:"kind"`
			Cadence  string  `json:"cadence"`
			At       string  `json:"next_run_at"`
		}
		if rpcutil.DecodeJSON(r, 4096, &req) != nil || uuid.Validate(req.BotID) != nil || req.Title == "" || strings.TrimSpace(req.Title) != req.Title || utf8.RuneCountInString(req.Title) > 100 || screenBotTextField("title", req.Title) != "" {
			return "", erpwire.ErrBadArguments
		}
		if _, err := time.Parse(time.RFC3339, req.At); err != nil {
			return "", erpwire.ErrBadArguments
		}
		if req.Revision != nil {
			if uuid.Validate(*req.Revision) != nil {
				return "", erpwire.ErrBadArguments
			}
			args["p_revision"] = *req.Revision
		}
		key.ID = req.ID
		args["p_bot_id"], args["p_title"], args["p_kind"], args["p_cadence"], args["p_next_run_at"] = req.BotID, req.Title, req.Kind, req.Cadence, req.At
		name = "save_ai_routine"
	case "routines/state":
		var req struct {
			ID      string `json:"id"`
			Enabled *bool  `json:"enabled"`
		}
		if rpcutil.DecodeJSON(r, 1024, &req) != nil || req.Enabled == nil {
			return "", erpwire.ErrBadArguments
		}
		key.ID = req.ID
		args["p_enabled"] = *req.Enabled
		name = "set_ai_routine_state"
	case "routines/cancel", "inbox/read":
		if rpcutil.DecodeJSON(r, 1024, &key) != nil {
			return "", erpwire.ErrBadArguments
		}
		name = "cancel_ai_routine"
		if path == "inbox/read" {
			name = "read_ai_inbox"
		}
	default:
		return "", erpwire.ErrBadArguments
	}
	if uuid.Validate(key.ID) != nil {
		return "", erpwire.ErrBadArguments
	}
	args["p_id"] = key.ID
	return name, nil
}

func (rt *daemonRuntime) fireDueAIRoutines(ctx context.Context) error {
	type due struct{ ID, Org, User, Kind string }
	var batch []due
	err := rt.asDBRole(ctx, "ai_action_worker", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "select id::text,org_id::text,user_id::text,kind from public.due_ai_routines()")
		if err != nil {
			return err
		}
		batch, err = pgx.CollectRows(rows, pgx.RowToStructByPos[due])
		return err
	})
	if err != nil {
		return err
	}
	harness := rt.surfaceMode == "harness"
	type pending struct{ all, reminders int }
	counts := map[string]map[string]pending{}
	var deliveryErr error
	for _, s := range batch {
		needsApprovals := s.Kind != "due" && !harness
		if _, loaded := counts[s.Org]; needsApprovals && !loaded {
			counts[s.Org] = nil // Cache a failed read for the rest of this batch.
			ps, err := rt.listApprovals(ctx, s.Org)
			if err != nil {
				deliveryErr = err
				continue
			}
			counts[s.Org] = map[string]pending{}
			for _, p := range ps {
				if p.Status == "PENDING_APPROVAL" {
					n := counts[s.Org][p.ProposedByUserID]
					n.all++
					if p.ActionType == "create_reminder" {
						n.reminders++
					}
					counts[s.Org][p.ProposedByUserID] = n
				}
			}
		}
		if needsApprovals && counts[s.Org] == nil {
			continue
		}
		n := counts[s.Org][s.User]
		var approvals *int
		if s.Kind != "due" {
			approvals = &n.all
		}
		err := rt.asDBRole(ctx, "ai_action_worker", func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "select public.deliver_ai_routine($1::uuid,$2::uuid,$3::uuid,$4::int,$5::boolean,$6::int)", s.ID, s.Org, s.User, approvals, harness, n.reminders)
			return err
		})
		if err != nil {
			deliveryErr = err
		}
	}
	return deliveryErr
}
