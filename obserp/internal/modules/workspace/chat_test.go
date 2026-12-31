package workspace

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

func TestWorkspaceChatTargets(t *testing.T) {
	now := time.Now()
	const me = "11111111-1111-4111-8111-111111111111"
	const org = "22222222-2222-4222-8222-222222222222"
	const room = "33333333-3333-4333-8333-333333333333"
	const other = "44444444-4444-4444-8444-444444444444"
	const inactive = "55555555-5555-4555-8555-555555555555"
	store := &stubWorkspaceStore{rows: map[string][]erpwire.Row{
		"chat_channels": {
			{"org_id": org, "id": room, "kind": "private", "name": "Ops", "archived": false},
			{"org_id": org, "id": other, "kind": "private", "name": "Ops", "archived": false},
			{"org_id": org, "id": inactive, "kind": "public", "name": "Closed", "archived": true},
		},
		"chat_messages": {
			{"org_id": org, "channel_id": room, "body": "visible"},
			{"org_id": org, "channel_id": other, "body": "hidden"},
			{"org_id": other, "channel_id": room, "body": "foreign"},
		},
	}}
	grants := []string{"chat:access", "chat:create"}
	h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		a, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: me, Assurance: erpwire.AAL1, FactorStateKnown: true, ExpiresAt: now.Add(time.Hour)},
			erpwire.Membership{UserID: me, OrgID: org, Role: erpwire.Member, Permissions: grants}, false, now)
		return r.Context(), a, err
	}, func() time.Time { return now })
	call := func(method, path, body, expectedOrg string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v2/workspace/chat"+path, strings.NewReader(body))
		if expectedOrg != "" {
			req.Header.Set(rpcutil.OperatingOrgHeader, expectedOrg)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, rec.Code, rec.Body, want)
		}
		return rec.Body.String()
	}
	got := call("GET", "?channel_id="+room, "", org, 200)
	if !strings.Contains(got, "visible") || strings.Contains(got, "hidden") || strings.Contains(got, "foreign") {
		t.Errorf("unscoped chat: %s", got)
	}
	for _, id := range []string{"", "bad", room + "&channel_id=" + other} {
		call("GET", "?channel_id="+id, "", org, 400)
	}
	for _, id := range []string{inactive, me} {
		call("GET", "?channel_id="+id, "", org, 404)
		call("POST", "", `{"channel_id":"`+id+`","body":"bad"}`, org, 404)
	}
	for _, body := range []string{`{"channel_id":null,"body":"bad"}`, `{"channel_id":"","body":"bad"}`, `{"channel_id":"` + room + `","channel":"general","body":"bad"}`, `{"channel_id":"` + room + `","author_id":"` + other + `","body":"bad"}`} {
		call("POST", "", body, org, 400)
	}
	for _, body := range []string{`{}`, `{"user_id":"` + me + `"}`, `{"user_id":"` + other + `","channel_id":"` + room + `"}`, `{"user_id":"` + other + `","role":"owner"}`} {
		call("POST", "/open", body, org, 400)
	}
	msg := `{"channel_id":"` + other + `","body":"sent"}`
	call("POST", "", msg, other, 409)
	call("GET", "/channels", "", other, 409)
	grants = []string{"chat:access"}
	call("POST", "", msg, org, 403)
	call("POST", "/open", `{"user_id":"`+other+`"}`, org, 403)
	grants = nil
	call("GET", "/channels", "", org, 403)
	call("GET", "", "", org, 403)
	call("GET", "?channel_id="+room, "", org, 403)
	call("POST", "/open", `{"user_id":"`+other+`"}`, org, 403)
	grants = []string{"chat:access", "chat:create"}
	call("POST", "", msg, org, 201)
	rows := store.rows["chat_messages"]
	if len(rows) != 4 || rows[3]["org_id"] != org || rows[3]["channel_id"] != other || rows[3]["author_id"] != me || rows[3]["body"] != "sent" {
		t.Fatalf("unexpected writes %v", rows)
	}
}

// The fake returns only the channels visible through RLS, like chat_channels.
type chatFixture struct {
	*stubWorkspaceTx
	people  json.RawMessage
	open    json.RawMessage
	feed    erpwire.Select
	created erpwire.Row
	dmID    string
}

func (f *chatFixture) Read(_ context.Context, _ erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return fn(f)
}
func (f *chatFixture) Write(_ context.Context, _ erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	return fn(f)
}
func (f *chatFixture) Select(ctx context.Context, q erpwire.Select) (erpwire.Selection, error) {
	if q.Table == "chat_messages" {
		f.feed = q
	}
	return f.stubWorkspaceTx.Select(ctx, q)
}
func (f *chatFixture) ReadRPC(_ context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	if args["p_org_id"] != "22222222-2222-4222-8222-222222222222" {
		return nil, erpwire.ErrForbidden
	}
	switch name {
	case "record_activity_assignees":
		return f.people, nil
	case "chat_discover":
		return f.open, nil
	}
	return nil, erpwire.ErrForbidden
}
func (f *chatFixture) Command(ctx context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	if name == "chat_create_channel" {
		f.created = args
		return json.Marshal(f.dmID)
	}
	return f.ReadRPC(ctx, name, args)
}

func TestWorkspaceChatDirectoryAndDM(t *testing.T) {
	now := time.Now()
	const me = "11111111-1111-4111-8111-111111111111"
	const org = "22222222-2222-4222-8222-222222222222"
	const peer = "33333333-3333-4333-8333-333333333333"
	const disabled = "44444444-4444-4444-8444-444444444444"
	const dm = "55555555-5555-4555-8555-555555555555"
	const public = "66666666-6666-4666-8666-666666666666"
	const closed = "77777777-7777-4777-8777-777777777777"
	f := &chatFixture{stubWorkspaceTx: &stubWorkspaceTx{store: &stubWorkspaceStore{rows: map[string][]erpwire.Row{"chat_channels": {
		{"org_id": org, "id": dm, "kind": "dm", "archived": false, "dm_key": me + ":" + peer},
		{"org_id": org, "id": closed, "kind": "dm", "archived": false, "dm_key": me + ":" + disabled},
	}}}}, dmID: dm,
		people: json.RawMessage(`[{"user_id":"` + me + `","full_name":"Self","active":true},{"user_id":"` + peer + `","full_name":"hidden@example.invalid","active":true},{"user_id":"` + disabled + `","full_name":"Former","active":false}]`),
		open:   json.RawMessage(`[{"id":"` + public + `","name":"Front desk"}]`),
	}
	actor, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: me, Assurance: erpwire.AAL2, FactorStateKnown: true, ExpiresAt: now.Add(time.Hour)}, erpwire.Membership{UserID: me, OrgID: org, Role: erpwire.Member, Permissions: []string{"chat:access", "chat:create"}}, false, now)
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(f, func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }, func() time.Time { return now })
	call := func(path, body string, want int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, "/api/v2/workspace/chat"+path, strings.NewReader(body)))
		if rec.Code != want {
			t.Fatalf("%s got %d %s, want %d", path, rec.Code, rec.Body, want)
		}
		return rec.Body.String()
	}
	raw := call("/channels", "", 200)
	var data struct {
		Channels []chatChannel
		People   []chatPerson
	}
	if json.Unmarshal([]byte(raw), &data) != nil || len(data.People) != 1 || data.People[0].ID != peer || len(data.Channels) != 2 || data.Channels[0].PeerID != peer || !data.Channels[0].Joined || data.Channels[1].Joined || data.Channels[1].ID != public {
		t.Fatalf("directory: %s", raw)
	}
	for _, secret := range []string{"Self", "@", "dm_key", disabled, closed} {
		if strings.Contains(raw, secret) {
			t.Fatalf("leaked %q: %s", secret, raw)
		}
	}
	call("", "", 200)
	if !slices.ContainsFunc(f.feed.Where, func(p erpwire.Predicate) bool {
		return p.Column == "channel_id" && p.Op == erpwire.In && reflect.DeepEqual(p.Value, []string{dm})
	}) {
		t.Errorf("legacy feed may list inactive DMs or unjoined rooms: %+v", f.feed.Where)
	}
	call("/open", `{"user_id":"`+disabled+`"}`, 404)
	call("/open", `{"channel_id":"`+dm+`"}`, 404)
	call("?channel_id="+closed, "", 404)
	call("", `{"channel_id":"`+closed+`","body":"blocked"}`, 404)
	if f.created != nil || len(f.store.rows["chat_messages"]) != 0 || len(f.store.rows["chat_channel_members"]) != 0 {
		t.Fatal("unexpected chat mutation")
	}
	got := call("/open", `{"user_id":"`+peer+`"}`, 200)
	want := erpwire.Row{"p_org_id": org, "p_member_ids": []string{peer}, "p_name": "", "p_kind": "dm"}
	if !reflect.DeepEqual(f.created, want) || !strings.Contains(got, dm) {
		t.Fatalf("opening DM: %v %s", f.created, got)
	}
}
