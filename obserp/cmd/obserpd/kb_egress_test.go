package main

import (
	"context"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/kbsec"
)

// The knowledge assistant answers only from local models (item 72, JCI/HA):
// a configured non-loopback model origin must stop the answer path.
func TestKBModelOriginMustBeLoopback(t *testing.T) {
	t.Parallel()
	// originEnv is the daemon settings with only key (AI_BASE_URL or MLX_HOST) set to origin.
	originEnv := func(key, origin string) daemonEnv {
		env := *testEnv()
		env.AIProvider, env.AIBaseURL, env.MLXHost = "", "", ""
		if key == "AI_BASE_URL" {
			env.AIBaseURL = origin
		} else {
			env.MLXHost = origin
		}
		return env
	}
	for _, key := range []string{"AI_BASE_URL", "MLX_HOST"} {
		for _, remote := range []string{"https://api.openai.com/v1", "http://192.168.1.20:8080", "http://models.example.com:8000"} {
			t.Run(key+"="+remote, func(t *testing.T) {
				if got, err := (&daemonRuntime{env: originEnv(key, remote)}).resolveLocalAIBackend(context.Background()); err == nil {
					t.Fatalf("resolved %+v, want refusal", got)
				}
				if kbsec.CheckLocalModelURL(remote) == nil {
					t.Fatal("kbsec accepted a remote origin")
				}
			})
		}
	}
	for _, key := range []string{"AI_BASE_URL", "MLX_HOST"} {
		t.Run(key+"=loopback", func(t *testing.T) {
			got, err := (&daemonRuntime{env: originEnv(key, "http://localhost:18081")}).resolveLocalAIBackend(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if err := kbsec.CheckLocalModelURL(got.Origin); err != nil {
				t.Fatalf("resolved origin %q refused: %v", got.Origin, err)
			}
		})
	}
}
