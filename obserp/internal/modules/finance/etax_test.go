package finance

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

func TestETaxIssuedDocument(t *testing.T) {
	now := time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC)
	owner := makeFinanceActor(t, now, erpwire.Owner, "finance:access")
	const invoice = "11111111-2222-4444-8888-666666666666"
	const paymentID = "aaaaaaaa-2222-4444-8888-666666666666"
	const number = "TX-00002-2026-000001"
	const endpoint = "/api/v2/finance/invoices/" + invoice + "/etax"
	const common = `"org_id":"22222222-2222-4222-8222-222222222222","expected_number":"` + number + `","seller_postcode":"10200","buyer_postcode":"10100","building_number":"1","subdistrict_code":"100101","lines":[{"unit_code":"C62","tax_type":"VAT"}]}`
	const tax = `{"kind":"tax",` + common
	const registered = "2026-01-05T11:18:00+07:00"
	const receipt = `{"kind":"receipt","payment_id":"` + paymentID + `","receipt_number":"RC-001","receipt_issued_at":"` + registered + `",` + common
	report := map[string]any{"rateBps": 700, "baseSatang": 10000, "vatSatang": 700}
	rates := []any{report}
	header := erpwire.Row{"doc_no": number, "status": "paid", "client_id": "buyer", "issued_snapshot_id": "frozen", "branch_code": "00002", "operating_site_code": "WEST", "issue_date": "2026-01-01", "prices_include_vat": false, "subtotal_satang": 10000, "discount_satang": 0, "vat_satang": 700, "wht_satang": 0, "total_satang": 10700, "net_satang": 10700, "tax_breakdown": rates}
	doc := map[string]any{"number": number, "issueDate": "2026-01-01", "pricesIncludeVat": false, "subtotalSatang": 10000, "discountSatang": 0, "vatSatang": 700, "whtSatang": 0, "whtRateBps": 0, "totalSatang": 10700, "amountDueSatang": 10700, "vatByRate": rates}
	line := map[string]any{"description": "กล่อง & ถุง", "amountSatang": 10000, "quantity": json.Number("2.000"), "unit": "C62", "unitPriceSatang": 5000, "taxRateBps": 700}
	buyer := map[string]any{"id": "buyer", "name": "ผู้ซื้อตัวอย่าง", "taxId": "0105599222224", "address": "2 ถนนทดสอบ", "branchCode": "00000"}
	snapshot := map[string]any{"kind": "operational_invoice", "version": 1, "document": doc,
		"seller": map[string]any{"legalName": "ผู้ขาย", "taxId": "0105599111112", "address": "1 ซอยทดสอบ", "branchCode": "00002", "vatRegistered": true}, "buyer": buyer,
		"taxInvoice": map[string]any{"docType": "TX", "branchCode": "00002"}, "lines": []any{line}}
	payment := erpwire.Row{"id": paymentID, "client_id": "buyer", "paid_at": "2026-01-02T17:00:00Z", "method": "transfer", "amount_satang": 10700, "receipt_amount_satang": 10700, "verification_state": "verified"}
	store := &stubFinanceStore{rows: map[string][]erpwire.Row{"invoices": {header}, "invoice_snapshots": {{"snapshot": snapshot, "issued_at": "2026-01-01T03:00:00+07:00"}}, "invoice_receipts": {payment}}}
	send := func(actor erpwire.Actor, path, body, site string, want int) string {
		t.Helper()
		h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }, func() time.Time { return now })
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if site != "" {
			req.Header.Set(rpcutil.OperatingSiteHeader, site)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want || rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("HTTP %d, expected %d with no-store", rec.Code, want)
		}
		if want != 200 {
			var p map[string]string
			if json.Unmarshal(rec.Body.Bytes(), &p) != nil || len(p) != 1 || p["error"] == "" || strings.Contains(rec.Body.String(), "01055") {
				t.Fatal("unexpected error details")
			}
		}
		return rec.Body.String()
	}
	check := func(body string, want int) string { t.Helper(); return send(owner, endpoint, body, "*", want) }
	line["description"] = "รหัสโรค E11.9 เบิกประกันได้ไหม"
	check(tax, 422)
	line["description"] = "กล่อง & ถุง"
	for _, tc := range []struct{ input, kind, code, date, number string }{{tax, "tax", "388", "2026-01-01", number}, {receipt, "receipt", "T01", "2026-01-05", "RC-001"}} {
		result := check(tc.input, 200)
		if result != check(tc.input, 200) {
			t.Fatal("repeat changed artifact")
		}
		var r struct {
			ID, Kind, Number, Status, SHA256, XML string
			Org                                   string `json:"org_id"`
			Date                                  string `json:"issue_date"`
			Total                                 int64  `json:"total_satang"`
			VAT                                   int64  `json:"vat_satang"`
		}
		if json.Unmarshal([]byte(result), &r) != nil || r.Status != "awaiting_signature" || r.ID != invoice || r.Org != owner.OrgID() || r.Kind != tc.kind || r.Number != tc.number || r.Date != tc.date || r.Total != 10700 || r.VAT != 700 || r.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(r.XML))) {
			t.Fatal("response or digest differs from source")
		}
		for _, fragment := range []string{">" + tc.code + "<", "กล่อง &amp; ถุง", "0105599222224", tc.number, ">107.00<"} {
			if !strings.Contains(r.XML, fragment) {
				t.Fatalf("missing XML detail for %s", tc.kind)
			}
		}
	}
	t.Run("SigningHTTP", func(t *testing.T) { testETaxSigningHTTP(t, store, now, endpoint, tax, receipt) })
	send(makeFinanceActor(t, now, erpwire.Admin, "finance:access"), endpoint, tax, "", 403)
	send(makeFinanceActor(t, now, erpwire.Owner, "quotes:access"), endpoint, tax, "", 403)
	send(owner, endpoint, tax, "EAST", 409)
	send(owner, endpoint+"?kind=tax", tax, "", 400)
	check(strings.Replace(tax, "22222222-", "33333333-", 1), 409)
	check(strings.Replace(tax, number, "TX-OLD", 1), 409)
	check(strings.Replace(receipt, paymentID, invoice, 1), 409)
	check(strings.Replace(receipt, "RC-001", number, 1), 422)
	for _, stamp := range []string{"", "2026-01-02T23:59:00+07:00", "2026-01-05T11:18:00Z", "2026-01-05T11:18:40+07:00", "2027-01-05T11:18:00+07:00"} {
		check(strings.Replace(receipt, registered, stamp, 1), 422)
	}
	check(strings.Replace(tax, "{", `{"total_satang":1,`, 1), 400)
	check(tax+"{}", 400)
	check(strings.Replace(tax, "C62", "DAY", 1), 422)
	// Adjacent printed stock numbers are valid, but cannot hide a split ID.
	const detail = `{"unit_code":"C62","tax_type":"VAT"}`
	three := strings.Replace(tax, detail, detail+","+detail+","+detail, 1)
	item := func(label string, amount int) map[string]any {
		return map[string]any{"description": label, "amountSatang": amount, "quantity": 1, "unit": "C62", "unitPriceSatang": amount, "taxRateBps": 700}
	}
	last := item("230706", 5000)
	snapshot["lines"] = []any{item("8", 2500), item("1101700", 2500), last}
	check(three, 200)
	last["description"] = "230708"
	if body := check(three, 422); strings.Contains(body, "1101700") || strings.Contains(body, "230708") {
		t.Fatal("split personal identifier returned to caller")
	}
	snapshot["lines"] = []any{line}
	for _, address := range []string{"81101700230708", "เบา\u200bหวาน", "๘๑๑๐๑๗๐๐๒๓๐๗๐๘"} {
		check(strings.Replace(tax, `"building_number":"1"`, `"building_number":"`+address+`"`, 1), 422)
	}
	check(strings.Replace(tax, "VAT", "FRE", 1), 422)
	check(strings.Replace(tax, "100101", "100113", 1), 422)
	check(strings.Replace(tax, `{"unit_code":"C62","tax_type":"VAT"}`, "", 1), 422)
	store.rows["fx_documents"] = []erpwire.Row{{"id": "usd"}}
	check(tax, 422)
	delete(store.rows, "fx_documents")
	payment["verification_state"] = "pending"
	check(receipt, 404)
	payment["verification_state"] = "verified"
	store.rows["payments"] = []erpwire.Row{{"id": "reversal"}}
	check(receipt, 404)
	delete(store.rows, "payments")
	header["status"] = "partially_paid"
	check(receipt, 404)
	header["status"] = "paid"
	buyer["branchCode"] = nil
	check(tax, 422)
	buyer["branchCode"] = "00000"
	line["quantity"] = json.Number("2.001")
	check(tax, 422)
	line["quantity"] = 2
	report["vatSatang"] = 699
	check(tax, 422)
	report["vatSatang"] = 700
	doc["pricesIncludeVat"], header["prices_include_vat"] = true, true
	doc["subtotalSatang"], header["subtotal_satang"], line["amountSatang"], line["unitPriceSatang"] = 10700, 10700, 10700, 5350
	check(tax, 200)
	line["taxRateBps"], report["rateBps"], report["baseSatang"], report["vatSatang"] = 0, 0, 10700, 0
	doc["vatSatang"], header["vat_satang"] = 0, 0
	check(tax, 200)
	check(strings.Replace(tax, "VAT", "FRE", 1), 422)
	check(strings.Replace(receipt, "VAT", "FRE", 1), 200)
	header["status"] = "draft"
	check(tax, 404)
}
