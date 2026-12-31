package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/cas"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/modules/workspace"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

func TestStorageCASStats_RBACIsolationAndDedupMetrics(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: dataDir})
	client := &http.Client{Timeout: 10 * time.Second}

	// 1. Unauthenticated -> 401; non-GET -> 405.
	stUnauth, _, rawUnauth := hospitalCall(t, ts, nil, http.MethodGet, "/api/v2/storage/cas-stats", nil)
	if stUnauth != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /api/v2/storage/cas-stats = %d (%s), want 401", stUnauth, rawUnauth)
	}
	ownerCookie := loginFixtureDaemon(t, ts, client)
	stMethod, _, rawMethod := hospitalCall(t, ts, ownerCookie, http.MethodPost, "/api/v2/storage/cas-stats", nil)
	if stMethod != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/v2/storage/cas-stats = %d (%s), want 405", stMethod, rawMethod)
	}

	// 2. Non-admin roles (Member, Accountant, Auditor) -> 403.
	hash, err := nativeauth.HashPasswordArgon2id("Cas-Role-Test-2026!")
	if err != nil {
		t.Fatal(err)
	}
	loginAs := func(email, orgID, orgName string, role erpwire.Role) *http.Cookie {
		t.Helper()
		uid := uuid.NewString()
		rt.memAuth.AddUser(nativeauth.UserRecord{
			ID: uid, Email: email, EncryptedPass: hash,
		}, fixtureMembership{
			UserID: uid, OrgID: orgID, OrgName: orgName, Role: role,
		}, nil, nil)
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
			"email": email, "password": "Cas-Role-Test-2026!",
		}, nil)
		c := findSessionCookie(res, kernel.DefaultCookieName)
		_ = res.Body.Close()
		if c == nil {
			t.Fatalf("login failed for %s", email)
		}
		return c
	}

	for _, tc := range []struct {
		email string
		role  erpwire.Role
	}{
		{"cas-member@siam.test", erpwire.Member},
		{"cas-accountant@siam.test", erpwire.Accountant},
	} {
		c := loginAs(tc.email, fixtureOrgID, fixtureOrgName, tc.role)
		code, _, raw := hospitalCall(t, ts, c, http.MethodGet, "/api/v2/storage/cas-stats", nil)
		if code != http.StatusForbidden {
			t.Fatalf("role %s GET /api/v2/storage/cas-stats = %d (%s), want 403", tc.role, code, raw)
		}
	}

	// 3. Empty org returns zeroed stats (200 OK, stored_files=0, dedup_ratio=1.0, driver=cas.DriverName())
	//    with ZERO side-effect directory creation on GET!
	adminCookie := loginAs("cas-admin@siam.test", fixtureOrgID, fixtureOrgName, erpwire.Admin)
	code, _, raw := hospitalCall(t, ts, adminCookie, http.MethodGet, "/api/v2/storage/cas-stats", nil)
	if code != http.StatusOK {
		t.Fatalf("admin empty GET /api/v2/storage/cas-stats = %d (%s), want 200", code, raw)
	}
	var empty casStatsResponse
	if err := json.Unmarshal([]byte(raw), &empty); err != nil {
		t.Fatalf("unmarshal empty stats: %v (raw=%s)", err, raw)
	}
	if empty.OrgID != fixtureOrgID || empty.Driver != cas.DriverName() || empty.Initialized || empty.StoredFiles != 0 || empty.DedupRatio != 1.0 {
		t.Fatalf("unexpected empty CAS stats: %+v", empty)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "cas")); !os.IsNotExist(err) {
		t.Fatalf("GET /api/v2/storage/cas-stats must NOT create cas dir on disk (err=%v)", err)
	}

	// 4. Upload knowledge + drive files into fixtureOrgID and a separate foreignOrgID,
	//    verify accurate dedup stats AND strict tenant isolation (ignoring ?org_id= query param!).
	foreignOrgID := uuid.NewString()
	foreignOwnerCookie := loginAs("cas-foreign-owner@other.test", foreignOrgID, "Other Corp", erpwire.Owner)

	kbPayload := bytes.Repeat([]byte("นโยบายการจัดซื้อและตรวจรับสินค้าประจำปี 2026\n"), 400)
	if _, _, _, err := rt.dataFactory.SaveKnowledgeUploadFor(fixtureOrgID, fixtureUserID, "policy", "procurement.txt", "", bytes.NewReader(kbPayload)); err != nil {
		t.Fatalf("SaveKnowledgeUploadFor fixture org failed: %v", err)
	}
	drivePayload := bytes.Repeat([]byte("obserp drive quarterly report clean text row\n"), 400)
	if _, err := workspace.StoreDriveVersionCAS(rt.casRoot, fixtureOrgID, uuid.NewString(), uuid.NewString(), bytes.NewReader(drivePayload), true); err != nil {
		t.Fatalf("StoreDriveVersionCAS fixture org failed: %v", err)
	}

	// Foreign org has 0 files; even passing ?org_id=<fixtureOrgID> MUST NOT leak fixtureOrgID's stats!
	fCode, _, fRaw := hospitalCall(t, ts, foreignOwnerCookie, http.MethodGet, "/api/v2/storage/cas-stats?org_id="+fixtureOrgID, nil)
	if fCode != http.StatusOK {
		t.Fatalf("foreign owner GET /api/v2/storage/cas-stats = %d (%s), want 200", fCode, fRaw)
	}
	var fStats casStatsResponse
	if err := json.Unmarshal([]byte(fRaw), &fStats); err != nil {
		t.Fatalf("unmarshal foreign stats: %v", err)
	}
	if fStats.OrgID != foreignOrgID || fStats.StoredFiles != 0 || fStats.Initialized {
		t.Fatalf("cross-tenant leak or wrong org scope via query param: %+v", fStats)
	}

	// Fixture org owner sees both stored files (KB + Drive) and positive dedup/compression ratio.
	oCode, _, oRaw := hospitalCall(t, ts, ownerCookie, http.MethodGet, "/api/v2/storage/cas-stats", nil)
	if oCode != http.StatusOK {
		t.Fatalf("owner GET /api/v2/storage/cas-stats = %d (%s), want 200", oCode, oRaw)
	}
	if strings.Contains(oRaw, dataDir) {
		t.Fatalf("response must never expose filesystem path %q: %s", dataDir, oRaw)
	}
	var oStats casStatsResponse
	if err := json.Unmarshal([]byte(oRaw), &oStats); err != nil {
		t.Fatalf("unmarshal owner stats: %v", err)
	}
	if oStats.OrgID != fixtureOrgID || !oStats.Initialized || oStats.StoredFiles != 2 || oStats.UniqueChunks < 2 || oStats.LogicalBytes <= 0 || oStats.StoredBytes <= 0 || oStats.DedupRatio <= 1.0 {
		t.Fatalf("unexpected populated CAS stats: %+v", oStats)
	}
}
