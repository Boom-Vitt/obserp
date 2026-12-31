//go:build darwin || linux

package bundle

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func isolateLifecycle(t *testing.T) {
	t.Helper()
	running.Lock()
	layout, data, models, life, stopped := running.layout, running.data, running.models, running.lifecycle, running.stopped
	pidDir, record := erpPIDDir, recordERP
	running.layout = Layout{}
	running.data = ""
	running.models = nil
	running.lifecycle = nil
	running.stopped = false
	erpPIDDir = ""
	recordERP = false
	running.Unlock()
	t.Setenv("OBSERP_LOCAL_MODELS", "0")
	t.Setenv("OBSERP_PUBLIC_ORIGIN", "")
	t.Setenv("OBSERP_ALLOW_SIGNUP", "")
	t.Cleanup(func() {
		running.Lock()
		current := running.lifecycle
		running.Unlock()
		if current != nil {
			current.close()
			current.finishStartup()
			<-current.done
		}
		running.Lock()
		running.layout = layout
		running.data = data
		running.models = models
		running.lifecycle = life
		running.stopped = stopped
		erpPIDDir = pidDir
		recordERP = record
		running.Unlock()
	})
}
func lifecyclePorts(t *testing.T) string {
	t.Helper()
	var listeners []net.Listener
	var ports []string
	for i := 0; i < 5; i++ {
		l, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		listeners = append(listeners, l)
		_, p, _ := net.SplitHostPort(l.Addr().String())
		ports = append(ports, p)
	}
	for i, key := range []string{"OBSERP_API_PORT", "OBSERP_AUTH_PORT", "OBSERP_REST_PORT", "OBSERP_PG_PORT"} {
		t.Setenv(key, ports[i])
	}
	for _, l := range listeners {
		_ = l.Close()
	}
	return "http://127.0.0.1:" + ports[4]
}
func lifecycleChild(t *testing.T) (*exec.Cmd, <-chan struct{}) {
	t.Helper()
	child := exec.Command("/bin/sleep", "30")
	if e := child.Start(); e != nil {
		t.Fatal(e)
	}
	done := make(chan struct{})
	go func() { _ = child.Wait(); close(done) }()
	t.Cleanup(func() { _ = child.Process.Kill(); <-done })
	return child, done
}
func TestFailedStartupDoesNotStopAnotherLaunchersRecordedChild(t *testing.T) {
	isolateLifecycle(t)
	url := lifecyclePorts(t)
	data := t.TempDir()
	child, _ := lifecycleChild(t)
	if e := writePID(data, child.Process.Pid); e != nil {
		t.Fatal(e)
	}
	err := StartStack(context.Background(), Layout{Root: t.TempDir()}, data, url, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "PostgreSQL runtime missing") {
		t.Fatal(err)
	}
	StopRunning()
	if e := child.Process.Signal(syscall.Signal(0)); e != nil {
		t.Fatal("failed startup stopped another launcher's child", e)
	}
}
func TestLaunchOwnedPartialChildrenAndReplacementPIDRecords(t *testing.T) {
	isolateLifecycle(t)
	data := t.TempDir()
	_, life, e := beginStack(context.Background(), data)
	if e != nil {
		t.Fatal(e)
	}
	child, done := lifecycleChild(t)
	foreign, _ := lifecycleChild(t)
	if e = life.add(func() { _ = child.Process.Kill(); <-done }); e != nil {
		t.Fatal(e)
	}
	if e = writePID(data, foreign.Process.Pid); e != nil {
		t.Fatal(e)
	}
	life.finishStartup()
	StopRunning()
	select {
	case <-done:
	default:
		t.Fatal("owned partial child was not reaped")
	}
	if e = foreign.Process.Signal(syscall.Signal(0)); e != nil {
		t.Fatal("replacement PID record killed foreign child", e)
	}
}
func TestStartupCancellationDoesNotEndReadyOwnedChild(t *testing.T) {
	isolateLifecycle(t)
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, life, e := beginStack(parent, t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	child, done := lifecycleChild(t)
	if e = life.add(func() { _ = child.Process.Kill(); <-done }); e != nil {
		t.Fatal(e)
	}
	life.finishStartup()
	cancel()
	if e = child.Process.Signal(syscall.Signal(0)); e != nil {
		t.Fatal("readiness cancellation killed runtime child", e)
	}
	StopRunning()
	<-done
}
func TestLifecycleCleanupLIFOAndConcurrentLateRegistration(t *testing.T) {
	isolateLifecycle(t)
	_, life, e := beginStack(context.Background(), t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	var order []int
	for _, n := range []int{1, 2, 3} {
		n := n
		if e = life.add(func() { order = append(order, n) }); e != nil {
			t.Fatal(e)
		}
	}
	life.close()
	if len(order) != 3 || order[0] != 3 || order[1] != 2 || order[2] != 1 {
		t.Fatal(order)
	}
	var count atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := life.add(func() { count.Add(1) }); !errors.Is(err, errStackStopped) {
				t.Error("closed registration accepted")
			}
		}()
	}
	wg.Wait()
	life.finishStartup()
	<-life.done
	if count.Load() != 100 {
		t.Fatal("late owned cleanup lost")
	}
	if _, _, err := defaultRunner(Command{}); !errors.Is(err, errStackStopped) {
		t.Fatal("completed closed lifecycle allowed an unowned spawn")
	}
}
func TestProfileLeaseRejectsOtherHandleAndReleasesAfterCleanup(t *testing.T) {
	isolateLifecycle(t)
	data := t.TempDir()
	_, life, e := beginStack(context.Background(), data)
	if e != nil {
		t.Fatal(e)
	}
	file, e := os.OpenFile(filepath.Join(secretsDir(data), "stack.lock"), os.O_RDWR, 0600)
	if e != nil {
		t.Fatal(e)
	}
	defer file.Close()
	if lockStackFile(file) == nil {
		t.Fatal("another owner acquired live profile lease")
	}
	life.close()
	if lockStackFile(file) == nil {
		t.Fatal("lease released before startup settled")
	}
	life.finishStartup()
	<-life.done
	if e = lockStackFile(file); e != nil {
		t.Fatal("finished cleanup retained lease", e)
	}
}
func TestShutdownBeforeStartupCannotCreateStack(t *testing.T) {
	isolateLifecycle(t)
	url := lifecyclePorts(t)
	StopRunning()
	err := StartStack(context.Background(), Layout{Root: t.TempDir()}, t.TempDir(), url, nil, nil)
	if !errors.Is(err, errStackStopped) {
		t.Fatal("late startup survived application shutdown", err)
	}
}
func TestStopRunningWaitsForStartupToSettle(t *testing.T) {
	isolateLifecycle(t)
	_, life, e := beginStack(context.Background(), t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	stopped := make(chan struct{})
	go func() { StopRunning(); close(stopped) }()
	select {
	case <-stopped:
		t.Fatal("shutdown released active startup")
	case <-time.After(20 * time.Millisecond):
	}
	life.finishStartup()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("shutdown did not finish")
	}
}

func TestLifecycleRacingRegistrationAndShutdownCleansEachChildOnce(t *testing.T) {
	isolateLifecycle(t)
	_, life, err := beginStack(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var count atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _ = life.add(func() { count.Add(1) }) }()
	}
	closing := make(chan struct{})
	go func() { life.close(); close(closing) }()
	wg.Wait()
	life.finishStartup()
	<-closing
	<-life.done
	if count.Load() != 100 {
		t.Fatalf("cleanup count %d", count.Load())
	}
}
func TestOwnedNodeRunnerOutlivesReadinessContextAndStopsItsOwnProcess(t *testing.T) {
	isolateLifecycle(t)
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, life, err := beginStack(parent, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "node")
	if err = os.WriteFile(binary, []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	wait, _, err := runOwnedCommand(Command{Name: binary, Args: []string{filepath.Join(filepath.Dir(binary), "server.js")}}, life)
	if err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- wait() }()
	life.finishStartup()
	cancel()
	select {
	case err := <-exited:
		t.Fatal("readiness cancellation terminated owned runtime", err)
	default:
	}
	StopRunning()
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("owned node handle was not reaped")
	}
}
