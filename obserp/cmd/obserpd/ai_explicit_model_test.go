package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// The two inventories mirror an installed Mac: llama.cpp serves quantized
// tags, while MLX serves a repo ID and a loaded local path.
func TestExplicitChatProviderAndToolIdentity(t *testing.T) {
	const repo = "mlx-community/Qwen3.8-27B-4bit"
	const small = "qwen3.5:4b-q4_K_M"
	const large = "qwen3.5:9b-q4_K_M"
	const foreign = "obserp-df-000000000000-other:latest"
	loaded := t.TempDir()
	type call struct {
		provider, model string
		toolReply       bool
	}
	requests := make(chan call, 32)
	classifiers := make(chan call, 16)
	// Even a second demand for the same model would reacquire the seat this chat holds.
	var demands atomic.Int32
	oldDemand := kbDemandChat
	t.Cleanup(func() { kbDemandChat = oldDemand })
	kbDemandChat = func(*daemonRuntime, context.Context, erpwire.Actor, string) error {
		demands.Add(1)
		return nil
	}
	server := func(provider string, models ...string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/models":
				writeOpenAIModels(w, models...)
			case "/v1/chat/completions":
				var req struct {
					Model    string
					Messages []struct{ Role, Content string }
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !slices.Contains(models, req.Model) {
					http.Error(w, "invalid model request", 400)
					return
				}
				// The classifier must use the same verified model and origin as both chat rounds.
				if len(req.Messages) > 0 && req.Messages[0].Content == kbRouteSystem {
					classifiers <- call{provider, req.Model, false}
					_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "DATA"}}}})
					return
				}
				followup := slices.ContainsFunc(req.Messages, func(m struct{ Role, Content string }) bool { return m.Role == "tool" })
				requests <- call{provider, req.Model, followup}
				w.Header().Set("Content-Type", "text/event-stream")
				if followup {
					io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"OK"}}]}`+"\n\n")
				} else {
					io.WriteString(w, "data: "+`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"read1","type":"function","function":{"name":"list_invoices","arguments":"{}"}}]}}]}`+"\n\n")
				}
				io.WriteString(w, "data: [DONE]\n\n")
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	mlx := server("mlx", repo, loaded)
	llama := server("llamacpp", small, large, foreign)
	env := testEnv()
	env.AIProvider, env.AIBaseURL, env.MLXHost = "", "", ""
	oldLlama, oldMLX := defaultLlamaOrigin, defaultMLXOrigin
	defaultLlamaOrigin, defaultMLXOrigin = llama.URL, mlx.URL
	t.Cleanup(func() { defaultLlamaOrigin, defaultMLXOrigin = oldLlama, oldMLX })
	rt, ts := startBoundTestDaemon(t, daemonConfig{ModelID: small, Env: env})
	client := ts.Client()
	cookie := loginFixtureDaemon(t, ts, client)
	t.Run("picker lists the primary inventory and filters foreign models", func(t *testing.T) {
		resp := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/status", nil, cookie)
		var status struct {
			Models       []localModelInfo
			DefaultModel string `json:"default_model"`
		}
		if err := json.Unmarshal(readAllClose(t, resp), &status); err != nil {
			t.Fatal(err)
		}
		if status.DefaultModel != small || !hasModel(status.Models, small) || !hasModel(status.Models, large) || hasModel(status.Models, foreign) {
			t.Fatalf("default=%q picker=%v", status.DefaultModel, modelNameList(status.Models))
		}
	})
	for _, tc := range []struct{ name, request, provider, want string }{
		{"default", "", "llamacpp", small},
		{"llama_4b", small, "llamacpp", small},
		{"llama_9b", large, "llamacpp", large},
		{"mlx_repo", repo, "mlx", repo},
		{"mlx_loaded_path", loaded, "mlx", loaded},
		{"default_after_explicit", "", "llamacpp", small},
		{"absent", "absent:latest", "", ""},
		{"ungranted", foreign, "", ""},
		{"operator_pinned", repo, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "operator_pinned" {
				rt.env.AIProvider = "llamacpp"
				defer func() { rt.env.AIProvider = "" }()
			}
			resp := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
				"model": tc.request, "message": "List invoices.", "scope": "erp", "use_rag": false, "use_memory": false, "use_tools": true,
			}, cookie)
			body := readAllClose(t, resp)
			if n := demands.Swap(0); n != 0 {
				t.Errorf("classifier re-demanded the default %d times", n)
			}
			if tc.want != "" {
				select {
				case got := <-classifiers:
					if got.provider != tc.provider || got.model != tc.want {
						t.Errorf("classifier used %+v, want %s %s", got, tc.provider, tc.want)
					}
				default:
					t.Error("no classifier request")
				}
			}
			if len(classifiers) != 0 {
				t.Fatalf("unexpected classifier requests: %d", len(classifiers))
			}
			if tc.want == "" {
				code := "model_not_in_verified_local_inventory"
				if tc.name == "ungranted" {
					code = "forbidden"
				}
				var refusal struct{ Error string }
				if err := json.Unmarshal(body, &refusal); err != nil {
					t.Fatal(err)
				}
				if resp.StatusCode != http.StatusForbidden || refusal.Error != code || len(requests) != 0 {
					t.Fatalf("refusal HTTP %d (%s), inference calls %d", resp.StatusCode, refusal.Error, len(requests))
				}
				return
			}
			if resp.StatusCode != 200 {
				t.Fatalf("HTTP %d: %s", resp.StatusCode, body)
			}
			meta, toolOK, done := false, false, false
			for _, line := range bytes.Split(bytes.TrimSpace(body), []byte("\n")) {
				var event struct {
					Type, Provider, Model, Name string
					OK                          bool
				}
				if err := json.Unmarshal(line, &event); err != nil {
					t.Fatal(err)
				}
				switch event.Type {
				case "meta":
					meta = event.Provider == tc.provider && event.Model == tc.want
				case "tool_result":
					toolOK = event.Name == "list_invoices" && event.OK
				case "done":
					done = event.Model == tc.want
				}
			}
			if !meta || !toolOK || !done || len(requests) != 2 {
				t.Fatalf("meta=%v tool=%v done=%v calls=%d", meta, toolOK, done, len(requests))
			}
			for _, followup := range []bool{false, true} {
				if got := <-requests; got != (call{tc.provider, tc.want, followup}) {
					t.Fatalf("inference request %+v", got)
				}
			}
		})
	}
}
