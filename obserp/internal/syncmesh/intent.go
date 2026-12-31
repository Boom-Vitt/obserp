package syncmesh

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	// ErrUnknownDevice rejects intents from unregistered or deleted devices.
	ErrUnknownDevice = errors.New("syncmesh: device is not enrolled")
	// ErrDeviceRevoked rejects intents after hub revocation.
	ErrDeviceRevoked = errors.New("syncmesh: device enrollment revoked")
	// ErrBranchUnauthorized refuses intents targeting an org or branch outside device scope.
	ErrBranchUnauthorized = errors.New("syncmesh: device not authorized for target org or branch")
	// ErrInvalidIntent rejects malformed intents or unallowlisted kinds.
	ErrInvalidIntent = errors.New("syncmesh: invalid signed offline intent")
	// ErrNonceReplay blocks duplicate or replayed Ed25519 intent nonces.
	ErrNonceReplay = errors.New("syncmesh: intent nonce already consumed (replay blocked)")
	// ErrIntentExpired rejects stale offline intents past their expiry window.
	ErrIntentExpired = errors.New("syncmesh: offline intent expired")
	// ErrInvalidSignature rejects intents whose Ed25519 signature or payload hash fails verification.
	ErrInvalidSignature = errors.New("syncmesh: invalid Ed25519 intent signature")
)

var allowedIntentKinds = map[string]struct{}{
	"pos_sale_draft":      {},
	"clinic_intake_draft": {},
	"approval_decision":   {},
	"expense_draft":       {},
}

// SignedIntent is a sender-constrained Ed25519 DPoP-bound offline mutation request.
type SignedIntent struct {
	IntentID      string `cbor:"1,keyasint" json:"intent_id"`
	DeviceID      string `cbor:"2,keyasint" json:"device_id"`
	OrgID         string `cbor:"3,keyasint" json:"org_id"`
	BranchID      string `cbor:"4,keyasint,omitempty" json:"branch_id,omitempty"`
	Kind          string `cbor:"5,keyasint" json:"kind"`
	PayloadSHA256 string `cbor:"6,keyasint" json:"payload_sha256"`
	Nonce         string `cbor:"7,keyasint" json:"nonce"`
	CreatedAt     int64  `cbor:"8,keyasint" json:"created_at"`
	ExpiresAt     int64  `cbor:"9,keyasint" json:"expires_at"`
	Signature     []byte `cbor:"10,keyasint" json:"signature"`
}

func intentSigningBytes(in SignedIntent) []byte {
	hdr := strings.Join([]string{
		"obserp-intent-v1",
		in.IntentID,
		in.DeviceID,
		in.OrgID,
		in.BranchID,
		in.Kind,
		strings.ToLower(in.PayloadSHA256),
		in.Nonce,
	}, "|")
	out := make([]byte, 0, len(hdr)+16)
	out = append(out, hdr...)
	var ts [16]byte
	binary.LittleEndian.PutUint64(ts[0:8], uint64(in.CreatedAt))
	binary.LittleEndian.PutUint64(ts[8:16], uint64(in.ExpiresAt))
	return append(out, ts[:]...)
}

// SignIntent hashes payload into PayloadSHA256 and signs the canonical envelope with priv.
func SignIntent(intent SignedIntent, payload []byte, priv ed25519.PrivateKey) (SignedIntent, error) {
	if len(priv) != ed25519.PrivateKeySize || len(payload) == 0 {
		return SignedIntent{}, ErrInvalidIntent
	}
	if _, ok := allowedIntentKinds[intent.Kind]; !ok || intent.IntentID == "" || intent.DeviceID == "" || intent.OrgID == "" || intent.Nonce == "" {
		return SignedIntent{}, ErrInvalidIntent
	}
	sum := sha256.Sum256(payload)
	intent.PayloadSHA256 = hex.EncodeToString(sum[:])
	intent.Signature = ed25519.Sign(priv, intentSigningBytes(intent))
	return intent, nil
}

// EnrolledDevice describes the hub's authoritative enrollment state for one mobile device.
type EnrolledDevice struct {
	Scope     DeviceScope
	PublicKey ed25519.PublicKey
	Revoked   bool
}

// IntentExecutor enforces Ed25519 device identity, branch RBAC, expiry, and single-use nonces.
type IntentExecutor struct {
	mu      sync.Mutex
	devices map[string]EnrolledDevice
	nonces  map[string]int64
}

// NewIntentExecutor constructs a thread-safe executor for enrolled offline devices.
func NewIntentExecutor() *IntentExecutor {
	return &IntentExecutor{
		devices: make(map[string]EnrolledDevice),
		nonces:  make(map[string]int64),
	}
}

// RegisterDevice adds or updates an enrolled mobile device public key and branch scope.
func (e *IntentExecutor) RegisterDevice(dev EnrolledDevice) error {
	if strings.TrimSpace(dev.Scope.DeviceID) == "" || strings.TrimSpace(dev.Scope.OrgID) == "" || len(dev.PublicKey) != ed25519.PublicKeySize {
		return ErrInvalidIntent
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	copiedBranches := append([]string(nil), dev.Scope.AllowedBranches...)
	dev.Scope.AllowedBranches = copiedBranches
	dev.PublicKey = append(ed25519.PublicKey(nil), dev.PublicKey...)
	e.devices[dev.Scope.DeviceID] = dev
	return nil
}

// RevokeDevice marks deviceID revoked so subsequent offline intents fail closed.
func (e *IntentExecutor) RevokeDevice(deviceID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if dev, ok := e.devices[deviceID]; ok {
		dev.Revoked = true
		e.devices[deviceID] = dev
	}
}

// VerifyAndConsume atomically validates device enrollment, branch authorization, payload hash,
// Ed25519 signature, TTL bounds, and single-use nonce consumption.
func (e *IntentExecutor) VerifyAndConsume(intent SignedIntent, payload []byte, now time.Time) error {
	if _, ok := allowedIntentKinds[intent.Kind]; !ok || intent.IntentID == "" || intent.DeviceID == "" || intent.OrgID == "" || len(intent.Nonce) < 8 || len(payload) == 0 {
		return ErrInvalidIntent
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if intent.ExpiresAt <= intent.CreatedAt || !now.Before(time.Unix(intent.ExpiresAt, 0)) {
		return ErrIntentExpired
	}
	if time.Unix(intent.ExpiresAt, 0).Sub(time.Unix(intent.CreatedAt, 0)) > MaxLeaseTTL {
		return ErrInvalidIntent
	}

	sum := sha256.Sum256(payload)
	wantHash := hex.EncodeToString(sum[:])
	gotHash := strings.ToLower(strings.TrimSpace(intent.PayloadSHA256))
	if len(gotHash) != len(wantHash) || subtle.ConstantTimeCompare([]byte(gotHash), []byte(wantHash)) != 1 {
		return ErrInvalidSignature
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	dev, ok := e.devices[intent.DeviceID]
	if !ok {
		return ErrUnknownDevice
	}
	if dev.Revoked {
		return ErrDeviceRevoked
	}
	if intent.OrgID != dev.Scope.OrgID {
		return ErrBranchUnauthorized
	}
	if intent.BranchID != "" && !slices.Contains(dev.Scope.AllowedBranches, intent.BranchID) {
		return ErrBranchUnauthorized
	}
	if !ed25519.Verify(dev.PublicKey, intentSigningBytes(intent), intent.Signature) {
		return ErrInvalidSignature
	}

	nonceKey := dev.Scope.OrgID + "|" + intent.DeviceID + "|" + intent.Nonce
	if _, replayed := e.nonces[nonceKey]; replayed {
		return ErrNonceReplay
	}
	e.nonces[nonceKey] = intent.ExpiresAt
	return nil
}
