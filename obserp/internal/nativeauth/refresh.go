package nativeauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"sync"
	"time"
)

var (
	// ErrRefreshTokenInvalid wraps every definitive refresh denial: unknown, expired or
	// reused refresh token, revoked or expired session, or a banned user.
	ErrRefreshTokenInvalid = errors.New("nativeauth: refresh token is invalid")
	// ErrRefreshTokenReused is returned by a RefreshTokenStore when an already rotated
	// token is presented again; Service.Refresh then revokes the whole session.
	ErrRefreshTokenReused = errors.New("nativeauth: refresh token reused")
)

// refreshReuseGrace lets a burst of requests that all carry the same pre-rotation
// cookie share one rotation instead of tripping reuse detection.
const refreshReuseGrace = 30 * time.Second

// RefreshTokenStore persists SHA-256 hashes of rotating refresh tokens (auth.refresh_tokens).
// Stores that do not implement it simply get no transparent refresh.
type RefreshTokenStore interface {
	// ReplaceRefreshToken revokes every active token of sessionID and stores newHash as its only active one.
	ReplaceRefreshToken(ctx context.Context, sessionID, userID, newHash string) error
	// RotateRefreshToken revokes oldHash when it is an active token of sessionID and stores newHash.
	// It returns ErrRefreshTokenReused for an already revoked oldHash and ErrRefreshTokenInvalid for an unknown one.
	RotateRefreshToken(ctx context.Context, sessionID, userID, oldHash, newHash string) error
}

type refreshResult struct {
	oldHash string
	at      time.Time
	res     AuthResult
	token   string
}

// refreshState is the per-Service single-flight: striped locks serialize refreshes of one
// session, and the last rotation per session answers its concurrent burst.
type refreshState struct {
	locks  [64]sync.Mutex
	mu     sync.Mutex
	recent map[string]refreshResult
}

func (r *refreshState) lock(sessionID string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(sessionID))
	return &r.locks[h.Sum32()%uint32(len(r.locks))]
}

func (r *refreshState) get(sessionID string) (refreshResult, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.recent[sessionID]
	return c, ok
}

func (r *refreshState) put(sessionID string, c refreshResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.recent == nil {
		r.recent = make(map[string]refreshResult)
	}
	for id, old := range r.recent {
		if c.at.Sub(old.at) >= refreshReuseGrace {
			delete(r.recent, id)
		}
	}
	r.recent[sessionID] = c
}

// HashRefreshToken returns the hex SHA-256 digest stored in place of a raw refresh token.
func HashRefreshToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newRefreshToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// IssueRefreshToken starts a new refresh-token chain for sess, revoking any earlier chain.
// It returns "" without error when the store cannot persist refresh tokens.
func (s *Service) IssueRefreshToken(ctx context.Context, sess SessionRecord) (string, error) {
	rs, ok := s.store.(RefreshTokenStore)
	if !ok || sess.ID == "" || sess.UserID == "" {
		return "", nil
	}
	token, err := newRefreshToken()
	if err != nil {
		return "", err
	}
	if err := rs.ReplaceRefreshToken(ctx, sess.ID, sess.UserID, HashRefreshToken(token)); err != nil {
		return "", err
	}
	return token, nil
}

// Refresh rotates refreshToken for sessionID and mints a new access token after re-checking
// that the session is live and the user is not banned. Concurrent calls with the same token
// share one rotation; a reused token outside that window revokes the session.
// Definitive denials wrap ErrRefreshTokenInvalid; other errors are transient.
func (s *Service) Refresh(ctx context.Context, sessionID, userID, refreshToken string) (AuthResult, string, error) {
	deny := func(cause error) (AuthResult, string, error) {
		return AuthResult{}, "", fmt.Errorf("%w: %w", ErrRefreshTokenInvalid, cause)
	}
	rs, ok := s.store.(RefreshTokenStore)
	if !ok || strings.TrimSpace(sessionID) == "" || userID == "" || refreshToken == "" {
		return deny(errors.New("refresh unavailable"))
	}
	oldHash := HashRefreshToken(refreshToken)
	l := s.refresh.lock(sessionID)
	l.Lock()
	defer l.Unlock()

	now := s.now()
	sess, err := s.store.GetSession(ctx, sessionID)
	if errors.Is(err, ErrSessionRevoked) {
		return deny(err)
	}
	if err != nil {
		return AuthResult{}, "", err
	}
	if sess.UserID != userID || sess.RevokedAt != nil || (sess.NotAfter != nil && !now.Before(*sess.NotAfter)) {
		return deny(ErrSessionRevoked)
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if errors.Is(err, ErrInvalidCredentials) {
		return deny(err)
	}
	if err != nil {
		return AuthResult{}, "", err
	}
	if user.BannedUntil != nil && now.Before(*user.BannedUntil) {
		return deny(ErrUserBanned)
	}

	if c, ok := s.refresh.get(sessionID); ok && c.oldHash == oldHash && now.Sub(c.at) < refreshReuseGrace {
		return c.res, c.token, nil
	}

	token, err := newRefreshToken()
	if err != nil {
		return AuthResult{}, "", err
	}
	if err := rs.RotateRefreshToken(ctx, sessionID, userID, oldHash, HashRefreshToken(token)); err != nil {
		if errors.Is(err, ErrRefreshTokenReused) {
			// Rotation theft signal: both the thief and the owner lose the session.
			_ = s.store.RevokeSession(ctx, sessionID, now.UTC())
			return deny(err)
		}
		return AuthResult{}, "", err
	}
	jwtStr, err := s.MintAccessJWT(user, sess)
	if err != nil {
		return AuthResult{}, "", err
	}
	res := AuthResult{AccessToken: jwtStr, Session: sess, User: user}
	s.refresh.put(sessionID, refreshResult{oldHash: oldHash, at: now, res: res, token: token})
	return res, token, nil
}
