package erpcore

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestErpcoreASTEnforcesSingleVerifiedTxBoundary(t *testing.T) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	forbiddenPoolCalls := map[string]bool{
		"Begin": true, "BeginTx": true, "BeginFunc": true, "SendBatch": true,
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range file.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if path == "github.com/jackc/pgx/v5/pgxpool" && name != "store.go" && name != "schema.go" {
				t.Fatalf("%s must not import pgxpool directly; transactions must originate in Store", name)
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
					if forbiddenPoolCalls[sel.Sel.Name] && name != "store.go" {
						t.Fatalf("%s must not call .%s(); use Store", name, sel.Sel.Name)
					}
				}
			}
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				val, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				lower := strings.ToLower(val)
				for _, banned := range []string{"service_role", "bypassrls", "set local role postgres", "set local role boombignose"} {
					if strings.Contains(lower, banned) {
						t.Fatalf("%s contains forbidden privilege string %q", name, banned)
					}
				}
			}
			return true
		})
	}
}

func makeHS256Token(t *testing.T, secret []byte, header any, payload any) string {
	t.Helper()
	hb, err := json.Marshal(header)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	hEnc := base64.RawURLEncoding.EncodeToString(hb)
	pEnc := base64.RawURLEncoding.EncodeToString(pb)
	input := hEnc + "." + pEnc
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(input))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return input + "." + sig
}

func makeES256Token(t *testing.T, priv *ecdsa.PrivateKey, header any, payload any) string {
	t.Helper()
	hb, err := json.Marshal(header)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	hEnc := base64.RawURLEncoding.EncodeToString(hb)
	pEnc := base64.RawURLEncoding.EncodeToString(pb)
	input := hEnc + "." + pEnc
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestLocalJWTVerificationHS256AndES256(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	clock := func() time.Time { return now }
	secret := []byte("0123456789abcdef0123456789abcdef")
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := NewAuthenticator(AuthConfig{CookieName: "sb-test", JWTSecret: []byte("too-short")}); err == nil {
		t.Fatal("accepted <32 byte HS256 secret")
	}

	auth, err := NewAuthenticator(AuthConfig{
		CookieName:      "sb-test",
		Now:             clock,
		JWTSecret:       secret,
		ECDSAPublicKeys: map[string]*ecdsa.PublicKey{"k1": &priv.PublicKey},
	})
	if err != nil {
		t.Fatal(err)
	}

	const userID = "11111111-1111-4111-8111-111111111111"
	const sessID = "22222222-2222-4222-8222-222222222222"
	validPayload := map[string]any{
		"sub": userID, "session_id": sessID, "role": "authenticated",
		"email": "user@example.test", "aal": "aal2", "exp": now.Add(time.Hour).Unix(), "nbf": now.Unix(),
	}

	// Valid HS256 (0 HTTP calls)
	hs := makeHS256Token(t, secret, map[string]any{"alg": "HS256", "typ": "JWT"}, validPayload)
	id, err := auth.VerifyToken(context.Background(), hs)
	if err != nil || id.UserID != userID || id.SessionID != sessID || id.FactorStateKnown {
		t.Fatalf("HS256 verification failed: %+v (%v)", id, err)
	}

	// Valid ES256 with matching kid (0 HTTP calls)
	es := makeES256Token(t, priv, map[string]any{"alg": "ES256", "typ": "JWT", "kid": "k1"}, validPayload)
	id, err = auth.VerifyToken(context.Background(), es)
	if err != nil || id.UserID != userID || id.Assurance != erpwire.AAL2 {
		t.Fatalf("ES256 verification failed: %+v (%v)", id, err)
	}

	// Reject alg=none, wrong alg confusion, wrong kid, bad sig, expired exp, future nbf, non-authenticated role, invalid UUID
	badTokens := []struct {
		name  string
		token string
	}{
		{"alg-none", base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`)) + "." + strings.Split(hs, ".")[1] + ".sig"},
		{"tampered-hs", hs[:len(hs)-2] + "xx"},
		{"wrong-secret-hs", makeHS256Token(t, []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), map[string]any{"alg": "HS256"}, validPayload)},
		{"wrong-kid-es", makeES256Token(t, priv, map[string]any{"alg": "ES256", "kid": "other"}, validPayload)},
		{"expired", makeHS256Token(t, secret, map[string]any{"alg": "HS256"}, map[string]any{"sub": userID, "role": "authenticated", "aal": "aal2", "exp": now.Unix()})},
		{"future-nbf", makeHS256Token(t, secret, map[string]any{"alg": "HS256"}, map[string]any{"sub": userID, "role": "authenticated", "aal": "aal2", "exp": now.Add(time.Hour).Unix(), "nbf": now.Add(time.Minute).Unix()})},
		{"anon-role", makeHS256Token(t, secret, map[string]any{"alg": "HS256"}, map[string]any{"sub": userID, "role": "anon", "aal": "aal2", "exp": now.Add(time.Hour).Unix()})},
		{"bad-sub", makeHS256Token(t, secret, map[string]any{"alg": "HS256"}, map[string]any{"sub": "not-a-uuid", "role": "authenticated", "aal": "aal2", "exp": now.Add(time.Hour).Unix()})},
		{"bad-sid", makeHS256Token(t, secret, map[string]any{"alg": "HS256"}, map[string]any{"sub": userID, "session_id": "bad", "role": "authenticated", "aal": "aal2", "exp": now.Add(time.Hour).Unix()})},
	}
	for _, tc := range badTokens {
		if _, err := auth.VerifyToken(context.Background(), tc.token); !errors.Is(err, erpwire.ErrUnauthenticated) {
			t.Fatalf("%s was accepted or wrong error: %v", tc.name, err)
		}
	}

	// Block HS256 alg confusion when authenticator only holds ECDSA public keys.
	esOnly, err := NewAuthenticator(AuthConfig{
		CookieName:      "sb-test",
		Now:             clock,
		ECDSAPublicKeys: map[string]*ecdsa.PublicKey{"k1": &priv.PublicKey},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := esOnly.VerifyToken(context.Background(), hs); !errors.Is(err, erpwire.ErrUnauthenticated) {
		t.Fatalf("HS256 accepted without HS256 secret: %v", err)
	}
}

type fakeSessionRow struct {
	sessionValid    bool
	userID          string
	sessionID       string
	email           string
	assurance       string
	hasVerifiedTOTP bool
	orgID           string
	orgName         string
	role            string
	permissions     []string
	grants          []erpwire.RoleGrant
	operatingSite   string
	accessErr       error
}

type fakeLocalTx struct {
	pgx.Tx
	committed  int
	rolledBack int
	execs      []string
	queries    []string
	row        fakeSessionRow
}

type fakeLocalRow struct{ r fakeSessionRow }

func (row fakeLocalRow) Scan(dest ...any) error {
	str := func(v string) *string {
		if v == "" {
			return nil
		}
		return &v
	}
	*dest[0].(*bool) = row.r.sessionValid
	*dest[1].(**string) = str(row.r.userID)
	*dest[2].(**string) = str(row.r.sessionID)
	*dest[3].(**string) = str(row.r.email)
	*dest[4].(**string) = str(row.r.assurance)
	*dest[5].(*bool) = row.r.hasVerifiedTOTP
	*dest[6].(**string) = str(row.r.orgID)
	*dest[7].(**string) = str(row.r.orgName)
	*dest[8].(**string) = str(row.r.role)
	*dest[9].(*[]string) = row.r.permissions
	*dest[10].(**string) = nil
	*dest[11].(**string) = nil
	*dest[12].(**string) = nil
	*dest[13].(**string) = nil
	if len(dest) == 16 {
		if row.r.accessErr != nil {
			return row.r.accessErr
		}
		*dest[14].(*[]erpwire.RoleGrant) = append([]erpwire.RoleGrant{}, row.r.grants...)
		*dest[15].(*string) = row.r.operatingSite
	}
	return nil
}

func (f *fakeLocalTx) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	f.execs = append(f.execs, sql)
	return pgconn.CommandTag{}, nil
}

func (f *fakeLocalTx) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	f.queries = append(f.queries, sql)
	return fakeLocalRow{r: f.row}
}

func (f *fakeLocalTx) Commit(context.Context) error {
	f.committed++
	return nil
}

func (f *fakeLocalTx) Rollback(context.Context) error {
	f.rolledBack++
	return nil
}

type fakePoolStarter struct {
	begins int
	modes  []pgx.TxOptions
	nextTx func(pgx.TxOptions) *fakeLocalTx
}

func (p *fakePoolStarter) BeginTx(_ context.Context, opts pgx.TxOptions) (pgx.Tx, error) {
	p.begins++
	p.modes = append(p.modes, opts)
	return p.nextTx(opts), nil
}

func TestStoreLocalModeEnforcesSessionContextInSingleTx(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	secret := []byte("0123456789abcdef0123456789abcdef")
	auth, err := NewAuthenticator(AuthConfig{
		CookieName: "sb-test",
		Now:        func() time.Time { return now },
		JWTSecret:  secret,
	})
	if err != nil {
		t.Fatal(err)
	}
	const userID = "11111111-1111-4111-8111-111111111111"
	const orgID = "22222222-2222-4222-8222-222222222222"
	const sessID = "33333333-3333-4333-8333-333333333333"
	token := makeHS256Token(t, secret, map[string]any{"alg": "HS256"}, map[string]any{
		"sub": userID, "session_id": sessID, "role": "authenticated", "aal": "aal2", "exp": now.Add(time.Hour).Unix(),
	})

	row := fakeSessionRow{
		sessionValid: true, userID: userID, sessionID: sessID, email: "owner@example.test",
		assurance: "allowed", hasVerifiedTOTP: true, orgID: orgID, orgName: "ObsERP",
		role: "owner", permissions: []string{"finance:access"},
		grants: []erpwire.RoleGrant{{RoleKey: "grp_cfo", Permissions: []string{"finance:access"}, SiteCodes: []string{"B"}}},
	}
	var lastTx *fakeLocalTx
	pool := &fakePoolStarter{nextTx: func(pgx.TxOptions) *fakeLocalTx {
		lastTx = &fakeLocalTx{row: row}
		return lastTx
	}}
	store := &Store{pool: pool, auth: auth, schema: publicSchema{tables: map[string]*tableSchema{}}}

	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:3100/test", nil)
	req.Header.Set("Authorization", "Bearer "+token)

	ctx, actor, err := store.Actor(req)
	if err != nil {
		t.Fatalf("Actor failed: %v", err)
	}
	if pool.begins != 1 || pool.modes[0].AccessMode != pgx.ReadOnly || lastTx.committed != 1 {
		t.Fatalf("expected 1 read-only committed tx, got begins=%d committed=%d", pool.begins, lastTx.committed)
	}
	if !slices.Contains(lastTx.execs, "set local role authenticated") || len(lastTx.queries) != 1 || !strings.Contains(lastTx.queries[0], "public.session_context") {
		t.Fatalf("missing role binding or session_context query: execs=%v queries=%v", lastTx.execs, lastTx.queries)
	}
	if err := actor.AuthorizeScope("finance", "access", "B", "", now); err != nil || !strings.Contains(lastTx.queries[0], "public.staff_role_bindings") {
		t.Fatalf("missing authenticated scope lookup: %v", err)
	}

	// Write must execute inside ONE single transaction (no second Actor roundtrip).
	if err := store.Write(ctx, actor, func(erpwire.WriteTx) error { return nil }); err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	if pool.begins != 2 || pool.modes[1].AccessMode != pgx.ReadWrite || lastTx.committed != 1 {
		t.Fatalf("expected 1 read-write tx per Write, got begins=%d mode=%v committed=%d", pool.begins, pool.modes, lastTx.committed)
	}
	row.accessErr = errors.New("scope query unavailable")
	if _, denied, err := store.Actor(req); err == nil || denied.UserID() != "" || lastTx.rolledBack != 1 || lastTx.committed != 0 {
		t.Fatal("scope error retained request authority")
	}
	row.accessErr = nil
	row.grants[0].SiteCodes = []string{"OTHER"}
	if err := store.Write(ctx, actor, func(erpwire.WriteTx) error { t.Fatal("stale scope reached write"); return nil }); !errors.Is(err, erpwire.ErrIdentityChanged) {
		t.Fatalf("changed scope: %v", err)
	}
	row.grants[0].SiteCodes = []string{"B"}
	row.grants = append(row.grants, erpwire.RoleGrant{RoleKey: "internal_audit"})
	auditCtx, auditor, err := store.Actor(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Write(auditCtx, auditor, func(erpwire.WriteTx) error { t.Fatal("auditor reached write"); return nil }); !errors.Is(err, erpwire.ErrForbidden) {
		t.Fatalf("auditor write: %v", err)
	}
	row.grants = row.grants[:1]

	// The saved operating site is read beside the grants and narrows the bound grant to it; a switch before commit
	// changes identity. grp_cfo still reads finance at every branch, bound or not (owner 2026-12-10, site_scope_keys).
	row.grants[0].SiteCodes, row.operatingSite = []string{"B", "C"}, "C"
	siteCtx, sited, err := store.Actor(req)
	if err != nil || sited.SiteSelection().Site != "C" || !slices.Equal(sited.Access().AllowedSites, []string{"C"}) ||
		sited.AuthorizeScope("finance", "access", "B", "", now) != nil {
		t.Fatalf("saved site not applied: %v %+v", err, sited.SiteSelection())
	}
	row.operatingSite = "B"
	if err := store.Write(siteCtx, sited, func(erpwire.WriteTx) error { t.Fatal("switched site reached write"); return nil }); !errors.Is(err, erpwire.ErrIdentityChanged) {
		t.Fatalf("switched site: %v", err)
	}
	row.grants[0].SiteCodes, row.operatingSite = []string{"B"}, ""

	// Revoked/banned session fails immediately inside the tx
	row.sessionValid = false
	if err := store.Read(ctx, actor, func(erpwire.ReadTx) error { t.Fatal("revoked session reached callback"); return nil }); !errors.Is(err, erpwire.ErrUnauthenticated) {
		t.Fatalf("expected ErrUnauthenticated for revoked session, got %v", err)
	}

	// MFA step-up required fails closed
	row.sessionValid, row.assurance = true, "step-up"
	if err := store.Read(ctx, actor, func(erpwire.ReadTx) error { t.Fatal("step-up session reached callback"); return nil }); !errors.Is(err, erpwire.ErrStepUpRequired) {
		t.Fatalf("expected ErrStepUpRequired, got %v", err)
	}

	// Unavailable assurance fails closed
	row.assurance = "unavailable"
	if _, _, err := store.Actor(req); !errors.Is(err, erpwire.ErrAuthUnavailable) {
		t.Fatalf("expected ErrAuthUnavailable, got %v", err)
	}

	// Deactivated membership fails with ErrNoWorkspace on Actor and ErrIdentityChanged inside Read
	row.assurance, row.orgID = "allowed", ""
	if _, _, err := store.Actor(req); !errors.Is(err, ErrNoWorkspace) {
		t.Fatalf("expected ErrNoWorkspace, got %v", err)
	}
	if err := store.Read(ctx, actor, func(erpwire.ReadTx) error { t.Fatal("deactivated membership reached callback"); return nil }); !errors.Is(err, erpwire.ErrIdentityChanged) {
		t.Fatalf("expected ErrIdentityChanged on deactivated workspace, got %v", err)
	}

	// Role drift between Actor binding and transaction snapshot fails with ErrIdentityChanged and rolls back tx
	row.orgID, row.role = orgID, "member"
	if err := store.Write(ctx, actor, func(erpwire.WriteTx) error { t.Fatal("drifted role reached callback"); return nil }); !errors.Is(err, erpwire.ErrIdentityChanged) || lastTx.rolledBack != 1 {
		t.Fatalf("expected ErrIdentityChanged + rollback, got err=%v rolledBack=%d", err, lastTx.rolledBack)
	}
	_ = filepath.Base
}
