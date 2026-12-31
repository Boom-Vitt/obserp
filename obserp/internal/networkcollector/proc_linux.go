//go:build linux

package networkcollector

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func readProcBounded(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSnapshotBytes+1))
	if err != nil || len(data) > maxSnapshotBytes {
		return nil, errSnapshot
	}
	return data, nil
}

func collectNative(ctx context.Context) (Report, error) {
	if ctx.Err() != nil {
		return Report{}, errSnapshot
	}
	uid := uint32(os.Getuid())
	var sockets []procSocket
	if raw4, err := readProcBounded("/proc/net/tcp"); err == nil {
		if parsed, parseErr := parseProcNetTCP(raw4, false, uid); parseErr == nil {
			sockets = append(sockets, parsed...)
		}
	}
	if raw6, err := readProcBounded("/proc/net/tcp6"); err == nil {
		if parsed, parseErr := parseProcNetTCP(raw6, true, uid); parseErr == nil {
			sockets = append(sockets, parsed...)
		}
	}
	if len(sockets) == 0 {
		return newEmptyReport(time.Now()), nil
	}
	needed := make(map[uint64]struct{}, len(sockets))
	for _, s := range sockets {
		needed[s.Inode] = struct{}{}
	}
	owners := mapLinuxInodesToProcesses(ctx, uid, needed)
	if ctx.Err() != nil {
		return Report{}, errSnapshot
	}
	return buildProcReport(sockets, owners, time.Now()), nil
}

func mapLinuxInodesToProcesses(ctx context.Context, wantUID uint32, needed map[uint64]struct{}) map[uint64]procOwner {
	owners := make(map[uint64]procOwner, len(needed))
	procDirs, err := os.ReadDir("/proc")
	if err != nil {
		return owners
	}
	for _, entry := range procDirs {
		if ctx.Err() != nil || len(owners) == len(needed) {
			return owners
		}
		if !entry.IsDir() {
			continue
		}
		pidVal, err := strconv.Atoi(entry.Name())
		if err != nil || pidVal <= 0 {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != wantUID {
			continue
		}
		fdDir := filepath.Join("/proc", entry.Name(), "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		var procName string
		procLoaded := false
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err != nil || !strings.HasPrefix(target, "socket:[") || !strings.HasSuffix(target, "]") {
				continue
			}
			inodeStr := target[len("socket:[") : len(target)-1]
			inode, err := strconv.ParseUint(inodeStr, 10, 64)
			if err != nil {
				continue
			}
			if _, want := needed[inode]; !want {
				continue
			}
			if !procLoaded {
				procLoaded = true
				comm, _ := readProcBounded(filepath.Join("/proc", entry.Name(), "comm"))
				procName = sanitizeProcess(strings.TrimSpace(string(comm)))
			}
			owners[inode] = procOwner{PID: pidVal, Process: procName}
		}
	}
	return owners
}
