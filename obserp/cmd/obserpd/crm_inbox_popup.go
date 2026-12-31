package main

import (
	"fmt"
	"html"
	"net/http"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

const metaPopupCallback = "/oauth/meta/callback"

// Only the opener receives the random poll token. Meta sees its one-way derivative.
func popupState(pollToken string) string { return sha256Hex("meta-popup:" + pollToken) }

type popupLogin struct {
	org, user, origin string
	expires           time.Time
	code              string
	received          bool
	status            int
	result            any
}

func handlePopupWait(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(w, "กำลังเปิด Facebook Login…")
}

func (rt *daemonRuntime) handleMetaPopupCallback(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	q := r.URL.Query()
	state, code := q.Get("state"), q.Get("code")
	rt.inboxMu.Lock()
	login := rt.inboxPolls[state]
	valid := login != nil && !login.received && rt.now().Before(login.expires) && requestOriginFromHTTP(r) == login.origin
	if valid {
		login.received = true
		if q.Has("error") || code == "" || len(code) > 4096 {
			login.status, login.result = http.StatusOK, map[string]string{"status": "error", "message": "ยกเลิกหรือไม่ได้รับรหัสยืนยันจาก Facebook"}
		} else {
			login.code = code
		}
	}
	rt.inboxMu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	msg := "กลับไปที่หน้าหลักของ obserp เพื่อดำเนินการต่อ"
	if !valid {
		w.WriteHeader(http.StatusBadRequest)
		msg = "ลิงก์ยืนยันหมดอายุหรือถูกใช้แล้ว กรุณาเริ่มใหม่ใน obserp"
	}
	fmt.Fprintf(w, `<!doctype html><html lang="th"><meta charset="utf-8"><title>Facebook Login · obserp</title><p>%s</p><script nonce="%s">window.close()</script></html>`, msg, html.EscapeString(kernel.CSPNonce(r.Context())))
}

func (rt *daemonRuntime) handleMetaPopupPoll(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	now := rt.now()
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	if !rt.hasEffectiveInboxManageAccess(ctx, r, actor) {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	state := popupState(r.URL.Query().Get("poll_token"))
	rt.inboxMu.Lock()
	login := rt.inboxPolls[state]
	if login == nil || login.org != actor.OrgID() || login.user != actor.UserID() || !now.Before(login.expires) {
		rt.inboxMu.Unlock()
		rpcutil.WriteError(w, erpwire.ErrNotFound)
		return
	}
	code, status, result := login.code, login.status, login.result
	login.code = "" // A concurrent poll stays pending while the first exchanges the code.
	rt.inboxMu.Unlock()
	if code != "" {
		status, result = rt.completeMetaLogin(ctx, actor, sha256Hex("popup-grant:"+state), code, metaPopupCallback, "", now)
		rt.inboxMu.Lock()
		login.status, login.result = status, result
		rt.inboxMu.Unlock()
	}
	if status == 0 {
		status, result = http.StatusOK, map[string]string{"status": "pending"}
	}
	rpcutil.WriteJSON(w, status, result)
}
