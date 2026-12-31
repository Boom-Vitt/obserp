package hospital

import "errors"

// RevenueClass separates VAT-exempt medical service (Revenue Code Sec. 81(1)(ญ))
// from the hospital's 7% VATable non-medical revenue.
type RevenueClass string

const (
	RevMedical   RevenueClass = "MEDICAL"
	RevCosmetic  RevenueClass = "COSMETIC"
	RevRetail    RevenueClass = "RETAIL"
	RevCafeteria RevenueClass = "CAFETERIA"
	RevParking   RevenueClass = "PARKING"
	RevRental    RevenueClass = "RENTAL"
	RevLongstay  RevenueClass = "LONGSTAY"
)

// revenueAccount is the GL revenue account of each class; it also defines which classes exist.
var revenueAccount = map[RevenueClass]string{
	RevMedical:   "410000",
	RevCosmetic:  "420100",
	RevRetail:    "420200",
	RevCafeteria: "420300",
	RevParking:   "420400",
	RevRental:    "420500",
	RevLongstay:  "420600",
}

// vatableClasses is the report order of the 7% classes.
var vatableClasses = []RevenueClass{RevCosmetic, RevRetail, RevCafeteria, RevParking, RevRental, RevLongstay}

// Vatable reports whether the class carries 7% output VAT.
func (c RevenueClass) Vatable() bool { return c != RevMedical }

func (c RevenueClass) valid() bool { _, ok := revenueAccount[c]; return ok }

// VAT apportionment outcomes.
const (
	VATRuleApportioned = "APPORTIONED"
	VATRuleExempt90    = "EXEMPT_GE_90"
	VATRuleVatable90   = "VATABLE_GE_90"
)

var (
	ErrVATClass     = errors.New("hospital: unknown revenue class")
	ErrVATNoRevenue = errors.New("hospital: common input VAT cannot be apportioned without revenue")
)

// VATRevenue is one class of revenue for the period, excluding VAT.
type VATRevenue struct {
	Class        RevenueClass `json:"class"`
	AmountSatang int64        `json:"amount_satang"`
}

// VATRequest is the input of the mixed-VAT calculation. The revenue is whatever
// basis the taxpayer apportions on (Notification No. 29 uses the prior year's
// revenue during the year and the actual revenue for the year-end adjustment).
type VATRequest struct {
	Revenue                  []VATRevenue `json:"revenue"`
	DirectVatableInputSatang int64        `json:"direct_vatable_input_vat_satang"`
	DirectExemptInputSatang  int64        `json:"direct_exempt_input_vat_satang"`
	CommonInputSatang        int64        `json:"common_input_vat_satang"`
	// OutputVATSatang is the output VAT on the tax invoices issued; when 0 it
	// is taken as 7% of the VATable revenue.
	OutputVATSatang int64 `json:"output_vat_satang,omitempty"`
	// Forgo90Rule keeps the pro-rata apportionment even when a 90% election is available.
	Forgo90Rule bool `json:"forgo_90_rule,omitempty"`
}

// VATResult is the PP30 and CIT outcome of one period.
type VATResult struct {
	ExemptRevenueSatang  int64 `json:"exempt_revenue_satang"`
	VatableRevenueSatang int64 `json:"vatable_revenue_satang"`
	TotalRevenueSatang   int64 `json:"total_revenue_satang"`
	// Ratios are truncated, so 89.999% shows as 8999 and never reads as the 90% it did not reach.
	ExemptRatioBps  int64  `json:"exempt_ratio_bps"`
	VatableRatioBps int64  `json:"vatable_ratio_bps"`
	Rule            string `json:"rule"`

	OutputVATSatang             int64        `json:"output_vat_satang"`
	DirectVatableInputSatang    int64        `json:"direct_vatable_input_vat_satang"`
	DirectExemptInputSatang     int64        `json:"direct_exempt_input_vat_satang"`
	CommonInputSatang           int64        `json:"common_input_vat_satang"`
	CommonClaimableSatang       int64        `json:"common_claimable_satang"`
	CommonDisallowedSatang      int64        `json:"common_disallowed_satang"`
	ClaimableInputVATSatang     int64        `json:"claimable_input_vat_satang"`
	CITDeductibleExpenseSatang  int64        `json:"cit_deductible_expense_satang"`
	PP30NetVATPayableSatang     int64        `json:"pp30_net_vat_payable_satang"` // negative = credit carried forward
	VatableRevenueByClassSatang []VATRevenue `json:"vatable_revenue_by_class"`
}

// ApportionVAT splits a mixed-business hospital's input VAT under Sec. 82/6 and
// Director-General Notification No. 29: direct input VAT follows its business,
// common input VAT is shared by revenue ratio, and when one side reaches 90% of
// revenue the whole common input VAT follows that side.
func ApportionVAT(req VATRequest) (VATResult, error) {
	res := VATResult{
		DirectVatableInputSatang: req.DirectVatableInputSatang,
		DirectExemptInputSatang:  req.DirectExemptInputSatang,
		CommonInputSatang:        req.CommonInputSatang,
	}
	for _, v := range []int64{req.DirectVatableInputSatang, req.DirectExemptInputSatang, req.CommonInputSatang, req.OutputVATSatang} {
		if err := checkAmount(v); err != nil {
			return VATResult{}, err
		}
	}
	byClass := map[RevenueClass]int64{}
	for _, line := range req.Revenue {
		if !line.Class.valid() {
			return VATResult{}, ErrVATClass
		}
		if err := checkAmount(line.AmountSatang); err != nil {
			return VATResult{}, err
		}
		sum, err := addSatang(byClass[line.Class], line.AmountSatang)
		if err != nil {
			return VATResult{}, err
		}
		byClass[line.Class] = sum
	}
	res.ExemptRevenueSatang = byClass[RevMedical]
	res.VatableRevenueByClassSatang = []VATRevenue{}
	for _, class := range vatableClasses {
		amount := byClass[class]
		if amount == 0 {
			continue
		}
		vat, err := mulBps(amount, VATRateBps)
		if err != nil {
			return VATResult{}, err
		}
		res.VatableRevenueSatang += amount
		res.OutputVATSatang += vat
		res.VatableRevenueByClassSatang = append(res.VatableRevenueByClassSatang, VATRevenue{Class: class, AmountSatang: amount})
	}
	if req.OutputVATSatang != 0 {
		res.OutputVATSatang = req.OutputVATSatang
	}
	total, err := addSatang(res.ExemptRevenueSatang, res.VatableRevenueSatang)
	if err != nil {
		return VATResult{}, err
	}
	res.TotalRevenueSatang = total

	switch {
	case total == 0:
		if req.CommonInputSatang > 0 {
			return VATResult{}, ErrVATNoRevenue
		}
		res.Rule = VATRuleApportioned
	default:
		res.ExemptRatioBps = ratioBps(res.ExemptRevenueSatang, total)
		res.VatableRatioBps = ratioBps(res.VatableRevenueSatang, total)
		// The 90% test compares the exact amounts, never the displayed ratio.
		switch {
		case !req.Forgo90Rule && res.ExemptRevenueSatang*10 >= total*9:
			res.Rule = VATRuleExempt90
		case !req.Forgo90Rule && res.VatableRevenueSatang*10 >= total*9:
			res.Rule = VATRuleVatable90
			res.CommonClaimableSatang = req.CommonInputSatang
		default:
			res.Rule = VATRuleApportioned
			res.CommonClaimableSatang, err = mulDivHalfUp(req.CommonInputSatang, res.VatableRevenueSatang, total)
			if err != nil {
				return VATResult{}, err
			}
		}
	}
	res.CommonDisallowedSatang = req.CommonInputSatang - res.CommonClaimableSatang
	if res.ClaimableInputVATSatang, err = addSatang(req.DirectVatableInputSatang, res.CommonClaimableSatang); err != nil {
		return VATResult{}, err
	}
	if res.CITDeductibleExpenseSatang, err = addSatang(req.DirectExemptInputSatang, res.CommonDisallowedSatang); err != nil {
		return VATResult{}, err
	}
	res.PP30NetVATPayableSatang = res.OutputVATSatang - res.ClaimableInputVATSatang
	return res, nil
}
