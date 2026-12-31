package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

// The QR is an address, never a sign-in grant. Only the default HTTPS port is supported.
var mobileAddress = regexp.MustCompile(`^https://[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.ts\.net$`)

func (l *mobileAILink) reconnect(ctx context.Context, origin string) (string, error) {
	if !mobileAddress.MatchString(origin) {
		return "", errors.New("invalid server address")
	}
	if !l.inst.reconnectMu.TryLock() {
		return "", errors.New("server change already in progress")
	}
	defer l.inst.reconnectMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	resp, body, err := l.serverCall(ctx, http.MethodGet, origin, "/healthz", nil, nil)
	if err != nil || resp.StatusCode != http.StatusOK || body["ok"] != true || body["kernel"] != "obserpd" || ctx.Err() != nil {
		return "", errors.New("server verification failed")
	}
	return l.inst.setServerOrigin(origin)
}

// Serve only the origin verified by the local CLI for this process, never a forwarded request.
func (rt *daemonRuntime) handlePhoneAddress(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	host, port, _ := net.SplitHostPort(r.Host)
	remote, _, _ := net.SplitHostPort(r.RemoteAddr)
	scheme := "http://"
	if r.TLS != nil {
		scheme = "https://"
	}
	// The Mac window uses localhost, while Serve targets the numeric loopback listener.
	if !isLoopbackListenHost(host) || !isLoopbackListenHost(remote) || rt.listenOrigin != scheme+"127.0.0.1:"+port ||
		!strings.EqualFold(r.Header.Get("Origin"), scheme+r.Host) || r.Header.Get("X-Forwarded-For") != "" ||
		r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-Host") != "" {
		http.NotFound(w, r)
		return
	}
	origin, err := rt.env.TailscaleCLI.TailnetOrigin(rt.listenOrigin)
	if err != nil || !mobileAddress.MatchString(origin) {
		rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "no_private_server"})
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]string{"origin": origin})
}
