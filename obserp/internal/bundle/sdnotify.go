package bundle

import (
	"errors"
	"net"
	"os"
	"time"
)

// NotifyReady tells systemd that a Type=notify service is ready to serve
// (sd_notify "READY=1"). It does nothing when NOTIFY_SOCKET is unset, as it
// is outside systemd (desktop, launchd, tests).
func NotifyReady() error { return sdNotify("READY=1") }

// NotifyStopping tells systemd that a graceful shutdown has begun
// (sd_notify "STOPPING=1"). It does nothing when NOTIFY_SOCKET is unset.
func NotifyStopping() error { return sdNotify("STOPPING=1") }

// sdNotify sends one sd_notify(3) datagram using only the standard library.
func sdNotify(state string) error {
	addr := os.Getenv("NOTIFY_SOCKET")
	if addr == "" {
		return nil
	}
	// systemd passes an absolute path or an abstract name; on Linux Go maps a
	// leading "@" to the abstract namespace itself.
	if addr[0] != '/' && addr[0] != '@' {
		return errors.New("NOTIFY_SOCKET must be an absolute path or an abstract socket name")
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: addr, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer conn.Close()
	// A stalled service manager must not hold startup or shutdown forever.
	if err := conn.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	_, err = conn.Write([]byte(state))
	return err
}
