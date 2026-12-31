package finance

import (
	"testing"

	"github.com/Boom-Vitt/obserp/internal/money"
)

func TestQA365ManualDocumentSubtotalLimit(t *testing.T) {
	// The invoice and quote forms cap the subtotal before withholding, using the gross limit.
	const limit money.Satang = 8_417_943_228_729_898
	for _, subtotal := range []money.Satang{limit - 1, limit} {
		vat, gross, err := VATExclusiveTotal(subtotal, defaultVATRateBps)
		if err != nil || vat != 589_256_026_011_093 || gross != money.MaxSafeSatang-(limit-subtotal) {
			t.Errorf("VATExclusiveTotal(%d) = %d, %d, %v", subtotal, vat, gross, err)
		}
	}
	for _, subtotal := range []money.Satang{limit + 1, money.MaxSafeSatang, money.MaxSafeSatang + 1} {
		if _, _, err := VATExclusiveTotal(subtotal, defaultVATRateBps); err == nil {
			t.Errorf("VATExclusiveTotal(%d) accepted an unsafe gross total", subtotal)
		}
	}
}

func TestComputeBpsSatangHalfUpBoundariesAndLimits(t *testing.T) {
	for _, c := range []struct {
		amount money.Satang
		bps    int64
		want   money.Satang
	}{
		{0, defaultVATRateBps, 0},
		{7, defaultVATRateBps, 0},  // 0.49 rounds down
		{50, defaultVATRateBps, 4}, // 3.50 rounds up
		{49, defaultVATRateBps, 3}, // 3.43 rounds down
		{50, defaultWHTRateBps, 2}, // 1.50 rounds up
		{16, defaultWHTRateBps, 0}, // 0.48 rounds down
		{17, defaultWHTRateBps, 1}, // 0.51 rounds up
		{1_000_000, defaultVATRateBps, 70_000},
		{1_000_000, defaultWHTRateBps, 30_000},
		{money.MaxSafeSatang, 10_000, money.MaxSafeSatang},
		{money.MaxSafeSatang, 0, 0},
		{money.MaxSafeSatang, defaultVATRateBps, 630_503_947_831_869}, // 630,503,947,831,869.37 without overflow
	} {
		got, err := computeBpsSatang(c.amount, c.bps)
		if err != nil || got != c.want {
			t.Errorf("computeBpsSatang(%d, %d) = %d, %v; want %d", c.amount, c.bps, got, err, c.want)
		}
	}
	for _, c := range []struct {
		amount money.Satang
		bps    int64
	}{
		{-1, defaultVATRateBps},
		{money.MaxSafeSatang + 1, defaultVATRateBps},
		{100, -1},
		{100, 10_001},
	} {
		if got, err := computeBpsSatang(c.amount, c.bps); err == nil {
			t.Errorf("computeBpsSatang(%d, %d) = %d; want rejection", c.amount, c.bps, got)
		}
	}
}
