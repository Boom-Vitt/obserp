package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpcore"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The workflow engine lives in PostgreSQL (docs/plans/workflow-engine-spec.md). These routes check the shape
// of a request, call one function as the signed-in user and pass its answer on; the function decides who may
// do what. A reference is an admission or claim number: never log a request or a database message here.

var (
	workflowKeyPattern       = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	workflowReferencePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9/_-]{0,39}$`)
	workflowCaseCodePattern  = regexp.MustCompile(`^[A-Fa-f0-9]{8}$`)
)

type workflowRoute struct {
	function string
	// readOnly runs the function in a read-only transaction. The other GET routes may create the
	// organization's workflow rows on first use.
	readOnly bool
	demo     string // what the memory fixture answers; empty refuses
	args     func(*http.Request) (erpwire.Row, error)
}

var workflowRoutes = map[string]map[string]workflowRoute{
	"my-work": {"GET": {function: "my_work", readOnly: true, demo: `[]`, args: func(r *http.Request) (erpwire.Row, error) {
		switch r.URL.Query().Get("team") {
		case "1":
			return erpwire.Row{"p_team": true}, nil
		case "", "0":
			return erpwire.Row{"p_team": false}, nil
		}
		return nil, erpwire.ErrBadArguments
	}}},
	"team": {"GET": {function: "team_work", readOnly: true, demo: `[]`, args: noWorkflowArgs}},
	"work/people": {"GET": {function: "hand_over_options", readOnly: true, args: func(r *http.Request) (erpwire.Row, error) {
		id := r.URL.Query().Get("id")
		if !workflowID(id) {
			return nil, erpwire.ErrBadArguments
		}
		return erpwire.Row{"p_id": id}, nil
	}}},
	"work/pass": {"POST": {function: "hand_over_work", args: func(r *http.Request) (erpwire.Row, error) {
		var in struct {
			ID      string  `json:"id"`
			To      *string `json:"to"`
			Holder  *string `json:"holder"`
			Attempt int32   `json:"attempt"`
		}
		if rpcutil.DecodeJSON(r, 1024, &in) != nil || !workflowID(in.ID) || in.Attempt < 0 || in.To != nil && !workflowID(*in.To) || in.Holder != nil && !workflowID(*in.Holder) {
			return nil, erpwire.ErrBadArguments
		}
		return erpwire.Row{"p_id": in.ID, "p_to": nullableText(in.To), "p_holder": nullableText(in.Holder), "p_attempt": in.Attempt}, nil
	}}},
	"work/release-all": {"POST": {function: "release_all_work", args: func(r *http.Request) (erpwire.Row, error) {
		if rpcutil.DecodeJSON(r, 1024, &struct{}{}) != nil {
			return nil, erpwire.ErrBadArguments
		}
		return erpwire.Row{}, nil
	}}},
	"work/undo":    {"POST": {function: "undo_work", args: workCheckArgs}},
	"work/release": {"POST": {function: "release_work", args: workCheckArgs}},
	"work/reverse": {"POST": {function: "reverse_work", args: func(r *http.Request) (erpwire.Row, error) {
		var in struct {
			ID       string          `json:"id"`
			Reason   string          `json:"reason"`
			CaseCode json.RawMessage `json:"case_code"`
			Attempt  int32           `json:"attempt"`
		}
		if rpcutil.DecodeJSON(r, 1024, &in) != nil || !workflowID(in.ID) || in.Attempt < 0 || in.Reason != "" && !workflowText(in.Reason, 100) {
			return nil, erpwire.ErrBadArguments
		}
		args := erpwire.Row{"p_id": in.ID, "p_attempt": in.Attempt, "p_case_code": nil}
		if in.Reason != "" {
			args["p_reason"] = in.Reason
		}
		if in.CaseCode != nil {
			var code string
			if json.Unmarshal(in.CaseCode, &code) != nil || !workflowCaseCodePattern.MatchString(code) {
				return nil, erpwire.ErrBadArguments
			}
			args["p_case_code"] = code
		}
		return args, nil
	}}},
	"work/take":     {"POST": {function: "take_work", args: workArgs("", "")}},
	"work/return":   {"POST": {function: "return_work", args: workArgs("", "")}},
	"work/finish":   {"POST": {function: "finish_work", args: workArgs("p_outcome", "p_reason")}},
	"work/problem":  {"POST": {function: "report_work_problem", args: workArgs("p_reason", "")}},
	"start-options": {"GET": {function: "start_options", demo: `{"leads":false,"many_cases":false,"paused":[],"sites":[],"workflows":[]}`, args: noWorkflowArgs}},
	"cases": {
		"GET":  {function: "my_cases", readOnly: true, demo: `{"cases":[]}`, args: noWorkflowArgs},
		"POST": {function: "start_case", args: caseArgs},
	},
	"cases/cancel": {"POST": {function: "cancel_case", args: func(r *http.Request) (erpwire.Row, error) {
		var in struct {
			ID       string `json:"id"`
			Reason   string `json:"reason"`
			Progress string `json:"progress"`
		}
		if rpcutil.DecodeJSON(r, 1024, &in) != nil || !workflowID(in.ID) || !workflowText(in.Reason, 100) || !workflowText(in.Progress, 100) {
			return nil, erpwire.ErrBadArguments
		}
		return erpwire.Row{"p_case_id": in.ID, "p_reason": in.Reason, "p_progress": in.Progress}, nil
	}}},
	"work/seen": {"POST": {function: "confirm_cancelled_work", args: func(r *http.Request) (erpwire.Row, error) {
		var in struct {
			ID      string          `json:"id"`
			EventID json.RawMessage `json:"event_id"`
		}
		if rpcutil.DecodeJSON(r, 1024, &in) != nil || !workflowID(in.ID) {
			return nil, erpwire.ErrBadArguments
		}
		args := erpwire.Row{"p_id": in.ID}
		if in.EventID != nil {
			var eventID string
			if json.Unmarshal(in.EventID, &eventID) != nil || !workflowID(eventID) {
				return nil, erpwire.ErrBadArguments
			}
			args["p_event_id"] = eventID
		}
		return args, nil
	}}},
	"setup": {"GET": {function: "workflow_setup", demo: `{"workflows":[]}`, args: noWorkflowArgs}},
	"draft": {
		"GET":  {function: "workflow_draft", args: workflowKeyArgs},
		"POST": {function: "save_workflow_draft", args: draftArgs},
	},
	"test":    {"POST": {function: "test_workflow", args: versionArgs}},
	"publish": {"POST": {function: "publish_workflow", args: versionArgs}},
	"discard": {"POST": {function: "discard_workflow_draft", args: versionArgs}},
	"pause": {"POST": {function: "pause_workflow", args: func(r *http.Request) (erpwire.Row, error) {
		var in struct {
			Key    string `json:"key"`
			Paused *bool  `json:"paused"`
			Reason string `json:"reason"`
		}
		if rpcutil.DecodeJSON(r, 1024, &in) != nil || !workflowKeyPattern.MatchString(in.Key) || in.Paused == nil || in.Reason != "" && !workflowText(in.Reason, 100) {
			return nil, erpwire.ErrBadArguments
		}
		args := erpwire.Row{"p_key": in.Key, "p_paused": *in.Paused}
		if in.Reason != "" {
			args["p_reason"] = in.Reason
		}
		return args, nil
	}}},
	"live":  {"GET": {function: "workflow_live", readOnly: true, demo: `{"cases_open":0,"steps":[],"stuck":[]}`, args: workflowKeyArgs}},
	"today": {"GET": {function: "workflow_today", readOnly: true, demo: `{"approvals_waiting":0,"workflows":[]}`, args: noWorkflowArgs}},
	"metrics": {"GET": {function: "workflow_metrics", readOnly: true, demo: `{"case_minutes_median":null,"cases_cancelled":0,"cases_done":0,"steps":[]}`,
		args: func(r *http.Request) (erpwire.Row, error) {
			args, err := workflowKeyArgs(r)
			if err != nil {
				return nil, err
			}
			query := r.URL.Query()
			from, fromErr := time.Parse(time.DateOnly, query.Get("from"))
			to, toErr := time.Parse(time.DateOnly, query.Get("to"))
			if fromErr != nil || toErr != nil || to.Before(from) {
				return nil, erpwire.ErrBadArguments
			}
			args["p_from"], args["p_to"] = from.Format(time.DateOnly), to.Format(time.DateOnly)
			return args, nil
		}}},
}

func invalidWorkflowInput(code string) error {
	return &rpcutil.Refusal{Status: http.StatusUnprocessableEntity, Code: code}
}

// workflowID accepts only the plain form: PostgreSQL has no urn:uuid:.
func workflowID(id string) bool { return len(id) == 36 && uuid.Validate(id) == nil }

func workflowText(text string, maxRunes int) bool {
	clean, ok := rpcutil.CleanText(text, maxRunes, true)
	return ok && clean == text
}

// workflowObject reports a JSON object PostgreSQL can store: jsonb has no NUL character.
func workflowObject(raw json.RawMessage) bool {
	return bytes.HasPrefix(raw, []byte("{")) && !bytes.Contains(raw, []byte(`\u0000`))
}

func noWorkflowArgs(*http.Request) (erpwire.Row, error) { return erpwire.Row{}, nil }

func workflowKeyArgs(r *http.Request) (erpwire.Row, error) {
	key := r.URL.Query().Get("key")
	if !workflowKeyPattern.MatchString(key) {
		return nil, erpwire.ErrBadArguments
	}
	return erpwire.Row{"p_key": key}, nil
}

func workCheckArgs(r *http.Request) (erpwire.Row, error) {
	var in struct {
		ID      string          `json:"id"`
		NotDone json.RawMessage `json:"not_done"`
		Attempt int32           `json:"attempt"`
	}
	if rpcutil.DecodeJSON(r, 1024, &in) != nil || !workflowID(in.ID) || in.Attempt < 0 {
		return nil, erpwire.ErrBadArguments
	}
	switch string(in.NotDone) {
	case "", "true", "false":
		return erpwire.Row{"p_id": in.ID, "p_not_done": string(in.NotDone) == "true", "p_attempt": in.Attempt}, nil
	default:
		return nil, erpwire.ErrBadArguments
	}
}

// workArgs reads the item and the attempt displayed to the caller. needs and may name the required and optional fields.
func workArgs(needs, may string) func(*http.Request) (erpwire.Row, error) {
	return func(r *http.Request) (erpwire.Row, error) {
		var in struct {
			ID      string `json:"id"`
			Outcome string `json:"outcome"`
			Reason  string `json:"reason"`
			Attempt int32  `json:"attempt"`
		}
		if rpcutil.DecodeJSON(r, 1024, &in) != nil || !workflowID(in.ID) || in.Attempt < 0 {
			return nil, erpwire.ErrBadArguments
		}
		args := erpwire.Row{"p_id": in.ID, "p_attempt": in.Attempt}
		for name, value := range map[string]string{"p_outcome": in.Outcome, "p_reason": in.Reason} {
			if value == "" && name != needs {
				continue
			}
			if name != needs && name != may || !workflowText(value, 100) {
				return nil, erpwire.ErrBadArguments
			}
			args[name] = value
		}
		return args, nil
	}
}

func caseArgs(r *http.Request) (erpwire.Row, error) {
	var in struct {
		Key       string          `json:"key"`
		Reference string          `json:"reference"`
		SiteCode  *string         `json:"site_code"`
		Facts     json.RawMessage `json:"facts"`
		EventKey  string          `json:"event_key"`
	}
	if rpcutil.DecodeJSON(r, 4096, &in) != nil || !workflowKeyPattern.MatchString(in.Key) || !workflowText(in.EventKey, 200) ||
		in.SiteCode != nil && !workflowText(*in.SiteCode, 64) {
		return nil, erpwire.ErrBadArguments
	}
	if !workflowReferencePattern.MatchString(in.Reference) {
		return nil, invalidWorkflowInput("invalid_reference")
	}
	if len(in.Facts) == 0 || string(in.Facts) == "null" {
		in.Facts = json.RawMessage(`{}`)
	}
	if !workflowObject(in.Facts) {
		return nil, invalidWorkflowInput("invalid_facts")
	}
	return erpwire.Row{"p_key": in.Key, "p_reference": in.Reference, "p_site_code": nullableText(in.SiteCode), "p_facts": in.Facts, "p_event_key": in.EventKey}, nil
}

func draftArgs(r *http.Request) (erpwire.Row, error) {
	var in struct {
		Key           string          `json:"key"`
		Definition    json.RawMessage `json:"definition"`
		BaseVersionID *string         `json:"base_version_id"`
	}
	// A definition may hold 64 KiB; the rest is the envelope.
	if rpcutil.DecodeJSON(r, 65<<10, &in) != nil || !workflowKeyPattern.MatchString(in.Key) || in.BaseVersionID != nil && !workflowID(*in.BaseVersionID) {
		return nil, erpwire.ErrBadArguments
	}
	if !workflowObject(in.Definition) {
		return nil, invalidWorkflowInput("invalid_definition")
	}
	return erpwire.Row{"p_key": in.Key, "p_definition": in.Definition, "p_base_version_id": nullableText(in.BaseVersionID)}, nil
}

func versionArgs(r *http.Request) (erpwire.Row, error) {
	var in struct {
		VersionID string `json:"version_id"`
	}
	if rpcutil.DecodeJSON(r, 1024, &in) != nil || !workflowID(in.VersionID) {
		return nil, erpwire.ErrBadArguments
	}
	return erpwire.Row{"p_version_id": in.VersionID}, nil
}

func nullableText(text *string) any {
	if text == nil {
		return nil
	}
	return *text
}

func (rt *daemonRuntime) registerWorkflowRoutes(routes map[string]http.Handler, nowFn func() time.Time) {
	for path, methods := range workflowRoutes {
		routes["/api/v2/workflow/"+path] = rt.handleWorkflow(nowFn, methods)
	}
}

func (rt *daemonRuntime) handleWorkflow(nowFn func() time.Time, methods map[string]workflowRoute) http.HandlerFunc {
	allowed := []string{}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if _, ok := methods[method]; ok {
			allowed = append(allowed, method)
		}
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, allowed...) {
			return
		}
		now := nowFn()
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
		if !ok {
			return
		}
		route := methods[r.Method]
		args, err := route.args(r)
		var answer json.RawMessage
		if err == nil {
			args["p_org_id"] = actor.OrgID()
			answer, err = rt.callWorkflow(ctx, actor, route, r.Method, args)
		}
		if err != nil {
			rpcutil.WriteError(w, workflowError(err))
			return
		}
		if route.function == "my_work" || route.function == "team_work" {
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"items": answer, "as_of": now.UTC()})
			return
		}
		rpcutil.WriteJSON(w, http.StatusOK, answer)
	}
}

func (rt *daemonRuntime) callWorkflow(ctx context.Context, actor erpwire.Actor, route workflowRoute, method string, args erpwire.Row) (json.RawMessage, error) {
	if !rt.hospitalOn() && args["p_key"] == hospitalWorkflow {
		return nil, &rpcutil.Refusal{Status: http.StatusNotFound, Code: "work_not_found"}
	}
	switch {
	case rt.erpStore == nil:
		return nil, erpwire.ErrAuthUnavailable
	case rt.memERP != nil && route.demo != "":
		return json.RawMessage(route.demo), nil
	case rt.memERP != nil && method == http.MethodGet:
		return nil, &rpcutil.Refusal{Status: http.StatusNotFound, Code: "work_not_found"}
	case rt.memERP != nil:
		return nil, &rpcutil.Refusal{Status: http.StatusServiceUnavailable, Code: "workflow_needs_database"}
	}
	var answer json.RawMessage
	var err error
	if route.readOnly {
		err = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) (err error) {
			answer, err = tx.ReadRPC(ctx, route.function, args)
			return err
		})
	} else {
		err = rpcutil.WriteRetry(ctx, rt.erpStore, actor, func(tx erpwire.WriteTx) (err error) {
			answer, err = tx.Command(ctx, route.function, args)
			return err
		})
	}
	if err == nil && !rt.hospitalOn() && slices.Contains([]string{"workflow_setup", "start_options", "workflow_today"}, route.function) {
		return withoutHospitalWorkflow(answer)
	}
	return answer, err
}

// workflowError turns a refusal on the contract's list into its status and code. Every other error is left
// to the generic answer, so database text never reaches the client.
func workflowError(err error) error {
	var db interface {
		SQLState() string
		BusinessMessage() string
	}
	if !errors.As(err, &db) {
		return err
	}
	code := db.BusinessMessage()
	if state, ok := erpcore.WorkflowRefusals[code]; ok && state == db.SQLState() {
		return &rpcutil.Refusal{Status: map[string]int{"P0002": 404, "42501": 403, "55000": 409, "22023": 422}[state], Code: code}
	}
	if rpcutil.SerializationFailure(err) {
		return &rpcutil.Refusal{Status: http.StatusConflict, Code: "work_changed"}
	}
	return err
}

// runLateWorkPoller alerts on overdue work until ctx ends. It has its own loop, so neither it nor the
// reminder poller can hold the other up.
func (rt *daemonRuntime) runLateWorkPoller(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		err := rt.asDBRole(ctx, "ai_action_worker", func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "select public.fire_late_work()")
			return err
		})
		if err != nil && ctx.Err() == nil {
			reason := "database unavailable"
			var db *pgconn.PgError
			if errors.As(err, &db) {
				reason = "SQLSTATE " + db.Code // the message could quote a reference
			}
			log.Printf("late work: %s", reason)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
