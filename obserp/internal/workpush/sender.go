// Package workpush sends generic work alerts to Apple Push Notification service.
package workpush

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

const topic = "org.boombignose.bbnMobile.app"

var (
	identifier  = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	deviceToken = regexp.MustCompile(`^([a-f0-9]{2}){32,100}$`)
	errConfig   = errors.New("workpush: invalid APNs configuration")
	errDelivery = errors.New("workpush: APNs delivery failed")
)

// Sender reuses a single HTTP/2 connection pool and signing identity across workers.
type Sender struct {
	client        *http.Client
	endpoint      string
	environment   string
	keyID, teamID string
	key           *ecdsa.PrivateKey
	now           func() time.Time

	mu     sync.Mutex
	issued time.Time
	jwt    string
}

// FromEnv returns nil, nil without reading credentials unless push is explicitly enabled.
func FromEnv() (*Sender, error) {
	if os.Getenv("MOBILE_PUSH_ENABLED") != "1" {
		return nil, nil
	}
	keyID := strings.TrimSpace(os.Getenv("APNS_KEY_ID"))
	teamID := strings.TrimSpace(os.Getenv("APNS_TEAM_ID"))
	if !identifier.MatchString(keyID) || !identifier.MatchString(teamID) || strings.TrimSpace(os.Getenv("APNS_TOPIC")) != topic {
		return nil, errConfig
	}

	var endpoint string
	environment := strings.TrimSpace(os.Getenv("APNS_ENVIRONMENT"))
	switch environment {
	case "production":
		endpoint = "https://api.push.apple.com/3/device/"
	case "sandbox":
		endpoint = "https://api.sandbox.push.apple.com/3/device/"
	default:
		return nil, errConfig
	}

	raw := strings.TrimSpace(os.Getenv("APNS_PRIVATE_KEY"))
	if len(raw) > 8192 || !strings.HasPrefix(raw, "-----BEGIN PRIVATE KEY-----") || strings.Count(raw, "-----BEGIN") != 1 {
		return nil, errConfig
	}
	block, rest := pem.Decode([]byte(raw))
	if block == nil || block.Type != "PRIVATE KEY" || len(block.Headers) != 0 || len(rest) != 0 {
		return nil, errConfig
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	key, ok := parsed.(*ecdsa.PrivateKey)
	if err != nil || !ok || key.Curve != elliptic.P256() {
		return nil, errConfig
	}

	protocols := new(http.Protocols)
	protocols.SetHTTP2(true)
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Protocols:           protocols,
			DisableCompression:  true,
			TLSHandshakeTimeout: 5 * time.Second,
			IdleConnTimeout:     90 * time.Second,
			TLSClientConfig: &tls.Config{
				MinVersion: tls.VersionTLS12,
				// Reject a peer without ALPN before sending credentials or device data.
				VerifyConnection: func(state tls.ConnectionState) error {
					if state.NegotiatedProtocol != "h2" {
						return errDelivery
					}
					return nil
				},
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &Sender{client: client, endpoint: endpoint, environment: environment, keyID: keyID, teamID: teamID, key: key, now: time.Now}, nil
}

// Environment pairs registrations with the endpoint selected at startup.
func (s *Sender) Environment() string { return s.environment }

func (s *Sender) providerToken() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// APNs accepts an iat up to an hour old. Compare wall time even after sleep or a clock reset.
	now := s.now().UTC()
	if age := now.Sub(s.issued); s.jwt != "" && age >= 0 && age < 50*time.Minute {
		return s.jwt, nil
	}
	// IDs are limited to ten ASCII letters and digits by FromEnv.
	enc := base64.RawURLEncoding.EncodeToString
	header := fmt.Sprintf(`{"alg":"ES256","kid":"%s"}`, s.keyID)
	claims := fmt.Sprintf(`{"iss":"%s","iat":%d}`, s.teamID, now.Unix())
	input := enc([]byte(header)) + "." + enc([]byte(claims))
	digest := sha256.Sum256([]byte(input))
	r, v, err := ecdsa.Sign(rand.Reader, s.key, digest[:])
	if err != nil {
		return "", errDelivery
	}
	// ES256 JWTs use two fixed-width integers, not an ASN.1 sequence.
	var sig [64]byte
	r.FillBytes(sig[:32])
	v.FillBytes(sig[32:])
	s.issued, s.jwt = now, input+"."+enc(sig[:])
	return s.jwt, nil
}

var alerts = map[string]struct{ th, en string }{
	"work_queued":             {"มีงานใหม่ในคิว", "New work is in the queue."},
	"work_assigned":           {"มีงานใหม่มอบหมายให้คุณ", "You have a new assignment."},
	"work_late":               {"มีงานเกินกำหนด", "A task is overdue."},
	"work_moved":              {"มีการส่งต่องาน", "A task has been handed off."},
	"work_cancelled":          {"มีการยกเลิกงาน", "A task was cancelled."},
	"work_approval_requested": {"มีงานรออนุมัติ", "A task needs approval."},
}

// Send submits one notification. The queue controls retries. Only invalid_device
// permits finish_mobile_push to remove the device registration.
func (s *Sender) Send(ctx context.Context, token, language, event string) (string, error) {
	alert, ok := alerts[event]
	if s == nil || s.client == nil || !ok || (language != "th" && language != "en") || !deviceToken.MatchString(token) {
		return "retry", errors.New("workpush: invalid notification")
	}
	if ctx.Err() != nil {
		return "retry", errDelivery
	}
	message := alert.th
	if language == "en" {
		message = alert.en
	}
	payload, err := json.Marshal(map[string]any{"aps": map[string]string{"alert": message, "sound": "default"}})
	if err != nil {
		return "retry", errDelivery
	}
	jwt, err := s.providerToken()
	if err != nil {
		return "retry", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint+token, bytes.NewReader(payload))
	if err != nil {
		return "retry", errDelivery
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "bearer "+jwt)
	req.Header.Set("apns-topic", topic)
	req.Header.Set("apns-push-type", "alert")
	req.Header.Set("apns-priority", "10")
	req.Header.Set("apns-expiration", "0") // Don't store stale alerts for an offline device.
	res, err := s.client.Do(req)
	if err != nil {
		// net/http errors may contain the full URL, including the device token.
		return "retry", errDelivery
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		return "delivered", nil
	case http.StatusGone:
		return "invalid_device", nil
	case http.StatusBadRequest, http.StatusForbidden:
		var failure struct {
			Reason string `json:"reason"`
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, 4096))
		if err != nil || len(body) == 4096 || json.Unmarshal(body, &failure) != nil {
			return "retry", errDelivery
		}
		if res.StatusCode == http.StatusBadRequest && (failure.Reason == "BadDeviceToken" || failure.Reason == "DeviceTokenNotForTopic") {
			return "invalid_device", nil
		}
		if res.StatusCode == http.StatusForbidden && failure.Reason == "ExpiredProviderToken" {
			s.mu.Lock()
			if s.jwt == jwt { // A late rejection must not evict a newer token.
				s.jwt = ""
			}
			s.mu.Unlock()
		}
	}
	return "retry", errDelivery
}
