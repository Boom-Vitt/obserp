package commercial

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

type stubStore struct {
	mu         sync.RWMutex
	nextID     int
	writeCalls atomic.Int64
	clients    []erpwire.Row
	deals      []erpwire.Row
	pos        []erpwire.Row
	clinic     []erpwire.Row
}

func (s *stubStore) Read(_ context.Context, _ erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return fn(&stubTx{store: s})
}

func (s *stubStore) Write(_ context.Context, _ erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	s.writeCalls.Add(1)
	return fn(&stubTx{store: s})
}

type stubTx struct{ store *stubStore }

func (tx *stubTx) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
	tx.store.mu.RLock()
	defer tx.store.mu.RUnlock()
	var src []erpwire.Row
	switch q.Table {
	case "clients":
		src = tx.store.clients
	case "deals":
		src = tx.store.deals
	case "pos_orders":
		src = tx.store.pos
	case "clinic_encounters":
		src = tx.store.clinic
	}
	filtered := make([]erpwire.Row, 0, len(src))
	for _, row := range src {
		if matchesPredicates(row, q.Where) {
			filtered = append(filtered, row)
		}
	}
	total := int64(len(filtered))
	return erpwire.Selection{Rows: filtered, Total: &total}, nil
}

func matchesPredicates(row erpwire.Row, where []erpwire.Predicate) bool {
	for _, p := range where {
		if p.Column == "org_id" {
			rowOrg, hasOrg := row["org_id"]
			if hasOrg && fmt.Sprint(rowOrg) != fmt.Sprint(p.Value) {
				return false
			}
			continue
		}
		if p.Op == erpwire.Equal && fmt.Sprint(row[p.Column]) != fmt.Sprint(p.Value) {
			return false
		}
	}
	return true
}

func (tx *stubTx) ReadRPC(_ context.Context, name string, _ erpwire.Row) (json.RawMessage, error) {
	if name == "crm_assigned_client_ids" {
		return json.RawMessage(`[]`), nil
	}
	return json.RawMessage(`{"segments":[{"key":"vip","count":12}]}`), nil
}

func (tx *stubTx) Command(_ context.Context, _ string, _ erpwire.Row) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (tx *stubTx) Insert(_ context.Context, ins erpwire.Insert) ([]erpwire.Row, error) {
	tx.store.mu.Lock()
	defer tx.store.mu.Unlock()
	out := make([]erpwire.Row, 0, len(ins.Rows))
	for _, src := range ins.Rows {
		tx.store.nextID++
		row := make(erpwire.Row, len(src)+2)
		for k, v := range src {
			row[k] = v
		}
		row["id"] = fmt.Sprintf("c0000000-0000-4000-8000-%012d", tx.store.nextID)
		switch ins.Table {
		case "clients":
			if _, ok := row["lifetime_satang"]; !ok {
				row["lifetime_satang"] = int64(0)
			}
			tx.store.clients = append(tx.store.clients, row)
		case "deals":
			tx.store.deals = append(tx.store.deals, row)
		}
		out = append(out, row)
	}
	return out, nil
}

func (tx *stubTx) Update(_ context.Context, _ string, _ erpwire.Row, _ []erpwire.Predicate, _ []string) ([]erpwire.Row, error) {
	return nil, nil
}

func (tx *stubTx) Delete(_ context.Context, _ string, _ []erpwire.Predicate, _ []string) ([]erpwire.Row, error) {
	return nil, nil
}

func makeActor(t *testing.T, now time.Time, role erpwire.Role, perms []string) erpwire.Actor {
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

func TestCommercialReadRequiresTheRequestedModule(t *testing.T) {
	now := time.Now()
	financeOnly := makeActor(t, now, erpwire.Member, []string{"finance:access"})
	h := NewHandler(nil, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), financeOnly, nil
	}, func() time.Time { return now })
	for _, route := range []string{"clients", "deals", "telesale", "telesale?view=queue", "pos"} {
		t.Run(route, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/commercial/"+route, nil))
			if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), `"items"`) {
				t.Fatalf("want denial before store access, got HTTP %d", rec.Code)
			}
		})
	}
}

func TestCommercialClientsDealsPOSAndClinic662Redaction(t *testing.T) {
	now := time.Date(2026, 11, 25, 3, 0, 0, 0, time.UTC)
	store := &stubStore{
		clients: []erpwire.Row{{"id": "c1", "name": "Siam Coffee Co.", "lifetime_satang": int64(125000)}},
		deals:   []erpwire.Row{{"id": "d1", "title": "Annual POS", "value_satang": int64(995050)}},
		pos:     []erpwire.Row{{"id": "p1", "receipt_no": "POS-001", "total_satang": int64(42000)}},
		clinic: []erpwire.Row{{
			"id":             "cl1",
			"patient_name":   "Somchai",
			"visit_date":     "2026-11-25",
			"status":         "completed",
			"soap_note":      "CONFIDENTIAL_SOAP_TEXT",
			"diagnosis":      "J06.9",
			"clinical_notes": "PRIVATE_CLINICAL_NOTE",
			"prescription":   "RX-999",
		}},
	}

	memberActor := makeActor(t, now, erpwire.Member, []string{"records:access", "clinic:access", "clients:access", "clients:create"})
	ownerActor := makeActor(t, now, erpwire.Owner, []string{"deals:access", "records:access"})

	hMember := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), memberActor, nil
	}, func() time.Time { return now })

	// 1. Member sees clinic visit metadata but ZERO #662 SOAP/diagnosis/clinical_notes/prescription.
	clinicRec := httptest.NewRecorder()
	hMember.ServeHTTP(clinicRec, httptest.NewRequest(http.MethodGet, "/api/v2/commercial/clinic/charts", nil))
	if clinicRec.Code != http.StatusOK {
		t.Fatalf("GET clinic member code=%d", clinicRec.Code)
	}
	body := clinicRec.Body.String()
	for _, secretField := range []string{"CONFIDENTIAL_SOAP_TEXT", "J06.9", "PRIVATE_CLINICAL_NOTE", "RX-999", "soap_note", "diagnosis"} {
		if strings.Contains(body, secretField) {
			t.Fatalf("#662 redaction leaked %q to member: %s", secretField, body)
		}
	}
	if !strings.Contains(body, `"clinical_redacted":true`) {
		t.Fatalf("expected clinical_redacted flag for member: %s", body)
	}

	// 2. Owner sees full clinical SOAP fields.
	hOwner := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), ownerActor, nil
	}, func() time.Time { return now })
	ownerClinicRec := httptest.NewRecorder()
	hOwner.ServeHTTP(ownerClinicRec, httptest.NewRequest(http.MethodGet, "/api/v2/commercial/clinic/charts", nil))
	if ownerClinicRec.Code != http.StatusOK || !strings.Contains(ownerClinicRec.Body.String(), "CONFIDENTIAL_SOAP_TEXT") {
		t.Fatalf("owner denied clinical chart: code=%d body=%s", ownerClinicRec.Code, ownerClinicRec.Body.String())
	}

	// 3. Formatted integer satang -> Baht strings on deals & POS.
	dealsRec := httptest.NewRecorder()
	hOwner.ServeHTTP(dealsRec, httptest.NewRequest(http.MethodGet, "/api/v2/commercial/deals", nil))
	if !strings.Contains(dealsRec.Body.String(), `"value_baht":"9950.50"`) {
		t.Fatalf("expected money.FormatBaht on deal, got %s", dealsRec.Body.String())
	}

	// 4. Create client POST via WriteTx.Insert.
	postRec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v2/commercial/clients", bytes.NewBufferString(`{"name":"Lanna Tea","email":"tea@lanna.th"}`))
	hMember.ServeHTTP(postRec, req)
	if postRec.Code != http.StatusCreated || !strings.Contains(postRec.Body.String(), "Lanna Tea") {
		t.Fatalf("POST client failed: code=%d body=%s", postRec.Code, postRec.Body.String())
	}
}

func makeOrgActor(t *testing.T, now time.Time, orgID string, role erpwire.Role) erpwire.Actor {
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
			Permissions: []string{"deals:access", "deals:create"},
		},
		false,
		now,
	)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestCommercialDealsPostAuthIsolationSatangAndRace(t *testing.T) {
	now := time.Date(2026, 11, 25, 3, 0, 0, 0, time.UTC)
	orgA := "22222222-2222-4222-8222-222222222222"
	orgB := "33333333-3333-4333-8333-333333333333"
	store := &stubStore{}
	actorA := makeOrgActor(t, now, orgA, erpwire.Member)
	actorB := makeOrgActor(t, now, orgB, erpwire.Owner)

	hA := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), actorA, nil
	}, func() time.Time { return now })
	hB := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), actorB, nil
	}, func() time.Time { return now })

	// 1. Valid POST creates deal, formats satang -> Baht, and persists scoped to actorA's org.
	rec := httptest.NewRecorder()
	hA.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v2/commercial/deals", bytes.NewBufferString(`{"title":"Enterprise POS","stage":"proposal","value_satang":18500000,"owner_name":"Kanya"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST deal code=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"value_baht":"185000.00"`) || !strings.Contains(rec.Body.String(), orgA) {
		t.Fatalf("POST deal unexpected body: %s", rec.Body.String())
	}

	// 2. Cross-tenant org_id isolation: Org B GET sees zero Org A deals, and smuggled org_id in JSON is rejected.
	getB := httptest.NewRecorder()
	hB.ServeHTTP(getB, httptest.NewRequest(http.MethodGet, "/api/v2/commercial/deals", nil))
	if getB.Code != http.StatusOK || strings.Contains(getB.Body.String(), "Enterprise POS") {
		t.Fatalf("cross-tenant deal leaked to orgB: code=%d body=%s", getB.Code, getB.Body.String())
	}

	smuggle := httptest.NewRecorder()
	hA.ServeHTTP(smuggle, httptest.NewRequest(http.MethodPost, "/api/v2/commercial/deals", bytes.NewBufferString(`{"title":"Spoof","stage":"lead","value_satang":100,"owner_name":"Eve","org_id":"`+orgB+`"}`)))
	if smuggle.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting client-supplied org_id, got %d", smuggle.Code)
	}

	// 3. 403 without record:write (and step-up required / non-write role) never invokes store.Write.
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
	hNoWrite.ServeHTTP(forbRec, httptest.NewRequest(http.MethodPost, "/api/v2/commercial/deals", bytes.NewBufferString(`{"title":"Blocked","stage":"lead","value_satang":100,"owner_name":"Kanya"}`)))
	if forbRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without record:write, got %d body=%s", forbRec.Code, forbRec.Body.String())
	}

	hStepUp := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), erpwire.Actor{}, erpwire.ErrStepUpRequired
	}, func() time.Time { return now })
	stepRec := httptest.NewRecorder()
	hStepUp.ServeHTTP(stepRec, httptest.NewRequest(http.MethodPost, "/api/v2/commercial/deals", bytes.NewBufferString(`{"title":"Blocked","stage":"lead","value_satang":100,"owner_name":"Kanya"}`)))
	if stepRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on step-up required, got %d", stepRec.Code)
	}

	// 4. Negative, float, string, missing, and overflow satang rejection.
	for _, badBody := range []string{
		`{"title":"Neg","stage":"lead","value_satang":-1,"owner_name":"Kanya"}`,
		`{"title":"Overflow","stage":"lead","value_satang":9007199254740992,"owner_name":"Kanya"}`,
		`{"title":"BigOverflow","stage":"lead","value_satang":99999999999999999999999,"owner_name":"Kanya"}`,
		`{"title":"Float","stage":"lead","value_satang":100.5,"owner_name":"Kanya"}`,
		`{"title":"String","stage":"lead","value_satang":"100","owner_name":"Kanya"}`,
		`{"title":"Missing","stage":"lead","owner_name":"Kanya"}`,
		`{"title":"","stage":"lead","value_satang":100,"owner_name":"Kanya"}`,
	} {
		badRec := httptest.NewRecorder()
		hA.ServeHTTP(badRec, httptest.NewRequest(http.MethodPost, "/api/v2/commercial/deals", bytes.NewBufferString(badBody)))
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d body=%s", badBody, badRec.Code, badRec.Body.String())
		}
	}
	if store.writeCalls.Load() != beforeWrites {
		t.Fatalf("rejected POSTs mutated store: before=%d after=%d", beforeWrites, store.writeCalls.Load())
	}

	// 5. Method not allowed.
	delRec := httptest.NewRecorder()
	hA.ServeHTTP(delRec, httptest.NewRequest(http.MethodDelete, "/api/v2/commercial/deals", nil))
	if delRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for DELETE deals, got %d", delRec.Code)
	}

	// 6. Concurrent race test across Org A and Org B.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			if idx%2 == 0 {
				r := httptest.NewRecorder()
				payload := fmt.Sprintf(`{"title":"Deal-%d","stage":"qualified","value_satang":%d,"owner_name":"Kanya"}`, idx, 1000*(idx+1))
				hA.ServeHTTP(r, httptest.NewRequest(http.MethodPost, "/api/v2/commercial/deals", bytes.NewBufferString(payload)))
				if r.Code != http.StatusCreated {
					t.Errorf("concurrent POST deal failed: %d %s", r.Code, r.Body.String())
				}
				return
			}
			r := httptest.NewRecorder()
			hB.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/api/v2/commercial/deals", nil))
			if r.Code != http.StatusOK || strings.Contains(r.Body.String(), "Deal-") {
				t.Errorf("concurrent orgB GET leaked or failed: %d %s", r.Code, r.Body.String())
			}
		}()
	}
	wg.Wait()
}

// Owner decision 2026-12-06: a customer's lifetime value on /clients is for the owner and admins alone, so the
// client list leaves it out for every other role, including one that may read and add clients.
func TestClientLifetimeValueOnlyForOwnerAndAdmin(t *testing.T) {
	now := time.Date(2026, 12, 6, 3, 0, 0, 0, time.UTC)
	store := &stubStore{clients: []erpwire.Row{{"id": "c1", "name": "Siam Coffee Co.", "lifetime_satang": int64(125000)}}}
	for role, sees := range map[erpwire.Role]bool{erpwire.Owner: true, erpwire.Admin: true, erpwire.Member: false, erpwire.Accountant: false} {
		actor := makeActor(t, now, role, []string{"clients:access", "clients:create"})
		h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
			return r.Context(), actor, nil
		}, func() time.Time { return now })
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/commercial/clients", nil))
		body := rec.Body.String()
		if rec.Code != http.StatusOK || !strings.Contains(body, "Siam Coffee Co.") {
			t.Fatalf("%s GET clients = %d: %s", role, rec.Code, body)
		}
		if got := strings.Contains(body, "lifetime"); got != sees || (sees && !strings.Contains(body, `"lifetime_baht":"1250.00"`)) {
			t.Fatalf("%s sees lifetime value %t, want %t: %s", role, got, sees, body)
		}
	}
}
