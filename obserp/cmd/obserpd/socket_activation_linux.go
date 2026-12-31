package main

import (
	"errors"
	"net"
	"os"
	"strconv"
	"syscall"
)

func inheritedDaemonListener() (net.Listener, error) {
	pid, _ := strconv.Atoi(os.Getenv("LISTEN_PID"))
	count := os.Getenv("LISTEN_FDS")
	// The activation metadata belongs to this process only.
	for _, name := range []string{"LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES", "LISTEN_PIDFDID"} {
		_ = os.Unsetenv(name)
	}
	if pid != os.Getpid() || count == "0" {
		return nil, nil
	}
	if count != "1" {
		return nil, errors.New("obserpd: socket activation requires exactly one listener")
	}
	const fd = 3 // SD_LISTEN_FDS_START
	accepting, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_ACCEPTCONN)
	if err != nil || accepting == 0 {
		return nil, errors.New("obserpd: activation fd is not a listening socket")
	}
	return takeActivatedTCPListener(fd)
}
