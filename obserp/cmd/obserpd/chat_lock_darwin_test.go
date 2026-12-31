package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
)

func TestMachineChatLockAllowsOneServer(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "chat.lock")
	first, err := lockMachineChat(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = lockMachineChat(path) // another daemon: its own open file description
	var held *modelHeldError
	if !errors.As(err, &held) || !strings.Contains(err.Error(), "pid "+strconv.Itoa(os.Getpid())) {
		t.Fatalf("second holder = %v", err)
	}
	if code, _, ok := modelLoadRefused(err); !ok || code != "model_loaded_elsewhere" {
		t.Fatalf("refusal code %q", code)
	}
	first.Close()
	again, err := lockMachineChat(path)
	if err != nil {
		t.Fatal("lock not released:", err)
	}
	again.Close()
}

type countingCloser struct{ closed int }

func (c *countingCloser) Close() error { c.closed++; return nil }

func TestPlannedChatTakesAndReleasesMachineLock(t *testing.T) {
	env := testEnv()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	old, oldOrigin := acquireMachineChat, defaultMLXOrigin
	t.Cleanup(func() { acquireMachineChat, defaultMLXOrigin = old, oldOrigin })
	defaultMLXOrigin = closedLoopbackOrigin(t)
	env.MLXHost = ""
	rt := &daemonRuntime{env: *env}
	t.Cleanup(rt.stopManagedAIRuntime)
	m := datafactory.LocalRoleBackend{Role: "chat", Backend: "mlx", Model: "mlx-community/test", Path: t.TempDir()}
	starts := 0
	command := func(ctx context.Context, _ datafactory.LocalRoleBackend, port string) (*exec.Cmd, error) {
		starts++
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestManagedChatChild$")
		cmd.Env = append(os.Environ(), "OBSERP_TEST_MLX_PORT="+port)
		return cmd, nil
	}

	acquireMachineChat = func() (io.Closer, error) { return nil, &modelHeldError{holder: "pid 1"} }
	if err := rt.ensurePlannedChat(ctx, []datafactory.LocalRoleBackend{m}, command); err == nil || starts != 0 {
		t.Fatalf("started a second model server: err=%v starts=%d", err, starts)
	}

	lock := &countingCloser{}
	acquireMachineChat = func() (io.Closer, error) { return lock, nil }
	if err := rt.ensurePlannedChat(ctx, []datafactory.LocalRoleBackend{m}, command); err != nil || rt.activeManagedRuntime() == nil {
		t.Fatal("no server", err)
	}
	if rt.stopManagedAIRuntime(); lock.closed != 1 {
		t.Fatal("lock kept after the server stopped")
	}

	failing := &countingCloser{}
	acquireMachineChat = func() (io.Closer, error) { return failing, nil }
	refuse := func(context.Context, datafactory.LocalRoleBackend, string) (*exec.Cmd, error) {
		return nil, &datafactory.LowMemoryError{NeedGB: 20, AvailableGB: 12}
	}
	err := rt.ensurePlannedChat(ctx, []datafactory.LocalRoleBackend{m}, refuse)
	if code, msg, ok := modelLoadRefused(err); !ok || code != "insufficient_memory" || msg != lowMemoryMessageTH || failing.closed != 1 {
		t.Fatalf("low memory: %v code=%q closed=%d", err, code, failing.closed)
	}
}

// A chat server killed from outside leaves no model loaded, so the supervisor's next pass frees
// the Mac-wide lock for another daemon, and the next start takes it again.
func TestExitedChatServerReleasesMachineLock(t *testing.T) {
	env := testEnv()
	if path := os.Getenv("OBSERP_TEST_TAKE_CHAT_LOCK"); path != "" {
		if _, err := lockMachineChat(path); err != nil {
			t.Fatal(err)
		}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	path := filepath.Join(t.TempDir(), "chat.lock")
	old, oldOrigin := acquireMachineChat, defaultMLXOrigin
	t.Cleanup(func() { acquireMachineChat, defaultMLXOrigin = old, oldOrigin })
	acquireMachineChat = func() (io.Closer, error) { return lockMachineChat(path) }
	defaultMLXOrigin = closedLoopbackOrigin(t)
	env.MLXHost = ""
	rt := &daemonRuntime{env: *env}
	t.Cleanup(rt.stopManagedAIRuntime)
	m := datafactory.LocalRoleBackend{Role: "chat", Backend: "mlx", Model: "mlx-community/test", Path: t.TempDir()}
	start := func() *managedAIRuntime {
		t.Helper()
		err := rt.ensurePlannedChat(ctx, []datafactory.LocalRoleBackend{m}, func(ctx context.Context, _ datafactory.LocalRoleBackend, port string) (*exec.Cmd, error) {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestManagedChatChild$")
			cmd.Env = append(os.Environ(), "OBSERP_TEST_MLX_PORT="+port)
			return cmd, nil
		})
		server := rt.activeManagedRuntime()
		if err != nil || server == nil {
			t.Fatal("no server", err)
		}
		return server
	}
	otherProcessLocks := func() bool {
		cmd := exec.Command(os.Args[0], "-test.run=^TestExitedChatServerReleasesMachineLock$")
		cmd.Env = append(os.Environ(), "OBSERP_TEST_TAKE_CHAT_LOCK="+path)
		return cmd.Run() == nil
	}

	server := start()
	if otherProcessLocks() {
		t.Fatal("another process took the lock while the server ran")
	}
	if err := server.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-server.done
	rt.unloadIdleModels(time.Now(), 0, 0, 0) // one supervisor pass, idle unload off
	if !otherProcessLocks() {
		t.Fatal("the lock outlived the killed server")
	}
	start()
	if otherProcessLocks() {
		t.Fatal("the restarted server runs without the lock")
	}
}
