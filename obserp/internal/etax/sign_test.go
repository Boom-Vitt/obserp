package etax

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"testing"
	"time"
)

type testToken struct {
	key       *rsa.PrivateKey
	calls     int
	err       error
	afterSign func()
}

func (t *testToken) SignSHA512(digest []byte) ([]byte, error) {
	t.calls++
	if t.err != nil {
		return nil, t.err
	}
	sig, err := rsa.SignPKCS1v15(rand.Reader, t.key, crypto.SHA512, digest)
	if t.afterSign != nil {
		t.afterSign()
	}
	return sig, err
}

func mockCertificate(t *testing.T, now time.Time) (*testToken, *x509.Certificate) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{
		SerialNumber: big.NewInt(12345),
		Subject:      pkix.Name{SerialNumber: "0105599111112", CommonName: "ETAX TEST ONLY", Organization: []string{"Mock & Demo"}},
		NotBefore:    now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &testToken{key: key}, cert
}

func TestSignedXML(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	token, cert := mockCertificate(t, now)
	for _, d := range []Document{mixedSale(), sale(Receipt)} {
		d.Lines[0].Description += " 'บรรจุ' \"2\" & ส่ง"
		input, err := UnsignedXML(d)
		if err != nil {
			t.Fatal(err)
		}
		signed, _, err := signXML(input, token, cert, now)
		if err != nil || verifyXML(input, signed, cert, now) != nil {
			t.Fatalf("%s: %v", d.Kind, err)
		}
		for _, change := range [][2]string{
			{"GrandTotalAmount currencyID=\"THB\">", "GrandTotalAmount currencyID=\"THB\">9"},
			{"<ds:SignatureValue>", "<ds:SignatureValue>A"},
			{"signedprops", "changed"},
			{"<xades:SigningTime>", "<xades:SigningTime>1"},
			{"</ds:Signature>", "</ds:Signature><ds:Signature/>"},
		} {
			tampered := bytes.Replace(signed, []byte(change[0]), []byte(change[1]), 1)
			if verifyXML(input, tampered, cert, now) == nil {
				t.Fatalf("accepted tamper %s", change[0])
			}
		}
		if _, _, err := signXML(input, token, cert, cert.NotAfter.Add(time.Minute)); !errors.Is(err, ErrCertificate) {
			t.Fatal("accepted expired certificate")
		}
	}
	if token.calls != 2 {
		t.Fatal(token.calls)
	}
}
