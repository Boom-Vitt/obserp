package main

import (
	"context"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

const (
	// maxSecondStepFailures wrong codes (TOTP or recovery) lock an account's second step for secondStepLockout.
	maxSecondStepFailures = 5
	secondStepLockout     = 5 * time.Minute
)

type secondStepFailures struct {
	count int
	until time.Time
}

// mustEnroll reports whether an account without any verified factor owes a TOTP enrollment
// under the installation policy before it may hold a session.
func (h *authHandlers) mustEnroll(ctx context.Context, hasFactor bool) (bool, error) {
	if hasFactor {
		return false, nil
	}
	store, ok := h.store.(signupCapableStore)
	if !ok {
		return false, nil
	}
	return store.TOTPRequired(ctx)
}

// secondStepLocked writes 429 and reports true while userID is locked out.
func (h *authHandlers) secondStepLocked(w http.ResponseWriter, userID string) bool {
	now := h.now()
	h.mu.Lock()
	f := h.failures[userID]
	h.mu.Unlock()
	if !now.Before(f.until) {
		return false
	}
	writeTooManyAttempts(w, f.until.Sub(now))
	return true
}

// recordSecondStep counts a wrong code (reset on success) and writes 429 when it reaches the limit.
func (h *authHandlers) recordSecondStep(w http.ResponseWriter, userID string, wrong bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !wrong {
		delete(h.failures, userID)
		return false
	}
	f := h.failures[userID]
	f.count++
	if f.count < maxSecondStepFailures {
		h.failures[userID] = f
		return false
	}
	h.failures[userID] = secondStepFailures{until: h.now().Add(secondStepLockout)}
	writeTooManyAttempts(w, secondStepLockout)
	return true
}

func writeTooManyAttempts(w http.ResponseWriter, wait time.Duration) {
	secs := int(wait.Round(time.Second).Seconds())
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	rpcutil.WriteJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too_many_attempts", "retry_after": secs})
}

func (h *authHandlers) handleMFARecovery(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	sess, ok := kernel.SessionFromContext(r.Context())
	if !ok || sess.SessionID == "" {
		rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication_required"})
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if err := rpcutil.DecodeJSON(r, 1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if strings.TrimSpace(req.Code) == "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "recovery_code_required"})
		return
	}
	if h.secondStepLocked(w, sess.UserID) {
		return
	}
	res, err := h.svc.StepUpRecoveryCode(r.Context(), sess.SessionID, req.Code)
	if h.recordSecondStep(w, sess.UserID, err == nativeauth.ErrInvalidRecoveryCode) {
		return
	}
	if err != nil {
		h.writeAuthError(w, err)
		return
	}
	if err := h.writeVaultSession(w, r, res); err != nil {
		log.Printf("obserpd auth: session seal failed: %v", err)
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "session_seal_failed"})
	}
}
