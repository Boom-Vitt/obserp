package main

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strings"
	"testing"
)

// mobileFixtureBranches starts the offline phone kernel with the seeded fixture and returns its branch list
// and the org name its session reports.
func mobileFixtureBranches(t *testing.T, pack string) (names []string, org string) {
	t.Helper()
	t.Setenv("OBSERP_MOBILE_LOCAL_ONLY", "1")
	t.Setenv("OBSERP_MOBILE_SEED_FIXTURE", "1")
	t.Setenv("OBSERP_MOBILE_FIXTURE_PACK", pack)
	inst, err := StartMobileInstance(t.TempDir())
	if err != nil {
		t.Fatalf("StartMobileInstance: %v", err)
	}
	defer func() { _ = inst.Stop() }()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	req, _ := http.NewRequest(http.MethodGet, inst.EntryURL(), nil)
	req.Header.Set("Sec-Fetch-Site", "none")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Dest", "document")
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	_ = res.Body.Close()
	var branches struct {
		Branches []struct {
			Name string `json:"name"`
		} `json:"branches"`
	}
	body := readAllClose(t, doSameOriginReq(t, client, http.MethodGet, inst.BaseURL(), "/api/v2/workspace/branches", nil, nil))
	if err := json.Unmarshal(body, &branches); err != nil {
		t.Fatalf("branches body %s: %v", body, err)
	}
	for _, s := range branches.Branches {
		names = append(names, s.Name)
	}
	var sess struct {
		Org struct {
			Name string `json:"name"`
		} `json:"org"`
	}
	_ = json.Unmarshal(readAllClose(t, doSameOriginReq(t, client, http.MethodGet, inst.BaseURL(), "/api/auth/session", nil, nil)), &sess)
	return names, sess.Org.Name
}

// The phone demo opens on the trading seed; the hospital pack needs its name.
func TestMobileFixtureDefaultsToTradingPack(t *testing.T) {
	names, _ := mobileFixtureBranches(t, "")
	if len(names) != 3 || names[1] != "สาขาเชียงใหม่" {
		t.Fatalf("default seeded fixture branches = %v, want the 3 trading branches", names)
	}
}

func TestMobileFixtureHospitalPackByName(t *testing.T) {
	names, _ := mobileFixtureBranches(t, "hospital")
	if len(names) != 4 || !strings.Contains(names[0], "โรงพยาบาลสาธิต") {
		t.Fatalf("hospital fixture branches = %v, want the 4 hospital-pack branches", names)
	}
	var pack struct {
		Branches []struct{ Name string } `json:"branches"`
	}
	raw, err := os.ReadFile("../../../scripts/seed/hospital-demo/org.json")
	if err != nil {
		t.Skipf("pack source not in this checkout: %v", err)
	}
	if err := json.Unmarshal(raw, &pack); err != nil || len(pack.Branches) != len(names) {
		t.Fatalf("pack source unreadable or drifted: %v", err)
	}
	for i, b := range pack.Branches {
		if names[i] != b.Name {
			t.Fatalf("branch %d = %q, pack source says %q", i, names[i], b.Name)
		}
	}
}

// The demo owner's grant names branches, so the phone's stock and warehouse lists hide rows without one: those rows
// must carry a branch in both packs.
func TestMobileFixtureListsAreNotEmpty(t *testing.T) {
	for _, pack := range []string{"", "hospital"} {
		t.Run("pack "+pack, func(t *testing.T) { mobileFixtureLists(t, pack) })
	}
}

func mobileFixtureLists(t *testing.T, pack string) {
	t.Setenv("OBSERP_MOBILE_LOCAL_ONLY", "1")
	t.Setenv("OBSERP_MOBILE_SEED_FIXTURE", "1")
	t.Setenv("OBSERP_MOBILE_FIXTURE_PACK", pack)
	inst, err := StartMobileInstance(t.TempDir())
	if err != nil {
		t.Fatalf("StartMobileInstance: %v", err)
	}
	defer func() { _ = inst.Stop() }()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	req, _ := http.NewRequest(http.MethodGet, inst.EntryURL(), nil)
	req.Header.Set("Sec-Fetch-Site", "none")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Dest", "document")
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	_ = res.Body.Close()
	for _, p := range []string{"/api/v2/ops/inventory", "/api/v2/ops/warehouse", "/api/v2/finance/expenses", "/api/v2/finance/purchases"} {
		var list struct {
			Items []map[string]any `json:"items"`
		}
		body := readAllClose(t, doSameOriginReq(t, client, http.MethodGet, inst.BaseURL(), p, nil, nil))
		if err := json.Unmarshal(body, &list); err != nil || len(list.Items) == 0 {
			t.Errorf("%s returned no rows: %.200s (%v)", p, body, err)
		}
	}
}
