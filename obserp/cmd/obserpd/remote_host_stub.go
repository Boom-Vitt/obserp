//go:build !darwin || ios || mobileembed || !cgo

package main

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
)

type stubRemoteHost struct {
	hostname string
}

func newPlatformRemoteHost() remoteHostController {
	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	if host == "" {
		host = "obserp"
	}
	return &stubRemoteHost{hostname: host}
}

func (s *stubRemoteHost) Status() remoteHostStatus {
	return remoteHostStatus{
		Supported:    false,
		Simulated:    false,
		Platform:     runtime.GOOS,
		Arch:         runtime.GOARCH,
		Hostname:     s.hostname,
		QuickActions: []string{},
	}
}

func (s *stubRemoteHost) CaptureJPEG(_ context.Context, _, _ int) ([]byte, int, int, error) {
	return nil, 0, 0, errors.New("remote_host_unsupported_platform")
}

func (s *stubRemoteHost) PerformAction(_ context.Context, req remoteActionRequest) (remoteActionResult, error) {
	return remoteActionResult{OK: false, Action: req.Action}, errors.New("remote_host_unsupported_platform")
}
