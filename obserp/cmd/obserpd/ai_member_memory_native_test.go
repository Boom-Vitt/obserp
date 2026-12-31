package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
)

// An ordinary staff member (role member) keeps the AI memories and saved chats that are their own:
// the smoke run on the demo (item 271) got 403 on deleting their own memory, and a chat turn that could not be
// stored left every bulk forget answering "this chat is not saved".
func TestMemberOwnMemoryAndChatNative(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	org, owner, member, peer := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	forgetter, forgotten := uuid.NewString(), uuid.NewString()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`insert into public.organizations(id,name,slug) values($1::uuid,'Member memory test','member-memory-test')`, []any{org}},
		{`insert into auth.users(id,email,encrypted_password,email_confirmed_at) values($1::uuid,'member-memory@synthetic.invalid',$2,now()),($3::uuid,'peer-memory@synthetic.invalid',$2,now()),($4::uuid,'owner-memory@synthetic.invalid',$2,now())`, []any{member, hash, peer, owner}},
		{`insert into public.memberships(org_id,user_id,role) values($1::uuid,$4::uuid,'owner'),($1::uuid,$2::uuid,'member'),($1::uuid,$3::uuid,'member')`, []any{org, member, peer, owner}},
		// A custom role may hold assistant delete without edit; its holder keeps deleting their own memory as before.
		{`insert into auth.users(id,email,encrypted_password,email_confirmed_at) values($1::uuid,'forget-only@synthetic.invalid',$2,now())`, []any{forgetter, hash}},
		{`insert into public.memberships(org_id,user_id,role) values($1::uuid,$2::uuid,'member')`, []any{org, forgetter}},
		{`insert into public.roles(key,name_en,name_th,base_role,position,org_id) select 'custom_271000000001','Forget only','ลบได้อย่างเดียว','member',max(position)+1,$1::uuid from public.roles`, []any{org}},
		{`insert into public.role_permissions(role_key,permission_key) values('custom_271000000001','assistant:access'),('custom_271000000001','assistant:delete')`, nil},
		{`delete from public.user_roles where org_id=$1::uuid and user_id=$2::uuid`, []any{org, forgetter}},
		{`insert into public.user_roles(org_id,user_id,role_key) values($1::uuid,$2::uuid,'custom_271000000001')`, []any{org, forgetter}},
		{`insert into public.agent_memories(id,org_id,user_id,content) values($1::uuid,$2::uuid,$3::uuid,'saved under an earlier role')`, []any{forgotten, org, forgetter}},
	} {
		if _, err = db.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(64)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := httptest.NewServer(rt.server)
	defer server.Close()
	login := func(email string) *http.Cookie {
		res := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/auth/login", map[string]string{"email": email, "password": password}, nil)
		raw := readAllClose(t, res)
		cookie := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != 200 || cookie == nil {
			t.Fatalf("login %s returned %d %s", email, res.StatusCode, raw)
		}
		return cookie
	}
	cookie, peerCookie := login("member-memory@synthetic.invalid"), login("peer-memory@synthetic.invalid")

	create := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/v2/ai/memories", map[string]any{"content": "ชอบกาแฟดำ MEMBERMARK", "kind": "preference", "confidence": 0.9}, cookie)
	body := readAllClose(t, create)
	var made struct{ Item struct{ ID string } }
	if create.StatusCode != 201 || json.Unmarshal(body, &made) != nil || made.Item.ID == "" {
		t.Fatalf("member saves own memory: %d %s", create.StatusCode, body)
	}
	// Another member can neither see nor delete it.
	if res := doSameOriginReq(t, server.Client(), "DELETE", server.URL, "/api/v2/ai/memories?id="+made.Item.ID, nil, peerCookie); res.StatusCode == 200 {
		t.Fatalf("a peer deleted another member's memory")
	} else {
		readAllClose(t, res)
	}
	var left int
	if err = db.QueryRow(ctx, `select count(*) from public.agent_memories where id=$1::uuid`, made.Item.ID).Scan(&left); err != nil || left != 1 {
		t.Fatalf("peer delete left %d rows, err %v", left, err)
	}
	del := doSameOriginReq(t, server.Client(), "DELETE", server.URL, "/api/v2/ai/memories?id="+made.Item.ID, nil, cookie)
	if body = readAllClose(t, del); del.StatusCode != 200 {
		t.Fatalf("member deletes own memory: %d %s", del.StatusCode, body)
	}
	if err = db.QueryRow(ctx, `select count(*) from public.agent_memories where id=$1::uuid`, made.Item.ID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("own memory still there: %d, err %v", left, err)
	}
	gone := doSameOriginReq(t, server.Client(), "DELETE", server.URL, "/api/v2/ai/memories?id="+forgotten, nil, login("forget-only@synthetic.invalid"))
	if body = readAllClose(t, gone); gone.StatusCode != 200 {
		t.Fatalf("a delete-only custom role deletes its own memory: %d %s", gone.StatusCode, body)
	}
	if err = db.QueryRow(ctx, `select count(*) from public.agent_memories where id=$1::uuid`, forgotten).Scan(&left); err != nil || left != 0 {
		t.Fatalf("delete-only role's own memory still there: %d, err %v", left, err)
	}

	// The same member opens a saved chat through the real route (a turn append is a separate, existing rule).
	chat := doSameOriginReq(t, server.Client(), "POST", server.URL, "/api/v2/ai/conversations", map[string]string{"title": "memory chat"}, cookie)
	if body = readAllClose(t, chat); chat.StatusCode != 201 && chat.StatusCode != 200 {
		t.Fatalf("member opens a saved chat: %d %s", chat.StatusCode, body)
	}
}
