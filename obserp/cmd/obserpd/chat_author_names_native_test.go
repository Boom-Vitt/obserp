package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// A member sees who wrote in the rooms they belong to, and no name from a room they are not in.
func TestChatAuthorNamesNative(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	// Demo databases ran this file as 20261231090000_chat_author_names.sql; the journal keys on file names, so it runs again there.
	migration, err := os.ReadFile("../../../db/migrations/20261231098927_chat_author_names.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, string(migration)); err != nil {
		t.Fatalf("migration does not run on a database that already has it: %v", err)
	}
	seed, err := os.ReadFile("testdata/chat_author_names.sql")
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
	id := func(n int) string { return fmt.Sprintf("c0a70000-0000-4000-8000-%012d", n) }

	names := func(user int) string {
		t.Helper()
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		claims := fmt.Sprintf(`{"sub":%q,"session_id":%q,"role":"authenticated","aal":"aal1"}`, id(user), id(user+100))
		var got string
		if _, err = tx.Exec(ctx, "set local role authenticated"); err == nil {
			_, err = tx.Exec(ctx, "select set_config('request.jwt.claims',$1,true),set_config('request.jwt.claim.sub',$2,true)", claims, id(user))
		}
		if err == nil {
			err = tx.QueryRow(ctx, "select coalesce(string_agg(full_name,',' order by full_name),'') from public.chat_author_names($1)", id(1)).Scan(&got)
		}
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := names(11); got != "General Author,Owner Person" {
		t.Fatalf("staff in general read author names %q", got)
	}
	if got := names(13); got != "Board Author" {
		t.Fatalf("board-room member read author names %q", got)
	}

	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "update auth.users set encrypted_password=$1 where email='chat11@synthetic.invalid'", hash); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(rt.server)
	defer server.Close()
	res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": "chat11@synthetic.invalid", "password": password}, nil)
	readAllClose(t, res)
	cookie := findSessionCookie(res, rt.vault.Name())
	if res.StatusCode != 200 || cookie == nil {
		t.Fatalf("staff login returned %d", res.StatusCode)
	}
	res = doSameOriginReq(t, server.Client(), "GET", server.URL, "/api/v2/workspace/chat", nil, cookie)
	raw := readAllClose(t, res)
	var page struct{ Items []map[string]any }
	if res.StatusCode != 200 || json.Unmarshal(raw, &page) != nil {
		t.Fatalf("staff chat read %d: %s", res.StatusCode, raw)
	}
	got := map[string]string{}
	for _, item := range page.Items {
		got[fmt.Sprint(item["body"])] = fmt.Sprintf("%v · %v", item["channel"], item["author_name"])
	}
	want := map[string]string{"Owner hello": "general · Owner Person", "Colleague hello": "general · General Author"}
	if fmt.Sprint(got) != fmt.Sprint(want) || strings.Contains(string(raw), "Board") {
		t.Fatalf("staff chat page = %v, want %v", got, want)
	}
}
