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
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var testRSAKey = sync.OnceValue(func() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return key
})

// fakeGoogle serves the OAuth token endpoint and the Directory users.list API.
type fakeGoogle struct {
	t   *testing.T
	srv *httptest.Server

	tokenCalls   atomic.Int32
	listCalls    atomic.Int32
	nonGET       atomic.Int32
	listStatus   atomic.Int32 // non-zero forces this HTTP status on users.list
	failArchived atomic.Bool  // users.list answers 400 for the archived query only
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	t.Helper()
	g := &fakeGoogle{t: t}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", g.handleToken)
	mux.HandleFunc("/admin/directory/v1/users", g.handleUsers)
	g.srv = httptest.NewTLSServer(mux)
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGoogle) handleToken(w http.ResponseWriter, r *http.Request) {
	g.tokenCalls.Add(1)
	_ = r.ParseForm()
	parts := strings.Split(r.PostForm.Get("assertion"), ".")
	if r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || len(parts) != 3 {
		http.Error(w, "bad grant", http.StatusBadRequest)
		return
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if rsa.VerifyPKCS1v15(&testRSAKey().PublicKey, crypto.SHA256, digest[:], sig) != nil {
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}
	var claims struct {
		Iss, Sub, Scope, Aud string
		Iat, Exp             int64
	}
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
	_ = json.Unmarshal(payload, &claims)
	if claims.Iss != "erp-directory@hospital-erp.iam.gserviceaccount.com" || claims.Sub != "it-admin@hospital.example" ||
		claims.Scope != directoryScope || claims.Aud != g.srv.URL+"/token" || claims.Exp-claims.Iat != 3600 {
		g.t.Errorf("unexpected assertion claims: %+v", claims)
		http.Error(w, "bad claims", http.StatusUnauthorized)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-1", "expires_in": 3600, "token_type": "Bearer"})
}

func (g *fakeGoogle) handleUsers(w http.ResponseWriter, r *http.Request) {
	g.listCalls.Add(1)
	if r.Method != http.MethodGet {
		g.nonGET.Add(1)
	}
	if status := g.listStatus.Load(); status != 0 {
		http.Error(w, "forced", int(status))
		return
	}
	q := r.URL.Query()
	if g.failArchived.Load() && q.Get("query") == "isArchived=true" {
		http.Error(w, "invalid query", http.StatusBadRequest)
		return
	}
	if r.Header.Get("Authorization") != "Bearer tok-1" || q.Get("domain") != "hospital.example" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	type user struct {
		ID           string `json:"id"`
		PrimaryEmail string `json:"primaryEmail"`
	}
	var users []user
	next := ""
	switch {
	case q.Get("query") == "isSuspended=true" && q.Get("pageToken") == "":
		users, next = []user{{"1001", "nurse.a@hospital.example"}}, "page-2"
	case q.Get("query") == "isSuspended=true" && q.Get("pageToken") == "page-2":
		users = []user{{"1002", "clerk.b@hospital.example"}}
	case q.Get("query") == "isArchived=true":
		users = []user{{"1003", "retired.c@hospital.example"}}
	case q.Get("showDeleted") == "true":
		users = []user{{"1004", "left.d@hospital.example"}, {"1002", "clerk.b@hospital.example"}}
	default:
		http.Error(w, "unexpected query", http.StatusBadRequest)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"users": users, "nextPageToken": next})
}

func (g *fakeGoogle) client(t *testing.T) *DirectoryClient {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(testRSAKey())
	if err != nil {
		t.Fatal(err)
	}
	keyFile, _ := json.Marshal(map[string]string{
		"type":         "service_account",
		"client_email": "erp-directory@hospital-erp.iam.gserviceaccount.com",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"token_uri":    g.srv.URL + "/token",
	})
	account, err := ParseServiceAccountJSON(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewDirectoryClient(DirectoryConfig{
		Domain:       "hospital.example",
		AdminSubject: "it-admin@hospital.example",
		Account:      account,
		BaseURL:      g.srv.URL,
		HTTPClient:   g.srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestGWorkspaceDirectoryClientListsOffboardedUsersReadOnly(t *testing.T) {
	g := newFakeGoogle(t)
	client := g.client(t)

	users, err := client.ListOffboarded(context.Background())
	if err != nil {
		t.Fatalf("ListOffboarded failed: %v", err)
	}
	want := []OffboardedUser{
		{"1001", "nurse.a@hospital.example", "suspended"},
		{"1002", "clerk.b@hospital.example", "deleted"}, // suspended, then deleted: the later state wins
		{"1003", "retired.c@hospital.example", "archived"},
		{"1004", "left.d@hospital.example", "deleted"},
	}
	if len(users) != len(want) {
		t.Fatalf("users = %+v, want %+v", users, want)
	}
	for i := range want {
		if users[i] != want[i] {
			t.Errorf("users[%d] = %+v, want %+v", i, users[i], want[i])
		}
	}

	if _, err := client.ListOffboarded(context.Background()); err != nil {
		t.Fatal(err)
	}
	if g.tokenCalls.Load() != 1 {
		t.Errorf("token endpoint called %d times, want 1 (cached)", g.tokenCalls.Load())
	}
	if g.nonGET.Load() != 0 {
		t.Error("directory client issued a non-GET request")
	}

	// A refused listing is an error, never an empty "nobody is offboarded" answer,
	// and the token is dropped so a revoked one is not replayed.
	g.listStatus.Store(http.StatusForbidden)
	if users, err := client.ListOffboarded(context.Background()); err == nil || users != nil {
		t.Fatalf("forbidden listing = (%v, %v), want error", users, err)
	}
	g.listStatus.Store(0)
	if _, err := client.ListOffboarded(context.Background()); err != nil || g.tokenCalls.Load() != 2 {
		t.Fatalf("after a failure: err=%v tokenCalls=%d, want a fresh token", err, g.tokenCalls.Load())
	}
}

func TestGWorkspaceDirectoryClientRefusesInsecureConfig(t *testing.T) {
	account := ServiceAccount{ClientEmail: "sa@x.iam.gserviceaccount.com", PrivateKey: testRSAKey(), TokenURL: "https://oauth2.googleapis.com/token"}
	for name, cfg := range map[string]DirectoryConfig{
		"plain http API":   {Domain: "hospital.example", Account: account, BaseURL: "http://admin.googleapis.com"},
		"plain http token": {Domain: "hospital.example", Account: ServiceAccount{ClientEmail: account.ClientEmail, PrivateKey: account.PrivateKey, TokenURL: "http://oauth2.googleapis.com/token"}},
		"missing domain":   {Account: account},
		"missing key":      {Domain: "hospital.example", Account: ServiceAccount{ClientEmail: account.ClientEmail, TokenURL: account.TokenURL}},
	} {
		if _, err := NewDirectoryClient(cfg); err == nil {
			t.Errorf("%s: NewDirectoryClient accepted the config", name)
		}
	}
	for name, raw := range map[string]string{
		"user credential": `{"type":"authorized_user","client_email":"a@b"}`,
		"no PEM":          `{"type":"service_account","client_email":"a@b","private_key":"nope"}`,
		"not JSON":        `nope`,
	} {
		if _, err := ParseServiceAccountJSON([]byte(raw)); err == nil {
			t.Errorf("%s: ParseServiceAccountJSON accepted the file", name)
		}
	}
}

// memRevoker is an in-memory account store keyed by Google user ID.
type memRevoker struct {
	mu       sync.Mutex
	accounts map[string]*memAccount
	failFor  string
	calls    int
}

type memAccount struct {
	localID  string
	disabled bool
	sessions int
}

func (m *memRevoker) DisableGoogleUser(_ context.Context, googleUserID string, _ time.Time) (RevokeResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	if googleUserID == m.failFor {
		return RevokeResult{}, errors.New("database unavailable")
	}
	acct := m.accounts[googleUserID]
	if acct == nil {
		return RevokeResult{}, nil
	}
	res := RevokeResult{LocalUserID: acct.localID, Disabled: !acct.disabled, SessionsRevoked: acct.sessions}
	acct.disabled, acct.sessions = true, 0
	return res, nil
}

type staticLister struct {
	users []OffboardedUser
	err   error
	calls atomic.Int32
}

func (l *staticLister) ListOffboarded(context.Context) ([]OffboardedUser, error) {
	l.calls.Add(1)
	return l.users, l.err
}

func TestGWorkspaceSyncerRevokesSuspendedUserSessionsAndAudits(t *testing.T) {
	g := newFakeGoogle(t)
	revoker := &memRevoker{accounts: map[string]*memAccount{
		"1001": {localID: "local-nurse", sessions: 2},
		"1004": {localID: "local-left", sessions: 0},
	}}
	log, _ := OpenAuditLog("")
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	syncer := &Syncer{Lister: g.client(t), Revoker: revoker, Audit: log, Now: func() time.Time { return now }}

	if err := syncer.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce failed: %v", err)
	}
	if acct := revoker.accounts["1001"]; !acct.disabled || acct.sessions != 0 {
		t.Fatalf("suspended user still has access: %+v", acct)
	}
	st := syncer.Status()
	if st.Offboarded != 4 || st.Unlinked != 2 || st.AccountsDisabled != 2 || st.SessionsRevoked != 2 ||
		!st.LastSuccessAt.Equal(now) || st.LastError != "" {
		t.Fatalf("status = %+v", st)
	}
	events := log.Recent()
	if len(events) != 2 {
		t.Fatalf("audit events = %+v, want 2", events)
	}
	ev := events[0]
	if ev.Source != "auth" || ev.Event != "google_offboarded" || ev.Outcome != "success" || ev.TargetType != "user" ||
		ev.TargetID != "local-nurse" || ev.Meta["reason"] != "suspended" || ev.Meta["google_user_id"] != "1001" ||
		ev.Meta["sessions_revoked"] != "2" || !ev.At.Equal(now) {
		t.Fatalf("audit event = %+v", ev)
	}
	for _, e := range events {
		if raw, _ := json.Marshal(e); strings.Contains(string(raw), "@") {
			t.Fatalf("audit event carries an email address: %s", raw)
		}
	}

	// A second pass changes nothing and writes nothing.
	if err := syncer.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(log.Recent()) != 2 || syncer.Status().AccountsDisabled != 2 {
		t.Fatalf("second pass was not idempotent: %d events, %+v", len(log.Recent()), syncer.Status())
	}

	// A session opened after the first pass (stolen cookie, cached token) is cut on the next one.
	revoker.accounts["1001"].sessions = 1
	if err := syncer.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := log.Recent(); len(got) != 3 || got[2].Meta["sessions_revoked"] != "1" || syncer.Status().SessionsRevoked != 3 {
		t.Fatalf("late session not revoked: %+v", got)
	}
}

func TestGWorkspaceSyncerKeepsGoingWhenOneAccountFails(t *testing.T) {
	lister := &staticLister{users: []OffboardedUser{
		{"2001", "a@hospital.example", "suspended"},
		{"2002", "b@hospital.example", "deleted"},
	}}
	revoker := &memRevoker{
		accounts: map[string]*memAccount{"2001": {localID: "local-a", sessions: 1}, "2002": {localID: "local-b", sessions: 3}},
		failFor:  "2001",
	}
	log, _ := OpenAuditLog("")
	syncer := &Syncer{Lister: lister, Revoker: revoker, Audit: log}

	err := syncer.RunOnce(context.Background())
	if err == nil || !strings.Contains(err.Error(), "2001") {
		t.Fatalf("RunOnce error = %v, want failure for 2001", err)
	}
	if !revoker.accounts["2002"].disabled {
		t.Fatal("a failure on one account stopped offboarding of the next")
	}
	events := log.Recent()
	if len(events) != 2 || events[0].Outcome != "failure" || events[1].Outcome != "success" || events[1].TargetID != "local-b" {
		t.Fatalf("audit events = %+v", events)
	}
	if st := syncer.Status(); st.LastError != "offboarding_incomplete" || !st.LastSuccessAt.IsZero() {
		t.Fatalf("status = %+v", st)
	}
}

// One refused listing must not shield the users the other listings confirmed.
func TestGWorkspaceSyncerActsOnPartialDirectoryListing(t *testing.T) {
	g := newFakeGoogle(t)
	g.failArchived.Store(true)
	client := g.client(t)

	users, err := client.ListOffboarded(context.Background())
	if err == nil || !strings.Contains(err.Error(), "archived") || len(users) != 3 {
		t.Fatalf("ListOffboarded = (%+v, %v), want 3 users and an archived-listing error", users, err)
	}

	revoker := &memRevoker{accounts: map[string]*memAccount{"1001": {localID: "local-nurse", sessions: 1}}}
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	syncer := &Syncer{Lister: client, Revoker: revoker, Now: func() time.Time { return now }}
	if err := syncer.RunOnce(context.Background()); err == nil {
		t.Fatal("RunOnce hid the failed listing")
	}
	if acct := revoker.accounts["1001"]; !acct.disabled || acct.sessions != 0 {
		t.Fatalf("suspended user kept access because another listing failed: %+v", acct)
	}
	if st := syncer.Status(); st.LastError != "directory_list_failed" || !st.LastSuccessAt.IsZero() || st.AccountsDisabled != 1 {
		t.Fatalf("status = %+v", st)
	}
}

type flakySink struct {
	mu     sync.Mutex
	fail   bool
	events []AuditEvent
}

func (f *flakySink) RecordSecurityEvent(_ context.Context, ev AuditEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errors.New("disk full")
	}
	f.events = append(f.events, ev)
	return nil
}

// An offboarding whose audit write failed is skipped as "already done" on
// later passes, so the event must be retried or it would never be recorded.
func TestGWorkspaceSyncerRetriesAuditAfterSinkFailure(t *testing.T) {
	lister := &staticLister{users: []OffboardedUser{{"4001", "a@hospital.example", "suspended"}}}
	revoker := &memRevoker{accounts: map[string]*memAccount{"4001": {localID: "local-a", sessions: 2}}}
	sink := &flakySink{fail: true}
	syncer := &Syncer{Lister: lister, Revoker: revoker, Audit: sink}

	if err := syncer.RunOnce(context.Background()); err == nil {
		t.Fatal("RunOnce hid the audit failure")
	}
	if !revoker.accounts["4001"].disabled || len(sink.events) != 0 || syncer.Status().LastError != "offboarding_incomplete" {
		t.Fatalf("after failed audit: account=%+v events=%d status=%+v", revoker.accounts["4001"], len(sink.events), syncer.Status())
	}
	if err := syncer.RunOnce(context.Background()); err == nil { // sink still down: still pending
		t.Fatal("RunOnce reported success while the offboarding is unaudited")
	}

	sink.fail = false
	if err := syncer.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce failed after the sink recovered: %v", err)
	}
	if len(sink.events) != 1 || sink.events[0].TargetID != "local-a" || sink.events[0].Meta["sessions_revoked"] != "2" {
		t.Fatalf("audit events after recovery = %+v, want the one offboarding", sink.events)
	}
	if err := syncer.RunOnce(context.Background()); err != nil || len(sink.events) != 1 {
		t.Fatalf("later pass: err=%v events=%d, want no duplicates", err, len(sink.events))
	}
}

func TestGWorkspaceSyncerDoesNothingWhenDirectoryIsUnreachable(t *testing.T) {
	lister := &staticLister{err: errors.New("dial tcp: no route to host")}
	revoker := &memRevoker{}
	syncer := &Syncer{Lister: lister, Revoker: revoker}

	if err := syncer.RunOnce(context.Background()); err == nil {
		t.Fatal("RunOnce swallowed a directory failure")
	}
	if st := syncer.Status(); st.LastError != "directory_list_failed" || revoker.calls != 0 {
		t.Fatalf("status = %+v, revoker calls = %d", st, revoker.calls)
	}
}

func TestGWorkspaceSyncerRunPollsUntilCancelled(t *testing.T) {
	lister := &staticLister{users: []OffboardedUser{{"3001", "a@hospital.example", "suspended"}}}
	revoker := &memRevoker{accounts: map[string]*memAccount{"3001": {localID: "local-a", sessions: 1}}}
	syncer := &Syncer{Lister: lister, Revoker: revoker}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		syncer.Run(ctx, 2*time.Millisecond, func(err error) { t.Errorf("unexpected sync error: %v", err) })
		close(done)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for lister.calls.Load() < 3 && time.Now().Before(deadline) {
		_ = syncer.Status() // concurrent reader for the race detector
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
	if lister.calls.Load() < 3 || syncer.Status().AccountsDisabled != 1 {
		t.Fatalf("polls = %d, status = %+v", lister.calls.Load(), syncer.Status())
	}
}
