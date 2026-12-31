package datafactory

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/filescan"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

func TestConnectorGuardedDial(t *testing.T) {
	ctx := context.Background()
	dial := phiguard.GuardedDial(*connectorDialer(""))
	if _, err := dial(ctx, "tcp", "127.0.0.1:443"); !errors.Is(err, errConnector) {
		t.Fatalf("resolved address guard: %v", err)
	}
	if _, err := dial(ctx, "tcp", "alice@example.org:443"); !errors.Is(err, phiguard.ErrBlocked) {
		t.Fatalf("address privacy guard: %v", err)
	}
	if _, err := phiguard.GuardedDial(net.Dialer{})(ctx, "tcp", "127.0.0.1:443"); !errors.Is(err, phiguard.ErrBlocked) {
		t.Fatalf("missing control: %v", err)
	}
}
func TestConnectorTransitionAddresses(t *testing.T) {
	for _, ip := range []string{
		"64:ff9b::127.0.0.1", "64:ff9b:1::1", "2002:7f00:0001::1", "2001::1",
		"100.127.255.255", "198.18.0.1", "198.19.255.254", "0.1.2.3", "::",
	} {
		if connectorDialer("").Control("tcp", net.JoinHostPort(ip, "443"), nil) == nil {
			t.Errorf("accepted %s", ip)
		}
	}
}

func TestConnectorNetworkPolicy(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "169.254.169.254", "10.0.0.1", "172.17.4.1", "192.168.1.1", "::1", "::ffff:127.0.0.1", "fc00::1", "fe80::2", "ff01::1", "0.0.0.0", "100.64.0.1"} {
		if connectorDialer("").Control("tcp", net.JoinHostPort(ip, "443"), nil) == nil {
			t.Errorf("accepted %s", ip)
		}
	}
	if connectorDialer("10.1.0.0/16").Control("tcp", "10.1.2.3:443", nil) != nil {
		t.Fatal("scoped override")
	}
	for _, s := range []string{"http://example.org", "https://user@example.org", "https://example.org/?token=abc"} {
		if ValidConnectorURL(s) {
			t.Error(s)
		}
	}
}

func TestConnectorSignatureAndScreen(t *testing.T) {
	raw := []byte(`[{"prompt":"hours","reply":"nine"},{"prompt":"mail","reply":"alice@example.org"}]`)
	h := hmac.New(sha256.New, []byte("example"))
	h.Write(raw)
	sig := "sha256=" + hex.EncodeToString(h.Sum(nil))
	if !VerifyWebhook([]byte("example"), raw, sig) || VerifyWebhook([]byte("wrong"), raw, sig) || VerifyWebhook(nil, raw, "") {
		t.Fatal("signature")
	}
	scan, err := filescan.ScanAndSanitize(t.Context(), raw, filescan.Options{Filename: "import.json", MaxBytes: ConnectorMaxBytes})
	if err != nil {
		t.Fatal(err)
	}
	rows, blocked, err := ScreenConnector(t.Context(), scan)
	if err != nil || len(rows) != 1 || blocked != 1 {
		t.Fatalf("%d %d %v", len(rows), blocked, err)
	}
	if _, _, err = ScreenConnector(t.Context(), &filescan.Result{CleanBytes: raw}); err == nil {
		t.Fatal("unsafe file")
	}
}
