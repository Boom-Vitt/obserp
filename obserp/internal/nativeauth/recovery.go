package nativeauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// RecoveryCodeCount is how many one-time recovery codes an enrollment issues.
const RecoveryCodeCount = 10

// ErrInvalidRecoveryCode rejects an unknown or already used recovery code.
var ErrInvalidRecoveryCode = errors.New("nativeauth: invalid or used recovery code")

// RecoveryCodeStore is implemented by stores that keep hashed one-time recovery codes.
type RecoveryCodeStore interface {
	// ConsumeRecoveryCode deletes one unused code of userID matching hash and reports the codes left.
	ConsumeRecoveryCode(ctx context.Context, userID, hash string) (left int, ok bool, err error)
}

var recoveryEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewRecoveryCodes returns RecoveryCodeCount codes shaped XXXXX-XXXXX (50 random bits each)
// and the SHA-256 hashes that are stored in their place.
func NewRecoveryCodes() (codes, hashes []string, err error) {
	for len(codes) < RecoveryCodeCount {
		raw := make([]byte, 7)
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, err
		}
		plain := recoveryEncoding.EncodeToString(raw)[:10]
		codes = append(codes, plain[:5]+"-"+plain[5:])
		hashes = append(hashes, HashRecoveryCode(plain))
	}
	return codes, hashes, nil
}

// HashRecoveryCode normalizes a typed code (case, spaces, dash) and returns its SHA-256 hex,
// or "" when the input cannot be a recovery code.
func HashRecoveryCode(typed string) string {
	plain := strings.ToUpper(strings.NewReplacer("-", "", " ", "", "\t", "").Replace(typed))
	if len(plain) != 10 || strings.Trim(plain, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		return ""
	}
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// StepUpRecoveryCode burns one recovery code of the session's account and upgrades the session to aal2.
// The account must still hold a verified TOTP factor; the codes stand in for it, never replace it.
func (s *Service) StepUpRecoveryCode(ctx context.Context, sessionID, code string) (AuthResult, error) {
	codes, ok := s.store.(RecoveryCodeStore)
	if !ok {
		return AuthResult{}, ErrFactorNotFound
	}
	now := s.now()
	sess, err := s.store.GetSession(ctx, sessionID)
	if err != nil || sess.RevokedAt != nil || (sess.NotAfter != nil && !now.Before(*sess.NotAfter)) {
		return AuthResult{}, ErrSessionRevoked
	}
	var totpID string
	factors, err := s.store.ListVerifiedFactors(ctx, sess.UserID)
	if err != nil {
		return AuthResult{}, err
	}
	for _, f := range factors {
		if f.FactorType == "totp" {
			totpID = f.ID
			break
		}
	}
	if totpID == "" {
		return AuthResult{}, ErrFactorNotFound
	}
	user, sess, _, err := s.loadVerifiedFactor(ctx, sessionID, totpID, "totp", now)
	if err != nil {
		return AuthResult{}, err
	}
	hash := HashRecoveryCode(code)
	if hash == "" {
		return AuthResult{}, ErrInvalidRecoveryCode
	}
	left, ok, err := codes.ConsumeRecoveryCode(ctx, user.ID, hash)
	if err != nil {
		return AuthResult{}, err
	}
	if !ok {
		return AuthResult{}, ErrInvalidRecoveryCode
	}
	if err := s.store.UpdateSessionAAL(ctx, sess.ID, erpwire.AAL2); err != nil {
		return AuthResult{}, err
	}
	sess.AAL = erpwire.AAL2
	jwtStr, err := s.MintAccessJWT(user, sess)
	if err != nil {
		return AuthResult{}, err
	}
	return AuthResult{AccessToken: jwtStr, Session: sess, User: user, RecoveryCodesLeft: &left}, nil
}
