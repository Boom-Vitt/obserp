package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// One file per macOS user, outside HOME so fixtures with a scratch HOME share it with the app.
var mlxChatLockPath = fmt.Sprintf("/private/tmp/obserp-mlx-chat-%d.lock", os.Getuid())

// lockMachineChat holds a flock while this daemon runs a chat/vision model server, so all
// obserpd instances on the Mac together keep at most one such model in memory. The kernel
// drops the lock when the daemon exits, including on SIGKILL.
func lockMachineChat(path string) (io.Closer, error) {
	f, err := phiguard.OpenFile(filepath.Dir(path), filepath.Base(path), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if st, ok := mustStat(f); !ok || st.Uid != uint32(os.Getuid()) {
		f.Close()
		return nil, errors.New("the on-device model lock file belongs to another user: " + path)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		holder, _ := io.ReadAll(io.LimitReader(f, 64))
		f.Close()
		return nil, &modelHeldError{holder: strings.TrimSpace(string(holder))}
	}
	_ = f.Truncate(0)
	_ = phiguard.Send(f, []byte(fmt.Sprintf("pid %d", os.Getpid()))) // the offset is still 0
	return chatLock{f}, nil
}

// chatLock unlocks before closing: a child forked meanwhile shares the open file description
// until it execs, and would keep the flock held past Close.
type chatLock struct{ *os.File }

func (l chatLock) Close() error {
	_ = syscall.Flock(int(l.Fd()), syscall.LOCK_UN)
	return l.File.Close()
}

func mustStat(f *os.File) (*syscall.Stat_t, bool) {
	info, err := f.Stat()
	if err != nil {
		return nil, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return st, ok
}
