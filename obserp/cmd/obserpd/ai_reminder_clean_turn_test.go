package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	erpwire "github.com/Boom-Vitt/obserp/internal/erpwire"
)

func reminderTestNow() time.Time {
	return time.Date(2026, time.December, 13, 10, 0, 0, 0, bangkokTime)
}

// A plain reminder request of a member who cannot use the Data Factory graph (every employee, and any
// workspace without a bound graph) is still an action turn: the model's ACTION route keeps untrusted
// passages (here one saved memory the question matches) out, so the confirm card stages. The same words
// routed ASK keep the passage, taint the turn and refuse (the rule, not the wording, decides).
func TestReminderStagesWithoutGraphWhenActionRouted(t *testing.T) {
	t.Parallel()
	const fact = "ฉันส่งรายงานเวร ทดสอบ ทุกเย็น"
	member := erpwire.RoleGrant{RoleKey: string(erpwire.Member), Permissions: []string{"assistant:access", "assistant:create", "dashboard:access"}}
	for _, c := range []struct {
		role          erpwire.Role
		route, action string
	}{
		{erpwire.Owner, "ACTION", "staged"}, {erpwire.Owner, "ASK", "rejected:reminder_requires_clean_turn"},
		{erpwire.Member, "ACTION", "staged"}, {erpwire.Member, "ASK", "rejected:reminder_requires_clean_turn"},
	} {
		t.Run(string(c.role)+"_"+c.route, func(t *testing.T) {
			t.Parallel()
			env := testEnv()
			mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/models" {
					_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-9b-gguf"}]}`)
					return
				}
				var req struct {
					Stream   bool             `json:"stream"`
					Messages []map[string]any `json:"messages"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				if !req.Stream {
					if len(req.Messages) != 2 || req.Messages[0]["content"] != kbRouteSystem ||
						req.Messages[1]["content"] != "ช่วยตั้งเตือนฉันวันที่ 20 ธันวาคม 2026 เวลา 09:00 ว่า ทดสอบ" {
						t.Errorf("unexpected classification input: %v", req.Messages)
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": c.route}}}})
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				for _, m := range req.Messages {
					if m["role"] == "tool" {
						final, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"delta": map[string]any{"content": "ok"}}}})
						_, _ = io.WriteString(w, "data: "+string(final)+"\n\ndata: [DONE]\n\n")
						return
					}
				}
				raw, _ := json.Marshal(req.Messages)
				if strings.Contains(string(raw), fact) != (c.route == "ASK") {
					t.Errorf("%s: unexpected saved memory visibility", c.route)
				}
				delta, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"delta": map[string]any{"tool_calls": []map[string]any{{
					"index": 0, "id": "c1", "type": "function", "function": map[string]any{"name": "propose_reminder", "arguments": ownReminderArgs},
				}}}}}})
				_, _ = io.WriteString(w, "data: "+string(delta)+"\n\ndata: [DONE]\n\n")
			}))
			defer mock.Close()
			env.AIProvider, env.AIBaseURL = "llamacpp", mock.URL
			rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, Now: reminderTestNow}) // no graph bound
			grant := ownerGrant()
			if c.role == erpwire.Member {
				grant = member
				mem, _ := rt.memAuth.membership(fixtureUserID)
				mem.Role, mem.Permissions, mem.RoleGrants = erpwire.Member, member.Permissions, []erpwire.RoleGrant{member}
				rt.memAuth.SetMembership(mem)
			}
			actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, c.role, grant)
			if _, _, reason, err := rt.createMemoryRecord(t.Context(), actor, fact, "fact", json.Number("0.9"), "", reminderTestNow()); err != nil {
				t.Fatalf("save memory: %v %s", err, reason)
			}
			client := &http.Client{Timeout: 10 * time.Second}
			cookie := loginFixtureDaemon(t, ts, client)
			res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{"model": "qwen3-9b-gguf", "scope": "erp", "message": ownRemind}, cookie)
			defer res.Body.Close()
			got, events := "", 0
			var card struct {
				ActionType string         `json:"action_type"`
				Payload    map[string]any `json:"payload"`
			}
			sc := bufio.NewScanner(res.Body)
			sc.Buffer(make([]byte, 1<<20), 1<<20)
			for sc.Scan() {
				var ev map[string]any
				if json.Unmarshal(sc.Bytes(), &ev) == nil && ev["type"] == "approval_event" {
					events++
					raw, _ := json.Marshal(ev["approval"])
					_ = json.Unmarshal(raw, &card)
					got, _ = ev["action"].(string)
					if r, _ := ev["reason"].(string); r != "" {
						got += ":" + r
					}
				}
			}
			// The exact reason: an unrelated refusal (no access, a bad date) must not pass for the clean-turn rule.
			if events != 1 || got != c.action {
				t.Fatalf("%s routed %s: %d approval_events, last %q, want one %s", c.role, c.route, events, got, c.action)
			}
			if c.action == "staged" && (card.ActionType != "create_reminder" || card.Payload["text"] != "ทดสอบ" || card.Payload["remind_at"] != "2026-12-20T09:00:00+07:00") {
				t.Fatalf("%s: staged card %+v, want create_reminder ทดสอบ at 2026-12-20T09:00+07:00", c.role, card)
			}
		})
	}
}
