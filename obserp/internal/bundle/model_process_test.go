//go:build darwin || linux

package bundle

import (
	"bufio"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestModelProcessGroupReapsDescendants(t *testing.T) {
	for _, mode := range []string{"stop", "unexpected-exit"} {
		t.Run(mode, func(t *testing.T) {
			unrelated := exec.Command("sleep", "30")
			if err := unrelated.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = unrelated.Process.Kill(); _ = unrelated.Wait() })
			cmd := exec.Command("sh", "-c", "sleep 30 & echo $!; read ignored")
			prepareModelProcess(cmd)
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer stdin.Close()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			wait, kill := modelProcessLifecycle(cmd)
			defer kill()
			line := make(chan string, 1)
			go func() {
				scanner := bufio.NewScanner(stdout)
				if scanner.Scan() {
					line <- scanner.Text()
				}
			}()
			var child string
			select {
			case child = <-line:
			case <-time.After(3 * time.Second):
				t.Fatal("harmless child did not start")
			}
			pid, err := strconv.Atoi(child)
			if err != nil || pid <= 1 {
				t.Fatalf("invalid child pid %q", child)
			}
			done := make(chan struct{})
			go func() { _ = wait(); close(done) }()
			if mode == "stop" {
				kill()
			} else if _, err := stdin.Write([]byte("exit\n")); err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("owned group did not stop and reap its leader")
			}
			deadline := time.Now().Add(time.Second)
			for {
				state, _ := exec.Command("ps", "-p", child, "-o", "stat=").Output()
				status := strings.TrimSpace(string(state))
				if status == "" || strings.HasPrefix(status, "Z") {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("owned descendant remains running: %s", status)
				}
				time.Sleep(time.Millisecond)
			}
			kill() // A late stop after reaping must not signal a reused group.
			state, err := exec.Command("ps", "-p", strconv.Itoa(unrelated.Process.Pid), "-o", "stat=").Output()
			if err != nil || strings.TrimSpace(string(state)) == "" || strings.HasPrefix(strings.TrimSpace(string(state)), "Z") {
				t.Fatal("an unrelated process was stopped")
			}
		})
	}
}
