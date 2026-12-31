package hospital

import (
	"cmp"
	"errors"
	"slices"
	"time"
)

// Longstay billing errors.
var (
	ErrLongstayPeriod    = errors.New("hospital: longstay period must be YYYY-MM")
	ErrLongstayUnits     = errors.New("hospital: longstay total units out of range")
	ErrLongstayRef       = errors.New("hospital: longstay contract needs contract, unit and package refs")
	ErrLongstayDuplicate = errors.New("hospital: duplicate longstay contract ref")
	ErrLongstayDates     = errors.New("hospital: longstay contract ends before it starts")
	ErrLongstayNoAmount  = errors.New("hospital: longstay contract has no monthly amount")
	ErrLongstayOverlap   = errors.New("hospital: two longstay contracts occupy one unit on the same day")
	ErrLongstayCapacity  = errors.New("hospital: more occupied units than total units")
)

// LongstayContract is one resident's recurring monthly package.
type LongstayContract struct {
	ContractRef          string `json:"contract_ref"`
	UnitRef              string `json:"unit_ref"`
	PackageCode          string `json:"package_code"`
	Start                string `json:"start"`                  // first billable day
	End                  string `json:"end,omitempty"`          // last billable day; empty = open-ended
	MonthlyVatableSatang int64  `json:"monthly_vatable_satang"` // accommodation and services, ex-VAT
	MonthlyExemptSatang  int64  `json:"monthly_exempt_satang"`  // licensed medical care, VAT-exempt
}

// LongstayInvoice is one contract's bill for one month.
type LongstayInvoice struct {
	InvoiceRef    string `json:"invoice_ref"` // "LS-<contract_ref>-<period>": deterministic, so a rerun cannot bill twice
	ContractRef   string `json:"contract_ref"`
	UnitRef       string `json:"unit_ref"`
	PackageCode   string `json:"package_code"`
	Period        string `json:"period"` // YYYY-MM
	DaysBilled    int    `json:"days_billed"`
	DaysInMonth   int    `json:"days_in_month"`
	VatableSatang int64  `json:"vatable_satang"`
	ExemptSatang  int64  `json:"exempt_satang"`
	VATSatang     int64  `json:"vat_satang"`
	TotalSatang   int64  `json:"total_satang"`
}

// LongstayRun is one month's invoices with their totals and unit occupancy.
type LongstayRun struct {
	Period            string            `json:"period"`
	Invoices          []LongstayInvoice `json:"invoices"`
	VatableSatang     int64             `json:"vatable_satang"`
	ExemptSatang      int64             `json:"exempt_satang"`
	VATSatang         int64             `json:"vat_satang"`
	TotalSatang       int64             `json:"total_satang"`
	OccupiedUnitDays  int64             `json:"occupied_unit_days"`
	AvailableUnitDays int64             `json:"available_unit_days"`
	OccupancyBps      int64             `json:"occupancy_bps"` // floor(occupied*10000/available)
}

// BillLongstay bills every contract active in the period (YYYY-MM), prorating part months by day.
func BillLongstay(contracts []LongstayContract, period string, totalUnits int) (LongstayRun, error) {
	first, err := time.Parse("2006-01", period)
	if err != nil {
		return LongstayRun{}, ErrLongstayPeriod
	}
	// 31 days per unit must still fit the JSON-safe range.
	if totalUnits <= 0 || int64(totalUnits) > MaxSatang/31 {
		return LongstayRun{}, ErrLongstayUnits
	}
	last := first.AddDate(0, 1, -1)
	dim := last.Day()
	run := LongstayRun{Period: period, Invoices: []LongstayInvoice{}, AvailableUnitDays: int64(totalUnits) * int64(dim)}
	seen := map[string]bool{}
	occupied := map[string][]bool{} // unit_ref -> days of the month already taken
	for _, c := range contracts {
		if c.ContractRef == "" || c.UnitRef == "" || c.PackageCode == "" {
			return LongstayRun{}, ErrLongstayRef
		}
		if seen[c.ContractRef] {
			return LongstayRun{}, ErrLongstayDuplicate
		}
		seen[c.ContractRef] = true
		if checkAmount(c.MonthlyVatableSatang) != nil || checkAmount(c.MonthlyExemptSatang) != nil {
			return LongstayRun{}, ErrAmountRange
		}
		if c.MonthlyVatableSatang == 0 && c.MonthlyExemptSatang == 0 {
			return LongstayRun{}, ErrLongstayNoAmount
		}
		start, err := parseISODate(c.Start)
		if err != nil {
			return LongstayRun{}, err
		}
		end := last // open-ended runs through the month
		if c.End != "" {
			if end, err = parseISODate(c.End); err != nil {
				return LongstayRun{}, err
			}
			if end.Before(start) {
				return LongstayRun{}, ErrLongstayDates
			}
		}
		if start.After(last) || end.Before(first) {
			continue // not active this month
		}
		from, to := 1, dim
		if start.After(first) {
			from = start.Day()
		}
		if end.Before(last) {
			to = end.Day()
		}
		days := occupied[c.UnitRef]
		if days == nil {
			days = make([]bool, dim+1)
			occupied[c.UnitRef] = days
		}
		for d := from; d <= to; d++ {
			if days[d] {
				return LongstayRun{}, ErrLongstayOverlap
			}
			days[d] = true
		}

		inv := LongstayInvoice{
			InvoiceRef:  "LS-" + c.ContractRef + "-" + period,
			ContractRef: c.ContractRef, UnitRef: c.UnitRef, PackageCode: c.PackageCode,
			Period: period, DaysBilled: to - from + 1, DaysInMonth: dim,
		}
		// A full month divides exactly, so it needs no special case.
		billed, month := int64(inv.DaysBilled), int64(dim)
		if inv.VatableSatang, err = mulDivHalfUp(c.MonthlyVatableSatang, billed, month); err != nil {
			return LongstayRun{}, err
		}
		if inv.ExemptSatang, err = mulDivHalfUp(c.MonthlyExemptSatang, billed, month); err != nil {
			return LongstayRun{}, err
		}
		if inv.VATSatang, err = mulBps(inv.VatableSatang, VATRateBps); err != nil {
			return LongstayRun{}, err
		}
		inv.TotalSatang = inv.VatableSatang + inv.ExemptSatang + inv.VATSatang
		// Amounts are nonnegative, so bounding the running total bounds every other sum.
		if run.TotalSatang, err = addSatang(run.TotalSatang, inv.TotalSatang); err != nil {
			return LongstayRun{}, err
		}
		run.VatableSatang += inv.VatableSatang
		run.ExemptSatang += inv.ExemptSatang
		run.VATSatang += inv.VATSatang
		run.OccupiedUnitDays += int64(inv.DaysBilled)
		run.Invoices = append(run.Invoices, inv)
	}
	if len(occupied) > totalUnits {
		return LongstayRun{}, ErrLongstayCapacity
	}
	slices.SortFunc(run.Invoices, func(a, b LongstayInvoice) int { return cmp.Compare(a.ContractRef, b.ContractRef) })
	run.OccupancyBps = run.OccupiedUnitDays * bpsDenominator / run.AvailableUnitDays
	return run, nil
}

// LongstayBatch turns a package invoice into a ledger batch keyed by the
// invoice reference, so billing the same month twice posts once.
func LongstayBatch(hospitalID, date string, inv LongstayInvoice) Batch {
	b := Batch{HospitalID: hospitalID, SendingApp: "LONGSTAY-BILLING", MsgControlID: inv.InvoiceRef, BusinessDate: date}
	part := func(suffix string, class RevenueClass, gross int64) {
		if gross > 0 {
			b.Charges = append(b.Charges, Charge{
				TxnRef: inv.InvoiceRef + suffix, EncounterRef: inv.ContractRef, CostCenter: "LONGSTAY", ChargeCode: inv.PackageCode,
				RevenueClass: class, Payers: []PayerAmount{{PayerSelfPay, gross}},
			})
		}
	}
	part("/V", RevLongstay, inv.VatableSatang+inv.VATSatang)
	part("/E", RevMedical, inv.ExemptSatang)
	return b
}
