package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/etax"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

// Use the finance fixture's authenticated owner and the normal issuance and settlement commands.
func TestETaxNative(t *testing.T) {
	t.Parallel()
	ctx, tdb, db := startCRMTestPostgres(t)
	seed, err := os.ReadFile("testdata/roles184_branch_finance.sql")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(string(seed))
	const owner = `
		set local role authenticated;
		select set_config('request.jwt.claim.sub',pg_temp.bf_id(10)::text,true),
			set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.bf_id(10),
				'session_id',pg_temp.bf_id(110),'role','authenticated','aal','aal1')::text,true);
	`
	exec(owner + `
		select public.update_tax_business_profile(pg_temp.bf_id(1),'ผู้ขาย & ตัวอย่าง','1 ซอยทดสอบ','0105599111112',true,700,true,'HQ');
		insert into public.clients(org_id,id,name,billing_address,tax_id,branch_code)
			values(pg_temp.bf_id(1),pg_temp.bf_id(201),'ผู้ซื้อตัวอย่าง','2 ถนนทดสอบ','0105599222224','00002');
		insert into public.invoices(org_id,id,client_id,number,prices_include_vat,operating_site_code)
			values(pg_temp.bf_id(1),pg_temp.bf_id(202),pg_temp.bf_id(201),'DRAFT-ETAX',true,'00000');
		insert into public.invoice_items(org_id,invoice_id,position,description,unit,quantity,unit_price_satang,tax_rate_bps) values
			(pg_temp.bf_id(1),pg_temp.bf_id(202),0,'ค่าบริการ <ทดสอบ>','E48',2,10700,700),
			(pg_temp.bf_id(1),pg_temp.bf_id(202),1,'สินค้าอัตราศูนย์','C62',1,100,0),
			(pg_temp.bf_id(1),pg_temp.bf_id(202),2,'สินค้ายกเว้น','C62',2,125,0);
		select public.issue_tax_invoice(org_id,id,version,gen_random_uuid(),'TX','00000')
			from public.invoices where id=pg_temp.bf_id(202);
		select public.review_payment_claim_with_evidence(pg_temp.bf_id(1),
			public.submit_internal_payment_claim(pg_temp.bf_id(1),pg_temp.bf_id(202),21750,'Test transfer',gen_random_uuid()),
			21750,'Test transfer',gen_random_uuid(),'verified',(now() at time zone 'Asia/Bangkok')::date,'transfer');
		update public.clients set name='Changed after issue',tax_id=null where id=pg_temp.bf_id(201);
	`)
	var org, invoice, number, day, payment string
	var issuedAt, paidAt time.Time
	err = conn.QueryRow(ctx, `
		select i.org_id,i.id,s.number,s.snapshot->'document'->>'issueDate',s.issued_at,p.id,p.paid_at
		from public.invoices i join public.invoice_snapshots s on s.id=i.issued_snapshot_id
		join public.invoice_receipts p on p.invoice_id=i.id
		where i.id=pg_temp.bf_id(202) and i.status='paid' and p.verification_state='verified'
		and p.amount_satang=21750 and p.receipt_amount_satang=21750`).Scan(&org, &invoice, &number, &day, &issuedAt, &payment, &paidAt)
	if err != nil {
		t.Fatal(err)
	}
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	exec("update auth.users set encrypted_password=$1 where email like 'r184f%@synthetic.invalid'", hash)
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{CookieMasterKey: testDaemonKey(64)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := httptest.NewServer(rt.server)
	defer server.Close()
	client := server.Client()
	login := func(n int) *http.Cookie {
		return loginUserForFrontier(t, client, server.URL, fmt.Sprintf("r184f%d@synthetic.invalid", n), password)
	}
	cookie, accountant, otherSite := login(10), login(127), login(12)
	path := "/api/v2/finance/invoices/" + invoice
	// The two accountants have the same role. Only the first has access to site 00000.
	for _, preview := range []struct {
		kind string
		who  *http.Cookie
		want int
	}{{"receipt", cookie, 200}, {"tax", accountant, 200}, {"tax", otherSite, 404}} {
		r := doSameOriginReq(t, client, http.MethodGet, server.URL, path+"/print?kind="+preview.kind, nil, preview.who)
		b := string(readAllClose(t, r))
		if r.StatusCode != preview.want || strings.Contains(b, number) != (preview.want == 200) ||
			strings.Contains(b, payment) != (preview.kind == "receipt") ||
			strings.Contains(b, "0105599") || strings.Contains(b, "tax_id") || strings.Contains(b, "Test transfer") {
			t.Fatalf("invalid or sensitive %s preview, HTTP %d, want %d", preview.kind, r.StatusCode, preview.want)
		}
	}
	post := func(who *http.Cookie, body string, want int, code string) []byte {
		t.Helper()
		r := doSameOriginReq(t, client, http.MethodPost, server.URL, path+"/etax", json.RawMessage(body), who)
		b := readAllClose(t, r)
		if r.StatusCode != want {
			t.Fatalf("prepare e-Tax: HTTP %d, want %d", r.StatusCode, want)
		}
		cache := r.Header.Get("Cache-Control")
		if !strings.Contains(cache, "no-store") || !strings.Contains(cache, "private") {
			t.Fatal("missing private, no-store")
		}
		if want != 200 {
			var problem map[string]string
			if json.Unmarshal(b, &problem) != nil || len(problem) != 1 || problem["error"] != code {
				t.Fatalf("expected only the safe error code %q", code)
			}
		}
		return b
	}
	const descriptors = `"seller_postcode":"10200","building_number":"1","subdistrict_code":"100101","buyer_postcode":"10200",
		"lines":[{"unit_code":"E48","tax_type":"VAT"},{"unit_code":"C62","tax_type":"VAT"},{"unit_code":"C62","tax_type":"FRE"}]`
	tax := fmt.Sprintf(`{"kind":"tax","org_id":%q,"expected_number":%q,%s}`, org, number, descriptors)
	registered := time.Now().In(time.FixedZone("ICT", 7*3600)).Truncate(time.Minute)
	receipt := fmt.Sprintf(`{"kind":"receipt","org_id":%q,"expected_number":%q,"payment_id":%q,"receipt_number":"RC-001","receipt_issued_at":%q,%s}`, org, number, payment, registered.Format(time.RFC3339), descriptors)
	doc := etax.Document{
		Kind: etax.TaxInvoice, Number: number, IssueDate: day, CreatedAt: issuedAt,
		Seller: etax.Party{Name: "ผู้ขาย & ตัวอย่าง", Address: "1 ซอยทดสอบ", TaxID: "0105599111112", BranchCode: "00000",
			Postcode: "10200", BuildingNumber: "1", ProvinceCode: "10", DistrictCode: "1001", SubdistrictCode: "100101"},
		Buyer: etax.Party{Name: "ผู้ซื้อตัวอย่าง", Address: "2 ถนนทดสอบ", TaxID: "0105599222224", BranchCode: "00002", Postcode: "10200"},
		Lines: []etax.Line{
			{Description: "ค่าบริการ <ทดสอบ>", UnitCode: "E48", Quantity: 2, UnitPriceSatang: 10000, NetSatang: 20000, TaxType: etax.VAT, VATBasisPoints: 700, VATSatang: 1400},
			{Description: "สินค้าอัตราศูนย์", UnitCode: "C62", Quantity: 1, UnitPriceSatang: 100, NetSatang: 100, TaxType: etax.VAT},
			{Description: "สินค้ายกเว้น", UnitCode: "C62", Quantity: 2, UnitPriceSatang: 125, NetSatang: 250, TaxType: etax.Exempt},
		},
		NetSatang: 20350, VATSatang: 1400, TotalSatang: 21750,
	}
	check := func(kind, request string, expected etax.Document) {
		t.Helper()
		want, err := etax.UnsignedXML(expected)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			var got struct {
				ID, Kind, Number, Status, SHA256, XML string
				Org                                   string `json:"org_id"`
				Day                                   string `json:"issue_date"`
				Total                                 int64  `json:"total_satang"`
				VAT                                   int64  `json:"vat_satang"`
			}
			if err := json.Unmarshal(post(cookie, request, 200, ""), &got); err != nil {
				t.Fatal(err)
			}
			if got.ID != invoice || got.Org != org || got.Kind != kind || got.Number != expected.Number ||
				got.Status != "awaiting_signature" || got.Day != expected.IssueDate || got.Total != expected.TotalSatang ||
				got.VAT != expected.VATSatang || got.XML != string(want) || got.SHA256 != fmt.Sprintf("%x", sha256.Sum256(want)) {
				t.Fatalf("wrong %s response, frozen XML or digest", kind)
			}
		}
	}
	check("tax", tax, doc)
	doc.Kind, doc.Number, doc.CreatedAt = etax.Receipt, "RC-001", registered
	doc.IssueDate = registered.Format(time.DateOnly)
	check("receipt", receipt, doc)
	post(accountant, tax, 403, "forbidden")
	post(otherSite, tax, 403, "forbidden")
	post(login(13), receipt, 403, "forbidden") // group CFO
	post(cookie, strings.Replace(tax, org, uuid.NewString(), 1), 409, "identity_changed")
	post(cookie, strings.Replace(tax, number, "STALE", 1), 409, "identity_changed")
	post(cookie, strings.Replace(receipt, payment, uuid.NewString(), 1), 409, "identity_changed")
	post(cookie, strings.Replace(tax, "{", `{"total_satang":1,`, 1), 400, "bad_request")
	post(cookie, strings.Replace(tax, "E48", "C62", 1), 422, "etax_lines")
	post(cookie, strings.Replace(tax, "100101", "100113", 1), 422, "etax_address")
	post(cookie, strings.Replace(tax, `"building_number":"1"`, `"building_number":"เบาหวาน"`, 1), 422, "etax_invalid")
	post(cookie, strings.Replace(receipt, "RC-001", "ผู้ป่วยโรคไต", 1), 422, "etax_invalid")
	post(cookie, strings.Replace(receipt, "RC-001", "81101700230708", 1), 422, "etax_invalid")
	post(cookie, strings.Replace(tax, `"building_number":"1"`, `"building_number":"เบา\u200bหวาน"`, 1), 422, "etax_invalid")
	post(cookie, strings.Replace(receipt, "RC-001", "", 1), 422, "etax_receipt")
	post(cookie, strings.Replace(receipt, registered.Format(time.RFC3339), paidAt.AddDate(0, 0, -1).In(registered.Location()).Truncate(time.Minute).Format(time.RFC3339), 1), 422, "etax_receipt")
	exec(owner + `
		select public.reverse_payment(org_id,id,'Test reversal',(now() at time zone 'Asia/Bangkok')::date,gen_random_uuid())
		from public.invoice_receipts where invoice_id=pg_temp.bf_id(202);
	`)
	post(cookie, receipt, 404, "not_found")
	chooseSite := func(site string) {
		t.Helper()
		changed := doSameOriginReq(t, client, http.MethodPut, server.URL, "/api/v2/workspace/branches/current", map[string]string{"site_code": site}, cookie)
		readAllClose(t, changed)
		if changed.StatusCode != 200 {
			t.Fatalf("change operating site: HTTP %d", changed.StatusCode)
		}
	}
	chooseSite("00000")
	post(cookie, tax, 200, "")
	chooseSite("00001")
	post(cookie, tax, 404, "not_found")
}
