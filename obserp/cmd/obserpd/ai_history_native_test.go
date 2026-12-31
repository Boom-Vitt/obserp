package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

// Exercise the native message timestamps and both history contracts with ordinary
// sign-ins, a second user in the same org and an owner of a different org.
func TestChatHistoryNative(t *testing.T) {
	ctx, tdb, db := startCRMTestPostgres(t)
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, e := db.Exec(ctx, query, args...); e != nil {
			t.Fatal(e)
		}
	}
	org, other := uuid.NewString(), uuid.NewString()
	exec(`insert into public.organizations(id,name,slug) values ($1,'History','history'),($2,'Separate','separate')`, org, other)
	for _, person := range []struct{ name, org, role string }{{"author", org, "owner"}, {"staff", org, "admin"}, {"outside", other, "owner"}} {
		id := uuid.NewString()
		exec(`insert into auth.users(id,email,encrypted_password,email_confirmed_at) values ($1,$2,$3,now())`, id, person.name+"@history.invalid", hash)
		exec(`insert into public.memberships(org_id,user_id,role) values($1,$2,$3)`, person.org, id, person.role)
	}
	model := httptest.NewServer(routeAnswered("DATA", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			writeOpenAIModels(w, "qwen3-9b-gguf")
			return
		}
		writeOpenAIReply(w, readOpenAIChat(r).Stream, "History test reply")
	}))
	defer model.Close()
	tdb.env.AIProvider, tdb.env.AIBaseURL = "llamacpp", model.URL
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(52)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	c := ts.Client()
	login := func(name string) *http.Cookie {
		return loginUserForFrontier(t, c, ts.URL, name+"@history.invalid", password)
	}
	author := login("author")
	others := []*http.Cookie{login("staff"), login("outside")}
	type object = map[string]any
	for _, source := range []string{"erp", "kb"} {
		t.Run(source, func(t *testing.T) {
			call := func(who *http.Cookie, method, path string, payload any, want int) object {
				t.Helper()
				res := doSameOriginReq(t, c, method, ts.URL, path, payload, who)
				raw := readAllClose(t, res)
				if res.StatusCode != want {
					t.Fatalf("%s %s status %d, want %d", method, path, res.StatusCode, want)
				}
				if want != 200 && want != 201 {
					return nil
				}
				var out object
				if err := json.Unmarshal(raw, &out); err != nil {
					t.Fatal(err)
				}
				if item, ok := out["item"].(object); ok {
					return item
				}
				return out
			}
			var receipt object
			var id, path, rename string
			deleted := 200
			if source == "erp" {
				const conversations = "/api/v2/ai/conversations"
				id = stringValue(call(author, "POST", conversations, object{"title": "history"}, 201)["id"])
				path = conversations + "?id=" + id
				rename = path
				res := doSameOriginReq(t, c, "POST", ts.URL, "/api/v2/ai/chat", object{"message": "Summarize my work", "conversation_id": id}, author)
				if res.StatusCode != http.StatusOK {
					readAllClose(t, res)
					t.Fatalf("chat status %d", res.StatusCode)
				}
				for _, line := range bytes.Split(readAllClose(t, res), []byte("\n")) {
					var event object
					if len(bytes.TrimSpace(line)) == 0 {
						continue
					}
					if err := json.Unmarshal(line, &event); err != nil {
						t.Fatal(err)
					}
					if event["type"] == "done" {
						receipt = event
					}
				}
			} else {
				receipt = call(author, "POST", "/api/v2/ai/kb/ask", object{"question": "ขั้นตอนส่งใบลาคืออะไร"}, 200)
				id = stringValue(receipt["conversation_id"])
				path = "/api/v2/ai/kb/conversations/" + id
				rename = path + "/title"
				deleted = 204
			}
			before := call(author, "GET", path, nil, 200)
			msgs, _ := before["messages"].([]any)
			if len(msgs) != 2 {
				t.Fatalf("saved %d messages, want 2", len(msgs))
			}
			var previous time.Time
			for i, key := range []string{"user_created_at", "created_at"} {
				stamp, e := time.Parse(time.RFC3339Nano, stringValue(receipt[key]))
				item, _ := msgs[i].(object)
				saved, parseErr := time.Parse(time.RFC3339Nano, stringValue(item["created_at"]))
				if e != nil || parseErr != nil || stamp.Before(previous) || !stamp.Equal(saved) {
					t.Fatalf("missing, reordered or inconsistent %s", key)
				}
				previous = stamp
			}
			for _, who := range others {
				call(who, "PATCH", rename, object{"title": "blocked"}, 404)
				call(who, "DELETE", path, nil, 404)
			}
			for _, invalid := range []object{{"title": " "}, {"title": strings.Repeat("ก", 121)}, {"title": "mixed", "drop": 1}, {"title": "", "drop": 1}} {
				call(author, "PATCH", rename, invalid, 400)
			}
			updated := call(author, "PATCH", rename, object{"title": "   ประวัติ   "}, 200)
			after := call(author, "GET", path, nil, 200)
			if id == "" || updated["id"] != id || updated["title"] != "ประวัติ" || after["title"] != updated["title"] || !reflect.DeepEqual(before["messages"], after["messages"]) {
				t.Fatal("title receipt, persisted title or message preservation failed")
			}
			call(author, "DELETE", path, nil, deleted)
			call(author, "GET", path, nil, 404)
		})
	}
}
