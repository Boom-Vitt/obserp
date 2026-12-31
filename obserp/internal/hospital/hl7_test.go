package hospital

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// tDFT is a discharge-day message: a split-payer room charge, a drug line coded
// in TMT, a line without a transaction ID, a credit note and a void. The PID,
// the attending doctor and the diagnosis are there to prove they are dropped.
var tDFT = strings.Join([]string{
	`MSH|^~\&|HIS|DGH9|OBSERP|ERP|20261221101500||DFT^P03^DFT_P03|MSG00001|P|2.5`,
	`EVN|P03|20261221101500`,
	`PID|1||HN123456^^^DGH9||สมชาย^ใจดี||19800101|M|||123 Rama 2 Rd^^Bangkok`,
	`PV1|1|I|WARD5^501^A||||0412^Wong^Somsak||||||||||||AN6900123|INS`,
	`FT1|1|TX1001||20261221|20261221|CG|ROOM01^Private room^L|||1|8500.00&THB||WARD5|INSURER_GOP|6800.00&THB||||J18.9^Pneumonia^I10`,
	`FT1|2|TX1002||20261221||CG|100005^Paracetamol 500 mg^TMT|||20|40.50||PHARM|SSO`,
	`FT1|3|||20261221||CG|CONS^Consult^L|||1|1200`,
	`FT1|4|TX0999||20261221||CD|ROOM01^Private room^L|||1|-500.00||WARD5|INSURER_GOP`,
	`FT1|5|TX0998||20261221||CD`,
}, "\r")

func TestHospitalHL7ParseDFTP03(t *testing.T) {
	want := Batch{
		HospitalID: "DGH9", SendingApp: "HIS", MsgControlID: "MSG00001", BusinessDate: "2026-12-21",
		Charges: []Charge{
			{TxnRef: "TX1001", Type: ChargeTypeCharge, EncounterRef: "AN6900123", CostCenter: "WARD5", ChargeCode: "ROOM01", RevenueClass: RevMedical,
				Payers: []PayerAmount{{PayerInsurer, 680_000}, {PayerSelfPay, 170_000}}},
			{TxnRef: "TX1002", Type: ChargeTypeCharge, EncounterRef: "AN6900123", CostCenter: "PHARM", TMTCode: "100005", RevenueClass: RevMedical,
				Payers: []PayerAmount{{PayerSSO, 4_050}}},
			// No FT1-2 and no FT1-13: the line is named after the message and costed to the ward.
			{TxnRef: "MSG00001-3", Type: ChargeTypeCharge, EncounterRef: "AN6900123", CostCenter: "WARD5", ChargeCode: "CONS", RevenueClass: RevMedical,
				Payers: []PayerAmount{{PayerSelfPay, 120_000}}},
			{TxnRef: "MSG00001-4", Type: ChargeTypeCredit, ReversesTxnRef: "TX0999", EncounterRef: "AN6900123",
				Payers: []PayerAmount{{PayerInsurer, 50_000}}},
			{TxnRef: "MSG00001-5", Type: ChargeTypeVoid, ReversesTxnRef: "TX0998", EncounterRef: "AN6900123"},
		},
	}
	for name, msg := range map[string]string{
		"carriage returns": tDFT,
		"newlines":         strings.ReplaceAll(tDFT, "\r", "\n"),
		"MLLP frame":       "\x0b" + strings.ReplaceAll(tDFT, "\r", "\r\n") + "\x1c\r",
	} {
		got, err := ParseDFTP03(msg)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, want)
		}
	}
}

func TestHospitalHL7KeepsNoPatientOrClinicalData(t *testing.T) {
	batch, err := ParseDFTP03(tDFT)
	if err != nil {
		t.Fatal(err)
	}
	l := NewLedger()
	prior := tBatch("PRIOR",
		tCharge("TX0999", "AN6900123", "WARD5", "", PayerAmount{PayerInsurer, 90_000}),
		tCharge("TX0998", "AN6900123", "LAB", "", PayerAmount{PayerSelfPay, 30_000}),
	)
	if _, err := l.Ingest(prior); err != nil {
		t.Fatal(err)
	}
	res, err := l.Ingest(batch)
	if err != nil {
		t.Fatal(err)
	}
	// 8,500.00 + 40.50 + 1,200.00 - 500.00 credit - 300.00 void.
	if res.PostedSatang != 894_050 || !res.TieOut.Tied {
		t.Fatalf("posted = %d, tie-out %+v", res.PostedSatang, res.TieOut)
	}
	stored, _ := json.Marshal(struct {
		Batch  Batch
		Result IngestResult
		GL     []AccountBalance
	}{batch, res, l.TrialBalance("", "")})
	for _, secret := range []string{"สมชาย", "ใจดี", "HN123456", "19800101", "Rama", "Wong", "Somsak", "0412", "J18.9", "Pneumonia", "Private room", "Paracetamol", "Consult"} {
		if strings.Contains(string(stored), secret) {
			t.Errorf("%q from the HL7 message reached the ERP", secret)
		}
	}
}

func TestHospitalHL7Rejects(t *testing.T) {
	line := func(n int, replacement string) string {
		segments := strings.Split(tDFT, "\r")
		if replacement == "" {
			return strings.Join(append(segments[:n:n], segments[n+1:]...), "\r")
		}
		segments[n] = replacement
		return strings.Join(segments, "\r")
	}
	cases := []struct {
		name string
		msg  string
		want error
	}{
		{"empty", "", ErrHL7Structure},
		{"not HL7", `{"hello":"world"}`, ErrHL7Structure},
		{"other delimiters", strings.Replace(tDFT, `MSH|^~\&|`, `MSH|#~\&|`, 1), ErrHL7Structure},
		{"other message type", strings.Replace(tDFT, "DFT^P03^DFT_P03", "ADT^A01", 1), ErrHL7Structure},
		{"no PID", line(2, ""), ErrHL7Structure},
		{"no PV1", line(3, ""), ErrHL7Structure},
		{"two PV1", line(4, `PV1|1|O|||||||||||||||||VN1`), ErrHL7Structure},
		{"no FT1", strings.Join(strings.Split(tDFT, "\r")[:4], "\r"), ErrHL7Structure},
		{"short timestamp", strings.Replace(tDFT, "20261221101500||DFT", "2026||DFT", 1), ErrHL7Field},
		{"impossible date", strings.Replace(tDFT, "20261221101500||DFT", "20261341||DFT", 1), ErrHL7Field},
		{"no control id", strings.Replace(tDFT, "|MSG00001|", "||", 1), ErrHL7Field},
		{"no visit number", line(3, `PV1|1|I|WARD5`), ErrHL7Field},
		{"payment line", line(4, `FT1|1|TX1||20261221||PY|CASH|||1|100.00`), ErrHL7Field},
		{"three decimals", line(4, `FT1|1|TX1||20261221||CG|X|||1|12.345||WARD5`), ErrHL7Field},
		{"exponent", line(4, `FT1|1|TX1||20261221||CG|X|||1|1e3||WARD5`), ErrHL7Field},
		{"foreign currency", line(4, `FT1|1|TX1||20261221||CG|X|||1|100.00&USD||WARD5`), ErrHL7Field},
		{"negative charge", line(4, `FT1|1|TX1||20261221||CG|X|||1|-100.00||WARD5`), ErrHL7Field},
		{"charge without amount", line(4, `FT1|1|TX1||20261221||CG|X|||1|||WARD5`), ErrHL7Field},
		{"insured part above total", line(4, `FT1|1|TX1||20261221||CG|X|||1|100.00||WARD5|SSO|100.01`), ErrHL7Field},
		{"insured part without a plan", line(4, `FT1|1|TX1||20261221||CG|X|||1|100.00||WARD5||50.00`), ErrHL7Field},
		{"credit without its charge", line(4, `FT1|1|||20261221||CD|X|||1|100.00`), ErrHL7Field},
		{"extra chars in MSH-2", strings.Replace(tDFT, `MSH|^~\&|`, `MSH|^~\&X|`, 1), ErrHL7Structure},
		{"empty TMT code", line(4, `FT1|1|TX1||20261221||CG|^Paracetamol^TMT|||1|100.00||PHARM`), ErrHL7Field},
		{"negative insured part on charge", line(4, `FT1|1|TX1||20261221||CG|X|||1|100.00||WARD5|SSO|-50.00`), ErrHL7Field},
	}
	for _, c := range cases {
		_, err := ParseDFTP03(c.msg)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
		// A refusal names the field, never its content.
		if err != nil && (strings.Contains(err.Error(), "TX1") || strings.Contains(err.Error(), "USD") || strings.Contains(err.Error(), "12.345")) {
			t.Errorf("%s: error quotes the message: %v", c.name, err)
		}
	}

	// A message that parses can still be refused by the ledger's own rules.
	unknownPayer, err := ParseDFTP03(line(4, `FT1|1|TX1||20261221||CG|X|||1|100.00||WARD5|GOLD-CARD`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewLedger().Ingest(unknownPayer); !errors.Is(err, ErrPayerSplit) {
		t.Fatalf("unknown plan = %v", err)
	}
}

func TestHospitalHL7SplitsAndClasses(t *testing.T) {
	head := strings.Join(strings.Split(tDFT, "\r")[:4], "\r") + "\r"
	cases := []struct {
		ft1    string
		class  RevenueClass
		payers []PayerAmount
	}{
		{`FT1|1|A||20261221||CG|X|||1|1070.00||RETAIL-OTC`, RevRetail, []PayerAmount{{PayerSelfPay, 107_000}}},
		{`FT1|1|A||20261221||CG|X|||1|500.00||cosmetic-clinic|SELF_PAY|100.00`, RevCosmetic, []PayerAmount{{PayerSelfPay, 50_000}}},
		{`FT1|1|A||20261221||CG|X|||1|500.00||ICU|CSMBS|500.00`, RevMedical, []PayerAmount{{PayerCSMBS, 50_000}}},
		{`FT1|1|A||20261221||CG|X|||1|500.00||ICU|NHSO_UCEP|0.00`, RevMedical, []PayerAmount{{PayerSelfPay, 50_000}}},
		{`FT1|1|A||20261221||CG|X|||1|0.01&THB^UP||PARKING-B1|CORPORATE^Acme^L`, RevParking, []PayerAmount{{PayerCorporate, 1}}},
	}
	for _, c := range cases {
		b, err := ParseDFTP03(head + c.ft1)
		if err != nil {
			t.Errorf("%s: %v", c.ft1, err)
			continue
		}
		if got := b.Charges[0]; got.RevenueClass != c.class || !reflect.DeepEqual(got.Payers, c.payers) {
			t.Errorf("%s: class %s payers %+v", c.ft1, got.RevenueClass, got.Payers)
		}
	}
}
