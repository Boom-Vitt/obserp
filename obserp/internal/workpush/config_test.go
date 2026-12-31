package workpush

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"
)

func testPKCS8PEM(t *testing.T, key any) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func configureTestSender(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MOBILE_PUSH_ENABLED", "1")
	t.Setenv("APNS_KEY_ID", "ABCDE12345")
	t.Setenv("APNS_TEAM_ID", "TEAM123456")
	t.Setenv("APNS_TOPIC", "org.boombignose.bbnMobile.app")
	t.Setenv("APNS_ENVIRONMENT", "sandbox")
	t.Setenv("APNS_PRIVATE_KEY", testPKCS8PEM(t, key))
	return key
}

func TestFromEnvDisabled(t *testing.T) {
	configureTestSender(t)
	t.Setenv("APNS_PRIVATE_KEY", "invalid-secret")
	for _, flag := range []string{"", "0", "true", "2"} {
		t.Setenv("MOBILE_PUSH_ENABLED", flag)
		if sender, err := FromEnv(); sender != nil || err != nil {
			t.Fatalf("flag %q should disable push without validating credentials", flag)
		}
	}
}

func TestFromEnvEnabled(t *testing.T) {
	configureTestSender(t)
	for _, environment := range []string{"sandbox", "production"} {
		t.Setenv("APNS_ENVIRONMENT", environment)
		if sender, err := FromEnv(); sender == nil || err != nil {
			t.Fatalf("valid %s configuration failed", environment)
		}
	}
}

func TestFromEnvRejectsInvalidSettings(t *testing.T) {
	key := configureTestSender(t)
	valid := testPKCS8PEM(t, key)
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	// Extra line breaks keep the PEM decodable while exceeding the delivery limit.
	oversize := strings.Replace(valid, "\n", strings.Repeat("\n", 8192), 1)
	for _, tc := range []struct{ name, setting, value string }{
		{"missing key ID", "APNS_KEY_ID", ""},
		{"lowercase key ID", "APNS_KEY_ID", "abcde12345"},
		{"short key ID", "APNS_KEY_ID", "ABCD12345"},
		{"missing team ID", "APNS_TEAM_ID", ""},
		{"invalid team ID", "APNS_TEAM_ID", "TEAM-12345"},
		{"long team ID", "APNS_TEAM_ID", "TEAM1234567"},
		{"missing topic", "APNS_TOPIC", ""},
		{"other app", "APNS_TOPIC", "org.boombignose.bbnMobile.other"},
		{"missing environment", "APNS_ENVIRONMENT", ""},
		{"custom endpoint", "APNS_ENVIRONMENT", "https://secret.invalid"},
		{"missing key", "APNS_PRIVATE_KEY", ""},
		{"bad PEM", "APNS_PRIVATE_KEY", "invalid-secret"},
		{"preamble", "APNS_PRIVATE_KEY", "invalid-secret\n" + valid},
		{"trailing data", "APNS_PRIVATE_KEY", valid + "invalid-secret"},
		{"malformed PEM", "APNS_PRIVATE_KEY", "-----BEGIN PRIVATE KEY-----\n!!!!\n-----END PRIVATE KEY-----"},
		{"bad DER", "APNS_PRIVATE_KEY", "-----BEGIN PRIVATE KEY-----\nZmFrZQ==\n-----END PRIVATE KEY-----"},
		{"wrong PEM label", "APNS_PRIVATE_KEY", strings.ReplaceAll(valid, "PRIVATE KEY", "EC PRIVATE KEY")},
		{"wrong curve", "APNS_PRIVATE_KEY", testPKCS8PEM(t, p384)},
		{"wrong algorithm", "APNS_PRIVATE_KEY", testPKCS8PEM(t, edKey)},
		{"multiple keys", "APNS_PRIVATE_KEY", valid + valid},
		{"oversize key", "APNS_PRIVATE_KEY", oversize},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.setting, tc.value)
			sender, err := FromEnv()
			if sender != nil || err == nil {
				t.Fatal("expected no sender and a configuration error")
			}
			for _, secret := range []string{tc.value, "ABCDE12345", "TEAM123456", "-----BEGIN", strings.Split(valid, "\n")[1], "secret.invalid", "invalid-secret"} {
				if secret != "" && strings.Contains(err.Error(), secret) {
					t.Fatal("configuration error exposed a credential or supplied value")
				}
			}
		})
	}
}
