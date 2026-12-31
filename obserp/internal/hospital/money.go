// Package hospital holds the non-clinical back-office engines that sit behind a
// hospital's HIS: the HIS-to-GL billing bridge, doctor-fee tax engine, mixed-VAT
// apportionment, pharmacy stock control and longstay package billing.
//
// Scope firewall: nothing here diagnoses, doses or stores clinical content, and
// no patient identity or card number is kept. Every amount is int64 satang.
package hospital

import (
	"errors"
	"math/big"

	"github.com/Boom-Vitt/obserp/internal/money"
)

// MaxSatang bounds every amount accepted from outside, so sums of a full batch
// stay far inside int64 and JSON clients never lose precision.
const MaxSatang = int64(money.MaxSafeSatang)

const bpsDenominator = 10000

// VATRateBps is the 7% rate on non-medical hospital revenue.
const VATRateBps = 700

var (
	ErrAmountRange = errors.New("hospital: amount outside the safe satang range")
	ErrBadRatio    = errors.New("hospital: ratio needs a nonnegative numerator and a positive denominator")
)

// mulDivHalfUp returns amount*num/den rounded half away from zero, so a credit
// rounds to the exact negative of the charge it reverses.
func mulDivHalfUp(amount, num, den int64) (int64, error) {
	if num < 0 || den <= 0 {
		return 0, ErrBadRatio
	}
	n := new(big.Int).Mul(big.NewInt(amount), big.NewInt(num))
	d := big.NewInt(den)
	q, r := new(big.Int).QuoRem(n, d, new(big.Int))
	if r.Abs(r).Lsh(r, 1).Cmp(d) >= 0 {
		q.Add(q, big.NewInt(int64(n.Sign())))
	}
	if !q.IsInt64() {
		return 0, ErrAmountRange
	}
	return q.Int64(), nil
}

// mulBps applies a basis-point rate (10000 bps = 100%) with half-up rounding.
func mulBps(amount, bps int64) (int64, error) {
	return mulDivHalfUp(amount, bps, bpsDenominator)
}

// ratioBps returns part/total in basis points, truncated; 0 when total is not positive.
func ratioBps(part, total int64) int64 {
	if total <= 0 {
		return 0
	}
	n := new(big.Int).Mul(big.NewInt(part), big.NewInt(bpsDenominator))
	return n.Quo(n, big.NewInt(total)).Int64()
}

// addSatang adds two amounts and refuses operands or a result outside the safe range.
func addSatang(a, b int64) (int64, error) {
	if a > MaxSatang || a < -MaxSatang || b > MaxSatang || b < -MaxSatang {
		return 0, ErrAmountRange
	}
	sum := a + b
	if sum > MaxSatang || sum < -MaxSatang {
		return 0, ErrAmountRange
	}
	return sum, nil
}

func checkAmount(v int64) error {
	if v < 0 || v > MaxSatang {
		return ErrAmountRange
	}
	return nil
}
