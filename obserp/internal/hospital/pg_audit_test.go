package hospital

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestPGHISAuditAcrossMidnight(t *testing.T) {
	ctx := t.Context()
	_, openApp := startPG(t)
	app := openApp()
	const org = "org-audit"
	at := time.Date(2026, 12, 21, 16, 59, 59, 0, time.UTC) // 23:59:59 in Bangkok
	next := at.Add(time.Second)
	store, err := OpenPGStore(ctx, app, org, false, at)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Ingest(ctx, tFirstBatch(), at); err != nil {
		t.Fatal(err)
	}
	late := tFirstBatch()
	late.BusinessDate = BusinessDate(next)
	if res, _, err := store.Ingest(ctx, late, next); err != nil || res.Status != StatusDuplicate {
		t.Fatalf("restamped replay: %q, %v", res.Status, err)
	}
	bad := tBatch("M2", tCharge("T3", "invalid free text", "OPD", "", PayerAmount{PayerSelfPay, 99}))
	bad.BusinessDate = late.BusinessDate
	if _, _, err := store.Ingest(ctx, bad, next); !errors.Is(err, ErrChargeRef) {
		t.Fatalf("invalid encounter: %v", err)
	}

	app.Close()
	app = openApp()
	store, err = OpenPGStore(ctx, app, org, false, next)
	if err != nil {
		t.Fatal(err)
	}
	// Check SQL NULLs without returning charge details in the test output.
	type event struct {
		seq                                         int64
		kind, hospital, sender, control, day, entry string
		net                                         int64
		postingFields                               int
		at                                          time.Time
	}
	var got []event
	asOrg(t, app, org, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, `select seq, kind, coalesce(hospital_id, ''), coalesce(sending_app, ''),
			coalesce(message_control_id, ''), coalesce(to_char(business_date, 'YYYY-MM-DD'), ''),
			coalesce(entry_ref, ''), coalesce(net_satang, 0), num_nonnulls(entry_ref, net_satang, payload), created_at
			from public.hospital_his_events order by seq`)
		var err error
		got, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (event, error) {
			var e event
			err := row.Scan(&e.seq, &e.kind, &e.hospital, &e.sender, &e.control, &e.day, &e.entry, &e.net, &e.postingFields, &e.at)
			e.at = e.at.UTC()
			return e, err
		})
		return err
	})
	want := []event{
		{seq: 1, kind: "open", postingFields: 1, at: at},
		{2, "posted", tHospital, "HIS", "M1", tDay, "HIS:DGH9:HIS:M1", 1_107_000, 3, at},
		{3, "duplicate", tHospital, "HIS", "M1", tDay, "", 0, 0, next},
		{4, "rejected", tHospital, "HIS", "M2", "2026-12-22", "", 0, 0, next},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("stored HIS trace = %+v, want %+v", got, want)
	}
	day := store.book.Ledger.TieOut(tHospital, tDay)
	if !day.Tied || day.HISNetSatang != 1_107_000 || day.MessagesPosted != 1 || day.DuplicatesIgnored != 1 || day.MessagesRejected != 0 {
		t.Fatalf("posting day = %+v", day)
	}
	day = store.book.Ledger.TieOut(tHospital, late.BusinessDate)
	if !day.Tied || day.HISNetSatang != 0 || day.MessagesPosted != 0 || day.DuplicatesIgnored != 0 || day.MessagesRejected != 1 {
		t.Fatalf("resend day = %+v", day)
	}
}
