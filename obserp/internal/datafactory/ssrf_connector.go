package datafactory

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/Boom-Vitt/obserp/internal/filescan"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

const ConnectorMaxBytes = 10 << 20

var errConnector = errors.New("connector rejected")
var connectorHeader = regexp.MustCompile("^[A-Za-z][A-Za-z0-9-]{0,63}$")

func ValidConnectorURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && !strings.Contains(u.Host, "%")
}

func ValidAuthHeader(name string) bool {
	switch http.CanonicalHeaderKey(name) {
	case "Host", "Connection", "Transfer-Encoding", "Content-Length", "Proxy-Authorization", "Upgrade", "Trailer", "Te", "Cookie":
		return false
	}
	return connectorHeader.MatchString(name)
}

// Translation and tunneling can conceal the effective IPv4 destination.
// These and non-routable special ranges are never eligible for CIDR overrides.
var connectorReserved = [...]netip.Prefix{
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("::/128"),
}

// Control runs for each resolved destination, including IPv4-mapped IPv6,
// immediately before connect. Do not resolve names separately or use a proxy.
func connectorDialer(override string) *net.Dialer {
	allowed, _ := netip.ParsePrefix(override)
	return &net.Dialer{Timeout: 15 * time.Second, Control: func(_, addr string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(addr)
		if err != nil {
			return errConnector
		}
		ip := ap.Addr().Unmap()
		for _, prefix := range connectorReserved {
			if prefix.Contains(ip) {
				return errConnector
			}
		}
		if ip.Zone() != "" || !allowed.Contains(ip) && (!ip.IsGlobalUnicast() || ip.IsPrivate()) {
			return errConnector
		}
		return nil
	}}
}

func FetchConnector(ctx context.Context, endpoint, header, secret, override string) ([]byte, error) {
	if !ValidConnectorURL(endpoint) || secret != "" && !ValidAuthHeader(header) {
		return nil, errConnector
	}
	req, err := phiguard.NewRequest(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errConnector
	}
	if secret != "" {
		req.Header.Set(header, secret)
	}
	client := http.Client{
		Timeout:       15 * time.Second,
		Transport:     &http.Transport{DialContext: phiguard.GuardedDial(*connectorDialer(override)), DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errConnector
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errConnector
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, ConnectorMaxBytes+1))
	if err != nil || len(raw) > ConnectorMaxBytes {
		return nil, errConnector
	}
	return raw, nil
}

func VerifyWebhook(secret, raw []byte, signature string) bool {
	if len(secret) == 0 || len(signature) != 71 || !strings.HasPrefix(signature, "sha256=") {
		return false
	}
	sig, err := hex.DecodeString(signature[7:])
	mac := hmac.New(sha256.New, secret)
	mac.Write(raw)
	return err == nil && hmac.Equal(sig, mac.Sum(nil))
}

type ConnectorPair struct {
	Prompt string `json:"prompt"`
	Reply  string `json:"reply"`
}

// ScreenConnector accepts only the bounded JSON produced by the ingress
// scanner. Decode first so escaped text is screened as it will be stored.
func ScreenConnector(ctx context.Context, scan *filescan.Result) ([]ConnectorPair, int, error) {
	if scan == nil || scan.Engine != filescan.EngineName || scan.MIME != "application/json" || len(scan.CleanBytes) > ConnectorMaxBytes {
		return nil, 0, errConnector
	}
	var rows []ConnectorPair
	if json.Unmarshal(scan.CleanBytes, &rows) != nil {
		var envelope struct {
			Items []ConnectorPair `json:"items"`
			ConnectorPair
		}
		if json.Unmarshal(scan.CleanBytes, &envelope) != nil {
			return nil, 0, errConnector
		}
		rows = envelope.Items
		if rows == nil {
			rows = []ConnectorPair{envelope.ConnectorPair}
		}
	}
	if len(rows) > 10000 {
		return nil, 0, errConnector
	}
	clean := rows[:0]
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		text := row.Prompt + "\n" + row.Reply
		if len(text) > 65536 || strings.TrimSpace(row.Prompt) == "" || strings.TrimSpace(row.Reply) == "" || Redact(text) != text || phiguard.Check(phiguard.Field{Name: "import", Text: text}) != nil || phiguard.MentionsHealth(text) {
			continue
		}
		clean = append(clean, row)
	}
	return clean, len(rows) - len(clean), nil
}
