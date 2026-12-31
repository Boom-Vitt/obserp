package bundle

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Fixed windows allow 5 failed passwords/account and 50/IP per 15 minutes.
// Success resets the account only; an owned account cannot wash the IP budget.
// Pending attempts reserve slots before verification. At capacity, fail closed
// rather than evict a live lockout. State is process-local and resets on restart.
const (
	loginWindow         = 15 * time.Minute
	accountFailureLimit = 5
	ipFailureLimit      = 50
	maxLoginBuckets     = 10000
)

type loginBucket struct {
	failures, pending int
	expires           time.Time
	// reported is set by the first refusal of a window: one lockout event per window.
	reported bool
}

// PasswordLimiter shares one bounded account and IP budget per sign-in service.
type PasswordLimiter struct {
	sync.Mutex
	buckets map[[32]byte]*loginBucket
	now     func() time.Time
}

func NewPasswordLimiter(now func() time.Time) *PasswordLimiter {
	return &PasswordLimiter{buckets: make(map[[32]byte]*loginBucket), now: now}
}

// Begin reserves a verification slot. If retry is zero, call finish exactly once
// with the verification status. A server error releases the slot without charging it.
// Each exhausted scope ("account", "ip") is reported once per window.
// Pending slots alone cause a brief refusal without a lockout event.
func (l *PasswordLimiter) Begin(account, ip string) (func(int), time.Duration, []string) {
	l.Lock()
	defer l.Unlock()
	now := l.now()
	for key, bucket := range l.buckets {
		if !now.Before(bucket.expires) {
			delete(l.buckets, key)
		}
	}
	keys := [2][32]byte{sha256.Sum256([]byte("account:" + account)), sha256.Sum256([]byte("ip:" + ip))}
	limits := [2]int{accountFailureLimit, ipFailureLimit}
	var buckets [2]*loginBucket
	missing := 0
	var retry time.Duration
	var lockouts []string
	for i, key := range keys {
		buckets[i] = l.buckets[key]
		if buckets[i] == nil {
			missing++
			continue
		}
		if buckets[i].failures >= limits[i] {
			retry = max(retry, time.Second, buckets[i].expires.Sub(now))
			if !buckets[i].reported {
				buckets[i].reported = true
				lockouts = append(lockouts, [2]string{"account", "ip"}[i])
			}
		} else if buckets[i].failures+buckets[i].pending >= limits[i] {
			retry = max(retry, time.Second)
		}
	}
	if retry > 0 {
		return nil, retry, lockouts
	}
	if len(l.buckets)+missing > maxLoginBuckets {
		return nil, loginWindow, nil
	}
	for i, key := range keys {
		if buckets[i] == nil {
			buckets[i] = &loginBucket{expires: now.Add(loginWindow)}
			l.buckets[key] = buckets[i]
		}
		buckets[i].pending++
	}
	return func(status int) {
		l.Lock()
		defer l.Unlock()
		for i, bucket := range buckets {
			// A late completion belongs to the window that reserved it. The
			// account and the IP can roll over at different times.
			if l.buckets[keys[i]] != bucket {
				continue
			}
			bucket.pending--
			if status >= 200 && status < 300 && i == 0 {
				bucket.failures = 0
			} else if status == 400 || status == 401 || status == 403 || status == 422 {
				bucket.failures++
			}
			if bucket.pending == 0 && bucket.failures == 0 {
				delete(l.buckets, keys[i])
			}
		}
	}, 0, nil
}

type loginResponse struct {
	http.ResponseWriter
	status int
}

func (w *loginResponse) WriteHeader(status int) {
	if w.status == 0 && status >= 200 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *loginResponse) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

func limitPasswordLogins(next http.Handler) http.Handler {
	limiter := NewPasswordLimiter(time.Now)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || strings.TrimSuffix(r.URL.Path, "/") != "/auth/v1/token" {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32*1024))
		if err != nil {
			http.Error(w, "Auth payload too large", http.StatusRequestEntityTooLarge)
			return
		}
		r.Body.Close()
		r.Body = io.NopCloser(bytes.NewReader(body))
		// GoTrue uses FormValue for grant_type, but JSON for credentials regardless
		// of Content-Type. Keep both parsers aligned with the pinned provider.
		parsed := r.Clone(r.Context())
		parsed.Body = io.NopCloser(bytes.NewReader(body))
		if parsed.FormValue("grant_type") != "password" {
			next.ServeHTTP(w, r)
			return
		}
		var account struct {
			Email string `json:"email"`
			Phone string `json:"phone"`
		}
		if err := json.Unmarshal(body, &account); err != nil {
			http.Error(w, "Invalid Auth payload", http.StatusBadRequest)
			return
		}
		identity := "email:" + strings.ToLower(strings.TrimSpace(account.Email))
		if account.Email == "" {
			identity = "phone:" + strings.ReplaceAll(strings.TrimPrefix(account.Phone, "+"), " ", "")
		}
		ip := authClientIP(r)
		finish, retry, lockouts := limiter.Begin(identity, ip)
		for _, scope := range lockouts {
			recordLoginEvent("lockout", identity, scope, ip, r.UserAgent())
		}
		if retry > 0 {
			writeAuthRateLimit(w, retry)
			return
		}
		response := &loginResponse{ResponseWriter: w}
		defer func() {
			finish(response.status)
			// The same statuses the limiter counts as a refused password.
			if s := response.status; s == 400 || s == 401 || s == 403 || s == 422 {
				recordLoginEvent("sign_in_failed", identity, "account", ip, r.UserAgent())
			}
		}()
		next.ServeHTTP(response, r)
	})
}

func limitOTPVerifications(next http.Handler) http.Handler {
	limiter := NewPasswordLimiter(time.Now)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if r.Method != http.MethodPost || len(parts) != 5 || parts[0] != "auth" || parts[1] != "v1" || parts[2] != "factors" || parts[4] != "verify" || !operatorUUID.MatchString(strings.ToLower(parts[3])) {
			next.ServeHTTP(w, r)
			return
		}
		factor, ip := strings.ToLower(parts[3]), authClientIP(r)
		finish, retry, lockouts := limiter.Begin(factor, ip)
		for _, scope := range lockouts {
			recordMFAEvent(factor, "lockout", scope, ip, r.UserAgent())
		}
		if retry > 0 {
			writeAuthRateLimit(w, retry)
			return
		}
		response := &loginResponse{ResponseWriter: w}
		defer func() {
			finish(response.status)
			if s := response.status; s == 400 || s == 401 || s == 403 || s == 422 {
				recordMFAEvent(factor, "verify_failed", "account", ip, r.UserAgent())
			}
		}()
		next.ServeHTTP(response, r)
	})
}

func writeAuthRateLimit(w http.ResponseWriter, retry time.Duration) {
	seconds := int((retry + time.Second - 1) / time.Second)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	w.WriteHeader(http.StatusTooManyRequests)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": "Too many attempts. Please try again later.", "code": "rate_limited", "retryAfterSeconds": seconds})
}
