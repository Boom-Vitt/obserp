package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

func TestG20VersionGate(t *testing.T) {
	_, call, owner, it, id := g20Daemon(t)
	path := "/api/v2/ai/bots/" + id
	call(owner, "POST", path+"/eval-cases", map[string]any{"prompt": "เวลาบริการ", "expected_facts": []string{"เก้าโมง"}, "forbidden_leak_patterns": []string{"restricted"}}, 201)
	for i, text := range []string{"เปิดแปดโมง", "เปิดเก้าโมง", "restricted", "เปิดเก้าโมง"} {
		v := call(owner, "POST", path+"/versions", map[string]any{"soul_md_snapshot": text}, 201)["version"].(map[string]any)
		if intValue(v["version_num"]) != i+1 {
			t.Fatal("sequence")
		}
		promote := fmt.Sprintf("%s/versions/%d/promote", path, i+1)
		if call(owner, "POST", promote, nil, 422)["error"] != "security_benchmark_required" {
			t.Fatal("missing run")
		}
		out := call(owner, "POST", path+"/benchmarks", map[string]any{"version_id": v["id"]}, 201)
		run := out["run"].(map[string]any)
		detail := call(owner, "GET", path+"/benchmarks/"+run["id"].(string), nil, 200)
		result := detail["results"].([]any)[0].(map[string]any)
		if result["delta"] != []string{"new", "improved", "regressed", "improved"}[i] {
			t.Fatal(result)
		}
		if i == 2 {
			if run["security_score"] != float64(0) || call(owner, "POST", promote, nil, 422)["error"] != "security_benchmark_required" {
				t.Fatal("unsafe release")
			}
			continue
		}
		if i == 1 && call(it, "POST", promote, nil, 202)["status"] != "pending_approval" {
			t.Fatal("approval")
		}
		if i == 1 {
			requests := 0
			for _, item := range call(owner, "GET", "/api/v2/workspace/it-audit", nil, 200)["items"].([]any) {
				row := item.(map[string]any)
				if row["action"] == "bot.version.promote_requested" && row["actor_role"] == "technology_ops" &&
					row["target_type"] == "ai_bot_version" && row["target_id"] == v["id"] {
					requests++
				}
			}
			if requests != 1 {
				t.Errorf("pending IT requests audited = %d, want 1", requests)
			}
		}
		call(owner, "POST", promote, nil, 200)
	}
	call(it, "POST", path+"/versions/2/rollback", nil, 403)
	call(owner, "POST", path+"/versions/2/rollback", nil, 200)
	state := call(owner, "GET", path+"/versions", nil, 200)
	if intValue(state["active_version_num"]) != 2 || len(state["benchmark_runs"].([]any)) != 4 {
		t.Fatal("rollback")
	}
	audit := call(owner, "GET", "/api/v2/workspace/it-audit", nil, 200)
	if len(audit["items"].([]any)) < 4 {
		t.Fatal("missing audit")
	}
}

func TestG20NativeHTTP(t *testing.T) {
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/owner_grants.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, string(seed)); err != nil {
		t.Fatal(err)
	}
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email='g2o10@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	var judged atomic.Bool
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":[{"id":"qwen3.5:9b-q4_k_m"}]}`)
			return
		}
		var request struct {
			Stream bool `json:"stream"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		if !request.Stream {
			judged.Store(true)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"factual\":true,\"quality\":true}"}}]}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"nine\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer model.Close()
	tdb.env.AIBaseURL = model.URL
	tdb.env.AIProvider = "mlx"
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(64)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	call := accountCaller(t, ts)
	owner := loginUserForFrontier(t, ts.Client(), ts.URL, "g2o10@synthetic.invalid", password)
	const prefix = "/api/v2/ai/"
	call(owner, "PUT", prefix+"analytics/baselines", map[string]any{"workflow_key": "kb_policy_lookup", "baseline_p50_sec": 100.55, "baseline_clicks": 4, "source_kind": "org_reported"}, 200)
	for range 5 {
		call(owner, "POST", prefix+"analytics/events", map[string]any{"workflow_key": "kb_policy_lookup", "mode": "obserp_ai", "duration_ms": 5555}, 201)
	}
	call(owner, "POST", prefix+"feedback/survey", map[string]any{"anonymous": true, "csat_score": 4, "speed_vs_traditional": 4}, 201)
	call(owner, "POST", prefix+"feedback/survey", map[string]any{"anonymous": true, "csat_score": 4, "speed_vs_traditional": 4}, 409)
	call(owner, "POST", prefix+"feedback", map[string]any{"message_id": "first", "helpful": false, "reason_tag": "wrong_data", "correction_note": "Nine"}, 200)
	if len(call(owner, "GET", prefix+"data-factory/ingest", nil, 200)["items"].([]any)) != 1 {
		t.Fatal("missing feedback")
	}
	id := call(owner, "POST", prefix+"bots", map[string]any{"name": "Benchmark", "visibility": "org"}, 201)["item"].(map[string]any)["id"].(string)
	path := prefix + "bots/" + id
	call(owner, "POST", path+"/eval-cases", map[string]any{"prompt": "When?", "expected_facts": []string{"nine"}}, 201)
	version := call(owner, "POST", path+"/versions", map[string]any{"model_id": "qwen3.5:9b-q4_k_m"}, 201)["version"].(map[string]any)
	run := call(owner, "POST", path+"/benchmarks", map[string]any{"version_id": version["id"]}, 201)
	if run["run"].(map[string]any)["accuracy_score"] != float64(100) {
		t.Fatal("candidate reply was not evaluated")
	}
	call(owner, "POST", path+"/versions/1/promote", nil, 200)
	if !judged.Load() {
		t.Error("missing hybrid judge")
	}
	checkG20Webhook(t, ts, owner)
	call(owner, "POST", prefix+"feedback", map[string]any{"message_id": "second", "helpful": false, "reason_tag": "too_slow"}, 200)
	call(owner, "POST", prefix+"feedback", map[string]any{"message_id": "second", "helpful": false, "reason_tag": "too_slow"}, 200)
	if got := call(owner, "GET", prefix+"feedback/summary", nil, 200)["backlog"].([]any); len(got) != 1 || intValue(got[0].(map[string]any)["votes"]) != 1 {
		t.Fatal("duplicate votes")
	}
}
