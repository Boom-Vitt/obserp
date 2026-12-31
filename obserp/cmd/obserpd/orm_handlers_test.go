package main

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

func TestDynamicORMHTTPFailClosedAndRoleGates(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: &daemonEnv{Hospital: "1"}})
	client := &http.Client{Timeout: 10 * time.Second}

	for _, ep := range []struct{ method, path string }{
		{http.MethodGet, "/api/v2/orm/models"},
		{http.MethodPost, "/api/v2/orm/models"},
		{http.MethodPost, "/api/v2/orm/models/fields"},
		{http.MethodPost, "/api/v2/orm/templates/install"},
		{http.MethodPost, "/api/v2/orm/records/search"},
		{http.MethodPost, "/api/v2/orm/records/group"},
		{http.MethodPost, "/api/v2/orm/records"},
		{http.MethodDelete, "/api/v2/orm/records?model=x_biomed_calibration&id=CAL-1"},
		{http.MethodGet, "/api/v2/orm/audit"},
	} {
		status, _, raw := hospitalCall(t, ts, nil, ep.method, ep.path, nil)
		if status != http.StatusUnauthorized {
			t.Fatalf("%s %s without session = %d (%s), want 401", ep.method, ep.path, status, raw)
		}
	}

	hash, err := nativeauth.HashPasswordArgon2id("Member-ORM-2026!")
	if err != nil {
		t.Fatal(err)
	}
	memberID := uuid.NewString()
	rt.memAuth.AddUser(nativeauth.UserRecord{
		ID: memberID, Email: "member-orm@creamledger.local", EncryptedPass: hash,
	}, fixtureMembership{
		UserID: memberID, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: erpwire.Member,
	}, nil, nil)
	mRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email": "member-orm@creamledger.local", "password": "Member-ORM-2026!",
	}, nil)
	mCookie := findSessionCookie(mRes, kernel.DefaultCookieName)
	_ = mRes.Body.Close()
	if mCookie == nil {
		t.Fatal("member login failed")
	}

	// Member cannot create models, add fields, install templates, or read audit logs.
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/api/v2/orm/models", map[string]any{"model_key": "x_test", "label_en": "Test", "module": "custom"}},
		{http.MethodPost, "/api/v2/orm/models/fields", map[string]any{"model_key": "x_biomed_calibration", "field_key": "note", "label_en": "Note", "field_type": "text"}},
		{http.MethodPost, "/api/v2/orm/templates/install", map[string]any{"template_id": "hospital_biomed_calibration"}},
		{http.MethodGet, "/api/v2/orm/audit", nil},
	} {
		status, _, raw := hospitalCall(t, ts, mCookie, tc.method, tc.path, tc.body)
		if status != http.StatusForbidden {
			t.Fatalf("member %s %s = %d (%s), want 403", tc.method, tc.path, status, raw)
		}
	}

	// Member cannot read a model restricted to profit:view (x_payer_claim_tracker) or write inventory:manage (x_biomed_calibration).
	statusSearch, _, rawSearch := hospitalCall(t, ts, mCookie, http.MethodPost, "/api/v2/orm/records/search", map[string]any{"model_key": "x_payer_claim_tracker"})
	if statusSearch != http.StatusForbidden {
		t.Fatalf("member search profit:view model = %d (%s), want 403", statusSearch, rawSearch)
	}
	statusWrite, _, rawWrite := hospitalCall(t, ts, mCookie, http.MethodPost, "/api/v2/orm/records", map[string]any{
		"model_key": "x_biomed_calibration",
		"data":      map[string]any{"asset_code": "X", "department": "ICU", "next_cal_date": "2026-12-30"},
	})
	if statusWrite != http.StatusForbidden {
		t.Fatalf("member write inventory:manage model = %d (%s), want 403", statusWrite, rawWrite)
	}
}

func TestDynamicORMEndToEndCRUDZeroPHIRetryAndTenantIsolation(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: &daemonEnv{Hospital: "1"}})
	client := &http.Client{Timeout: 10 * time.Second}
	ownerCookie := loginFixtureDaemon(t, ts, client)

	// 1. Models list includes starter templates & seeded demo models.
	st, _, rawModels := hospitalCall(t, ts, ownerCookie, http.MethodGet, "/api/v2/orm/models", nil)
	if st != http.StatusOK || !strings.Contains(rawModels, `"x_biomed_calibration"`) || !strings.Contains(rawModels, `"hospital_biomed_calibration"`) {
		t.Fatalf("GET /api/v2/orm/models = %d (%s)", st, rawModels)
	}

	// 2. Refuse PHI field on Zero-PHI model.
	stPHI, parsedPHI, rawPHI := hospitalCall(t, ts, ownerCookie, http.MethodPost, "/api/v2/orm/models/fields", map[string]any{
		"model_key":  "x_biomed_calibration",
		"field_key":  "patient_name",
		"label_en":   "Patient Name",
		"field_type": "text",
	})
	if stPHI != http.StatusBadRequest || parsedPHI["error"] != "zero_phi_guard" {
		t.Fatalf("expected 400 zero_phi_guard, got %d %s", stPHI, rawPHI)
	}

	// 3. Add a custom non-PHI field + create record with computed satang VAT -> verify integer math.
	stAddField, _, rawAddField := hospitalCall(t, ts, ownerCookie, http.MethodPost, "/api/v2/orm/models/fields", map[string]any{
		"model_key":  "x_biomed_calibration",
		"field_key":  "ward_code",
		"label_en":   "Ward Code",
		"label_th":   "รหัสหอผู้ป่วย",
		"field_type": "text",
		"sort_order": 90,
	})
	if stAddField != http.StatusOK || !strings.Contains(rawAddField, `"ward_code"`) {
		t.Fatalf("POST /api/v2/orm/models/fields = %d %s", stAddField, rawAddField)
	}

	stCreate, created, rawCreate := hospitalCall(t, ts, ownerCookie, http.MethodPost, "/api/v2/orm/records", map[string]any{
		"model_key":  "x_biomed_calibration",
		"id":         "CAL-OR-200",
		"target_ref": "FA-ANES-02",
		"data": map[string]any{
			"asset_code":      "FA-ANES-02",
			"department":      "OR",
			"next_cal_date":   "2026-12-29",
			"cal_cost_satang": 100000,
			"ward_code":       "OR-3",
		},
	})
	if stCreate != http.StatusOK {
		t.Fatalf("POST /api/v2/orm/records = %d %s", stCreate, rawCreate)
	}
	erpAllIntegers(t, rawCreate)
	rec := created["record"].(map[string]any)
	comp := rec["computed"].(map[string]any)
	if hospitalInt(t, comp["vat_satang"]) != 7000 || hospitalInt(t, comp["total_satang"]) != 107000 {
		t.Fatalf("unexpected computed satang: %v", comp)
	}

	// 4. Stale expected_revision triggers 409 Conflict.
	stConf, parsedConf, _ := hospitalCall(t, ts, ownerCookie, http.MethodPost, "/api/v2/orm/records", map[string]any{
		"model_key":         "x_biomed_calibration",
		"id":                "CAL-OR-200",
		"expected_revision": 9,
		"data":              map[string]any{"ward_code": "OR-4"},
	})
	if stConf != http.StatusConflict || parsedConf["error"] != "revision_conflict" {
		t.Fatalf("expected 409 revision_conflict, got %d %v", stConf, parsedConf)
	}

	// 5. Group (read_group) returns exact satang totals.
	stGrp, _, rawGrp := hospitalCall(t, ts, ownerCookie, http.MethodPost, "/api/v2/orm/records/group", map[string]any{
		"model_key":  "x_biomed_calibration",
		"group_by":   "department",
		"agg_fields": []string{"cal_cost_satang", "total_satang"},
	})
	if stGrp != http.StatusOK || !strings.Contains(rawGrp, `"OR"`) {
		t.Fatalf("POST /api/v2/orm/records/group = %d %s", stGrp, rawGrp)
	}
	erpAllIntegers(t, rawGrp)

	// 6. Foreign org does not see CAL-OR-200.
	fHash, _ := nativeauth.HashPasswordArgon2id("Foreign-ORM-2026!")
	foreignID := uuid.NewString()
	foreignOrg := uuid.NewString()
	rt.memAuth.AddUser(nativeauth.UserRecord{
		ID: foreignID, Email: "foreign-orm@creamledger.local", EncryptedPass: fHash,
	}, fixtureMembership{
		UserID: foreignID, OrgID: foreignOrg, OrgName: "Other Clinic", Role: erpwire.Owner,
	}, nil, nil)
	fLogin := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email": "foreign-orm@creamledger.local", "password": "Foreign-ORM-2026!",
	}, nil)
	fCookie := findSessionCookie(fLogin, kernel.DefaultCookieName)
	_ = fLogin.Body.Close()
	stFor, _, rawFor := hospitalCall(t, ts, fCookie, http.MethodPost, "/api/v2/orm/records/search", map[string]any{
		"model_key": "x_biomed_calibration",
	})
	if stFor != http.StatusOK || strings.Contains(rawFor, "CAL-OR-200") {
		t.Fatalf("cross-org isolation breach: %d %s", stFor, rawFor)
	}

	// 7. Archive CAL-OR-200 & confirm audit + AI tool get_dynamic_orm_overview work.
	stArch, _, rawArch := hospitalCall(t, ts, ownerCookie, http.MethodDelete, "/api/v2/orm/records?model=x_biomed_calibration&id=CAL-OR-200&expected_revision=1", nil)
	if stArch != http.StatusOK {
		t.Fatalf("DELETE /api/v2/orm/records = %d %s", stArch, rawArch)
	}
	stAudit, _, rawAudit := hospitalCall(t, ts, ownerCookie, http.MethodGet, "/api/v2/orm/audit?model=x_biomed_calibration&limit=10", nil)
	if stAudit != http.StatusOK || !strings.Contains(rawAudit, `"record_archive"`) {
		t.Fatalf("GET /api/v2/orm/audit = %d %s", stAudit, rawAudit)
	}

	ownerActor := mustFrontierActor(t, uuid.NewString(), fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	var tracker agent.TaintTracker
	toolRes, _, _, okTool := rt.executeAgentTool(t.Context(), nil, ownerActor, &tracker, nil, time.Now(), "get_dynamic_orm_overview", `{}`)
	if !okTool || !strings.Contains(toolRes, `"x_biomed_calibration"`) {
		t.Fatalf("get_dynamic_orm_overview failed: ok=%v res=%s", okTool, toolRes)
	}
}
