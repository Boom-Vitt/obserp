package hospital

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestHospitalHL7LostACKReplay(t *testing.T) {
	// FT1-2 is absent, so the transaction reference must survive reframing via MSH-10.
	msg := strings.Join([]string{
		`MSH|^~\&|HIS|PARKSIDE|OBSERP|ERP|20261220235959||DFT^P03|MSG001|T|2.5`,
		"PID|1",
		"PV1|1|I|WARD5||||||||||||||||AN-DEMO-1",
		"FT1|1|||20261220||CG|ROOM|||1|1250.01&THB||WARD5|INSURER_GOP|1000.00&THB",
	}, "\r")
	ledger := NewLedger()
	send := func(wire string) (IngestResult, error) {
		t.Helper()
		batch, err := ParseDFTP03(wire)
		if err != nil {
			t.Fatal(err)
		}
		return ledger.IngestScoped(batch, func(site, dept string) bool {
			return site == "PARKSIDE" && (dept == "" || dept == "WARD5")
		})
	}

	// The sender loses the first response and retries the unframed message with LF.
	first, err := send("\x0b" + msg + "\r\x1c\r")
	if err != nil || first.Status != StatusPosted || first.PostedSatang != 125_001 || first.EntryRef != "HIS:PARKSIDE:HIS:MSG001" {
		t.Fatalf("first post = %+v, %v", first, err)
	}
	retry := strings.ReplaceAll(msg, "\r", "\n")
	for n := 1; n <= 10; n++ {
		got, err := send(retry)
		if err != nil || got.Status != StatusDuplicate || got.EntryRef != first.EntryRef || got.PostedSatang != 0 || got.Journal != nil {
			t.Fatalf("retry %d = %+v, %v", n, got, err)
		}
	}

	if _, err := send(strings.ReplaceAll(retry, "WARD5", "WARD6")); !errors.Is(err, ErrOutsideScope) {
		t.Fatalf("other ward under same key = %v", err)
	}
	changed := strings.Replace(retry, "1250.01", "1250.02", 1)
	if _, err := send(changed); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("one-satang change under same key = %v", err)
	}
	nextFee := strings.NewReplacer("MSG001", "MSG002", "ROOM", "SERVICE", "1250.01", "1100.25").Replace(msg)
	next, err := send(nextFee)
	if err != nil || next.Status != StatusPosted || next.PostedSatang != 110_025 || next.EntryRef != "HIS:PARKSIDE:HIS:MSG002" {
		t.Fatalf("next post = %+v, %v", next, err)
	}
	want := TieOutReport{
		HospitalID: "PARKSIDE", BusinessDate: "2026-12-20", Tied: true,
		MessagesPosted: 2, DuplicatesIgnored: 10, MessagesRejected: 1,
		HISNetSatang: 235_026, ERPGLSatang: 235_026,
		ByPayer: []PayerTieOut{{PayerSelfPay, 35_026, 35_026, 0}, {PayerInsurer, 200_000, 200_000, 0}},
	}
	if got := ledger.TieOut(want.HospitalID, want.BusinessDate); !reflect.DeepEqual(got, want) {
		t.Fatalf("daily totals = %+v, want %+v", got, want)
	}
}
