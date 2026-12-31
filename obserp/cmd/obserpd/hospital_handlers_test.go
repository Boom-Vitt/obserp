package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/hospital"
	"github.com/Boom-Vitt/obserp/internal/kernel"
)

var hospitalRoutes = []struct{ method, path string }{
	{http.MethodGet, "/api/v2/hospital/overview"},
	{http.MethodPost, "/api/v2/hospital/his-ingest"},
	{http.MethodPost, "/api/v2/hospital/df/calculate"},
	{http.MethodPost, "/api/v2/hospital/vat/apportion"},
	{http.MethodPost, "/api/v2/hospital/df/statements"}, {http.MethodPost, "/api/v2/hospital/vat/periods"},
	{http.MethodPost, "/api/v2/hospital/pharmacy/dispenses"}, {http.MethodPost, "/api/v2/hospital/longstay/contracts"},
	{http.MethodPost, "/api/v2/hospital/longstay/amortise"}, {http.MethodPost, "/api/v2/hospital/longstay/void-amortisation"},
}

// hospitalCall sends one same-origin request and decodes the JSON answer.
func hospitalCall(t *testing.T, ts *httptest.Server, cookie *http.Cookie, method, path string, body any) (int, map[string]any, string) {
	t.Helper()
	res := doSameOriginReq(t, &http.Client{Timeout: 10 * time.Second}, method, ts.URL, path, body, cookie)
	raw, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	var decoded map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	_ = dec.Decode(&decoded)
	return res.StatusCode, decoded, string(raw)
}

func hospitalInt(t *testing.T, v any) int64 {
	t.Helper()
	n, ok := v.(json.Number)
	if !ok {
		t.Fatalf("%v (%T) is not a number", v, v)
	}
	i, err := n.Int64()
	if err != nil {
		t.Fatalf("%s is not an integer: %v", n, err)
	}
	return i
}

func TestHospitalRoutesFailClosedWithoutSession(t *testing.T) {
	t.Parallel()
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: &daemonEnv{Hospital: "1"}})
	forged := &http.Cookie{Name: kernel.DefaultCookieName, Value: "not-a-sealed-session"}
	for _, route := range hospitalRoutes {
		var body any
		if route.method == http.MethodPost {
			body = map[string]any{"period": "2026-12"}
		}
		for name, cookie := range map[string]*http.Cookie{"no session": nil, "forged session": forged} {
			status, decoded, raw := hospitalCall(t, ts, cookie, route.method, route.path, body)
			if status != http.StatusUnauthorized || decoded["error"] != "authentication_required" || len(decoded) != 1 {
				t.Errorf("%s %s with %s = %d %s, want a bare 401", route.method, route.path, name, status, raw)
			}
		}
		other := http.MethodPost
		if route.method == http.MethodPost {
			other = http.MethodGet
		}
		if status, _, raw := hospitalCall(t, ts, nil, other, route.path, nil); status != http.StatusMethodNotAllowed && status != http.StatusUnauthorized {
			t.Errorf("%s %s = %d %s, want it refused", other, route.path, status, raw)
		}
	}
}

func TestHospitalOverviewIngestAndCalculatorsEndToEnd(t *testing.T) {
	t.Parallel()
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: &daemonEnv{Hospital: "1"}})
	login := doSameOriginReq(t, &http.Client{Timeout: 10 * time.Second}, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email": fixtureEmail, "password": "test-sovereign-pass-2026!",
	}, nil)
	_ = login.Body.Close()
	cookie := findSessionCookie(login, kernel.DefaultCookieName)
	if login.StatusCode != http.StatusOK || cookie == nil {
		t.Fatalf("login = %d", login.StatusCode)
	}
	call := func(method, path string, body any) (int, map[string]any, string) {
		return hospitalCall(t, ts, cookie, method, path, body)
	}
	tieOutOf := func(overview map[string]any, id string) map[string]any {
		for _, e := range overview["entities"].([]any) {
			if entity := e.(map[string]any); entity["id"] == id {
				return entity["tie_out"].(map[string]any)
			}
		}
		t.Fatalf("entity %s is not in the overview", id)
		return nil
	}

	// 1. The fixture overview is the seeded group, tied out to the satang.
	status, overview, raw := call(http.MethodGet, "/api/v2/hospital/overview", nil)
	if status != http.StatusOK || overview["demo"] != true || overview["persistence"] != "memory" || len(overview["entities"].([]any)) != 9 {
		t.Fatalf("overview = %d %.300s", status, raw)
	}
	group := overview["consolidated"].(map[string]any)["tie_out"].(map[string]any)
	if group["tied"] != true || hospitalInt(t, group["diff_satang"]) != 0 || hospitalInt(t, group["his_net_satang"]) <= 0 {
		t.Fatalf("consolidated tie-out = %v", group)
	}
	for _, section := range []string{"doctor_fees", "pharmacy", "longstay", "scope"} {
		if overview[section] == nil {
			t.Errorf("overview has no %s", section)
		}
	}
	sample, _ := overview["sample_hl7"].(string)
	newBefore := hospitalInt(t, tieOutOf(overview, "DGH-NEW")["his_net_satang"])

	// 2. Live HL7 import, then the same message again.
	status, posted, raw := call(http.MethodPost, "/api/v2/hospital/his-ingest", map[string]any{"hl7": sample})
	if status != http.StatusOK || posted["status"] != hospital.StatusPosted || hospitalInt(t, posted["posted_satang"]) != 15_560_00 ||
		posted["hospital_id"] != "DGH-NEW" || posted["persistence"] != "memory" || len(posted["gl_totals"].([]any)) == 0 {
		t.Fatalf("HL7 ingest = %d %.400s", status, raw)
	}
	postedTie := posted["tie_out"].(map[string]any)
	if postedTie["tied"] != true || hospitalInt(t, postedTie["his_net_satang"]) != newBefore+15_560_00 || hospitalInt(t, postedTie["diff_satang"]) != 0 {
		t.Fatalf("tie-out after ingest = %v", postedTie)
	}
	if strings.Contains(raw, "PATIENT") || strings.Contains(raw, "HN-DEMO") {
		t.Fatalf("patient identity from PID came back: %s", raw)
	}
	status, replay, raw := call(http.MethodPost, "/api/v2/hospital/his-ingest", map[string]any{"hl7": sample})
	replayTie, _ := replay["tie_out"].(map[string]any)
	if status != http.StatusOK || replay["status"] != hospital.StatusDuplicate || hospitalInt(t, replay["posted_satang"]) != 0 || replay["journal"] != nil ||
		hospitalInt(t, replayTie["his_net_satang"]) != newBefore+15_560_00 ||
		hospitalInt(t, replayTie["duplicates_ignored"]) != hospitalInt(t, postedTie["duplicates_ignored"])+1 {
		t.Fatalf("replay = %d %.400s", status, raw)
	}

	// 3. JSON batch with a split payer, its conflict, and a void.
	asOf, _ := overview["as_of"].(string)
	batch := func(control string, charges ...map[string]any) map[string]any {
		return map[string]any{"batch": map[string]any{
			"hospital_id": "DGH9", "sending_app": "HIS", "msg_control_id": control, "business_date": asOf, "charges": charges,
		}}
	}
	charge := map[string]any{"txn_ref": "API-T1", "encounter_ref": "AN-API-1", "cost_center": "ICU", "payers": []map[string]any{
		{"payer_type": "INSURER_GOP", "amount_satang": 800_000}, {"payer_type": "SELF_PAY", "amount_satang": 200_001},
	}}
	dgh9Before := hospitalInt(t, tieOutOf(overview, "DGH9")["his_net_satang"])
	if status, res, raw := call(http.MethodPost, "/api/v2/hospital/his-ingest", batch("API-0001", charge)); status != http.StatusOK || res["status"] != hospital.StatusPosted || hospitalInt(t, res["posted_satang"]) != 1_000_001 {
		t.Fatalf("JSON ingest = %d %s", status, raw)
	}
	changed := map[string]any{"txn_ref": "API-T1", "encounter_ref": "AN-API-1", "cost_center": "ICU", "payers": []map[string]any{{"payer_type": "SELF_PAY", "amount_satang": 5}}}
	if status, res, raw := call(http.MethodPost, "/api/v2/hospital/his-ingest", batch("API-0001", changed)); status != http.StatusConflict || res["error"] != "idempotency_conflict" {
		t.Fatalf("conflicting replay = %d %s", status, raw)
	}
	void := map[string]any{"txn_ref": "API-V1", "type": "VOID", "reverses_txn_ref": "API-T1", "encounter_ref": "AN-API-1"}
	if status, res, raw := call(http.MethodPost, "/api/v2/hospital/his-ingest", batch("API-0002", void)); status != http.StatusOK || hospitalInt(t, res["posted_satang"]) != -1_000_001 {
		t.Fatalf("void = %d %s", status, raw)
	}
	_, overview, _ = call(http.MethodGet, "/api/v2/hospital/overview", nil)
	if tie := tieOutOf(overview, "DGH9"); tie["tied"] != true || hospitalInt(t, tie["his_net_satang"]) != dgh9Before || hospitalInt(t, tie["messages_rejected"]) != 1 {
		t.Fatalf("DGH9 after charge, refused conflict and void = %v", tie)
	}

	// 4. Refusals: malformed, ambiguous, and anything that smells like patient or card data.
	withField := batch("API-0003", charge)
	withField["batch"].(map[string]any)["patient_name"] = "Somchai"
	withCard := batch("API-0004", map[string]any{"txn_ref": "API-T4", "encounter_ref": "AN-API-1", "cost_center": "ICU", "card_number": "4111111111111111",
		"payers": []map[string]any{{"payer_type": "SELF_PAY", "amount_satang": 5}}})
	floatAmount := batch("API-0005", map[string]any{"txn_ref": "API-T5", "encounter_ref": "AN-API-1", "cost_center": "ICU",
		"payers": []map[string]any{{"payer_type": "SELF_PAY", "amount_satang": 10.5}}})
	both := batch("API-0006", charge)
	both["hl7"] = sample
	for name, body := range map[string]any{
		"not HL7":          map[string]any{"hl7": "MSH|garbage"},
		"neither":          map[string]any{},
		"both":             both,
		"patient name":     withField,
		"card number":      withCard,
		"fractional money": floatAmount,
		"unknown payer": batch("API-0007", map[string]any{"txn_ref": "API-T7", "encounter_ref": "AN-API-1", "cost_center": "ICU",
			"payers": []map[string]any{{"payer_type": "CASHBACK", "amount_satang": 5}}}),
	} {
		status, res, raw := call(http.MethodPost, "/api/v2/hospital/his-ingest", body)
		if status != http.StatusBadRequest || res["error"] == nil || strings.Contains(raw, "Somchai") || strings.Contains(raw, "4111") {
			t.Errorf("%s = %d %s, want a 400 that quotes nothing", name, status, raw)
		}
	}

	// 5. Doctor fee: 252,000.00 collected under Sec. 40(6) is withheld at 3%.
	df := map[string]any{"period": "2026-12", "doctors": []map[string]any{{"doctor_ref": "DR-1", "contracts": []map[string]any{{
		"income_type": "40(6)", "tiers": []map[string]any{{"doctor_bps": 7000}},
		"lines": []map[string]any{{"encounter_ref": "AN1", "payer_type": "SELF_PAY", "fee_satang": 360_000_00, "collected": true}},
	}}}}}
	status, res, raw := call(http.MethodPost, "/api/v2/hospital/df/calculate", df)
	if status != http.StatusOK {
		t.Fatalf("df = %d %s", status, raw)
	}
	doctor := res["doctors"].([]any)[0].(map[string]any)
	if hospitalInt(t, doctor["wht_satang"]) != 7_560_00 || hospitalInt(t, doctor["net_payable_satang"]) != 244_440_00 ||
		doctor["tawi_50"].(map[string]any)["rows"].([]any)[0].(map[string]any)["wht_form"] != "PND.3" {
		t.Fatalf("df result = %s", raw)
	}
	df["doctors"].([]map[string]any)[0]["contracts"].([]map[string]any)[0]["tiers"] = []map[string]any{{"doctor_bps": 12000}}
	if status, res, raw := call(http.MethodPost, "/api/v2/hospital/df/calculate", df); status != http.StatusBadRequest || res["error"] != "invalid_request" || res["detail"] == nil {
		t.Fatalf("bad tiers = %d %s", status, raw)
	}

	// 6. Mixed VAT: 89.99% exempt apportions, 90.00% sends all common input VAT to expense.
	for exempt, want := range map[int64]string{8_999: hospital.VATRuleApportioned, 9_000: hospital.VATRuleExempt90} {
		status, res, raw := call(http.MethodPost, "/api/v2/hospital/vat/apportion", map[string]any{
			"revenue":                 []map[string]any{{"class": "MEDICAL", "amount_satang": exempt}, {"class": "COSMETIC", "amount_satang": 10_000 - exempt}},
			"common_input_vat_satang": 10_000,
		})
		if status != http.StatusOK || res["rule"] != want {
			t.Errorf("exempt %d = %d %s, want rule %s", exempt, status, raw, want)
		}
	}
	if status, _, raw := call(http.MethodPost, "/api/v2/hospital/vat/apportion", map[string]any{"common_input_vat_satang": 1}); status != http.StatusBadRequest {
		t.Errorf("VAT without revenue = %d %s", status, raw)
	}
}

// hospitalTestAPI mounts the routes on a runtime whose actor comes from the
// X-Test-Actor header, so roles and tenants can be exercised directly.
func hospitalTestAPI(t *testing.T, seedDemo bool, env daemonEnv) (func(actor, method, path string, body any) (int, map[string]any), map[string]erpwire.Actor) {
	t.Helper()
	now := time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)
	actors := map[string]erpwire.Actor{}
	for name, spec := range map[string]struct {
		user, org string
		role      erpwire.Role
	}{
		"owner-a":      {"11111111-1111-4111-8111-111111111111", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", erpwire.Owner},
		"accountant-a": {"22222222-2222-4222-8222-222222222222", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", erpwire.Accountant},
		"member-a":     {"33333333-3333-4333-8333-333333333333", "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", erpwire.Member},
		"owner-b":      {"44444444-4444-4444-8444-444444444444", "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", erpwire.Owner},
	} {
		actor, err := erpwire.BindActor(
			erpwire.VerifiedIdentity{UserID: spec.user, Assurance: erpwire.AAL1, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true},
			businessTestMembership(spec.user, spec.org, spec.role), false, now)
		if err != nil {
			t.Fatal(err)
		}
		actors[name] = actor
	}
	rt := &daemonRuntime{now: func() time.Time { return now }, env: env}
	rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
		actor, ok := actors[r.Header.Get("X-Test-Actor")]
		if !ok {
			return r.Context(), erpwire.Actor{}, erpwire.ErrUnauthenticated
		}
		return r.Context(), actor, nil
	}
	routes := map[string]http.Handler{}
	registerHospitalRoutes(routes, rt, seedDemo)
	return func(actor, method, path string, body any) (int, map[string]any) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rdr = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set("X-Test-Actor", actor)
		rec := httptest.NewRecorder()
		routes[erpPath(path)].ServeHTTP(rec, req)
		var decoded map[string]any
		dec := json.NewDecoder(rec.Body)
		dec.UseNumber()
		_ = dec.Decode(&decoded)
		return rec.Code, decoded
	}, actors
}

func TestHospitalRolesGateEveryRoute(t *testing.T) {
	t.Parallel()
	call, _ := hospitalTestAPI(t, true, daemonEnv{})
	for _, route := range hospitalRoutes {
		var body any
		if route.method == http.MethodPost {
			body = map[string]any{}
		}
		if status, res := call("member-a", route.method, route.path, body); status != http.StatusForbidden || res["error"] != "forbidden" || len(res) != 1 {
			t.Errorf("member on %s = %d %v, want a bare 403", route.path, status, res)
		}
		if status, res := call("stranger", route.method, route.path, body); status != http.StatusUnauthorized || len(res) != 1 {
			t.Errorf("unknown actor on %s = %d %v, want a bare 401", route.path, status, res)
		}
	}
	if status, res := call("accountant-a", http.MethodGet, "/api/v2/hospital/overview", nil); status != http.StatusOK || res["demo"] != true {
		t.Errorf("accountant overview = %d", status)
	}

	// With no way to resolve an actor the routes refuse, they do not open up.
	routes := map[string]http.Handler{}
	registerHospitalRoutes(routes, &daemonRuntime{now: time.Now}, true)
	for _, route := range hospitalRoutes {
		rec := httptest.NewRecorder()
		routes[route.path].ServeHTTP(rec, httptest.NewRequest(route.method, route.path, strings.NewReader("{}")))
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s without an authenticator = %d, want 503", route.path, rec.Code)
		}
	}
}

func TestHospitalBooksAreIsolatedPerOrganisation(t *testing.T) {
	t.Parallel()
	call, _ := hospitalTestAPI(t, false, daemonEnv{})
	ingest := map[string]any{"batch": map[string]any{
		"hospital_id": "DGH9", "sending_app": "HIS", "msg_control_id": "M-1", "business_date": "2026-12-21",
		"charges": []map[string]any{{"txn_ref": "T-1", "encounter_ref": "AN-1", "cost_center": "WARD5",
			"payers": []map[string]any{{"payer_type": "SSO", "amount_satang": 123_456}}}},
	}}
	// Without the demo seed a new organisation starts empty.
	status, empty := call("owner-a", http.MethodGet, "/api/v2/hospital/overview", nil)
	if status != http.StatusOK || empty["demo"] != false || len(empty["entities"].([]any)) != 0 {
		t.Fatalf("unseeded overview = %d %v", status, empty)
	}
	if status, res := call("owner-a", http.MethodPost, "/api/v2/hospital/his-ingest", ingest); status != http.StatusOK || res["status"] != hospital.StatusPosted {
		t.Fatalf("org A ingest = %d %v", status, res)
	}
	// A colleague in the same organisation sees the posting and gets the replay answer.
	_, sameOrg := call("accountant-a", http.MethodGet, "/api/v2/hospital/overview", nil)
	if got := sameOrg["consolidated"].(map[string]any)["receivable_satang"]; hospitalInt(t, got) != 123_456 {
		t.Fatalf("org A receivable = %v", got)
	}
	if _, res := call("accountant-a", http.MethodPost, "/api/v2/hospital/his-ingest", ingest); res["status"] != hospital.StatusDuplicate {
		t.Fatalf("org A replay = %v", res)
	}
	// Another organisation sees nothing of it, and the same message key is new there.
	_, otherOrg := call("owner-b", http.MethodGet, "/api/v2/hospital/overview", nil)
	if len(otherOrg["entities"].([]any)) != 0 || hospitalInt(t, otherOrg["consolidated"].(map[string]any)["receivable_satang"]) != 0 {
		t.Fatalf("org B sees org A's ledger: %v", otherOrg)
	}
	if _, res := call("owner-b", http.MethodPost, "/api/v2/hospital/his-ingest", ingest); res["status"] != hospital.StatusPosted {
		t.Fatalf("org B first post = %v", res)
	}

	// Synthetic tests may inject a seeded book directly.
	seeded, _ := hospitalTestAPI(t, false, daemonEnv{HospitalDemo: "1"})
	if _, res := seeded("owner-a", http.MethodGet, "/api/v2/hospital/overview", nil); res["demo"] != true || len(res["entities"].([]any)) != 9 {
		t.Fatalf("env-seeded overview = %v", res["demo"])
	}
}

func TestHospitalCSRFStepUpExpiryAndCapacity(t *testing.T) {
	t.Parallel()
	// 1. Cross-origin requests with a real session cookie are blocked by kernel CSRF protection.
	_, ts := startBoundTestDaemon(t, daemonConfig{})
	client := &http.Client{Timeout: 10 * time.Second}
	login := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email": fixtureEmail, "password": "test-sovereign-pass-2026!",
	}, nil)
	_ = login.Body.Close()
	cookie := findSessionCookie(login, kernel.DefaultCookieName)
	if login.StatusCode != http.StatusOK || cookie == nil {
		t.Fatalf("login = %d", login.StatusCode)
	}
	for _, route := range hospitalRoutes {
		var rdr io.Reader
		if route.method == http.MethodPost {
			rdr = strings.NewReader("{}")
		}
		req, err := http.NewRequest(route.method, ts.URL+route.path, rdr)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		req.AddCookie(cookie)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("cross-origin %s %s = %d, want 403", route.method, route.path, res.StatusCode)
		}
	}

	// 2. Step-up MFA failure, expired actor session, nil clock, and org-book cap fail closed.
	baseNow := time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)
	curNow := baseNow
	userID := "11111111-1111-4111-8111-111111111111"
	orgID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	owner, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{UserID: userID, Assurance: erpwire.AAL1, ExpiresAt: baseNow.Add(time.Hour), FactorStateKnown: true},
		businessTestMembership(userID, orgID, erpwire.Owner), false, baseNow)
	if err != nil {
		t.Fatal(err)
	}
	rt := &daemonRuntime{now: func() time.Time { return curNow }}
	rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
		switch r.Header.Get("X-Test-Actor") {
		case "mfa-aal1":
			_, err := erpwire.BindActor(
				erpwire.VerifiedIdentity{UserID: userID, Assurance: erpwire.AAL1, ExpiresAt: baseNow.Add(time.Hour), FactorStateKnown: true, HasVerifiedFactor: true},
				businessTestMembership(userID, orgID, erpwire.Owner), false, baseNow)
			return r.Context(), erpwire.Actor{}, err
		case "owner":
			return r.Context(), owner, nil
		default:
			return r.Context(), erpwire.Actor{}, erpwire.ErrUnauthenticated
		}
	}
	routes := map[string]http.Handler{}
	registerHospitalRoutes(routes, rt, false)

	callWith := func(actor, method, path string, body string) (int, map[string]any) {
		t.Helper()
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set("X-Test-Actor", actor)
		rec := httptest.NewRecorder()
		routes[erpPath(path)].ServeHTTP(rec, req)
		var decoded map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &decoded)
		return rec.Code, decoded
	}

	for _, route := range hospitalRoutes {
		body := ""
		if route.method == http.MethodPost {
			body = "{}"
		}
		if code, res := callWith("mfa-aal1", route.method, route.path, body); code != http.StatusForbidden || res["error"] != "step_up_required" {
			t.Errorf("step-up %s %s = %d %v, want 403 step_up_required", route.method, route.path, code, res)
		}
	}

	curNow = baseNow.Add(2 * time.Hour)
	for _, route := range hospitalRoutes {
		body := ""
		if route.method == http.MethodPost {
			body = "{}"
		}
		if code, res := callWith("owner", route.method, route.path, body); code != http.StatusUnauthorized || res["error"] != "authentication_required" {
			t.Errorf("expired %s %s = %d %v, want 401 authentication_required", route.method, route.path, code, res)
		}
	}
	curNow = baseNow

	nilClockRoutes := map[string]http.Handler{}
	registerHospitalRoutes(nilClockRoutes, &daemonRuntime{}, false)
	for _, route := range hospitalRoutes {
		rec := httptest.NewRecorder()
		nilClockRoutes[route.path].ServeHTTP(rec, httptest.NewRequest(route.method, route.path, strings.NewReader("{}")))
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("nil clock %s = %d, want 503", route.path, rec.Code)
		}
	}

	// Org book capacity fails closed with 507 ledger_full.
	api := &hospitalAPI{rt: rt, books: make(map[string]*hospital.Book, maxHospitalOrgs)}
	for i := range maxHospitalOrgs {
		api.books[fmt.Sprintf("org-%d", i)] = hospital.NewBook()
	}
	ovReq := httptest.NewRequest(http.MethodGet, "/api/v2/hospital/overview", nil)
	ovReq.Header.Set("X-Test-Actor", "owner")
	ovRec := httptest.NewRecorder()
	api.handleOverview(ovRec, ovReq)
	if ovRec.Code != http.StatusInsufficientStorage {
		t.Errorf("capped overview = %d %s, want 507", ovRec.Code, ovRec.Body.String())
	}
	ingestBody := `{"batch":{"hospital_id":"DGH9","sending_app":"HIS","msg_control_id":"M1","business_date":"2026-12-21","charges":[{"txn_ref":"T1","encounter_ref":"AN1","cost_center":"ICU","payers":[{"payer_type":"SELF_PAY","amount_satang":100}]}]}}`
	inReq := httptest.NewRequest(http.MethodPost, "/api/v2/hospital/his-ingest", strings.NewReader(ingestBody))
	inReq.Header.Set("X-Test-Actor", "owner")
	inRec := httptest.NewRecorder()
	api.handleHISIngest(inRec, inReq)
	if inRec.Code != http.StatusInsufficientStorage {
		t.Errorf("capped ingest = %d %s, want 507", inRec.Code, inRec.Body.String())
	}
}

func TestHospitalRejectsUnsafeSatangAndScientificNotation(t *testing.T) {
	t.Parallel()
	call, _ := hospitalTestAPI(t, false, daemonEnv{})
	rawCall := func(path, payload string) int {
		t.Helper()
		// Decode JSON into generic map only to check raw strings via direct handler? Use httptest via custom setup:
		var body any
		dec := json.NewDecoder(strings.NewReader(payload))
		dec.UseNumber()
		if err := dec.Decode(&body); err != nil {
			t.Fatal(err)
		}
		code, _ := call("owner-a", http.MethodPost, path, body)
		return code
	}
	over := fmt.Sprintf("%d", hospital.MaxSatang+1)
	cases := []struct {
		name, path, body string
	}{
		{"ingest over MaxSatang", "/api/v2/hospital/his-ingest", `{"batch":{"hospital_id":"DGH9","sending_app":"HIS","msg_control_id":"M1","business_date":"2026-12-21","charges":[{"txn_ref":"T1","encounter_ref":"AN1","cost_center":"ICU","payers":[{"payer_type":"SELF_PAY","amount_satang":` + over + `}]}]}}`},
		{"ingest scientific", "/api/v2/hospital/his-ingest", `{"batch":{"hospital_id":"DGH9","sending_app":"HIS","msg_control_id":"M2","business_date":"2026-12-21","charges":[{"txn_ref":"T2","encounter_ref":"AN1","cost_center":"ICU","payers":[{"payer_type":"SELF_PAY","amount_satang":1e3}]}]}}`},
		{"df over MaxSatang", "/api/v2/hospital/df/calculate", `{"period":"2026-12","doctors":[{"doctor_ref":"DR-1","contracts":[{"income_type":"40(1)","fixed_satang":` + over + `}]}]}`},
		{"df scientific", "/api/v2/hospital/df/calculate", `{"period":"2026-12","doctors":[{"doctor_ref":"DR-1","contracts":[{"income_type":"40(1)","fixed_satang":1e3}]}]}`},
		{"vat over MaxSatang", "/api/v2/hospital/vat/apportion", `{"revenue":[{"class":"MEDICAL","amount_satang":` + over + `}],"common_input_vat_satang":1}`},
		{"vat scientific", "/api/v2/hospital/vat/apportion", `{"revenue":[{"class":"MEDICAL","amount_satang":1e3}],"common_input_vat_satang":1}`},
	}
	for _, c := range cases {
		if code := rawCall(c.path, c.body); code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", c.name, code)
		}
	}
}

func TestHospitalHandlersConcurrentRace(t *testing.T) {
	t.Parallel()
	call, _ := hospitalTestAPI(t, true, daemonEnv{})
	const workers = 16
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			if code, res := call("owner-a", http.MethodGet, "/api/v2/hospital/overview", nil); code != http.StatusOK || res["demo"] != true {
				t.Errorf("worker %d overview = %d", w, code)
			}
			ingest := map[string]any{"batch": map[string]any{
				"hospital_id": "DGH9", "sending_app": "HIS", "msg_control_id": fmt.Sprintf("RACE-%d", w), "business_date": "2026-12-21",
				"charges": []map[string]any{{"txn_ref": fmt.Sprintf("RACE-T%d", w), "encounter_ref": "AN-R1", "cost_center": "ICU",
					"payers": []map[string]any{{"payer_type": "SELF_PAY", "amount_satang": 1_000}}}},
			}}
			if code, res := call("accountant-a", http.MethodPost, "/api/v2/hospital/his-ingest", ingest); code != http.StatusOK || res["status"] != hospital.StatusPosted {
				t.Errorf("worker %d ingest = %d %v", w, code, res)
			}
			df := map[string]any{"period": "2026-12", "doctors": []map[string]any{{"doctor_ref": "DR-1", "contracts": []map[string]any{{
				"income_type": "40(6)", "tiers": []map[string]any{{"doctor_bps": 7000}},
				"lines": []map[string]any{{"encounter_ref": "AN1", "payer_type": "SELF_PAY", "fee_satang": 10_000, "collected": true}},
			}}}}}
			if code, _ := call("owner-a", http.MethodPost, "/api/v2/hospital/df/calculate", df); code != http.StatusOK {
				t.Errorf("worker %d df = %d", w, code)
			}
			vat := map[string]any{
				"revenue":                 []map[string]any{{"class": "MEDICAL", "amount_satang": 8_000}, {"class": "RETAIL", "amount_satang": 2_000}},
				"common_input_vat_satang": 1_000,
			}
			if code, _ := call("accountant-a", http.MethodPost, "/api/v2/hospital/vat/apportion", vat); code != http.StatusOK {
				t.Errorf("worker %d vat = %d", w, code)
			}
		}(w)
	}
	wg.Wait()
}

func TestHospitalScopedWritesAndOverview(t *testing.T) {
	t.Parallel()
	call, actors := hospitalTestAPI(t, false, daemonEnv{})
	user := actors["member-a"].UserID()
	keys := strings.Fields("hospital_finance:access hospital_finance:create mixed_vat:access mixed_vat:create longstay:access longstay:create")
	actor, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: user, Assurance: erpwire.AAL1, FactorStateKnown: true, ExpiresAt: erpTestNow.Add(time.Hour)}, erpwire.Membership{UserID: user, OrgID: actors["owner-a"].OrgID(), Role: erpwire.Member, Permissions: keys, RoleGrants: []erpwire.RoleGrant{{RoleKey: "accountant", Permissions: keys, SiteCodes: []string{"DGH9"}, DepartmentCodes: []string{"ICU"}}}}, false, erpTestNow)
	if err != nil {
		t.Fatal(err)
	}
	actors["scoped"] = actor
	batch := func(site, dept, ref string) map[string]any {
		return map[string]any{"batch": map[string]any{"hospital_id": site, "sending_app": "HIS", "msg_control_id": ref, "business_date": "2026-12-21", "charges": []map[string]any{{"txn_ref": ref, "encounter_ref": "E-1", "cost_center": dept, "payers": []map[string]any{{"payer_type": "SELF_PAY", "amount_satang": 100}}}}}}
	}
	ingest := func(user, site, dept, ref string, want int) map[string]any {
		t.Helper()
		status, r := call(user, "POST", "/api/v2/hospital/his-ingest", batch(site, dept, ref))
		if status != want {
			t.Fatalf("%s %s %s = %d %v", user, site, dept, status, r)
		}
		return r
	}
	ingest("scoped", "DGH1", "ICU", "OFFSITE", 403)
	ingest("scoped", "DGH9", "WARD5", "WRONGDEPT", 403)
	ingest("owner-a", "DGH1", "ICU", "A", 200)
	ingest("scoped", "DGH9", "ICU", "B", 200)
	code, ov := call("scoped", "GET", "/api/v2/hospital/overview", nil)
	if code != 200 || len(ov["entities"].([]any)) != 1 || hospitalInt(t, ov["consolidated"].(map[string]any)["receivable_satang"]) != 100 || ov["doctor_fees"] != nil || ov["pharmacy"] != nil {
		t.Fatalf("scoped overview = %d %v", code, ov)
	}
	if code, _ := call("scoped", "GET", "/api/v2/hospital/overview?entity_id=DGH1", nil); code != 403 {
		t.Fatalf("wrong entity = %d", code)
	}
	ingest("owner-a", "DGH9", "WARD5", "C", 200)
	if res := ingest("scoped", "DGH9", "ICU", "D", 200); res["gl_totals"] != nil || hospitalInt(t, res["tie_out"].(map[string]any)["his_net_satang"]) != 0 {
		t.Fatal("ingest exposed site totals")
	}
	reversed := map[string]any{"batch": map[string]any{"hospital_id": "DGH9", "sending_app": "HIS", "msg_control_id": "VOID", "business_date": "2026-12-21", "charges": []map[string]any{{"txn_ref": "VOID-C", "type": "VOID", "reverses_txn_ref": "C", "encounter_ref": "E-1", "cost_center": "ICU"}}}}
	if code, _ := call("scoped", "POST", "/api/v2/hospital/his-ingest", reversed); code != 403 {
		t.Fatalf("other department reversal = %d", code)
	}
	for _, tc := range []struct {
		path string
		body any
	}{{"vat/periods", map[string]any{"Branch": "00001"}}, {"longstay/contracts", map[string]any{}}} {
		if code, _ := call("scoped", "POST", "/api/v2/hospital/"+tc.path, tc.body); code != 403 {
			t.Fatalf("%s outside site = %d", tc.path, code)
		}
	}
}
