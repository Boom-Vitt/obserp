// Package launch checks that the local ERP answers before the desktop window opens it.
// It only accepts a loopback URL. It does not start anything.
package launch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/policy"
)

// Addr returns host:port for a loopback ERP URL.
func Addr(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" || u.Port() == "" {
		return "", errors.New("erp url needs a host and port")
	}
	return net.JoinHostPort(u.Hostname(), u.Port()), nil
}

// Fingerprint is the "app" value /api/health must carry, so another server
// answering {"ok":true} on the ERP port is never mistaken for this app.
const Fingerprint = "boombignose-erp"

// Ready reports whether rawURL's /api/health returns {"ok":true,"app":Fingerprint}.
// A slow server (a dev build compiling its first route) gets several probes of
// probeTimeout each within readyWindow, or until ctx ends. A closed port or a
// non-JSON response is false, not an error.
func Ready(ctx context.Context, raw string) (bool, error) {
	if err := policy.AllowEndpoint(raw); err != nil {
		return false, err
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false, errors.New("erp url needs a host and port")
	}
	u.Path = "/api/health"
	u.RawQuery = ""
	u.Fragment = ""
	ctx, cancel := context.WithTimeout(ctx, readyWindow)
	defer cancel()
	for {
		ok, err := probeHealth(ctx, u.String())
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
		select {
		case <-ctx.Done():
			return false, nil
		case <-time.After(retryEvery):
		}
	}
}

// Ready retries for readyWindow; each request waits at most probeTimeout.
const (
	readyWindow  = 3 * time.Second
	probeTimeout = 1500 * time.Millisecond
	retryEvery   = 250 * time.Millisecond
)

func probeHealth(ctx context.Context, health string) (bool, error) {
	reqCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, health, nil)
	if err != nil {
		return false, err
	}
	resp, err := (&http.Client{Timeout: probeTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		return false, nil
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil || resp.StatusCode != http.StatusOK {
		return false, nil
	}
	var payload struct {
		OK  bool   `json:"ok"`
		App string `json:"app"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return false, nil
	}
	return payload.OK && payload.App == Fingerprint, nil
}

// Busy is the error shown when the ERP port is open and is not this app.
func Busy(raw string) error {
	addr, err := Addr(raw)
	if err != nil {
		return errors.New("address is already in use by another program")
	}
	return fmt.Errorf("พอร์ต %[1]s ถูกโปรแกรมอื่นใช้อยู่ ให้ตรวจสอบพอร์ต ERP ที่กำหนดแล้วเปิดแอปอีกครั้ง / %[1]s is already in use by another program", addr)
}

// Listening reports whether something accepts TCP on the ERP address.
// A refused connection is a false result, not an error.
func Listening(raw string) (bool, error) {
	addr, err := Addr(raw)
	if err != nil {
		return false, err
	}
	conn, err := net.DialTimeout("tcp", addr, 400*time.Millisecond)
	if err != nil {
		return false, nil
	}
	_ = conn.Close()
	return true, nil
}

// WaitUntil returns when ready is true, when the start process exits, or when
// ctx ends. A nil exited channel waits only for ready or ctx.
func WaitUntil(ctx context.Context, every time.Duration, ready func() bool, exited <-chan error) error {
	if ready == nil {
		return errors.New("missing ready check")
	}
	if every <= 0 {
		every = 200 * time.Millisecond
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if ready() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err, ok := <-exited:
			if !ok {
				return errors.New("local stack stopped")
			}
			if err != nil {
				return fmt.Errorf("local stack exited: %w", err)
			}
			return errors.New("local stack exited before it was ready")
		case <-tick.C:
		}
	}
}

// ErrNotRunning means nothing listens on the ERP URL.
var ErrNotRunning = errors.New("erp is not running: start it with `pnpm start` (go run ./cmd/obserpd) or set OBSERP_ERP_URL")

// Ensure returns nil when rawURL is this ERP, Busy when another server holds
// the port, and ErrNotRunning when nothing listens.
func Ensure(ctx context.Context, rawURL string) error {
	up, err := Listening(rawURL)
	if err != nil {
		return err
	}
	if !up {
		return ErrNotRunning
	}
	ok, err := Ready(ctx, rawURL)
	if err != nil {
		return err
	}
	if !ok {
		return Busy(rawURL)
	}
	return nil
}
