//go:build linux

package osjail

import (
	"context"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	landlockAccessFSExecute     = 1 << 0
	landlockAccessFSWriteFile   = 1 << 1
	landlockAccessFSReadFile    = 1 << 2
	landlockAccessFSReadDir     = 1 << 3
	landlockAccessFSRemoveDir   = 1 << 4
	landlockAccessFSRemoveFile  = 1 << 5
	landlockAccessFSMakeChar    = 1 << 6
	landlockAccessFSMakeDir     = 1 << 7
	landlockAccessFSMakeReg     = 1 << 8
	landlockAccessFSMakeSock    = 1 << 9
	landlockAccessFSMakeFifo    = 1 << 10
	landlockAccessFSMakeBlock   = 1 << 11
	landlockAccessFSMakeSym     = 1 << 12
	landlockAccessFSRefer       = 1 << 13
	landlockAccessFSTruncate    = 1 << 14

	landlockAccessNetBindTCP    = 1 << 0
	landlockAccessNetConnectTCP = 1 << 1

	landlockRulePathBeneath = 1
	landlockRuleNetPort     = 2
)

type landlockNetPortAttr struct {
	AllowedAccess uint64
	Port          uint64
}

func wrapCommand(ctx context.Context, _ Policy, name string, args ...string) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &unix.SysProcAttr{
		Setpgid:   true,
		Pdeathsig: unix.SIGKILL,
	}
	return cmd, nil
}

// ApplySelf drops ambient filesystem/network privileges inside a forked Linux
// worker prior to executing native inference using Landlock ABI + PR_SET_NO_NEW_PRIVS.
func ApplySelf(p Policy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}

	roAccess := uint64(landlockAccessFSExecute | landlockAccessFSReadFile | landlockAccessFSReadDir)
	rwAccess := roAccess | uint64(
		landlockAccessFSWriteFile|landlockAccessFSRemoveDir|landlockAccessFSRemoveFile|
			landlockAccessFSMakeChar|landlockAccessFSMakeDir|landlockAccessFSMakeReg|
			landlockAccessFSMakeSock|landlockAccessFSMakeFifo|landlockAccessFSMakeBlock|
			landlockAccessFSMakeSym|landlockAccessFSRefer|landlockAccessFSTruncate,
	)

	attr := unix.LandlockRulesetAttr{
		Handled_access_fs:  rwAccess,
		Handled_access_net: landlockAccessNetBindTCP | landlockAccessNetConnectTCP,
	}
	rsFD, _, errno := unix.Syscall(
		unix.SYS_LANDLOCK_CREATE_RULESET,
		uintptr(unsafe.Pointer(&attr)),
		unsafe.Sizeof(attr),
		0,
	)
	if errno != 0 {
		return errno
	}
	defer unix.Close(int(rsFD))

	addPathRule := func(path string, access uint64) error {
		fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		defer unix.Close(fd)
		rule := unix.LandlockPathBeneathAttr{
			Allowed_access: access,
			Parent_fd:      int32(fd),
		}
		_, _, addErr := unix.Syscall6(
			unix.SYS_LANDLOCK_ADD_RULE,
			rsFD,
			landlockRulePathBeneath,
			uintptr(unsafe.Pointer(&rule)),
			0, 0, 0,
		)
		if addErr != 0 {
			return addErr
		}
		return nil
	}

	for _, path := range canonicalPaths(p.ReadOnlyPaths) {
		if err := addPathRule(path, roAccess); err != nil {
			return err
		}
	}
	for _, path := range canonicalPaths(p.ReadWritePaths) {
		if err := addPathRule(path, rwAccess); err != nil {
			return err
		}
	}
	for _, port := range p.AllowLoopbackPorts {
		rule := landlockNetPortAttr{
			AllowedAccess: landlockAccessNetBindTCP | landlockAccessNetConnectTCP,
			Port:          uint64(port),
		}
		_, _, addErr := unix.Syscall6(
			unix.SYS_LANDLOCK_ADD_RULE,
			rsFD,
			landlockRuleNetPort,
			uintptr(unsafe.Pointer(&rule)),
			0, 0, 0,
		)
		if addErr != 0 {
			return addErr
		}
	}

	_, _, restrictErr := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, rsFD, 0, 0)
	if restrictErr != 0 {
		return restrictErr
	}
	return nil
}
