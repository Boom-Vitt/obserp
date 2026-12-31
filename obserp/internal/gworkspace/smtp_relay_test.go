package gworkspace

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"math/big"
	"mime"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSMTP is a minimal relay. With a nil tlsCfg it never offers STARTTLS.
type fakeSMTP struct {
	ln     net.Listener
	tlsCfg *tls.Config
	hangUp bool // drop the connection right after accepting the message

	mu    sync.Mutex
	conns int
	plain []string // commands received before TLS
	tls   []string // commands received over TLS
	data  string
}

func newFakeSMTP(t *testing.T, tlsCfg *tls.Config) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeSMTP{ln: ln, tlsCfg: tlsCfg}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns++
			s.mu.Unlock()
			go s.handle(conn)
		}
	}()
	return s
}

func (s *fakeSMTP) handle(conn net.Conn) {
	defer conn.Close()
	tp := textproto.NewConn(conn)
	secure := false
	_ = tp.PrintfLine("220 fake ESMTP")
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		s.mu.Lock()
		if secure {
			s.tls = append(s.tls, line)
		} else {
			s.plain = append(s.plain, line)
		}
		s.mu.Unlock()
		switch strings.ToUpper(strings.SplitN(line, " ", 2)[0]) {
		case "EHLO":
			switch {
			case secure:
				_ = tp.PrintfLine("250-fake")
				_ = tp.PrintfLine("250 AUTH PLAIN")
			case s.tlsCfg != nil:
				_ = tp.PrintfLine("250-fake")
				_ = tp.PrintfLine("250 STARTTLS")
			default:
				_ = tp.PrintfLine("250 fake")
			}
		case "STARTTLS":
			_ = tp.PrintfLine("220 go ahead")
			tlsConn := tls.Server(conn, s.tlsCfg)
			if tlsConn.Handshake() != nil {
				return
			}
			tp, secure = textproto.NewConn(tlsConn), true
		case "AUTH":
			_ = tp.PrintfLine("235 ok")
		case "MAIL", "RCPT":
			_ = tp.PrintfLine("250 ok")
		case "DATA":
			_ = tp.PrintfLine("354 go")
			lines, err := tp.ReadDotLines()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.data = strings.Join(lines, "\n")
			s.mu.Unlock()
			_ = tp.PrintfLine("250 queued")
			if s.hangUp {
				return
			}
		case "QUIT":
			_ = tp.PrintfLine("221 bye")
			return
		default:
			_ = tp.PrintfLine("502 unsupported")
		}
	}
}

func (s *fakeSMTP) snapshot() (conns int, plain, secure []string, data string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns, append([]string(nil), s.plain...), append([]string(nil), s.tls...), s.data
}

// selfSignedTLS returns a server config for 127.0.0.1 and a client config that trusts it.
func selfSignedTLS(t *testing.T) (server, client *tls.Config) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "fake-relay"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, &tls.Config{RootCAs: pool}
}

func relayFor(t *testing.T, srv *fakeSMTP, clientTLS *tls.Config, mutate func(*RelayConfig)) (*Relay, *AuditLog) {
	t.Helper()
	cfg := RelayConfig{
		Host:      "127.0.0.1",
		Port:      srv.ln.Addr().(*net.TCPAddr).Port,
		From:      "erp-noreply@hospital.example",
		Timeout:   5 * time.Second,
		TLSConfig: clientTLS,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	log, _ := OpenAuditLog("")
	relay, err := NewRelay(cfg, &Guard{Audit: log})
	if err != nil {
		t.Fatal(err)
	}
	return relay, log
}

var cleanMessage = Message{
	To:      []string{"Approver <approver@hospital.example>", "cfo@hospital.example"},
	Subject: "[obserp] รออนุมัติ / Approval required: PO-2026-000123",
	Body:    "เปิดเอกสาร / Open: https://erp.hospital.example/approvals/PO-2026-000123\n",
}

func sawCommand(lines []string, verb string) bool {
	for _, l := range lines {
		if strings.HasPrefix(strings.ToUpper(l), verb) {
			return true
		}
	}
	return false
}

func TestGWorkspaceRelaySendsOnlyAfterSTARTTLS(t *testing.T) {
	serverTLS, clientTLS := selfSignedTLS(t)
	srv := newFakeSMTP(t, serverTLS)
	relay, _ := relayFor(t, srv, clientTLS, nil)

	if err := relay.Send(context.Background(), cleanMessage); err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	_, plain, secure, data := srv.snapshot()
	if sawCommand(plain, "MAIL") || sawCommand(plain, "RCPT") || sawCommand(plain, "DATA") || sawCommand(plain, "AUTH") {
		t.Fatalf("mail commands crossed the wire in plaintext: %v", plain)
	}
	if !sawCommand(plain, "EHLO HOSPITAL.EXAMPLE") {
		t.Fatalf("EHLO did not use the sender domain: %v", plain)
	}
	if !sawCommand(secure, "MAIL FROM:<ERP-NOREPLY@HOSPITAL.EXAMPLE>") ||
		!sawCommand(secure, "RCPT TO:<APPROVER@HOSPITAL.EXAMPLE>") || !sawCommand(secure, "RCPT TO:<CFO@HOSPITAL.EXAMPLE>") {
		t.Fatalf("envelope over TLS = %v", secure)
	}
	if sawCommand(secure, "AUTH") {
		t.Fatal("IP-allowlist mode must not send AUTH")
	}

	head, encoded, ok := strings.Cut(data, "\n\n")
	if !ok {
		t.Fatalf("message has no body separator: %q", data)
	}
	if !strings.Contains(head, "From: erp-noreply@hospital.example") || !strings.Contains(head, "Content-Type: text/plain; charset=utf-8") {
		t.Fatalf("unexpected headers: %q", head)
	}
	body, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(encoded, "\n", ""))
	if err != nil || string(body) != cleanMessage.Body {
		t.Fatalf("body = %q (%v), want %q", body, err, cleanMessage.Body)
	}
	var subject string
	for _, line := range strings.Split(strings.ReplaceAll(head, "\n ", " "), "\n") {
		if rest, found := strings.CutPrefix(line, "Subject: "); found {
			subject, err = new(mime.WordDecoder).DecodeHeader(rest)
		}
	}
	if err != nil || subject != cleanMessage.Subject {
		t.Fatalf("subject = %q (%v), want %q", subject, err, cleanMessage.Subject)
	}
}

func TestGWorkspaceRelayRefusesPlaintextFallback(t *testing.T) {
	srv := newFakeSMTP(t, nil) // a relay (or a STARTTLS-stripping middlebox) that offers no TLS
	relay, _ := relayFor(t, srv, nil, func(c *RelayConfig) { c.Username, c.Password = "erp@hospital.example", "app-password" })

	if err := relay.Send(context.Background(), cleanMessage); !errors.Is(err, ErrSTARTTLSRequired) {
		t.Fatalf("Send error = %v, want ErrSTARTTLSRequired", err)
	}
	_, plain, _, data := srv.snapshot()
	if sawCommand(plain, "MAIL") || sawCommand(plain, "AUTH") || sawCommand(plain, "DATA") || data != "" {
		t.Fatalf("message or credentials sent without TLS: %v", plain)
	}
}

func TestGWorkspaceRelayRejectsUntrustedCertificate(t *testing.T) {
	serverTLS, _ := selfSignedTLS(t)
	srv := newFakeSMTP(t, serverTLS)
	relay, _ := relayFor(t, srv, nil, nil) // system roots do not trust the test certificate

	err := relay.Send(context.Background(), cleanMessage)
	if err == nil || !strings.Contains(err.Error(), "TLS failed") {
		t.Fatalf("Send error = %v, want TLS verification failure", err)
	}
	if _, _, secure, _ := srv.snapshot(); len(secure) != 0 {
		t.Fatalf("commands sent over an unverified TLS session: %v", secure)
	}
}

func TestGWorkspaceRelaySMTPAuthOnlyOverTLS(t *testing.T) {
	serverTLS, clientTLS := selfSignedTLS(t)
	srv := newFakeSMTP(t, serverTLS)
	relay, _ := relayFor(t, srv, clientTLS, func(c *RelayConfig) { c.Username, c.Password = "erp@hospital.example", "app-password" })

	if err := relay.Send(context.Background(), cleanMessage); err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	_, plain, secure, _ := srv.snapshot()
	if sawCommand(plain, "AUTH") || !sawCommand(secure, "AUTH PLAIN ") {
		t.Fatalf("AUTH placement wrong: plain=%v tls=%v", plain, secure)
	}
}

func TestGWorkspaceRelayDLPBlocksBeforeDialing(t *testing.T) {
	serverTLS, clientTLS := selfSignedTLS(t)
	srv := newFakeSMTP(t, serverTLS)
	relay, log := relayFor(t, srv, clientTLS, nil)

	for name, msg := range map[string]Message{
		"thai id in body":   {To: cleanMessage.To, Subject: "Approval", Body: "เลขบัตร " + testID},
		"HN in subject":     {To: cleanMessage.To, Subject: "Refund HN-1234567", Body: "see ERP"},
		"card number":       {To: cleanMessage.To, Subject: "Refund", Body: "card 4111 1111 1111 1111"},
		"clinical keyword":  {To: cleanMessage.To, Subject: "ผลตรวจ", Body: "see ERP"},
		"non-UTF-8 payload": {To: cleanMessage.To, Subject: "Export", Body: string([]byte{0xff, 0xfe, 0x00})},
	} {
		if err := relay.Send(context.Background(), msg); !errors.Is(err, ErrPHIBlocked) {
			t.Errorf("%s: Send error = %v, want ErrPHIBlocked", name, err)
		}
	}
	if conns, _, _, _ := srv.snapshot(); conns != 0 {
		t.Fatalf("relay dialed %d times for blocked messages", conns)
	}
	events := log.Recent()
	if len(events) != 5 || events[0].Event != "dlp_blocked" || events[0].Meta["channel"] != "smtp_relay" {
		t.Fatalf("blocked attempts not audited: %+v", events)
	}
}

func TestGWorkspaceRelayRejectsHeaderInjectionAndBadRecipients(t *testing.T) {
	serverTLS, clientTLS := selfSignedTLS(t)
	srv := newFakeSMTP(t, serverTLS)
	relay, _ := relayFor(t, srv, clientTLS, nil)

	tooMany := make([]string, maxRelayRecipients+1)
	for i := range tooMany {
		tooMany[i] = "a@hospital.example"
	}
	for name, msg := range map[string]Message{
		"no recipient":       {Subject: "x", Body: "y"},
		"subject injection":  {To: []string{"a@hospital.example"}, Subject: "x\r\nBcc: evil@example.com", Body: "y"},
		"address injection":  {To: []string{"a@hospital.example\r\nRCPT TO:<evil@example.com>"}, Subject: "x", Body: "y"},
		"not an address":     {To: []string{"not-an-address"}, Subject: "x", Body: "y"},
		"smuggled parameter": {To: []string{`"victim@evil.example> NOTIFY=NEVER "@hospital.example`}, Subject: "x", Body: "y"},
		"too many addresses": {To: tooMany, Subject: "x", Body: "y"},
	} {
		if err := relay.Send(context.Background(), msg); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("%s: Send error = %v, want ErrInvalidMessage", name, err)
		}
	}
	if conns, _, _, _ := srv.snapshot(); conns != 0 {
		t.Fatalf("relay dialed %d times for invalid messages", conns)
	}
}

// Once the relay has accepted the message, a lost connection is not a failed
// send: reporting an error would make the caller send a duplicate.
func TestGWorkspaceRelayAcceptedMessageIsNotAnErrorWhenQuitFails(t *testing.T) {
	serverTLS, clientTLS := selfSignedTLS(t)
	srv := newFakeSMTP(t, serverTLS)
	srv.hangUp = true
	relay, _ := relayFor(t, srv, clientTLS, nil)

	if err := relay.Send(context.Background(), cleanMessage); err != nil {
		t.Fatalf("Send = %v after the relay queued the message", err)
	}
	if _, _, _, data := srv.snapshot(); data == "" {
		t.Fatal("relay never received the message")
	}
}

func TestGWorkspaceRelayDryRunScansButNeverDials(t *testing.T) {
	srv := newFakeSMTP(t, nil)
	relay, _ := relayFor(t, srv, nil, func(c *RelayConfig) { c.DryRun = true })

	if err := relay.Send(context.Background(), cleanMessage); err != nil {
		t.Fatalf("dry run failed: %v", err)
	}
	blocked := Message{To: cleanMessage.To, Subject: "x", Body: "HN-1234567"}
	if err := relay.Send(context.Background(), blocked); !errors.Is(err, ErrPHIBlocked) {
		t.Fatalf("dry run skipped the guard: %v", err)
	}
	if conns, _, _, _ := srv.snapshot(); conns != 0 {
		t.Fatalf("dry run dialed %d times", conns)
	}
}

func TestGWorkspaceRelayConfigFromEnv(t *testing.T) {
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }

	cfg, err := RelayConfigFromEnv(getenv)
	if err != nil || cfg.Configured() {
		t.Fatalf("empty env = (%+v, %v), want not configured", cfg, err)
	}
	if _, err := NewRelay(cfg, nil); !errors.Is(err, ErrRelayNotConfigured) {
		t.Fatalf("NewRelay on empty config = %v", err)
	}

	env["OBSERP_SMTP_RELAY_HOST"] = "smtp-relay.gmail.com"
	env["OBSERP_SMTP_RELAY_FROM"] = "erp-noreply@hospital.example"
	cfg, err = RelayConfigFromEnv(getenv)
	if err != nil || !cfg.Configured() || cfg.Port != 587 || cfg.AuthMode() != "ip_allowlist" {
		t.Fatalf("relay env = (%+v, %v)", cfg, err)
	}

	env["OBSERP_SMTP_RELAY_USERNAME"] = "erp@hospital.example"
	env["OBSERP_SMTP_RELAY_PASSWORD"] = "app-password"
	if cfg, _ = RelayConfigFromEnv(getenv); cfg.AuthMode() != "smtp_auth" {
		t.Fatalf("AuthMode = %q, want smtp_auth", cfg.AuthMode())
	}

	for name, value := range map[string]string{"PORT": "465", "FROM": "not-an-address"} {
		saved := env["OBSERP_SMTP_RELAY_"+name]
		env["OBSERP_SMTP_RELAY_"+name] = value
		if _, err := RelayConfigFromEnv(getenv); err == nil {
			t.Errorf("OBSERP_SMTP_RELAY_%s=%q was accepted", name, value)
		}
		env["OBSERP_SMTP_RELAY_"+name] = saved
	}
}
