// Package money is a local integer-satang helper.
// It does not call a network and it does not replace the Postgres finance functions.
package money

import (
	"fmt"
	"strings"
)

// Satang is 1/100 of a baht.
type Satang int64

// FormatBaht prints a fixed two-decimal amount using integer arithmetic.
func FormatBaht(s Satang) string {
	sign := ""
	v := uint64(s) // unsigned magnitude: -math.MinInt64 overflows int64
	if s < 0 {
		sign = "-"
		v = -v
	}
	return fmt.Sprintf("%s%d.%02d", sign, v/100, v%100)
}

// GroupBaht adds thousands separators to a plain decimal such as FormatBaht's output ("850000.00" -> "850,000.00").
// Anything else, including an already grouped string, comes back unchanged.
func GroupBaht(s string) string {
	sign, rest := "", s
	if strings.HasPrefix(rest, "-") {
		sign, rest = "-", rest[1:]
	}
	whole, frac, dot := strings.Cut(rest, ".")
	if whole == "" || strings.Trim(whole, "0123456789") != "" || strings.Trim(frac, "0123456789") != "" {
		return s
	}
	var b strings.Builder
	b.WriteString(sign)
	for i := range len(whole) {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(whole[i])
	}
	if dot {
		b.WriteString("." + frac)
	}
	return b.String()
}
