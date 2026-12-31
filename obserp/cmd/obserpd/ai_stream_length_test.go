package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/agent"
)

// mlx_lm.server stops at 512 tokens unless the request names a limit; a "length" stop must reach the UI.
func TestStreamRoundSendsMaxTokensAndReportsLengthStop(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"length", "stop"} {
		var sent struct {
			MaxTokens int `json:"max_tokens"`
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
				t.Error(err)
			}
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"เงินสดคงเหลือ"}}]}`)
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":%q}]}\n", reason)
			fmt.Fprintln(w, "data: [DONE]")
		}))
		var truncated []map[string]any
		rt := &daemonRuntime{}
		text, _, failed := rt.streamOpenAIChatRound(t.Context(), localAIBackend{Provider: "mlx", Origin: server.URL}, "Qwen3", nil, "", 0, agent.RouteDecision{}, nil, func(ev map[string]any) {
			if ev["type"] == "truncated" {
				truncated = append(truncated, ev)
			}
		})
		server.Close()
		if failed || text != "เงินสดคงเหลือ" {
			t.Fatalf("%s: text %q failed %v", reason, text, failed)
		}
		if sent.MaxTokens != agentAnswerMaxTokens || agentAnswerMaxTokens <= 512 {
			t.Errorf("%s: max_tokens sent %d, want %d (> mlx default 512)", reason, sent.MaxTokens, agentAnswerMaxTokens)
		}
		if want := map[string]int{"length": 1, "stop": 0}[reason]; len(truncated) != want || want == 1 && truncated[0]["reason"] != "length" {
			t.Errorf("%s: truncated events %v", reason, truncated)
		}
	}
}

// OpenThai2.2 (Qwen4) thinks by default with the vendor's thinking sampling; the reasoning streams
// as "thinking" events and stays out of the saved answer. OBSERP_AI_THINKING=off restores the non-thinking sampling.
func TestStreamRoundQwen4ThinksByDefault(t *testing.T) {
	for _, tc := range []struct {
		env        string
		think      bool
		temp, topP float64
		presence   float64
	}{{"", true, 1.0, 0.95, 0}, {"off", false, 0.7, 0.8, 1.5}} {
		var sent struct {
			Temperature float64        `json:"temperature"`
			TopP        float64        `json:"top_p"`
			TopK        int            `json:"top_k"`
			Presence    float64        `json:"presence_penalty"`
			Kwargs      map[string]any `json:"chat_template_kwargs"`
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
				t.Error(err)
			}
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"reasoning":"ผู้ใช้ทักทาย"}}]}`)
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"สวัสดีครับ"}}]}`)
			fmt.Fprintln(w, "data: [DONE]")
		}))
		var thinking string
		rt := &daemonRuntime{}
		rt.env.AIThinking = tc.env
		text, _, failed := rt.streamOpenAIChatRound(t.Context(), localAIBackend{Provider: "mlx", Origin: server.URL},
			"iapp/OpenThai2.2-Qwen4-35b-a3b-MLX-4bit", nil, "", 0, agent.RouteDecision{}, nil, func(ev map[string]any) {
				if ev["type"] == "thinking" {
					thinking += ev["delta"].(string)
				}
			})
		server.Close()
		if failed || text != "สวัสดีครับ" || thinking != "ผู้ใช้ทักทาย" {
			t.Fatalf("env %q: text %q thinking %q failed %v", tc.env, text, thinking, failed)
		}
		if sent.Kwargs["enable_thinking"] != tc.think || sent.Temperature != tc.temp || sent.TopP != tc.topP || sent.TopK != 20 || sent.Presence != tc.presence {
			t.Errorf("env %q: sent %+v", tc.env, sent)
		}
	}
}
