//go:build darwin

package update

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func canApply() bool { return runtime.GOARCH == "arm64" }

func defaultApply(ctx context.Context, dmgPath, _, version string) error {
	if runtime.GOARCH != "arm64" {
		return ErrDeferred
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	target := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if !strings.EqualFold(filepath.Ext(target), ".app") ||
		exe != filepath.Join(target, "Contents", "MacOS", "obserp") || forbiddenRoot(filepath.Dir(target)) {
		return errRoot
	}
	if err := verifyApp(ctx, target); err != nil {
		return errors.New("the installed app must be a complete signed Contents bundle")
	}
	// Stage on the destination volume before asking the running app to quit.
	stage, err := os.MkdirTemp(filepath.Dir(target), ".obserp-update-")
	if err != nil {
		return errors.New("cannot write beside the running application")
	}
	handedOff := false
	defer func() {
		if !handedOff {
			_ = os.RemoveAll(stage)
		}
	}()
	mount, err := attachDMG(ctx, dmgPath)
	if err != nil {
		return err
	}
	defer detachDMG(mount)
	appSrc := filepath.Join(mount, "obserp.app")
	if err := verifyApp(ctx, appSrc); err != nil {
		return err
	}
	if err := compatibleRootMetadata(target, appSrc); err != nil {
		return err
	}
	staged := filepath.Join(stage, "obserp.app")
	if err := ditto(ctx, appSrc, staged); err != nil {
		return err
	}
	if err := verifyApp(ctx, staged); err != nil {
		return err
	}
	if err := matchingMacRelease(ctx, target, staged, version); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd := exec.Command("/bin/sh", "-c", RelaunchScript, "relaunch",
		strconv.Itoa(os.Getpid()), staged, target)
	for _, app := range []string{target, staged} {
		cli, err := os.Lstat(filepath.Join(app, "Contents/MacOS/obserp-cli"))
		if err != nil || !cli.Mode().IsRegular() || cli.Mode().Perm()&0o111 == 0 {
			return errors.New("missing signed update CLI inside the application")
		}
		fd, err := unix.Open(app, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		dir := os.NewFile(uintptr(fd), app)
		defer dir.Close()
		cmd.ExtraFiles = append(cmd.ExtraFiles, dir)
	}
	// A partial maintenance install may pair a new GUI with an older CLI.
	// Check the actual helper and directory permissions before requesting quit.
	check := exec.CommandContext(ctx, filepath.Join(target, "Contents/MacOS/obserp-cli"), "--check-update-contents")
	check.ExtraFiles = cmd.ExtraFiles
	if check.Run() != nil {
		return errors.New("the installed CLI cannot update this app in place")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	handedOff = true
	go func() { _ = cmd.Wait() }()
	return nil
}

// Only Contents moves. Preserve installed tags, permissions and quarantine.
// Refuse incoming root metadata that would be silently lost. Provenance is
// assigned by macOS to each local filesystem object.
func compatibleRootMetadata(current, incoming string) error {
	// The packager puts all payload in Contents. Fail closed on oversized
	// or unrecognised directory metadata unless the existing value matches.
	var names, oldValue, newValue [64 << 10]byte
	n, err := unix.Listxattr(incoming, names[:])
	if err != nil {
		return errors.New("could not inspect update bundle metadata")
	}
	for name := range strings.SplitSeq(strings.TrimSuffix(string(names[:n]), "\x00"), "\x00") {
		if name == "" || name == "com.apple.provenance" {
			continue
		}
		oldN, oldErr := unix.Getxattr(current, name, oldValue[:])
		newN, newErr := unix.Getxattr(incoming, name, newValue[:])
		if oldErr != nil || newErr != nil || !bytes.Equal(oldValue[:oldN], newValue[:newN]) {
			return errors.New("the update needs different app directory metadata; use a manual installation")
		}
	}
	return nil
}

func bundleValue(ctx context.Context, app, key string) (string, error) {
	out, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-extract", key, "raw", "-o", "-",
		filepath.Join(app, "Contents", "Info.plist")).Output()
	if err != nil || strings.TrimSpace(string(out)) == "" {
		return "", errors.New("missing application identity or version")
	}
	return strings.TrimSpace(string(out)), nil
}

func matchingMacRelease(ctx context.Context, current, next, version string) error {
	id, err := bundleValue(ctx, current, "CFBundleIdentifier")
	if err != nil {
		return err
	}
	for key, want := range map[string]string{
		"CFBundleIdentifier": id, "CFBundleExecutable": "obserp", "CFBundleShortVersionString": version,
	} {
		got, err := bundleValue(ctx, next, key)
		if err != nil || got != want {
			return errors.New("disk image is for a different application or version")
		}
	}
	// Keep a Developer ID install on its existing signing identity. An ad-hoc
	// build has a per-build hash requirement which cannot span versions.
	desc, err := exec.CommandContext(ctx, "/usr/bin/codesign", "-dv", "-r-", current).CombinedOutput()
	if err != nil {
		return errors.New("could not read the installed application signature")
	}
	lines := strings.Split(string(desc), "\n")
	requirement := ""
	for _, line := range lines {
		if line == "Signature=adhoc" {
			return nil
		}
		if value, ok := strings.CutPrefix(line, "designated => "); ok {
			requirement = value
		}
	}
	if requirement == "" || exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "-R="+requirement, next).Run() != nil {
		return errors.New("disk image does not match the installed application signer")
	}
	return nil
}

func verifyApp(ctx context.Context, app string) error {
	if err := exec.CommandContext(ctx, "codesign", "--verify", "--deep", "--strict", app).Run(); err != nil {
		return errors.New("disk image application signature is invalid")
	}
	if err := exec.CommandContext(ctx, "/bin/sh", "-c", macAppLayout+`valid_app "$1"`, "check-layout", app).Run(); err != nil {
		return errors.New("disk image is incomplete")
	}
	return nil
}

func attachDMG(ctx context.Context, dmg string) (string, error) {
	out, err := exec.CommandContext(ctx, "hdiutil", "attach", "-nobrowse", "-readonly", "-plist", dmg).Output()
	if err != nil {
		return "", errors.New("disk image did not mount")
	}
	return ParseMountPoint(out)
}

func detachDMG(mount string) {
	_ = exec.Command("hdiutil", "detach", mount).Run()
}

func ditto(ctx context.Context, src, dest string) error {
	if err := exec.CommandContext(ctx, "ditto", src, dest).Run(); err != nil {
		return errors.New("could not stage the update")
	}
	return nil
}
