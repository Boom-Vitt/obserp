package etax

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"sync/atomic"
	"testing"
	"unsafe"
)

func TestPKCS11OpenRejectsInvalidConfiguration(t *testing.T) {
	path := t.TempDir() + "/missing.so"
	if token, err := OpenPKCS11(path, "mock-device", []byte{1}, nil); token != nil || !errors.Is(err, ErrTokenUnavailable) {
		t.Fatalf("nil public key: %v", err)
	}
	if _, err := (&PKCS11Token{}).SignSHA512(make([]byte, sha512.Size)); !errors.Is(err, ErrTokenUnavailable) {
		t.Fatalf("uninitialized token: %v", err)
	}
}

func TestPKCS11(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha512.Sum512([]byte("synthetic SignedInfo"))
	revoked := errors.New("approval revoked")
	for _, tc := range []struct {
		name  string
		want  error
		signs int
	}{
		{"success", nil, 1},
		{"revoked after sign init", revoked, 0},
		{"removed", ErrTokenUnavailable, 0},
		{"wrong serial", ErrTokenUnavailable, 0},
		{"duplicate serial", ErrTokenUnavailable, 0},
		{"swapped on open", ErrTokenUnavailable, 0},
		{"not hardware", ErrTokenUnavailable, 0},
		{"login required", ErrPINRequired, 0},
		{"locked", ErrPINRequired, 0},
		{"missing key", ErrTokenUnavailable, 0},
		{"duplicate key", ErrTokenUnavailable, 0},
		{"removed before sign", ErrTokenUnavailable, 0},
		{"authorization expired before sign", ErrPINRequired, 0},
		{"authorization expired", ErrPINRequired, 1},
		{"unexpected status after sign", ErrSignUncertain, 1},
		{"removed during sign", ErrSignUncertain, 1},
		{"corrupt signature", ErrSignUncertain, 1},
		{"bad output size", ErrSignUncertain, 1},
		{"close session failed", nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var opens, closes, searches, finals, reads, signs, stops int
			api := &p11Driver{
				close: func() error { stops++; return nil },
				getSlotList: func(present byte, slots *uint, n *uint) uint {
					if present != 1 {
						t.Fatal("must request present tokens")
					}
					if tc.name == "removed" {
						*n = 0
						return 0
					}
					if slots != nil {
						*slots = 7
					}
					*n = 1
					if tc.name == "duplicate serial" {
						*n = 2
						if slots != nil {
							unsafe.Slice(slots, 2)[1] = 8
						}
					}
					return 0
				},
				getSlotInfo: func(slot uint, info *p11SlotInfo) uint {
					info.flags = 5
					if tc.name == "not hardware" {
						info.flags = 1
					}
					return 0
				},
				getTokenInfo: func(slot uint, info *p11TokenInfo) uint {
					copy(info.serial[:], "mock-device     ")
					if tc.name == "wrong serial" || (tc.name == "swapped on open" && opens > 0) {
						info.serial[0] = 'x'
					}
					info.flags = 4
					if tc.name == "locked" {
						info.flags |= 0x40000
					}
					return 0
				},
				openSession: func(slot, flags uint, app, notify uintptr, session *uint) uint {
					if slot != 7 || flags != 4 || app != 0 || notify != 0 {
						t.Fatal("wrong slot or not a serial read-only session")
					}
					opens++
					*session = 11
					return 0
				},
				getSessionInfo: func(session uint, info *p11SessionInfo) uint {
					info.slot, info.state = 7, 1
					if tc.name == "login required" {
						info.state = 0
					}
					return 0
				},
				closeSession: func(session uint) uint {
					closes++
					if tc.name == "close session failed" {
						return 0x32
					}
					return 0
				},
				findObjectsInit: func(session uint, attrs *p11Attribute, n uint) uint {
					searches++
					want := map[uint][]byte{
						0: binary.NativeEndian.AppendUint64(nil, 3), 1: {1},
						0x100: binary.NativeEndian.AppendUint64(nil, 0), 0x102: {1, 2, 3},
						0x103: {1}, 0x108: {1}, 0x120: key.N.Bytes(), 0x122: {1, 0, 1}, 0x162: {0},
					}
					for _, attr := range unsafe.Slice(attrs, n) {
						if !bytes.Equal(unsafe.Slice(attr.value, attr.size), want[attr.kind]) {
							t.Fatalf("bad search attribute %x", attr.kind)
						}
						delete(want, attr.kind)
					}
					if len(want) != 0 {
						t.Fatal("incomplete key binding")
					}
					return 0
				},
				findObjects: func(session uint, result *uint, max uint, n *uint) uint {
					reads++
					*n = 0
					if tc.name != "missing key" && (reads == 1 || tc.name == "duplicate key") {
						*n = 1
						*result = 23
					}
					return 0
				},
				findObjectsFinal: func(session uint) uint { finals++; return 0 },
				signInit: func(session uint, m *p11Mechanism, obj uint) uint {
					if session != 11 || obj != 23 || m.kind != 1 || m.parameter != 0 || m.size != 0 {
						t.Fatal("must use CKM_RSA_PKCS and pinned key")
					}
					if tc.name == "removed before sign" {
						return 0x32
					}
					if tc.name == "authorization expired before sign" {
						return 0xa3
					}
					return 0
				},
				sign: func(session uint, data *byte, n uint, out *byte, written *uint) uint {
					signs++
					if session != 11 || out == nil || *written != uint(key.Size()) {
						t.Fatal("unexpected device invocation")
					}
					switch tc.name {
					case "authorization expired":
						return 0x101
					case "unexpected status after sign":
						return 0xa3 // CKR_PIN_EXPIRED is not a standard result of C_Sign.
					case "removed during sign":
						return 0x32
					case "bad output size":
						*written++
						return 0
					}
					// CKM_RSA_PKCS pads its input without hashing it.
					sig, err := rsa.SignPKCS1v15(nil, key, 0, unsafe.Slice(data, n))
					if err != nil {
						t.Fatal(err)
					}
					if tc.name == "corrupt signature" {
						sig[0] ^= 1
					}
					copy(unsafe.Slice(out, *written), sig)
					return 0
				},
			}
			token := &PKCS11Token{driver: api, serial: "mock-device", keyID: []byte{1, 2, 3}, public: &key.PublicKey}
			if _, err := token.SignSHA512(digest[:32]); !errors.Is(err, ErrTokenUnavailable) {
				t.Fatalf("bad digest %v", err)
			}
			var sig []byte
			var err error
			if tc.name == "revoked after sign init" {
				sig, err = token.signPrepared(func() ([]byte, error) {
					if finals != 1 || closes != 0 || signs != 0 {
						t.Fatal("refresh outside active device session")
					}
					return nil, revoked
				})
			} else {
				sig, err = token.SignSHA512(digest[:])
			}
			if !errors.Is(err, tc.want) || (err != nil && sig != nil) {
				t.Fatalf("got %v want %v", err, tc.want)
			}
			if err == nil && rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA512, digest[:], sig) != nil {
				t.Fatal("wrong RSA-SHA512 signature")
			}
			if tc.name == "close session failed" {
				if _, err := token.SignSHA512(digest[:]); !errors.Is(err, ErrTokenUnavailable) {
					t.Fatal("reused broken session")
				}
			}
			if token.Close() != nil || token.Close() != nil {
				t.Fatal("close failed")
			}
			if _, err := token.SignSHA512(digest[:]); !errors.Is(err, ErrTokenUnavailable) {
				t.Fatal("signed after close")
			}
			if signs != tc.signs || opens != closes || searches != finals || stops != 1 {
				t.Fatalf("signs=%d sessions=%d/%d searches=%d/%d stops=%d", signs, opens, closes, searches, finals, stops)
			}
		})
	}
}

func TestPKCS11CloseDuringOperation(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var running atomic.Bool
	token := &PKCS11Token{driver: &p11Driver{
		getSlotList: func(byte, *uint, *uint) uint {
			running.Store(true)
			close(started)
			<-release
			running.Store(false)
			return 0x32
		},
		close: func() error {
			if running.Load() {
				return errors.New("finalized a busy module")
			}
			return nil
		},
	}}
	result, closed := make(chan error, 1), make(chan error, 1)
	go func() { _, err := token.SignSHA512(make([]byte, sha512.Size)); result <- err }()
	<-started
	go func() { closed <- token.Close() }()
	close(release)
	if err := <-result; !errors.Is(err, ErrTokenUnavailable) {
		t.Fatal(err)
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
}
