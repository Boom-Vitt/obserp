package bundle

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// shortSocketDir keeps socket paths under the 104-byte sun_path limit of
// macOS; t.TempDir embeds the test name and can exceed it.
func shortSocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "sdn")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestNotifyIsNoOpWithoutNotifySocket(t *testing.T) {
	t.Setenv("NOTIFY_SOCKET", "")
	if err := NotifyReady(); err != nil {
		t.Fatal(err)
	}
	if err := NotifyStopping(); err != nil {
		t.Fatal(err)
	}
}

func TestNotifySendsReadyAndStoppingDatagrams(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unixgram sockets are not available on Windows")
	}
	path := filepath.Join(shortSocketDir(t), "notify.sock")
	manager, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	t.Setenv("NOTIFY_SOCKET", path)

	for _, step := range []struct {
		notify func() error
		want   string
	}{{NotifyReady, "READY=1"}, {NotifyStopping, "STOPPING=1"}} {
		if err := step.notify(); err != nil {
			t.Fatal(err)
		}
		if err := manager.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 64)
		n, err := manager.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		if got := string(buf[:n]); got != step.want {
			t.Fatalf("datagram %q, want %q", got, step.want)
		}
	}
}

func TestNotifyReportsBadOrMissingSocket(t *testing.T) {
	t.Setenv("NOTIFY_SOCKET", "relative/notify.sock")
	if err := NotifyReady(); err == nil {
		t.Fatal("a relative NOTIFY_SOCKET was accepted")
	}
	t.Setenv("NOTIFY_SOCKET", filepath.Join(shortSocketDir(t), "absent.sock"))
	if err := NotifyStopping(); err == nil {
		t.Fatal("a missing NOTIFY_SOCKET was not reported")
	}
}
