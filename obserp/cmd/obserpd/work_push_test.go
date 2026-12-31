package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpcore"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

func TestWorkPushHTTP(t *testing.T) {
	token := strings.Repeat("a7", 32)
	valid := `{"session_id":"` + workflowTestID + `","device_token":"` + token + `","language":"th","topic":"org.boombignose.bbnMobile.app","environment":"sandbox"}`
	actor := compatTestActor(t, erpTestNow, "work:access", "notifications:access")
	clock := func() time.Time { return erpTestNow }
	store := &workflowStore{}
	who := actor
	rt := &daemonRuntime{erpStore: store, actorResolver: func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), who, nil
	}}
	routes := map[string]http.Handler{}
	if worker := rt.registerWorkPush(routes, clock); worker != nil || routes[workPushPath] == nil {
		t.Fatal("an offline runtime must register the endpoint without starting a worker")
	}
	handler := routes[workPushPath]
	call := func(method, body string, want int, expectedCall string, headers ...string) {
		t.Helper()
		store.calls = nil
		req := httptest.NewRequest(method, workPushPath, strings.NewReader(body))
		req = req.WithContext(kernel.WithSession(req.Context(), kernel.SessionTokens{AccessToken: "fixture", SessionID: workflowTestID, UserID: who.UserID()}))
		for i := 0; i < len(headers); i += 2 {
			req.Header.Add(headers[i], headers[i+1])
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want || strings.Join(store.calls, ",") != expectedCall {
			t.Fatalf("%s: status %d, calls %v, want %d and %q", method, rec.Code, store.calls, want, expectedCall)
		}
		if strings.Contains(rec.Body.String(), token) || strings.Contains(rec.Body.String(), actor.OrgID()) ||
			rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("sensitive response or cacheable status")
		}
		if want == 200 {
			var status map[string]any
			if json.Unmarshal(rec.Body.Bytes(), &status) != nil || len(status) != 3 ||
				status["registered"] != (store.answer == "true") || status["configured"] != (status["environment"] == "sandbox") ||
				store.args()["p_org_id"] != actor.OrgID() {
				t.Fatal("invalid registration response or foreign workspace")
			}
		}
	}
	store.answer = "false"
	call("GET", "", 200, "read workflow_push_registered")
	call("POST", valid, 503, "")
	call("DELETE", "", 200, "write unregister_workflow_push")
	handler = rt.handleWorkPush(clock, "sandbox")
	call("PUT", "", 405, "")
	for _, body := range []string{
		"", "null", valid + "{}",
		strings.Replace(valid, token, strings.Repeat("a", 65), 1),
		strings.Replace(valid, token, strings.Repeat("b", 202), 1),
		strings.Replace(valid, token, strings.ToUpper(token), 1),
		strings.Replace(valid, "sandbox", "production", 1),
		strings.Replace(valid, "Mobile.app", "Mobile.other", 1),
		strings.Replace(valid, `"th"`, `"xx"`, 1),
		strings.TrimSuffix(valid, "}") + `,"org_id":"elsewhere"}`,
	} {
		call("POST", body, 400, "")
	}
	call("DELETE", valid, 400, "")
	call("GET", "", 409, "", rpcutil.OperatingOrgHeader, workflowTestOrg)
	call("POST", valid, 409, "", rpcutil.OperatingSiteHeader, "stale")
	call("POST", strings.Replace(valid, workflowTestID, workflowTestEvent, 1), 409, "")
	call("POST", strings.Replace(valid, workflowTestID, "", 1), 409, "")
	who = erpwire.Actor{}
	call("GET", "", 401, "")
	who = businessTestActor(t, "ward_nurse", workflowTestID, workflowTestOrg, "work:access notifications:access")
	for _, method := range []string{"GET", "POST", "DELETE"} {
		call(method, "", 403, "")
	}
	who = compatTestActor(t, erpTestNow, "work:access")
	call("POST", valid, 403, "")
	call("DELETE", "", 200, "write unregister_workflow_push")
	who = actor
	store.answer = "true"
	call("POST", valid, 200, "write register_mobile_push")
	args := store.args()
	if len(args) != 4 || args["p_language"] != "th" || args["p_device_token"] != token || args["p_environment"] != "sandbox" {
		t.Fatal("did not bind the validated registration to the server's environment")
	}
	call("GET", "", 200, "read workflow_push_registered")
	store.answer = `{"token":"` + token + `"}`
	call("GET", "", 503, "read workflow_push_registered")
	store.errs = []error{erpcore.ErrConflict}
	call("POST", valid, 409, "write register_mobile_push")
	store.errs = []error{errors.New(token)}
	call("GET", "", 500, "read workflow_push_registered")
}

func TestWorkPushOutcomes(t *testing.T) {
	token := strings.Repeat("ab", 36)
	calls := 0
	result := "delivered"
	var failure error
	worker := &workPushWorker{environment: "production", send: func(_ context.Context, device, lang, event string) (string, error) {
		calls++
		if device != token || lang != "en" || !strings.HasPrefix(event, "work_") {
			t.Fatal("unexpected delivery")
		}
		return result, failure
	}}
	for _, event := range []string{"work_queued", "work_assigned", "work_late", "work_cancelled", "work_moved"} {
		if worker.outcome(t.Context(), token, "en", event) != "delivered" {
			t.Fatal("valid workflow alert rejected")
		}
	}
	for _, event := range []string{"chat_message", "new_sign_in", "hr_request_changed", "work_approval_requested", "unknown"} {
		if worker.outcome(t.Context(), token, "en", event) != "cancelled" {
			t.Fatal("non-workflow alert accepted")
		}
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if worker.outcome(ctx, token, "en", "work_queued") != "retry" ||
		worker.outcome(t.Context(), token, "xx", "work_queued") != "retry" || calls != 5 {
		t.Fatal("invalid destination reached the sender")
	}
	for _, tc := range []struct {
		got, want string
		err       error
	}{
		{"invalid_device", "invalid_device", nil}, {"retry", "retry", nil}, {"unknown", "retry", nil},
		{"invalid_device", "retry", errors.New(token)}, {"delivered", "retry", errors.New(token)},
	} {
		result, failure = tc.got, tc.err
		if worker.outcome(t.Context(), token, "en", "work_queued") != tc.want {
			t.Fatal("unsafe provider outcome")
		}
	}
}
