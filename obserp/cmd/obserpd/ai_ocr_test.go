package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

func otherWorkspaceOwner(t *testing.T, rt *daemonRuntime, ts *httptest.Server) *http.Cookie {
	t.Helper()
	id := uuid.NewString()
	email, pw := "other@example.invalid", "Other-Workspace-2026!"
	hash, err := nativeauth.HashPasswordArgon2id(pw)
	if err != nil {
		t.Fatal(err)
	}
	rt.memAuth.AddUser(nativeauth.UserRecord{ID: id, Email: email, EncryptedPass: hash}, fixtureMembership{UserID: id, OrgID: uuid.NewString(), OrgName: "Other", Role: erpwire.Owner, Permissions: []string{"assistant:access", "assistant:create", "assistant:edit", "assistant:delete"}}, nil, nil)
	return loginUserForFrontier(t, ts.Client(), ts.URL, email, pw)
}
func TestOCRTemplateLifecycle(t *testing.T) {
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	c := ts.Client()
	owner := loginFixtureDaemon(t, ts, c)
	const path = "/api/v2/ai/ocr/templates"
	template := map[string]any{"name": "Order", "format": "json", "fields": []map[string]string{{"key": "number", "label": "Order number"}, {"key": "total", "label": "ยอดรวม", "type": "number"}}}
	res := doSameOriginReq(t, c, "POST", ts.URL, "/api/v2/ai/ocr/scan", map[string]any{"mode": "general", "text": "ยอดรวม: 789.50\nOrder number: AB-5", "output_template": template}, owner)
	raw := readAllClose(t, res)
	var scan struct {
		Fields []struct{ Key, Value string } `json:"extracted_fields"`
		Name   string                        `json:"template_name"`
		Format string                        `json:"output_format"`
	}
	if json.Unmarshal(raw, &scan) != nil || len(scan.Fields) != 2 || scan.Fields[0].Value != "AB-5" || scan.Fields[1].Value != "789.50" || scan.Name != "Order" || scan.Format != "json" {
		t.Fatalf("scan: %s", raw)
	}
	template["is_shared"] = true
	res = doSameOriginReq(t, c, "POST", ts.URL, path, template, owner)
	raw = readAllClose(t, res)
	var created struct{ Item struct{ ID string } }
	if json.Unmarshal(raw, &created) != nil || res.StatusCode != 201 || created.Item.ID == "" {
		t.Fatalf("create: %d %s", res.StatusCode, raw)
	}
	list := func(cookie *http.Cookie, want int) {
		t.Helper()
		b := readAllClose(t, doSameOriginReq(t, c, "GET", ts.URL, path, nil, cookie))
		var r struct{ Items []map[string]any }
		if json.Unmarshal(b, &r) != nil || len(r.Items) != want || bytes.Contains(b, []byte(created.Item.ID)) != (want == 5) {
			t.Fatalf("list: %s", b)
		}
	}
	list(owner, 5)
	other := otherWorkspaceOwner(t, rt, ts)
	list(other, 4)
	for _, cookie := range []*http.Cookie{other, owner} {
		res = doSameOriginReq(t, c, "DELETE", ts.URL, path+"/"+created.Item.ID, nil, cookie)
		b := readAllClose(t, res)
		if cookie == other && res.StatusCode != 404 || cookie == owner && res.StatusCode >= 300 {
			t.Fatalf("delete: %d %s", res.StatusCode, b)
		}
	}
	list(owner, 4)
	template["format"] = "html"
	res = doSameOriginReq(t, c, "POST", ts.URL, path, template, owner)
	readAllClose(t, res)
	if res.StatusCode != 400 {
		t.Fatal(res.StatusCode)
	}
}
