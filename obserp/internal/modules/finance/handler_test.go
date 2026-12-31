package finance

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

type stubFinanceStore struct {
	rpcs []string
	rows map[string][]erpwire.Row
}

func (s *stubFinanceStore) Read(_ context.Context, _ erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return fn(&stubFinanceTx{store: s})
}

type stubFinanceTx struct{ store *stubFinanceStore }

func (tx *stubFinanceTx) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
	rows := tx.store.rows[q.Table]
	total := int64(len(rows))
	return erpwire.Selection{Rows: rows, Total: &total}, nil
}

func (tx *stubFinanceTx) ReadRPC(_ context.Context, name string, _ erpwire.Row) (json.RawMessage, error) {
	tx.store.rpcs = append(tx.store.rpcs, name)
	if name == "read_financial_settings" {
		return json.RawMessage(`{"vat_rate_bps":700,"wht_default_bps":300}`), nil
	}
	return json.RawMessage(`{"receivable_satang":1070000,"payable_satang":500000}`), nil
}

func makeFinanceActor(t *testing.T, now time.Time, role erpwire.Role, permissions ...string) erpwire.Actor {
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

func TestFinanceOverviewInvoicesLedgerAndProfitCapability(t *testing.T) {
	now := time.Date(2026, 11, 25, 3, 0, 0, 0, time.UTC)
	store := &stubFinanceStore{
		rows: map[string][]erpwire.Row{
			"invoices": {{
				"id":              "inv-1",
				"doc_no":          "INV-2026-0001",
				"client_name":     "Siam Coffee Co.",
				"status":          "posted",
				"subtotal_satang": json.Number("1000000"),
				"vat_satang":      json.Number("70000"),
				"wht_satang":      json.Number("30000"),
				"total_satang":    json.Number("1070000"),
				"net_satang":      json.Number("1040000"),
			}},
			"finance_ledger": {{
				"id":              "led-1",
				"doc_no":          "JV-2026-00001",
				"subtotal_satang": int64(50000),
				"vat_satang":      int64(3500),
				"wht_satang":      int64(1500),
				"total_satang":    int64(53500),
				"net_satang":      int64(52000),
			}},
		},
	}

	accountant := makeFinanceActor(t, now, erpwire.Accountant, "finance:access", "finance:create", "reports:access")
	member := makeFinanceActor(t, now, erpwire.Member)

	hAcc := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), accountant, nil
	}, func() time.Time { return now })

	// 1. Overview calls both assistant_finance_snapshot and read_financial_settings.
	ovRec := httptest.NewRecorder()
	hAcc.ServeHTTP(ovRec, httptest.NewRequest(http.MethodGet, "/api/v2/finance/overview", nil))
	if ovRec.Code != http.StatusOK || len(store.rpcs) != 2 {
		t.Fatalf("overview failed: code=%d rpcs=%v", ovRec.Code, store.rpcs)
	}

	// 2. Invoices format exact server satang without any Go recomputation.
	invRec := httptest.NewRecorder()
	hAcc.ServeHTTP(invRec, httptest.NewRequest(http.MethodGet, "/api/v2/finance/invoices", nil))
	body := invRec.Body.String()
	for _, want := range []string{`"subtotal_baht":"10000.00"`, `"vat_baht":"700.00"`, `"wht_baht":"300.00"`, `"total_baht":"10700.00"`, `"net_baht":"10400.00"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing formatted satang field %s in %s", want, body)
		}
	}

	// 3. The ungranted member is denied and the accountant can still read the finance snapshot.
	hMember := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), member, nil
	}, func() time.Time { return now })
	repDenied := httptest.NewRecorder()
	hMember.ServeHTTP(repDenied, httptest.NewRequest(http.MethodGet, "/api/v2/finance/reports", nil))
	if repDenied.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member on finance/reports, got %d", repDenied.Code)
	}
	repOK := httptest.NewRecorder()
	hAcc.ServeHTTP(repOK, httptest.NewRequest(http.MethodGet, "/api/v2/finance/reports", nil))
	if repOK.Code != http.StatusOK || !strings.Contains(repOK.Body.String(), "assistant_finance_snapshot") {
		t.Fatalf("expected 200 for accountant on finance/reports, got %d", repOK.Code)
	}

	// 4. Ledger endpoint formats rows.
	ledRec := httptest.NewRecorder()
	hAcc.ServeHTTP(ledRec, httptest.NewRequest(http.MethodGet, "/api/v2/finance/ledger?limit=50&offset=0", nil))
	if ledRec.Code != http.StatusOK || !strings.Contains(ledRec.Body.String(), `"net_baht":"520.00"`) {
		t.Fatalf("ledger failed: code=%d body=%s", ledRec.Code, ledRec.Body.String())
	}

	// 5. ReadStore-only handler fails closed on POST writes without panicking.
	roPost := httptest.NewRecorder()
	hAcc.ServeHTTP(roPost, httptest.NewRequest(http.MethodPost, "/api/v2/finance/invoices", bytes.NewBufferString(`{"doc_no":"INV-RO","client_name":"Test","subtotal_satang":1000}`)))
	if roPost.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on ReadStore-only POST, got %d", roPost.Code)
	}
}

type stubRWFinanceStore struct {
	mu         sync.RWMutex
	nextID     int
	writeCalls atomic.Int64
	rows       map[string][]erpwire.Row
}

func (s *stubRWFinanceStore) Read(_ context.Context, _ erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	return fn(&stubRWFinanceTx{store: s})
}

func (s *stubRWFinanceStore) Write(_ context.Context, _ erpwire.Actor, fn func(erpwire.WriteTx) error) error {
	s.writeCalls.Add(1)
	return fn(&stubRWFinanceTx{store: s})
}

type stubRWFinanceTx struct{ store *stubRWFinanceStore }

func (tx *stubRWFinanceTx) Select(_ context.Context, q erpwire.Select) (erpwire.Selection, error) {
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

func (tx *stubRWFinanceTx) ReadRPC(_ context.Context, _ string, _ erpwire.Row) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (tx *stubRWFinanceTx) Command(_ context.Context, _ string, _ erpwire.Row) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (tx *stubRWFinanceTx) Insert(_ context.Context, ins erpwire.Insert) ([]erpwire.Row, error) {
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
		row["id"] = fmt.Sprintf("f0000000-0000-4000-8000-%012d", tx.store.nextID)
		tx.store.rows[ins.Table] = append(tx.store.rows[ins.Table], row)
		out = append(out, row)
	}
	return out, nil
}

func (tx *stubRWFinanceTx) Update(context.Context, string, erpwire.Row, []erpwire.Predicate, []string) ([]erpwire.Row, error) {
	return nil, nil
}

func (tx *stubRWFinanceTx) Delete(context.Context, string, []erpwire.Predicate, []string) ([]erpwire.Row, error) {
	return nil, nil
}

func makeFinanceOrgActor(t *testing.T, now time.Time, orgID string, role erpwire.Role, permissions ...string) erpwire.Actor {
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

func TestFinanceInvoicesAndExpensesPostSecurityMathAndRace(t *testing.T) {
	now := time.Date(2026, 11, 25, 3, 0, 0, 0, time.UTC)
	orgA := "22222222-2222-4222-8222-222222222222"
	orgB := "33333333-3333-4333-8333-333333333333"
	store := &stubRWFinanceStore{}

	actorA := makeFinanceOrgActor(t, now, orgA, erpwire.Accountant, "finance:access", "finance:create", "expenses:access", "expenses:create", "quotes:access", "quotes:create", "vendors:access", "vendors:create")
	actorB := makeFinanceOrgActor(t, now, orgB, erpwire.Owner, "finance:access", "expenses:access")
	hA := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), actorA, nil
	}, func() time.Time { return now })
	hB := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), actorB, nil
	}, func() time.Time { return now })

	// 1. Valid POST /api/v2/finance/invoices computes exact integer VAT 7%, WHT 3%, total, and net.
	invRec := httptest.NewRecorder()
	hA.ServeHTTP(invRec, httptest.NewRequest(http.MethodPost, "/api/v2/finance/invoices", bytes.NewBufferString(`{"doc_no":"INV-2026-0901","client_name":"Siam Coffee Co.","subtotal_satang":10000000}`)))
	if invRec.Code != http.StatusCreated {
		t.Fatalf("POST invoice code=%d body=%s", invRec.Code, invRec.Body.String())
	}
	for _, want := range []string{
		`"doc_no":"INV-2026-0901"`,
		`"org_id":"` + orgA + `"`,
		`"subtotal_satang":10000000`,
		`"vat_satang":700000`,
		`"wht_satang":300000`,
		`"total_satang":10700000`,
		`"net_satang":10400000`,
		`"net_baht":"104000.00"`,
	} {
		if !strings.Contains(invRec.Body.String(), want) {
			t.Fatalf("POST invoice missing %s in %s", want, invRec.Body.String())
		}
	}

	// Half-up integer satang rounding check: 50 satang * 7% = 3.5 -> 4, * 3% = 1.5 -> 2.
	invRoundRec := httptest.NewRecorder()
	hA.ServeHTTP(invRoundRec, httptest.NewRequest(http.MethodPost, "/api/v2/finance/invoices", bytes.NewBufferString(`{"doc_no":"INV-HALF-UP","client_name":"Micro Shop","subtotal_satang":50}`)))
	if invRoundRec.Code != http.StatusCreated {
		t.Fatalf("POST invoice rounding code=%d body=%s", invRoundRec.Code, invRoundRec.Body.String())
	}
	for _, want := range []string{`"vat_satang":4`, `"wht_satang":2`, `"total_satang":54`, `"net_satang":52`} {
		if !strings.Contains(invRoundRec.Body.String(), want) {
			t.Fatalf("POST invoice half-up rounding missing %s in %s", want, invRoundRec.Body.String())
		}
	}

	// 2. Valid POST /api/v2/finance/expenses claims exactly the typed amount: no VAT is added on top.
	expRec := httptest.NewRecorder()
	hA.ServeHTTP(expRec, httptest.NewRequest(http.MethodPost, "/api/v2/finance/expenses", bytes.NewBufferString(`{"claim_no":"EXP-2026-099","category":"Utilities","subtotal_satang":450000}`)))
	if expRec.Code != http.StatusCreated {
		t.Fatalf("POST expense code=%d body=%s", expRec.Code, expRec.Body.String())
	}
	for _, want := range []string{
		`"claim_no":"EXP-2026-099"`,
		`"status":"pending"`,
		`"vat_satang":0`,
		`"wht_satang":0`,
		`"net_satang":450000`,
		`"net_baht":"4500.00"`,
	} {
		if !strings.Contains(expRec.Body.String(), want) {
			t.Fatalf("POST expense missing %s in %s", want, expRec.Body.String())
		}
	}

	// 2b. A reviewed receipt with no document number still saves: the database numbers the claim.
	// Demo-only: since #1063 the scan must be stored for this user (an unknown scan is a 404, covered in scan_review_test.go).
	store.mu.Lock()
	store.rows["agent_ocr_results"] = append(store.rows["agent_ocr_results"], erpwire.Row{
		"id": "0b4c7a7e-2d1f-4c55-9a51-5d7b0f3c9e11", "org_id": orgA, "user_id": actorA.UserID(), "result": `{"raw_text":"ใบเสร็จ"}`,
	})
	store.mu.Unlock()
	rcptRec := httptest.NewRecorder()
	hA.ServeHTTP(rcptRec, httptest.NewRequest(http.MethodPost, "/api/v2/finance/expenses", bytes.NewBufferString(
		`{"claim_no":"","category":"ค่าวัสดุสำนักงาน","reviewed_receipt":{"scan_id":"0b4c7a7e-2d1f-4c55-9a51-5d7b0f3c9e11","spent_on":"2026-12-04","total_satang":12850}}`)))
	if rcptRec.Code != http.StatusCreated || !strings.Contains(rcptRec.Body.String(), `"net_satang":12850`) {
		t.Fatalf("POST receipt without a document number code=%d body=%s", rcptRec.Code, rcptRec.Body.String())
	}

	// 3. Cross-tenant org_id isolation: Org B GET sees zero Org A invoices/expenses; client org_id rejected.
	for _, ep := range []string{"/api/v2/finance/invoices", "/api/v2/finance/expenses"} {
		getB := httptest.NewRecorder()
		hB.ServeHTTP(getB, httptest.NewRequest(http.MethodGet, ep, nil))
		if getB.Code != http.StatusOK || strings.Contains(getB.Body.String(), "INV-2026-0901") || strings.Contains(getB.Body.String(), "EXP-2026-099") {
			t.Fatalf("cross-tenant leak on %s: code=%d body=%s", ep, getB.Code, getB.Body.String())
		}
	}
	smuggle := httptest.NewRecorder()
	hA.ServeHTTP(smuggle, httptest.NewRequest(http.MethodPost, "/api/v2/finance/invoices", bytes.NewBufferString(`{"doc_no":"X","client_name":"Y","subtotal_satang":100,"org_id":"`+orgB+`"}`)))
	if smuggle.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting client org_id, got %d", smuggle.Code)
	}

	// 4. 403 without record:write (and ErrStepUpRequired) never calls store.Write.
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
	for _, ep := range []struct {
		path string
		body string
	}{
		{"/api/v2/finance/invoices", `{"doc_no":"INV-X","client_name":"C","subtotal_satang":1000}`},
		{"/api/v2/finance/expenses", `{"claim_no":"EXP-X","category":"Travel","subtotal_satang":1000}`},
	} {
		rec := httptest.NewRecorder()
		hNoWrite.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, ep.path, bytes.NewBufferString(ep.body)))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 on %s without record:write, got %d", ep.path, rec.Code)
		}
	}

	// 5. Negative, float, string, missing, and total-overflow satang rejection.
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/api/v2/finance/invoices", `{"doc_no":"INV-1","client_name":"C","subtotal_satang":-1}`},
		{"/api/v2/finance/invoices", `{"doc_no":"INV-2","client_name":"C","subtotal_satang":9007199254740991}`}, // subtotal+VAT > MaxSafeSatang
		{"/api/v2/finance/invoices", `{"doc_no":"INV-3","client_name":"C","subtotal_satang":9007199254740992}`},
		{"/api/v2/finance/invoices", `{"doc_no":"INV-4","client_name":"C","subtotal_satang":99999999999999999999999}`},
		{"/api/v2/finance/invoices", `{"doc_no":"INV-5","client_name":"C","subtotal_satang":100.5}`},
		{"/api/v2/finance/invoices", `{"doc_no":"INV-6","client_name":"C","subtotal_satang":"1000"}`},
		{"/api/v2/finance/invoices", `{"doc_no":"INV-7","client_name":"C"}`},
		{"/api/v2/finance/expenses", `{"claim_no":"EXP-1","category":"Travel","subtotal_satang":-50}`},
		{"/api/v2/finance/expenses", `{"claim_no":"EXP-3","category":"Travel","subtotal_satang":9007199254740992}`},
		{"/api/v2/finance/expenses", `{"claim_no":"EXP-4","category":"Travel","subtotal_satang":12.34}`},
	} {
		badRec := httptest.NewRecorder()
		hA.ServeHTTP(badRec, httptest.NewRequest(http.MethodPost, tc.path, bytes.NewBufferString(tc.body)))
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 on %s for %s, got %d body=%s", tc.path, tc.body, badRec.Code, badRec.Body.String())
		}
	}
	if store.writeCalls.Load() != beforeWrites {
		t.Fatalf("rejected POSTs reached store.Write: before=%d after=%d", beforeWrites, store.writeCalls.Load())
	}

	// 6. Concurrent -race stress across Org A writes and Org B reads.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch idx % 3 {
			case 0:
				r := httptest.NewRecorder()
				payload := fmt.Sprintf(`{"doc_no":"INV-RACE-%d","client_name":"Race Co","subtotal_satang":%d}`, idx, 10000*(idx+1))
				hA.ServeHTTP(r, httptest.NewRequest(http.MethodPost, "/api/v2/finance/invoices", bytes.NewBufferString(payload)))
				if r.Code != http.StatusCreated {
					t.Errorf("concurrent POST invoice failed: %d %s", r.Code, r.Body.String())
				}
			case 1:
				r := httptest.NewRecorder()
				payload := fmt.Sprintf(`{"claim_no":"EXP-RACE-%d","category":"Ops","subtotal_satang":%d}`, idx, 5000*(idx+1))
				hA.ServeHTTP(r, httptest.NewRequest(http.MethodPost, "/api/v2/finance/expenses", bytes.NewBufferString(payload)))
				if r.Code != http.StatusCreated {
					t.Errorf("concurrent POST expense failed: %d %s", r.Code, r.Body.String())
				}
			default:
				r := httptest.NewRecorder()
				hB.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/api/v2/finance/invoices", nil))
				if r.Code != http.StatusOK || strings.Contains(r.Body.String(), "INV-RACE-") {
					t.Errorf("concurrent orgB GET leaked or failed: %d %s", r.Code, r.Body.String())
				}
			}
		}()
	}
	wg.Wait()
}

func TestFinanceModuleReadBoundary(t *testing.T) {
	now := time.Now()
	for path, module := range map[string]string{"invoices": "finance", "expenses": "expenses", "purchases": "purchases", "vendors": "vendors", "quotes": "quotes", "reports": "reports"} {
		for _, allowed := range []bool{false, true} {
			perms := []string{"tickets:access"}
			if allowed {
				perms = []string{module + ":access"}
			}
			user := "11111111-1111-4111-8111-111111111111"
			a, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: user, Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true}, erpwire.Membership{UserID: user, OrgID: "22222222-2222-4222-8222-222222222222", Role: erpwire.Member, Permissions: perms}, false, now)
			if err != nil {
				t.Fatal(err)
			}
			table := path
			if path == "reports" {
				table = "erp_own_report_schedules"
			}
			store := &stubFinanceStore{rows: map[string][]erpwire.Row{table: {{"id": "synthetic-private-row"}}}}
			h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), a, nil }, func() time.Time { return now })
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v2/finance/"+path, nil))
			want := 403
			if allowed {
				want = 200
			}
			if w.Code != want || strings.Contains(w.Body.String(), "synthetic-private-row") != allowed || len(store.rpcs) != 0 {
				t.Errorf("%s allowed=%t status=%d body=%s rpcs=%v", path, allowed, w.Code, w.Body.String(), store.rpcs)
			}
		}
	}
}
