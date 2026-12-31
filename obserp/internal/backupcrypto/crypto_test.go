package backupcrypto

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"testing"
)

func TestAuthenticatedBackupRoundTripAndRejections(t *testing.T) {
	nonce := make([]byte, 24)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	passphrase := hex.EncodeToString(nonce)
	plaintext := append([]byte("PGDMP public.synthetic_invoice_table "), bytes.Repeat([]byte("fake-data"), 20000)...)
	var encrypted bytes.Buffer
	if err := Encrypt(&encrypted, bytes.NewReader(plaintext), passphrase); err != nil {
		t.Fatal(err)
	}
	ciphertext := encrypted.Bytes()
	if bytes.Contains(ciphertext, []byte("synthetic_invoice_table")) || bytes.Contains(ciphertext, []byte("PGDMP")) {
		t.Fatal("encrypted file exposes plaintext")
	}
	var restored bytes.Buffer
	if err := Decrypt(&restored, bytes.NewReader(ciphertext), passphrase); err != nil || !bytes.Equal(restored.Bytes(), plaintext) {
		t.Fatalf("round trip failed: %v", err)
	}
	for _, kind := range []string{"wrong-passphrase", "flipped-byte", "late-tamper", "truncated", "appended"} {
		t.Run(kind, func(t *testing.T) {
			body := bytes.Clone(ciphertext)
			supplied := passphrase
			switch kind {
			case "wrong-passphrase":
				supplied += "x"
			case "flipped-byte":
				body[len(body)/2] ^= 1
			case "late-tamper":
				body[len(body)-1] ^= 1
			case "truncated":
				body = body[:len(body)-1]
			case "appended":
				body = append(body, 1)
			}
			if err := Decrypt(&bytes.Buffer{}, bytes.NewReader(body), supplied); err == nil {
				t.Fatal("invalid backup authenticated")
			}
		})
	}
}

func TestPassphraseBounds(t *testing.T) {
	for _, pass := range []string{"", "short", string(bytes.Repeat([]byte("x"), 1025)), string([]byte{0xff})} {
		if ValidatePassphrase(pass) == nil {
			t.Fatal("invalid passphrase accepted")
		}
	}
}

func TestDecryptRejectsExcessiveScryptWorkBeforeWriting(t *testing.T) {
	// A benign synthetic age header: reject its work factor before doing any KDF work.
	body := "age-encryption.org/v1\n-> scrypt AAAAAAAAAAAAAAAAAAAAAA 30\nAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\n--- AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\n"
	var out bytes.Buffer
	if err := Decrypt(&out, bytes.NewBufferString(body), "synthetic-passphrase"); err != ErrAuthentication || out.Len() != 0 {
		t.Fatalf("excessive work factor: error=%v, output=%d", err, out.Len())
	}
}
