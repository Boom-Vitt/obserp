package etax

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"math/big"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// ErrSignUncertain means C_Sign was invoked and success cannot be ruled out.
// Reconcile the job before allowing another signing attempt.
var ErrSignUncertain = errors.New("etax: check device signing outcome")

// C_Initialize(NULL) requires serialized access, including open and shutdown.
// The driver is exclusively owned by this process until Close.
var p11Mu sync.Mutex

// PKCS11Token selects one hardware device and one non-extractable RSA key.
type PKCS11Token struct {
	driver *p11Driver
	serial string
	keyID  []byte
	public *rsa.PublicKey
}

// OpenPKCS11 loads a trusted operator-configured Linux module (native code).
// Never take the path, serial, CKA_ID or pinned certificate key from a request.
// The module must expose an already authorized session or allow unattended use.
// There is deliberately no C_Login, PIN input or software-key fallback.
func OpenPKCS11(modulePath, tokenSerial string, keyID []byte, publicKey *rsa.PublicKey) (*PKCS11Token, error) {
	if !filepath.IsAbs(modulePath) || filepath.Clean(modulePath) != modulePath || strings.ContainsRune(modulePath, 0) ||
		tokenSerial == "" || len(tokenSerial) > 16 || strings.TrimSpace(tokenSerial) != tokenSerial || strings.ContainsRune(tokenSerial, 0) ||
		len(keyID) == 0 || publicKey == nil || publicKey.N == nil || publicKey.N.Sign() <= 0 || publicKey.N.BitLen() < 2048 ||
		publicKey.N.Bit(0) == 0 || publicKey.E < 3 || publicKey.E > 1<<31-1 || publicKey.E%2 == 0 {
		return nil, ErrTokenUnavailable
	}
	p11Mu.Lock()
	defer p11Mu.Unlock()
	driver, err := openP11Driver(modulePath)
	if err != nil {
		return nil, err
	}
	return &PKCS11Token{driver: driver, serial: tokenSerial, keyID: bytes.Clone(keyID),
		public: &rsa.PublicKey{N: new(big.Int).Set(publicKey.N), E: publicKey.E}}, nil
}

// Close waits for active calls before finalizing and unloading the module.
func (t *PKCS11Token) Close() error {
	p11Mu.Lock()
	defer p11Mu.Unlock()
	if t == nil || t.driver == nil || t.driver.close == nil {
		return nil
	}
	closeDriver := t.driver.close
	t.driver.close = nil
	return closeDriver()
}

// SignSHA512 accepts a precomputed SignedInfo digest, never the XML or a key.
func (t *PKCS11Token) SignSHA512(digest []byte) ([]byte, error) {
	if len(digest) != sha512.Size {
		return nil, ErrTokenUnavailable
	}
	return t.signPrepared(func() ([]byte, error) { return digest, nil })
}

// prepare runs only after the module lock, session and key are ready.
func (t *PKCS11Token) signPrepared(prepare func() ([]byte, error)) ([]byte, error) {
	p11Mu.Lock()
	defer p11Mu.Unlock()
	if t == nil || t.driver == nil || t.driver.close == nil || t.driver.failed {
		return nil, ErrTokenUnavailable
	}
	d := t.driver
	slot, err := t.slot()
	if err != nil {
		return nil, err
	}
	var session uint
	const serialSession = 4 // CKF_SERIAL_SESSION, read-only
	if rv := d.openSession(slot, serialSession, 0, 0, &session); rv != 0 || session == 0 {
		return nil, p11BeforeSign(rv)
	}
	defer func() {
		// Preserve a verified result, but don't reuse a driver with a leaked session.
		if d.closeSession(session) != 0 {
			d.failed = true
		}
	}()
	// Recheck identity after opening the session in case the USB token changed.
	var info p11TokenInfo
	if rv := d.getTokenInfo(slot, &info); rv != 0 || info.serialNumber() != t.serial {
		return nil, p11BeforeSign(rv)
	}
	var state p11SessionInfo
	if rv := d.getSessionInfo(session, &state); rv != 0 || state.slot != slot {
		return nil, p11BeforeSign(rv)
	}
	const (
		loginRequired = 4
		userPINLocked = 0x40000
		userPINChange = 0x80000
		roUser        = 1
		rwUser        = 3
	)
	if info.flags&(userPINLocked|userPINChange) != 0 || (info.flags&loginRequired != 0 && state.state != roUser && state.state != rwUser) {
		return nil, ErrPINRequired
	}
	object, err := t.findKey(session)
	if err != nil {
		return nil, err
	}
	// CKM_RSA_PKCS applies only the v1.5 padding. Supply the SHA-512
	// DigestInfo (RFC 8017 section 9.2) so the device does not hash twice.
	const sha512Prefix = "\x30\x51\x30\x0d\x06\x09\x60\x86\x48\x01\x65\x03\x04\x02\x03\x05\x00\x04\x40"

	sig := make([]byte, t.public.Size())
	written := uint(len(sig))
	if rv := d.signInit(session, &p11Mechanism{kind: 1}, object); rv != 0 {
		return nil, p11BeforeSign(rv)
	}
	digest, err := prepare()
	if err != nil {
		return nil, err
	}
	if len(digest) != sha512.Size {
		return nil, ErrSignUncertain
	}
	data := append([]byte(sha512Prefix), digest...)
	// Exactly one C_Sign call, even on short output, removal or device error.
	rv := d.sign(session, &data[0], uint(len(data)), &sig[0], &written)
	// CKR_USER_NOT_LOGGED_IN is the only documented C_Sign authorization
	// failure (§5.13.2). Never retry an undocumented provider status.
	if rv == p11NotLoggedIn {
		return nil, ErrPINRequired
	}
	if rv != 0 || written != uint(len(sig)) || rsa.VerifyPKCS1v15(t.public, crypto.SHA512, digest, sig) != nil {
		return nil, ErrSignUncertain
	}
	return sig, nil
}

const p11NotLoggedIn = 0x101

func p11BeforeSign(rv uint) error {
	// Also recognize CKR_PIN_INCORRECT through CKR_PIN_LOCKED at preflight.
	if rv == p11NotLoggedIn || (rv >= 0xa0 && rv <= 0xa4) {
		return ErrPINRequired
	}
	return ErrTokenUnavailable
}

func (t *PKCS11Token) slot() (uint, error) {
	d := t.driver
	var n uint
	if rv := d.getSlotList(1, nil, &n); rv != 0 || n == 0 || n > 1024 {
		return 0, p11BeforeSign(rv)
	}
	slots := make([]uint, n)
	if rv := d.getSlotList(1, &slots[0], &n); rv != 0 || n > uint(len(slots)) {
		return 0, p11BeforeSign(rv)
	}
	var matched uint
	found := false
	for _, id := range slots[:n] {
		var info p11TokenInfo
		if rv := d.getTokenInfo(id, &info); rv != 0 {
			return 0, p11BeforeSign(rv)
		}
		if info.serialNumber() != t.serial {
			continue
		}
		if found {
			return 0, ErrTokenUnavailable
		}
		matched, found = id, true
	}
	var slot p11SlotInfo
	const hardwarePresent = 0x04 | 0x01 // CKF_HW_SLOT | CKF_TOKEN_PRESENT
	if !found || d.getSlotInfo(matched, &slot) != 0 || slot.flags&hardwarePresent != hardwarePresent {
		return 0, ErrTokenUnavailable
	}
	return matched, nil
}

func (t *PKCS11Token) findKey(session uint) (uint, error) {
	// Search by the public components before asking the device to sign.
	// CKA_ID alone is not unique. Never fetch a private key attribute.
	var pins runtime.Pinner
	defer pins.Unpin()
	attr := func(kind uint, b []byte) p11Attribute {
		pins.Pin(&b[0])
		return p11Attribute{kind, &b[0], uint(len(b))}
	}
	attrs := []p11Attribute{
		attr(0, binary.NativeEndian.AppendUint64(nil, 3)), // CKA_CLASS = CKO_PRIVATE_KEY
		attr(1, []byte{1}), // CKA_TOKEN
		attr(0x100, binary.NativeEndian.AppendUint64(nil, 0)), // CKA_KEY_TYPE = CKK_RSA
		attr(0x102, t.keyID),                               // CKA_ID
		attr(0x103, []byte{1}),                             // CKA_SENSITIVE
		attr(0x108, []byte{1}),                             // CKA_SIGN
		attr(0x120, t.public.N.Bytes()),                    // CKA_MODULUS
		attr(0x122, big.NewInt(int64(t.public.E)).Bytes()), // CKA_PUBLIC_EXPONENT
		attr(0x162, []byte{0}),                             // CKA_EXTRACTABLE
	}
	d := t.driver
	if rv := d.findObjectsInit(session, &attrs[0], uint(len(attrs))); rv != 0 {
		return 0, p11BeforeSign(rv)
	}
	var key, extra, count uint
	rv := d.findObjects(session, &key, 1, &count)
	found := rv == 0 && count == 1 && key != 0
	if found {
		// A provider can return fewer objects than requested per call.
		rv = d.findObjects(session, &extra, 1, &count)
	}
	final := d.findObjectsFinal(session)
	if !found || rv != 0 || count != 0 {
		return 0, p11BeforeSign(rv)
	}
	if final != 0 {
		return 0, p11BeforeSign(final)
	}
	return key, nil
}

// PKCS #11 v2.40+ Unix LP64 layouts. The loader is limited to Linux amd64/arm64.
type p11SlotInfo struct {
	_     [96]byte
	flags uint
	_     [4]byte
}
type p11TokenInfo struct {
	_      [80]byte
	serial [16]byte
	flags  uint
	_      [10]uint
	_      [20]byte
}

func (i *p11TokenInfo) serialNumber() string { return strings.TrimRight(string(i.serial[:]), " ") }

type p11SessionInfo struct{ slot, state, flags, deviceError uint }
type p11Attribute struct {
	kind  uint
	value *byte
	size  uint
}
type p11Mechanism struct {
	kind      uint
	parameter uintptr
	size      uint
}

type p11Driver struct {
	close            func() error
	failed           bool
	getSlotList      func(byte, *uint, *uint) uint
	getSlotInfo      func(uint, *p11SlotInfo) uint
	getTokenInfo     func(uint, *p11TokenInfo) uint
	openSession      func(uint, uint, uintptr, uintptr, *uint) uint
	closeSession     func(uint) uint
	getSessionInfo   func(uint, *p11SessionInfo) uint
	findObjectsInit  func(uint, *p11Attribute, uint) uint
	findObjects      func(uint, *uint, uint, *uint) uint
	findObjectsFinal func(uint) uint
	signInit         func(uint, *p11Mechanism, uint) uint
	sign             func(uint, *byte, uint, *byte, *uint) uint
}
