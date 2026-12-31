package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

// Phones never run the LLM, OCR or Whisper themselves: the organisation's server is the AI engine.
// A local-only phone kernel forwards its AI routes to the linked server, authenticated as the
// user's own session on that server. That session comes from signing in to the server
// (POST /api/mobile/ai-link) and lives in its own HttpOnly cookie, bound to the server origin,
// so the phone's local session never leaves the device and a 401 still means "signed out here".
const (
	aiLinkCookieName = "obserp_ai_link"
	// aiLinkForwardRoute is reachable only through the root handler, which stores the real path.
	aiLinkForwardRoute = "/api/mobile/ai-link/forward"
)

type aiLinkPathKey struct{}

// isAILinkPath: every model-using route (KB, voice, receipt OCR, AI Agent chat and its
// conversations, memories, RAG, status/models) lives on the org server, so a phone never mixes
// local and server AI state. /api/v2/ai/tailscale is the phone's own legacy setting.
func isAILinkPath(p string) bool {
	return (strings.HasPrefix(p, "/api/v2/ai/") && p != "/api/v2/ai/tailscale") ||
		strings.HasPrefix(p, "/api/v2/kb/articles/")
}

// aiLinkCookie is the server's own session cookie plus the origin that issued it.
type aiLinkCookie struct{ Origin, Name, Value string }

func (c aiLinkCookie) httpCookie(src *http.Cookie) *http.Cookie {
	out := &http.Cookie{
		Name:     aiLinkCookieName,
		Value:    c.Origin + "|" + c.Name + "|" + c.Value,
		Path:     "/api/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	}
	if src != nil {
		out.Expires, out.MaxAge = src.Expires, src.MaxAge
	}
	return out
}

func clearedAILinkCookie() *http.Cookie {
	return &http.Cookie{Name: aiLinkCookieName, Path: "/api/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1}
}

// readAILinkCookie returns the server cookie only when it was issued by origin, so changing the
// server address never sends one server's session to another.
func readAILinkCookie(r *http.Request, origin string) (aiLinkCookie, bool) {
	ck, err := r.Cookie(aiLinkCookieName)
	if err != nil {
		return aiLinkCookie{}, false
	}
	parts := strings.SplitN(ck.Value, "|", 3)
	if len(parts) != 3 || parts[0] != origin || !isServerSessionCookie(parts[1]) || parts[2] == "" {
		return aiLinkCookie{}, false
	}
	return aiLinkCookie{Origin: parts[0], Name: parts[1], Value: parts[2]}, true
}

func isServerSessionCookie(name string) bool {
	return name == kernel.DefaultCookieName || name == kernel.HostCookieName
}

func serverSessionCookie(resp *http.Response) *http.Cookie {
	for _, c := range resp.Cookies() {
		if isServerSessionCookie(c.Name) && c.Value != "" && c.MaxAge >= 0 {
			return c
		}
	}
	return nil
}

func writeAIServerState(w http.ResponseWriter, code, origin string) {
	msg := "ยังไม่ได้เชื่อมต่อเซิร์ฟเวอร์ AI ขององค์กร (ตั้งค่า → เชื่อมต่อ)"
	if code == "ai_server_unreachable" {
		msg = "ติดต่อเซิร์ฟเวอร์ AI ขององค์กรไม่ได้ ตรวจสอบ Tailscale แล้วลองอีกครั้ง"
	}
	rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{
		"error":         code,
		"server_origin": origin,
		"message":       msg,
	})
}

type mobileAILink struct {
	rt        *daemonRuntime
	inst      *MobileInstance
	client    *http.Client
	transport http.RoundTripper
}

func newMobileAILink(rt *daemonRuntime, inst *MobileInstance, clientOverride *http.Client) *mobileAILink {
	tr := cloneTLSTransportForProxy(clientOverride, true)
	return &mobileAILink{
		rt:        rt,
		inst:      inst,
		transport: tr,
		client: &http.Client{
			Transport: tr,
			Timeout:   20 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// routeLocalOnly sends the AI routes through the kernel (Host, CSRF and session guards) to the
// forward handler; everything else stays on the phone.
func (l *mobileAILink) routeLocalOnly(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if !isAILinkPath(p) {
		l.rt.server.ServeHTTP(w, r)
		return
	}
	if path.Clean(p) != p {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_path"})
		return
	}
	fwd := r.Clone(context.WithValue(r.Context(), aiLinkPathKey{}, p))
	fwd.URL.Path, fwd.URL.RawPath = aiLinkForwardRoute, ""
	l.rt.server.ServeHTTP(w, fwd)
}

func (l *mobileAILink) forward(w http.ResponseWriter, r *http.Request) {
	target, _ := r.Context().Value(aiLinkPathKey{}).(string)
	if target == "" {
		http.NotFound(w, r)
		return
	}
	if _, _, ok := rpcutil.RequireActor(w, r, l.rt.actorResolver, l.rt.now(), ""); !ok {
		return
	}
	origin := l.inst.getServerOrigin()
	link, ok := readAILinkCookie(r, origin)
	if !ok {
		writeAIServerState(w, "ai_server_unlinked", origin)
		return
	}
	originURL, err := url.Parse(origin)
	if err != nil {
		writeAIServerState(w, "ai_server_unlinked", origin)
		return
	}
	proxy := &httputil.ReverseProxy{
		FlushInterval: -1,
		Transport:     l.transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(originURL)
			pr.Out.URL.Path, pr.Out.URL.RawPath = target, ""
			pr.Out.Host = originURL.Host
			for _, h := range []string{"Cookie", "Authorization", "Referer", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded"} {
				pr.Out.Header.Del(h)
			}
			pr.Out.Header.Set("Origin", origin)
			pr.Out.AddCookie(&http.Cookie{Name: link.Name, Value: link.Value})
		},
		ModifyResponse: func(resp *http.Response) error {
			renewed := serverSessionCookie(resp)
			resp.Header.Del("Set-Cookie")
			if resp.StatusCode == http.StatusUnauthorized {
				// Signed out on the server, not on the phone: report the link state instead.
				body, _ := json.Marshal(map[string]any{
					"error":         "ai_server_unlinked",
					"reason":        "server_session_expired",
					"server_origin": origin,
					"message":       "เซสชันบนเซิร์ฟเวอร์ AI หมดอายุ เชื่อมต่อใหม่ที่ ตั้งค่า → เชื่อมต่อ",
				})
				_ = resp.Body.Close()
				resp.StatusCode = http.StatusServiceUnavailable
				resp.Status = "503 Service Unavailable"
				resp.Body = io.NopCloser(bytes.NewReader(body))
				resp.ContentLength = int64(len(body))
				resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
				resp.Header.Set("Content-Type", "application/json; charset=utf-8")
				resp.Header.Del("Content-Encoding")
				resp.Header.Add("Set-Cookie", clearedAILinkCookie().String())
				return nil
			}
			if renewed != nil {
				resp.Header.Add("Set-Cookie", aiLinkCookie{Origin: origin, Name: renewed.Name, Value: renewed.Value}.httpCookie(renewed).String())
			}
			return nil
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, _ error) {
			writeAIServerState(rw, "ai_server_unreachable", origin)
		},
	}
	proxy.ServeHTTP(w, r)
}

func (l *mobileAILink) serverCall(ctx context.Context, method, origin, p string, body any, link *aiLinkCookie) (*http.Response, map[string]any, error) {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, nil, err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, origin+p, rdr)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Origin", origin)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if link != nil {
		req.AddCookie(&http.Cookie{Name: link.Name, Value: link.Value})
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	var payload map[string]any
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&payload)
	return resp, payload, nil
}

// handle serves GET (link status), POST (sign in to the server) and DELETE (unlink).
func (l *mobileAILink) handle(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost, http.MethodDelete) {
		return
	}
	if !l.inst.localOnly {
		// Shared mode: every API call already goes to the server with the user's server session.
		if r.Method != http.MethodGet {
			rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "ai_link_shared_mode"})
			return
		}
		origin := l.inst.getServerOrigin()
		resp, _, err := l.serverCall(r.Context(), http.MethodGet, origin, "/healthz", nil, nil)
		reachable := err == nil && resp.StatusCode == http.StatusOK
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"local_only": false, "linked": reachable, "reachable": reachable, "server_origin": origin})
		return
	}
	if _, _, ok := rpcutil.RequireActor(w, r, l.rt.actorResolver, l.rt.now(), ""); !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		l.status(w, r)
	case http.MethodPost:
		l.link(w, r)
	case http.MethodDelete:
		origin := l.inst.getServerOrigin()
		if link, ok := readAILinkCookie(r, origin); ok {
			// Best effort: end the server session too.
			_, _, _ = l.serverCall(r.Context(), http.MethodPost, origin, "/api/auth/logout", nil, &link)
		}
		http.SetCookie(w, clearedAILinkCookie())
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"local_only": true, "linked": false, "server_origin": origin})
	}
}

func (l *mobileAILink) status(w http.ResponseWriter, r *http.Request) {
	origin := l.inst.getServerOrigin()
	out := map[string]any{"local_only": true, "linked": false, "server_origin": origin}
	link, ok := readAILinkCookie(r, origin)
	if !ok {
		rpcutil.WriteJSON(w, http.StatusOK, out)
		return
	}
	resp, payload, err := l.serverCall(r.Context(), http.MethodGet, origin, "/api/auth/session", nil, &link)
	switch {
	case err != nil:
		out["reachable"] = false
	case resp.StatusCode == http.StatusOK:
		out["linked"], out["reachable"] = true, true
		out["email"], out["org_name"] = payload["email"], payload["org_name"]
	case resp.StatusCode == http.StatusUnauthorized:
		out["reachable"] = true
		out["reason"] = "server_session_expired"
		http.SetCookie(w, clearedAILinkCookie())
	default:
		out["reachable"] = false
	}
	rpcutil.WriteJSON(w, http.StatusOK, out)
}

// Preserve a server cooldown without copying cookies, arbitrary headers, or the
// server's response body to the phone.
func mobileLinkRateLimited(w http.ResponseWriter, resp *http.Response, payload map[string]any) bool {
	if resp.StatusCode != http.StatusTooManyRequests {
		return false
	}
	seconds, err := strconv.ParseUint(resp.Header.Get("Retry-After"), 10, 32)
	if err != nil || seconds == 0 {
		seconds = 0
		if n, ok := payload["retry_after"].(float64); ok && n >= 1 && n < 1<<32 && n == float64(uint64(n)) {
			seconds = uint64(n)
		}
	}
	if seconds > 0 {
		writeTooManyAttempts(w, time.Duration(seconds)*time.Second)
	} else {
		rpcutil.WriteJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too_many_attempts"})
	}
	return true
}

func (l *mobileAILink) link(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Origin   string `json:"origin"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := rpcutil.DecodeJSON(r, 8*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if strings.TrimSpace(req.Email) == "" || req.Password == "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "email_and_password_required"})
		return
	}
	if strings.TrimSpace(req.Origin) != "" {
		if _, err := l.inst.setServerOrigin(req.Origin); err != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_tailscale_origin"})
			return
		}
	}
	origin := l.inst.getServerOrigin()
	// The server's own sign-in, rate limits and 2FA apply. Its 401s become 400 here because a
	// 401 from the phone kernel means the phone session ended.
	resp, payload, err := l.serverCall(r.Context(), http.MethodPost, origin, "/api/auth/login", map[string]string{"email": req.Email, "password": req.Password}, nil)
	if err != nil {
		writeAIServerState(w, "ai_server_unreachable", origin)
		return
	}
	if mobileLinkRateLimited(w, resp, payload) {
		return
	}
	srvCookie := serverSessionCookie(resp)
	if resp.StatusCode != http.StatusOK || srvCookie == nil {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "ai_link_signin_failed", "server_error": payload["error"]})
		return
	}
	link := aiLinkCookie{Origin: origin, Name: srvCookie.Name, Value: srvCookie.Value}
	if needsMFA, _ := payload["needs_mfa"].(bool); needsMFA {
		code := strings.TrimSpace(req.Code)
		if code == "" {
			_, _, _ = l.serverCall(r.Context(), http.MethodPost, origin, "/api/auth/logout", nil, &link)
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "ai_link_totp_required"})
			return
		}
		mfaResp, mfaPayload, mErr := l.serverCall(r.Context(), http.MethodPost, origin, "/api/auth/mfa/totp", map[string]string{"code": code}, &link)
		if mErr != nil {
			writeAIServerState(w, "ai_server_unreachable", origin)
			return
		}
		stepped := serverSessionCookie(mfaResp)
		if mfaResp.StatusCode != http.StatusOK || stepped == nil {
			_, _, _ = l.serverCall(r.Context(), http.MethodPost, origin, "/api/auth/logout", nil, &link)
			if mobileLinkRateLimited(w, mfaResp, mfaPayload) {
				return
			}
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "ai_link_totp_failed", "server_error": mfaPayload["error"]})
			return
		}
		srvCookie, payload = stepped, mfaPayload
		link.Name, link.Value = stepped.Name, stepped.Value
	}
	http.SetCookie(w, link.httpCookie(srvCookie))
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"local_only":    true,
		"linked":        true,
		"server_origin": origin,
		"email":         payload["email"],
		"org_name":      payload["org_name"],
	})
}
