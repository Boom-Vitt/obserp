package hospital

import (
	"errors"
	"reflect"
	"testing"
)

func TestHospitalVATApportionsCommonInputByRevenue(t *testing.T) {
	got, err := ApportionVAT(VATRequest{
		Revenue: []VATRevenue{
			{RevMedical, 50_000_000}, {RevCosmetic, 15_000_000}, {RevMedical, 30_000_000}, {RevRetail, 5_000_000},
		},
		DirectVatableInputSatang: 700_000,
		DirectExemptInputSatang:  300_000,
		CommonInputSatang:        1_000_001,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := VATResult{
		ExemptRevenueSatang: 80_000_000, VatableRevenueSatang: 20_000_000, TotalRevenueSatang: 100_000_000,
		ExemptRatioBps: 8000, VatableRatioBps: 2000, Rule: VATRuleApportioned,
		OutputVATSatang:          1_400_000, // 7% of 15,000,000 and of 5,000,000
		DirectVatableInputSatang: 700_000, DirectExemptInputSatang: 300_000, CommonInputSatang: 1_000_001,
		CommonClaimableSatang:       200_000, // 1,000,001 x 20% = 200,000.2
		CommonDisallowedSatang:      800_001,
		ClaimableInputVATSatang:     900_000,
		CITDeductibleExpenseSatang:  1_100_001,
		PP30NetVATPayableSatang:     500_000,
		VatableRevenueByClassSatang: []VATRevenue{{RevCosmetic, 15_000_000}, {RevRetail, 5_000_000}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %+v\nwant %+v", got, want)
	}
}

func TestHospitalVATNinetyPercentBoundary(t *testing.T) {
	const common = 10_000
	cases := []struct {
		name            string
		exempt, vatable int64
		forgo           bool
		rule            string
		exemptBps       int64
		claimable       int64
	}{
		{"89.99% exempt apportions", 8_999, 1_001, false, VATRuleApportioned, 8999, 1_001},
		{"90.00% exempt disallows all", 9_000, 1_000, false, VATRuleExempt90, 9000, 0},
		{"90.01% exempt disallows all", 9_001, 999, false, VATRuleExempt90, 9001, 0},
		// 89.99999% must not be rounded up into the rule.
		{"just under 90% exempt", 8_999_999, 1_000_001, false, VATRuleApportioned, 8999, 1_000},
		{"100% exempt", 5_000, 0, false, VATRuleExempt90, 10000, 0},
		{"89.99% vatable apportions", 1_001, 8_999, false, VATRuleApportioned, 1001, 8_999},
		{"90.00% vatable claims all", 1_000, 9_000, false, VATRuleVatable90, 1000, common},
		{"100% vatable", 0, 7_000, false, VATRuleVatable90, 0, common},
		{"election forgone at 95% exempt", 9_500, 500, true, VATRuleApportioned, 9500, 500},
		{"election forgone at 95% vatable", 500, 9_500, true, VATRuleApportioned, 500, 9_500},
		{"half-up at an even split", 1, 1, false, VATRuleApportioned, 5000, 5_000},
	}
	for _, c := range cases {
		got, err := ApportionVAT(VATRequest{
			Revenue:           []VATRevenue{{RevMedical, c.exempt}, {RevLongstay, c.vatable}},
			CommonInputSatang: common,
			Forgo90Rule:       c.forgo,
		})
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got.Rule != c.rule || got.ExemptRatioBps != c.exemptBps || got.CommonClaimableSatang != c.claimable {
			t.Errorf("%s: rule %s, exempt %d bps, claimable %d", c.name, got.Rule, got.ExemptRatioBps, got.CommonClaimableSatang)
		}
		// Disallowed input VAT is never lost: it becomes a CIT expense.
		if got.CommonClaimableSatang+got.CommonDisallowedSatang != common || got.CITDeductibleExpenseSatang != got.CommonDisallowedSatang ||
			got.ClaimableInputVATSatang != got.CommonClaimableSatang {
			t.Errorf("%s: input VAT does not add up: %+v", c.name, got)
		}
	}

	// 2.5 satang of common input VAT rounds half-up to 3 claimable, 2 disallowed.
	got, err := ApportionVAT(VATRequest{Revenue: []VATRevenue{{RevMedical, 50}, {RevParking, 50}}, CommonInputSatang: 5})
	if err != nil || got.CommonClaimableSatang != 3 || got.CommonDisallowedSatang != 2 {
		t.Fatalf("half-up = %+v, %v", got, err)
	}
}

func TestHospitalVATOutputAndEdges(t *testing.T) {
	// 7% of 1,050 is 73.5 and rounds half-up, per class.
	got, err := ApportionVAT(VATRequest{Revenue: []VATRevenue{{RevCafeteria, 1_050}, {RevRental, 1_050}}})
	if err != nil || got.OutputVATSatang != 148 || got.PP30NetVATPayableSatang != 148 {
		t.Fatalf("output VAT = %+v, %v", got, err)
	}
	// Output VAT from the tax invoices replaces the 7% estimate; a refund position is negative.
	got, err = ApportionVAT(VATRequest{Revenue: []VATRevenue{{RevCafeteria, 1_050}}, OutputVATSatang: 70, DirectVatableInputSatang: 100})
	if err != nil || got.OutputVATSatang != 70 || got.PP30NetVATPayableSatang != -30 {
		t.Fatalf("invoiced output VAT = %+v, %v", got, err)
	}
	// Amounts at the top of the range must not overflow the ratio or the 90% test.
	got, err = ApportionVAT(VATRequest{Revenue: []VATRevenue{{RevMedical, MaxSatang / 2}, {RevRetail, MaxSatang / 2}}, CommonInputSatang: MaxSatang})
	if err != nil || got.Rule != VATRuleApportioned || got.ExemptRatioBps != 5000 || got.CommonClaimableSatang+got.CommonDisallowedSatang != MaxSatang {
		t.Fatalf("large amounts = %+v, %v", got, err)
	}
	empty, err := ApportionVAT(VATRequest{})
	if err != nil || empty.Rule != VATRuleApportioned || empty.TotalRevenueSatang != 0 || empty.VatableRevenueByClassSatang == nil {
		t.Fatalf("empty = %+v, %v", empty, err)
	}

	bad := []struct {
		req  VATRequest
		want error
	}{
		{VATRequest{CommonInputSatang: 1}, ErrVATNoRevenue},
		{VATRequest{Revenue: []VATRevenue{{"SPA", 1}}}, ErrVATClass},
		{VATRequest{Revenue: []VATRevenue{{RevMedical, -1}}}, ErrAmountRange},
		{VATRequest{Revenue: []VATRevenue{{RevMedical, 1}}, CommonInputSatang: -1}, ErrAmountRange},
		{VATRequest{Revenue: []VATRevenue{{RevMedical, MaxSatang}, {RevRetail, 1}}}, ErrAmountRange},
		{VATRequest{Revenue: []VATRevenue{{RevMedical, 1}}, DirectExemptInputSatang: MaxSatang + 1}, ErrAmountRange},
		{VATRequest{Revenue: []VATRevenue{{RevRetail, 10}}, DirectVatableInputSatang: MaxSatang, CommonInputSatang: 1}, ErrAmountRange},
		{VATRequest{Revenue: []VATRevenue{{RevMedical, 10}}, DirectExemptInputSatang: MaxSatang, CommonInputSatang: 1}, ErrAmountRange},
	}
	for i, c := range bad {
		if _, err := ApportionVAT(c.req); !errors.Is(err, c.want) {
			t.Errorf("case %d: err = %v, want %v", i, err, c.want)
		}
	}
}
