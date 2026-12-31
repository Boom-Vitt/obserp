package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

func TestOMLXQueue(t *testing.T) {
	var q aiQueue
	first := queueTurn(t, &q, "omlx")
	first.waitSeated(t)
	for i := 1; i < 8; i++ {
		queueTurn(t, &q, "omlx").waitSeated(t)
	}
	next := queueTurn(t, &q, "omlx")
	next.position(t, 1)
	for i := 2; i <= 24; i++ {
		queueTurn(t, &q, "omlx").position(t, i)
	}
	queueTurn(t, &q, "omlx").refused(t)
	first.cancel()
	next.waitSeated(t)
}

func TestOMLXWire(t *testing.T) {
	rt := &daemonRuntime{}
	rt.env.AIProvider = "omlx"
	done := make(chan struct{})
	origin := "http://127.0.0.1:50237"
	rt.aiManaged = &managedAIRuntime{automatic: true, Provider: "omlx", ModelID: "org/approved", Origin: origin, done: done, omlxKey: "fixture"}
	if _, err := rt.chatRequest(phiguard.Gate(t.Context()), origin, "org/approved", map[string]any{"content": "HN-651187"}); err == nil {
		t.Fatal("ungated content")
	}
	for _, tc := range []struct {
		origin, model string
		ok            bool
	}{{origin, "org/approved", true}, {origin, "other", false}, {origin + "/redirect", "org/approved", false}, {origin, "org/approved", false}} {
		if tc.origin == origin && tc.model == "org/approved" && !tc.ok {
			close(done)
		}
		req, err := rt.chatRequest(context.Background(), tc.origin, tc.model, map[string]any{"model": tc.model})
		if (err == nil) != tc.ok {
			t.Fatal(tc, err)
		}
		if tc.ok {
			raw, _ := io.ReadAll(req.Body)
			req.Body.Close()
			if !strings.Contains(string(raw), datafactory.OMLXAlias) {
				t.Fatal("alias")
			}
		}
		if tc.ok && (req.Method != http.MethodPost || req.Header.Get("Authorization") != "Bearer fixture") {
			t.Fatal("missing authentication")
		}
	}
}

func TestOMLXMultipleChats(t *testing.T) {
	var q aiQueue
	first := queueTurnAs(t, &q, "alice", "omlx")
	first.waitSeated(t)
	second := queueTurnAs(t, &q, "alice", "omlx")
	second.position(t, 1)
	third := queueTurnAs(t, &q, "alice", "omlx")
	third.position(t, 2)
	queueTurnAs(t, &q, "alice", "omlx").refused(t)
	for i := 0; i < 7; i++ {
		queueTurnAs(t, &q, fmt.Sprint(i), "omlx").waitSeated(t)
	}
	if !q.status("alice").Full || q.status("other") != (aiQueueStatus{}) {
		t.Fatal("actor limit or queue privacy")
	}
	third.cancel()
	first.cancel()
	second.waitSeated(t)
}

func TestOMLXChildEnv(t *testing.T) {
	env, err := bundle.ChildEnv([]string{"AI_PROVIDER=omlx", "OMLX_API_KEY=fixture"}, "3100")
	if err != nil || !slices.Contains(env, "AI_PROVIDER=omlx") || slices.Contains(env, "OMLX_API_KEY=fixture") {
		t.Fatal("child environment", err)
	}
}

func TestOMLXSwitchToVision(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()
	m := &managedAIRuntime{Provider: "omlx", automatic: true, ModelID: "same", Origin: srv.URL, done: make(chan struct{})}
	m.healthyAt.Store(time.Now().UnixNano())
	rt := &daemonRuntime{aiManaged: m}
	rt.aiSeats.resident.Store(m)
	expected := errors.New("direct image command reached")
	err := rt.ensurePlannedChat(t.Context(), []datafactory.LocalRoleBackend{{Model: "same", Backend: "mlx", Role: "chat"}}, func(context.Context, datafactory.LocalRoleBackend, string) (*exec.Cmd, error) { return nil, expected })
	if !errors.Is(err, expected) || rt.activeManagedRuntime() != nil {
		t.Fatal("same-model image reused text server", err)
	}
}

func TestOMLXHandshake(t *testing.T) {
	for _, tc := range []struct {
		anonymous int
		inventory string
		ok        bool
	}{
		{401, `{"data":[{"id":"obserp-chat"}]}`, true},
		{200, `{"data":[{"id":"obserp-chat"}]}`, false},
		{401, `{"data":[{"id":"obserp-chat"},{"id":"extra"}]}`, false},
		{401, `{"data":[{"id":"wrong"}]}`, false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/models" {
				http.NotFound(w, r)
				return
			}
			if r.Header.Get("Authorization") != "Bearer fixture" {
				w.WriteHeader(tc.anonymous)
				return
			}
			io.WriteString(w, tc.inventory)
		}))
		m := &managedAIRuntime{Origin: srv.URL, omlxKey: "fixture"}
		got := m.verifyOMLX(t.Context())
		srv.Close()
		if got != tc.ok {
			t.Fatalf("unexpected handshake result %v", tc)
		}
	}
}
