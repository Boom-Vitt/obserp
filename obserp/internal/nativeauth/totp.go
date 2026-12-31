package nativeauth

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"math"
	"strings"
	"sync"
	"time"
)

var (
	// ErrInvalidTOTPSeed rejects missing or <80-bit TOTP seeds.
	ErrInvalidTOTPSeed = errors.New("nativeauth: invalid or weak TOTP seed")
	// ErrInvalidTOTPCode rejects malformed or mismatched OTP codes.
	ErrInvalidTOTPCode = errors.New("nativeauth: invalid TOTP code")
	// ErrTOTPReplayed blocks reuse of a previously accepted time step.
	ErrTOTPReplayed = errors.New("nativeauth: TOTP code already used for this time window")
)

// TOTPOptions configures RFC 6238 TOTP generation and verification.
type TOTPOptions struct {
	Digits    int
	Period    int64
	SkewSteps int64
	Algorithm string // "SHA1" (default) or "SHA256"
}

func (o TOTPOptions) normalize() (digits int, period int64, skew int64, hashFn func() hash.Hash, err error) {
	digits = o.Digits
	if digits == 0 {
		digits = 6
	}
	if digits != 6 && digits != 8 {
		return 0, 0, 0, nil, errors.New("nativeauth: TOTP digits must be 6 or 8")
	}
	period = o.Period
	if period == 0 {
		period = 30
	}
	if period < 15 || period > 120 {
		return 0, 0, 0, nil, errors.New("nativeauth: TOTP period out of range")
	}
	skew = o.SkewSteps
	if skew < 0 {
		skew = 0
	}
	if skew == 0 {
		skew = 1
	}
	switch strings.ToUpper(strings.TrimSpace(o.Algorithm)) {
	case "", "SHA1":
		hashFn = sha1.New
	case "SHA256":
		hashFn = sha256.New
	default:
		return 0, 0, 0, nil, errors.New("nativeauth: unsupported TOTP algorithm")
	}
	return digits, period, skew, hashFn, nil
}

// TOTPReplayGuard tracks the highest accepted TOTP time step per factorID
// to stop same-step and clock-skew replay attacks.
type TOTPReplayGuard struct {
	mu       sync.Mutex
	lastStep map[string]int64
}

// NewTOTPReplayGuard constructs an empty per-factor TOTP replay tracker.
func NewTOTPReplayGuard() *TOTPReplayGuard {
	return &TOTPReplayGuard{lastStep: make(map[string]int64)}
}

// GenerateTOTP computes the RFC 6238 code for base32Seed at timestamp at.
func GenerateTOTP(base32Seed string, at time.Time, opts TOTPOptions) (string, error) {
	digits, period, _, hashFn, err := opts.normalize()
	if err != nil {
		return "", err
	}
	key, err := decodeBase32Seed(base32Seed)
	if err != nil {
		return "", err
	}
	step := at.UTC().Unix() / period
	return hotpAtStep(key, uint64(step), digits, hashFn), nil
}

// VerifyTOTP checks code against at (+/- skew steps) and enforces strict forward-step monotonicity via replay.
func VerifyTOTP(
	factorID string,
	base32Seed string,
	code string,
	at time.Time,
	opts TOTPOptions,
	replay *TOTPReplayGuard,
) (int64, error) {
	digits, period, skew, hashFn, err := opts.normalize()
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(factorID) == "" {
		return 0, errors.New("nativeauth: factorID required")
	}
	cleanCode := strings.TrimSpace(code)
	if len(cleanCode) != digits {
		return 0, ErrInvalidTOTPCode
	}
	for i := 0; i < len(cleanCode); i++ {
		if cleanCode[i] < '0' || cleanCode[i] > '9' {
			return 0, ErrInvalidTOTPCode
		}
	}
	key, err := decodeBase32Seed(base32Seed)
	if err != nil {
		return 0, err
	}
	currentStep := at.UTC().Unix() / period
	matchedStep := int64(-1)
	for delta := -skew; delta <= skew; delta++ {
		candidateStep := currentStep + delta
		if candidateStep < 0 {
			continue
		}
		candidateCode := hotpAtStep(key, uint64(candidateStep), digits, hashFn)
		if subtle.ConstantTimeCompare([]byte(cleanCode), []byte(candidateCode)) == 1 {
			matchedStep = candidateStep
			break
		}
	}
	if matchedStep < 0 {
		return 0, ErrInvalidTOTPCode
	}
	if replay != nil {
		replay.mu.Lock()
		prev, seen := replay.lastStep[factorID]
		if seen && matchedStep <= prev {
			replay.mu.Unlock()
			return 0, ErrTOTPReplayed
		}
		replay.lastStep[factorID] = matchedStep
		replay.mu.Unlock()
	}
	return matchedStep, nil
}

func decodeBase32Seed(raw string) ([]byte, error) {
	cleaned := strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "\t", "", "\n", "").Replace(raw))
	cleaned = strings.TrimRight(cleaned, "=")
	if cleaned == "" {
		return nil, ErrInvalidTOTPSeed
	}
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(cleaned)
	if err != nil || len(key) < 10 {
		return nil, ErrInvalidTOTPSeed
	}
	return key, nil
}

func hotpAtStep(key []byte, counter uint64, digits int, hashFn func() hash.Hash) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	mac := hmac.New(hashFn, key)
	_, _ = mac.Write(buf[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	truncated := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])
	mod := uint32(math.Pow10(digits))
	otp := truncated % mod
	return fmt.Sprintf("%0*d", digits, otp)
}
