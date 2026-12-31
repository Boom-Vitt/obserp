package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

// Exercise the authenticated router, PG compatibility mapping and actual RLS.
// The two private rooms deliberately share a label. User 13 is outside the DM.
func TestWorkspaceChatNative(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/chat_author_names.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(ctx, string(seed)+`
		update public.profiles set full_name='Same Name' where id in (pg_temp.chat_id(12),pg_temp.chat_id(13));
		update public.profiles set full_name='hidden@synthetic.invalid' where id=pg_temp.chat_id(10);
		insert into public.chat_channels(id,org_id,kind,name,created_by) values
		  (pg_temp.chat_id(22),pg_temp.chat_id(1),'public','Open',pg_temp.chat_id(10)),
		  (pg_temp.chat_id(23),pg_temp.chat_id(1),'private','Ops',pg_temp.chat_id(10)),
		  (pg_temp.chat_id(24),pg_temp.chat_id(1),'private','Ops',pg_temp.chat_id(10)),
		  (pg_temp.chat_id(25),pg_temp.chat_id(1),'private','Archive',pg_temp.chat_id(10));
		insert into public.chat_channel_members(org_id,channel_id,user_id)
		  select pg_temp.chat_id(1),pg_temp.chat_id(c),pg_temp.chat_id(u) from (values(23,11),(23,12),(24,11),(24,13),(25,10),(25,11)) m(c,u);
		insert into public.chat_messages(org_id,channel_id,author_id,body)
		  values(pg_temp.chat_id(1),pg_temp.chat_id(25),pg_temp.chat_id(10),'Archived text');
		update public.chat_channels set archived=true where id=pg_temp.chat_id(25);
	`)
	if err != nil {
		t.Fatal(err)
	}
	id := func(n int) string { return fmt.Sprintf("c0a70000-0000-4000-8000-%012d", n) }
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `update auth.users set encrypted_password=$1 where id in ($2,$3,$4)`, hash, id(11), id(12), id(13)); err != nil {
		t.Fatal(err)
	}
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(64)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	users := map[int]*http.Cookie{}
	for _, user := range []int{11, 12, 13} {
		res := doSameOriginReq(t, ts.Client(), "POST", ts.URL, "/api/auth/login", map[string]string{"email": fmt.Sprintf("chat%d@synthetic.invalid", user), "password": password}, nil)
		readAllClose(t, res)
		users[user] = findSessionCookie(res, rt.vault.Name())
		if users[user] == nil || res.StatusCode != 200 {
			t.Fatalf("member %d login returned %d", user, res.StatusCode)
		}
	}
	const path = "/api/v2/workspace/chat"
	call := func(user int, suffix string, body map[string]string, want int) string {
		t.Helper()
		method := "GET"
		if body != nil {
			method = "POST"
		}
		res := doSameOriginReq(t, ts.Client(), method, ts.URL, path+suffix, body, users[user])
		raw := string(readAllClose(t, res))
		if res.StatusCode != want {
			t.Fatalf("member %d %s %s returned %d, want %d: %s", user, method, suffix, res.StatusCode, want, raw)
		}
		return raw
	}
	open := func(user, peer int) string {
		t.Helper()
		var result map[string]string
		raw := call(user, "/open", map[string]string{"user_id": id(peer)}, 200)
		if err := json.Unmarshal([]byte(raw), &result); err != nil || uuid.Validate(result["channel_id"]) != nil {
			t.Fatalf("bad DM response %s", raw)
		}
		return result["channel_id"]
	}
	rooms := call(11, "/channels", nil, 200)
	if strings.Contains(rooms, "@") || strings.Contains(rooms, "board-room") || strings.Count(rooms, "Same Name") != 2 || strings.Count(rooms, "Ops") != 2 || !strings.Contains(rooms, `"joined":false`) {
		t.Fatalf("visible channels and people: %s", rooms)
	}
	call(11, "/open", map[string]string{"channel_id": id(21)}, 404)
	call(11, "/open", map[string]string{"user_id": id(999)}, 404)
	call(11, "", map[string]string{"channel": "Ops", "body": "ambiguous"}, 404)
	call(11, "?channel_id="+id(22), nil, 404)
	for range 2 {
		call(11, "/open", map[string]string{"channel_id": id(22)}, 200)
	}
	send := func(room, body string) map[string]string { return map[string]string{"channel_id": room, "body": body} }
	call(11, "", send(id(22), "opened"), 201)
	call(11, "", send(id(24), "only second"), 201)
	if raw := call(11, "?channel_id="+id(23), nil, 200); strings.Contains(raw, "only second") {
		t.Fatalf("same-label bleed: %s", raw)
	}
	if raw := call(13, "?channel_id="+id(24), nil, 200); !strings.Contains(raw, "only second") {
		t.Fatalf("missing team post: %s", raw)
	}
	dm := open(11, 12)
	if open(12, 11) != dm || open(11, 12) != dm {
		t.Fatal("opening the same DM made a second room")
	}
	call(11, "", send(dm, "private message"), 201)
	if raw := call(12, "?channel_id="+dm, nil, 200); !strings.Contains(raw, "private message") || !strings.Contains(raw, `"author_id":"`+id(11)+`"`) || !strings.Contains(raw, "Staff Person") || strings.Contains(raw, "Owner hello") {
		t.Fatalf("bad DM: %s", raw)
	}
	if raw := call(11, "/channels", nil, 200); !strings.Contains(raw, `"peer_id":"`+id(12)+`"`) || strings.Contains(raw, "dm_key") {
		t.Fatalf("wrong peer: %s", raw)
	}
	if raw := call(13, "/channels", nil, 200); strings.Contains(raw, dm) {
		t.Fatalf("third party saw DM: %s", raw)
	}
	call(13, "?channel_id="+dm, nil, 404)
	call(13, "", send(dm, "outsider"), 404)
	call(13, "/open", map[string]string{"channel_id": dm}, 404)
	if _, err := db.Exec(ctx, `update public.memberships set deactivated_at=now() where org_id=$1 and user_id=$2`, id(1), id(12)); err != nil {
		t.Fatal(err)
	}
	if raw := call(11, "/channels", nil, 200); strings.Contains(raw, id(12)) || strings.Contains(raw, dm) {
		t.Fatalf("inactive peer shown: %s", raw)
	}
	call(11, "/open", map[string]string{"user_id": id(12)}, 404)
	call(11, "", send(dm, "after removal"), 404)
	call(11, "?channel_id="+id(25), nil, 404)
	if raw := call(11, "", nil, 200); strings.Contains(raw, "private message") || strings.Contains(raw, "Archived text") || !strings.Contains(raw, "only second") {
		t.Fatalf("legacy chat feed did not honor room visibility: %s", raw)
	}
	res := doSameOriginReq(t, ts.Client(), "GET", ts.URL, "/api/v2/workspace/summary", nil, users[11])
	if raw := string(readAllClose(t, res)); res.StatusCode != 200 || strings.Contains(raw, dm) || strings.Contains(raw, "Archive") || !strings.Contains(raw, `"chat_count":4`) {
		t.Fatalf("workspace summary includes hidden rooms: %d %s", res.StatusCode, raw)
	}
	var count int
	if err := db.QueryRow(ctx, `select count(*) from public.chat_messages where channel_id=$1`, dm).Scan(&count); err != nil || count != 1 {
		t.Fatalf("DM received %d messages, want one: %v", count, err)
	}
}
