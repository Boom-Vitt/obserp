//go:build linux

package update

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
)

func canApply() bool { return runtime.GOARCH == "amd64" }

func defaultApply(_ context.Context, file, updatesDir, _ string) error {
	if runtime.GOARCH != "amd64" {
		return ErrDeferred
	}
	appImage := runningAppImage()
	switch filepath.Base(file) {
	case LinuxAppImageAsset:
		if appImage == "" {
			return errors.New("not running from an AppImage")
		}
		return applyAppImage(file, updatesDir, appImage)
	case LinuxTarAsset:
		if appImage != "" {
			return errors.New("running from an AppImage; the tarball would not replace it")
		}
		return applyTarball(file, updatesDir)
	}
	return ErrDeferred
}

func startDetached(script string, env []string, args ...string) error {
	cmd := exec.Command("/bin/sh", append([]string{script}, args...)...)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func applyAppImage(file, updatesDir, appImage string) error {
	target, err := filepath.EvalSymlinks(appImage)
	if err != nil {
		return err
	}
	if err := checkExecutable(file, "elf"); err != nil {
		return err
	}
	next := target + ".new"
	_ = os.Remove(next)
	if err := copyExecutable(file, next); err != nil {
		_ = os.Remove(next)
		return err
	}
	script := filepath.Join(updatesDir, "relaunch-appimage.sh")
	if err := os.WriteFile(script, []byte(AppImageScript), 0o700); err != nil {
		_ = os.Remove(next)
		return err
	}
	if err := startDetached(script, relaunchEnv(os.Environ()), strconv.Itoa(os.Getpid()), next, target); err != nil {
		_ = os.Remove(next)
		return err
	}
	return nil
}

func copyExecutable(src, dst string) error {
	in, err := openNoFollow(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dst, 0o755)
}

func applyTarball(file, updatesDir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if filepath.Base(exe) != "obserp" {
		return ErrDeferred
	}
	root, err := InstallRootFrom(exe)
	if err != nil {
		return err
	}
	if err := writable(root); err != nil {
		return err
	}
	payload := filepath.Join(updatesDir, "payload")
	if err := os.RemoveAll(payload); err != nil {
		return err
	}
	if err := os.MkdirAll(payload, 0o700); err != nil {
		return err
	}
	if err := extractTarGz(file, payload, maxExtractBytes); err != nil {
		_ = os.RemoveAll(payload)
		return err
	}
	if err := needLinuxTarPayload(payload); err != nil {
		_ = os.RemoveAll(payload)
		return err
	}
	script := filepath.Join(updatesDir, "relaunch-tar.sh")
	if err := os.WriteFile(script, []byte(TarScript), 0o700); err != nil {
		return err
	}
	return startDetached(script, os.Environ(), strconv.Itoa(os.Getpid()), payload, root)
}
