package hospital

import (
	"fmt"
	"strings"
	"time"
)

// demoSite shapes one hospital's synthetic HIS day.
type demoSite struct {
	Entity
	lines     int      // HIS billing lines on the seeded day
	typical   int64    // typical charge in satang
	weights   [6]int64 // payer weights in PayerTypes order
	shopEvery int      // every n-th line is a 7% shop sale; 0 = no shops
	shopScale int64
	inHouse   int // in-house patients at the last month end
}

// demoSites is a made-up hospital group; every bed count and amount is invented.
var demoSites = []demoSite{
	{Entity{ID: "DGH9", NameEN: "Demo Hospital A", NameTH: "โรงพยาบาลสาธิต A", Kind: EntityHospital, Status: EntityLive, Beds: 200}, 900, 6_500_00, [6]int64{34, 40, 4, 4, 6, 12}, 7, 1, 46},
	{Entity{ID: "DGH1", NameEN: "Demo Hospital B", NameTH: "โรงพยาบาลสาธิต B", Kind: EntityHospital, Status: EntityLive, Beds: 250}, 800, 3_200_00, [6]int64{38, 22, 22, 6, 8, 4}, 0, 0, 58},
	{Entity{ID: "DGH3", NameEN: "Demo Hospital C", NameTH: "โรงพยาบาลสาธิต C", Kind: EntityHospital, Status: EntityLive, Beds: 175}, 700, 2_100_00, [6]int64{18, 8, 58, 8, 6, 2}, 0, 0, 44},
	{Entity{ID: "DGH8", NameEN: "Demo Hospital D", NameTH: "โรงพยาบาลสาธิต D", Kind: EntityHospital, Status: EntityLive, Beds: 120}, 500, 2_000_00, [6]int64{20, 8, 56, 8, 6, 2}, 0, 0, 31},
	{Entity{ID: "DGH-RIVERSIDE2", NameEN: "Demo Hospital E", NameTH: "โรงพยาบาลสาธิต E", Kind: EntityHospital, Status: EntityLive, Beds: 100}, 400, 2_200_00, [6]int64{24, 10, 50, 8, 6, 2}, 0, 0, 24},
	{Entity{ID: "DGH-SEASIDE", NameEN: "Demo Hospital F", NameTH: "โรงพยาบาลสาธิต F", Kind: EntityHospital, Status: EntityLive, Beds: 59}, 250, 1_900_00, [6]int64{26, 8, 50, 8, 6, 2}, 0, 0, 13},
	{Entity{ID: "PARKSIDE", NameEN: "Demo Hospital G", NameTH: "โรงพยาบาลสาธิต G", Kind: EntityHospital, Status: EntityLive, Beds: 150}, 800, 7_200_00, [6]int64{30, 46, 2, 2, 4, 16}, 6, 1, 37},
	{Entity{ID: "LONGSTAY", NameEN: "Longstay Business", NameTH: "ธุรกิจลองสเตย์", Kind: EntityLongstay, Status: EntityLive}, 0, 0, [6]int64{}, 0, 0, 0},
	{Entity{ID: "DGH-NEW", NameEN: "New Hospital (Q3 2027)", NameTH: "โรงพยาบาลใหม่ (ไตรมาส 3 ปี 2570)", Kind: EntityHospital, Status: EntityPreOpening, Simulated: true}, 1200, 5_400_00, [6]int64{32, 34, 12, 6, 6, 10}, 3, 4, 28},
}

const demoLongstayUnits = 40

var demoDepartments = []struct {
	costCenter string
	percent    int64 // of the site's typical charge
	code       string
}{
	{"OPD-MED", 40, "OPD-VISIT"}, {"ER", 70, "ER-VISIT"}, {"LAB", 25, "LAB-PANEL"}, {"XRAY", 55, "IMG-XR"},
	{"PHARMACY-OPD", 30, ""}, {"WARD-5A", 180, "ROOM-STD"}, {"ICU", 420, "ICU-DAY"}, {"OR", 650, "OR-SET"},
}

var demoShops = []string{"COSMETIC-CLINIC", "RETAIL-OTC", "CAFETERIA-1F", "PARKING-B1"}

// demoDrugs carry obviously synthetic 24-digit codes.
var demoDrugs = []struct {
	code, name, pack, base string
	perPack, packCost      int64
}{
	{demoDrugCode(1), "Paracetamol 500 mg tablet", "BOX", "TAB", 100, 85_00},
	{demoDrugCode(2), "Amoxicillin 500 mg capsule", "BOX", "CAP", 30, 126_00},
	{demoDrugCode(3), "Ketorolac 30 mg/mL injection", "BOX", "AMP", 10, 2_350_00},
	{demoDrugCode(4), "Insulin glargine 100 U/mL", "BOX", "VIAL", 5, 4_975_00},
	{demoDrugCode(5), "Influenza vaccine", "BOX", "VIAL", 10, 12_800_00},
}

func demoDrugCode(n int) string { return fmt.Sprintf("9999%020d", n) }

// demoRand is a fixed-sequence generator, so the seed is identical on every start.
type demoRand uint64

func (r *demoRand) next(n int64) int64 {
	*r = *r*6364136223846793005 + 1442695040888963407
	return int64(uint64(*r)>>33) % n
}

// NewDemoBook returns the made-up hospital group's demonstration book: nine entities
// with one HIS business day each (split payers, a void, a credit note and a
// replayed message), last month's IPD accrual, doctor contracts of all three
// income types, pharmacy stock and longstay packages. Every figure is synthetic
// and comes out of the same engines a live feed uses.
func NewDemoBook(asOf time.Time) (*Book, error) {
	today := BusinessDate(asOf)
	day, _ := parseISODate(today)
	b := NewBook()
	b.demo = true
	b.inputVAT = map[string]VATRequest{}
	rnd := demoRand(20261221)

	for _, site := range demoSites {
		b.entities = append(b.entities, site.Entity)
		if site.lines > 0 {
			if err := b.seedHIS(site, today, &rnd); err != nil {
				return nil, fmt.Errorf("seed %s: %w", site.ID, err)
			}
		}
	}
	if err := b.seedLongstay(day); err != nil {
		return nil, fmt.Errorf("seed longstay: %w", err)
	}
	// Input VAT is not part of the HIS feed; the fixture sizes it from revenue.
	for _, site := range demoSites {
		var exempt, vatable int64
		for _, row := range b.Ledger.TrialBalance(site.ID, today) {
			switch {
			case row.Account == revenueAccount[RevMedical]:
				exempt -= row.BalanceSatang
			case strings.HasPrefix(row.Account, "42"):
				vatable -= row.BalanceSatang
			}
		}
		direct, _ := mulBps(vatable, 420)
		directExempt, _ := mulBps(exempt, 220)
		common, _ := mulBps(exempt+vatable, 90)
		b.inputVAT[site.ID] = VATRequest{DirectVatableInputSatang: direct, DirectExemptInputSatang: directExempt, CommonInputSatang: common}
	}
	if err := b.seedPharmacy(day); err != nil {
		return nil, fmt.Errorf("seed pharmacy: %w", err)
	}
	b.doctors = demoDoctors(today[:7])
	b.sampleHL7 = demoHL7(day)
	return b, nil
}

// seedHIS posts one business day of a site: two billing batches, a reversal
// batch, a replay of the first batch, and last month's IPD accrual.
func (b *Book) seedHIS(site demoSite, today string, rnd *demoRand) error {
	stamp := strings.ReplaceAll(today, "-", "")
	var weightSum int64
	for _, w := range site.weights {
		weightSum += w
	}
	charges := make([]Charge, 0, site.lines)
	for i := 0; i < site.lines; i++ {
		c := Charge{TxnRef: fmt.Sprintf("%s-%s-%04d", site.ID, stamp, i+1), EncounterRef: fmt.Sprintf("VN%s-%04d", stamp[2:], i/2+1)}
		if site.shopEvery > 0 && i%site.shopEvery == site.shopEvery-1 {
			// A multiple of 107 satang splits into price and 7% VAT without a remainder.
			c.CostCenter = demoShops[(i/site.shopEvery)%len(demoShops)]
			c.ChargeCode = "SHOP-SALE"
			c.RevenueClass = classForCostCenter(c.CostCenter)
			c.Payers = []PayerAmount{{PayerSelfPay, (500 + rnd.next(6000)) * site.shopScale * 107}}
			charges = append(charges, c)
			continue
		}
		dept := demoDepartments[i%len(demoDepartments)]
		c.CostCenter, c.ChargeCode = dept.costCenter, dept.code
		if dept.code == "" {
			c.TMTCode = demoDrugs[i%len(demoDrugs)].code
		}
		if dept.percent >= 180 {
			c.EncounterRef = fmt.Sprintf("AN%s-%04d", stamp[2:], i/8+1)
		}
		amount := site.typical*dept.percent/100*(50+rnd.next(100))/100 + rnd.next(100)
		payer, pick := PayerSelfPay, rnd.next(weightSum)
		for k, w := range site.weights {
			if pick < w {
				payer = PayerTypes[k]
				break
			}
			pick -= w
		}
		c.Payers = []PayerAmount{{payer, amount}}
		if payer == PayerInsurer && i%2 == 0 {
			// Guarantee of payment covers 80%; the patient pays the rest.
			insured, _ := mulBps(amount, 8000)
			c.Payers = []PayerAmount{{PayerInsurer, insured}, {PayerSelfPay, amount - insured}}
		}
		charges = append(charges, c)
	}

	half := len(charges) / 2
	first := Batch{HospitalID: site.ID, SendingApp: "HIS", MsgControlID: stamp + "-0001", BusinessDate: today, Charges: charges[:half]}
	second := first
	second.MsgControlID, second.Charges = stamp+"-0002", charges[half:]
	voided, credited := charges[2], charges[5]
	partial, _ := mulBps(credited.Payers[0].AmountSatang, 2500)
	reversal := first
	reversal.MsgControlID = stamp + "-0003"
	reversal.Charges = []Charge{
		{TxnRef: voided.TxnRef + "-VOID", Type: ChargeTypeVoid, ReversesTxnRef: voided.TxnRef, EncounterRef: voided.EncounterRef},
		{TxnRef: credited.TxnRef + "-CN", Type: ChargeTypeCredit, ReversesTxnRef: credited.TxnRef, EncounterRef: credited.EncounterRef,
			Payers: []PayerAmount{{credited.Payers[0].PayerType, partial}}},
	}
	for _, batch := range []Batch{first, second, reversal, first} {
		if _, err := b.Ledger.Ingest(batch); err != nil {
			return err
		}
	}

	census := make([]WIPEncounter, 0, site.inHouse)
	for i := 0; i < site.inHouse; i++ {
		ward := "WARD-5A"
		if i%6 == 5 {
			ward = "ICU"
		}
		census = append(census, WIPEncounter{
			EncounterRef:   fmt.Sprintf("AN%s-W%03d", stamp[2:6], i+1),
			CostCenter:     ward,
			UnbilledSatang: site.typical*(2+rnd.next(30)) + rnd.next(100),
		})
	}
	day, _ := parseISODate(today)
	lastMonth := time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0).Format("2006-01")
	_, err := b.Ledger.AccrueIPDWIP(site.ID, lastMonth, census)
	return err
}

// seedLongstay bills this month's packages and posts each invoice once.
func (b *Book) seedLongstay(day time.Time) error {
	monthStart := time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, time.UTC)
	date := func(months, dayOfMonth int) string {
		return monthStart.AddDate(0, months, dayOfMonth-1).Format(time.DateOnly)
	}
	packages := []struct {
		code            string
		vatable, exempt int64
	}{
		{"LS-SUITE", 145_000_00, 0}, {"LS-DELUXE", 98_000_00, 0}, {"LS-CARE", 86_000_00, 18_000_00}, {"LS-STUDIO", 68_000_00, 0},
	}
	for i := 0; i < 26; i++ {
		p := packages[i%len(packages)]
		c := LongstayContract{
			ContractRef: fmt.Sprintf("LSC-%03d", i+1), UnitRef: fmt.Sprintf("LS-%02d", i+1), PackageCode: p.code,
			Start: date(-1-i%9, 1), MonthlyVatableSatang: p.vatable, MonthlyExemptSatang: p.exempt,
		}
		switch i {
		case 7:
			c.Start = date(0, 5) // moves in on the 5th
		case 12:
			c.End = date(0, 20) // moves out on the 20th
		}
		b.longstay = append(b.longstay, c)
	}
	b.longstayUnits = demoLongstayUnits
	run, err := BillLongstay(b.longstay, monthStart.Format("2006-01"), b.longstayUnits)
	if err != nil {
		return err
	}
	for _, inv := range run.Invoices {
		if _, err := b.Ledger.Ingest(LongstayBatch("LONGSTAY", date(0, 1), inv)); err != nil {
			return err
		}
	}
	return nil
}

// seedPharmacy stocks lots around the alert thresholds, issues some FEFO,
// recalls one lot that was already issued, and records one fridge excursion.
func (b *Book) seedPharmacy(day time.Time) error {
	exp := func(days int) string { return day.AddDate(0, 0, days).Format(time.DateOnly) }
	today := exp(0)
	lots := []Lot{
		{LotNo: "PCM-2511", DrugCode: demoDrugs[0].code, Location: "STORE-MAIN", Expiry: exp(38), QtyBase: 800},
		{LotNo: "PCM-2601", DrugCode: demoDrugs[0].code, Location: "STORE-MAIN", Expiry: exp(400), QtyBase: 12000},
		{LotNo: "AMX-2507", DrugCode: demoDrugs[1].code, Location: "STORE-MAIN", Expiry: exp(-1), QtyBase: 60},
		{LotNo: "AMX-2602", DrugCode: demoDrugs[1].code, Location: "STORE-MAIN", Expiry: exp(210), QtyBase: 2400},
		{LotNo: "KET-2509", DrugCode: demoDrugs[2].code, Location: "STORE-OR", Expiry: exp(12), QtyBase: 40},
		{LotNo: "KET-2603", DrugCode: demoDrugs[2].code, Location: "STORE-OR", Expiry: exp(300), QtyBase: 300},
		{LotNo: "INS-2510", DrugCode: demoDrugs[3].code, Location: "FRIDGE-PH-02", Expiry: exp(75), QtyBase: 85, ColdChain: true},
		{LotNo: "INS-2604", DrugCode: demoDrugs[3].code, Location: "FRIDGE-PH-02", Expiry: exp(330), QtyBase: 250, ColdChain: true},
		{LotNo: "VAC-2512", DrugCode: demoDrugs[4].code, Location: "FRIDGE-PH-01", Expiry: exp(160), QtyBase: 120, ColdChain: true},
	}
	var err error
	if b.stock, err = NewStock(lots); err != nil {
		return err
	}
	stamp := strings.ReplaceAll(today, "-", "")[2:]
	issues := []struct {
		drug      int
		qty       int64
		encounter string
	}{
		{0, 300, "AN" + stamp + "-0001"}, {0, 200, "VN" + stamp + "-0007"}, {2, 12, "AN" + stamp + "-0002"},
		{2, 8, "AN" + stamp + "-0004"}, {3, 6, "AN" + stamp + "-0001"}, {4, 14, "VN" + stamp + "-0011"},
	}
	for _, issue := range issues {
		if _, err := b.stock.Issue(demoDrugs[issue.drug].code, issue.qty, issue.encounter, today); err != nil {
			return err
		}
	}
	if _, err := b.stock.Recall("KET-2509"); err != nil {
		return err
	}

	b.drugNames = map[string]string{}
	for _, d := range demoDrugs {
		b.drugNames[d.code] = d.name
		b.conversions = append(b.conversions, UnitConversion{DrugCode: d.code, PackUnit: d.pack, BaseUnit: d.base, BasePerPack: d.perPack, PackCostSatang: d.packCost})
	}

	// Readings every 20 minutes from midnight Bangkok time; fridge 02 drifts
	// above 8 C between 02:00 and 03:00.
	midnight := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, bangkok)
	for i := 0; i < 15; i++ {
		at := midnight.Add(time.Duration(i) * 20 * time.Minute)
		warm := int64(5300 + 90*(i%4))
		if i >= 6 && i <= 8 {
			warm = 8400 + 350*int64(i-6)
		}
		b.readings = append(b.readings,
			TempReading{Location: "FRIDGE-PH-01", At: at, MilliC: int64(4200 + 110*(i%5))},
			TempReading{Location: "FRIDGE-PH-02", At: at, MilliC: warm},
		)
	}
	return nil
}

// demoDoctors is one contract of each kind for the period.
func demoDoctors(period string) *DFRequest {
	line := func(n int, payer PayerType, fee int64, collected bool) DFLine {
		return DFLine{EncounterRef: fmt.Sprintf("AN%s-D%03d", strings.ReplaceAll(period, "-", "")[2:], n), PayerType: payer, FeeSatang: fee, Collected: collected}
	}
	sharing := []DFTier{{UpToSatang: 500_000_00, DoctorBps: 7000}, {DoctorBps: 8000}}
	return &DFRequest{Period: period, Doctors: []DFDoctor{
		{DoctorRef: "DR-CARD-014", Contracts: []DFContract{{IncomeType: Income406, Tiers: sharing, Lines: []DFLine{
			line(1, PayerSelfPay, 185_000_00, true), line(2, PayerInsurer, 240_000_00, false),
			line(3, PayerInsurer, 162_500_00, true), line(4, PayerSelfPay, 48_000_00, false),
		}}}},
		{DoctorRef: "DR-ORTH-CO-03", PayeeKind: PayeeJuristic, Contracts: []DFContract{{IncomeType: Income406, Tiers: []DFTier{{DoctorBps: 7500}}, Lines: []DFLine{
			line(5, PayerCorporate, 320_000_00, true), line(6, PayerSSO, 96_400_00, false),
		}}}},
		{DoctorRef: "DR-GP-031", Contracts: []DFContract{{IncomeType: Income406, Tiers: []DFTier{{DoctorBps: 6500}}, GuaranteeMinSatang: 120_000_00, Lines: []DFLine{
			line(7, PayerSelfPay, 64_000_00, true), line(8, PayerNHSO, 38_250_00, false),
		}}}},
		{DoctorRef: "DR-ER-022", Contracts: []DFContract{{IncomeType: Income402, FixedSatang: 96_000_00, Tiers: []DFTier{{DoctorBps: 4000}}, Lines: []DFLine{
			line(9, PayerSelfPay, 42_000_00, true), line(10, PayerCSMBS, 27_500_00, false),
		}}}},
		{DoctorRef: "DR-PED-008", Contracts: []DFContract{
			{IncomeType: Income401, FixedSatang: 150_000_00},
			{IncomeType: Income402, FixedSatang: 24_000_00, Tiers: []DFTier{{DoctorBps: 3000}}, Lines: []DFLine{line(11, PayerSelfPay, 55_000_00, true)}},
		}},
	}}
}

// demoHL7 is the message the UI sends for the live import; sending it twice
// shows the replay being ignored. The patient in PID is invented, and PID is
// never stored anyway.
func demoHL7(day time.Time) string {
	d := day.Format("20060102")
	return strings.Join([]string{
		`MSH|^~\&|HIS|DGH-NEW|OBSERP|ERP|` + d + `093000||DFT^P03|DEMO-` + d + `-0001|P|2.5`,
		`EVN|P03|` + d + `093000`,
		`PID|1||HN-DEMO-0001||DEMO^PATIENT`,
		`PV1|1|I|WARD-5A||||||||||||||||AN-DEMO-0077`,
		`FT1|1|TX-DEMO-` + d + `-1||` + d + `|` + d + `|CG|ROOM-DLX^Deluxe room^L|||1|12500.00&THB||WARD-5A|INSURER_GOP|10000.00&THB`,
		`FT1|2|TX-DEMO-` + d + `-2||` + d + `|` + d + `|CG|` + demoDrugs[3].code + `^Insulin^TMT|||2|1990.00&THB||PHARMACY-IPD|SSO`,
		`FT1|3|TX-DEMO-` + d + `-3||` + d + `|` + d + `|CG|SKIN-SET^Skin care set^L|||1|1070.00&THB||RETAIL-OTC`,
	}, "\r")
}
