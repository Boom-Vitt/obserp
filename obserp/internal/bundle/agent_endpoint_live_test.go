package bundle

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func testAgentStateEndpoint(t *testing.T, ctx context.Context, data string, session []byte) {
	t.Helper()
	bundle := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	layout := Layout{Node: filepath.Join(bundle, exeName("node")), Server: filepath.Join(bundle, "erp", "server.js")}
	if server := os.Getenv("OBSERP_AGENT_TEST_SERVER"); server != "" {
		layout.Server = server
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + listener.Addr().String()
	_ = listener.Close()
	t.Setenv("OBSERP_ERP_URL", origin)
	command, err := ERPCommand(layout, origin, withLocalKeys(append(copiedProcessEnv(),
		"OBSERP_NATIVE=1", "OBSERP_DATA="+data,
	), data))
	if err != nil {
		t.Fatal(err)
	}
	server := exec.CommandContext(ctx, command.Name, command.Args...)
	server.Dir, server.Env = command.Dir, command.Env
	if err := server.Start(); err != nil {
		t.Fatal("start bundled ERP server:", err)
	}
	t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })
	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	ready := false
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/api/health", nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := client.Do(request)
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatal("bundled ERP health did not become ready")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/api/assistant/agent", bytes.NewBufferString(`{"action":"state"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", origin)
	value := "base64-" + base64.RawURLEncoding.EncodeToString(session)
	for i := 0; len(value) > 0; i++ {
		n := min(3180, len(value))
		request.AddCookie(&http.Cookie{Name: "sb-127-auth-token." + strconv.Itoa(i), Value: value[:n]})
		value = value[n:]
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal("authenticated agent state request failed:", err)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 64*1024))
	if err != nil {
		t.Fatal("authenticated agent state response:", err)
	}
	if response.StatusCode != http.StatusOK {
		var denied struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(payload, &denied)
		if denied.Error == "" {
			denied.Error = "response omitted"
		}
		t.Fatalf("authenticated /api/assistant/agent state returned HTTP %d: %s", response.StatusCode, denied.Error)
	}
	var state struct {
		Conversations []json.RawMessage `json:"conversations"`
		Memories      []json.RawMessage `json:"memories"`
	}
	if err := json.Unmarshal(payload, &state); err != nil || state.Conversations == nil || state.Memories == nil {
		t.Fatal("agent state did not return conversation and memory arrays")
	}
	t.Log("authenticated /api/assistant/agent state returned HTTP 200")
}
