package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// Employee sweep 2026-12-06: a staff login (default member role plus dept_requester) saw company revenue, cash,
// receivables and invoices. On migrated PostgreSQL the finance overview, the invoice list, quote-to-invoice
// conversion, reports and HR administration (the employee list, recording leave for anyone) now refuse staff and
// plain members, the session they get carries no finance, reports or hr permission (so the route map closes those
// pages), the owner and an accountant keep finance, and staff still file their own leave through self-service.
func TestStaffFinanceDeniedNative(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/staff_finance.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, string(seed)); err != nil {
		t.Fatal(err)
	}
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email like 'stafffin%@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(61)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := httptest.NewServer(rt.server)
	defer server.Close()

	id := func(n int) string { return fmt.Sprintf("c0610000-0000-4000-8000-%012d", n) }
	cookies := map[string]*http.Cookie{}
	for who, n := range map[string]int{"owner": 10, "accountant": 11, "staff": 12, "member": 13} {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": fmt.Sprintf("stafffin%d@synthetic.invalid", n), "password": password}, nil)
		readAllClose(t, res)
		if cookies[who] = findSessionCookie(res, rt.vault.Name()); res.StatusCode != 200 || cookies[who] == nil {
			t.Fatalf("login %s returned %d", who, res.StatusCode)
		}
	}
	call := func(who, method, path, body string) (int, []byte) {
		t.Helper()
		r, err := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.AddCookie(cookies[who])
		r.AddCookie(&http.Cookie{Name: "active_org", Value: id(1)})
		r.Header.Set("Origin", server.URL)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("Content-Type", "application/json")
		res, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, readAllClose(t, res)
	}

	for _, path := range []string{"/api/v2/finance/overview", "/api/v2/finance/invoices"} {
		for who, want := range map[string]int{"owner": 200, "accountant": 200, "staff": 403, "member": 403} {
			if got, body := call(who, "GET", path, ""); got != want {
				t.Fatalf("%s GET %s = %d, want %d: %s", who, path, got, want, body)
			}
		}
	}
	for _, path := range []string{"/api/v2/finance/reports", "/api/v2/ops/hr"} {
		for _, who := range []string{"staff", "member"} {
			if got, _ := call(who, "GET", path, ""); got != 403 {
				t.Fatalf("%s GET %s = %d, want 403", who, path, got)
			}
		}
	}
	// Staff keep leave self-service through the leave module; recording leave for anyone stays with HR. The base
	// member role files its own leave too (owner 2026-12-07, 20261231098820): this member has no employee record,
	// so it passes the role gate and stops at 422 employee_record_not_linked.
	leave := fmt.Sprintf(`{"kind":"leave","date":%q,"days":1}`, time.Now().In(time.FixedZone("ICT", 7*3600)).Format("2006-01-02"))
	for who, want := range map[string]int{"staff": 200, "member": 422} {
		if got, body := call(who, "POST", "/api/v2/erp/ess/requests", leave); got != want {
			t.Fatalf("%s filing their own leave = %d, want %d: %s", who, got, want, body)
		}
	}
	for _, who := range []string{"staff", "member"} {
		if got, _ := call(who, "POST", "/api/v2/erp/hr/leave", `{}`); got != 403 {
			t.Fatalf("%s recording leave for anyone = %d, want 403", who, got)
		}
	}
	// Quote to invoice: the role gate runs before the body is read, so an incomplete request is 400 for a finance
	// creator and 403 for everyone else.
	incomplete := `{"source_type":"quote","source_id":"","target":"invoice"}`
	for who, want := range map[string]int{"owner": 400, "accountant": 400, "staff": 403, "member": 403} {
		if got, body := call(who, "POST", "/api/v2/erp/conversions", incomplete); got != want {
			t.Fatalf("%s converting a quote into an invoice = %d, want %d: %s", who, got, want, body)
		}
	}

	// The route map reads these permissions: /finance, /withholding, /close, /reports and /hr stay closed.
	for who, wantFinance := range map[string]bool{"owner": true, "accountant": true, "staff": false, "member": false} {
		_, raw := call(who, "GET", "/api/auth/session", "")
		var session struct{ Permissions []string }
		if err := json.Unmarshal(raw, &session); err != nil {
			t.Fatal(err)
		}
		var company []string
		for _, p := range session.Permissions {
			if module, _, _ := strings.Cut(p, ":"); module == "finance" || module == "reports" || module == "hr" {
				company = append(company, p)
			}
		}
		if hasFinance := strings.Contains(" "+strings.Join(company, " ")+" ", " finance:access "); hasFinance != wantFinance || (!wantFinance && len(company) > 0) {
			t.Fatalf("%s session permissions %v, want finance %t", who, company, wantFinance)
		}
	}
}
