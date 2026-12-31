package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// TestOwnerGrantsSavePG saves and reloads through obserpd as each role the owner's answers of 2026-12-12 name
// (item 270): buyer adds a vendor with a tax id, and hr is refused a department that the owner still adds.
// The invoice rule is proven in db/tests/role_grants_vs_policies.sql only: the app's invoice save looks up or creates
// the client by name as the user, and the finance roles hold no clients grant (open with the owner, 2026-12-12).
func TestOwnerGrantsSavePG(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/owner_grants.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, string(seed)); err != nil {
		t.Fatal(err)
	}
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(64)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email like 'g2o%@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(rt.server)
	defer server.Close()
	names := map[int]string{10: "owner", 11: "buyer", 13: "hr"}
	cookies := map[int]*http.Cookie{}
	for n := range names {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": fmt.Sprintf("g2o%d@synthetic.invalid", n), "password": password}, nil)
		readAllClose(t, res)
		if cookies[n] = findSessionCookie(res, rt.vault.Name()); res.StatusCode != 200 || cookies[n] == nil {
			t.Fatalf("login %s returned %d", names[n], res.StatusCode)
		}
	}
	call := func(user int, method, path string, body any) (int, string) {
		t.Helper()
		res := doSameOriginReq(t, server.Client(), method, server.URL, path, body, cookies[user])
		return res.StatusCode, string(readAllClose(t, res))
	}
	saveAndReload := func(user int, path string, body any, want string) {
		t.Helper()
		if code, out := call(user, "POST", path, body); code/100 != 2 {
			t.Fatalf("%s POST %s = %d: %.400s", names[user], path, code, out)
		}
		if code, out := call(user, "GET", path, nil); code != 200 || !strings.Contains(out, want) {
			t.Fatalf("%s GET %s = %d, want %q: %.400s", names[user], path, code, want, out)
		}
	}
	dbValue := func(query string) string {
		t.Helper()
		var got string
		if err := db.QueryRow(ctx, query).Scan(&got); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return got
	}

	saveAndReload(11, "/api/v2/finance/vendors", map[string]any{"name": "G2 vendor", "tax_id": "0105536000313", "payment_terms_days": 45}, "G2 vendor")
	if got := dbValue(`select tax_id || ' / ' || payment_terms_days from public.vendors where name = 'G2 vendor'`); got != "xxxxxxxxxx313 / 45" {
		t.Errorf("buyer's vendor stored %q, want the masked tax id and 45 days", got)
	}

	if code, out := call(13, "POST", "/api/v2/ops/org-chart", map[string]string{"name": "G2 ward hr"}); code != http.StatusForbidden {
		t.Errorf("hr POST org-chart = %d, want 403: %.400s", code, out)
	}
	if got := dbValue(`select count(*)::text from public.org_departments where name = 'G2 ward hr'`); got != "0" {
		t.Errorf("hr saved %s department rows, want 0", got)
	}
	saveAndReload(10, "/api/v2/ops/org-chart", map[string]string{"name": "G2 ward"}, "G2 ward")
}
