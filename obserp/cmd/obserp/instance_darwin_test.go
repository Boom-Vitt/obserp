//go:build desktop && darwin

package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Launch real subprocesses from a uniquely identified bundle. No webviews or
// servers are needed to prove atomic election and OS release on owner death.
func TestMacGUIInstance(t *testing.T) {
	if os.Getenv("OBSERP_TEST_CLAIM_INSTANCE") == "1" {
		primary, err := claimGUIInstance()
		if err != nil {
			t.Fatal(err)
		}
		fmt.Println(primary)
		if primary {
			_, _ = os.Stdin.Read(make([]byte, 1))
		}
		return
	}
	contents := filepath.Join(t.TempDir(), "Instance.app", "Contents")
	bin := filepath.Join(contents, "MacOS", "instance-test")
	if err := os.MkdirAll(filepath.Dir(bin), 0700); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("/bin/cp", self, bin).Run(); err != nil {
		t.Fatal(err)
	}
	plist := fmt.Sprintf(`<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>test.obserp.singleton.%d</string><key>CFBundleExecutable</key><string>instance-test</string><key>CFBundlePackageType</key><string>APPL</string></dict></plist>`, time.Now().UnixNano())
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0600); err != nil {
		t.Fatal(err)
	}
	type child struct {
		cmd  *exec.Cmd
		role *bufio.Reader
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	start := func() child {
		cmd := exec.CommandContext(ctx, bin, "-test.run=^TestMacGUIInstance$")
		cmd.Env = append(os.Environ(), "OBSERP_TEST_CLAIM_INSTANCE=1", "HOME="+t.TempDir(), "TMPDIR="+t.TempDir(), "OBSERP_DATA="+t.TempDir())
		cmd.Stderr = os.Stderr
		if _, err := cmd.StdinPipe(); err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return child{cmd, bufio.NewReader(out)}
	}
	var children []child
	for range 6 {
		children = append(children, start())
	}
	var owner *exec.Cmd
	for _, proc := range children {
		line, err := proc.role.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		switch line {
		case "true\n":
			if owner != nil {
				t.Fatal("two processes own the same GUI identity")
			}
			owner = proc.cmd
		case "false\n":
			if err := proc.cmd.Wait(); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatalf("unexpected child result %q", line)
		}
	}
	if owner == nil {
		t.Fatal("no GUI owner")
	}
	if err := owner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = owner.Wait()
	next := start()
	if line, err := next.role.ReadString('\n'); err != nil || line != "true\n" {
		t.Fatal("crashed owner retained GUI lock", line, err)
	}
	_ = next.cmd.Process.Kill()
	_ = next.cmd.Wait()
}
