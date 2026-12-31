package bundle

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

type processRecord struct {
	PID      int    `json:"pid"`
	Identity string `json:"identity"`
}

func writeProcessRecord(data, name string, pid int) error {
	identity, err := processIdentity(pid)
	if err != nil {
		return err
	}
	body, err := json.Marshal(processRecord{PID: pid, Identity: identity})
	if err != nil {
		return err
	}
	return writeDataFile(data, name, append(body, '\n'))
}

// Legacy numeric PID files are deliberately not trusted: PIDs are reusable.
// A current-user-owned private record must match the kernel process lifetime
// before a signal is sent. Unrelated/reused PIDs are left untouched.
func stopOwnedProcess(data, name string) {
	body, err := privateRead(filepath.Join(data, name))
	if err != nil {
		return
	}
	var record processRecord
	if json.Unmarshal(body, &record) != nil || record.PID <= 1 || record.Identity == "" {
		return
	}
	identity, err := processIdentity(record.PID)
	if err != nil || identity != record.Identity {
		return
	}
	process, err := os.FindProcess(record.PID)
	if err != nil {
		return
	}
	if process.Kill() == nil {
		_ = os.Remove(filepath.Join(data, name))
	}
}

// OwnsERPListener verifies an explicit macOS attachment against the private
// profile record, process birth time and the kernel's listening socket.
func OwnsERPListener(ctx context.Context, data, origin string) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1") || u.Port() == "" {
		return false
	}
	body, err := privateRead(filepath.Join(data, "erp.pid"))
	var record processRecord
	if err != nil || json.Unmarshal(body, &record) != nil || !sameProcess(record) {
		return false
	}
	addr := "127.0.0.1:" + u.Port()
	out, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-a", "-p", strconv.Itoa(record.PID), "-i4TCP@"+addr, "-sTCP:LISTEN", "-Fn").Output()
	return err == nil && strings.Contains("\n"+string(out), "\nn"+addr+"\n") && sameProcess(record) && (u.Hostname() != "localhost" || probeIPv6Port(u.Port()) == nil)
}
