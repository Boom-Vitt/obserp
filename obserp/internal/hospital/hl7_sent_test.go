package hospital

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

// The UI sends the entered HL7 byte for byte (T3 fix r4; the r3 component filter
// stripped the final pipe after a CD FT1-11 of U+001C, and frame trimming then made
// the credit a void). ui/src/__tests__/hospital-transitions.test.tsx writes each case
// with the bytes that went out on the wire. Credits are posted, not only parsed (T3 fix r5):
// each goes through the parser and ledger the his-ingest handler uses, after the fixture charge.
func TestHL7SentByTheUIIsTheEnteredMessage(t *testing.T) {
	data, err := os.ReadFile("testdata/hl7_sent.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Name, Raw, Sent string }
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 50 {
		t.Fatalf("only %d cases in the fixture", len(cases))
	}
	charge := ""
	for _, c := range cases {
		if c.Name == "fixture charge" {
			charge = c.Sent
		}
	}
	refused, credits, over := 0, 0, 0
	for _, c := range cases {
		if c.Sent != c.Raw {
			t.Errorf("%s: sent %q, entered %q", c.Name, c.Sent, c.Raw)
		}
		batch, err := ParseDFTP03(c.Sent)
		switch {
		case strings.Contains(c.Name, "CD FT1-11 U+001C"):
			refused++
			if err == nil {
				t.Errorf("%s: accepted as %+v, want refused", c.Name, batch.Charges)
			}
			for _, ch := range batch.Charges {
				if ch.Type == ChargeTypeVoid {
					t.Errorf("%s: posted as a void", c.Name)
				}
			}
		case strings.HasPrefix(c.Name, "CD with an amount"):
			credits++
			if err != nil || len(batch.Charges) != 1 || batch.Charges[0].Type != ChargeTypeCredit {
				t.Errorf("%s: parsed as %+v (%v), want one credit", c.Name, batch.Charges, err)
				continue
			}
			var sum int64
			for _, p := range batch.Charges[0].Payers {
				sum += p.AmountSatang
			}
			if sum != 1_250_000 {
				t.Errorf("%s: credit of %d satang, want 1,250,000", c.Name, sum)
			}
			l, res, err := postAfterCharge(t, charge, batch)
			if err != nil || res.Status != StatusPosted || res.PostedSatang != -1_250_000 || res.Journal == nil {
				t.Errorf("%s: posted %+v (%v), want a credit of 1,250,000 satang", c.Name, res, err)
				continue
			}
			ar := map[string]int64{}
			for _, ln := range res.Journal.Lines {
				ar[ln.Account] += ln.CreditSatang - ln.DebitSatang
			}
			if ar["113002"] != 1_000_000 || ar["113001"] != 250_000 {
				t.Errorf("%s: AR credited insurer %d and self-pay %d satang, want 1,000,000 and 250,000", c.Name, ar["113002"], ar["113001"])
			}
			if tie := l.TieOut(batch.HospitalID, batch.BusinessDate); !tie.Tied || tie.DiffSatang != 0 {
				t.Errorf("%s: tie-out after the credit %+v", c.Name, tie)
			}
		case strings.HasPrefix(c.Name, "CD over the self-pay left"):
			over++
			if err != nil {
				t.Errorf("%s: not parsed (%v), want refused by the ledger", c.Name, err)
				continue
			}
			if _, res, err := postAfterCharge(t, charge, batch); !errors.Is(err, ErrCreditExceeds) {
				t.Errorf("%s: posted %+v (%v), want ErrCreditExceeds", c.Name, res, err)
			}
		}
	}
	if refused < 4 || credits < 2 || over < 1 {
		t.Fatalf("fixture has %d refused, %d credit and %d over self-pay CD cases, want at least 4, 2 and 1", refused, credits, over)
	}
}

// postAfterCharge posts the fixture charge on a new ledger, then b, as the his-ingest handler does.
func postAfterCharge(t *testing.T, charge string, b Batch) (*Ledger, IngestResult, error) {
	t.Helper()
	l := NewLedger()
	first, err := ParseDFTP03(charge)
	if err == nil {
		_, err = l.Ingest(first)
	}
	if err != nil {
		t.Fatalf("fixture charge: %v", err)
	}
	res, err := l.Ingest(b)
	return l, res, err
}
