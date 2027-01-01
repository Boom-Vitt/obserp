package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/dynorm"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestHospitalModuleHiddenByDefault(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{})
	client := &http.Client{Timeout: 5 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)

	// Session reports hospital: false by default.
	sess := getJSONMap(t, client, ts, "/api/auth/session", cookie)
	if sess["hospital"] != false {
		t.Fatalf("default session hospital = %v, want false", sess["hospital"])
	}

	// Hospital and clinic routes fail closed with 404 hospital_module_off before auth.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v2/hospital/overview"},
		{http.MethodPost, "/api/v2/hospital/his-ingest"},
		{http.MethodGet, "/api/v2/commercial/clinic"},
		{http.MethodGet, "/api/v2/commercial/clinic/charts"},
	} {
		for _, c := range []*http.Cookie{nil, cookie} {
			res := doSameOriginReq(t, client, tc.method, ts.URL, tc.path, nil, c)
			raw := string(readAllClose(t, res))
			if res.StatusCode != http.StatusNotFound || !strings.Contains(raw, `"code":"hospital_module_off"`) {
				t.Errorf("%s %s (auth=%v) = %d %s, want 404 hospital_module_off", tc.method, tc.path, c != nil, res.StatusCode, raw)
			}
		}
	}

	// Hospital AI tools are omitted and refused even for an owner with all grants.
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	offered := rt.availableAgentToolNames(t.Context(), nil, owner)
	for name := range hospitalAgentTools {
		if slices.Contains(offered, name) {
			t.Errorf("hospital tool %s offered while module is off", name)
		}
		var tracker agent.TaintTracker
		if res, reason, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, time.Now(), name, `{}`); ok || reason != "role_unauthorized" {
			t.Errorf("hospital tool %s executed while off: ok=%v reason=%q res=%s", name, ok, reason, res)
		}
	}

	// Studio omits hospital models, templates, modules, and targets, and refuses hospital template install.
	st, _, rawModels := hospitalCall(t, ts, cookie, http.MethodGet, "/api/v2/orm/models", nil)
	if st != http.StatusOK || strings.Contains(rawModels, `"hospital_biomed_calibration"`) || strings.Contains(rawModels, `"x_biomed_calibration"`) || strings.Contains(rawModels, `"hospital"`) {
		t.Errorf("GET /api/v2/orm/models leaked hospital entries: %d %s", st, rawModels)
	}
	stInst, _, rawInst := hospitalCall(t, ts, cookie, http.MethodPost, "/api/v2/orm/templates/install", map[string]any{"template_id": "hospital_biomed_calibration"})
	if stInst != http.StatusNotFound {
		t.Errorf("install hospital template while off = %d %s, want 404", stInst, rawInst)
	}
	// Studio write, field, record search, and audit endpoints also fail closed for hospital models and targets.
	if st, _, raw := hospitalCall(t, ts, cookie, http.MethodPost, "/api/v2/orm/models", map[string]any{
		"model_key": "x_custom_hosp", "label_en": "Custom", "label_th": "กำหนดเอง", "module": "hospital",
	}); st != http.StatusBadRequest || !strings.Contains(raw, `"hospital_module_off"`) {
		t.Errorf("POST /api/v2/orm/models hospital module = %d %s, want 400 hospital_module_off", st, raw)
	}
	if st, _, raw := hospitalCall(t, ts, cookie, http.MethodPost, "/api/v2/orm/models", map[string]any{
		"model_key": "x_custom_link", "label_en": "Custom", "label_th": "กำหนดเอง", "module": "custom", "extends_target": "doctor_fees",
	}); st != http.StatusBadRequest || !strings.Contains(raw, `"hospital_module_off"`) {
		t.Errorf("POST /api/v2/orm/models hospital extends_target = %d %s, want 400 hospital_module_off", st, raw)
	}
	if st, _, raw := hospitalCall(t, ts, cookie, http.MethodPost, "/api/v2/orm/models", map[string]any{
		"model_key": "x_biomed_calibration", "label_en": "Biomed", "label_th": "เครื่องมือ", "module": "custom",
	}); st != http.StatusNotFound {
		t.Errorf("POST /api/v2/orm/models hidden hospital model_key = %d %s, want 404", st, raw)
	}
	if st, _, raw := hospitalCall(t, ts, cookie, http.MethodPost, "/api/v2/orm/models/fields", map[string]any{
		"model_key": "x_biomed_calibration", "field_key": "note", "label_en": "Note", "field_type": "text",
	}); st != http.StatusNotFound {
		t.Errorf("POST /api/v2/orm/models/fields hidden hospital model = %d %s, want 404", st, raw)
	}
	if st, _, raw := hospitalCall(t, ts, cookie, http.MethodPost, "/api/v2/orm/records/search", map[string]any{
		"model_key": "x_biomed_calibration",
	}); st != http.StatusNotFound {
		t.Errorf("POST /api/v2/orm/records/search hidden hospital model = %d %s, want 404", st, raw)
	}
	if st, _, raw := hospitalCall(t, ts, cookie, http.MethodGet, "/api/v2/orm/audit?model=x_biomed_calibration", nil); st != http.StatusNotFound {
		t.Errorf("GET /api/v2/orm/audit?model=x_biomed_calibration = %d %s, want 404", st, raw)
	}
	if st, _, raw := hospitalCall(t, ts, cookie, http.MethodGet, "/api/v2/orm/audit", nil); st != http.StatusOK || strings.Contains(raw, `"x_biomed_calibration"`) {
		t.Errorf("GET /api/v2/orm/audit leaked hidden hospital model: %d %s", st, raw)
	}
	// Hidden changes do not use up the limit: one visible change still shows under newer hidden ones.
	studio, err := rt.dynamicORM.store(t.Context(), fixtureOrgID)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []dynorm.ModelUpsert{
		{ModelKey: "x_visible_note", LabelEN: "Visible note"},
		{ModelKey: "x_linked_fee", LabelEN: "Linked fee", ExtendsTarget: "doctor_fees"},
	} {
		if _, err := studio.UpsertModel(t.Context(), m, fixtureUserID, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := studio.ArchiveRecord(t.Context(), "x_biomed_calibration", "CAL-ICU-001", fixtureUserID, 0, time.Now()); err != nil {
		t.Fatal(err)
	}
	st, history, raw := hospitalCall(t, ts, cookie, http.MethodGet, "/api/v2/orm/audit?limit=1", nil)
	if items, _ := history["items"].([]any); st != http.StatusOK || len(items) != 1 || !strings.Contains(raw, `"x_visible_note"`) {
		t.Errorf("GET /api/v2/orm/audit?limit=1 under newer hidden changes = %d %s, want the x_visible_note change", st, raw)
	}

	// Tax withholding skips hospital doctor-fee / mixed-VAT books when off and validates period.
	if st, _, raw := hospitalCall(t, ts, cookie, http.MethodGet, "/api/v2/erp/tax/withholding?period=2026-12", nil); st != http.StatusOK || strings.Contains(raw, `"40(6)"`) || !strings.Contains(raw, `"pp30":[]`) {
		t.Errorf("GET /api/v2/erp/tax/withholding while off = %d %s, want 200 without hospital certificates/pp30", st, raw)
	}
	if st, _, raw := hospitalCall(t, ts, cookie, http.MethodGet, "/api/v2/erp/tax/withholding?period=bad", nil); st != http.StatusBadRequest {
		t.Errorf("GET /api/v2/erp/tax/withholding invalid period = %d %s, want 400", st, raw)
	}
	if st, _, raw := hospitalCall(t, ts, cookie, http.MethodGet, "/api/v2/erp/tax/withholding?period=1999-12", nil); st != http.StatusBadRequest {
		t.Errorf("GET /api/v2/erp/tax/withholding out-of-range period = %d %s, want 400", st, raw)
	}
	// Doctor-fee access alone opens the report only while the module is on.
	withholdingForDoctorFees := func(rt *daemonRuntime, ts *httptest.Server, want int) {
		t.Helper()
		addBotTestMember(t, rt, "fees-only@hosp.local", "Fees-Only-2026!", "fee_clerk", []string{"doctor_fees:access"})
		feesCookie := loginUserForFrontier(t, client, ts.URL, "fees-only@hosp.local", "Fees-Only-2026!")
		if st, _, raw := hospitalCall(t, ts, feesCookie, http.MethodGet, "/api/v2/erp/tax/withholding?period=2026-12", nil); st != want {
			t.Errorf("GET /api/v2/erp/tax/withholding for doctor_fees:access-only = %d %s, want %d", st, raw, want)
		}
	}
	withholdingForDoctorFees(rt, ts, http.StatusForbidden)

	// Conversions refuse longstay reads and writes while off.
	if st, _, raw := hospitalCall(t, ts, cookie, http.MethodGet, "/api/v2/erp/conversions?kind=longstay&id=00000000-0000-4000-8000-000000000001", nil); st != http.StatusNotFound || !strings.Contains(raw, `"hospital_module_off"`) {
		t.Errorf("GET /api/v2/erp/conversions longstay = %d %s, want 404 hospital_module_off", st, raw)
	}
	if st, _, raw := hospitalCall(t, ts, cookie, http.MethodPost, "/api/v2/erp/conversions", map[string]any{
		"source_type": "quote", "source_id": "00000000-0000-4000-8000-000000000001", "target": "longstay",
	}); st != http.StatusNotFound || !strings.Contains(raw, `"hospital_module_off"`) {
		t.Errorf("POST /api/v2/erp/conversions longstay = %d %s, want 404 hospital_module_off", st, raw)
	}

	// A clinic:access-only member gets 403 on hub-summary when hospital is off (does not leak appointments_today).
	addBotTestMember(t, rt, "clinic-only@hosp.local", "Clinic-Only-2026!", "clinic_staff", []string{"clinic:access"})
	clinicCookie := loginUserForFrontier(t, client, ts.URL, "clinic-only@hosp.local", "Clinic-Only-2026!")
	if st, _, raw := hospitalCall(t, ts, clinicCookie, http.MethodGet, "/api/v2/erp/hub-summary", nil); st != http.StatusForbidden {
		t.Errorf("GET /api/v2/erp/hub-summary for clinic:access-only while off = %d %s, want 403", st, raw)
	}

	// Discharge workflow is hidden from lists and refused by key while hospital is off.
	store := &workflowStore{answer: `{"workflows":[{"key":"discharge"},{"key":"leave"}],"paused":[{"key":"discharge"}]}`}
	actor := businessTestActor(t, "ward_nurse", workflowTestID, workflowTestOrg, "work:access notifications:access")
	wfRT := &daemonRuntime{erpStore: store, actorResolver: func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), actor, nil
	}}
	wfRoutes := map[string]http.Handler{}
	wfRT.registerWorkflowRoutes(wfRoutes, func() time.Time { return erpTestNow })
	rec := httptest.NewRecorder()
	wfRoutes["/api/v2/workflow/setup"].ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/workflow/setup", nil))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"discharge"`) || !strings.Contains(rec.Body.String(), `"leave"`) {
		t.Errorf("GET /api/v2/workflow/setup = %d %s, want discharge stripped and leave kept", rec.Code, rec.Body.String())
	}
	recRefuse := httptest.NewRecorder()
	wfRoutes["/api/v2/workflow/cases"].ServeHTTP(recRefuse, httptest.NewRequest(http.MethodPost, "/api/v2/workflow/cases",
		strings.NewReader(`{"key":"discharge","reference":"AN-67/001","site_code":"DGH1","event_key":"e1","facts":{"insured":true}}`)))
	if recRefuse.Code != http.StatusNotFound || !strings.Contains(recRefuse.Body.String(), `"work_not_found"`) {
		t.Errorf("POST /api/v2/workflow/cases discharge while off = %d %s, want 404 work_not_found", recRefuse.Code, recRefuse.Body.String())
	}

	// Explicit Hospital: "1" turns the session flag back on.
	rtOn, tsOn := startBoundTestDaemon(t, daemonConfig{Env: &daemonEnv{Hospital: "1"}})
	withholdingForDoctorFees(rtOn, tsOn, http.StatusOK)
	cookieOn := loginFixtureDaemon(t, tsOn, client)
	var sessOn map[string]any
	resOn := doSameOriginReq(t, client, http.MethodGet, tsOn.URL, "/api/auth/session", nil, cookieOn)
	if err := json.Unmarshal(readAllClose(t, resOn), &sessOn); err != nil || sessOn["hospital"] != true {
		t.Fatalf("enabled session hospital = %v (%v), want true", sessOn["hospital"], err)
	}
}
