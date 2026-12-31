package hospital

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestPGStoreHISReplayAfterPoolOutage(t *testing.T) {
	ctx := context.Background()
	_, openApp := startPG(t)
	now := time.Date(2026, 12, 21, 16, 59, 0, 0, time.UTC)
	first := tFirstBatch()
	second := tBatch("M2", tCharge("T3", "VN2", "OPD", "", PayerAmount{PayerSelfPay, 1}))

	app := openApp()
	store, err := OpenPGStore(ctx, app, "org-recovery", false, now)
	if err != nil {
		t.Fatal(err)
	}
	posted, _, err := store.Ingest(ctx, first, now)
	if err != nil || posted.Status != StatusPosted {
		t.Fatalf("before outage = %+v, %v", posted, err)
	}
	app.Close()
	failed, totals, err := store.Ingest(ctx, second, now)
	if !errors.Is(err, ErrStoreUnavailable) || !reflect.DeepEqual(failed, IngestResult{}) || totals != nil {
		t.Fatalf("write during outage = %+v, %v, %v", failed, totals, err)
	}
	if _, err := store.Overview(ctx, now); !errors.Is(err, ErrStoreUnavailable) {
		t.Fatalf("overview after failed write = %v, want unavailable", err)
	}

	// The sender missed the first acknowledgement and resends both after midnight in Bangkok.
	later := now.Add(2 * time.Minute)
	app = openApp()
	store, err = OpenPGStore(ctx, app, "org-recovery", false, later)
	if err != nil {
		t.Fatal(err)
	}
	replay, _, err := store.Ingest(ctx, first, later)
	if err != nil || replay.Status != StatusDuplicate || replay.EntryRef != posted.EntryRef || replay.PostedSatang != 0 {
		t.Fatalf("previously committed message = %+v, %v", replay, err)
	}
	retry, _, err := store.Ingest(ctx, second, later)
	if err != nil || retry.Status != StatusPosted || retry.PostedSatang != 1 {
		t.Fatalf("previously interrupted message = %+v, %v", retry, err)
	}

	reloaded, err := OpenPGStore(ctx, app, "org-recovery", false, later)
	if err != nil {
		t.Fatal(err)
	}
	want := TieOutReport{
		HospitalID: tHospital, BusinessDate: tDay, MessagesPosted: 2, DuplicatesIgnored: 1,
		HISNetSatang: 1_107_001, ERPGLSatang: 1_107_001, Tied: true,
		ByPayer: []PayerTieOut{{PayerSelfPay, 307_001, 307_001, 0}, {PayerInsurer, 800_000, 800_000, 0}},
	}
	if got := reloaded.book.Ledger.TieOut(tHospital, tDay); !reflect.DeepEqual(got, want) {
		t.Fatalf("recovered day = %+v, want %+v", got, want)
	}
}
