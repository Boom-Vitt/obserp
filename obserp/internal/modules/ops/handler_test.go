package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

type stubOpsStore struct {
	rows    map[string][]erpwire.Row
	rpc     string
	rpcArgs erpwire.Row
	queries map[string]erpwire.Select
}

func (s *stubOpsStore) Read(_ context.Context, _ erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return fn(&stubOpsTx{store: s})
}

type stubOpsTx struct{ store *stubOpsStore }

func (tx *stubOpsTx) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
	if tx.store.queries == nil {
		tx.store.queries = map[string]erpwire.Select{}
	}
	tx.store.queries[q.Table] = q
	rows := tx.store.rows[q.Table]
	total := int64(len(rows))
	return erpwire.Selection{Rows: rows, Total: &total}, nil
}

func (tx *stubOpsTx) ReadRPC(_ context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	tx.store.rpc, tx.store.rpcArgs = name, args
	return json.RawMessage(`{"status":"healthy"}`), nil
}

func makeOpsActor(t *testing.T, now time.Time, role erpwire.Role, perms []string) erpwire.Actor {
	t.Helper()
	a, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{
			UserID:           "11111111-1111-4111-8111-111111111111",
			Assurance:        erpwire.AAL2,
			ExpiresAt:        now.Add(time.Hour),
			FactorStateKnown: true,
		},
		erpwire.Membership{
			UserID:      "11111111-1111-4111-8111-111111111111",
			OrgID:       "22222222-2222-4222-8222-222222222222",
			Role:        role,
			Permissions: perms,
		},
		false,
		now,
	)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestOpsRoutesAndHR773Redaction(t *testing.T) {
	now := time.Date(2026, 11, 25, 3, 0, 0, 0, time.UTC)
	store := &stubOpsStore{
		rows: map[string][]erpwire.Row{
			"inventory_items": {{"id": "i1", "sku": "BEAN-01", "qty_on_hand": 40}},
			"products":        {{"id": "pr1", "sku": "ROAST-01", "unit_price_satang": int64(32000)}},
			"warehouses":      {{"id": "w1", "code": "BKK-01", "name": "Bangkok Central"}},
			"requisitions":    {{"id": "r1", "req_no": "REQ-001", "status": "approved"}},
			"employees": {{
				"id":            "e1",
				"employee_code": "EMP-001",
				"full_name":     "Nattapong",
				"department":    "Finance",
				"national_id":   "1100700112233",
				"tax_id":        "3100700998877",
				"bank_account":  "098-7-65432-1",
			}},
			"payroll_runs": {{"id": "py1", "period": "2026-11", "gross_satang": int64(15000000), "wht_satang": int64(450000), "net_satang": int64(14550000)}},
			"org_units":    {{"id": "ou1", "name": "HQ"}},
		},
	}

	member := makeOpsActor(t, now, erpwire.Member, []string{"hr:access"})
	admin := makeOpsActor(t, now, erpwire.Admin, []string{"hr:access", "payroll:access", "requisitions:access", "requisitions:create"})

	hMember := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), member, nil
	}, func() time.Time { return now })

	// 1. hr:access alone (the accountant, credentialing) is refused at the route, not answered with an empty list.
	hrRec := httptest.NewRecorder()
	hMember.ServeHTTP(hrRec, httptest.NewRequest(http.MethodGet, "/api/v2/ops/hr", nil))
	if hrRec.Code != http.StatusForbidden || strings.Contains(hrRec.Body.String(), "EMP-001") {
		t.Fatalf("hr:access-only GET ops/hr = %d %s, want 403", hrRec.Code, hrRec.Body.String())
	}

	// 2. HR staff and the admin list employees, and the directory carries no identity or bank key at all.
	hrStaff := makeOpsActor(t, now, erpwire.Member, []string{"hr:access", "hr:edit"})
	hAdmin := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), admin, nil
	}, func() time.Time { return now })
	hStaff := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), hrStaff, nil
	}, func() time.Time { return now })
	for name, h := range map[string]*Handler{"admin": hAdmin, "hr staff": hStaff} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/ops/hr", nil))
		var page struct{ Items []map[string]any }
		if err := json.Unmarshal(rec.Body.Bytes(), &page); rec.Code != http.StatusOK || err != nil || len(page.Items) != 1 {
			t.Fatalf("%s GET ops/hr = %d %s", name, rec.Code, rec.Body.String())
		}
		for _, key := range []string{"national_id", "tax_id", "bank_account", "national_id_masked", "tax_id_masked", "bank_account_masked"} {
			if _, ok := page.Items[0][key]; ok {
				t.Fatalf("%s directory row carries %q: %s", name, key, rec.Body.String())
			}
		}
		if cols := store.queries["employees"].Columns; slices.ContainsFunc(cols, func(c string) bool { return c == "national_id" || c == "tax_id" || c == "bank_account" }) {
			t.Fatalf("directory selects %v", cols)
		}
	}

	payRec := httptest.NewRecorder()
	hAdmin.ServeHTTP(payRec, httptest.NewRequest(http.MethodGet, "/api/v2/ops/payroll", nil))
	if payRec.Code != http.StatusOK || !strings.Contains(payRec.Body.String(), `"net_baht":"145500.00"`) {
		t.Fatalf("payroll failed satang formatting: code=%d body=%s", payRec.Code, payRec.Body.String())
	}
	if order := store.queries["payroll_runs"].Order; len(order) != 1 || order[0] != (erpwire.Order{Column: "period", Descending: true}) {
		t.Fatalf("payroll runs must list the newest period first, order=%+v", order)
	}
	// The staff list reads in code order (HDG-002, HDG-003, ...), not in storage order.
	if order := store.queries["employees"].Order; len(order) != 2 || order[0] != (erpwire.Order{Column: "employee_code"}) || order[1] != (erpwire.Order{Column: "id"}) {
		t.Fatalf("staff must list by employee code, order=%+v", order)
	}

	setRec := httptest.NewRecorder()
	hAdmin.ServeHTTP(setRec, httptest.NewRequest(http.MethodGet, "/api/v2/ops/settings", nil))
	if setRec.Code != http.StatusOK || !strings.Contains(setRec.Body.String(), `"healthy"`) {
		t.Fatalf("settings RPC failed: code=%d body=%s", setRec.Code, setRec.Body.String())
	}

	// ReadStore-only handler fails closed on POST writes.
	roPost := httptest.NewRecorder()
	hAdmin.ServeHTTP(roPost, httptest.NewRequest(http.MethodPost, "/api/v2/ops/requisitions", bytes.NewBufferString(`{"req_no":"REQ-RO","department":"Ops","requested_by":"Ton"}`)))
	if roPost.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on ReadStore-only POST, got %d", roPost.Code)
	}
}

type stubRWOpsStore struct {
	mu         sync.RWMutex
	nextID     int
	writeCalls atomic.Int64
	rows       map[string][]erpwire.Row
}

func (s *stubRWOpsStore) Read(_ context.Context, _ erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return fn(&stubRWOpsTx{store: s})
}

func (s *stubRWOpsStore) Write(_ context.Context, _ erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	s.writeCalls.Add(1)
	return fn(&stubRWOpsTx{store: s})
}

type stubRWOpsTx struct{ store *stubRWOpsStore }

func (tx *stubRWOpsTx) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
	tx.store.mu.RLock()
	defer tx.store.mu.RUnlock()
	src := tx.store.rows[q.Table]
	filtered := make([]erpwire.Row, 0, len(src))
	for _, row := range src {
		ok := true
		for _, p := range q.Where {
			if p.Op == erpwire.Equal && fmt.Sprint(row[p.Column]) != fmt.Sprint(p.Value) {
				ok = false
				break
			}
		}
		if ok {
			filtered = append(filtered, row)
		}
	}
	total := int64(len(filtered))
	return erpwire.Selection{Rows: filtered, Total: &total}, nil
}

func (tx *stubRWOpsTx) ReadRPC(_ context.Context, _ string, _ erpwire.Row) (json.RawMessage, error) {
	return json.RawMessage(`{"status":"healthy"}`), nil
}

func (tx *stubRWOpsTx) Command(_ context.Context, _ string, _ erpwire.Row) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (tx *stubRWOpsTx) Insert(_ context.Context, ins erpwire.Insert) ([]erpwire.Row, error) {
	tx.store.mu.Lock()
	defer tx.store.mu.Unlock()
	if tx.store.rows == nil {
		tx.store.rows = make(map[string][]erpwire.Row)
	}
	out := make([]erpwire.Row, 0, len(ins.Rows))
	for _, src := range ins.Rows {
		tx.store.nextID++
		row := make(erpwire.Row, len(src)+1)
		for k, v := range src {
			row[k] = v
		}
		row["id"] = fmt.Sprintf("o0000000-0000-4000-8000-%012d", tx.store.nextID)
		tx.store.rows[ins.Table] = append(tx.store.rows[ins.Table], row)
		out = append(out, row)
	}
	return out, nil
}

func (tx *stubRWOpsTx) Update(context.Context, string, erpwire.Row, []erpwire.Predicate, []string) ([]erpwire.Row, error) {
	return nil, nil
}

func (tx *stubRWOpsTx) Delete(context.Context, string, []erpwire.Predicate, []string) ([]erpwire.Row, error) {
	return nil, nil
}

func makeOpsOrgActor(t *testing.T, now time.Time, orgID string, role erpwire.Role, permissions ...string) erpwire.Actor {
	t.Helper()
	a, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{
			UserID:           "11111111-1111-4111-8111-111111111111",
			Assurance:        erpwire.AAL2,
			ExpiresAt:        now.Add(time.Hour),
			FactorStateKnown: true,
		},
		erpwire.Membership{
			UserID:      "11111111-1111-4111-8111-111111111111",
			OrgID:       orgID,
			Role:        role,
			Permissions: permissions,
		},
		false,
		now,
	)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestOpsRequisitionsPostAuthIsolationAndRace(t *testing.T) {
	now := time.Date(2026, 11, 25, 3, 0, 0, 0, time.UTC)
	orgA := "22222222-2222-4222-8222-222222222222"
	orgB := "33333333-3333-4333-8333-333333333333"
	store := &stubRWOpsStore{}
	actorA := makeOpsOrgActor(t, now, orgA, erpwire.Member, "requisitions:access", "requisitions:create")
	actorB := makeOpsOrgActor(t, now, orgB, erpwire.Admin, "requisitions:access")

	hA := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), actorA, nil
	}, func() time.Time { return now })
	hB := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), actorB, nil
	}, func() time.Time { return now })

	// 1. Valid POST creates requisition scoped to actorA's org with status pending.
	rec := httptest.NewRecorder()
	hA.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v2/ops/requisitions", bytes.NewBufferString(`{"req_no":"REQ-2026-091","department":"Roastery","requested_by":"Ton"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST requisition code=%d body=%s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"req_no":"REQ-2026-091"`, `"department":"Roastery"`, `"status":"pending"`, `"requested_by":"Ton"`, orgA} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("POST requisition missing %s in %s", want, rec.Body.String())
		}
	}

	// 2. Cross-tenant org_id isolation.
	getB := httptest.NewRecorder()
	hB.ServeHTTP(getB, httptest.NewRequest(http.MethodGet, "/api/v2/ops/requisitions", nil))
	if getB.Code != http.StatusOK || strings.Contains(getB.Body.String(), "REQ-2026-091") {
		t.Fatalf("cross-tenant requisition leaked to orgB: code=%d body=%s", getB.Code, getB.Body.String())
	}
	smuggle := httptest.NewRecorder()
	hA.ServeHTTP(smuggle, httptest.NewRequest(http.MethodPost, "/api/v2/ops/requisitions", bytes.NewBufferString(`{"req_no":"REQ-X","department":"Ops","requested_by":"Ton","org_id":"`+orgB+`"}`)))
	if smuggle.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting client org_id, got %d", smuggle.Code)
	}

	// 3. 403 without record:write (viewer role / step-up required) never invokes store.Write.
	beforeWrites := store.writeCalls.Load()
	hNoWrite := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		_, err := erpwire.BindActor(
			erpwire.VerifiedIdentity{UserID: actorA.UserID(), Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true},
			erpwire.Membership{UserID: actorA.UserID(), OrgID: orgA, Role: erpwire.Role("viewer")},
			false,
			now,
		)
		return r.Context(), erpwire.Actor{}, err
	}, func() time.Time { return now })
	forbRec := httptest.NewRecorder()
	hNoWrite.ServeHTTP(forbRec, httptest.NewRequest(http.MethodPost, "/api/v2/ops/requisitions", bytes.NewBufferString(`{"req_no":"REQ-DENIED","department":"Ops","requested_by":"Ton"}`)))
	if forbRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without record:write, got %d", forbRec.Code)
	}

	// 4. Input validation rejections.
	for _, badBody := range []string{
		`{"req_no":"","department":"Ops","requested_by":"Ton"}`,
		`{"req_no":"REQ-1","department":"","requested_by":"Ton"}`,
		`{"req_no":"REQ-1","department":"Ops","requested_by":""}`,
		`{"req_no":"REQ-1\tX","department":"Ops","requested_by":"Ton"}`,
		`{"req_no":"REQ-1","department":"Ops","requested_by":"Ton","extra":1}`,
	} {
		badRec := httptest.NewRecorder()
		hA.ServeHTTP(badRec, httptest.NewRequest(http.MethodPost, "/api/v2/ops/requisitions", bytes.NewBufferString(badBody)))
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %q, got %d body=%s", badBody, badRec.Code, badRec.Body.String())
		}
	}
	if store.writeCalls.Load() != beforeWrites {
		t.Fatalf("rejected POSTs reached store.Write: before=%d after=%d", beforeWrites, store.writeCalls.Load())
	}

	// 5. Concurrent -race stress across Org A writes and Org B reads.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			if idx%2 == 0 {
				r := httptest.NewRecorder()
				payload := fmt.Sprintf(`{"req_no":"REQ-RACE-%d","department":"Roastery","requested_by":"Ton"}`, idx)
				hA.ServeHTTP(r, httptest.NewRequest(http.MethodPost, "/api/v2/ops/requisitions", bytes.NewBufferString(payload)))
				if r.Code != http.StatusCreated {
					t.Errorf("concurrent POST requisition failed: %d %s", r.Code, r.Body.String())
				}
				return
			}
			r := httptest.NewRecorder()
			hB.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/api/v2/ops/requisitions", nil))
			if r.Code != http.StatusOK || strings.Contains(r.Body.String(), "REQ-RACE-") {
				t.Errorf("concurrent orgB GET leaked or failed: %d %s", r.Code, r.Body.String())
			}
		}()
	}
	wg.Wait()
}

// The executive planner page reads /api/v2/ops/plans; the installed demo answered 404.
func TestOpsPlansRouteNeedsPlannerAccess(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		perms []string
		query string
		want  int
	}{
		{[]string{"reports:access"}, "", http.StatusForbidden},
		{[]string{"planner:access"}, "?id=not-a-uuid", http.StatusBadRequest},
		{[]string{"planner:access"}, "", http.StatusOK},
	} {
		actor := makeOpsActor(t, now, erpwire.Member, tc.perms)
		store := &stubOpsStore{}
		h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }, func() time.Time { return now })
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v2/ops/plans"+tc.query, nil))
		if w.Code != tc.want {
			t.Fatalf("perms=%v query=%q status=%d body=%s", tc.perms, tc.query, w.Code, w.Body.String())
		}
		if tc.want == http.StatusOK && (store.rpc != "planner_read" || store.rpcArgs["p_org"] != actor.OrgID() || store.rpcArgs["p_id"] != nil) {
			t.Fatalf("GET plans called %q with %v", store.rpc, store.rpcArgs)
		}
	}
}

func TestOpsModuleReadBoundary(t *testing.T) {
	now := time.Now()
	for path, spec := range map[string][2]string{
		"inventory": {"inventory", "inventory_items"}, "warehouse": {"inventory", "warehouses"}, "hr": {"hr", "employees"}, "payroll": {"payroll", "payroll_runs"}, "org-chart": {"organization", "org_units"}, "products": {"products", "products"},
	} {
		for _, allowed := range []bool{false, true} {
			perms := []string{"reports:access"}
			if allowed {
				perms = []string{spec[0] + ":access"}
				if path == "hr" { // the directory is for HR staff; hr:access alone is refused (TestOpsRoutesAndHR773Redaction)
					perms = append(perms, "hr:edit")
				}
			}
			actor := makeOpsActor(t, now, erpwire.Member, perms)
			store := &stubOpsStore{rows: map[string][]erpwire.Row{spec[1]: {{"id": "synthetic-private-row"}}}}
			h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }, func() time.Time { return now })
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v2/ops/"+path, nil))
			want := 403
			if allowed {
				want = 200
			}
			if w.Code != want || strings.Contains(w.Body.String(), "synthetic-private-row") != allowed {
				t.Errorf("%s allowed=%t status=%d body=%s", path, allowed, w.Code, w.Body.String())
			}
		}
	}
}

func TestOpsInventoryForwardsStoreAndSignalColumns(t *testing.T) {
	now := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)
	actor := makeOpsActor(t, now, erpwire.Member, []string{"inventory:access"})
	store := &stubOpsStore{rows: map[string][]erpwire.Row{
		"inventory_items": {{
			"id": "i1", "sku": "DRG-01", "name": "Drug 1", "qty_on_hand": 18,
			"warehouse_code": "PHARM", "warehouse_name": "คลังยา", "expired": true, "near_expiry": true, "under_reorder": true,
		}},
	}}
	h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }, func() time.Time { return now })
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v2/ops/inventory", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v2/ops/inventory status=%d body=%s", w.Code, w.Body.String())
	}
	wantCols := []string{"id", "org_id", "sku", "name", "qty_on_hand", "warehouse_code", "warehouse_name", "expired", "near_expiry", "under_reorder"}
	if got := store.queries["inventory_items"].Columns; fmt.Sprint(got) != fmt.Sprint(wantCols) {
		t.Fatalf("forwarded columns=%v, want %v", got, wantCols)
	}
	for _, want := range []string{`"warehouse_code":"PHARM"`, `"warehouse_name":"คลังยา"`, `"expired":true`, `"near_expiry":true`, `"under_reorder":true`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("response missing %s in %s", want, w.Body.String())
		}
	}
}
