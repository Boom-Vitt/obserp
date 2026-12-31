//go:build windows

package networkcollector

import (
	"context"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	winAFInet                    = 2
	winAFInet6                   = 23
	tcpTableOwnerPIDConnections  = 4
	winErrInsufficientBuffer     = syscall.Errno(122)
)

var procGetExtendedTcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

func fetchExtendedTCPTable(family uint32) ([]byte, error) {
	var size uint32
	r0, _, _ := procGetExtendedTcpTable.Call(
		0,
		uintptr(unsafe.Pointer(&size)),
		0,
		uintptr(family),
		tcpTableOwnerPIDConnections,
		0,
	)
	if r0 == 0 && size == 0 {
		return nil, nil
	}
	if r0 != uintptr(winErrInsufficientBuffer) || size == 0 || size > maxKernelPCBBytes {
		return nil, errSnapshot
	}
	buf := make([]byte, size)
	r1, _, _ := procGetExtendedTcpTable.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
		0,
		uintptr(family),
		tcpTableOwnerPIDConnections,
		0,
	)
	if r1 != 0 {
		return nil, errSnapshot
	}
	if int(size) < len(buf) {
		buf = buf[:size]
	}
	return buf, nil
}

func collectNative(ctx context.Context) (Report, error) {
	if ctx.Err() != nil {
		return Report{}, errSnapshot
	}
	report := newEmptyReport(time.Now())
	seen := make(map[string]struct{})
	type pidEntry struct {
		name  string
		owned bool
	}
	cache := make(map[int]pidEntry)
	lookup := func(pid int) (string, bool) {
		if cached, ok := cache[pid]; ok {
			return cached.name, cached.owned
		}
		name, owned := lookupWindowsProcess(pid)
		cache[pid] = pidEntry{name: name, owned: owned}
		return name, owned
	}

	if raw4, err := fetchExtendedTCPTable(winAFInet); err == nil && len(raw4) > 0 {
		if parseErr := appendWindowsTCP4Table(raw4, lookup, &report, seen); parseErr != nil {
			return Report{}, errSnapshot
		}
	}
	if ctx.Err() != nil {
		return Report{}, errSnapshot
	}
	if raw6, err := fetchExtendedTCPTable(winAFInet6); err == nil && len(raw6) > 0 {
		if parseErr := appendWindowsTCP6Table(raw6, lookup, &report, seen); parseErr != nil {
			return Report{}, errSnapshot
		}
	}
	return report, nil
}

func lookupWindowsProcess(pid int) (string, bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		// Unprivileged collector sees only processes it can query.
		return "", false
	}
	defer windows.CloseHandle(handle)
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(handle, 0, &buf[0], &size); err != nil || size == 0 {
		return "unknown", true
	}
	fullPath := windows.UTF16ToString(buf[:size])
	return sanitizeProcess(filepath.Base(fullPath)), true
}
