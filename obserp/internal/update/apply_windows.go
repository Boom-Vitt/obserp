//go:build windows

package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

func canApply() bool { return runtime.GOARCH == "amd64" }

const (
	createNewProcessGroup = 0x00000200
	detachedProcess       = 0x00000008
)

func defaultApply(_ context.Context, installer, updatesDir, _ string) error {
	if runtime.GOARCH != "amd64" || filepath.Base(installer) != WindowsAsset {
		return ErrDeferred
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	// Only an installed copy is replaced: the installer writes obserp.exe into /D.
	if !strings.EqualFold(filepath.Base(exe), "obserp.exe") {
		return ErrDeferred
	}
	dir := filepath.Dir(exe)
	if !filepath.IsAbs(dir) || filepath.Dir(dir) == dir || strings.ContainsAny(dir, "\"\r\n") {
		return errRoot
	}
	if sys := os.Getenv("SystemRoot"); sys != "" && strings.HasPrefix(strings.ToLower(dir+`\`), strings.ToLower(filepath.Clean(sys))+`\`) {
		return errRoot
	}
	if err := checkExecutable(installer, "pe"); err != nil {
		return err
	}
	// The installer is per-user. A folder this user cannot write would fail
	// only after the app quit, so fail now while the app is still running.
	if err := writable(dir); err != nil {
		return err
	}
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if _, err := os.Stat(ps); err != nil {
		return errors.New("powershell is not available")
	}
	cmd := windowsRelaunchCmd(ps, os.Getpid(), installer, dir, filepath.Join(updatesDir, "update.log"))
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNewProcessGroup | detachedProcess,
		HideWindow:    true,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
