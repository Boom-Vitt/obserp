package hospital

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// lsContract is a 30,000 THB vatable + 15,000 THB exempt monthly package.
func lsContract(ref, unit, start, end string) LongstayContract {
	return LongstayContract{
		ContractRef: ref, UnitRef: unit, PackageCode: "PKG-CARE", Start: start, End: end,
		MonthlyVatableSatang: 3000000, MonthlyExemptSatang: 1500000,
	}
}

func TestHospitalBillLongstayProration(t *testing.T) {
	cases := []struct {
		name            string
		period          string
		start, end      string
		vatable, exempt int64 // monthly; zero for both means the lsContract defaults
		days, dim       int
		wantVatable     int64
		wantExempt      int64
		wantVAT         int64
		wantTotal       int64
	}{
		{name: "full month", period: "2026-11", start: "2026-01-01",
			days: 30, dim: 30, wantVatable: 3000000, wantExempt: 1500000, wantVAT: 210000, wantTotal: 4710000},
		{name: "full month on its exact bounds", period: "2026-12", start: "2026-12-01", end: "2026-12-31",
			days: 31, dim: 31, wantVatable: 3000000, wantExempt: 1500000, wantVAT: 210000, wantTotal: 4710000},
		// 15/31: 1451612.90 -> 1451613, 725806.45 -> 725806, VAT 101612.91 -> 101613
		{name: "mid-month start", period: "2026-12", start: "2026-12-17",
			days: 15, dim: 31, wantVatable: 1451613, wantExempt: 725806, wantVAT: 101613, wantTotal: 2279032},
		// 10/31: 967741.94 -> 967742, 483870.97 -> 483871, VAT 67741.94 -> 67742
		{name: "mid-month end", period: "2026-12", start: "2026-01-01", end: "2026-12-10",
			days: 10, dim: 31, wantVatable: 967742, wantExempt: 483871, wantVAT: 67742, wantTotal: 1519355},
		// 7/31: 677419.35 -> 677419, 338709.68 -> 338710, VAT 47419.33 -> 47419
		{name: "start and end inside the month", period: "2026-12", start: "2026-12-05", end: "2026-12-11",
			days: 7, dim: 31, wantVatable: 677419, wantExempt: 338710, wantVAT: 47419, wantTotal: 1063548},
		// 1/31: 96774.19 -> 96774, 48387.10 -> 48387, VAT 6774.18 -> 6774
		{name: "single day", period: "2026-12", start: "2026-12-31", end: "2026-12-31",
			days: 1, dim: 31, wantVatable: 96774, wantExempt: 48387, wantVAT: 6774, wantTotal: 151935},
		{name: "leap February in full", period: "2028-02", start: "2028-01-01", end: "2028-02-29",
			days: 29, dim: 29, wantVatable: 3000000, wantExempt: 1500000, wantVAT: 210000, wantTotal: 4710000},
		// 15/29: 1551724.14 -> 1551724, 775862.07 -> 775862, VAT 108620.68 -> 108621
		{name: "leap February in part", period: "2028-02", start: "2028-02-15",
			days: 15, dim: 29, wantVatable: 1551724, wantExempt: 775862, wantVAT: 108621, wantTotal: 2436207},
		// 1/29: 103448.28 -> 103448, 51724.14 -> 51724, VAT 7241.36 -> 7241
		{name: "leap day only", period: "2028-02", start: "2028-02-29",
			days: 1, dim: 29, wantVatable: 103448, wantExempt: 51724, wantVAT: 7241, wantTotal: 162413},
		{name: "common February", period: "2027-02", start: "2026-01-01",
			days: 28, dim: 28, wantVatable: 3000000, wantExempt: 1500000, wantVAT: 210000, wantTotal: 4710000},
		// 1/30: 1.5 -> 2 and 0.5 -> 1; VAT 0.14 -> 0
		{name: "proration rounds half up", period: "2026-11", start: "2026-11-30", vatable: 45, exempt: 15,
			days: 1, dim: 30, wantVatable: 2, wantExempt: 1, wantVAT: 0, wantTotal: 3},
		// 1/30: 1.47 -> 1 and 0.47 -> 0; VAT 0.07 -> 0
		{name: "proration rounds below half down", period: "2026-11", start: "2026-11-30", vatable: 44, exempt: 14,
			days: 1, dim: 30, wantVatable: 1, wantExempt: 0, wantVAT: 0, wantTotal: 1},
		// VAT 3.5 -> 4
		{name: "VAT rounds half up", period: "2026-11", start: "2026-01-01", vatable: 50,
			days: 30, dim: 30, wantVatable: 50, wantExempt: 0, wantVAT: 4, wantTotal: 54},
		{name: "exempt care only carries no VAT", period: "2026-11", start: "2026-01-01", exempt: 1500000,
			days: 30, dim: 30, wantVatable: 0, wantExempt: 1500000, wantVAT: 0, wantTotal: 1500000},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			contract := lsContract("C-001", "U1", c.start, c.end)
			if c.vatable != 0 || c.exempt != 0 {
				contract.MonthlyVatableSatang, contract.MonthlyExemptSatang = c.vatable, c.exempt
			}
			run, err := BillLongstay([]LongstayContract{contract}, c.period, 1)
			if err != nil {
				t.Fatalf("BillLongstay: %v", err)
			}
			want := []LongstayInvoice{{
				InvoiceRef: "LS-C-001-" + c.period, ContractRef: "C-001", UnitRef: "U1", PackageCode: "PKG-CARE",
				Period: c.period, DaysBilled: c.days, DaysInMonth: c.dim,
				VatableSatang: c.wantVatable, ExemptSatang: c.wantExempt, VATSatang: c.wantVAT, TotalSatang: c.wantTotal,
			}}
			if !reflect.DeepEqual(run.Invoices, want) {
				t.Errorf("invoices = %+v\nwant       %+v", run.Invoices, want)
			}
			if run.TotalSatang != c.wantTotal || run.OccupiedUnitDays != int64(c.days) || run.AvailableUnitDays != int64(c.dim) {
				t.Errorf("run total %d, occupied %d, available %d", run.TotalSatang, run.OccupiedUnitDays, run.AvailableUnitDays)
			}
		})
	}
}

func TestHospitalBillLongstayRun(t *testing.T) {
	contracts := []LongstayContract{
		lsContract("C-003", "U3", "2026-01-01", "2026-12-10"), // 10 days
		lsContract("C-001", "U1", "2026-01-01", ""),           // 31 days
		lsContract("C-005", "U4", "2027-01-01", ""),           // starts next month
		lsContract("C-004", "U3", "2026-12-11", ""),           // 21 days, same unit the day after C-003 leaves
		lsContract("C-002", "U2", "2026-12-17", ""),           // 15 days
		lsContract("C-006", "U4", "2026-06-01", "2026-11-30"), // ended last month
	}
	run, err := BillLongstay(contracts, "2026-12", 4)
	if err != nil {
		t.Fatalf("BillLongstay: %v", err)
	}
	invoice := func(ref, unit string, days int, vatable, exempt, vat, total int64) LongstayInvoice {
		return LongstayInvoice{
			InvoiceRef: "LS-" + ref + "-2026-12", ContractRef: ref, UnitRef: unit, PackageCode: "PKG-CARE",
			Period: "2026-12", DaysBilled: days, DaysInMonth: 31,
			VatableSatang: vatable, ExemptSatang: exempt, VATSatang: vat, TotalSatang: total,
		}
	}
	want := LongstayRun{
		Period: "2026-12",
		Invoices: []LongstayInvoice{
			invoice("C-001", "U1", 31, 3000000, 1500000, 210000, 4710000),
			invoice("C-002", "U2", 15, 1451613, 725806, 101613, 2279032),
			invoice("C-003", "U3", 10, 967742, 483871, 67742, 1519355),
			// 21/31: 2032258.06 -> 2032258, 1016129.03 -> 1016129, VAT 142258.06 -> 142258
			invoice("C-004", "U3", 21, 2032258, 1016129, 142258, 3190645),
		},
		VatableSatang:     7451613,
		ExemptSatang:      3725806,
		VATSatang:         521613,
		TotalSatang:       11699032,
		OccupiedUnitDays:  77,   // 31 + 15 + 10 + 21
		AvailableUnitDays: 124,  // 4 units x 31 days
		OccupancyBps:      6209, // floor(770000 / 124) = floor(6209.68)
	}
	if !reflect.DeepEqual(run, want) {
		t.Errorf("run = %+v\nwant  %+v", run, want)
	}

	var sum LongstayRun
	for _, inv := range run.Invoices {
		if inv.TotalSatang != inv.VatableSatang+inv.ExemptSatang+inv.VATSatang {
			t.Errorf("%s: total %d is not vatable + exempt + VAT", inv.InvoiceRef, inv.TotalSatang)
		}
		sum.VatableSatang += inv.VatableSatang
		sum.ExemptSatang += inv.ExemptSatang
		sum.VATSatang += inv.VATSatang
		sum.TotalSatang += inv.TotalSatang
	}
	if sum.VatableSatang != run.VatableSatang || sum.ExemptSatang != run.ExemptSatang ||
		sum.VATSatang != run.VATSatang || sum.TotalSatang != run.TotalSatang {
		t.Errorf("run totals %+v do not equal the invoice sums %+v", run, sum)
	}
}

func TestHospitalBillLongstayOccupancy(t *testing.T) {
	full := []LongstayContract{lsContract("C-001", "U1", "2026-01-01", ""), lsContract("C-002", "U2", "2026-01-01", "")}
	cases := []struct {
		name       string
		contracts  []LongstayContract
		totalUnits int
		occupied   int64
		available  int64
		bps        int64
	}{
		{"every unit full", full, 2, 62, 62, 10000},
		{"two of three units", full, 3, 62, 93, 6666}, // 6666.67 floors
		{"nobody in residence", nil, 5, 0, 155, 0},
	}
	for _, c := range cases {
		run, err := BillLongstay(c.contracts, "2026-12", c.totalUnits)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if run.OccupiedUnitDays != c.occupied || run.AvailableUnitDays != c.available || run.OccupancyBps != c.bps {
			t.Errorf("%s: occupied %d, available %d, bps %d; want %d, %d, %d", c.name,
				run.OccupiedUnitDays, run.AvailableUnitDays, run.OccupancyBps, c.occupied, c.available, c.bps)
		}
		if run.Invoices == nil {
			t.Errorf("%s: invoices must encode as [] rather than null", c.name)
		}
	}
}

func TestHospitalBillLongstayValidation(t *testing.T) {
	good := lsContract("C-001", "U1", "2026-01-01", "")
	edit := func(mutate func(*LongstayContract)) []LongstayContract {
		c := good
		mutate(&c)
		return []LongstayContract{c}
	}
	cases := []struct {
		name       string
		contracts  []LongstayContract
		period     string
		totalUnits int
		want       error
	}{
		{"month 13", []LongstayContract{good}, "2026-13", 1, ErrLongstayPeriod},
		{"unpadded month", []LongstayContract{good}, "2026-1", 1, ErrLongstayPeriod},
		{"full date as period", []LongstayContract{good}, "2026-12-01", 1, ErrLongstayPeriod},
		{"empty period", []LongstayContract{good}, "", 1, ErrLongstayPeriod},
		{"zero units", []LongstayContract{good}, "2026-12", 0, ErrLongstayUnits},
		{"negative units", []LongstayContract{good}, "2026-12", -1, ErrLongstayUnits},
		{"empty contract ref", edit(func(c *LongstayContract) { c.ContractRef = "" }), "2026-12", 1, ErrLongstayRef},
		{"empty unit ref", edit(func(c *LongstayContract) { c.UnitRef = "" }), "2026-12", 1, ErrLongstayRef},
		{"empty package code", edit(func(c *LongstayContract) { c.PackageCode = "" }), "2026-12", 1, ErrLongstayRef},
		{"duplicate contract ref", []LongstayContract{good, lsContract("C-001", "U2", "2026-01-01", "")}, "2026-12", 2, ErrLongstayDuplicate},
		{"empty start", edit(func(c *LongstayContract) { c.Start = "" }), "2026-12", 1, ErrBadISODate},
		{"impossible start", edit(func(c *LongstayContract) { c.Start = "2026-02-30" }), "2026-12", 1, ErrBadISODate},
		{"bad end", edit(func(c *LongstayContract) { c.End = "2026/12/31" }), "2026-12", 1, ErrBadISODate},
		{"end before start", edit(func(c *LongstayContract) { c.Start, c.End = "2026-12-10", "2026-12-09" }), "2026-12", 1, ErrLongstayDates},
		{"negative vatable", edit(func(c *LongstayContract) { c.MonthlyVatableSatang = -1 }), "2026-12", 1, ErrAmountRange},
		{"exempt past the safe range", edit(func(c *LongstayContract) { c.MonthlyExemptSatang = MaxSatang + 1 }), "2026-12", 1, ErrAmountRange},
		{"both amounts zero", edit(func(c *LongstayContract) { c.MonthlyVatableSatang, c.MonthlyExemptSatang = 0, 0 }), "2026-12", 1, ErrLongstayNoAmount},
		{"more occupied units than exist", []LongstayContract{good, lsContract("C-002", "U2", "2026-01-01", "")}, "2026-12", 1, ErrLongstayCapacity},
		// A contract outside the period is still validated, so bad data cannot hide until its month comes.
		{"invalid contract outside the period", []LongstayContract{good, edit(func(c *LongstayContract) {
			c.ContractRef, c.UnitRef, c.Start, c.MonthlyVatableSatang = "C-002", "U2", "2027-01-01", -1
		})[0]}, "2026-12", 2, ErrAmountRange},
		// A valid invoice billed before the bad contract must not leak out.
		{"bad contract after a good one", []LongstayContract{good, lsContract("C-002", "U2", "2026-12-40", "")}, "2026-12", 2, ErrBadISODate},
	}
	for _, c := range cases {
		run, err := BillLongstay(c.contracts, c.period, c.totalUnits)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
		if !reflect.DeepEqual(run, LongstayRun{}) {
			t.Errorf("%s: partial result %+v", c.name, run)
		}
		if err != nil && strings.Contains(err.Error(), "2026") {
			t.Errorf("%s: error echoes the input: %v", c.name, err)
		}
	}
}

func TestHospitalBillLongstayOverlap(t *testing.T) {
	sameDay := []LongstayContract{
		lsContract("C-001", "U1", "2026-01-01", "2026-12-10"),
		lsContract("C-002", "U1", "2026-12-10", ""),
	}
	if run, err := BillLongstay(sameDay, "2026-12", 2); !errors.Is(err, ErrLongstayOverlap) || !reflect.DeepEqual(run, LongstayRun{}) {
		t.Errorf("shared day: %+v, %v; want ErrLongstayOverlap", run, err)
	}

	// Handing the unit over the next day is a normal move-out and move-in.
	sameDay[1].Start = "2026-12-11"
	if run, err := BillLongstay(sameDay, "2026-12", 2); err != nil || run.OccupiedUnitDays != 31 {
		t.Errorf("handover: occupied %d, %v; want 31 unit-days", run.OccupiedUnitDays, err)
	}

	// These two overlap on 15-20 November only, so only the November run refuses them.
	november := []LongstayContract{
		lsContract("C-001", "U1", "2026-11-01", "2026-11-20"),
		lsContract("C-002", "U1", "2026-11-15", ""),
	}
	if _, err := BillLongstay(november, "2026-11", 2); !errors.Is(err, ErrLongstayOverlap) {
		t.Errorf("November: err = %v, want ErrLongstayOverlap", err)
	}
	if run, err := BillLongstay(november, "2026-12", 2); err != nil || len(run.Invoices) != 1 || run.Invoices[0].ContractRef != "C-002" {
		t.Errorf("December: %+v, %v; want only C-002", run.Invoices, err)
	}
}

func TestHospitalBillLongstayInactiveContractSkipped(t *testing.T) {
	contracts := []LongstayContract{
		lsContract("C-ENDED", "U1", "2026-01-01", "2026-11-30"),
		lsContract("C-FUTURE", "U2", "2027-01-01", ""),
		lsContract("C-LAST-DAY", "U3", "2026-01-01", "2026-12-01"),
		lsContract("C-FIRST-DAY", "U4", "2026-12-31", ""),
	}
	// Only two units are occupied in December, so two total units are enough.
	run, err := BillLongstay(contracts, "2026-12", 2)
	if err != nil {
		t.Fatalf("BillLongstay: %v", err)
	}
	var refs []string
	for _, inv := range run.Invoices {
		refs = append(refs, inv.ContractRef)
		if inv.DaysBilled != 1 {
			t.Errorf("%s: billed %d days, want 1", inv.ContractRef, inv.DaysBilled)
		}
	}
	if want := []string{"C-FIRST-DAY", "C-LAST-DAY"}; !slices.Equal(refs, want) {
		t.Errorf("invoiced %v, want %v", refs, want)
	}
}

func TestHospitalBillLongstayDeterministicInvoiceRef(t *testing.T) {
	contracts := []LongstayContract{
		lsContract("C-002", "U2", "2026-12-17", ""),
		lsContract("C-001", "U1", "2026-01-01", ""),
	}
	input := slices.Clone(contracts)
	first, err := BillLongstay(contracts, "2026-12", 2)
	if err != nil {
		t.Fatalf("BillLongstay: %v", err)
	}
	rerun, err := BillLongstay(contracts, "2026-12", 2)
	if err != nil || !reflect.DeepEqual(first, rerun) {
		t.Errorf("rerun differs: %+v vs %+v (%v)", first, rerun, err)
	}
	if first.Invoices[0].InvoiceRef != "LS-C-001-2026-12" || first.Invoices[1].InvoiceRef != "LS-C-002-2026-12" {
		t.Errorf("invoice refs = %q, %q", first.Invoices[0].InvoiceRef, first.Invoices[1].InvoiceRef)
	}
	if !slices.Equal(contracts, input) {
		t.Error("BillLongstay reordered the caller's contracts")
	}
}
