package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/kernel"
	"time"
)

// The demo fixture has a main branch and two sub-branches, and a remembered
// choice survives a daemon restart on the same data directory.
func TestMemoryFixtureBranchesRememberAcrossRestart(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	client := &http.Client{Timeout: 5 * time.Second}
	var prev *daemonRuntime
	signIn := func() (string, *http.Cookie) {
		t.Helper()
		prev.Close() // a real restart: the first daemon lets go of the data directory first
		rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: dataDir})
		prev = rt
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login",
			map[string]string{"email": fixtureEmail, "password": "test-sovereign-pass-2026!"}, nil)
		_ = res.Body.Close()
		cookie := findSessionCookie(res, kernel.DefaultCookieName)
		if res.StatusCode != http.StatusOK || cookie == nil {
			t.Fatalf("login: %d %v", res.StatusCode, res.Cookies())
		}
		return ts.URL, cookie
	}
	type directory struct {
		Selected   *string `json:"selected_site_code"`
		Selection  string  `json:"selection"`
		Remembered bool    `json:"remembered"`
		Branches   []struct {
			Code       string  `json:"site_code"`
			Name       string  `json:"name"`
			Parent     *string `json:"parent_site_code"`
			Selectable bool    `json:"selectable"`
			Address    *string `json:"address"`
		} `json:"branches"`
	}
	branches := func(base string, cookie *http.Cookie, method string, body any) directory {
		t.Helper()
		path := "/api/v2/workspace/branches"
		if method == http.MethodPut {
			path += "/current"
		}
		res := doSameOriginReqWithOrg(t, client, method, base, path, body, cookie)
		defer res.Body.Close()
		var out directory
		if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&out) != nil {
			t.Fatalf("%s %s: %d", method, path, res.StatusCode)
		}
		return out
	}

	base, cookie := signIn()
	got := branches(base, cookie, http.MethodGet, nil)
	if got.Selected != nil || got.Selection != "none" || got.Remembered || len(got.Branches) != 3 {
		t.Fatalf("first sign-in: %+v", got)
	}
	want := [][3]string{
		{"00000", "สำนักงานใหญ่", "99 ถนนสุขุมวิท เขตวัฒนา กรุงเทพฯ"},
		{"00001", "สาขาเชียงใหม่", "12 ถนนนิมมานเหมินท์ อ.เมือง เชียงใหม่"},
		{"00002", "สาขาภูเก็ต", "45 ถนนถลาง อ.เมือง ภูเก็ต"},
	}
	for i, b := range got.Branches {
		if b.Code != want[i][0] || b.Name != want[i][1] || b.Address == nil || *b.Address != want[i][2] || !b.Selectable ||
			(i == 0) != (b.Parent == nil) || (i > 0 && *b.Parent != "00000") {
			t.Fatalf("branch %d: %+v", i, b)
		}
	}
	got = branches(base, cookie, http.MethodPut, map[string]any{"site_code": "00001", "remember": true})
	if got.Selected == nil || *got.Selected != "00001" || got.Selection != "saved" || !got.Remembered {
		t.Fatalf("remember 00001: %+v", got)
	}

	base, cookie = signIn()
	got = branches(base, cookie, http.MethodGet, nil)
	if got.Selected == nil || *got.Selected != "00001" || !got.Remembered {
		t.Fatalf("after restart: %+v", got)
	}
	// Switching from the top-bar chip keeps the remembered flag.
	got = branches(base, cookie, http.MethodPut, map[string]any{"site_code": "00002"})
	if got.Selected == nil || *got.Selected != "00002" || !got.Remembered {
		t.Fatalf("chip switch: %+v", got)
	}
}

func doSameOriginReqWithOrg(t *testing.T, client *http.Client, method, base, path string, body any, cookie *http.Cookie) *http.Response {
	t.Helper()
	if method != http.MethodPut {
		return doSameOriginReq(t, client, method, base, path, body, cookie)
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequest(method, base+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", base)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Obserp-Operating-Org", fixtureOrgID)
	req.AddCookie(cookie)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}
