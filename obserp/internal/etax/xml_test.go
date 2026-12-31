package etax

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/money"
)

func sale(kind string) Document {
	// Synthetic corporate IDs with generated check digits.
	return Document{
		Kind: kind, Number: "DEMO-1", IssueDate: "2026-12-20", CreatedAt: time.Date(2026, 12, 19, 18, 30, 0, 0, time.UTC),
		Seller: Party{
			Name: "ผู้ขาย & ตัวอย่าง", TaxID: "0105599111112", BranchCode: "00002", Address: "1 ซอยทดสอบ",
			Postcode: "10200", BuildingNumber: "1", ProvinceCode: "10", DistrictCode: "1001", SubdistrictCode: "100101",
		},
		Buyer:     Party{Name: "ผู้ซื้อตัวอย่าง", TaxID: "0105599222224", BranchCode: "00000", Address: "2 ถนนทดสอบ", Postcode: "10200"},
		Lines:     []Line{{Description: "ค่าบริการ <ทดสอบ>", UnitCode: "E48", Quantity: 2, UnitPriceSatang: 125, NetSatang: 250, TaxType: Exempt}},
		NetSatang: 250, TotalSatang: 250,
	}
}

func mixedSale() Document {
	d := sale(TaxInvoice)
	d.Lines = append(d.Lines,
		Line{Description: "ที่พัก", UnitCode: "DAY", Quantity: 2, UnitPriceSatang: 10000, NetSatang: 20000, TaxType: VAT, VATBasisPoints: 700, VATSatang: 1400},
		Line{Description: "สินค้า", UnitCode: "C62", Quantity: 1, UnitPriceSatang: 50, NetSatang: 50, TaxType: VAT, VATBasisPoints: 700, VATSatang: 4},
		Line{Description: "สินค้าอัตราศูนย์", UnitCode: "C62", Quantity: 1, UnitPriceSatang: 100, NetSatang: 100, TaxType: VAT},
	)
	d.NetSatang, d.VATSatang, d.TotalSatang = 20400, 1404, 21804
	return d
}

func TestUnsignedXML(t *testing.T) {
	for _, tc := range []struct {
		d                  Document
		prefix, code, name string
	}{
		{sale(Receipt), "Receipt", "T01", "ใบเสร็จรับเงิน"},
		{mixedSale(), "TaxInvoice", "388", "ใบกำกับภาษี"},
	} {
		t.Run(tc.prefix, func(t *testing.T) {
			b, err := UnsignedXML(tc.d)
			if err != nil {
				t.Fatal(err)
			}
			second, err := UnsignedXML(tc.d)
			if err != nil || !bytes.Equal(b, second) {
				t.Fatal("non-deterministic")
			}
			var doc struct {
				XMLName xml.Name
				Type    string `xml:"ExchangedDocument>TypeCode"`
				Name    string `xml:"ExchangedDocument>Name"`
				Seller  struct {
					XMLName xml.Name
					Name    string
					ID      string `xml:"SpecifiedTaxRegistration>ID"`
				} `xml:"SupplyChainTradeTransaction>ApplicableHeaderTradeAgreement>SellerTradeParty"`
				Lines []struct {
					Product string `xml:"SpecifiedTradeProduct>Name"`
					Tax     string `xml:"SpecifiedLineTradeSettlement>ApplicableTradeTax>TypeCode"`
				} `xml:"SupplyChainTradeTransaction>IncludedSupplyChainTradeLineItem"`
			}
			if err := xml.Unmarshal(b, &doc); err != nil {
				t.Fatal(err)
			}
			ns := "urn:etda:uncefact:data:standard:" + tc.prefix
			if doc.XMLName.Local != tc.prefix+"_CrossIndustryInvoice" || doc.XMLName.Space != ns+"_CrossIndustryInvoice:2" ||
				doc.Seller.XMLName.Space != ns+"_ReusableAggregateBusinessInformationEntity:2" || doc.Type != tc.code || doc.Name != tc.name {
				t.Fatal("document identity")
			}
			if doc.Seller.Name != tc.d.Seller.Name || doc.Seller.ID != tc.d.Seller.TaxID+tc.d.Seller.BranchCode || len(doc.Lines) != len(tc.d.Lines) {
				t.Fatal("seller or line count changed")
			}
			for i, line := range doc.Lines {
				if line.Product != tc.d.Lines[i].Description || line.Tax != tc.d.Lines[i].TaxType {
					t.Fatalf("line %d description or tax type changed", i+1)
				}
			}
			s := string(b)
			if strings.Contains(s, "Signature") || strings.Contains(s, "pending") || strings.Contains(s, "<ทดสอบ>") {
				t.Fatal("signature, internal state or unescaped data leaked")
			}
			for _, want := range []string{
				`schemeAgencyID="ETDA" schemeVersionID="v2.0">ER3-2560`,
				`schemeID="TXID">` + tc.d.Buyer.TaxID + "00000",
				`<ram:IssueDateTime>2026-12-20T01:30:00+07:00`,
				`<ram:CreationDateTime>2026-12-20T01:30:00+07:00`,
				`<ram:BilledQuantity unitCode="E48">2`,
				`<ram:ChargeAmount currencyID="THB">1.25`,
			} {
				if !strings.Contains(s, want) {
					t.Fatal("guideline, registration, timestamp or quantity missing")
				}
			}
			header, _, found := strings.Cut(s, "<ram:IncludedSupplyChainTradeLineItem>")
			if !found {
				t.Fatal("missing lines")
			}
			if tc.d.Kind == Receipt {
				if strings.Contains(s, ">VAT<") || !strings.Contains(header, `<ram:GrandTotalAmount currencyID="THB">2.50`) {
					t.Fatal("exemption lost")
				}
				return
			}
			if strings.Count(header, "<ram:ApplicableTradeTax>") != 3 {
				t.Fatal("expected three distinct tax groups")
			}
			for _, want := range []string{
				`<ram:TypeCode>VAT</ram:TypeCode><ram:CalculatedRate>7.00</ram:CalculatedRate><ram:BasisAmount currencyID="THB">200.50</ram:BasisAmount><ram:CalculatedAmount currencyID="THB">14.04`,
				`<ram:TypeCode>VAT</ram:TypeCode><ram:CalculatedRate>0.00</ram:CalculatedRate><ram:BasisAmount currencyID="THB">1.00`,
				`<ram:TypeCode>FRE</ram:TypeCode><ram:CalculatedRate>0.00</ram:CalculatedRate><ram:BasisAmount currencyID="THB">2.50`,
				`<ram:LineTotalAmount currencyID="THB">204.00`,
				`<ram:TaxBasisTotalAmount currencyID="THB">201.50`,
				`<ram:TaxTotalAmount currencyID="THB">14.04`,
				`<ram:GrandTotalAmount currencyID="THB">218.04`,
			} {
				if !strings.Contains(header, want) {
					t.Errorf("missing %s", want)
				}
			}
		})
	}
}

func TestSubdistricts(t *testing.T) {
	var count uint32
	for i, r := range subdistricts {
		if r[0] > r[1] || i > 0 && subdistricts[i-1][1] >= r[0] {
			t.Fatalf("invalid code range %d", i)
		}
		count += r[1] - r[0] + 1
	}
	if count != 8927 {
		t.Fatalf("got %d RD v2.0 subdistrict codes", count)
	}
	for _, tc := range []struct {
		code string
		ok   bool
	}{
		{"100100", false}, {"100101", true}, {"100112", true}, {"100113", false}, {"1001๐๑", false},
		{"1001xy", false}, {"970596", true}, {"970597", false},
	} {
		p := Party{ProvinceCode: tc.code[:2], DistrictCode: tc.code[:4], SubdistrictCode: tc.code}
		if p.validLocation() != tc.ok {
			t.Errorf("location %s", tc.code)
		}
	}
}

func TestInvalidDocument(t *testing.T) {
	for name, change := range map[string]func(*Document){
		"kind":                    func(d *Document) { d.Kind = "T03" },
		"exempt only tax invoice": func(d *Document) { d.Kind = TaxInvoice },
		"receipt ID length":       func(d *Document) { d.Number = strings.Repeat("A", 17) },
		"bad date":                func(d *Document) { d.IssueDate = "2026-02-29" },
		"future issue":            func(d *Document) { d.IssueDate = "2026-12-21" },
		"no creation":             func(d *Document) { d.CreatedAt = time.Time{} },
		"branch":                  func(d *Document) { d.Buyer.BranchCode = "" },
		"tax ID":                  func(d *Document) { d.Seller.TaxID = "0105599111113" },
		"postcode":                func(d *Document) { d.Seller.Postcode = "a0000" },
		"address hierarchy":       func(d *Document) { d.Seller.SubdistrictCode = "101001" },
		"unlisted subdistrict":    func(d *Document) { d.Seller.SubdistrictCode = "100113" },
		"invalid buyer address":   func(d *Document) { d.Buyer.DistrictCode = "1001" },
		"empty":                   func(d *Document) { d.Lines = nil },
		"unsafe text":             func(d *Document) { d.Buyer.Address = "\x01" },
		"identifier":              func(d *Document) { d.Lines[0].Description = "HN 65118700" },
		"labelled personal ID":    func(d *Document) { d.Buyer.Address = "Tax ID 1101700230708" },
		"clinical text": func(d *Document) {
			d.Lines[0].Description = "รหัสโรค E11.9 เบิกประกันได้ไหม"
		},
		"clinical address":               func(d *Document) { d.Seller.Address = "E11.9" },
		"Thai condition":                 func(d *Document) { d.Lines[0].Description = "เบาหวาน" },
		"Thai condition with word break": func(d *Document) { d.Lines[0].Description = "เบา\u200bหวาน" },
		"adjacent numbers and split personal ID": func(d *Document) {
			line := d.Lines[0]
			d.Lines = nil
			for _, text := range []string{"8", "1101700", "230708"} {
				line.Description = text
				d.Lines = append(d.Lines, line)
			}
			d.NetSatang, d.TotalSatang = 750, 750
		},
		"Thai condition in party":   func(d *Document) { d.Buyer.Name = "ผู้ป่วยโรคไต" },
		"Thai condition in address": func(d *Document) { d.Buyer.Address = "มะเร็งเต้านม" },
		"split identifier": func(d *Document) {
			d.Lines[0].Description = "HN"
			second := d.Lines[0]
			second.Description = "65118700"
			d.Lines = append(d.Lines, second)
			d.NetSatang, d.TotalSatang = 500, 500
		},
		"split personal ID": func(d *Document) {
			d.Lines[0].Description = "1101700"
			second := d.Lines[0]
			second.Description = "230708"
			d.Lines = append(d.Lines, second)
			d.NetSatang, d.TotalSatang = 500, 500
		},
		"quantity":               func(d *Document) { d.Lines[0].Quantity = 0 },
		"unit code":              func(d *Document) { d.Lines[0].UnitCode = "" },
		"unknown unit code":      func(d *Document) { d.Lines[0].UnitCode = "QQQ" },
		"unit price":             func(d *Document) { d.Lines[0].UnitPriceSatang = -1 },
		"overflow":               func(d *Document) { d.Lines[0].Quantity = math.MaxInt64 },
		"missing classification": func(d *Document) { d.Lines[0].TaxType = "" },
		"taxed exempt":           func(d *Document) { d.Lines[0].VATBasisPoints = 700 },
		"wrong VAT rate":         func(d *Document) { d.Lines[0].TaxType = VAT; d.Lines[0].VATBasisPoints = 600 },
		"wrong VAT":              func(d *Document) { d.Lines[0].TaxType = VAT; d.Lines[0].VATBasisPoints = 700 },
		"line amount":            func(d *Document) { d.Lines[0].NetSatang-- },
		"tax total":              func(d *Document) { d.VATSatang++ },
		"net total":              func(d *Document) { d.NetSatang++ },
		"gross total":            func(d *Document) { d.TotalSatang++ },
	} {
		t.Run(name, func(t *testing.T) {
			d := sale(Receipt)
			change(&d)
			b, err := UnsignedXML(d)
			if err == nil || b != nil {
				t.Fatal("invalid document emitted")
			}
			if strings.Contains(err.Error(), d.Seller.TaxID) || strings.Contains(err.Error(), "65118700") {
				t.Fatal("input leaked")
			}
		})
	}
	var line Line
	if json.Unmarshal([]byte(`{"quantity":1.25}`), &line) == nil {
		t.Fatal("fractional quantity silently changed")
	}
}

func TestSafeLimit(t *testing.T) {
	d := sale(Receipt)
	d.Lines[0].Quantity = 1
	d.Lines[0].UnitPriceSatang = int64(money.MaxSafeSatang)
	d.Lines[0].NetSatang = d.Lines[0].UnitPriceSatang
	d.NetSatang, d.TotalSatang = d.Lines[0].NetSatang, d.Lines[0].NetSatang
	b, err := UnsignedXML(d)
	if err != nil || !bytes.Contains(b, []byte(">90071992547409.91<")) {
		t.Fatal("precision lost at safe limit", err)
	}
	d.Lines = append(d.Lines, d.Lines[0])
	if b, err = UnsignedXML(d); err == nil || b != nil {
		t.Fatal("unsafe sum accepted")
	}
}
