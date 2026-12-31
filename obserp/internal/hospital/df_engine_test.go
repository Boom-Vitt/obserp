package hospital

import (
	"errors"
	"reflect"
	"testing"
)

var tSharing = []DFTier{{UpToSatang: 500_000_00, DoctorBps: 7000}, {DoctorBps: 8000}}

func tDF(t *testing.T, doctors ...DFDoctor) DFResult {
	t.Helper()
	res, err := CalculateDF(DFRequest{Period: "2026-12", Doctors: doctors})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestHospitalDF406TieredSplitHoldAndFlatWHT(t *testing.T) {
	res := tDF(t, DFDoctor{DoctorRef: "DR-1", Contracts: []DFContract{{IncomeType: Income406, Tiers: tSharing, Lines: []DFLine{
		{"AN1", PayerSelfPay, 185_000_00, true},  // 70% = 129,500.00, paid
		{"AN2", PayerInsurer, 240_000_00, false}, // 70% = 168,000.00, held until the insurer pays
		{"AN3", PayerInsurer, 162_500_00, true},  // 75,000 at 70% + 87,500 at 80% = 122,500.00, paid
		{"AN4", PayerSelfPay, 48_000_00, false},  // 80% = 38,400.00, accrued
	}}}})
	want := DFContractResult{
		IncomeType: Income406, RevenueSatang: 635_500_00,
		DoctorShareSatang: 458_400_00, HospitalShareSatang: 177_100_00,
		AccruedSatang: 38_400_00, HeldInsuranceSatang: 168_000_00, PayableShareSatang: 252_000_00,
		PayableGrossSatang: 252_000_00, WHTSatang: 7_560_00, NetPayableSatang: 244_440_00,
		WHTMethod: WHTFlat3Percent, WHTForm: FormPND3, DeemedExpenseBps: 6000,
	}
	doc := res.Doctors[0]
	if !reflect.DeepEqual(doc.Contracts[0], want) {
		t.Fatalf("\n got %+v\nwant %+v", doc.Contracts[0], want)
	}
	wantTawi := Tawi50{DoctorRef: "DR-1", Period: "2026-12", TotalIncomeSatang: 252_000_00, TotalWHTSatang: 7_560_00,
		Rows: []Tawi50Row{{Item: "5", IncomeType: Income406, WHTForm: FormPND3, IncomeSatang: 252_000_00, WHTSatang: 7_560_00}}}
	if !reflect.DeepEqual(doc.Tawi50, wantTawi) || doc.NetPayableSatang != 244_440_00 || doc.PayeeKind != PayeeIndividual {
		t.Fatalf("doctor = %+v", doc)
	}
	wantTotals := []DFIncomeTotal{{IncomeType: Income406, Contracts: 1, RevenueSatang: 635_500_00, PayableGrossSatang: 252_000_00,
		HeldSatang: 206_400_00, WHTSatang: 7_560_00, NetPayableSatang: 244_440_00}}
	if !reflect.DeepEqual(res.Totals, wantTotals) {
		t.Fatalf("totals = %+v", res.Totals)
	}
}

func TestHospitalDFGuaranteeTopUpAndJuristicPayee(t *testing.T) {
	res := tDF(t,
		DFDoctor{DoctorRef: "DR-GP", Contracts: []DFContract{{IncomeType: Income406, Tiers: []DFTier{{DoctorBps: 6500}}, GuaranteeMinSatang: 120_000_00, Lines: []DFLine{
			{"VN1", PayerSelfPay, 64_000_00, true}, // 41,600.00
			{"VN2", PayerNHSO, 38_250_00, false},   // 24,862.50, held
		}}}},
		DFDoctor{DoctorRef: "DR-CO", PayeeKind: PayeeJuristic, Contracts: []DFContract{{IncomeType: Income406, Tiers: []DFTier{{DoctorBps: 7500}}, Lines: []DFLine{
			{"AN5", PayerCorporate, 320_000_00, true},
		}}}},
		DFDoctor{DoctorRef: "DR-OVER", Contracts: []DFContract{{IncomeType: Income406, Tiers: []DFTier{{DoctorBps: 10000}}, GuaranteeMinSatang: 1, Lines: []DFLine{
			{"VN3", PayerSelfPay, 100, true},
		}}}},
	)
	gp := res.Doctors[0].Contracts[0]
	// Earned 66,462.50 against a 120,000.00 guarantee: 53,537.50 top-up, paid now with the collected 41,600.00.
	// 3% of 95,137.50 is 2,854.125, half-up to 2,854.13.
	if gp.DoctorShareSatang != 66_462_50 || gp.GuaranteeTopUpSatang != 53_537_50 || gp.PayableGrossSatang != 95_137_50 ||
		gp.HeldInsuranceSatang != 24_862_50 || gp.WHTSatang != 2_854_13 || gp.NetPayableSatang != 92_283_37 {
		t.Fatalf("guarantee = %+v", gp)
	}
	co := res.Doctors[1].Contracts[0]
	if co.WHTForm != FormPND53 || co.WHTSatang != 7_200_00 || co.DeemedExpenseBps != 0 || res.Doctors[1].Tawi50.Rows[0].WHTForm != FormPND53 {
		t.Fatalf("juristic = %+v", co)
	}
	if over := res.Doctors[2].Contracts[0]; over.GuaranteeTopUpSatang != 0 || over.HospitalShareSatang != 0 || over.DoctorShareSatang != 100 {
		t.Fatalf("guarantee already met = %+v", over)
	}
}

func TestHospitalDFTierBoundaries(t *testing.T) {
	tiers := []DFTier{{UpToSatang: 1000, DoctorBps: 5000}, {UpToSatang: 2000, DoctorBps: 7500}, {DoctorBps: 10000}}
	cases := []struct {
		fees []int64
		want int64
	}{
		{[]int64{600, 400, 1}, 300 + 200 + 1}, // lands exactly on the first ceiling, then one satang in tier two rounds to 1
		{[]int64{999, 2}, 500 + 1 + 1},        // 499.5 rounds up; the next line is split 1 + 1 across the ceiling
		{[]int64{2500}, 500 + 750 + 500},      // one line through all three tiers
		{[]int64{1000, 1000, 1000}, 500 + 750 + 1000},
	}
	for _, c := range cases {
		lines := make([]DFLine, len(c.fees))
		var revenue int64
		for i, fee := range c.fees {
			lines[i] = DFLine{"VN1", PayerSelfPay, fee, true}
			revenue += fee
		}
		got := tDF(t, DFDoctor{DoctorRef: "DR-1", Contracts: []DFContract{{IncomeType: Income406, Tiers: tiers, Lines: lines}}}).Doctors[0].Contracts[0]
		if got.DoctorShareSatang != c.want || got.DoctorShareSatang+got.HospitalShareSatang != revenue {
			t.Errorf("fees %v: share %d, hospital %d, want share %d", c.fees, got.DoctorShareSatang, got.HospitalShareSatang, c.want)
		}
	}
}

func TestHospitalDFProgressiveTaxBands(t *testing.T) {
	cases := []struct{ net, want int64 }{
		{0, 0}, {150_000_00, 0}, {150_020_00, 1_00}, {300_000_00, 7_500_00}, {500_000_00, 27_500_00},
		{750_000_00, 65_000_00}, {1_000_000_00, 115_000_00}, {2_000_000_00, 365_000_00},
		{5_000_000_00, 1_265_000_00}, {6_000_000_00, 1_615_000_00},
	}
	for _, c := range cases {
		if got := annualPIT(c.net); got != c.want {
			t.Errorf("annualPIT(%d) = %d, want %d", c.net, got, c.want)
		}
	}
}

func TestHospitalDF401And402UseSection50Progressive(t *testing.T) {
	res := tDF(t,
		// 150,000 x 12 = 1,800,000; less 100,000 expense cap and 60,000 allowance = 1,640,000;
		// tax 275,000 a year, 22,916.66 a month (the division truncates).
		DFDoctor{DoctorRef: "DR-SAL", Contracts: []DFContract{{IncomeType: Income401, FixedSatang: 150_000_00}}},
		// Shift pay 96,000 x 12 = 1,152,000 -> net 992,000 -> tax 113,400 -> 9,450.00 a month.
		// The collected 16,800.00 fee share lifts annual tax to 117,200: 3,800.00 more, withheld at once.
		DFDoctor{DoctorRef: "DR-ER", Contracts: []DFContract{{IncomeType: Income402, FixedSatang: 96_000_00, Tiers: []DFTier{{DoctorBps: 4000}}, Lines: []DFLine{
			{"VN1", PayerSelfPay, 42_000_00, true}, {"VN2", PayerCSMBS, 27_500_00, false},
		}}}},
		// Salary and shift pay share one 100,000 expense cap: (150,000 + 24,000) x 12 = 2,088,000 -> net 1,928,000
		// -> tax 347,000 -> 28,916.66 a month, plus 4,125.00 on the 16,500.00 fee share = 33,041.66,
		// shared 15,000,000 : 4,050,000 between the two contracts.
		DFDoctor{DoctorRef: "DR-BOTH", Contracts: []DFContract{
			{IncomeType: Income401, FixedSatang: 150_000_00},
			{IncomeType: Income402, FixedSatang: 24_000_00, Tiers: []DFTier{{DoctorBps: 3000}}, Lines: []DFLine{{"VN3", PayerSelfPay, 55_000_00, true}}},
		}},
		// 20,000 x 12 = 240,000; 50% would be 120,000 but the cap is 100,000 -> net 80,000 -> no tax.
		DFDoctor{DoctorRef: "DR-LOW", Contracts: []DFContract{{IncomeType: Income402, FixedSatang: 20_000_00}}},
		// A larger allowance total lowers the tax: net 1,640,000 - 140,000 more = 1,500,000 -> 240,000 a year.
		DFDoctor{DoctorRef: "DR-ALLOW", AnnualAllowanceSatang: 200_000_00, Contracts: []DFContract{{IncomeType: Income401, FixedSatang: 150_000_00}}},
	)
	sal := res.Doctors[0].Contracts[0]
	if sal.WHTSatang != 22_916_66 || sal.WHTMethod != WHTProgressive || sal.WHTForm != FormPND1 ||
		sal.DeemedExpenseBps != 5000 || sal.DeemedExpenseCapSatang != 100_000_00 || sal.NetPayableSatang != 150_000_00-22_916_66 {
		t.Fatalf("salaried = %+v", sal)
	}
	er := res.Doctors[1].Contracts[0]
	if er.PayableGrossSatang != 112_800_00 || er.HeldInsuranceSatang != 11_000_00 || er.WHTSatang != 13_250_00 || er.WHTForm != FormPND1 {
		t.Fatalf("shift doctor = %+v", er)
	}
	both := res.Doctors[2]
	if both.WHTSatang != 33_041_66 || both.Contracts[0].WHTSatang != 26_017_06 || both.Contracts[1].WHTSatang != 7_024_60 {
		t.Fatalf("pooled = %+v", both)
	}
	wantRows := []Tawi50Row{
		{Item: "1", IncomeType: Income401, WHTForm: FormPND1, IncomeSatang: 150_000_00, WHTSatang: 26_017_06},
		{Item: "2", IncomeType: Income402, WHTForm: FormPND1, IncomeSatang: 40_500_00, WHTSatang: 7_024_60},
	}
	if !reflect.DeepEqual(both.Tawi50.Rows, wantRows) || both.Tawi50.TotalIncomeSatang != 190_500_00 || both.Tawi50.TotalWHTSatang != 33_041_66 {
		t.Fatalf("50 tawi = %+v", both.Tawi50)
	}
	if low := res.Doctors[3].Contracts[0]; low.WHTSatang != 0 || low.NetPayableSatang != 20_000_00 {
		t.Fatalf("below the threshold = %+v", low)
	}
	if allow := res.Doctors[4].Contracts[0]; allow.WHTSatang != 20_000_00 {
		t.Fatalf("allowance = %+v", allow)
	}
	// Totals come out in the order 40(1), 40(2), and equal the sum of the doctors.
	if len(res.Totals) != 2 || res.Totals[0].IncomeType != Income401 || res.Totals[0].Contracts != 3 ||
		res.Totals[0].WHTSatang != 22_916_66+26_017_06+20_000_00 || res.Totals[1].WHTSatang != 13_250_00+7_024_60 {
		t.Fatalf("totals = %+v", res.Totals)
	}

	// Paid twice a month, the same salary has the same annual tax in 24 parts.
	semi, err := CalculateDF(DFRequest{Period: "2026-12", PeriodsPerYear: 24, Doctors: []DFDoctor{
		{DoctorRef: "DR-SAL", Contracts: []DFContract{{IncomeType: Income401, FixedSatang: 75_000_00}}},
	}})
	if err != nil || semi.Doctors[0].WHTSatang != 11_458_33 {
		t.Fatalf("semi-monthly = %+v, %v", semi, err)
	}
}

func TestHospitalDFValidation(t *testing.T) {
	good := func() DFRequest {
		return DFRequest{Period: "2026-12", Doctors: []DFDoctor{{DoctorRef: "DR-1", Contracts: []DFContract{
			{IncomeType: Income406, Tiers: []DFTier{{DoctorBps: 7000}}, Lines: []DFLine{{"VN1", PayerSelfPay, 100, true}}},
		}}}}
	}
	cases := []struct {
		name   string
		mutate func(*DFRequest)
		want   error
	}{
		{"bad period", func(r *DFRequest) { r.Period = "Dec 2026" }, ErrPeriod},
		{"no doctors", func(r *DFRequest) { r.Doctors = nil }, ErrDFInput},
		{"bad periods per year", func(r *DFRequest) { r.PeriodsPerYear = 400 }, ErrDFInput},
		{"doctor ref with a name in it", func(r *DFRequest) { r.Doctors[0].DoctorRef = "นพ. สมชาย" }, ErrDFInput},
		{"doctor twice", func(r *DFRequest) { r.Doctors = append(r.Doctors, r.Doctors[0]) }, ErrDFInput},
		{"no contracts", func(r *DFRequest) { r.Doctors[0].Contracts = nil }, ErrDFInput},
		{"unknown payee kind", func(r *DFRequest) { r.Doctors[0].PayeeKind = "TRUST" }, ErrDFInput},
		{"unknown income type", func(r *DFRequest) { r.Doctors[0].Contracts[0].IncomeType = "40(8)" }, ErrDFInput},
		{"income type twice", func(r *DFRequest) { r.Doctors[0].Contracts = append(r.Doctors[0].Contracts, r.Doctors[0].Contracts[0]) }, ErrDFInput},
		{"salary paid to a company", func(r *DFRequest) {
			r.Doctors[0].PayeeKind = PayeeJuristic
			r.Doctors[0].Contracts[0] = DFContract{IncomeType: Income401, FixedSatang: 1}
		}, ErrDFInput},
		{"negative fixed pay", func(r *DFRequest) { r.Doctors[0].Contracts[0].FixedSatang = -1 }, ErrDFInput},
		{"zero fee", func(r *DFRequest) { r.Doctors[0].Contracts[0].Lines[0].FeeSatang = 0 }, ErrDFInput},
		{"unknown payer", func(r *DFRequest) { r.Doctors[0].Contracts[0].Lines[0].PayerType = "CASH" }, ErrDFInput},
		{"fee out of range", func(r *DFRequest) { r.Doctors[0].Contracts[0].Lines[0].FeeSatang = MaxSatang + 1 }, ErrAmountRange},
		{"lines without tiers", func(r *DFRequest) { r.Doctors[0].Contracts[0].Tiers = nil }, ErrDFTiers},
		{"rate above 100%", func(r *DFRequest) { r.Doctors[0].Contracts[0].Tiers[0].DoctorBps = 10001 }, ErrDFTiers},
		{"last tier capped", func(r *DFRequest) { r.Doctors[0].Contracts[0].Tiers[0].UpToSatang = 500 }, ErrDFTiers},
		{"open tier in the middle", func(r *DFRequest) { r.Doctors[0].Contracts[0].Tiers = []DFTier{{0, 5000}, {0, 6000}} }, ErrDFTiers},
		{"ceilings not rising", func(r *DFRequest) {
			r.Doctors[0].Contracts[0].Tiers = []DFTier{{500, 5000}, {500, 6000}, {0, 7000}}
		}, ErrDFTiers},
	}
	for _, c := range cases {
		req := good()
		c.mutate(&req)
		if _, err := CalculateDF(req); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
	if _, err := CalculateDF(good()); err != nil {
		t.Fatal(err)
	}
	// Each doctor is in range, but the run's totals would not be.
	huge := DFRequest{Period: "2026-12", Doctors: []DFDoctor{
		{DoctorRef: "DR-1", Contracts: []DFContract{{IncomeType: Income401, FixedSatang: MaxSatang}}},
		{DoctorRef: "DR-2", Contracts: []DFContract{{IncomeType: Income406, GuaranteeMinSatang: 1}}},
	}}
	if _, err := CalculateDF(huge); !errors.Is(err, ErrAmountRange) {
		t.Fatalf("run over the safe range = %v", err)
	}
}
