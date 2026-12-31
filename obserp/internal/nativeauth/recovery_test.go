package nativeauth

import (
	"strings"
	"testing"
)

func TestRecoveryCodesAreHashedAndNormalized(t *testing.T) {
	codes, hashes, err := NewRecoveryCodes()
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != RecoveryCodeCount || len(hashes) != RecoveryCodeCount {
		t.Fatalf("got %d codes and %d hashes", len(codes), len(hashes))
	}
	seen := map[string]bool{}
	for i, code := range codes {
		if len(code) != 11 || code[5] != '-' {
			t.Fatalf("code %q is not XXXXX-XXXXX", code)
		}
		if seen[code] {
			t.Fatal("duplicate recovery code")
		}
		seen[code] = true
		if hashes[i] == code || strings.Contains(hashes[i], strings.ReplaceAll(code, "-", "")) || len(hashes[i]) != 64 {
			t.Fatalf("hash %q leaks or is malformed", hashes[i])
		}
		// Typed variants of the same code (case, spacing, missing dash) match its stored hash.
		for _, typed := range []string{code, strings.ToLower(code), strings.ReplaceAll(code, "-", ""), " " + code[:5] + " " + code[6:] + " "} {
			if got := HashRecoveryCode(typed); got != hashes[i] {
				t.Fatalf("%q hashed differently", typed)
			}
		}
	}
	if HashRecoveryCode("") != "" || HashRecoveryCode("short") != "" {
		t.Fatal("malformed input must not produce a hash")
	}
}
