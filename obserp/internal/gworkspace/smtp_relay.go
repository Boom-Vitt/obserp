package gworkspace

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

var (
	// ErrRelayNotConfigured is returned when no relay host or sender is set.
	ErrRelayNotConfigured = errors.New("gworkspace: SMTP relay is not configured")
	// ErrSTARTTLSRequired is returned when the server does not offer STARTTLS.
	// The client never falls back to plaintext.
	ErrSTARTTLSRequired = errors.New("gworkspace: SMTP relay did not offer STARTTLS; plaintext delivery refused")
	// ErrInvalidMessage rejects bad recipients and header injection attempts.
	ErrInvalidMessage = errors.New("gworkspace: invalid outbound message")
)

const maxRelayRecipients = 100 // Google Workspace SMTP relay limit per message

// RelayConfig points at the Google Workspace SMTP relay. With no Username the
// relay must allowlist the server's public IP; with one it uses SMTP AUTH
// (a Workspace app password). Neither mode needs a Gmail API scope.
type RelayConfig struct {
	Host      string // smtp-relay.gmail.com
	Port      int    // 587
	From      string // envelope and header sender
	HeloName  string // EHLO name; defaults to the sender's domain
	Username  string
	Password  string
	DryRun    bool          // run the DLP guard, send nothing
	Timeout   time.Duration // whole SMTP conversation; default 30s
	TLSConfig *tls.Config   // nil = system roots, ServerName = Host
}

// RelayConfigFromEnv reads OBSERP_SMTP_RELAY_*. An unset host means "not
// configured" and is not an error.
func RelayConfigFromEnv(getenv func(string) string) (RelayConfig, error) {
	env := func(name string) string { return strings.TrimSpace(getenv("OBSERP_SMTP_RELAY_" + name)) }
	cfg := RelayConfig{
		Host:     env("HOST"),
		Port:     587,
		From:     env("FROM"),
		HeloName: env("HELO"),
		Username: env("USERNAME"),
		Password: getenv("OBSERP_SMTP_RELAY_PASSWORD"),
		DryRun:   env("DRY_RUN") == "1",
	}
	if raw := env("PORT"); raw != "" {
		port, err := strconv.Atoi(raw)
		if err != nil {
			return RelayConfig{}, errors.New("gworkspace: OBSERP_SMTP_RELAY_PORT is not a number")
		}
		cfg.Port = port
	}
	if !cfg.Configured() {
		return cfg, nil
	}
	_, err := NewRelay(cfg, nil)
	return cfg, err
}

// Configured reports whether a relay host and sender are set.
func (c RelayConfig) Configured() bool { return c.Host != "" && c.From != "" }

// AuthMode names how the relay recognises this server.
func (c RelayConfig) AuthMode() string {
	if c.Username != "" {
		return "smtp_auth"
	}
	return "ip_allowlist"
}

// Message is a plain-text notification. The sender is always RelayConfig.From.
type Message struct {
	OrgID   string
	ActorID string
	To      []string
	Subject string
	Body    string
}

// Relay sends mail through the Workspace SMTP relay. Every message passes the
// Zero-PHI guard before a connection is opened.
// shortcut: text/plain only, so nothing the guard cannot read can be sent;
// add attachments together with archive/PDF scanning when e-Tax by Email lands.
type Relay struct {
	cfg   RelayConfig
	guard *Guard
	from  string
}

// NewRelay validates cfg. A nil guard still scans; it just has no audit sink.
func NewRelay(cfg RelayConfig, guard *Guard) (*Relay, error) {
	if !cfg.Configured() {
		return nil, ErrRelayNotConfigured
	}
	from, err := bareAddress(cfg.From)
	if err != nil {
		return nil, errors.New("gworkspace: OBSERP_SMTP_RELAY_FROM is not a valid address")
	}
	// Port 465 is implicit TLS, which this STARTTLS client does not speak.
	if cfg.Port < 1 || cfg.Port > 65535 || cfg.Port == 465 {
		return nil, errors.New("gworkspace: SMTP relay port must be a STARTTLS port such as 587")
	}
	if strings.ContainsAny(cfg.Host+cfg.HeloName, " \r\n") {
		return nil, errors.New("gworkspace: SMTP relay host is invalid")
	}
	if guard == nil {
		guard = &Guard{}
	}
	return &Relay{cfg: cfg, guard: guard, from: from}, nil
}

func bareAddress(raw string) (string, error) {
	if strings.ContainsAny(raw, "\r\n") {
		return "", ErrInvalidMessage
	}
	addr, err := mail.ParseAddress(raw)
	// A quoted local part may hold spaces and angle brackets, which would be
	// written into MAIL FROM / RCPT TO as extra SMTP parameters.
	if err != nil || strings.ContainsAny(addr.Address, " \t<>,\"") {
		return "", ErrInvalidMessage
	}
	return addr.Address, nil
}

// Send checks msg with the guard, then delivers it over STARTTLS.
func (r *Relay) Send(ctx context.Context, msg Message) error {
	if len(msg.To) == 0 || len(msg.To) > maxRelayRecipients || strings.ContainsAny(msg.Subject, "\r\n") {
		return ErrInvalidMessage
	}
	rcpts := make([]string, 0, len(msg.To))
	for _, raw := range msg.To {
		addr, err := bareAddress(raw)
		if err != nil {
			return err
		}
		rcpts = append(rcpts, addr)
	}
	if err := r.guard.Check(ctx, Outbound{
		Channel: "smtp_relay",
		OrgID:   msg.OrgID,
		ActorID: msg.ActorID,
		Fields:  []phiguard.Field{{Name: "subject", Text: msg.Subject}, {Name: "body", Text: msg.Body}},
	}); err != nil {
		return err
	}
	if r.cfg.DryRun {
		return nil
	}

	timeout := r.cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(r.cfg.Host, strconv.Itoa(r.cfg.Port)))
	if err != nil {
		return fmt.Errorf("gworkspace: SMTP relay dial failed: %w", err)
	}
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()

	c, err := smtp.NewClient(conn, r.cfg.Host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("gworkspace: SMTP relay greeting failed: %w", err)
	}
	defer c.Close()

	domain := r.from[strings.LastIndexByte(r.from, '@')+1:]
	helo := r.cfg.HeloName
	if helo == "" {
		helo = domain
	}
	if err := c.Hello(helo); err != nil {
		return fmt.Errorf("gworkspace: SMTP relay EHLO failed: %w", err)
	}
	if ok, _ := c.Extension("STARTTLS"); !ok {
		return ErrSTARTTLSRequired
	}
	tlsCfg := &tls.Config{}
	if r.cfg.TLSConfig != nil {
		tlsCfg = r.cfg.TLSConfig.Clone()
	}
	if tlsCfg.ServerName == "" {
		tlsCfg.ServerName = r.cfg.Host
	}
	if tlsCfg.MinVersion < tls.VersionTLS12 {
		tlsCfg.MinVersion = tls.VersionTLS12
	}
	if err := c.StartTLS(tlsCfg); err != nil {
		return fmt.Errorf("gworkspace: SMTP relay TLS failed: %w", err)
	}
	if r.cfg.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", r.cfg.Username, r.cfg.Password, r.cfg.Host)); err != nil {
			return fmt.Errorf("gworkspace: SMTP relay AUTH failed: %w", err)
		}
	}
	if err := c.Mail(r.from); err != nil {
		return fmt.Errorf("gworkspace: SMTP relay refused sender: %w", err)
	}
	for _, rcpt := range rcpts {
		if err := c.Rcpt(rcpt); err != nil {
			return fmt.Errorf("gworkspace: SMTP relay refused recipient: %w", err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("gworkspace: SMTP relay DATA failed: %w", err)
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	if _, err := w.Write(buildMIME(r.from, rcpts, msg.Subject, msg.Body, hex.EncodeToString(id[:])+"@"+domain, time.Now())); err != nil {
		return fmt.Errorf("gworkspace: SMTP relay write failed: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("gworkspace: SMTP relay rejected message: %w", err)
	}
	// The relay has accepted the message; a failed QUIT must not make the
	// caller send it again.
	_ = c.Quit()
	return nil
}

func buildMIME(from string, to []string, subject, body, messageID string, at time.Time) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s>\r\n",
		from, strings.Join(to, ",\r\n "), mime.QEncoding.Encode("utf-8", subject), at.Format(time.RFC1123Z), messageID)
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
	enc := base64.StdEncoding.EncodeToString([]byte(body))
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
	return b.Bytes()
}
