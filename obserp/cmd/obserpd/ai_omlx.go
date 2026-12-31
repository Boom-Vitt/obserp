package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

var omlxApp = func() string {
	if home, err := os.UserHomeDir(); err == nil {
		app := filepath.Join(home, "Library/Application Support/obserp/oMLX.app")
		if _, err := os.Lstat(app); !os.IsNotExist(err) {
			return app
		}
	}
	return "/Applications/oMLX.app"
}

func (rt *daemonRuntime) startOMLX(ctx context.Context, m *managedAIRuntime, model datafactory.LocalRoleBackend, port string) error {
	home, err := phiguard.MkdirTemp("", "obserp-omlx-*")
	if err != nil {
		return err
	}
	defer func() {
		if m.done == nil {
			os.RemoveAll(home)
		}
	}()
	m.omlxKey = rand.Text()
	m.cmd, err = rt.dataFactory.OMLXCommand(ctx, model, port, omlxApp(), home, m.omlxKey)
	if err != nil {
		return err
	}
	done, _, code, _ := startManagedProcess(ctx, m.cmd, m.Origin+"/health")
	if code != "" {
		return errors.New("oMLX startup: " + code)
	}
	if !m.verifyOMLX(ctx) {
		_ = m.cmd.Process.Kill()
		<-done
		return errors.New("oMLX checkpoint or authentication mismatch")
	}
	m.done = make(chan struct{})
	go func() {
		<-done
		os.RemoveAll(home)
		close(m.done)
	}()
	return nil
}

// The loopback port must reject anonymous requests and serve only our checkpoint.
func (m *managedAIRuntime) verifyOMLX(ctx context.Context) bool {
	client := newLoopbackHTTPClient(3 * time.Second)
	defer client.CloseIdleConnections()
	for _, auth := range []bool{false, true} {
		req, err := phiguard.NewRequest(ctx, http.MethodGet, m.Origin+"/v1/models", nil)
		if err != nil {
			return false
		}
		if auth {
			req.Header.Set("Authorization", "Bearer "+m.omlxKey)
		}
		res, err := client.Do(req)
		if err != nil {
			return false
		}
		if !auth {
			res.Body.Close()
			if res.StatusCode != http.StatusUnauthorized {
				return false
			}
			continue
		}
		defer res.Body.Close()
		var list struct{ Data []struct{ ID string } }
		return res.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&list) == nil && len(list.Data) == 1 && list.Data[0].ID == datafactory.OMLXAlias
	}
	return false
}

// Backend routing retains MLX context, permission and thinking rules. Only the
// final screened body uses oMLX's private alias.
func (rt *daemonRuntime) chatRequest(ctx context.Context, origin, model string, payload map[string]any) (*http.Request, error) {
	key := ""
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if rt.env.AIProvider == "omlx" {
		m := rt.activeManagedRuntime()
		if rt.mobileMode || m == nil || !m.automatic || origin != m.Origin {
			return nil, errors.New("managed MLX runtime unavailable")
		}
		if m.Provider == "omlx" {
			if m.ModelID != model || m.omlxKey == "" {
				return nil, errors.New("oMLX checkpoint mismatch")
			}
			payload["model"] = datafactory.OMLXAlias
			key = m.omlxKey
		}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := phiguard.ModelRequest(ctx, http.MethodPost, origin+"/v1/chat/completions", raw)
	if err == nil && key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	return req, err
}
