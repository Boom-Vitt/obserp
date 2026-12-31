package money

import (
	"math"
	"testing"
)

func TestFormatBaht(t *testing.T) {
	cases := []struct {
		in   Satang
		want string
	}{
		{0, "0.00"},
		{1, "0.01"},
		{-1, "-0.01"},
		{100, "1.00"},
		{123456, "1234.56"},
		{-250, "-2.50"},
		{MaxSafeSatang, "90071992547409.91"},
		{math.MaxInt64, "92233720368547758.07"},
		{math.MinInt64, "-92233720368547758.08"},
	}
	for _, tc := range cases {
		if got := FormatBaht(tc.in); got != tc.want {
			t.Fatalf("FormatBaht(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseFormatRoundTripsExactly(t *testing.T) {
	for _, s := range []Satang{0, 1, 99, 100, 101, 87_500, MaxSafeSatang} {
		got, err := ParseBaht(FormatBaht(s))
		if err != nil || got != s {
			t.Fatalf("ParseBaht(FormatBaht(%d)) = %d, %v", s, got, err)
		}
	}
}

func TestGroupBaht(t *testing.T) {
	for in, want := range map[string]string{
		"850000.00": "850,000.00", "85000.00": "85,000.00", "0.50": "0.50", "999.00": "999.00", "1000": "1,000",
		"-1234567.89": "-1,234,567.89", "850,000.00": "850,000.00", "abc": "abc", "": "", "-": "-", "12.3x": "12.3x",
	} {
		if got := GroupBaht(in); got != want {
			t.Errorf("GroupBaht(%q) = %q, want %q", in, got, want)
		}
	}
	if got := GroupBaht(FormatBaht(85000000)); got != "850,000.00" {
		t.Errorf("85000000 satang = %q", got)
	}
}
