package gworkspace

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Read-only view of users. An Internal app with a hospital-owned service
// account needs no Google verification and no CASA assessment for it.
const directoryScope = "https://www.googleapis.com/auth/admin.directory.user.readonly"

const (
	defaultDirectoryURL = "https://admin.googleapis.com"
	maxDirectoryPages   = 200 // 100,000 users per state
)

// ServiceAccount is the hospital's own read-only Directory service account.
type ServiceAccount struct {
	ClientEmail string
	PrivateKey  *rsa.PrivateKey
	TokenURL    string
}

// ParseServiceAccountJSON reads a Google service-account key file.
func ParseServiceAccountJSON(raw []byte) (ServiceAccount, error) {
	var doc struct {
		Type        string `json:"type"`
		ClientEmail string `json:"client_email"`
		PrivateKey  string `json:"private_key"`
		TokenURI    string `json:"token_uri"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Type != "service_account" || doc.ClientEmail == "" {
		return ServiceAccount{}, errors.New("gworkspace: not a service-account key file")
	}
	block, _ := pem.Decode([]byte(doc.PrivateKey))
	if block == nil {
		return ServiceAccount{}, errors.New("gworkspace: service-account private key is not PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return ServiceAccount{}, errors.New("gworkspace: service-account private key is not PKCS#8")
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return ServiceAccount{}, errors.New("gworkspace: service-account private key is not RSA")
	}
	return ServiceAccount{ClientEmail: doc.ClientEmail, PrivateKey: key, TokenURL: doc.TokenURI}, nil
}

// DirectoryConfig configures the Admin SDK Directory API client.
type DirectoryConfig struct {
	Domain string // hospital Workspace domain
	// AdminSubject is the admin the service account impersonates through
	// domain-wide delegation. Leave it empty when the service account itself
	// holds a read-only admin role.
	AdminSubject string
	Account      ServiceAccount
	BaseURL      string // default https://admin.googleapis.com
	HTTPClient   *http.Client
	Now          func() time.Time
}

// DirectoryClient lists offboarded users. It only ever issues GET requests.
type DirectoryClient struct {
	cfg DirectoryConfig

	mu       sync.Mutex
	token    string
	tokenExp time.Time
}

// NewDirectoryClient validates cfg and refuses any non-HTTPS endpoint.
func NewDirectoryClient(cfg DirectoryConfig) (*DirectoryClient, error) {
	if cfg.BaseURL == "" {
		cfg.BaseURL = defaultDirectoryURL
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Domain == "" || cfg.Account.ClientEmail == "" || cfg.Account.PrivateKey == nil {
		return nil, errors.New("gworkspace: directory sync needs a domain and a service account")
	}
	for _, raw := range []string{cfg.BaseURL, cfg.Account.TokenURL} {
		if u, err := url.Parse(raw); err != nil || u.Scheme != "https" || u.Host == "" {
			return nil, errors.New("gworkspace: directory endpoints must be https")
		}
	}
	return &DirectoryClient{cfg: cfg}, nil
}

func b64json(v any) string {
	raw, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// accessToken exchanges a signed JWT assertion (RFC 7523) and caches the result.
func (c *DirectoryClient) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.cfg.Now()
	if c.token != "" && now.Before(c.tokenExp) {
		return c.token, nil
	}
	claims := map[string]any{
		"iss":   c.cfg.Account.ClientEmail,
		"scope": directoryScope,
		"aud":   c.cfg.Account.TokenURL,
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
	}
	if c.cfg.AdminSubject != "" {
		claims["sub"] = c.cfg.AdminSubject
	}
	signingInput := b64json(map[string]string{"alg": "RS256", "typ": "JWT"}) + "." + b64json(claims)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.cfg.Account.PrivateKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.Account.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := c.doJSON(req, &out); err != nil {
		return "", fmt.Errorf("gworkspace: directory token exchange failed: %w", err)
	}
	if out.AccessToken == "" {
		return "", errors.New("gworkspace: directory token exchange returned no token")
	}
	c.token = out.AccessToken
	c.tokenExp = now.Add(time.Duration(out.ExpiresIn)*time.Second - time.Minute)
	return c.token, nil
}

func (c *DirectoryClient) doJSON(req *http.Request, dst any) error {
	res, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(dst)
}

// OffboardedUser is a Google account that must no longer reach the ERP.
type OffboardedUser struct {
	ID           string // immutable Google user ID; equals the OIDC `sub` claim
	PrimaryEmail string
	Reason       string // "suspended", "archived" or "deleted"
}

// ListOffboarded returns every suspended, archived and recently deleted user
// of the domain, one entry per Google user ID. When only some of the three
// listings fail it returns the users it did get together with the error.
func (c *DirectoryClient) ListOffboarded(ctx context.Context) ([]OffboardedUser, error) {
	token, err := c.accessToken(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]OffboardedUser{}
	var order []string
	var errs []error
	for _, state := range []struct{ reason, param, value string }{
		{"suspended", "query", "isSuspended=true"},
		{"archived", "query", "isArchived=true"},
		{"deleted", "showDeleted", "true"},
	} {
		q := url.Values{
			"domain":     {c.cfg.Domain},
			"maxResults": {"500"},
			"fields":     {"nextPageToken,users(id,primaryEmail)"},
			state.param:  {state.value},
		}
		for page := 0; ; page++ {
			if page == maxDirectoryPages {
				errs = append(errs, fmt.Errorf("gworkspace: directory list (%s) did not end", state.reason))
				break
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.BaseURL+"/admin/directory/v1/users?"+q.Encode(), nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Authorization", "Bearer "+token)
			var out struct {
				NextPageToken string `json:"nextPageToken"`
				Users         []struct {
					ID           string `json:"id"`
					PrimaryEmail string `json:"primaryEmail"`
				} `json:"users"`
			}
			if err := c.doJSON(req, &out); err != nil {
				c.mu.Lock()
				c.token = "" // a revoked token must not be reused until it expires
				c.mu.Unlock()
				errs = append(errs, fmt.Errorf("gworkspace: directory list (%s) failed: %w", state.reason, err))
				break
			}
			for _, u := range out.Users {
				if u.ID == "" {
					continue
				}
				if _, seen := byID[u.ID]; !seen {
					order = append(order, u.ID)
				}
				byID[u.ID] = OffboardedUser{ID: u.ID, PrimaryEmail: u.PrimaryEmail, Reason: state.reason}
			}
			if out.NextPageToken == "" {
				break
			}
			q.Set("pageToken", out.NextPageToken)
		}
	}
	var users []OffboardedUser
	for _, id := range order {
		users = append(users, byID[id])
	}
	return users, errors.Join(errs...)
}

// OffboardedLister is the part of DirectoryClient the Syncer needs. Users
// returned next to an error are still confirmed offboarded.
type OffboardedLister interface {
	ListOffboarded(ctx context.Context) ([]OffboardedUser, error)
}

// RevokeResult reports what DisableGoogleUser changed.
type RevokeResult struct {
	LocalUserID     string // empty when no local account is linked to the Google user ID
	Disabled        bool   // the account was active and is now disabled
	SessionsRevoked int
}

// SessionRevoker disables the local ERP account linked to an immutable Google
// user ID and ends its live sessions. It must be idempotent. Matching is by
// ID only: an email address can be renamed or reassigned to another person.
type SessionRevoker interface {
	DisableGoogleUser(ctx context.Context, googleUserID string, at time.Time) (RevokeResult, error)
}

// SyncStatus is the offboarding state shown on the status endpoint.
type SyncStatus struct {
	LastRunAt        time.Time
	LastSuccessAt    time.Time
	LastError        string // coarse code, never a raw error
	Offboarded       int    // offboarded Google users in the last listing
	Unlinked         int    // of those, users with no linked local account
	AccountsDisabled int64  // since start
	SessionsRevoked  int64  // since start
}

// Syncer applies Google Workspace offboarding to local accounts (ISO/IEC
// 27001:2022 A.5.18). It only ever removes access; re-enabling an account
// stays a deliberate admin action.
type Syncer struct {
	Lister  OffboardedLister
	Revoker SessionRevoker
	Audit   AuditSink        // optional
	Now     func() time.Time // optional

	mu      sync.Mutex
	status  SyncStatus
	pending []AuditEvent // events the sink refused; retried on the next pass
}

const maxPendingAudit = 1000

// Status returns a snapshot of the sync state.
func (s *Syncer) Status() SyncStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// audit records ev, or keeps it for the next pass: an account that is already
// disabled is skipped later, so its event would otherwise be lost for good.
func (s *Syncer) audit(ctx context.Context, ev AuditEvent) error {
	if s.Audit == nil {
		return nil
	}
	err := s.Audit.RecordSecurityEvent(ctx, ev)
	if err != nil {
		s.mu.Lock()
		if len(s.pending) < maxPendingAudit {
			s.pending = append(s.pending, ev)
		}
		s.mu.Unlock()
	}
	return err
}

// RunOnce lists offboarded users and disables each linked local account.
// One failing account does not stop the others.
func (s *Syncer) RunOnce(ctx context.Context) error {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	at := now()
	users, listErr := s.Lister.ListOffboarded(ctx)
	if listErr != nil && len(users) == 0 {
		s.mu.Lock()
		s.status.LastRunAt, s.status.LastError = at, "directory_list_failed"
		s.mu.Unlock()
		return listErr
	}
	var errs []error
	s.mu.Lock()
	retry := s.pending
	s.pending = nil
	s.mu.Unlock()
	for _, ev := range retry {
		if err := s.audit(ctx, ev); err != nil {
			errs = append(errs, err)
		}
	}
	var unlinked int
	var disabled, revoked int64
	for _, u := range users {
		res, err := s.Revoker.DisableGoogleUser(ctx, u.ID, at)
		ev := AuditEvent{
			At: at, Source: "auth", Event: "google_offboarded", Outcome: "success",
			TargetType: "user", TargetID: res.LocalUserID,
			Meta: map[string]string{
				"reason":           u.Reason,
				"google_user_id":   u.ID,
				"sessions_revoked": strconv.Itoa(res.SessionsRevoked),
			},
		}
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("gworkspace: offboarding Google user %s failed: %w", u.ID, err))
			ev.Outcome = "failure"
		case res.LocalUserID == "":
			unlinked++
			continue
		case !res.Disabled && res.SessionsRevoked == 0:
			continue // already offboarded on an earlier run
		default:
			revoked += int64(res.SessionsRevoked)
			if res.Disabled {
				disabled++
			}
		}
		if err := s.audit(ctx, ev); err != nil {
			errs = append(errs, err)
		}
	}
	s.mu.Lock()
	s.status.LastRunAt = at
	s.status.Offboarded, s.status.Unlinked = len(users), unlinked
	s.status.AccountsDisabled += disabled
	s.status.SessionsRevoked += revoked
	switch {
	case listErr != nil:
		s.status.LastError = "directory_list_failed"
	case len(errs) > 0:
		s.status.LastError = "offboarding_incomplete"
	default:
		s.status.LastSuccessAt, s.status.LastError = at, ""
	}
	s.mu.Unlock()
	return errors.Join(append(errs, listErr)...)
}

// Run calls RunOnce immediately and then every interval until ctx ends.
func (s *Syncer) Run(ctx context.Context, interval time.Duration, onError func(error)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := s.RunOnce(ctx); err != nil && onError != nil && ctx.Err() == nil {
			onError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
