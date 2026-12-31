package syncmesh

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

const (
	DefaultLeaseTTL = 72 * time.Hour
	MinLeaseTTL     = 8 * time.Hour
	MaxLeaseTTL     = 168 * time.Hour
	leaseHKDFInfo   = "obserp-mobile-key-lease-v1"
)

var (
	// ErrLeaseExpired refuses offline DEK use or offline sync past the hub-issued expiry window.
	ErrLeaseExpired = errors.New("syncmesh: offline key lease expired; wipe local database")
	// ErrLeaseInvalid rejects tampered, wrongly signed, or malformed key leases.
	ErrLeaseInvalid = errors.New("syncmesh: invalid or tampered key lease")
)

// KeyLease holds a 72h-bounded, hub-signed, AEAD-wrapped SQLCipher/local vault key lease.
type KeyLease struct {
	DeviceID        string   `cbor:"1,keyasint" json:"device_id"`
	OrgID           string   `cbor:"2,keyasint" json:"org_id"`
	UserID          string   `cbor:"3,keyasint" json:"user_id"`
	AllowedBranches []string `cbor:"4,keyasint" json:"allowed_branches"`
	IssuedAt        int64    `cbor:"5,keyasint" json:"issued_at"`
	ExpiresAt       int64    `cbor:"6,keyasint" json:"expires_at"`
	WrappedDEK      []byte   `cbor:"7,keyasint" json:"wrapped_dek"`
	HubSignature    []byte   `cbor:"8,keyasint" json:"hub_signature"`
}

func leaseSigningPayload(l KeyLease) []byte {
	branches := append([]string(nil), l.AllowedBranches...)
	slices.Sort(branches)
	canonical := strings.Join([]string{
		l.DeviceID,
		l.OrgID,
		l.UserID,
		strings.Join(branches, ","),
	}, "|")
	buf := make([]byte, 0, len(canonical)+16+len(l.WrappedDEK))
	buf = append(buf, canonical...)
	var ts [16]byte
	binary.LittleEndian.PutUint64(ts[0:8], uint64(l.IssuedAt))
	binary.LittleEndian.PutUint64(ts[8:16], uint64(l.ExpiresAt))
	buf = append(buf, ts[:]...)
	buf = append(buf, l.WrappedDEK...)
	return buf
}

func leaseAAD(l KeyLease) []byte {
	var ts [8]byte
	binary.LittleEndian.PutUint64(ts[:], uint64(l.ExpiresAt))
	out := []byte("obserp-lease-v1|" + l.DeviceID + "|" + l.OrgID + "|")
	return append(out, ts[:]...)
}

// IssueKeyLease wraps a 32-byte database encryption key using wrapKey (HKDF + XChaCha20-Poly1305)
// and signs the lease metadata + wrapped key with hubPriv for offline enforcement up to ttl.
func IssueKeyLease(scope DeviceScope, dek, wrapKey []byte, hubPriv ed25519.PrivateKey, ttl time.Duration, now time.Time) (KeyLease, error) {
	if strings.TrimSpace(scope.DeviceID) == "" || strings.TrimSpace(scope.OrgID) == "" || strings.TrimSpace(scope.UserID) == "" {
		return KeyLease{}, ErrLeaseInvalid
	}
	if len(dek) != 32 || len(wrapKey) < 32 || len(hubPriv) != ed25519.PrivateKeySize {
		return KeyLease{}, ErrLeaseInvalid
	}
	if ttl == 0 {
		ttl = DefaultLeaseTTL
	}
	if ttl < MinLeaseTTL || ttl > MaxLeaseTTL {
		return KeyLease{}, ErrLeaseInvalid
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	derived, err := hkdf.Key(sha256.New, wrapKey, nil, leaseHKDFInfo, chacha20poly1305.KeySize)
	if err != nil {
		return KeyLease{}, err
	}
	defer clear(derived)
	aead, err := chacha20poly1305.NewX(derived)
	if err != nil {
		return KeyLease{}, err
	}

	lease := KeyLease{
		DeviceID:        scope.DeviceID,
		OrgID:           scope.OrgID,
		UserID:          scope.UserID,
		AllowedBranches: append([]string(nil), scope.AllowedBranches...),
		IssuedAt:        now.Unix(),
		ExpiresAt:       now.Add(ttl).Unix(),
	}
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err := rand.Read(nonce); err != nil {
		return KeyLease{}, err
	}
	wrapped := make([]byte, chacha20poly1305.NonceSizeX, chacha20poly1305.NonceSizeX+len(dek)+aead.Overhead())
	copy(wrapped, nonce)
	lease.WrappedDEK = aead.Seal(wrapped, nonce, dek, leaseAAD(lease))
	lease.HubSignature = ed25519.Sign(hubPriv, leaseSigningPayload(lease))
	return lease, nil
}

// ValidateAndUnwrapLease verifies hubPub signature, checks now < ExpiresAt, and decrypts the 32-byte DEK.
func ValidateAndUnwrapLease(lease KeyLease, wrapKey []byte, hubPub ed25519.PublicKey, now time.Time) ([]byte, error) {
	if len(wrapKey) < 32 || len(hubPub) != ed25519.PublicKeySize || len(lease.WrappedDEK) <= chacha20poly1305.NonceSizeX {
		return nil, ErrLeaseInvalid
	}
	if !ed25519.Verify(hubPub, leaseSigningPayload(lease), lease.HubSignature) {
		return nil, ErrLeaseInvalid
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if !now.Before(time.Unix(lease.ExpiresAt, 0)) || lease.ExpiresAt <= lease.IssuedAt {
		return nil, ErrLeaseExpired
	}

	derived, err := hkdf.Key(sha256.New, wrapKey, nil, leaseHKDFInfo, chacha20poly1305.KeySize)
	if err != nil {
		return nil, ErrLeaseInvalid
	}
	defer clear(derived)
	aead, err := chacha20poly1305.NewX(derived)
	if err != nil {
		return nil, ErrLeaseInvalid
	}

	nonce := lease.WrappedDEK[:chacha20poly1305.NonceSizeX]
	ct := lease.WrappedDEK[chacha20poly1305.NonceSizeX:]
	dek, err := aead.Open(nil, nonce, ct, leaseAAD(lease))
	if err != nil || len(dek) != 32 {
		return nil, ErrLeaseInvalid
	}
	return dek, nil
}
