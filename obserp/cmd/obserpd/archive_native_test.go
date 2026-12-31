package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// Archiving vendors, products and expense claims on migrated PostgreSQL: the owner or a role holding
// module:delete archives, the row leaves the default list (?archived=1 lists it alone), the audit log gets
// one entry per archive, and roles without the right (or, for products, without owner or admin) are refused.
func TestArchiveRecordsNative(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/archive_records.sql")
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
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email like 'archive%@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(60)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := httptest.NewServer(rt.server)
	defer server.Close()

	id := func(n int) string { return fmt.Sprintf("c0600000-0000-4000-8000-%012d", n) }
	users := map[string]int{"owner": 10, "hr": 11, "buyer": 12, "remover": 13, "accountant": 14}
	cookies := map[string]*http.Cookie{}
	for who, n := range users {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": fmt.Sprintf("archive%d@synthetic.invalid", n), "password": password}, nil)
		readAllClose(t, res)
		if cookies[who] = findSessionCookie(res, rt.vault.Name()); res.StatusCode != 200 || cookies[who] == nil {
			t.Fatalf("login %s returned %d", who, res.StatusCode)
		}
	}
	call := func(who, method, path, body string, want int) []byte {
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
		raw := readAllClose(t, res)
		if res.StatusCode != want {
			t.Fatalf("%s %s %s = %d, want %d: %s", who, method, path, res.StatusCode, want, raw)
		}
		return raw
	}
	archive := func(who, path string, n, want int) {
		t.Helper()
		call(who, "POST", path+"/archive", fmt.Sprintf(`{"id":%q}`, id(n)), want)
	}
	// listed renders a list as its sorted names, product SKUs or claim numbers.
	listed := func(path string) string {
		t.Helper()
		var out struct{ Items []map[string]any }
		if err := json.Unmarshal(call("owner", "GET", path, "", 200), &out); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, item := range out.Items {
			for _, key := range []string{"claim_no", "sku", "name"} {
				if v, _ := item[key].(string); v != "" {
					names = append(names, v)
					break
				}
			}
		}
		slices.Sort(names)
		return strings.Join(names, " ")
	}

	vendors, products, expenses := "/api/v2/finance/vendors", "/api/v2/ops/products", "/api/v2/finance/expenses"
	if got := listed(vendors); got != "ผู้ขายทดสอบ-1 ผู้ขายทดสอบ-2" {
		t.Fatalf("vendors before archiving: %q", got)
	}
	archive("buyer", vendors, 102, 403)
	archive("owner", vendors, 101, 200)
	archive("owner", vendors, 101, 200) // already archived: no second audit entry
	call("owner", "POST", vendors+"/archive", fmt.Sprintf(`{"id":%q}`, uuid.NewString()), 404)
	call("owner", "POST", vendors+"/archive", `{"id":"not-a-uuid"}`, 400)
	if got, archived := listed(vendors), listed(vendors+"?archived=1"); got != "ผู้ขายทดสอบ-2" || archived != "ผู้ขายทดสอบ-1" {
		t.Fatalf("vendors after archiving: listed %q, archived %q", got, archived)
	}

	archive("remover", products, 202, 403)
	archive("owner", products, 201, 200)
	if got, archived := listed(products), listed(products+"?archived=1"); got != "ARC-2" || archived != "ARC-1" {
		t.Fatalf("products after archiving: listed %q, archived %q", got, archived)
	}

	archive("accountant", expenses, 303, 403)
	archive("hr", expenses, 302, 200)
	archive("owner", expenses, 301, 200)
	if got, archived := listed(expenses), listed(expenses+"?archived=1"); got != "EXP-ARC-3" || archived != "EXP-ARC-1 EXP-ARC-2" {
		t.Fatalf("expenses after archiving: listed %q, archived %q", got, archived)
	}

	rows, err := db.Query(ctx, `select entity||':'||right(entity_id::text,3)||':'||right(actor_id::text,2) from public.audit_log
		where org_id=$1 and action='archived' order by 1`, id(1))
	if err != nil {
		t.Fatal(err)
	}
	var audit []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		audit = append(audit, line)
	}
	if rows.Close(); rows.Err() != nil {
		t.Fatal(rows.Err())
	}
	if want := []string{"expense_claim:301:10", "expense_claim:302:11", "product:201:10", "vendor:101:10"}; !slices.Equal(audit, want) {
		t.Fatalf("archive audit entries %v, want %v", audit, want)
	}
}
