package bundle

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInboxInternalCredentialIsPrivateAndSeparate(t *testing.T) {
	dir := t.TempDir()
	keys, err := ensureLocalKeys(dir)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "inbox-worker.key")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(string(data))
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatal("invalid internal credential")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims map[string]any
	if json.Unmarshal(payload, &claims) != nil || claims["role"] != "bbn_inbox_worker" {
		t.Fatal("internal credential has wrong role")
	}
	if token == keys.anon || token == keys.service {
		t.Fatal("internal credential reused an API credential")
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("internal credential is not private")
	}
	if _, err = ensureLocalKeys(dir); err != nil {
		t.Fatal(err)
	}
	unchanged, _ := os.ReadFile(file)
	if string(unchanged) != string(data) {
		t.Fatal("restart rotated the internal credential")
	}
}

func TestInboxChildConfigurationDoesNotChangeERPListener(t *testing.T) {
	if _, err := ChildEnv([]string{"OBSERP_INBOX_PUBLIC_URL="}, "3100"); err != nil {
		t.Fatal("blank optional inbox URL must preserve the disabled default")
	}
	env, err := ChildEnv([]string{"OBSERP_INBOX_PUBLIC_URL=https://erp.example.invalid", "OBSERP_INBOX_KEY=synthetic-private-key"}, "3100")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(env, "\n")
	for _, want := range []string{"OBSERP_INBOX_PUBLIC_URL=https://erp.example.invalid", "OBSERP_INBOX_KEY=synthetic-private-key", "PORT=3100"} {
		if !strings.Contains(joined, want) {
			t.Fatal("missing inbox setting or ERP port")
		}
	}
	for _, value := range []string{"http://erp.example.invalid", "https://private@example.invalid", "https://erp.example.invalid/path"} {
		_, err = ChildEnv([]string{"OBSERP_INBOX_PUBLIC_URL=" + value}, "3100")
		if err == nil || strings.Contains(err.Error(), value) {
			t.Fatal("invalid public origin accepted or echoed")
		}
	}
}
