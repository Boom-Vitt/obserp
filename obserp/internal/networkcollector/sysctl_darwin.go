//go:build darwin

package networkcollector

import (
	"context"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func collectNative(ctx context.Context) (Report, error) {
	if ctx.Err() != nil {
		return Report{}, errSnapshot
	}
	raw, err := unix.SysctlRaw("net.inet.tcp.pcblist_n")
	if err != nil || len(raw) == 0 || len(raw) > maxKernelPCBBytes {
		return Report{}, errSnapshot
	}
	sockets, err := darwinEstablishedSockets(raw, uint32(os.Getuid()))
	if err != nil {
		return Report{}, errSnapshot
	}
	if ctx.Err() != nil {
		return Report{}, errSnapshot
	}
	procNames := make(map[int]string)
	for _, s := range sockets {
		if _, cached := procNames[s.PID]; cached {
			continue
		}
		procNames[s.PID] = lookupDarwinProcessName(s.PID)
	}
	report := newEmptyReport(time.Now())
	seen := make(map[string]struct{})
	for _, s := range sockets {
		addObservation(&report, seen, s.LocalAddr, s.LocalPort, s.RemoteAddr, s.RemotePort, s.PID, procNames[s.PID])
	}
	return report, nil
}

func lookupDarwinProcessName(pid int) string {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || kp == nil {
		return "unknown"
	}
	raw := kp.Proc.P_comm[:]
	if idx := strings.IndexByte(string(raw), 0); idx >= 0 {
		raw = raw[:idx]
	}
	return sanitizeProcess(string(raw))
}
