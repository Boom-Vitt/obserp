package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
)

func TestG20FeedbackVoteTransfer(t *testing.T) {
	_, call, owner, _, _ := g20Daemon(t)
	const path = "/api/v2/ai/feedback"
	vote := func(message, reason, route string) {
		call(owner, "POST", path, erpwire.Row{"message_id": message, "helpful": reason == "", "reason_tag": reason, "route": route}, 200)
	}
	check := func(wantTotal int, key string) {
		t.Helper()
		total, count := 0, 0
		for _, raw := range call(owner, "GET", path+"/summary", nil, 200)["backlog"].([]any) {
			item := raw.(map[string]any)
			n := intValue(item["votes"])
			total += n
			if item["category"].(string)+"/"+item["route"].(string) == key {
				count = n
			}
		}
		if total != wantTotal || count != 1 {
			t.Errorf("total votes = %d, want %d, %s votes = %d, want 1", total, wantTotal, key, count)
		}
	}
	vote("m1", "too_slow", "chat")
	vote("m2", "too_slow", "chat")
	vote("m1", "", "chat")
	check(1, "too_slow/chat")
	vote("m1", "too_slow", "chat")
	vote("m1", "ui_confusing", "chat")
	check(2, "ui_confusing/chat")
	vote("m1", "ui_confusing", "kb")
	vote("m1", "ui_confusing", "kb")
	check(2, "ui_confusing/kb")
	vote("m1", "wrong_data", "kb")
	check(1, "too_slow/chat")
}

func TestG20Speed(t *testing.T) {
	_, call, owner, _, _ := g20Daemon(t)
	const base = "/api/v2/ai/analytics/"
	key := "erp_report_lookup"
	call(owner, "PUT", base+"baselines", erpwire.Row{"workflow_key": key, "baseline_p50_sec": 360, "baseline_clicks": 10, "source_kind": "org_reported"}, 200)
	speed := func() map[string]any { return call(owner, "GET", base+"speed?days=30", nil, 200) }
	event := erpwire.Row{"workflow_key": key, "duration_ms": 60000, "human_edit_ms": 30000, "click_count": 2, "rework_count": 1, "first_pass_success": true, "mode": "obserp_ai", "bot_version": 2}
	for range 9 {
		call(owner, "POST", base+"events", event, 201)
	}
	if out := speed(); out["headline_speedup_x"] != nil || out["min_samples_met"] != false {
		t.Fatal("low confidence headline")
	}
	call(owner, "POST", base+"events", event, 201)
	out := speed()
	// Ten tasks save 360 - 60 - 30 - 60 seconds each. A retry isn't first-pass.
	if out["net_time_saved_hours"] != 0.58 || out["first_pass_rate_pct"] != float64(0) || out["headline_speedup_x"] != 2.4 || len(out["workflows"].([]any)) != 8 {
		t.Fatal(out)
	}
	event["prompt"] = "forbidden"
	call(owner, "POST", base+"events", event, 400)
}

func TestG20Feedback(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	owner := loginUserForFrontier(t, ts.Client(), ts.URL, fixtureEmail, "test-sovereign-pass-2026!")
	call := accountCaller(t, ts)
	const path = "/api/v2/ai/feedback"
	for i := 1; i <= 3; i++ {
		email := fmt.Sprintf("rating%d@test.local", i)
		addBotTestMember(t, rt, email, "Rating-Pass-2026!", "sales", []string{"assistant:access"})
		staff := loginUserForFrontier(t, ts.Client(), ts.URL, email, "Rating-Pass-2026!")
		call(staff, "GET", path+"/summary", nil, 403)
		if call(staff, "GET", path+"/survey/eligibility", nil, 200)["eligible"] != false {
			t.Fatal("too early")
		}
		for range 5 {
			call(staff, "POST", "/api/v2/ai/analytics/events", erpwire.Row{"workflow_key": "kb_policy_lookup", "duration_ms": 8345, "mode": "obserp_ai"}, 201)
		}
		if call(staff, "GET", path+"/survey/eligibility", nil, 200)["eligible"] != true {
			t.Fatal("expected invitation")
		}
		survey := erpwire.Row{"csat_score": i + 1, "speed_vs_traditional": 4, "anonymous": true, "comment": "Good"}
		call(staff, "POST", path+"/survey", survey, 201)
		if call(staff, "POST", path+"/survey", survey, 409)["error"] != "already_submitted" {
			t.Fatal("duplicate survey")
		}
		if call(staff, "GET", path+"/survey/eligibility", nil, 200)["eligible"] != false {
			t.Fatal("cooldown")
		}
		vote := erpwire.Row{"helpful": false, "reason_tag": "too_slow", "message_id": "first", "route": "chat", "device": "mobile"}
		for range 2 {
			call(staff, "POST", path, vote, 200)
		}
		vote["message_id"] = "second"
		vote["reason_tag"] = "wrong_data"
		vote["correction_note"] = "alice@example.org"
		call(staff, "POST", path, vote, 422)
		vote["correction_note"] = "Use the current policy"
		call(staff, "POST", path, vote, 200)
		summary := call(owner, "GET", path+"/summary", nil, 200)
		slices := summary["role_slices"].([]any)
		if i < 3 && len(slices) != 0 || i == 3 && len(slices) != 1 {
			t.Fatal("k-anonymity", summary)
		}
		item := summary["backlog"].([]any)[0].(map[string]any)
		if intValue(item["votes"]) != i || intValue(summary["csat_count"]) != i {
			t.Fatal("duplicate vote")
		}
		if i == 3 {
			call(owner, "PATCH", path+"/backlog/"+item["id"].(string), erpwire.Row{"status": "resolved"}, 200)
		}
	}
	if len(call(owner, "GET", "/api/v2/ai/data-factory/ingest?status=correction_needed", nil, 200)["items"].([]any)) != 3 {
		t.Fatal("correction queue")
	}
	rt.memERP.mu.RLock()
	defer rt.memERP.mu.RUnlock()
	for _, row := range rt.memERP.tables["user_satisfaction_surveys"] {
		if row["user_id"] != nil || len(stringValue(row["dedup_hash"])) != 64 {
			t.Fatal("anonymous identity")
		}
	}
}

func TestG20GuardedMetrics(t *testing.T) {
	events := []erpwire.Row{}
	for i := range 11 {
		events = append(events, erpwire.Row{"workflow_key": "erp_report_lookup", "duration_ms": 31783 + i, "mode": "obserp_ai", "first_pass_success": i%3 == 0, "bot_version": 2})
	}
	out := speedReport(30, defaultWorkflows(), events)
	out["benchmark_runs"] = []erpwire.Row{{"version_num": 4, "overall_score": aiRound(232.0 / 3), "accuracy_score": aiRound(200.0 / 3), "security_score": 100, "p50_total_ms": 3678}}
	out["csat"] = feedbackReport([]erpwire.Row{{"csat_score": 3}, {"csat_score": 4}, {"csat_score": 4}}, nil, nil)
	w := httptest.NewRecorder()
	phiguard.Respond(func(w http.ResponseWriter, r *http.Request) { rpcutil.WriteJSON(w, 200, out) })(w, httptest.NewRequest("GET", "/api/v2/ai/analytics/speed", nil))
	if w.Code != 200 || !json.Valid(w.Body.Bytes()) || out["first_pass_rate_pct"] != 36.36 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestG20MeasuredSpeedIncludesAbandonment(t *testing.T) {
	var events []erpwire.Row
	for i := range 10 {
		events = append(events, erpwire.Row{"workflow_key": "erp_report_lookup", "duration_ms": 10000, "mode": "traditional_ui", "click_count": 4})
		events = append(events, erpwire.Row{"workflow_key": "erp_report_lookup", "duration_ms": 5000 + i*1000, "mode": "obserp_ai", "click_count": 2, "first_pass_success": true})
	}
	events = append(events, erpwire.Row{"workflow_key": "erp_report_lookup", "duration_ms": 185000, "mode": "obserp_ai", "abandoned": true})
	out := speedReport(30, defaultWorkflows(), events)
	if out["net_time_saved_hours"] != -0.05 || out["first_pass_rate_pct"] != 90.91 || out["click_reduction_pct"] != 50.0 {
		t.Fatal(out)
	}
	for _, wf := range out["workflows"].([]erpwire.Row) {
		if wf["workflow_key"] == "erp_report_lookup" && (wf["baseline_source"] != "measured_traditional" || wf["ai_p90_sec"] != 13.0 || wf["baseline_samples"] != 10) {
			t.Fatal(wf)
		}
	}
}

func TestG22CsatCorrection(t *testing.T) {
	rt, call, owner, _, _ := g20Daemon(t)
	id := call(owner, "POST", "/api/v2/ai/conversations", erpwire.Row{"title": "Rated"}, 201)["item"].(map[string]any)["id"].(string)
	a := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	if _, _, err := rt.appendAIConversationTurn(t.Context(), a, id, "Opening time?", "Six", "model", rt.now()); err != nil {
		t.Fatal(err)
	}
	call(owner, "POST", "/api/v2/ai/feedback", erpwire.Row{"message_id": id + "-1", "helpful": false, "reason_tag": "wrong_data", "correction_note": "Seven"}, 200)
	items := call(owner, "GET", "/api/v2/ai/data-factory/ingest", nil, 200)["items"].([]any)
	if len(items) == 0 {
		t.Fatal("missing example")
	}
	m := items[0].(map[string]any)
	if m["redacted_prompt"] != "Opening time?" || m["redacted_reply"] != "Six" || m["corrected_reply"] != "Seven" {
		t.Fatal(m)
	}
}

func TestG22CsatKBCorrection(t *testing.T) {
	rt, call, owner, _, _ := g20Daemon(t)
	conv, msg := uuid.NewString(), uuid.NewString()
	rt.memERP.mu.Lock()
	rt.memERP.tables["kb_conversations"] = []erpwire.Row{{"org_id": fixtureOrgID, "user_id": fixtureUserID, "id": conv}}
	rt.memERP.tables["kb_messages"] = []erpwire.Row{
		{"org_id": fixtureOrgID, "user_id": fixtureUserID, "conversation_id": conv, "id": uuid.NewString(), "created_at": "2026-12-10T10:20:00Z", "role": "user", "content": "Where is HR?"},
		{"org_id": fixtureOrgID, "user_id": fixtureUserID, "conversation_id": conv, "id": msg, "created_at": "2026-12-10T10:21:00Z", "role": "assistant", "content": "Floor one"},
	}
	rt.memERP.mu.Unlock()
	call(owner, "POST", "/api/v2/ai/feedback", erpwire.Row{"message_id": msg, "helpful": false, "reason_tag": "wrong_data", "correction_note": "Floor two"}, 200)
	m := call(owner, "GET", "/api/v2/ai/data-factory/ingest", nil, 200)["items"].([]any)[0].(map[string]any)
	if m["redacted_prompt"] != "Where is HR?" || m["redacted_reply"] != "Floor one" || m["corrected_reply"] != "Floor two" {
		t.Error(m)
	}
}
