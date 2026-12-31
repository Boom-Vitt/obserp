package finance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestPrintScopedSnapshotAndPayment(t *testing.T) {
	now := time.Now()
	owner := makeFinanceActor(t, now, erpwire.Owner, "finance:access")
	accountant := makeFinanceActor(t, now, erpwire.Accountant, "finance:access")
	reader := makeFinanceActor(t, now, erpwire.Member, "quotes:access")
	const invoice = "11111111-2222-4444-8888-666666666666"
	const number = "TX-00002-2026-000001"
	row := erpwire.Row{"doc_no": number, "status": "paid", "client_id": "buyer", "issued_snapshot_id": "frozen", "branch_code": "00002", "subtotal_satang": 100, "discount_satang": 0, "vat_satang": 7, "wht_satang": 0, "total_satang": 107, "net_satang": 107}
	tax := map[string]any{"docType": "TX", "branchCode": "00002"}
	snapshot := map[string]any{"kind": "operational_invoice", "document": map[string]any{"number": number, "subtotalSatang": 100, "discountSatang": 0, "vatSatang": 7, "whtSatang": 0, "totalSatang": 107, "amountDueSatang": 107},
		"seller": map[string]any{"legalName": "Seller", "taxId": "seller-private"}, "buyer": map[string]any{"id": "buyer", "name": "Buyer", "taxId": "buyer-private"},
		"taxInvoice": tax, "lines": []any{map[string]any{"description": "Item", "amountSatang": 100, "quantity": 1, "unitPriceSatang": 100, "taxRateBps": 700}}}
	payment := erpwire.Row{"id": "payment", "client_id": "buyer", "paid_at": "2026-01-02T17:00:00Z", "method": "transfer", "amount_satang": 107, "receipt_amount_satang": 107, "verification_state": "verified"}
	store := &stubFinanceStore{rows: map[string][]erpwire.Row{"invoices": {row}, "invoice_snapshots": {{"snapshot": snapshot}}, "invoice_receipts": {payment}}}
	check := func(actor erpwire.Actor, kind string, want int) string {
		t.Helper()
		h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }, func() time.Time { return now })
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v2/finance/invoices/"+invoice+"/print?kind="+kind, nil))
		if rec.Code != want || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("%s status %d want %d, cache %s", kind, rec.Code, want, rec.Header().Get("Cache-Control"))
		}
		body := rec.Body.String()
		if (strings.Contains(body, "seller-private") || strings.Contains(body, "buyer-private")) && (kind != "tax" || actor.Role() != erpwire.Owner || want != 200) {
			t.Fatal("unscoped taxpayer detail")
		}
		return body
	}
	check(reader, "tax", 403)
	check(accountant, "tax", 200)
	check(owner, "invoice", 200)
	if body := check(owner, "tax", 200); !strings.Contains(body, "buyer-private") || !strings.Contains(body, "seller-private") {
		t.Fatal("missing authorized TX detail")
	}
	var receipt struct {
		Paid string `json:"paid_on"`
	}
	if json.Unmarshal([]byte(check(owner, "receipt", 200)), &receipt) != nil || receipt.Paid != "2026-01-03" {
		t.Fatal("wrong payment civil date")
	}
	tax["docType"] = "ABB"
	check(owner, "tax", 404)
	tax["docType"] = "TX"
	tax["branchCode"] = "00003"
	check(owner, "tax", 404)
	tax["branchCode"] = "00002"
	row["net_satang"] = 106
	check(owner, "tax", 404)
	row["net_satang"] = 107
	row["client_id"] = "changed"
	check(owner, "invoice", 404)
	row["client_id"] = "buyer"
	payment["verification_state"] = "unverified"
	check(owner, "receipt", 404)
	payment["verification_state"] = "verified"
	payment["receipt_amount_satang"] = 200
	check(owner, "receipt", 404)
	payment["receipt_amount_satang"] = 107
	store.rows["payments"] = []erpwire.Row{{"id": "reversal-or-refund"}}
	check(owner, "receipt", 404)
	store.rows["payments"] = nil
	store.rows["invoice_receipts"] = []erpwire.Row{payment, payment}
	check(owner, "receipt", 404)
	row["status"] = "draft"
	row["issued_snapshot_id"] = nil
	check(owner, "receipt", 404)
	check(owner, "tax", 404)
	store.rows["invoice_items"] = []erpwire.Row{{"amount_satang": 99}}
	check(owner, "invoice", 404)
	store.rows["invoice_items"][0]["amount_satang"] = 100
	check(owner, "invoice", 200)
}
