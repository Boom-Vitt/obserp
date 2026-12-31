package erpmodules

import (
	"errors"
	"testing"
)

func TestReceivableWriteOffSatang(t *testing.T) {
	dr := func(account string, satang int64) JournalLine {
		return JournalLine{Account: account, DebitSatang: satang}
	}
	cr := func(account string, satang int64) JournalLine {
		return JournalLine{Account: account, CreditSatang: satang}
	}
	for _, tc := range []struct {
		name  string
		lines []JournalLine
		want  int64
	}{
		{"remittance", []JournalLine{dr("1120", 100_00), cr("1131", 100_00)}, 0},
		{"cash counter", []JournalLine{dr("1110", 100_00), cr("1131", 100_00)}, 0},
		{"remittance less 3% withholding tax", []JournalLine{dr("1120", 97_00), dr("1160", 3_00), cr("1131", 100_00)}, 0},
		{"withholding tax above 5% is not a receipt", []JournalLine{dr("1120", 50_00), dr("1160", 50_00), cr("1131", 100_00)}, 45_00},
		{"5% tax rounded up to a satang", []JournalLine{dr("1120", 94_99), dr("1160", 5_02), cr("1131", 100_01)}, 1},
		{"5% tax on an uneven amount", []JournalLine{dr("1120", 95_00), dr("1160", 5_01), cr("1131", 100_01)}, 0},
		{"short payment", []JournalLine{dr("1120", 90_00), dr("4190", 10_00), cr("1131", 100_00)}, 10_00},
		{"write-off to returns", []JournalLine{dr("4190", 100_00), cr("1131", 100_00)}, 100_00},
		{"moved to trade receivables", []JournalLine{dr("1130", 100_00), cr("1131", 100_00)}, 100_00},
		{"revenue raises the receivable", []JournalLine{dr("1131", 100_00), cr("4120", 100_00)}, 0},
		{"other accounts", []JournalLine{dr("5240", 100_00), cr("1120", 100_00)}, 0},
		{"bank moves out in the same entry", []JournalLine{dr("1120", 100_00), cr("1120", 100_00), dr("5240", 100_00), cr("1131", 100_00)}, 100_00},
		{"one receipt for both receivables", []JournalLine{dr("1120", 100_00), cr("1131", 60_00), cr("1130", 40_00)}, 0},
		{"write-off beside a trade customer's receipt", []JournalLine{dr("1120", 100_00), cr("1130", 100_00), dr("4190", 100_00), cr("1131", 100_00)}, 100_00},
		{"split lines", []JournalLine{dr("4190", 60_00), dr("5240", 40_00), cr("1131", 50_00), cr("1131", 50_00)}, 100_00},
	} {
		if got := ReceivableWriteOffSatang(tc.lines); got != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, got, tc.want)
		}
	}
	// Lines the ledger refuses anyway (negative, or summing past int64) must not wrap into "no write-off".
	if got := ReceivableWriteOffSatang([]JournalLine{cr("1131", MaxSatang), cr("1131", MaxSatang), dr("4190", MaxSatang)}); got <= 0 {
		t.Errorf("huge write-off = %d, want positive", got)
	}
}

// The check and the reversal are two calls: an entry posted between them must not be reversed unchecked.
func TestCheckManualJournalNeedsTheReversedEntry(t *testing.T) {
	if err := NewBook().CheckManualJournal(JournalRequest{Reverses: "JE-000001"}); !errors.Is(err, ErrUnknownEntry) {
		t.Errorf("reversing an entry that is not posted yet = %v, want %v", err, ErrUnknownEntry)
	}
}
