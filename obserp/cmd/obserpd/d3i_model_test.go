package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// D3i class M (Codex r7: only selected inputs were screened, so a model named HN-651187 escaped): every shared model
// send screens its final encoded request on a gated (data factory, OCR, knowledge) context before it leaves.
// An ungated context, the ERP chat, keeps its own gate unchanged.
func TestGatedModelSendsScreenTheFinalRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"data":[{"embedding":[0.1,0.2]}]}`)
	}))
	defer srv.Close()
	rt := &daemonRuntime{}
	b := localAIBackend{Provider: "test", Protocol: "openai", Origin: srv.URL}
	for _, c := range []struct {
		name    string
		gated   bool
		model   string
		reaches bool
	}{
		{"gated model HN-651187", true, "HN-651187", false},
		{"gated clean", true, "qwen3", true},
		{"ungated ERP chat keeps its gate", false, "HN-651187", true},
	} {
		ctx := context.Background()
		if c.gated {
			ctx = phiguard.Gate(ctx)
		}
		for name, send := range map[string]func(){
			"single chat": func() {
				_, _, _ = rt.runLocalSingleChat(ctx, b, c.model, []map[string]any{{"role": "user", "content": "สวัสดี"}}, nil, 5*time.Second, nil)
			},
			"embed": func() { _, _ = rt.embedTextsBackend(ctx, b, c.model, []string{"สวัสดี"}) },
			"text call": func() {
				_, _ = rt.callLocalAITextWithTemp(ctx, b, c.model, "ตอบสั้น", "สวัสดี", 10, 0.3)
			},
		} {
			hits.Store(0)
			send()
			if got := hits.Load() > 0; got != c.reaches {
				t.Errorf("%s %s: reached the model %v, want %v", c.name, name, got, c.reaches)
			}
		}
	}
}
