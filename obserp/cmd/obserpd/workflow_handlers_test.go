package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	workflowTestID    = "c5160000-0000-4000-8000-000000000001"
	workflowTestOrg   = "c5160000-0000-4000-8000-000000000002"
	workflowTestEvent = "c5160000-0000-4000-8000-000000000003"
)

// workflowStore records each database call and fails as told: errs[i] answers call i, the last one repeats.
type workflowStore struct {
	recordingStore
	calls  []string // "read my_work" or "write take_work"
	orgs   []string // the organization of the actor each transaction ran as
	errs   []error
	answer string
}

func (s *workflowStore) Read(_ context.Context, actor erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return s.run("read ", actor, func(tx *recordingTx) error { return fn(tx) })
}

func (s *workflowStore) Write(_ context.Context, actor erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	return s.run("write ", actor, func(tx *recordingTx) error { return fn(tx) })
}

func (s *workflowStore) run(kind string, actor erpwire.Actor, fn func(*recordingTx) error) error {
	s.lastRPCName, s.lastCommandName = "", ""
	s.rpcResponse, s.commandResponse = json.RawMessage(s.answer), json.RawMessage(s.answer)
	if err := fn(&recordingTx{s: &s.recordingStore}); err != nil {
		return err
	}
	s.calls = append(s.calls, kind+s.lastRPCName+s.lastCommandName)
	s.orgs = append(s.orgs, actor.OrgID())
	if len(s.errs) == 0 {
		return nil
	}
	return s.errs[min(len(s.calls), len(s.errs))-1]
}

func (s *workflowStore) args() erpwire.Row {
	if strings.HasPrefix(s.calls[len(s.calls)-1], "read ") {
		return s.lastRPCArgs
	}
	return s.lastCommandArgs
}

func callWorkflow(t *testing.T, store erpwire.Store, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	actor := businessTestActor(t, "ward_nurse", workflowTestID, workflowTestOrg, "work:access notifications:access")
	rt := &daemonRuntime{env: daemonEnv{Hospital: "1"}, erpStore: store, actorResolver: func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), actor, nil
	}}
	routes := map[string]http.Handler{}
	rt.registerWorkflowRoutes(routes, func() time.Time { return erpTestNow })
	route, _, _ := strings.Cut(path, "?")
	handler := routes["/api/v2/workflow/"+route]
	if handler == nil {
		t.Fatalf("%s is not registered", route)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(method, "/api/v2/workflow/"+path, strings.NewReader(body)))
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("%s %s Cache-Control = %q", method, path, got)
	}
	return rec
}

// workflowCalls is one good request for every route of the contract.
var workflowCalls = []struct {
	method, path, body, call string
	args                     erpwire.Row
}{
	{"GET", "my-work", "", "read my_work", erpwire.Row{"p_team": false}},
	{"GET", "my-work?team=1", "", "read my_work", erpwire.Row{"p_team": true}},
	{"POST", "work/take", `{"id":"` + workflowTestID + `","attempt":1}`, "write take_work", erpwire.Row{"p_id": workflowTestID, "p_attempt": int32(1)}},
	{"POST", "work/release", `{"id":"` + workflowTestID + `","attempt":1}`, "write release_work", erpwire.Row{"p_id": workflowTestID, "p_attempt": int32(1), "p_not_done": false}},
	{"POST", "work/release", `{"id":"` + workflowTestID + `","attempt":2,"not_done":true}`, "write release_work", erpwire.Row{"p_id": workflowTestID, "p_attempt": int32(2), "p_not_done": true}},
	{"POST", "work/release", `{"id":"` + workflowTestID + `","not_done":false}`, "write release_work", erpwire.Row{"p_id": workflowTestID, "p_attempt": int32(0), "p_not_done": false}},
	{"POST", "work/return", `{"id":"` + workflowTestID + `","attempt":1}`, "write return_work", erpwire.Row{"p_id": workflowTestID, "p_attempt": int32(1)}},
	{"POST", "work/finish", `{"id":"` + workflowTestID + `","outcome":"done"}`, "write finish_work", erpwire.Row{"p_id": workflowTestID, "p_outcome": "done", "p_attempt": int32(0)}},
	{"POST", "work/finish", `{"id":"` + workflowTestID + `","outcome":"send_back","reason":"wrong_amount","attempt":1}`, "write finish_work",
		erpwire.Row{"p_id": workflowTestID, "p_outcome": "send_back", "p_reason": "wrong_amount", "p_attempt": int32(1)}},
	{"POST", "work/problem", `{"id":"` + workflowTestID + `","reason":"system_down","attempt":1}`, "write report_work_problem", erpwire.Row{"p_id": workflowTestID, "p_reason": "system_down", "p_attempt": int32(1)}},
	{"GET", "start-options", "", "write start_options", erpwire.Row{}},
	{"POST", "cases", `{"key":"discharge","reference":"AN-67/001","site_code":"DGH9","facts":{"insured":true},"event_key":"e1"}`, "write start_case",
		erpwire.Row{"p_key": "discharge", "p_reference": "AN-67/001", "p_site_code": "DGH9", "p_facts": json.RawMessage(`{"insured":true}`), "p_event_key": "e1"}},
	{"POST", "cases", `{"key":"discharge","reference":"A","site_code":null,"event_key":"e1"}`, "write start_case",
		erpwire.Row{"p_key": "discharge", "p_reference": "A", "p_site_code": nil, "p_facts": json.RawMessage(`{}`), "p_event_key": "e1"}},
	{"GET", "cases", "", "read my_cases", erpwire.Row{}},
	{"POST", "cases/cancel", `{"id":"` + workflowTestID + `","reason":"wrong_number","progress":"none"}`, "write cancel_case",
		erpwire.Row{"p_case_id": workflowTestID, "p_reason": "wrong_number", "p_progress": "none"}},
	{"POST", "work/seen", `{"id":"` + workflowTestID + `"}`, "write confirm_cancelled_work", erpwire.Row{"p_id": workflowTestID}},
	{"POST", "work/seen", `{"id":"` + workflowTestID + `","event_id":"` + workflowTestEvent + `"}`, "write confirm_cancelled_work",
		erpwire.Row{"p_id": workflowTestID, "p_event_id": workflowTestEvent}},
	{"GET", "team", "", "read team_work", erpwire.Row{}},
	{"GET", "work/people?id=" + workflowTestID, "", "read hand_over_options", erpwire.Row{"p_id": workflowTestID}},
	{"POST", "work/pass", `{"id":"` + workflowTestID + `","to":"` + workflowTestOrg + `","holder":null}`, "write hand_over_work",
		erpwire.Row{"p_id": workflowTestID, "p_to": workflowTestOrg, "p_holder": nil, "p_attempt": int32(0)}},
	{"POST", "work/pass", `{"id":"` + workflowTestID + `","to":null,"holder":"` + workflowTestOrg + `","attempt":1}`, "write hand_over_work",
		erpwire.Row{"p_id": workflowTestID, "p_to": nil, "p_holder": workflowTestOrg, "p_attempt": int32(1)}},
	{"POST", "work/release-all", `{}`, "write release_all_work", erpwire.Row{}},
	{"POST", "work/undo", `{"id":"` + workflowTestID + `"}`, "write undo_work", erpwire.Row{"p_id": workflowTestID, "p_not_done": false, "p_attempt": int32(0)}},
	{"POST", "work/undo", `{"id":"` + workflowTestID + `","not_done":true,"attempt":1}`, "write undo_work", erpwire.Row{"p_id": workflowTestID, "p_not_done": true, "p_attempt": int32(1)}},
	{"POST", "work/reverse", `{"id":"` + workflowTestID + `"}`, "write reverse_work", erpwire.Row{"p_id": workflowTestID, "p_attempt": int32(0), "p_case_code": nil}},
	{"POST", "work/reverse", `{"id":"` + workflowTestID + `","reason":"not_done","attempt":2}`, "write reverse_work", erpwire.Row{"p_id": workflowTestID, "p_reason": "not_done", "p_attempt": int32(2), "p_case_code": nil}},
	{"POST", "work/reverse", `{"id":"` + workflowTestID + `","case_code":"a0B2c3D4","reason":"not_done","attempt":1}`, "write reverse_work", erpwire.Row{"p_id": workflowTestID, "p_reason": "not_done", "p_attempt": int32(1), "p_case_code": "a0B2c3D4"}},
	{"GET", "setup", "", "write workflow_setup", erpwire.Row{}},
	{"GET", "draft?key=discharge", "", "write workflow_draft", erpwire.Row{"p_key": "discharge"}},
	{"POST", "draft", `{"key":"discharge","definition":{"steps":[]},"base_version_id":"` + workflowTestID + `"}`, "write save_workflow_draft",
		erpwire.Row{"p_key": "discharge", "p_definition": json.RawMessage(`{"steps":[]}`), "p_base_version_id": workflowTestID}},
	{"POST", "draft", `{"key":"discharge","definition":{},"base_version_id":null}`, "write save_workflow_draft",
		erpwire.Row{"p_key": "discharge", "p_definition": json.RawMessage(`{}`), "p_base_version_id": nil}},
	{"POST", "test", `{"version_id":"` + workflowTestID + `"}`, "write test_workflow", erpwire.Row{"p_version_id": workflowTestID}},
	{"POST", "publish", `{"version_id":"` + workflowTestID + `"}`, "write publish_workflow", erpwire.Row{"p_version_id": workflowTestID}},
	{"POST", "discard", `{"version_id":"` + workflowTestID + `"}`, "write discard_workflow_draft", erpwire.Row{"p_version_id": workflowTestID}},
	{"POST", "pause", `{"key":"discharge","paused":true}`, "write pause_workflow", erpwire.Row{"p_key": "discharge", "p_paused": true}},
	{"POST", "pause", `{"key":"discharge","paused":true,"reason":"system_down"}`, "write pause_workflow",
		erpwire.Row{"p_key": "discharge", "p_paused": true, "p_reason": "system_down"}},
	{"GET", "live?key=discharge", "", "read workflow_live", erpwire.Row{"p_key": "discharge"}},
	{"GET", "today", "", "read workflow_today", erpwire.Row{}},
	{"GET", "metrics?key=discharge&from=2026-12-01&to=2026-12-20", "", "read workflow_metrics",
		erpwire.Row{"p_key": "discharge", "p_from": "2026-12-01", "p_to": "2026-12-20"}},
}

func TestWorkflowRoutesCallTheirFunctionAsTheActor(t *testing.T) {
	t.Parallel()
	for _, tc := range workflowCalls {
		store := &workflowStore{answer: `{"marker":1}`}
		rec := callWorkflow(t, store, tc.method, tc.path, tc.body)
		want := maps.Clone(tc.args)
		want["p_org_id"] = workflowTestOrg
		if rec.Code != 200 || !slices.Equal(store.calls, []string{tc.call}) || store.orgs[0] != workflowTestOrg || !reflect.DeepEqual(store.args(), want) {
			t.Errorf("%s %s = %d %s, calls %v args %v, want %s %v", tc.method, tc.path, rec.Code, rec.Body, store.calls, store.lastCommandArgs, tc.call, want)
		}
		wantBody := `{"marker":1}`
		if strings.HasPrefix(tc.path, "my-work") || tc.path == "team" {
			wantBody = `{"as_of":"` + erpTestNow.UTC().Format(time.RFC3339Nano) + `","items":{"marker":1}}`
		}
		if got := strings.TrimSpace(rec.Body.String()); got != wantBody {
			t.Errorf("%s %s body = %s, want %s", tc.method, tc.path, got, wantBody)
		}
	}
}

func TestWorkflowRefusalsReachTheClientOnlyFromTheList(t *testing.T) {
	t.Parallel()
	secret := "relation work_items AN-67/001"
	for _, tc := range []struct {
		state, message string
		status         int
		code           string
	}{
		{"P0002", "work_not_found", 404, "work_not_found"},
		{"42501", "work_forbidden", 403, "work_forbidden"},
		{"55000", "work_already_taken", 409, "work_already_taken"},
		{"55000", "work_changed", 409, "work_changed"},
		{"55000", "draft_changed", 409, "draft_changed"},
		{"55000", "workflow_paused", 409, "workflow_paused"},
		{"55000", "case_in_progress", 409, "case_in_progress"},
		{"55000", "case_money_taken", 409, "case_money_taken"},
		{"55000", "undo_too_late", 409, "undo_too_late"},
		{"55000", "next_finished", 409, "next_finished"},
		{"55000", "settle_later_work", 409, "settle_later_work"},
		{"55000", "patient_released", 409, "patient_released"},
		{"22023", "own_reversal", 422, "own_reversal"},
		{"22023", "undo_unconfirmed", 422, "undo_unconfirmed"},
		{"22023", "invalid_person", 422, "invalid_person"},
		{"22023", "work_decided_elsewhere", 422, "work_decided_elsewhere"},
		{"22023", "invalid_outcome", 422, "invalid_outcome"},
		{"22023", "invalid_reason", 422, "invalid_reason"},
		{"22023", "invalid_reference", 422, "invalid_reference"},
		{"22023", "invalid_facts", 422, "invalid_facts"},
		{"22023", "invalid_definition", 422, "invalid_definition"},
		{"22023", "workflow_untested", 422, "workflow_untested"},
		{"22023", "workflow_incomplete", 422, "workflow_incomplete"},
		{"22023", "own_change", 422, "own_change"},
		{"22023", "own_recheck", 422, "own_recheck"},
		// The right code under the wrong state, another function's message and unknown text stay generic.
		{"22023", "work_not_found", 500, "internal_error"},
		{"22023", "settle_later_work", 500, "internal_error"},
		{"P0002", "Product unavailable", 500, "internal_error"},
		{"P0001", secret, 500, "internal_error"},
		{"55000", secret, 500, "internal_error"},
		{"", "", 500, "internal_error"},
	} {
		for _, call := range []struct{ method, path, body string }{
			{"POST", "work/take", `{"id":"` + workflowTestID + `"}`}, {"GET", "my-work", ""},
		} {
			store := &workflowStore{answer: `{}`, errs: []error{&stubLeaveDBError{state: tc.state, business: tc.message}}}
			rec := callWorkflow(t, store, call.method, call.path, call.body)
			if got := strings.TrimSpace(rec.Body.String()); rec.Code != tc.status || got != `{"error":"`+tc.code+`"}` {
				t.Errorf("%s %s (%s, %s) = %d %s, want %d %s", call.method, call.path, tc.state, tc.message, rec.Code, got, tc.status, tc.code)
			}
		}
	}
	store := &workflowStore{answer: `{}`, errs: []error{erpwire.ErrForbidden}}
	if rec := callWorkflow(t, store, "GET", "setup", ""); rec.Code != 403 || !strings.Contains(rec.Body.String(), `"forbidden"`) {
		t.Errorf("plain forbidden = %d %s", rec.Code, rec.Body)
	}
}

// Requests run at repeatable read: whoever loses a race is rolled back and must run again to see who won.
func TestWorkflowWriteRunsAgainAfterLosingARace(t *testing.T) {
	t.Parallel()
	lost := &stubLeaveDBError{state: "40001"}
	body := `{"id":"` + workflowTestID + `"}`
	store := &workflowStore{answer: `{}`, errs: []error{lost, &stubLeaveDBError{state: "55000", business: "work_already_taken"}}}
	if rec := callWorkflow(t, store, "POST", "work/take", body); rec.Code != 409 || !strings.Contains(rec.Body.String(), `"work_already_taken"`) || len(store.calls) != 2 {
		t.Errorf("lost once = %d %s after %d calls", rec.Code, rec.Body, len(store.calls))
	}
	store = &workflowStore{answer: `{}`, errs: []error{lost}}
	if rec := callWorkflow(t, store, "POST", "work/take", body); rec.Code != 409 || !strings.Contains(rec.Body.String(), `"work_changed"`) || len(store.calls) != 3 {
		t.Errorf("lost every time = %d %s after %d calls", rec.Code, rec.Body, len(store.calls))
	}
}

func TestWorkflowRefusesBadRequestsBeforeTheDatabase(t *testing.T) {
	t.Parallel()
	id := `"id":"` + workflowTestID + `"`
	for _, tc := range []struct {
		method, path, body string
		status             int
		code               string
	}{
		{"POST", "work/take", `{` + id + `,"role":"owner"}`, 400, "bad_request"},
		{"POST", "work/take", `{` + id + `,"outcome":"` + strings.Repeat("x", 2000) + `"}`, 400, "bad_request"},
		{"POST", "work/take", `{` + id + `}{}`, 400, "bad_request"},
		{"POST", "work/take", `{"id":"1"}`, 400, "bad_request"},
		{"POST", "work/take", `{"id":"urn:uuid:` + workflowTestID + `"}`, 400, "bad_request"},
		{"POST", "work/take", `{` + id + `,"outcome":"done"}`, 400, "bad_request"},
		{"POST", "work/finish", `{` + id + `}`, 400, "bad_request"},
		{"POST", "work/finish", `{` + id + `,"outcome":"a\u0000"}`, 400, "bad_request"},
		{"POST", "work/finish", `{` + id + `,"reason":"other"}`, 400, "bad_request"},
		{"POST", "work/take", `{` + id + `,"reason":"other"}`, 400, "bad_request"},
		{"POST", "work/problem", `{` + id + `}`, 400, "bad_request"},
		{"GET", "my-work?team=yes", "", 400, "bad_request"},
		{"POST", "cases", `{"key":"discharge","reference":"AN1","event_key":"e","org_id":"` + workflowTestID + `"}`, 400, "bad_request"},
		{"POST", "cases", `{"key":"Not A Key","reference":"AN1","event_key":"e"}`, 400, "bad_request"},
		{"POST", "cases", `{"key":"discharge","reference":"AN1"}`, 400, "bad_request"},
		{"POST", "cases", `{"key":"discharge","reference":"AN1","site_code":"","event_key":"e"}`, 400, "bad_request"},
		{"POST", "cases", `{"key":"discharge","reference":"นาย สมชาย ใจดี","event_key":"e"}`, 422, "invalid_reference"},
		{"POST", "cases", `{"key":"discharge","reference":"AN1\n","event_key":"e"}`, 422, "invalid_reference"},
		{"POST", "cases", `{"key":"discharge","reference":"` + strings.Repeat("9", 41) + `","event_key":"e"}`, 422, "invalid_reference"},
		{"POST", "cases", `{"key":"discharge","reference":"AN1","facts":[true],"event_key":"e"}`, 422, "invalid_facts"},
		{"POST", "cases/cancel", `{` + id + `,"reason":"wrong_number"}`, 400, "bad_request"},
		{"POST", "cases/cancel", `{` + id + `,"progress":"none"}`, 400, "bad_request"},
		{"POST", "cases/cancel", `{"id":"1","reason":"died","progress":"none"}`, 400, "bad_request"},
		{"POST", "cases/cancel", `{` + id + `,"reason":"died","progress":"none","note":"free text"}`, 400, "bad_request"},
		{"POST", "work/seen", `{` + id + `,"reason":"other"}`, 400, "bad_request"},
		{"POST", "work/seen", `{` + id + `,"event_id":null}`, 400, "bad_request"},
		{"POST", "work/seen", `{` + id + `,"event_id":""}`, 400, "bad_request"},
		{"POST", "work/seen", `{` + id + `,"event_id":"urn:uuid:` + workflowTestEvent + `"}`, 400, "bad_request"},
		{"GET", "work/people", "", 400, "bad_request"},
		{"POST", "work/pass", `{` + id + `,"to":"1","holder":null}`, 400, "bad_request"},
		{"POST", "work/pass", `{` + id + `,"to":null,"holder":"1"}`, 400, "bad_request"},
		{"POST", "work/release-all", `{` + id + `}`, 400, "bad_request"},
		{"POST", "work/release-all", `{"not_done":true}`, 400, "bad_request"},
		{"POST", "work/release", `{` + id + `,"not_done":"true"}`, 400, "bad_request"},
		{"POST", "work/release", `{` + id + `,"not_done":null}`, 400, "bad_request"},
		{"POST", "work/release", `{` + id + `,"not_done":true,"reason":"yes"}`, 400, "bad_request"},
		{"POST", "work/release", `{` + id + `,"attempt":-1}`, 400, "bad_request"},
		{"POST", "work/undo", `{` + id + `,"not_done":"yes"}`, 400, "bad_request"},
		{"POST", "work/undo", `{` + id + `,"attempt":-1}`, 400, "bad_request"},
		{"POST", "work/reverse", `{` + id + `,"attempt":-1}`, 400, "bad_request"},
		{"POST", "work/reverse", `{` + id + `,"case_code":"1234567"}`, 400, "bad_request"},
		{"POST", "work/reverse", `{` + id + `,"case_code":"123456789"}`, 400, "bad_request"},
		{"POST", "work/reverse", `{` + id + `,"case_code":"1234567G"}`, 400, "bad_request"},
		{"POST", "work/reverse", `{` + id + `,"case_code":null}`, 400, "bad_request"},
		{"POST", "work/reverse", `{` + id + `,"case_code":12345678}`, 400, "bad_request"},
		{"POST", "work/take", `{` + id + `,"case_code":"12345678"}`, 400, "bad_request"},
		{"POST", "work/finish", `{` + id + `,"outcome":"done","attempt":0.5}`, 400, "bad_request"},
		{"POST", "work/take", `{` + id + `,"attempt":-1}`, 400, "bad_request"},
		{"POST", "work/pass", `{` + id + `,"attempt":-1}`, 400, "bad_request"},
		{"POST", "work/seen", `{` + id + `,"attempt":1}`, 400, "bad_request"},
		{"GET", "draft", "", 400, "bad_request"},
		{"POST", "draft", `{"key":"discharge"}`, 422, "invalid_definition"},
		{"POST", "draft", `{"key":"discharge","definition":"x"}`, 422, "invalid_definition"},
		{"POST", "draft", `{"key":"discharge","definition":{"a":"\u0000"}}`, 422, "invalid_definition"},
		{"POST", "draft", `{"key":"discharge","definition":{},"base_version_id":"x"}`, 400, "bad_request"},
		{"POST", "draft", `{"key":"discharge","definition":{"a":"` + strings.Repeat("x", 70<<10) + `"}}`, 400, "bad_request"},
		{"POST", "test", `{}`, 400, "bad_request"},
		{"POST", "pause", `{"key":"discharge"}`, 400, "bad_request"},
		{"GET", "live?key=", "", 400, "bad_request"},
		{"GET", "metrics?key=discharge&from=2026-12-01", "", 400, "bad_request"},
		{"GET", "metrics?key=discharge&from=2026-12-02&to=2026-12-01", "", 400, "bad_request"},
		{"GET", "work/take", "", 405, "method_not_allowed"},
		{"POST", "my-work", `{}`, 405, "method_not_allowed"},
		{"DELETE", "draft?key=discharge", "", 405, "method_not_allowed"},
	} {
		store := &workflowStore{answer: `{}`}
		rec := callWorkflow(t, store, tc.method, tc.path, tc.body)
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != tc.status || got != `{"error":"`+tc.code+`"}` || len(store.calls) != 0 {
			t.Errorf("%s %s %.80s = %d %s (%v), want %d %s", tc.method, tc.path, tc.body, rec.Code, got, store.calls, tc.status, tc.code)
		}
	}
}

// Demo mode has no engine: reads are empty, writes say so, and every contract route is really mounted.
func TestWorkflowDemoModeIsEmptyAndRefusesWrites(t *testing.T) {
	t.Parallel()
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: &daemonEnv{Hospital: "1"}})
	client := &http.Client{}
	if res := doSameOriginReq(t, client, "GET", ts.URL, "/api/v2/workflow/my-work", nil, nil); res.StatusCode != 401 {
		t.Errorf("signed out = %d", res.StatusCode)
	}
	cookie := loginUserForFrontier(t, client, ts.URL, fixtureEmail, "test-sovereign-pass-2026!")
	want := map[string]string{
		"my-work": `"items":[]`, "start-options": `{"leads":false,"many_cases":false,"paused":[],"sites":[],"workflows":[]}`, "team": `"items":[]`, "setup": `{"workflows":[]}`, "cases": `{"cases":[]}`,
		"today": `{"approvals_waiting":0,"workflows":[]}`, "live": `{"cases_open":0,"steps":[],"stuck":[]}`, "metrics": `{"case_minutes_median":null,"cases_cancelled":0,"cases_done":0,"steps":[]}`,
	}
	for _, tc := range workflowCalls {
		var body any
		if tc.body != "" {
			body = json.RawMessage(tc.body)
		}
		res := doSameOriginReq(t, client, tc.method, ts.URL, "/api/v2/workflow/"+tc.path, body, cookie)
		raw := string(readAllClose(t, res))
		status, part := 503, `{"error":"workflow_needs_database"}`
		if route, _, _ := strings.Cut(tc.path, "?"); tc.method == "GET" {
			status, part = 200, want[route]
			if route == "draft" || route == "work/people" {
				status, part = 404, `{"error":"work_not_found"}`
			}
		}
		if res.StatusCode != status || !strings.Contains(raw, part) || res.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s = %d %s, want %d %s", tc.method, tc.path, res.StatusCode, raw, status, part)
		}
	}
}

// fakeWorkerDB speaks just enough of the PostgreSQL protocol for asDBRole: it records each statement and
// fails the ones fail names.
func fakeWorkerDB(t *testing.T, fail func(sql string) *pgproto3.ErrorResponse) (*pgxpool.Pool, func() []string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	var mu sync.Mutex
	var seen []string
	serve := func(conn net.Conn) {
		defer conn.Close()
		be := pgproto3.NewBackend(conn, conn)
		if _, err := be.ReceiveStartupMessage(); err != nil {
			return
		}
		be.Send(&pgproto3.AuthenticationOk{})
		be.Send(&pgproto3.ParameterStatus{Name: "client_encoding", Value: "UTF8"})
		be.Send(&pgproto3.ParameterStatus{Name: "standard_conforming_strings", Value: "on"})
		status := byte('I')
		for {
			be.Send(&pgproto3.ReadyForQuery{TxStatus: status})
			if be.Flush() != nil {
				return
			}
			msg, err := be.Receive()
			query, ok := msg.(*pgproto3.Query)
			if err != nil || !ok {
				return
			}
			mu.Lock()
			seen = append(seen, query.String)
			mu.Unlock()
			switch {
			case strings.HasPrefix(query.String, "begin"):
				status = 'T'
			case query.String == "commit" || query.String == "rollback":
				status = 'I'
			}
			if refusal := fail(query.String); refusal != nil {
				status = 'E'
				be.Send(refusal)
				continue
			}
			be.Send(&pgproto3.CommandComplete{CommandTag: []byte("SELECT 0")})
		}
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serve(conn)
		}
	}()
	cfg, err := pgxpool.ParseConfig("postgres://worker@" + listener.Addr().String() + "/fake?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
}

// Not parallel: it captures the process log.
func TestLateWorkAndRemindersKeepGoingWhenBothFail(t *testing.T) {
	var logged bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(prev)
	pool, seen := fakeWorkerDB(t, func(sql string) *pgproto3.ErrorResponse {
		if strings.Contains(sql, "public.") {
			return &pgproto3.ErrorResponse{Severity: "ERROR", Code: "22P02", Message: `bad value "AN-67/001"`}
		}
		return nil
	})
	rt := &daemonRuntime{appPool: pool}
	ctx, cancel := context.WithCancel(t.Context())
	var pollers sync.WaitGroup
	pollers.Go(func() { rt.runReminderPoller(ctx, time.Millisecond) })
	pollers.Go(func() { rt.runLateWorkPoller(ctx, time.Millisecond) })
	count := func(part string) int {
		n := 0
		for _, sql := range seen() {
			if strings.Contains(sql, part) {
				n++
			}
		}
		return n
	}
	deadline := time.Now().Add(10 * time.Second)
	for count("public.fire_late_work()") < 3 || count("claim_report_deliveries") < 3 || count("due_ai_routines") < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("a poller stopped after an error: %v", seen())
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	pollers.Wait()
	if count(`set local role "ai_action_worker"`) < 9 {
		t.Errorf("a worker call ran outside its role: %v", seen())
	}
	late := slices.DeleteFunc(strings.Split(logged.String(), "\n"), func(line string) bool { return !strings.Contains(line, "late work") })
	if len(late) == 0 || strings.Contains(strings.Join(late, ""), "AN-67") || !strings.Contains(late[0], "22P02") {
		t.Errorf("late work log = %q, want the SQLSTATE and no database text", late)
	}
}
