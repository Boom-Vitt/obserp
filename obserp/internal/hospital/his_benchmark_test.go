package hospital

import (
	"fmt"
	"slices"
	"testing"
)

// One operation posts a synthetic day to a fresh in-memory ledger and replays it
// in full. Sites deliberately reuse message and transaction references.
func BenchmarkHISScopedBusyDay(b *testing.B) {
	sites := []struct {
		id              string
		messages, lines int
		self, insurer   int64
	}{
		{"SITE-A", 60, 6000, 15_006_000, 45_000_000},
		{"SITE-B", 40, 4000, 10_004_000, 30_000_000},
		{"SITE-C", 20, 2000, 5_002_000, 15_000_000},
	}
	allowed := func(site, department string) bool {
		return (site == "SITE-A" || site == "SITE-B" || site == "SITE-C") && (department == "" || department == "LAB")
	}
	var day []Batch
	for _, site := range sites {
		for m := range site.messages {
			msg := tBatch(fmt.Sprintf("M%d", m))
			msg.HospitalID = site.id
			for i := range 100 {
				line := tCharge(fmt.Sprintf("T%d-%d", m, i), fmt.Sprintf("VN%d-%d", m, i/5), "LAB", RevMedical,
					PayerAmount{PayerSelfPay, 2501}, PayerAmount{PayerInsurer, 7500})
				line.Type = ChargeTypeCharge
				msg.Charges = append(msg.Charges, line)
			}
			day = append(day, msg)
		}
	}

	b.ReportAllocs()
	for b.Loop() {
		ledger := NewLedger()
		for _, status := range []string{StatusPosted, StatusDuplicate} {
			for _, msg := range day {
				res, err := ledger.IngestScoped(msg, allowed)
				if err != nil || res.Status != status || (status == StatusDuplicate && res.PostedSatang != 0) {
					b.Fatalf("%s/%s: want %s, got %+v, err=%v", msg.HospitalID, msg.MsgControlID, status, res, err)
				}
			}
		}
		b.StopTimer()
		lines := map[string]int{}
		for key := range ledger.txns {
			lines[key.hospital]++
		}
		for _, site := range sites {
			got := ledger.TieOut(site.id, tDay)
			want := []PayerTieOut{
				{PayerSelfPay, site.self, site.self, 0},
				{PayerInsurer, site.insurer, site.insurer, 0},
			}
			total := site.self + site.insurer
			if lines[site.id] != site.lines || got.MessagesPosted != site.messages || got.DuplicatesIgnored != site.messages ||
				got.MessagesRejected != 0 || !got.Tied || got.HISNetSatang != total || got.ERPGLSatang != total || !slices.Equal(got.ByPayer, want) {
				b.Fatalf("want %+v, got %d lines and %+v", site, lines[site.id], got)
			}
		}
		b.StartTimer()
	}
	b.ReportMetric(12_000, "unique-lines/op")
}
