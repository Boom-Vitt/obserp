package main

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestKBTitleOnly(t *testing.T) {
	env := testEnv()
	kbNoModel(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	c := ts.Client()
	owner := kbLogin(t, ts, c, fixtureKBEmployeeEmail)
	hr := kbLogin(t, ts, c, fixtureKBHREmail)
	other := rewindTestUser(t, rt, ts, c, "")
	ask := kbAsk(t, ts, c, owner, "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", "")
	path := "/api/v2/ai/kb/conversations/" + ask.ConversationID
	get := func() map[string]any {
		res := doSameOriginReq(t, c, "GET", ts.URL, path, nil, owner)
		var item map[string]any
		if json.Unmarshal(readAllClose(t, res), &item) != nil || res.StatusCode != 200 {
			t.Fatal("read thread")
		}
		return item
	}
	before := get()
	for _, tc := range []struct {
		caller *http.Cookie
		body   map[string]any
		want   int
	}{
		{owner, map[string]any{"title": "  ประวัติ  "}, 200},
		{hr, map[string]any{"title": "other"}, 404},
		{other, map[string]any{"title": "foreign"}, 404},
		{nil, map[string]any{"title": "unsigned"}, 401},
		{owner, map[string]any{"title": "x", "after": ""}, 400},
		{owner, map[string]any{"title": "  "}, 400},
		{owner, map[string]any{"title": strings.Repeat("ก", 121)}, 400},
	} {
		r := doSameOriginReq(t, c, "PATCH", ts.URL, path+"/title", tc.body, tc.caller)
		readAllClose(t, r)
		if r.StatusCode != tc.want {
			t.Fatalf("rename status %d want %d", r.StatusCode, tc.want)
		}
	}
	after := get()
	if after["title"] != "ประวัติ" || !reflect.DeepEqual(before["messages"], after["messages"]) {
		t.Fatal("rename must preserve messages, roles, citations and times")
	}
}
