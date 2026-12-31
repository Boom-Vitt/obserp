package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/modules/commercial"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	metaGraphVersion      = "v24.0"
	metaDefaultGraphURL   = "https://graph.facebook.com"
	metaDefaultOAuthURL   = "https://www.facebook.com"
	metaScopes            = "pages_show_list,pages_messaging,pages_manage_metadata,pages_read_engagement,pages_manage_engagement,pages_read_user_content,instagram_basic,instagram_manage_comments,instagram_manage_messages,business_management,pages_manage_posts,read_insights,instagram_manage_insights"
	inboxOAuthTTL         = 10 * time.Minute
	inboxTokenValidYears  = 10
	metaIGConvPrefix      = "ig:"
	instagramMaxBodyRunes = 1000
	defaultMaxBodyRunes   = 2000
)

var (
	numericIDRe            = regexp.MustCompile(`^[0-9]{1,64}$`)
	tokenLikeRe            = regexp.MustCompile(`[A-Za-z0-9_|.%~+/=-]{24,}`)
	errMetaAccountConflict = errors.New("this Meta Page or Instagram account is already connected to another workspace")
	errMetaAccountNotOwned = errors.New("meta account is not currently owned by this connection")
)

func isMetaAccountConflict(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errMetaAccountConflict) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "meta_account_conflict") || strings.Contains(msg, "already connected to another")
}

type metaCredentials struct {
	AppID             string `json:"appId,omitempty"`
	AppSecret         string `json:"appSecret,omitempty"`
	ConfigID          string `json:"configId,omitempty"`
	VerifyToken       string `json:"verifyToken,omitempty"`
	PageID            string `json:"pageId,omitempty"`
	PageName          string `json:"pageName,omitempty"`
	PageAccessToken   string `json:"pageAccessToken,omitempty"`
	InstagramID       string `json:"instagramId,omitempty"`
	InstagramUsername string `json:"instagramUsername,omitempty"`
}

type inboxConnectionView struct {
	ID                string  `json:"id"`
	OrgID             string  `json:"org_id"`
	Channel           string  `json:"channel"`
	Configured        bool    `json:"configured"`
	Enabled           bool    `json:"enabled"`
	Status            string  `json:"status"`
	WebhookKey        string  `json:"webhook_key"`
	Revision          string  `json:"revision"`
	TestedAt          *string `json:"tested_at"`
	ExpiresAt         *string `json:"expires_at"`
	ErrorCode         *string `json:"error_code"`
	AppID             string  `json:"app_id,omitempty"`
	ConfigID          string  `json:"config_id,omitempty"`
	VerifyToken       string  `json:"verify_token,omitempty"`
	PageID            string  `json:"page_id,omitempty"`
	PageName          string  `json:"page_name,omitempty"`
	InstagramID       string  `json:"instagram_id,omitempty"`
	InstagramUsername string  `json:"instagram_username,omitempty"`
	HasAppSecret      bool    `json:"has_app_secret"`
	HasPageToken      bool    `json:"has_page_token"`
	HasEnvApp         bool    `json:"has_env_app"`
}

type inboxConnectionPublicView struct {
	Configured bool   `json:"configured"`
	Enabled    bool   `json:"enabled"`
	Status     string `json:"status"`
}

type inboxThreadSummary struct {
	ID            string  `json:"id"`
	OrgID         string  `json:"org_id"`
	Title         string  `json:"title"`
	Status        string  `json:"status"`
	UpdatedAt     string  `json:"updated_at"`
	LastInboundAt *string `json:"last_inbound_at"`
	Unread        bool    `json:"unread"`
	IdentityID    string  `json:"identity_id,omitempty"`
	ConnectionID  string  `json:"connection_id,omitempty"`
	Platform      string  `json:"platform"`
	UserID        string  `json:"user_id,omitempty"`
	DisplayName   string  `json:"display_name,omitempty"`
	LastMessage   string  `json:"last_message"`
	LastDirection string  `json:"last_direction"`
	LastMessageAt *string `json:"last_message_at"`
	AssignedTo    string  `json:"assigned_to,omitempty"`
	// First-response timer: when the oldest unanswered inbound message must be answered.
	FirstResponseDueAt *string `json:"first_response_due_at"`
	SLABreached        bool    `json:"sla_breached"`
}

type inboxIdentityItem struct {
	ID             string  `json:"id"`
	ConnectionID   string  `json:"connection_id"`
	UserID         string  `json:"user_id"`
	ConversationID string  `json:"conversation_id"`
	DisplayName    string  `json:"display_name"`
	Email          *string `json:"email,omitempty"`
	Phone          *string `json:"phone,omitempty"`
	Platform       string  `json:"platform"`
}

type inboxMessageItem struct {
	ID           string  `json:"id"`
	IdentityID   string  `json:"identity_id"`
	ConnectionID string  `json:"connection_id"`
	PlatformID   *string `json:"platform_id,omitempty"`
	RequestID    *string `json:"request_id,omitempty"`
	Direction    string  `json:"direction"`
	Kind         string  `json:"kind"`
	Body         string  `json:"body"`
	Delivery     string  `json:"delivery"`
	HappenedAt   string  `json:"happened_at"`
}

type inboxNoteItem struct {
	ID        string `json:"id"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
}

type inboxQuickReplyItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

type metaPageCandidate struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	AccessToken       string `json:"-"`
	InstagramID       string `json:"instagram_id,omitempty"`
	InstagramUsername string `json:"instagram_username,omitempty"`
}

type pendingMetaPagePick struct {
	AuthorizationID string
	OrgID           string
	ActorID         string
	ConnectionID    string
	Creds           metaCredentials
	Pages           []metaPageCandidate
	ExpiresAt       time.Time
}

type memInboxOAuthState struct {
	AuthorizationID string
	OrgID           string
	ConnectionID    string
	Revision        string
	ReturnOrigin    string
	Ciphertext      string
	ExpiresAt       time.Time
	Claimed         bool
	Finished        bool
}

type memMetaAccountRoute struct {
	OrgID        string
	ConnectionID string
	WebhookKey   string
}

type memoryInboxStore struct {
	mu           sync.RWMutex
	connections  map[string]*memInboxConnection
	credentials  map[string]string
	oauthStates  map[string]*memInboxOAuthState
	metaAccounts map[string]memMetaAccountRoute
	deniedUsers  map[string]bool
	threads      map[string]map[string]*memInboxThread
	identities   map[string]map[string]*memInboxIdentity
	messages     map[string][]*memInboxMessage
	notes        map[string]map[string][]inboxNoteItem
	reads        map[string]time.Time
	quickReplies map[string][]inboxQuickReplyItem
	rawDigests   map[string]struct{}
}

type memInboxConnection struct {
	ID             string
	OrgID          string
	Channel        string
	Enabled        bool
	Status         string
	WebhookKey     string
	Revision       string
	TestedRevision string
	TestedAt       *time.Time
	ExpiresAt      *time.Time
	ErrorCode      *string
	CreatedAt      time.Time
}

type memInboxThread struct {
	SiteCode      string
	ID            string
	OrgID         string
	Title         string
	Status        string
	UpdatedAt     time.Time
	LastInboundAt *time.Time
	AssignedTo    string
}

type memInboxIdentity struct {
	ID             string
	OrgID          string
	ConnectionID   string
	ThreadID       string
	UserID         string
	ConversationID string
	DisplayName    string
	Email          *string
	Phone          *string
}

type memInboxMessage struct {
	ID           string
	OrgID        string
	IdentityID   string
	ConnectionID string
	PlatformID   *string
	RequestID    *string
	Direction    string
	Kind         string
	Body         string
	Delivery     string
	HappenedAt   time.Time
	CreatedBy    string
}

func newMemoryInboxStore() *memoryInboxStore {
	return &memoryInboxStore{
		connections:  make(map[string]*memInboxConnection),
		credentials:  make(map[string]string),
		oauthStates:  make(map[string]*memInboxOAuthState),
		metaAccounts: make(map[string]memMetaAccountRoute),
		deniedUsers:  make(map[string]bool),
		threads:      make(map[string]map[string]*memInboxThread),
		identities:   make(map[string]map[string]*memInboxIdentity),
		messages:     make(map[string][]*memInboxMessage),
		notes:        make(map[string]map[string][]inboxNoteItem),
		reads:        make(map[string]time.Time),
		quickReplies: make(map[string][]inboxQuickReplyItem),
		rawDigests:   make(map[string]struct{}),
	}
}

func (s *memoryInboxStore) isAccessDenied(orgID, userID string) bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.deniedUsers[orgID+":"+userID]
}

func (s *memoryInboxStore) setAccessDenied(orgID, userID string, denied bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := orgID + ":" + userID
	if denied {
		s.deniedUsers[key] = true
	} else {
		delete(s.deniedUsers, key)
	}
}

func isInboxAgentRole(role erpwire.Role) bool {
	return role == erpwire.Owner || role == erpwire.Admin || role == erpwire.Member
}

func isInboxStaffRole(role erpwire.Role) bool {
	return role == erpwire.Owner || role == erpwire.Admin
}

// inboxTeamView: owner, admin and crm_manager (crm_inbox:approve) see every thread; sales and
// telesale see threads assigned to them plus the unassigned queue.
func (rt *daemonRuntime) inboxTeamView(actor erpwire.Actor) bool {
	return commercial.IsTeamManager(actor, "crm_inbox", rt.now())
}

func (rt *daemonRuntime) memThreadVisible(th *memInboxThread, actor erpwire.Actor, team bool) bool {
	return th != nil && (th.SiteCode == "" || actor.AuthorizeScope("crm_inbox", "access", th.SiteCode, "", rt.now()) == nil) && (team || th.AssignedTo == "" || th.AssignedTo == actor.UserID())
}

// pgThreadVisible expects $2 = actor user id and $3 = inboxTeamView.
const pgThreadVisible = `($3::boolean OR t.assigned_to IS NULL OR t.assigned_to = $2::uuid)`

func (rt *daemonRuntime) checkThreadVisiblePG(ctx context.Context, tx pgx.Tx, actor erpwire.Actor, threadID string) error {
	var found bool
	err := tx.QueryRow(ctx, `SELECT true FROM public.inbox_threads t WHERE t.org_id = $1::uuid AND t.id = $4::uuid AND `+pgThreadVisible,
		actor.OrgID(), actor.UserID(), rt.inboxTeamView(actor), threadID).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return erpwire.ErrNotFound
	}
	return err
}

// Used when a channel has no enabled public.inbox_sla_policies row.
const inboxDefaultFirstResponseMinutes = 60

// inboxSLA returns the first-response deadline for the oldest inbound message after the last reply,
// and whether it has passed. shortcut: wall-clock minutes; the policy's business hours
// (private.inbox_business_minutes) are not applied, so a weekend message breaches early.
func inboxSLA(waitingSince *time.Time, minutes int, status string, now time.Time) (*string, bool) {
	if waitingSince == nil || status == "closed" {
		return nil, false
	}
	due := waitingSince.Add(time.Duration(minutes) * time.Minute).UTC()
	v := due.Format(time.RFC3339)
	return &v, now.After(due)
}

func memWaitingSince(s *memoryInboxStore, threadID string) *time.Time {
	var lastOut time.Time
	var waiting *time.Time
	for _, id := range s.identities[threadID] {
		for _, m := range s.messages[id.ID] {
			if m.Direction == "out" && m.HappenedAt.After(lastOut) {
				lastOut = m.HappenedAt
			}
		}
	}
	for _, id := range s.identities[threadID] {
		for _, m := range s.messages[id.ID] {
			if m.Direction == "in" && m.HappenedAt.After(lastOut) && (waiting == nil || m.HappenedAt.Before(*waiting)) {
				at := m.HappenedAt
				waiting = &at
			}
		}
	}
	return waiting
}

func memPlatform(s *memoryInboxStore, id *memInboxIdentity) string {
	for _, c := range s.connections {
		if c.ID == id.ConnectionID && c.Channel == lineChannel {
			return "line"
		}
	}
	if strings.HasPrefix(id.ConversationID, metaIGConvPrefix) {
		return "ig"
	}
	return "fb"
}

func (rt *daemonRuntime) getInboxAESKey() ([]byte, error) {
	rt.inboxMu.Lock()
	defer rt.inboxMu.Unlock()
	if len(rt.inboxKey) == 32 {
		return rt.inboxKey, nil
	}
	if rawEnv := strings.TrimSpace(rt.env.InboxKey); rawEnv != "" {
		decoded, err := base64.StdEncoding.DecodeString(rawEnv)
		if err != nil || len(decoded) != 32 {
			return nil, errors.New("OBSERP_INBOX_KEY must decode to 32 bytes")
		}
		rt.inboxKey = decoded
		return rt.inboxKey, nil
	}
	if dir := strings.TrimSpace(rt.dataDir); dir != "" {
		key, err := bundle.LoadOrCreatePrivateKey(dir, "crm-inbox.key", 32)
		if err != nil {
			return nil, fmt.Errorf("load crm-inbox.key: %w", err)
		}
		rt.inboxKey = key
		return rt.inboxKey, nil
	}
	if rt.appPool != nil {
		return nil, errors.New("persistent CRM inbox encryption key required")
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	rt.inboxKey = key
	return rt.inboxKey, nil
}

func sealInboxPayload(key []byte, plaintext []byte, binding string) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	combined := gcm.Seal(nil, nonce, plaintext, []byte(binding))
	if len(combined) < 16 {
		return "", errors.New("short gcm ciphertext")
	}
	tagStart := len(combined) - 16
	ct := combined[:tagStart]
	tag := combined[tagStart:]
	return strings.Join([]string{
		"v1",
		base64.RawURLEncoding.EncodeToString(nonce),
		base64.RawURLEncoding.EncodeToString(tag),
		base64.RawURLEncoding.EncodeToString(ct),
	}, "."), nil
}

func openInboxPayload(key []byte, envelope, binding string) ([]byte, error) {
	parts := strings.Split(strings.TrimSpace(envelope), ".")
	if len(parts) != 4 || parts[0] != "v1" || len(envelope) > 1500000 {
		return nil, errors.New("invalid inbox ciphertext envelope")
	}
	nonce, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(nonce) != 12 {
		return nil, errors.New("invalid inbox nonce")
	}
	tag, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(tag) != 16 {
		return nil, errors.New("invalid inbox auth tag")
	}
	ct, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		return nil, errors.New("invalid inbox ciphertext")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	combined := make([]byte, len(ct)+len(tag))
	copy(combined, ct)
	copy(combined[len(ct):], tag)
	return gcm.Open(nil, nonce, combined, []byte(binding))
}

func (rt *daemonRuntime) sealCredentials(creds metaCredentials, orgID, connID string) (string, error) {
	key, err := rt.getInboxAESKey()
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(creds)
	if err != nil {
		return "", err
	}
	return sealInboxPayload(key, raw, orgID+":"+connID)
}

func (rt *daemonRuntime) openCredentials(ciphertext, orgID, connID string) (metaCredentials, error) {
	if strings.TrimSpace(ciphertext) == "" {
		return metaCredentials{}, nil
	}
	key, err := rt.getInboxAESKey()
	if err != nil {
		return metaCredentials{}, err
	}
	plain, err := openInboxPayload(key, ciphertext, orgID+":"+connID)
	if err != nil {
		return metaCredentials{}, err
	}
	var out metaCredentials
	if err := json.Unmarshal(plain, &out); err != nil {
		return metaCredentials{}, err
	}
	return out, nil
}

func withEnvDefaults(c metaCredentials) metaCredentials {
	if c.AppID == "" {
		c.AppID = strings.TrimSpace(os.Getenv("OBSERP_META_APP_ID"))
	}
	if c.AppSecret == "" {
		c.AppSecret = strings.TrimSpace(os.Getenv("OBSERP_META_APP_SECRET"))
	}
	if c.ConfigID == "" {
		c.ConfigID = strings.TrimSpace(os.Getenv("OBSERP_META_LOGIN_CONFIG_ID"))
	}
	return c
}

func (rt *daemonRuntime) hasEffectiveInboxAccess(ctx context.Context, r *http.Request, actor erpwire.Actor) bool {
	if !isInboxAgentRole(actor.Role()) || actor.AuthorizeModule("crm_inbox", "access", rt.now()) != nil {
		return false
	}
	if rt.appPool == nil {
		return !rt.memInbox.isAccessDenied(actor.OrgID(), actor.UserID())
	}
	var allowed bool
	err := rt.withInboxAuthTx(ctx, r, actor, true, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT COALESCE(private.inbox_access($1::uuid), false)`, actor.OrgID()).Scan(&allowed)
	})
	return err == nil && allowed
}

// hasEffectiveInboxWriteAccess gates replies, notes and thread changes: crm_inbox:access only opens
// the inbox (telesale holds crm_inbox:R), writing needs crm_inbox:create. Built-in owner and admin
// keep writing, as their role matrix always grants it.
func (rt *daemonRuntime) hasEffectiveInboxWriteAccess(ctx context.Context, r *http.Request, actor erpwire.Actor) bool {
	return (isInboxStaffRole(actor.Role()) || actor.AuthorizeModule("crm_inbox", "create", rt.now()) == nil) &&
		rt.hasEffectiveInboxAccess(ctx, r, actor)
}

func (rt *daemonRuntime) hasEffectiveInboxManageAccess(ctx context.Context, r *http.Request, actor erpwire.Actor) bool {
	return isInboxStaffRole(actor.Role()) && rt.hasEffectiveInboxAccess(ctx, r, actor)
}

func setInboxAuthClaimsTx(ctx context.Context, tx pgx.Tx, sessionID string, actor erpwire.Actor) error {
	claims, err := json.Marshal(map[string]any{
		"session_id": sessionID,
		"sub":        actor.UserID(),
		"role":       "authenticated",
		"email":      actor.Email(),
		"aal":        string(actor.Assurance()),
		"exp":        actor.ExpiresAt().Unix(),
	})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "set local role authenticated"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `select set_config('request.jwt.claims',$1,true), set_config('request.jwt.claim.sub',$2,true), set_config('request.jwt.claim.role','authenticated',true)`, string(claims), actor.UserID()); err != nil {
		return err
	}
	return nil
}

func (rt *daemonRuntime) withInboxAuthTx(ctx context.Context, r *http.Request, actor erpwire.Actor, readOnly bool, fn func(pgx.Tx) error) error {
	if rt.appPool == nil {
		return errors.New("postgres unavailable")
	}
	accessMode := pgx.ReadWrite
	if readOnly {
		accessMode = pgx.ReadOnly
	}
	tx, err := rt.appPool.BeginTx(ctx, pgx.TxOptions{AccessMode: accessMode})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	sessID := ""
	sessionCtx := ctx
	if r != nil {
		sessionCtx = r.Context()
	}
	if sess, ok := kernel.SessionFromContext(sessionCtx); ok {
		sessID = sess.SessionID
	}
	if err := setInboxAuthClaimsTx(ctx, tx, sessID, actor); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// bestEffortExec runs an optional statement in a savepoint. Ignoring a plain
// tx.Exec error leaves the transaction aborted (SQLSTATE 25P02) for every later
// statement and for COMMIT.
func bestEffortExec(ctx context.Context, tx pgx.Tx, sql string, args ...any) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return
	}
	if _, err := sp.Exec(ctx, sql, args...); err != nil {
		_ = sp.Rollback(ctx)
		return
	}
	_ = sp.Commit(ctx)
}

func (rt *daemonRuntime) withInboxWorkerTx(ctx context.Context, readOnly bool, fn func(pgx.Tx) error) error {
	if rt.appPool == nil {
		return errors.New("postgres unavailable")
	}
	accessMode := pgx.ReadWrite
	if readOnly {
		accessMode = pgx.ReadOnly
	}
	tx, err := rt.appPool.BeginTx(ctx, pgx.TxOptions{AccessMode: accessMode})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "set local role bbn_inbox_worker"); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (rt *daemonRuntime) resolveCallbackOrigins(ctx context.Context, r *http.Request) (localCallback, tailscaleCallback, tailscaleOrigin string, tailscaleReady bool) {
	localOrigin := ""
	if rt.listenOrigin != "" {
		if u, err := url.Parse(rt.listenOrigin); err == nil && u.Host != "" {
			host := u.Host
			if h, p, err := netSplitHostPortSafe(host); err == nil && p != "" && (h == "127.0.0.1" || h == "::1") {
				host = "localhost:" + p
			}
			localOrigin = u.Scheme + "://" + host
		}
	}
	if localOrigin == "" && r != nil && r.Host != "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		if strings.HasPrefix(r.Host, "127.0.0.1") || strings.HasPrefix(r.Host, "localhost") {
			localOrigin = scheme + "://" + strings.Replace(r.Host, "127.0.0.1", "localhost", 1)
		}
	}
	if localOrigin != "" {
		localCallback = localOrigin + metaPopupCallback
	}

	if pub := strings.TrimSpace(rt.env.PublicOrigin); pub != "" {
		if u, err := url.Parse(pub); err == nil && strings.HasSuffix(strings.ToLower(u.Hostname()), ".ts.net") {
			if _, err := bundle.PublicOrigin(pub); err == nil {
				tailscaleOrigin = pub
				tailscaleReady = true
			}
		}
	}
	if rt.listenOrigin != "" {
		snap := rt.env.TailscaleCLI.InspectTailnet(ctx, rt.listenOrigin)
		if snap.ServeReady && snap.Origin != "" {
			tailscaleOrigin = snap.Origin
			tailscaleReady = true
		}
	}
	if tailscaleOrigin != "" {
		tailscaleCallback = strings.TrimRight(tailscaleOrigin, "/") + metaPopupCallback
	}
	return localCallback, tailscaleCallback, tailscaleOrigin, tailscaleReady
}

func netSplitHostPortSafe(hostport string) (string, string, error) {
	if !strings.Contains(hostport, ":") {
		return hostport, "", nil
	}
	idx := strings.LastIndex(hostport, ":")
	if idx <= 0 {
		return hostport, "", errors.New("no port")
	}
	return strings.Trim(hostport[:idx], "[]"), hostport[idx+1:], nil
}

func requestOriginFromHTTP(r *http.Request) string {
	if orig := strings.TrimSpace(r.Header.Get("Origin")); orig != "" {
		if validated, ok := validatePairingOrigin(orig); ok {
			return validated
		}
	}
	scheme := "http"
	if r.TLS != nil || strings.HasSuffix(strings.Split(r.Host, ":")[0], ".ts.net") {
		scheme = "https"
	}
	if validated, ok := validatePairingOrigin(scheme + "://" + r.Host); ok {
		return validated
	}
	return ""
}

func randomInboxToken(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func hmacHex(secret, message string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}

func sanitizeGraphErrorText(raw string) string {
	clean := tokenLikeRe.ReplaceAllString(raw, "…")
	clean = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, clean)
	clean = strings.TrimSpace(clean)
	if len(clean) > 220 {
		clean = clean[:220]
	}
	return clean
}

func (rt *daemonRuntime) graphBase() string {
	if strings.TrimSpace(rt.metaGraphBaseURL) != "" {
		return strings.TrimRight(rt.metaGraphBaseURL, "/")
	}
	return metaDefaultGraphURL
}

func (rt *daemonRuntime) oauthBase() string {
	if strings.TrimSpace(rt.metaOAuthBaseURL) != "" {
		return strings.TrimRight(rt.metaOAuthBaseURL, "/")
	}
	return metaDefaultOAuthURL
}

func (rt *daemonRuntime) graphHTTP() *http.Client {
	if rt.metaHTTPClient != nil {
		return rt.metaHTTPClient
	}
	return &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

type graphAPIError struct {
	Code    int
	Status  int
	Message string
}

func (e *graphAPIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("Meta Graph API #%d: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("Meta Graph API HTTP %d", e.Status)
}

func (rt *daemonRuntime) callGraph(ctx context.Context, method, path string, query url.Values, token, appSecret string, jsonBody any) ([]byte, error) {
	u, err := url.Parse(rt.graphBase() + "/" + metaGraphVersion + "/" + strings.TrimLeft(path, "/"))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	for k, vals := range query {
		for _, v := range vals {
			q.Add(k, v)
		}
	}
	if token != "" && appSecret != "" {
		q.Set("appsecret_proof", hmacHex(appSecret, token))
	}
	u.RawQuery = q.Encode()

	var bodyReader io.Reader
	if jsonBody != nil {
		encoded, err := json.Marshal(jsonBody)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cache-Control", "no-store")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if jsonBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := rt.graphHTTP().Do(req)
	if err != nil {
		return nil, fmt.Errorf("ติดต่อ Meta Graph API ไม่ได้: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	var errWrap struct {
		Error *struct {
			Message string `json:"message"`
			Code    int    `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &errWrap)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || errWrap.Error != nil {
		code := 0
		msg := fmt.Sprintf("HTTP %d", resp.StatusCode)
		if errWrap.Error != nil {
			code = errWrap.Error.Code
			if errWrap.Error.Message != "" {
				msg = sanitizeGraphErrorText(errWrap.Error.Message)
			}
		}
		return nil, &graphAPIError{Code: code, Status: resp.StatusCode, Message: msg}
	}
	return raw, nil
}

func (rt *daemonRuntime) verifyMetaPageToken(ctx context.Context, creds *metaCredentials) error {
	q := url.Values{}
	q.Set("fields", "id,name,instagram_business_account{id,username}")
	raw, err := rt.callGraph(ctx, http.MethodGet, url.PathEscape(creds.PageID), q, creds.PageAccessToken, creds.AppSecret, nil)
	if err != nil {
		return err
	}
	var parsed struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		IG   *struct {
			ID       string `json:"id"`
			Username string `json:"username"`
		} `json:"instagram_business_account"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return errors.New("รูปแบบคำตอบจาก Facebook Page API ไม่ถูกต้อง")
	}
	if parsed.ID != creds.PageID {
		return errors.New("Page ID ไม่ตรงกับโทเคนที่ใช้เชื่อมต่อ")
	}
	if strings.TrimSpace(parsed.Name) != "" {
		creds.PageName = strings.TrimSpace(parsed.Name)
	}
	if parsed.IG != nil && numericIDRe.MatchString(parsed.IG.ID) {
		creds.InstagramID = parsed.IG.ID
		creds.InstagramUsername = strings.TrimSpace(parsed.IG.Username)
	} else {
		creds.InstagramID = ""
		creds.InstagramUsername = ""
	}
	return nil
}

func (rt *daemonRuntime) subscribeMetaPage(ctx context.Context, pageID, pageToken, appSecret string) string {
	q := url.Values{}
	q.Set("subscribed_fields", "feed,messages")
	raw, err := rt.callGraph(ctx, http.MethodPost, url.PathEscape(pageID)+"/subscribed_apps", q, pageToken, appSecret, nil)
	if err != nil {
		var gErr *graphAPIError
		if errors.As(err, &gErr) && gErr.Code > 0 {
			return fmt.Sprintf("#%d", gErr.Code)
		}
		return "warning"
	}
	var res struct {
		Success bool `json:"success"`
	}
	if json.Unmarshal(raw, &res) == nil && res.Success {
		return "ok"
	}
	return "warning"
}

func (rt *daemonRuntime) exchangeCodeForPages(ctx context.Context, creds metaCredentials, code, redirectURI string) ([]metaPageCandidate, error) {
	eff := withEnvDefaults(creds)
	if eff.AppID == "" || eff.AppSecret == "" {
		return nil, errors.New("ต้องตั้งค่า Meta App ID และ App Secret ก่อนเชื่อมต่อด้วย Facebook")
	}
	exchangeToken := func(extra url.Values) (string, error) {
		q := url.Values{}
		q.Set("client_id", eff.AppID)
		q.Set("client_secret", eff.AppSecret)
		for k, v := range extra {
			q[k] = v
		}
		raw, err := rt.callGraph(ctx, http.MethodGet, "oauth/access_token", q, "", "", nil)
		if err != nil {
			return "", err
		}
		var tok struct {
			AccessToken string `json:"access_token"`
		}
		if err := json.Unmarshal(raw, &tok); err != nil || strings.TrimSpace(tok.AccessToken) == "" {
			return "", errors.New("ไม่ได้รับ access_token จาก Facebook")
		}
		return tok.AccessToken, nil
	}

	shortQ := url.Values{}
	shortQ.Set("redirect_uri", redirectURI)
	shortQ.Set("code", code)
	shortTok, err := exchangeToken(shortQ)
	if err != nil {
		return nil, err
	}

	longQ := url.Values{}
	longQ.Set("grant_type", "fb_exchange_token")
	longQ.Set("fb_exchange_token", shortTok)
	userTok, err := exchangeToken(longQ)
	if err != nil {
		// Fall back to short-lived user token if exchange endpoint declines in test setups.
		userTok = shortTok
	}

	accQ := url.Values{}
	accQ.Set("fields", "id,name,access_token,instagram_business_account{id,username}")
	accQ.Set("limit", "100")
	rawAcc, err := rt.callGraph(ctx, http.MethodGet, "me/accounts", accQ, userTok, eff.AppSecret, nil)
	if err != nil {
		return nil, err
	}
	var accounts struct {
		Data []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			AccessToken string `json:"access_token"`
			IG          *struct {
				ID       string `json:"id"`
				Username string `json:"username"`
			} `json:"instagram_business_account"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawAcc, &accounts); err != nil {
		return nil, errors.New("อ่านรายการเพจจาก Graph API ไม่สำเร็จ")
	}
	var pages []metaPageCandidate
	for _, p := range accounts.Data {
		if !numericIDRe.MatchString(p.ID) || strings.TrimSpace(p.AccessToken) == "" {
			continue
		}
		cand := metaPageCandidate{
			ID:          p.ID,
			Name:        strings.TrimSpace(p.Name),
			AccessToken: strings.TrimSpace(p.AccessToken),
		}
		if cand.Name == "" {
			cand.Name = p.ID
		}
		if p.IG != nil && numericIDRe.MatchString(p.IG.ID) {
			cand.InstagramID = p.IG.ID
			cand.InstagramUsername = strings.TrimSpace(p.IG.Username)
		}
		pages = append(pages, cand)
	}
	return pages, nil
}

// --- HTTP Handlers ---

func (rt *daemonRuntime) handleInboxOverview(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	now := rt.now().UTC()
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	if !rt.hasEffectiveInboxAccess(ctx, r, actor) {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
			"error":   "forbidden",
			"message": "Only owner, admin, crm_manager, sales, telesale, contact_center, or front-desk roles can open CRM Unified Inbox.",
		})
		return
	}

	canManage := isInboxStaffRole(actor.Role())
	view, threads, quickReplies, err := rt.loadInboxOverview(ctx, r, actor, canManage)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{
			"error":   "inbox_overview_failed",
			"message": err.Error(),
		})
		return
	}
	var meta any = view
	if !canManage {
		meta = inboxConnectionPublicView{
			Configured: view.Configured,
			Enabled:    view.Enabled,
			Status:     view.Status,
		}
	}
	localCB, tsCB, tsOrigin, tsReady := rt.resolveCallbackOrigins(ctx, r)
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"org_id":           actor.OrgID(),
		"can_manage":       canManage,
		"meta":             meta,
		"threads":          threads,
		"quick_replies":    quickReplies,
		"tailscale_origin": tsOrigin,
		"tailscale_ready":  tsReady,
		"callback_urls": map[string]string{
			"local":     localCB,
			"tailscale": tsCB,
		},
	})
}

func (rt *daemonRuntime) handleInboxThread(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	now := rt.now().UTC()
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	if !rt.hasEffectiveInboxAccess(ctx, r, actor) {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	threadID := strings.TrimSpace(r.URL.Query().Get("thread_id"))
	if uuid.Validate(threadID) != nil {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_thread_id"})
		return
	}
	detail, err := rt.loadInboxThreadDetail(ctx, r, actor, threadID)
	if err != nil {
		if errors.Is(err, erpwire.ErrNotFound) {
			rpcutil.WriteError(w, err)
			return
		}
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "inbox_thread_failed", "message": err.Error()})
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, detail)
}

type metaConfigRequest struct {
	AppID           string `json:"app_id"`
	AppSecret       string `json:"app_secret"`
	ConfigID        string `json:"config_id"`
	VerifyToken     string `json:"verify_token"`
	PageID          string `json:"page_id"`
	PageName        string `json:"page_name"`
	PageAccessToken string `json:"page_access_token"`
	InstagramID     string `json:"instagram_id"`
}

func (rt *daemonRuntime) handleInboxMetaConfig(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	now := rt.now().UTC()
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	if !rt.hasEffectiveInboxManageAccess(ctx, r, actor) {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
			"error":   "forbidden",
			"message": "Only organization owners or admins can configure Meta channels.",
		})
		return
	}
	var req metaConfigRequest
	if err := rpcutil.DecodeJSON(r, 64*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}

	existingID, existingRev, existingCreds, err := rt.loadStoredMetaCredentials(ctx, r, actor)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "load_config_failed"})
		return
	}

	next := existingCreds
	if v := strings.TrimSpace(req.AppID); v != "" {
		next.AppID = v
	}
	if v := strings.TrimSpace(req.AppSecret); v != "" {
		next.AppSecret = v
	}
	if v := strings.TrimSpace(req.ConfigID); v != "" {
		if !numericIDRe.MatchString(v) {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_config_id", "message": "Login Config ID must be numeric."})
			return
		}
		next.ConfigID = v
	} else if req.ConfigID == "" && existingCreds.ConfigID != "" {
		// Allow clearing optional config_id only when explicit field sent in JSON? Keep if omitted; explicit empty string keeps existing unless toggled elsewhere.
	}
	if v := strings.TrimSpace(req.VerifyToken); v != "" {
		next.VerifyToken = v
	}
	if next.VerifyToken == "" {
		if tok, tokErr := randomInboxToken(18); tokErr == nil {
			next.VerifyToken = "obserp_" + tok
		}
	}
	if v := strings.TrimSpace(req.InstagramID); v != "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "instagram_id_managed_automatically",
			"message": "Instagram Business Account ID is derived automatically from the verified Facebook Page.",
		})
		return
	}
	if v := strings.TrimSpace(req.PageID); v != "" {
		if !numericIDRe.MatchString(v) {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_page_id", "message": "Facebook Page ID must contain digits only."})
			return
		}
		if v != existingCreds.PageID {
			next.InstagramID = ""
			next.InstagramUsername = ""
		}
		next.PageID = v
	}
	if v := strings.TrimSpace(req.PageName); v != "" {
		next.PageName = v
	}
	if v := strings.TrimSpace(req.PageAccessToken); v != "" {
		next.PageAccessToken = v
	}

	// If Page ID + Page Access Token are both set and either Page field changed or token supplied directly, verify right now!
	directPageConnect := next.PageID != "" && next.PageAccessToken != "" && (strings.TrimSpace(req.PageID) != "" || strings.TrimSpace(req.PageAccessToken) != "")
	subStatus := ""
	if directPageConnect {
		eff := withEnvDefaults(next)
		verifyCopy := next
		verifyCopy.AppSecret = eff.AppSecret
		verifyCopy.InstagramID = ""
		verifyCopy.InstagramUsername = ""
		if err := rt.verifyMetaPageToken(ctx, &verifyCopy); err != nil {
			rpcutil.WriteJSON(w, http.StatusBadGateway, map[string]string{
				"error":   "meta_page_verify_failed",
				"message": err.Error(),
			})
			return
		}
		next.PageName = verifyCopy.PageName
		next.InstagramID = verifyCopy.InstagramID
		next.InstagramUsername = verifyCopy.InstagramUsername

		connID := existingID
		var expectedRev *string
		if connID == "" {
			connID = uuid.NewString()
		} else if existingRev != "" {
			expectedRev = &existingRev
		}
		expires := now.AddDate(inboxTokenValidYears, 0, 0)
		accounts := []string{next.PageID}
		if next.InstagramID != "" {
			accounts = append(accounts, next.InstagramID)
		}
		if err := rt.connectDirectMetaPage(ctx, r, actor, connID, next, expectedRev, expires, accounts); err != nil {
			if isMetaAccountConflict(err) {
				rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "meta_account_conflict", "message": errMetaAccountConflict.Error()})
				return
			}
			if strings.Contains(err.Error(), "Connection changed") {
				rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "save_connection_failed", "message": err.Error()})
				return
			}
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "enable_connection_failed", "message": err.Error()})
			return
		}
		subStatus = rt.subscribeMetaPage(ctx, next.PageID, next.PageAccessToken, eff.AppSecret)
	} else {
		connID := existingID
		var expectedRev *string
		if connID == "" {
			connID = uuid.NewString()
		} else if existingRev != "" {
			expectedRev = &existingRev
		}
		if _, err := rt.saveMetaConnection(ctx, r, actor, connID, next, expectedRev); err != nil {
			rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "save_connection_failed", "message": err.Error()})
			return
		}
	}

	view, _, _, _ := rt.loadInboxOverview(ctx, r, actor, true)
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"meta":             view,
		"subscribe_status": subStatus,
	})
}

type metaAuthorizeRequest struct {
	Popup          bool   `json:"popup"`
	UseLocalOrigin bool   `json:"use_local_origin"`
	Origin         string `json:"origin"`
	AppID          string `json:"app_id"`
	ConfigID       string `json:"config_id"`
}

func (rt *daemonRuntime) handleInboxMetaAuthorize(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	now := rt.now().UTC()
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	if !rt.hasEffectiveInboxManageAccess(ctx, r, actor) {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	var req metaAuthorizeRequest
	if r.ContentLength > 0 {
		if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
	}

	// The kernel has already validated the request Host and Origin. Bind the
	// callback to that origin, including the active desktop or Serve port.
	returnOrigin := requestOriginFromHTTP(r)
	if req.Origin != "" && req.Origin != returnOrigin {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "origin_mismatch"})
		return
	}
	if returnOrigin == "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "origin_unavailable", "message": "Cannot determine local or Tailscale origin for OAuth redirect."})
		return
	}

	connID, rev, creds, err := rt.loadStoredMetaCredentials(ctx, r, actor)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "load_config_failed"})
		return
	}
	if strings.TrimSpace(req.AppID) != "" {
		creds.AppID = strings.TrimSpace(req.AppID)
	}
	if strings.TrimSpace(req.ConfigID) != "" && numericIDRe.MatchString(strings.TrimSpace(req.ConfigID)) {
		creds.ConfigID = strings.TrimSpace(req.ConfigID)
	}
	eff := withEnvDefaults(creds)
	if eff.AppID == "" || eff.AppSecret == "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "meta_app_not_configured",
			"message": "กรุณากรอก Meta App ID และ App Secret (แนะนำ Test App: 1109462245209840) แล้วกดบันทึกก่อนเชื่อมต่อด้วย Facebook",
		})
		return
	}
	if connID == "" || strings.TrimSpace(req.AppID) != "" {
		if connID == "" {
			connID = uuid.NewString()
			rev, err = rt.saveMetaConnection(ctx, r, actor, connID, creds, nil)
		} else {
			rev, err = rt.saveMetaConnection(ctx, r, actor, connID, creds, &rev)
		}
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "save_connection_failed", "message": err.Error()})
			return
		}
	}

	state, err := randomInboxToken(32)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "state_generation_failed"})
		return
	}
	redirectURI := returnOrigin + "/crm"
	grantHash := sha256Hex(state)
	var pollToken string
	if req.Popup {
		if !req.UseLocalOrigin {
			_, _, tailnet, ready := rt.resolveCallbackOrigins(ctx, r)
			if ready && strings.HasPrefix(tailnet, "https://") {
				returnOrigin = tailnet
			}
		}
		redirectURI = returnOrigin + metaPopupCallback
		pollToken = state
		state = popupState(pollToken)
		grantHash = sha256Hex("popup-grant:" + state)
	}
	if err := rt.beginInboxOAuth(ctx, r, actor, connID, rev, grantHash, returnOrigin, now); err != nil {
		rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "oauth_begin_failed", "message": err.Error()})
		return
	}

	if req.Popup {
		rt.inboxMu.Lock()
		for key, login := range rt.inboxPolls {
			if !now.Before(login.expires) {
				delete(rt.inboxPolls, key)
			}
		}
		rt.inboxPolls[state] = &popupLogin{org: actor.OrgID(), user: actor.UserID(), origin: returnOrigin, expires: now.Add(inboxOAuthTTL)}
		rt.inboxMu.Unlock()
	}
	q := url.Values{}
	q.Set("client_id", eff.AppID)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	q.Set("response_type", "code")
	if eff.ConfigID != "" {
		q.Set("config_id", eff.ConfigID)
	} else {
		q.Set("scope", metaScopes)
	}
	authURL := rt.oauthBase() + "/" + metaGraphVersion + "/dialog/oauth?" + q.Encode()

	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"authorize_url": authURL,
		"poll_token":    pollToken,
		"redirect_uri":  redirectURI,
	})
}

type metaCompleteRequest struct {
	Code        string `json:"code"`
	State       string `json:"state"`
	RedirectURI string `json:"redirect_uri"`
}

func (rt *daemonRuntime) handleInboxMetaComplete(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	now := rt.now().UTC()
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	if !rt.hasEffectiveInboxManageAccess(ctx, r, actor) {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	var req metaCompleteRequest
	if err := rpcutil.DecodeJSON(r, 32*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	state := strings.TrimSpace(req.State)
	code := strings.TrimSpace(req.Code)
	if len(state) < 16 || code == "" || len(code) > 4096 {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_oauth_params", "message": "พารามิเตอร์จาก Facebook OAuth ไม่ครบหรือไม่ถูกต้อง"})
		return
	}

	status, result := rt.completeMetaLogin(ctx, actor, sha256Hex(state), code, "/crm", req.RedirectURI, now)
	rpcutil.WriteJSON(w, status, result)
}

func (rt *daemonRuntime) completeMetaLogin(ctx context.Context, actor erpwire.Actor, grantHash, code, callbackPath, requestedURI string, now time.Time) (int, any) {
	grant, err := rt.consumeInboxOAuth(ctx, grantHash, now)
	if err != nil {
		return http.StatusUnauthorized, map[string]string{"error": "oauth_expired", "message": "ลิงก์ยืนยันหมดอายุหรือถูกใช้ไปแล้ว กรุณากดเชื่อมต่อด้วย Facebook ใหม่อีกครั้ง"}
	}
	if grant.OrgID != actor.OrgID() || grant.Channel != "meta" {
		_ = rt.failInboxOAuth(ctx, grant.AuthorizationID)
		return http.StatusForbidden, map[string]string{"error": "forbidden"}
	}
	creds, err := rt.openCredentials(grant.Ciphertext, grant.OrgID, grant.ConnectionID)
	if err != nil {
		_ = rt.failInboxOAuth(ctx, grant.AuthorizationID)
		return http.StatusInternalServerError, map[string]string{"error": "decrypt_credentials_failed"}
	}
	redirectURI := grant.ReturnOrigin + callbackPath
	if requestedURI != "" && requestedURI != redirectURI {
		_ = rt.failInboxOAuth(ctx, grant.AuthorizationID)
		return http.StatusBadRequest, map[string]string{"error": "redirect_uri_mismatch"}
	}

	pages, err := rt.exchangeCodeForPages(ctx, creds, code, redirectURI)
	if err != nil {
		_ = rt.failInboxOAuth(ctx, grant.AuthorizationID)
		return http.StatusBadGateway, map[string]string{"error": "meta_oauth_failed", "message": err.Error()}
	}
	if len(pages) == 0 {
		_ = rt.failInboxOAuth(ctx, grant.AuthorizationID)
		return http.StatusBadRequest, map[string]string{
			"error":   "no_pages_found",
			"message": "ไม่พบ Facebook Page ที่บัญชีนี้ดูแล หรือยังไม่ได้ติ๊กเลือกอนุญาตสิทธิ์เพจขณะล็อกอิน",
		}
	}

	if len(pages) == 1 {
		res, bErr := rt.bindChosenMetaPage(ctx, grant.AuthorizationID, grant.OrgID, grant.ConnectionID, creds, pages[0], now)
		if bErr != nil {
			_ = rt.failInboxOAuth(ctx, grant.AuthorizationID)
			if isMetaAccountConflict(bErr) {
				return http.StatusConflict, map[string]string{"error": "meta_account_conflict", "message": errMetaAccountConflict.Error()}
			}
			return http.StatusBadGateway, map[string]string{"error": "meta_bind_failed", "message": bErr.Error()}
		}
		return http.StatusOK, res
	}

	pickToken, err := randomInboxToken(24)
	if err != nil {
		_ = rt.failInboxOAuth(ctx, grant.AuthorizationID)
		return http.StatusInternalServerError, map[string]string{"error": "pick_token_failed"}
	}
	rt.inboxMu.Lock()
	if rt.inboxPicks == nil {
		rt.inboxPicks = make(map[string]pendingMetaPagePick)
	}
	for k, p := range rt.inboxPicks {
		if !now.Before(p.ExpiresAt) {
			delete(rt.inboxPicks, k)
		}
	}
	rt.inboxPicks[pickToken] = pendingMetaPagePick{
		AuthorizationID: grant.AuthorizationID,
		OrgID:           actor.OrgID(),
		ActorID:         actor.UserID(),
		ConnectionID:    grant.ConnectionID,
		Creds:           creds,
		Pages:           pages,
		ExpiresAt:       now.Add(inboxOAuthTTL),
	}
	rt.inboxMu.Unlock()

	return http.StatusOK, map[string]any{
		"status":     "choose_page",
		"pick_token": pickToken,
		"pages":      pages,
	}
}

type metaSelectRequest struct {
	PickToken string `json:"pick_token"`
	PageID    string `json:"page_id"`
}

func (rt *daemonRuntime) handleInboxMetaSelect(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	now := rt.now().UTC()
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	if !rt.hasEffectiveInboxManageAccess(ctx, r, actor) {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	var req metaSelectRequest
	if err := rpcutil.DecodeJSON(r, 8*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	pickToken := strings.TrimSpace(req.PickToken)
	pageID := strings.TrimSpace(req.PageID)
	if pickToken == "" || !numericIDRe.MatchString(pageID) {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_page_selection"})
		return
	}

	rt.inboxMu.Lock()
	pick, exists := rt.inboxPicks[pickToken]
	if exists && pick.OrgID == actor.OrgID() && pick.ActorID == actor.UserID() {
		delete(rt.inboxPicks, pickToken)
	}
	rt.inboxMu.Unlock()

	if !exists || pick.OrgID != actor.OrgID() || pick.ActorID != actor.UserID() || !now.Before(pick.ExpiresAt) {
		rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "selection_expired", "message": "รายการเลือกเพจหมดอายุแล้ว กรุณาเชื่อมต่อ Facebook ใหม่อีกครั้ง"})
		return
	}

	var chosen *metaPageCandidate
	for i := range pick.Pages {
		if pick.Pages[i].ID == pageID {
			chosen = &pick.Pages[i]
			break
		}
	}
	if chosen == nil {
		_ = rt.failInboxOAuth(ctx, pick.AuthorizationID)
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_page"})
		return
	}

	res, err := rt.bindChosenMetaPage(ctx, pick.AuthorizationID, pick.OrgID, pick.ConnectionID, pick.Creds, *chosen, now)
	if err != nil {
		_ = rt.failInboxOAuth(ctx, pick.AuthorizationID)
		if isMetaAccountConflict(err) {
			rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "meta_account_conflict", "message": errMetaAccountConflict.Error()})
			return
		}
		rpcutil.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": "meta_bind_failed", "message": err.Error()})
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, res)
}

func (rt *daemonRuntime) bindChosenMetaPage(ctx context.Context, authID, orgID, connID string, base metaCredentials, page metaPageCandidate, now time.Time) (map[string]any, error) {
	eff := withEnvDefaults(base)
	next := base
	next.PageID = page.ID
	next.PageName = page.Name
	next.PageAccessToken = page.AccessToken
	next.InstagramID = ""
	next.InstagramUsername = ""
	if next.VerifyToken == "" {
		if tok, err := randomInboxToken(18); err == nil {
			next.VerifyToken = "obserp_" + tok
		}
	}

	verifyCopy := next
	verifyCopy.AppSecret = eff.AppSecret
	if err := rt.verifyMetaPageToken(ctx, &verifyCopy); err != nil {
		return nil, err
	}
	next.PageName = verifyCopy.PageName
	next.InstagramID = verifyCopy.InstagramID
	next.InstagramUsername = verifyCopy.InstagramUsername

	sealed, err := rt.sealCredentials(next, orgID, connID)
	if err != nil {
		return nil, err
	}
	expires := now.AddDate(inboxTokenValidYears, 0, 0)
	accounts := []string{next.PageID}
	if next.InstagramID != "" {
		accounts = append(accounts, next.InstagramID)
	}
	if err := rt.finishInboxOAuth(ctx, authID, connID, sealed, expires, accounts); err != nil {
		return nil, err
	}
	subStatus := rt.subscribeMetaPage(ctx, next.PageID, next.PageAccessToken, eff.AppSecret)
	return map[string]any{
		"status":             "connected",
		"page_id":            next.PageID,
		"page_name":          next.PageName,
		"instagram_id":       next.InstagramID,
		"instagram_username": next.InstagramUsername,
		"subscribe_status":   subStatus,
	}, nil
}

type normalizedInboundEvent struct {
	ID             string `json:"id"`
	UserID         string `json:"userId"`
	ConversationID string `json:"conversationId"`
	Kind           string `json:"kind"`
	Text           string `json:"text"`
	Timestamp      int64  `json:"timestamp"`
	DisplayName    string `json:"displayName,omitempty"`
}

func (rt *daemonRuntime) handleInboxSync(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	now := rt.now().UTC()
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	if !rt.hasEffectiveInboxWriteAccess(ctx, r, actor) {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}

	connID, rev, webhookKey, enabled, status, creds, err := rt.loadWorkerMetaConnection(ctx, r, actor)
	if err != nil || connID == "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "meta_not_connected", "message": "ยังไม่ได้เชื่อมต่อ Facebook Page"})
		return
	}
	if !enabled || status != "connected" || creds.PageID == "" || creds.PageAccessToken == "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "meta_not_enabled", "message": "การเชื่อมต่อเพจยังไม่พร้อมใช้งาน กรุณาเชื่อมต่อด้วย Facebook อีกครั้ง"})
		return
	}
	eff := withEnvDefaults(creds)

	platforms := []string{"messenger"}
	if creds.InstagramID != "" {
		platforms = append(platforms, "instagram")
	}

	cutoff := now.Add(-6*24*time.Hour - 23*time.Hour)
	upper := now.Add(4 * time.Minute)
	totalInserted := 0
	totalFetched := 0
	skippedOld := 0
	convCount := 0

	for _, plat := range platforms {
		platformAccountID := creds.PageID
		if plat == "instagram" {
			platformAccountID = creds.InstagramID
		}
		if platformAccountID == "" {
			continue
		}
		routedKey := rt.routeMetaWebhookAccount(ctx, platformAccountID)
		if routedKey == "" || (webhookKey != "" && subtle.ConstantTimeCompare([]byte(routedKey), []byte(webhookKey)) != 1) {
			if plat == "messenger" {
				rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "meta_not_enabled", "message": "การเชื่อมต่อเพจถูกยกเลิกหรือถูกโอนย้ายไปยังองค์กรอื่นแล้ว"})
				return
			}
			continue
		}

		q := url.Values{}
		q.Set("platform", plat)
		q.Set("limit", "25")
		q.Set("fields", "id,updated_time,participants{id,name,username},messages.limit(25){id,message,from,created_time,attachments{mime_type}}")
		raw, err := rt.callGraph(ctx, http.MethodGet, url.PathEscape(creds.PageID)+"/conversations", q, creds.PageAccessToken, eff.AppSecret, nil)
		if err != nil {
			// Instagram conversations may fail cleanly if Instagram permission isn't granted yet; keep Messenger sync working.
			if plat == "instagram" && convCount > 0 {
				continue
			}
			rpcutil.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": "graph_sync_failed", "message": err.Error()})
			return
		}
		var convResp struct {
			Data []struct {
				ID           string `json:"id"`
				UpdatedTime  string `json:"updated_time"`
				Participants *struct {
					Data []struct {
						ID       string `json:"id"`
						Name     string `json:"name"`
						Username string `json:"username"`
					} `json:"data"`
				} `json:"participants"`
				Messages *struct {
					Data []struct {
						ID          string `json:"id"`
						Message     string `json:"message"`
						CreatedTime string `json:"created_time"`
						From        *struct {
							ID    string `json:"id"`
							Name  string `json:"name"`
							Email string `json:"email"`
						} `json:"from"`
						Attachments *struct {
							Data []struct {
								MimeType string `json:"mime_type"`
							} `json:"data"`
						} `json:"attachments"`
					} `json:"data"`
				} `json:"messages"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &convResp); err != nil {
			continue
		}

		var platEvents []normalizedInboundEvent
		platProfiles := make(map[string]string)
		platSkippedOld := 0
		platConvCount := len(convResp.Data)
		for _, conv := range convResp.Data {
			buyerID := ""
			buyerName := ""
			if conv.Participants != nil {
				for _, p := range conv.Participants.Data {
					if p.ID != "" && p.ID != creds.PageID && p.ID != creds.InstagramID {
						buyerID = p.ID
						buyerName = strings.TrimSpace(p.Name)
						if buyerName == "" && p.Username != "" {
							buyerName = "@" + strings.TrimSpace(p.Username)
						}
						break
					}
				}
			}
			convID := strings.TrimSpace(conv.ID)
			if convID == "" {
				convID = buyerID
			}
			if plat == "instagram" && !strings.HasPrefix(convID, metaIGConvPrefix) {
				convID = metaIGConvPrefix + convID
			}
			if conv.Messages == nil {
				continue
			}
			for _, m := range conv.Messages.Data {
				if m.ID == "" || m.From == nil || m.From.ID == "" {
					continue
				}
				if m.From.ID == creds.PageID || (creds.InstagramID != "" && m.From.ID == creds.InstagramID) {
					continue
				}
				ts, tsOK := parseGraphTimestamp(m.CreatedTime)
				if !tsOK {
					continue
				}
				if ts.Before(cutoff) || ts.After(upper) {
					platSkippedOld++
					continue
				}
				uid := m.From.ID
				name := strings.TrimSpace(m.From.Name)
				if name == "" && uid == buyerID {
					name = buyerName
				}
				if len(name) > 200 {
					name = name[:200]
				}
				kind := "text"
				body := m.Message
				if body == "" && m.Attachments != nil && len(m.Attachments.Data) > 0 {
					isImg := false
					for _, a := range m.Attachments.Data {
						if strings.HasPrefix(strings.ToLower(a.MimeType), "image/") {
							isImg = true
							break
						}
					}
					if isImg {
						kind = "image"
						body = "[Image attachment]"
					} else {
						kind = "unsupported"
						body = "[Attachment]"
					}
				} else if body == "" {
					body = "[Message]"
				}
				if len(body) > 16000 {
					body = body[:16000]
				}
				platEvents = append(platEvents, normalizedInboundEvent{
					ID:             m.ID,
					UserID:         uid,
					ConversationID: convID,
					Kind:           kind,
					Text:           body,
					Timestamp:      ts.UnixMilli(),
					DisplayName:    name,
				})
				if name != "" {
					platProfiles[uid+"\x00"+convID] = name
				}
			}
		}

		sort.Slice(platEvents, func(i, j int) bool {
			return platEvents[i].Timestamp < platEvents[j].Timestamp
		})
		if len(platEvents) > 1000 {
			platEvents = platEvents[len(platEvents)-1000:]
		}
		if len(platEvents) > 0 {
			ins, ingErr := rt.ingestInboxEvents(ctx, actor.OrgID(), connID, rev, webhookKey, platformAccountID, platEvents, platProfiles)
			if ingErr != nil {
				if errors.Is(ingErr, errMetaAccountNotOwned) {
					if plat == "messenger" {
						rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "meta_not_enabled", "message": "การเชื่อมต่อเพจถูกยกเลิกหรือถูกโอนย้ายไปยังองค์กรอื่นแล้ว"})
						return
					}
					continue
				}
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "ingest_failed", "message": ingErr.Error()})
				return
			}
			totalInserted += ins
		}
		totalFetched += len(platEvents)
		skippedOld += platSkippedOld
		convCount += platConvCount
	}

	if rt.wsBus != nil && totalInserted > 0 {
		rt.wsBus.Publish(kernel.Event{
			Channel:   "inbox_messages",
			OrgID:     actor.OrgID(),
			Table:     "inbox_messages",
			Op:        "INSERT",
			EmittedAt: now,
		})
	}

	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"synced":        totalInserted,
		"fetched":       totalFetched,
		"skipped_old":   skippedOld,
		"conversations": convCount,
	})
}

func parseGraphTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05-0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

type inboxSendRequest struct {
	ThreadID   string `json:"thread_id"`
	IdentityID string `json:"identity_id"`
	RequestID  string `json:"request_id"`
	Body       string `json:"body"`
}

func (rt *daemonRuntime) handleInboxSend(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	now := rt.now().UTC()
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	if !rt.hasEffectiveInboxWriteAccess(ctx, r, actor) {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	var req inboxSendRequest
	if err := rpcutil.DecodeJSON(r, 32*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if uuid.Validate(req.ThreadID) != nil || uuid.Validate(req.IdentityID) != nil {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_thread_or_identity"})
		return
	}
	if strings.TrimSpace(req.RequestID) == "" {
		req.RequestID = uuid.NewString()
	} else if uuid.Validate(req.RequestID) != nil {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request_id"})
		return
	}
	body := strings.TrimSpace(req.Body)
	runes := utf8.RuneCountInString(body)
	if runes == 0 || runes > defaultMaxBodyRunes || len(body) > 8000 {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_message_body"})
		return
	}

	ident, err := rt.loadInboxIdentity(ctx, r, actor, req.ThreadID, req.IdentityID)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "identity_unavailable"})
		return
	}
	if strings.HasPrefix(ident.ConversationID, metaIGConvPrefix) && runes > instagramMaxBodyRunes {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{
			"error":   "instagram_text_too_long",
			"message": "ข้อความตอบกลับ Instagram ต้องไม่เกิน 1,000 ตัวอักษร",
		})
		return
	}

	channel := "meta"
	connID, rev, _, enabled, status, creds, err := rt.loadWorkerConnection(ctx, r, actor, channel)
	if err == nil && connID != ident.ConnectionID {
		channel = lineChannel
		connID, rev, _, enabled, status, creds, err = rt.loadWorkerConnection(ctx, r, actor, channel)
	}
	if err != nil || !enabled || status != "connected" || connID != ident.ConnectionID {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "channel_disabled", "message": "ช่องทางแชทไม่ได้เปิดใช้งาน"})
		return
	}

	claimed, msgID, err := rt.claimInboxSend(ctx, actor, req.ThreadID, req.IdentityID, rev, req.RequestID, body)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "claim_send_failed", "message": err.Error()})
		return
	}
	if !claimed {
		rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "already_claimed", "message": "คำขอส่งข้อความนี้กำลังประมวลผลหรือส่งไปแล้ว"})
		return
	}

	var platformID *string
	var sendErr error
	if channel == lineChannel {
		to := ident.UserID
		if _, group, ok := strings.Cut(ident.ConversationID, ":"); ok {
			to = group // group:<id> or room:<id> replies go to the chat, not the member
		}
		platformID, sendErr = rt.pushLineText(ctx, creds.PageAccessToken, to, req.RequestID, body)
	}
	eff := withEnvDefaults(creds)
	payload := map[string]any{
		"recipient":      map[string]string{"id": ident.UserID},
		"messaging_type": "RESPONSE",
		"message":        map[string]string{"text": body},
	}
	var rawResp []byte
	if channel == "meta" {
		rawResp, sendErr = rt.callGraph(ctx, http.MethodPost, url.PathEscape(creds.PageID)+"/messages", url.Values{}, creds.PageAccessToken, eff.AppSecret, payload)
	}
	if sendErr == nil && channel == "meta" {
		var receipt struct {
			MessageID string `json:"message_id"`
		}
		if json.Unmarshal(rawResp, &receipt) == nil && strings.TrimSpace(receipt.MessageID) != "" {
			pid := strings.TrimSpace(receipt.MessageID)
			platformID = &pid
		} else {
			sendErr = errors.New("ไม่ได้รับ message_id ตอบกลับจาก Meta")
		}
	}

	if finishErr := rt.finishInboxSend(ctx, actor, req.RequestID, platformID); finishErr != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "finish_send_failed", "message": "ส่งแล้วแต่บันทึกสถานะไม่สำเร็จ กรุณาตรวจสอบก่อนส่งซ้ำ"})
		return
	}
	if sendErr != nil {
		rpcutil.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": channel + "_send_failed", "message": sendErr.Error()})
		return
	}
	if rt.wsBus != nil {
		rt.wsBus.Publish(kernel.Event{
			Channel:   "inbox_messages",
			OrgID:     actor.OrgID(),
			Table:     "inbox_messages",
			Op:        "INSERT",
			RecordID:  msgID,
			EmittedAt: now,
		})
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"id":          msgID,
		"platform_id": platformID,
		"delivery":    "sent",
	})
}

type inboxCommandRequest struct {
	Command    string   `json:"command"`
	ThreadID   string   `json:"thread_id"`
	Status     string   `json:"status"`
	Body       string   `json:"body"`
	Title      string   `json:"title"`
	Tags       []string `json:"tags"`
	AssignedTo *string  `json:"assigned_to"`
}

func (rt *daemonRuntime) handleInboxCommand(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	now := rt.now().UTC()
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	if !rt.hasEffectiveInboxAccess(ctx, r, actor) {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	var req inboxCommandRequest
	if err := rpcutil.DecodeJSON(r, 32*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if req.Command != "read" && !rt.hasEffectiveInboxWriteAccess(ctx, r, actor) {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	data := map[string]any{}
	switch req.Command {
	case "update":
		if uuid.Validate(req.ThreadID) != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_thread_id"})
			return
		}
		if req.Status != "open" && req.Status != "pending" && req.Status != "closed" {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_status"})
			return
		}
		data["thread_id"] = req.ThreadID
		data["status"] = req.Status
		if req.Tags != nil {
			data["tags"] = req.Tags
		}
		if req.AssignedTo != nil {
			// Sales and telesale may only take a thread for themselves; a manager assigns anyone or "" (queue).
			to := strings.TrimSpace(*req.AssignedTo)
			if to != "" && uuid.Validate(to) != nil {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_assignee"})
				return
			}
			if to != actor.UserID() && !rt.inboxTeamView(actor) {
				rpcutil.WriteError(w, erpwire.ErrForbidden)
				return
			}
			data["assigned_to"] = to
		}
	case "note":
		if uuid.Validate(req.ThreadID) != nil || strings.TrimSpace(req.Body) == "" {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_note"})
			return
		}
		data["thread_id"] = req.ThreadID
		data["body"] = strings.TrimSpace(req.Body)
	case "read":
		if uuid.Validate(req.ThreadID) != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_thread_id"})
			return
		}
		data["thread_id"] = req.ThreadID
	case "quick_reply":
		if strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Body) == "" {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_quick_reply"})
			return
		}
		data["title"] = strings.TrimSpace(req.Title)
		data["body"] = strings.TrimSpace(req.Body)
	default:
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_command"})
		return
	}
	if err := rt.execInboxCommand(ctx, r, actor, req.Command, data); err != nil {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "command_failed", "message": err.Error()})
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (rt *daemonRuntime) handleInboxMetaWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		mode := r.URL.Query().Get("hub.mode")
		token := r.URL.Query().Get("hub.verify_token")
		challenge := r.URL.Query().Get("hub.challenge")
		key := strings.TrimSpace(r.URL.Query().Get("key"))
		if mode != "subscribe" || token == "" || challenge == "" || len(challenge) > 512 || key == "" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		connID, orgID, _, _, ct, err := rt.lookupWebhookConnection(r.Context(), key)
		if err != nil || connID == "" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		creds, err := rt.openCredentials(ct, orgID, connID)
		if err != nil || creds.VerifyToken == "" || subtle.ConstantTimeCompare([]byte(creds.VerifyToken), []byte(token)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, challenge)
		return
	}
	if r.Method != http.MethodPost {
		rpcutil.WriteJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 512*1024))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var body struct {
		Object string `json:"object"`
		Entry  []struct {
			ID        string `json:"id"`
			Messaging []struct {
				Sender struct {
					ID string `json:"id"`
				} `json:"sender"`
				Recipient struct {
					ID string `json:"id"`
				} `json:"recipient"`
				Timestamp int64 `json:"timestamp"`
				Message   *struct {
					MID         string `json:"mid"`
					Text        string `json:"text"`
					IsEcho      bool   `json:"is_echo"`
					Attachments []struct {
						Type string `json:"type"`
					} `json:"attachments"`
				} `json:"message"`
			} `json:"messaging"`
		} `json:"entry"`
	}
	if err := json.Unmarshal(rawBody, &body); err != nil || len(body.Entry) == 0 || (body.Object != "page" && body.Object != "instagram") {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	byID := make(map[string][]int, len(body.Entry))
	order := make([]string, 0, len(body.Entry))
	for i := range body.Entry {
		id := strings.TrimSpace(body.Entry[i].ID)
		if !numericIDRe.MatchString(id) {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if _, seen := byID[id]; !seen {
			order = append(order, id)
		}
		byID[id] = append(byID[id], i)
	}

	explicitKey := strings.TrimSpace(r.URL.Query().Get("key"))
	incomingSig := strings.TrimSpace(r.Header.Get("X-Hub-Signature-256"))
	now := rt.now().UTC()
	cutoff := now.Add(-6*24*time.Hour - 23*time.Hour).UnixMilli()
	upper := now.Add(4 * time.Minute).UnixMilli()

	type webhookAccountBatch struct {
		orgID   string
		connID  string
		rev     string
		key     string
		ownerID string
		events  []normalizedInboundEvent
	}
	batches := make([]webhookAccountBatch, 0, len(order))

	// Phase 1: verify every account binding, explicit-key match, and HMAC signature
	// before any database/store write across the batch.
	for _, entryID := range order {
		routedKey := rt.routeMetaWebhookAccount(r.Context(), entryID)
		if routedKey == "" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if explicitKey != "" && subtle.ConstantTimeCompare([]byte(explicitKey), []byte(routedKey)) != 1 {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		connID, orgID, rev, enabled, ct, err := rt.lookupWebhookConnection(r.Context(), routedKey)
		if err != nil || !enabled || connID == "" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		creds, err := rt.openCredentials(ct, orgID, connID)
		if err != nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		eff := withEnvDefaults(creds)
		if eff.AppSecret == "" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		expectedSig := "sha256=" + hmacHex(eff.AppSecret, string(rawBody))
		if len(expectedSig) != len(incomingSig) || subtle.ConstantTimeCompare([]byte(expectedSig), []byte(incomingSig)) != 1 {
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}
		ownerID := creds.PageID
		if body.Object == "instagram" {
			ownerID = creds.InstagramID
		}
		if ownerID == "" || ownerID != entryID {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}

		var events []normalizedInboundEvent
		for _, idx := range byID[entryID] {
			entry := body.Entry[idx]
			for _, m := range entry.Messaging {
				if m.Message == nil || m.Message.IsEcho || m.Sender.ID == "" || m.Sender.ID == ownerID || m.Message.MID == "" {
					continue
				}
				ts := m.Timestamp
				if ts < cutoff || ts > upper {
					continue
				}
				convID := m.Sender.ID
				if body.Object == "instagram" {
					convID = metaIGConvPrefix + m.Sender.ID
				}
				kind := "text"
				text := m.Message.Text
				if text == "" {
					isImg := false
					for _, a := range m.Message.Attachments {
						if strings.EqualFold(a.Type, "image") {
							isImg = true
							break
						}
					}
					if isImg {
						kind = "image"
						text = "[Image attachment]"
					} else {
						kind = "unsupported"
						text = "[Message]"
					}
				}
				events = append(events, normalizedInboundEvent{
					ID:             m.Message.MID,
					UserID:         m.Sender.ID,
					ConversationID: convID,
					Kind:           kind,
					Text:           text,
					Timestamp:      ts,
				})
			}
		}
		batches = append(batches, webhookAccountBatch{
			orgID:   orgID,
			connID:  connID,
			rev:     rev,
			key:     routedKey,
			ownerID: ownerID,
			events:  events,
		})
	}

	// Phase 2: write each verified account batch under its own binding/write boundary.
	for _, batch := range batches {
		if len(batch.events) == 0 {
			continue
		}
		inserted, err := rt.ingestInboxEvents(r.Context(), batch.orgID, batch.connID, batch.rev, batch.key, batch.ownerID, batch.events, nil)
		if err != nil {
			if errors.Is(err, errMetaAccountNotOwned) {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			http.Error(w, "ingest failed", http.StatusInternalServerError)
			return
		}
		if rt.wsBus != nil && inserted > 0 {
			rt.wsBus.Publish(kernel.Event{Channel: "inbox_messages", OrgID: batch.orgID, Table: "inbox_messages", Op: "INSERT", EmittedAt: now})
		}
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Persistence Layer (PostgreSQL RPCs + MemoryFixture fallback) ---

func credsToView(base *inboxConnectionView, creds metaCredentials) {
	eff := withEnvDefaults(creds)
	base.AppID = creds.AppID
	if base.AppID == "" && eff.AppID != "" {
		base.AppID = eff.AppID
	}
	base.ConfigID = creds.ConfigID
	if base.ConfigID == "" && eff.ConfigID != "" {
		base.ConfigID = eff.ConfigID
	}
	base.VerifyToken = creds.VerifyToken
	base.PageID = creds.PageID
	base.PageName = creds.PageName
	base.InstagramID = creds.InstagramID
	base.InstagramUsername = creds.InstagramUsername
	base.HasAppSecret = creds.AppSecret != "" || eff.AppSecret != ""
	base.HasPageToken = creds.PageAccessToken != ""
	base.HasEnvApp = strings.TrimSpace(os.Getenv("OBSERP_META_APP_ID")) != "" && strings.TrimSpace(os.Getenv("OBSERP_META_APP_SECRET")) != ""
}

func (rt *daemonRuntime) loadInboxOverview(ctx context.Context, r *http.Request, actor erpwire.Actor, canManage bool) (inboxConnectionView, []inboxThreadSummary, []inboxQuickReplyItem, error) {
	view := inboxConnectionView{
		OrgID:   actor.OrgID(),
		Channel: "meta",
		Status:  "not_configured",
	}
	threads := []inboxThreadSummary{}
	quickReplies := []inboxQuickReplyItem{}

	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.RLock()
		defer s.mu.RUnlock()
		if c, ok := s.connections[actor.OrgID()+":meta"]; ok {
			view.Enabled = c.Enabled
			view.Status = c.Status
			view.Configured = c.ID != "" && c.Status != "not_configured"
			if canManage {
				view.ID = c.ID
				view.WebhookKey = c.WebhookKey
				view.Revision = c.Revision
				view.ErrorCode = c.ErrorCode
				if c.TestedAt != nil {
					v := c.TestedAt.UTC().Format(time.RFC3339)
					view.TestedAt = &v
				}
				if c.ExpiresAt != nil {
					v := c.ExpiresAt.UTC().Format(time.RFC3339)
					view.ExpiresAt = &v
				}
				if creds, cErr := rt.openCredentials(s.credentials[c.ID], c.OrgID, c.ID); cErr == nil {
					credsToView(&view, creds)
				}
			}
		} else if canManage {
			credsToView(&view, metaCredentials{})
		}
		team := rt.inboxTeamView(actor)
		for _, th := range s.threads[actor.OrgID()] {
			if !rt.memThreadVisible(th, actor, team) {
				continue
			}
			sum := inboxThreadSummary{
				ID:         th.ID,
				OrgID:      th.OrgID,
				Title:      th.Title,
				Status:     th.Status,
				UpdatedAt:  th.UpdatedAt.UTC().Format(time.RFC3339),
				Platform:   "fb",
				AssignedTo: th.AssignedTo,
			}
			sum.FirstResponseDueAt, sum.SLABreached = inboxSLA(memWaitingSince(s, th.ID), inboxDefaultFirstResponseMinutes, th.Status, rt.now())
			if th.LastInboundAt != nil {
				v := th.LastInboundAt.UTC().Format(time.RFC3339)
				sum.LastInboundAt = &v
				readAt := s.reads[th.ID+":"+actor.UserID()]
				sum.Unread = readAt.Before(*th.LastInboundAt)
			}
			for _, id := range s.identities[th.ID] {
				sum.IdentityID = id.ID
				sum.ConnectionID = id.ConnectionID
				sum.UserID = id.UserID
				sum.DisplayName = id.DisplayName
				sum.Platform = memPlatform(s, id)
				msgs := s.messages[id.ID]
				if len(msgs) > 0 {
					last := msgs[len(msgs)-1]
					sum.LastMessage = last.Body
					sum.LastDirection = last.Direction
					v := last.HappenedAt.UTC().Format(time.RFC3339)
					sum.LastMessageAt = &v
				}
				break
			}
			threads = append(threads, sum)
		}
		sort.Slice(threads, func(i, j int) bool { return threads[i].UpdatedAt > threads[j].UpdatedAt })
		if qrs := s.quickReplies[actor.OrgID()]; len(qrs) > 0 {
			quickReplies = append(quickReplies, qrs...)
		}
		return view, threads, quickReplies, nil
	}

	var ciphertext string
	err := rt.withInboxAuthTx(ctx, r, actor, true, func(tx pgx.Tx) error {
		if canManage {
			var testedAt, expiresAt *time.Time
			rowErr := tx.QueryRow(ctx, `
				SELECT id::text, enabled, status, webhook_key, revision::text, tested_at, expires_at, error_code
				FROM public.inbox_connections
				WHERE org_id = $1::uuid AND channel = 'meta'
				LIMIT 1`, actor.OrgID()).Scan(
				&view.ID, &view.Enabled, &view.Status, &view.WebhookKey, &view.Revision, &testedAt, &expiresAt, &view.ErrorCode,
			)
			if rowErr != nil && !errors.Is(rowErr, pgx.ErrNoRows) {
				return rowErr
			}
			view.Configured = view.ID != "" && view.Status != "not_configured"
			if testedAt != nil {
				v := testedAt.UTC().Format(time.RFC3339)
				view.TestedAt = &v
			}
			if expiresAt != nil {
				v := expiresAt.UTC().Format(time.RFC3339)
				view.ExpiresAt = &v
			}
		} else {
			var connID string
			rowErr := tx.QueryRow(ctx, `
				SELECT id::text, enabled, status
				FROM public.inbox_connections
				WHERE org_id = $1::uuid AND channel = 'meta'
				LIMIT 1`, actor.OrgID()).Scan(&connID, &view.Enabled, &view.Status)
			if rowErr != nil && !errors.Is(rowErr, pgx.ErrNoRows) {
				return rowErr
			}
			view.Configured = connID != "" && view.Status != "not_configured"
		}

		rows, qErr := tx.Query(ctx, `
			SELECT
				t.id::text, t.title, t.status, t.updated_at, t.last_inbound_at,
				coalesce(i.id::text, ''), coalesce(i.connection_id::text, ''), coalesce(i.user_id, ''),
				coalesce(i.conversation_id, ''), coalesce(i.display_name, ''),
				coalesce(lm.body, ''), coalesce(lm.direction, ''), lm.happened_at,
				coalesce(t.last_inbound_at > coalesce(ir.read_at, to_timestamp(0)), false),
				coalesce(t.assigned_to::text, ''), coalesce(c.channel, ''), w.waiting_since,
				coalesce((SELECT p.first_response_minutes FROM public.inbox_sla_policies p
					WHERE p.org_id = t.org_id AND p.channel = c.channel AND p.enabled), $4::integer)
			FROM public.inbox_threads t
			LEFT JOIN LATERAL (
				SELECT id, connection_id, user_id, conversation_id, display_name
				FROM public.inbox_identities
				WHERE org_id = t.org_id AND thread_id = t.id
				ORDER BY id LIMIT 1
			) i ON true
			LEFT JOIN public.inbox_connections c ON c.org_id = t.org_id AND c.id = i.connection_id
			LEFT JOIN LATERAL (
				SELECT body, direction, happened_at
				FROM public.inbox_messages
				WHERE org_id = t.org_id AND identity_id = i.id
				ORDER BY happened_at DESC, id DESC LIMIT 1
			) lm ON true
			LEFT JOIN LATERAL (
				SELECT min(m.happened_at) AS waiting_since
				FROM public.inbox_messages m
				JOIN public.inbox_identities mi ON mi.org_id = m.org_id AND mi.id = m.identity_id
				WHERE m.org_id = t.org_id AND mi.thread_id = t.id AND m.direction = 'in'
					AND m.happened_at > coalesce((
						SELECT max(o.happened_at) FROM public.inbox_messages o
						JOIN public.inbox_identities oi ON oi.org_id = o.org_id AND oi.id = o.identity_id
						WHERE o.org_id = t.org_id AND oi.thread_id = t.id AND o.direction = 'out'), '-infinity')
			) w ON true
			LEFT JOIN public.inbox_reads ir ON ir.thread_id = t.id AND ir.user_id = $2::uuid
			WHERE t.org_id = $1::uuid AND `+pgThreadVisible+`
			ORDER BY t.updated_at DESC, t.id DESC
			LIMIT 100`, actor.OrgID(), actor.UserID(), rt.inboxTeamView(actor), inboxDefaultFirstResponseMinutes)
		if qErr != nil {
			return qErr
		}
		defer rows.Close()
		for rows.Next() {
			var sum inboxThreadSummary
			var convID, channel string
			var updAt time.Time
			var lastIn, lastMsgAt, waitingSince *time.Time
			var slaMinutes int
			sum.OrgID = actor.OrgID()
			if err := rows.Scan(
				&sum.ID, &sum.Title, &sum.Status, &updAt, &lastIn,
				&sum.IdentityID, &sum.ConnectionID, &sum.UserID, &convID, &sum.DisplayName,
				&sum.LastMessage, &sum.LastDirection, &lastMsgAt, &sum.Unread,
				&sum.AssignedTo, &channel, &waitingSince, &slaMinutes,
			); err != nil {
				return err
			}
			sum.FirstResponseDueAt, sum.SLABreached = inboxSLA(waitingSince, slaMinutes, sum.Status, rt.now())
			sum.UpdatedAt = updAt.UTC().Format(time.RFC3339)
			if lastIn != nil {
				v := lastIn.UTC().Format(time.RFC3339)
				sum.LastInboundAt = &v
			}
			if lastMsgAt != nil {
				v := lastMsgAt.UTC().Format(time.RFC3339)
				sum.LastMessageAt = &v
			}
			sum.Platform = "fb"
			if strings.HasPrefix(convID, metaIGConvPrefix) {
				sum.Platform = "ig"
			}
			if channel == lineChannel {
				sum.Platform = "line"
			}
			threads = append(threads, sum)
		}
		if err := rows.Err(); err != nil {
			return err
		}

		qrRows, qrErr := tx.Query(ctx, `SELECT id::text, title, body FROM public.inbox_quick_replies WHERE org_id = $1::uuid ORDER BY title`, actor.OrgID())
		if qrErr != nil {
			return qrErr
		}
		defer qrRows.Close()
		for qrRows.Next() {
			var qr inboxQuickReplyItem
			if err := qrRows.Scan(&qr.ID, &qr.Title, &qr.Body); err != nil {
				return err
			}
			quickReplies = append(quickReplies, qr)
		}
		return qrRows.Err()
	})
	if err != nil {
		return view, threads, quickReplies, err
	}

	if canManage {
		if view.ID != "" {
			_ = rt.withInboxWorkerTx(ctx, true, func(tx pgx.Tx) error {
				var raw json.RawMessage
				if qErr := tx.QueryRow(ctx, `SELECT public.inbox_worker_connection(NULL, $1::uuid, $2::uuid, $3::uuid)`, actor.OrgID(), view.ID, actor.UserID()).Scan(&raw); qErr != nil {
					return qErr
				}
				var decoded struct {
					Ciphertext string `json:"ciphertext"`
				}
				if json.Unmarshal(raw, &decoded) == nil {
					ciphertext = decoded.Ciphertext
				}
				return nil
			})
		}
		if ciphertext != "" {
			if creds, cErr := rt.openCredentials(ciphertext, actor.OrgID(), view.ID); cErr == nil {
				credsToView(&view, creds)
			} else {
				credsToView(&view, metaCredentials{})
			}
		} else {
			credsToView(&view, metaCredentials{})
		}
	}
	return view, threads, quickReplies, nil
}

func (rt *daemonRuntime) loadInboxThreadDetail(ctx context.Context, r *http.Request, actor erpwire.Actor, threadID string) (map[string]any, error) {
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.Lock()
		defer s.mu.Unlock()
		th := s.threads[actor.OrgID()][threadID]
		if !rt.memThreadVisible(th, actor, rt.inboxTeamView(actor)) {
			return nil, erpwire.ErrNotFound
		}
		s.reads[threadID+":"+actor.UserID()] = rt.now().UTC()
		idents := []inboxIdentityItem{}
		msgs := []inboxMessageItem{}
		for _, id := range s.identities[threadID] {
			plat := memPlatform(s, id)
			idents = append(idents, inboxIdentityItem{
				ID: id.ID, ConnectionID: id.ConnectionID, UserID: id.UserID,
				ConversationID: id.ConversationID, DisplayName: id.DisplayName, Email: id.Email, Phone: id.Phone, Platform: plat,
			})
			for _, m := range s.messages[id.ID] {
				msgs = append(msgs, inboxMessageItem{
					ID: m.ID, IdentityID: m.IdentityID, ConnectionID: m.ConnectionID,
					PlatformID: m.PlatformID, RequestID: m.RequestID, Direction: m.Direction,
					Kind: m.Kind, Body: m.Body, Delivery: m.Delivery, HappenedAt: m.HappenedAt.UTC().Format(time.RFC3339),
				})
			}
		}
		sort.Slice(msgs, func(i, j int) bool { return msgs[i].HappenedAt < msgs[j].HappenedAt })
		notes := slices.Clone(s.notes[actor.OrgID()][threadID])
		if notes == nil {
			notes = []inboxNoteItem{}
		}
		return map[string]any{
			"thread": map[string]any{
				"id": th.ID, "title": th.Title, "status": th.Status, "updated_at": th.UpdatedAt.UTC().Format(time.RFC3339),
				"assigned_to": th.AssignedTo,
			},
			"identities": idents,
			"messages":   msgs,
			"notes":      notes,
		}, nil
	}

	var result map[string]any
	err := rt.withInboxAuthTx(ctx, r, actor, false, func(tx pgx.Tx) error {
		var title, status, assignedTo string
		var updatedAt time.Time
		if qErr := tx.QueryRow(ctx, `SELECT t.title, t.status, t.updated_at, coalesce(t.assigned_to::text, '') FROM public.inbox_threads t WHERE t.org_id = $1::uuid AND t.id = $4::uuid AND `+pgThreadVisible,
			actor.OrgID(), actor.UserID(), rt.inboxTeamView(actor), threadID).Scan(&title, &status, &updatedAt, &assignedTo); qErr != nil {
			if errors.Is(qErr, pgx.ErrNoRows) {
				return erpwire.ErrNotFound
			}
			return qErr
		}
		// A read-only role (crm_inbox without edit) cannot record its read marker.
		bestEffortExec(ctx, tx, `SELECT public.inbox_command($1::uuid, 'read', $2::jsonb)`, actor.OrgID(), fmt.Sprintf(`{"thread_id":%q}`, threadID))

		identRows, qErr := tx.Query(ctx, `
			SELECT i.id::text, i.connection_id::text, i.user_id, i.conversation_id, i.display_name, i.email, i.phone, coalesce(c.channel, '')
			FROM public.inbox_identities i
			LEFT JOIN public.inbox_connections c ON c.org_id = i.org_id AND c.id = i.connection_id
			WHERE i.org_id = $1::uuid AND i.thread_id = $2::uuid
			ORDER BY i.id`, actor.OrgID(), threadID)
		if qErr != nil {
			return qErr
		}
		defer identRows.Close()
		idents := []inboxIdentityItem{}
		for identRows.Next() {
			var it inboxIdentityItem
			var channel string
			if err := identRows.Scan(&it.ID, &it.ConnectionID, &it.UserID, &it.ConversationID, &it.DisplayName, &it.Email, &it.Phone, &channel); err != nil {
				return err
			}
			it.Platform = "fb"
			if strings.HasPrefix(it.ConversationID, metaIGConvPrefix) {
				it.Platform = "ig"
			}
			if channel == lineChannel {
				it.Platform = "line"
			}
			idents = append(idents, it)
		}
		if err := identRows.Err(); err != nil {
			return err
		}

		msgRows, mErr := tx.Query(ctx, `
			SELECT m.id::text, m.identity_id::text, m.connection_id::text, m.platform_id, m.request_id::text, m.direction, m.kind, m.body, m.delivery, m.happened_at
			FROM public.inbox_messages m
			JOIN public.inbox_identities i ON i.org_id = m.org_id AND i.id = m.identity_id
			WHERE m.org_id = $1::uuid AND i.thread_id = $2::uuid
			ORDER BY m.happened_at ASC, m.id ASC
			LIMIT 250`, actor.OrgID(), threadID)
		if mErr != nil {
			return mErr
		}
		defer msgRows.Close()
		msgs := []inboxMessageItem{}
		for msgRows.Next() {
			var m inboxMessageItem
			var happened time.Time
			if err := msgRows.Scan(&m.ID, &m.IdentityID, &m.ConnectionID, &m.PlatformID, &m.RequestID, &m.Direction, &m.Kind, &m.Body, &m.Delivery, &happened); err != nil {
				return err
			}
			m.HappenedAt = happened.UTC().Format(time.RFC3339)
			msgs = append(msgs, m)
		}
		if err := msgRows.Err(); err != nil {
			return err
		}

		noteRows, nErr := tx.Query(ctx, `
			SELECT id::text, body, created_at
			FROM public.inbox_notes
			WHERE org_id = $1::uuid AND thread_id = $2::uuid AND erased_at IS NULL
			ORDER BY created_at DESC LIMIT 50`, actor.OrgID(), threadID)
		if nErr != nil {
			return nErr
		}
		defer noteRows.Close()
		notes := []inboxNoteItem{}
		for noteRows.Next() {
			var n inboxNoteItem
			var cr time.Time
			if err := noteRows.Scan(&n.ID, &n.Body, &cr); err != nil {
				return err
			}
			n.CreatedAt = cr.UTC().Format(time.RFC3339)
			notes = append(notes, n)
		}
		if err := noteRows.Err(); err != nil {
			return err
		}
		result = map[string]any{
			"thread": map[string]any{
				"id": threadID, "title": title, "status": status, "updated_at": updatedAt.UTC().Format(time.RFC3339),
				"assigned_to": assignedTo,
			},
			"identities": idents,
			"messages":   msgs,
			"notes":      notes,
		}
		return nil
	})
	return result, err
}

func (rt *daemonRuntime) loadStoredMetaCredentials(ctx context.Context, r *http.Request, actor erpwire.Actor) (connID, rev string, creds metaCredentials, err error) {
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.RLock()
		defer s.mu.RUnlock()
		c, ok := s.connections[actor.OrgID()+":meta"]
		if !ok {
			return "", "", metaCredentials{}, nil
		}
		ct := s.credentials[c.ID]
		creds, _ = rt.openCredentials(ct, c.OrgID, c.ID)
		return c.ID, c.Revision, creds, nil
	}
	err = rt.withInboxAuthTx(ctx, r, actor, true, func(tx pgx.Tx) error {
		qErr := tx.QueryRow(ctx, `SELECT id::text, revision::text FROM public.inbox_connections WHERE org_id = $1::uuid AND channel = 'meta' LIMIT 1`, actor.OrgID()).Scan(&connID, &rev)
		if errors.Is(qErr, pgx.ErrNoRows) {
			return nil
		}
		return qErr
	})
	if err != nil || connID == "" {
		return connID, rev, metaCredentials{}, err
	}
	var ciphertext string
	err = rt.withInboxWorkerTx(ctx, true, func(tx pgx.Tx) error {
		var raw json.RawMessage
		if qErr := tx.QueryRow(ctx, `SELECT public.inbox_worker_connection(NULL, $1::uuid, $2::uuid, $3::uuid)`, actor.OrgID(), connID, actor.UserID()).Scan(&raw); qErr != nil {
			return qErr
		}
		var dec struct {
			Ciphertext string `json:"ciphertext"`
		}
		if json.Unmarshal(raw, &dec) == nil {
			ciphertext = dec.Ciphertext
		}
		return nil
	})
	if err != nil || ciphertext == "" {
		return connID, rev, metaCredentials{}, err
	}
	creds, err = rt.openCredentials(ciphertext, actor.OrgID(), connID)
	return connID, rev, creds, err
}

func (rt *daemonRuntime) saveMetaConnection(ctx context.Context, r *http.Request, actor erpwire.Actor, connID string, creds metaCredentials, expectedRev *string) (string, error) {
	return rt.saveInboxConnection(ctx, r, actor, "meta", connID, creds, expectedRev)
}

// saveInboxConnection seals creds for one channel's connection. LINE reuses metaCredentials:
// AppSecret holds the channel secret and PageAccessToken the channel access token.
func (rt *daemonRuntime) saveInboxConnection(ctx context.Context, r *http.Request, actor erpwire.Actor, channel, connID string, creds metaCredentials, expectedRev *string) (string, error) {
	sealed, err := rt.sealCredentials(creds, actor.OrgID(), connID)
	if err != nil {
		return "", err
	}
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.Lock()
		defer s.mu.Unlock()
		key := actor.OrgID() + ":" + channel
		prev := s.connections[key]
		if prev != nil {
			if prev.ID != connID || expectedRev == nil || prev.Revision != *expectedRev {
				return "", errors.New("Connection changed; reload")
			}
			prev.Enabled = false
			prev.Status = "configured"
			prev.Revision = uuid.NewString()
			prev.TestedRevision = ""
			prev.TestedAt = nil
			prev.ErrorCode = nil
			s.credentials[prev.ID] = sealed
			return prev.Revision, nil
		}
		wkey := strings.ReplaceAll(uuid.NewString()+uuid.NewString(), "-", "")[:48]
		next := &memInboxConnection{
			ID:         connID,
			OrgID:      actor.OrgID(),
			Channel:    channel,
			Status:     "configured",
			WebhookKey: wkey,
			Revision:   uuid.NewString(),
			CreatedAt:  rt.now().UTC(),
		}
		s.connections[key] = next
		s.credentials[connID] = sealed
		return next.Revision, nil
	}

	var newRev string
	err = rt.withInboxAuthTx(ctx, r, actor, false, func(tx pgx.Tx) error {
		var exp any
		if expectedRev != nil && *expectedRev != "" {
			exp = *expectedRev
		}
		var savedID string
		if qErr := tx.QueryRow(ctx, `SELECT public.save_inbox_connection($1::uuid, $2::uuid, $5, $3, $4::uuid)::text`, actor.OrgID(), connID, sealed, exp, channel).Scan(&savedID); qErr != nil {
			return qErr
		}
		return tx.QueryRow(ctx, `SELECT revision::text FROM public.inbox_connections WHERE org_id = $1::uuid AND id = $2::uuid`, actor.OrgID(), savedID).Scan(&newRev)
	})
	return newRev, err
}

func setMemMetaAccountsLocked(s *memoryInboxStore, c *memInboxConnection, accounts []string) error {
	clean := make([]string, 0, len(accounts))
	seen := make(map[string]struct{}, len(accounts))
	for _, a := range accounts {
		a = strings.TrimSpace(a)
		if !numericIDRe.MatchString(a) {
			continue
		}
		if _, dup := seen[a]; dup {
			continue
		}
		seen[a] = struct{}{}
		if existing, exists := s.metaAccounts[a]; exists && existing.OrgID != c.OrgID {
			return errMetaAccountConflict
		}
		clean = append(clean, a)
	}
	for id, route := range s.metaAccounts {
		if route.ConnectionID == c.ID {
			delete(s.metaAccounts, id)
		}
	}
	for _, a := range clean {
		s.metaAccounts[a] = memMetaAccountRoute{
			OrgID:        c.OrgID,
			ConnectionID: c.ID,
			WebhookKey:   c.WebhookKey,
		}
	}
	return nil
}

// connectDirectMetaPage saves, verifies, updates account routing, and enables a direct Meta setup
// atomically so a cross-org conflict leaves both orgs' prior working bindings untouched.
func (rt *daemonRuntime) connectDirectMetaPage(ctx context.Context, r *http.Request, actor erpwire.Actor, connID string, creds metaCredentials, expectedRev *string, expires time.Time, accounts []string) error {
	sealed, err := rt.sealCredentials(creds, actor.OrgID(), connID)
	if err != nil {
		return err
	}
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.Lock()
		defer s.mu.Unlock()
		key := actor.OrgID() + ":meta"
		prev := s.connections[key]
		var target *memInboxConnection
		if prev != nil {
			if prev.ID != connID || expectedRev == nil || prev.Revision != *expectedRev {
				return errors.New("Connection changed; reload")
			}
			target = prev
		} else {
			wkey := strings.ReplaceAll(uuid.NewString()+uuid.NewString(), "-", "")[:48]
			target = &memInboxConnection{
				ID:         connID,
				OrgID:      actor.OrgID(),
				Channel:    "meta",
				WebhookKey: wkey,
				CreatedAt:  rt.now().UTC(),
			}
		}
		if err := setMemMetaAccountsLocked(s, target, accounts); err != nil {
			return err
		}
		now := rt.now().UTC()
		target.Revision = uuid.NewString()
		target.TestedRevision = target.Revision
		target.TestedAt = &now
		target.ExpiresAt = &expires
		target.Status = "connected"
		target.ErrorCode = nil
		target.Enabled = true
		s.connections[key] = target
		s.credentials[target.ID] = sealed
		return nil
	}

	tx, err := rt.appPool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadWrite})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	sessID := ""
	sessionCtx := ctx
	if r != nil {
		sessionCtx = r.Context()
	}
	if sess, ok := kernel.SessionFromContext(sessionCtx); ok {
		sessID = sess.SessionID
	}
	if err := setInboxAuthClaimsTx(ctx, tx, sessID, actor); err != nil {
		return err
	}
	var exp any
	if expectedRev != nil && *expectedRev != "" {
		exp = *expectedRev
	}
	var savedID string
	if err := tx.QueryRow(ctx, `SELECT public.save_inbox_connection($1::uuid, $2::uuid, 'meta', $3, $4::uuid)::text`, actor.OrgID(), connID, sealed, exp).Scan(&savedID); err != nil {
		return err
	}
	var newRev string
	if err := tx.QueryRow(ctx, `SELECT revision::text FROM public.inbox_connections WHERE org_id = $1::uuid AND id = $2::uuid`, actor.OrgID(), savedID).Scan(&newRev); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "reset role"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "set local role bbn_inbox_worker"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT public.record_inbox_test($1::uuid, $2::uuid, $3::uuid, $4::uuid, NULL, $5::timestamptz)`, actor.OrgID(), connID, actor.UserID(), newRev, expires); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT public.set_inbox_meta_accounts($1::uuid, $2::text[])`, connID, accounts); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "reset role"); err != nil {
		return err
	}
	if err := setInboxAuthClaimsTx(ctx, tx, sessID, actor); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT public.enable_inbox_connection($1::uuid, $2::uuid, true)`, actor.OrgID(), connID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (rt *daemonRuntime) beginInboxOAuth(ctx context.Context, r *http.Request, actor erpwire.Actor, connID, rev, stateHash, returnOrigin string, now time.Time) error {
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.Lock()
		defer s.mu.Unlock()
		c := s.connections[actor.OrgID()+":meta"]
		if c == nil || c.ID != connID || c.Revision != rev {
			return errors.New("Connection changed; reload")
		}
		for k, st := range s.oauthStates {
			if !now.Before(st.ExpiresAt) || st.ConnectionID == connID {
				delete(s.oauthStates, k)
			}
		}
		s.oauthStates[stateHash] = &memInboxOAuthState{
			AuthorizationID: uuid.NewString(),
			OrgID:           actor.OrgID(),
			ConnectionID:    connID,
			Revision:        rev,
			ReturnOrigin:    returnOrigin,
			Ciphertext:      s.credentials[connID],
			ExpiresAt:       now.Add(inboxOAuthTTL),
		}
		return nil
	}
	return rt.withInboxAuthTx(ctx, r, actor, false, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT public.begin_inbox_oauth($1::uuid, $2::uuid, $3::uuid, $4, $5)`, actor.OrgID(), connID, rev, stateHash, returnOrigin)
		return err
	})
}

type consumedOAuthGrant struct {
	AuthorizationID string
	ReturnOrigin    string
	OrgID           string
	ConnectionID    string
	Channel         string
	Ciphertext      string
}

func (rt *daemonRuntime) consumeInboxOAuth(ctx context.Context, stateHash string, now time.Time) (consumedOAuthGrant, error) {
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.Lock()
		defer s.mu.Unlock()
		st, ok := s.oauthStates[stateHash]
		if !ok || st.Claimed || !now.Before(st.ExpiresAt) {
			return consumedOAuthGrant{}, errors.New("expired")
		}
		c := s.connections[st.OrgID+":meta"]
		if c == nil || c.ID != st.ConnectionID || c.Revision != st.Revision {
			return consumedOAuthGrant{}, errors.New("connection changed")
		}
		st.Claimed = true
		return consumedOAuthGrant{
			AuthorizationID: st.AuthorizationID,
			ReturnOrigin:    st.ReturnOrigin,
			OrgID:           st.OrgID,
			ConnectionID:    st.ConnectionID,
			Channel:         "meta",
			Ciphertext:      s.credentials[c.ID],
		}, nil
	}
	var out consumedOAuthGrant
	err := rt.withInboxWorkerTx(ctx, false, func(tx pgx.Tx) error {
		var raw json.RawMessage
		if qErr := tx.QueryRow(ctx, `SELECT public.consume_inbox_grant($1)`, stateHash).Scan(&raw); qErr != nil {
			return qErr
		}
		var parsed struct {
			Authorization string `json:"authorization"`
			ReturnOrigin  string `json:"return_origin"`
			Ciphertext    string `json:"ciphertext"`
			Connection    struct {
				ID      string `json:"id"`
				OrgID   string `json:"org_id"`
				Channel string `json:"channel"`
			} `json:"connection"`
		}
		if len(raw) == 0 || string(raw) == "null" {
			return nil
		}
		if uErr := json.Unmarshal(raw, &parsed); uErr != nil {
			return uErr
		}
		out = consumedOAuthGrant{
			AuthorizationID: parsed.Authorization,
			ReturnOrigin:    parsed.ReturnOrigin,
			OrgID:           parsed.Connection.OrgID,
			ConnectionID:    parsed.Connection.ID,
			Channel:         parsed.Connection.Channel,
			Ciphertext:      parsed.Ciphertext,
		}
		return nil
	})
	return out, err
}

func (rt *daemonRuntime) finishInboxOAuth(ctx context.Context, authID, connID, ciphertext string, expires time.Time, accounts []string) error {
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, st := range s.oauthStates {
			if st.AuthorizationID == authID && st.Claimed && !st.Finished {
				c := s.connections[st.OrgID+":meta"]
				if c == nil || c.ID != connID {
					return errors.New("connection changed")
				}
				if err := setMemMetaAccountsLocked(s, c, accounts); err != nil {
					return err
				}
				now := rt.now().UTC()
				c.Revision = uuid.NewString()
				c.TestedRevision = c.Revision
				c.TestedAt = &now
				c.ExpiresAt = &expires
				c.Status = "connected"
				c.Enabled = true
				c.ErrorCode = nil
				s.credentials[connID] = ciphertext
				st.Finished = true
				return nil
			}
		}
		return errors.New("authorization expired")
	}
	return rt.withInboxWorkerTx(ctx, false, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT public.finish_inbox_grant($1::uuid, $2, $3::timestamptz)`, authID, ciphertext, expires); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT public.set_inbox_meta_accounts($1::uuid, $2::text[])`, connID, accounts); err != nil {
			return err
		}
		return nil
	})
}

func (rt *daemonRuntime) failInboxOAuth(ctx context.Context, authID string) error {
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, st := range s.oauthStates {
			if st.AuthorizationID == authID {
				st.Finished = true
				if c := s.connections[st.OrgID+":meta"]; c != nil {
					msg := "Authorization failed; reconnect the channel"
					c.Enabled = false
					c.Status = "error"
					c.ErrorCode = &msg
				}
				break
			}
		}
		return nil
	}
	return rt.withInboxWorkerTx(ctx, false, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT public.fail_inbox_grant($1::uuid)`, authID)
		return err
	})
}

func (rt *daemonRuntime) loadWorkerMetaConnection(ctx context.Context, r *http.Request, actor erpwire.Actor) (connID, rev, webhookKey string, enabled bool, status string, creds metaCredentials, err error) {
	return rt.loadWorkerConnection(ctx, r, actor, "meta")
}

func (rt *daemonRuntime) loadWorkerConnection(ctx context.Context, r *http.Request, actor erpwire.Actor, channel string) (connID, rev, webhookKey string, enabled bool, status string, creds metaCredentials, err error) {
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.RLock()
		defer s.mu.RUnlock()
		c, ok := s.connections[actor.OrgID()+":"+channel]
		if !ok {
			return "", "", "", false, "not_configured", metaCredentials{}, nil
		}
		creds, err = rt.openCredentials(s.credentials[c.ID], c.OrgID, c.ID)
		return c.ID, c.Revision, c.WebhookKey, c.Enabled, c.Status, creds, err
	}
	err = rt.withInboxAuthTx(ctx, r, actor, true, func(tx pgx.Tx) error {
		qErr := tx.QueryRow(ctx, `SELECT id::text FROM public.inbox_connections WHERE org_id = $1::uuid AND channel = $2 LIMIT 1`, actor.OrgID(), channel).Scan(&connID)
		if errors.Is(qErr, pgx.ErrNoRows) {
			return nil
		}
		return qErr
	})
	if err != nil || connID == "" {
		return connID, "", "", false, "not_configured", metaCredentials{}, err
	}
	err = rt.withInboxWorkerTx(ctx, true, func(tx pgx.Tx) error {
		var raw json.RawMessage
		if qErr := tx.QueryRow(ctx, `SELECT public.inbox_worker_connection(NULL, $1::uuid, $2::uuid, $3::uuid)`, actor.OrgID(), connID, actor.UserID()).Scan(&raw); qErr != nil {
			if errors.Is(qErr, pgx.ErrNoRows) {
				return nil
			}
			return qErr
		}
		var parsed struct {
			Ciphertext string `json:"ciphertext"`
			Connection struct {
				ID         string `json:"id"`
				Revision   string `json:"revision"`
				WebhookKey string `json:"webhook_key"`
				Enabled    bool   `json:"enabled"`
				Status     string `json:"status"`
			} `json:"connection"`
		}
		if len(raw) == 0 || string(raw) == "null" {
			return nil
		}
		if uErr := json.Unmarshal(raw, &parsed); uErr != nil {
			return uErr
		}
		connID = parsed.Connection.ID
		rev = parsed.Connection.Revision
		webhookKey = parsed.Connection.WebhookKey
		enabled = parsed.Connection.Enabled
		status = parsed.Connection.Status
		if parsed.Ciphertext != "" {
			creds, err = rt.openCredentials(parsed.Ciphertext, actor.OrgID(), connID)
		}
		return err
	})
	return
}

func (rt *daemonRuntime) lookupWebhookConnection(ctx context.Context, key string) (connID, orgID, rev string, enabled bool, ciphertext string, err error) {
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.RLock()
		defer s.mu.RUnlock()
		for _, c := range s.connections {
			if c.WebhookKey == key && c.Enabled && c.Status == "connected" {
				return c.ID, c.OrgID, c.Revision, c.Enabled, s.credentials[c.ID], nil
			}
		}
		return "", "", "", false, "", nil
	}
	err = rt.withInboxWorkerTx(ctx, true, func(tx pgx.Tx) error {
		var raw json.RawMessage
		if qErr := tx.QueryRow(ctx, `SELECT public.inbox_worker_connection($1, NULL, NULL, NULL)`, key).Scan(&raw); qErr != nil || len(raw) == 0 || string(raw) == "null" {
			return qErr
		}
		var parsed struct {
			Ciphertext string `json:"ciphertext"`
			Connection struct {
				ID       string `json:"id"`
				OrgID    string `json:"org_id"`
				Revision string `json:"revision"`
				Enabled  bool   `json:"enabled"`
			} `json:"connection"`
		}
		if uErr := json.Unmarshal(raw, &parsed); uErr != nil {
			return uErr
		}
		connID = parsed.Connection.ID
		orgID = parsed.Connection.OrgID
		rev = parsed.Connection.Revision
		enabled = parsed.Connection.Enabled
		ciphertext = parsed.Ciphertext
		return nil
	})
	return
}

func (rt *daemonRuntime) routeMetaWebhookAccount(ctx context.Context, accountID string) string {
	if !numericIDRe.MatchString(accountID) {
		return ""
	}
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.RLock()
		defer s.mu.RUnlock()
		route, ok := s.metaAccounts[accountID]
		if !ok {
			return ""
		}
		c := s.connections[route.OrgID+":meta"]
		if c == nil || c.ID != route.ConnectionID || !c.Enabled || c.Status != "connected" {
			return ""
		}
		return route.WebhookKey
	}
	var out string
	_ = rt.withInboxWorkerTx(ctx, true, func(tx pgx.Tx) error {
		var key *string
		if err := tx.QueryRow(ctx, `SELECT public.inbox_meta_route($1)`, accountID).Scan(&key); err == nil && key != nil {
			out = *key
		}
		return nil
	})
	return out
}

func (rt *daemonRuntime) ingestInboxEvents(ctx context.Context, orgID, connID, rev, webhookKey, accountID string, events []normalizedInboundEvent, profileNames map[string]string) (int, error) {
	return rt.ingestChannelEvents(ctx, "meta", orgID, connID, rev, webhookKey, accountID, events, profileNames)
}

func (rt *daemonRuntime) ingestChannelEvents(ctx context.Context, channel, orgID, connID, rev, webhookKey, accountID string, events []normalizedInboundEvent, profileNames map[string]string) (int, error) {
	aesKey, err := rt.getInboxAESKey()
	if err != nil {
		return 0, err
	}
	eventsJSON, err := json.Marshal(events)
	if err != nil {
		return 0, err
	}
	digest := sha256Hex(string(eventsJSON))
	sealedRaw, err := sealInboxPayload(aesKey, eventsJSON, orgID+":"+connID)
	if err != nil {
		return 0, err
	}

	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.Lock()
		defer s.mu.Unlock()
		c := s.connections[orgID+":"+channel]
		if c == nil || c.ID != connID || !c.Enabled || c.Status != "connected" || c.Revision != rev {
			return 0, errMetaAccountNotOwned
		}
		if webhookKey != "" && subtle.ConstantTimeCompare([]byte(c.WebhookKey), []byte(webhookKey)) != 1 {
			return 0, errMetaAccountNotOwned
		}
		if accountID != "" {
			route, ok := s.metaAccounts[accountID]
			if !ok || route.OrgID != orgID || route.ConnectionID != connID {
				return 0, errMetaAccountNotOwned
			}
			if webhookKey != "" && subtle.ConstantTimeCompare([]byte(route.WebhookKey), []byte(webhookKey)) != 1 {
				return 0, errMetaAccountNotOwned
			}
		}
		if _, dup := s.rawDigests[connID+":"+digest]; dup {
			return 0, nil
		}
		s.rawDigests[connID+":"+digest] = struct{}{}
		inserted := 0
		if s.threads[orgID] == nil {
			s.threads[orgID] = make(map[string]*memInboxThread)
		}
		for _, ev := range events {
			dupPlat := false
			for _, list := range s.messages {
				for _, m := range list {
					if m.ConnectionID == connID && m.PlatformID != nil && *m.PlatformID == ev.ID {
						dupPlat = true
						break
					}
				}
				if dupPlat {
					break
				}
			}
			if dupPlat {
				continue
			}
			var foundIdent *memInboxIdentity
			var existingThreadID string
			for tid, idMap := range s.identities {
				for _, id := range idMap {
					if id.ConnectionID == connID && id.UserID == ev.UserID {
						existingThreadID = tid
						if id.ConversationID == ev.ConversationID {
							foundIdent = id
							break
						}
					}
				}
				if foundIdent != nil {
					break
				}
			}
			happened := time.UnixMilli(ev.Timestamp).UTC()
			if foundIdent == nil {
				if existingThreadID == "" {
					existingThreadID = uuid.NewString()
					title := ev.DisplayName
					if title == "" {
						title = ev.UserID
					}
					s.threads[orgID][existingThreadID] = &memInboxThread{
						ID:            existingThreadID,
						OrgID:         orgID,
						Title:         title,
						Status:        "open",
						UpdatedAt:     happened,
						LastInboundAt: &happened,
					}
				}
				if s.identities[existingThreadID] == nil {
					s.identities[existingThreadID] = make(map[string]*memInboxIdentity)
				}
				foundIdent = &memInboxIdentity{
					ID: uuid.NewString(), OrgID: orgID, ConnectionID: connID,
					ThreadID: existingThreadID, UserID: ev.UserID, ConversationID: ev.ConversationID, DisplayName: ev.DisplayName,
				}
				s.identities[existingThreadID][foundIdent.ID] = foundIdent
			}
			pid := ev.ID
			s.messages[foundIdent.ID] = append(s.messages[foundIdent.ID], &memInboxMessage{
				ID: uuid.NewString(), OrgID: orgID, IdentityID: foundIdent.ID, ConnectionID: connID,
				PlatformID: &pid, Direction: "in", Kind: ev.Kind, Body: ev.Text, Delivery: "received", HappenedAt: happened,
			})
			if th := s.threads[orgID][foundIdent.ThreadID]; th != nil {
				if happened.After(th.UpdatedAt) {
					th.UpdatedAt = happened
				}
				if th.LastInboundAt == nil || happened.After(*th.LastInboundAt) {
					th.LastInboundAt = &happened
				}
				if ev.DisplayName != "" && (th.Title == ev.UserID || th.Title == "") {
					th.Title = ev.DisplayName
				}
			}
			inserted++
		}
		return inserted, nil
	}

	var inserted int
	checkPGAccountOwned := func(tx pgx.Tx) error {
		if accountID == "" {
			return nil
		}
		var routedKey *string
		if qErr := tx.QueryRow(ctx, `SELECT public.inbox_meta_route($1)`, accountID).Scan(&routedKey); qErr != nil {
			return qErr
		}
		if routedKey == nil || *routedKey == "" {
			return errMetaAccountNotOwned
		}
		if webhookKey != "" && subtle.ConstantTimeCompare([]byte(*routedKey), []byte(webhookKey)) != 1 {
			return errMetaAccountNotOwned
		}
		return nil
	}
	err = rt.withInboxWorkerTx(ctx, false, func(tx pgx.Tx) error {
		if err := checkPGAccountOwned(tx); err != nil {
			return err
		}
		if qErr := tx.QueryRow(ctx, `SELECT public.ingest_inbox_events($1::uuid, $6, $2::uuid, $3, $4, $5::jsonb)`, connID, rev, digest, sealedRaw, string(eventsJSON), channel).Scan(&inserted); qErr != nil {
			var pgErr *pgconn.PgError
			if errors.As(qErr, &pgErr) && pgErr.Code == "42501" {
				return errMetaAccountNotOwned
			}
			return qErr
		}
		// Re-check route inside the same transaction while holding FOR UPDATE on inbox_connections
		// so concurrent release/transfer changes rollback the ingest atomically.
		if err := checkPGAccountOwned(tx); err != nil {
			return err
		}
		for pair, name := range profileNames {
			uid, convID, ok := strings.Cut(pair, "\x00")
			if !ok || strings.TrimSpace(name) == "" {
				continue
			}
			profJSON, _ := json.Marshal(map[string]string{"name": name})
			bestEffortExec(ctx, tx, `SELECT public.inbox_update_profile($1::uuid, $2::uuid, $3, $4, $5::jsonb)`, connID, rev, uid, convID, string(profJSON))
		}
		return nil
	})
	return inserted, err
}

func (rt *daemonRuntime) loadInboxIdentity(ctx context.Context, r *http.Request, actor erpwire.Actor, threadID, identityID string) (inboxIdentityItem, error) {
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.RLock()
		defer s.mu.RUnlock()
		id, ok := s.identities[threadID][identityID]
		if !ok || id.OrgID != actor.OrgID() || !rt.memThreadVisible(s.threads[actor.OrgID()][threadID], actor, rt.inboxTeamView(actor)) {
			return inboxIdentityItem{}, erpwire.ErrNotFound
		}
		return inboxIdentityItem{ID: id.ID, ConnectionID: id.ConnectionID, UserID: id.UserID, ConversationID: id.ConversationID, DisplayName: id.DisplayName}, nil
	}
	var out inboxIdentityItem
	err := rt.withInboxAuthTx(ctx, r, actor, true, func(tx pgx.Tx) error {
		if err := rt.checkThreadVisiblePG(ctx, tx, actor, threadID); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
			SELECT id::text, connection_id::text, user_id, conversation_id, display_name
			FROM public.inbox_identities
			WHERE org_id = $1::uuid AND thread_id = $2::uuid AND id = $3::uuid`,
			actor.OrgID(), threadID, identityID).Scan(&out.ID, &out.ConnectionID, &out.UserID, &out.ConversationID, &out.DisplayName)
	})
	return out, err
}

func (rt *daemonRuntime) claimInboxSend(ctx context.Context, actor erpwire.Actor, threadID, identityID, rev, reqID, body string) (bool, string, error) {
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.Lock()
		defer s.mu.Unlock()
		id, ok := s.identities[threadID][identityID]
		if !ok {
			return false, "", errors.New("identity unavailable")
		}
		for _, m := range s.messages[identityID] {
			if m.RequestID != nil && *m.RequestID == reqID {
				return false, "", nil
			}
		}
		msgID := uuid.NewString()
		rid := reqID
		now := rt.now().UTC()
		s.messages[identityID] = append(s.messages[identityID], &memInboxMessage{
			ID: msgID, OrgID: actor.OrgID(), IdentityID: identityID, ConnectionID: id.ConnectionID,
			RequestID: &rid, Direction: "out", Kind: "text", Body: body, Delivery: "sending", HappenedAt: now, CreatedBy: actor.UserID(),
		})
		if th := s.threads[actor.OrgID()][threadID]; th != nil {
			th.UpdatedAt = now
		}
		return true, msgID, nil
	}
	var claimed bool
	var msgID string
	err := rt.withInboxWorkerTx(ctx, false, func(tx pgx.Tx) error {
		var raw json.RawMessage
		if qErr := tx.QueryRow(ctx, `SELECT public.inbox_claim_send($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5::uuid, $6::uuid, $7)`,
			actor.OrgID(), actor.UserID(), threadID, identityID, rev, reqID, body).Scan(&raw); qErr != nil {
			return qErr
		}
		var res struct {
			Claimed bool    `json:"claimed"`
			ID      *string `json:"id"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return err
		}
		claimed = res.Claimed
		if res.ID != nil {
			msgID = *res.ID
		}
		return nil
	})
	return claimed, msgID, err
}

func (rt *daemonRuntime) finishInboxSend(ctx context.Context, actor erpwire.Actor, reqID string, platformID *string) error {
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, list := range s.messages {
			for _, m := range list {
				if m.RequestID != nil && *m.RequestID == reqID && m.CreatedBy == actor.UserID() {
					if platformID == nil {
						m.Delivery = "unknown"
					} else {
						m.Delivery = "sent"
						m.PlatformID = platformID
					}
					return nil
				}
			}
		}
		return errors.New("send claim unavailable")
	}
	return rt.withInboxWorkerTx(ctx, false, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT public.inbox_finish_send($1::uuid, $2::uuid, $3::uuid, $4)`, actor.OrgID(), actor.UserID(), reqID, platformID)
		return err
	})
}

func (rt *daemonRuntime) execInboxCommand(ctx context.Context, r *http.Request, actor erpwire.Actor, cmd string, data map[string]any) error {
	if rt.appPool == nil {
		s := rt.memInbox
		s.mu.Lock()
		defer s.mu.Unlock()
		if tid, ok := data["thread_id"]; ok && !rt.memThreadVisible(s.threads[actor.OrgID()][fmt.Sprint(tid)], actor, rt.inboxTeamView(actor)) {
			return errors.New("thread unavailable")
		}
		switch cmd {
		case "update":
			th := s.threads[actor.OrgID()][fmt.Sprint(data["thread_id"])]
			th.Status = fmt.Sprint(data["status"])
			if to, ok := data["assigned_to"].(string); ok {
				th.AssignedTo = to
			}
			th.UpdatedAt = rt.now().UTC()
		case "note":
			tid := fmt.Sprint(data["thread_id"])
			if s.notes[actor.OrgID()] == nil {
				s.notes[actor.OrgID()] = make(map[string][]inboxNoteItem)
			}
			s.notes[actor.OrgID()][tid] = append([]inboxNoteItem{{
				ID:        uuid.NewString(),
				Body:      fmt.Sprint(data["body"]),
				CreatedAt: rt.now().UTC().Format(time.RFC3339),
			}}, s.notes[actor.OrgID()][tid]...)
		case "read":
			s.reads[fmt.Sprint(data["thread_id"])+":"+actor.UserID()] = rt.now().UTC()
		case "quick_reply":
			title := fmt.Sprint(data["title"])
			body := fmt.Sprint(data["body"])
			list := s.quickReplies[actor.OrgID()]
			updated := false
			for i := range list {
				if list[i].Title == title {
					list[i].Body = body
					updated = true
					break
				}
			}
			if !updated {
				list = append(list, inboxQuickReplyItem{ID: uuid.NewString(), Title: title, Body: body})
			}
			s.quickReplies[actor.OrgID()] = list
		}
		return nil
	}
	rawJSON, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return rt.withInboxAuthTx(ctx, r, actor, false, func(tx pgx.Tx) error {
		if tid, ok := data["thread_id"].(string); ok {
			if err := rt.checkThreadVisiblePG(ctx, tx, actor, tid); err != nil {
				return errors.New("thread unavailable")
			}
		}
		var pgErr *pgconn.PgError
		_, qErr := tx.Exec(ctx, `SELECT public.inbox_command($1::uuid, $2, $3::jsonb)`, actor.OrgID(), cmd, string(rawJSON))
		if errors.As(qErr, &pgErr) && pgErr.Message != "" {
			return errors.New(pgErr.Message)
		}
		return qErr
	})
}
