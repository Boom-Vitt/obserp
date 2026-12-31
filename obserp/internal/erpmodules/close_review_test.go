package erpmodules

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestCloseReviewCycle(t *testing.T) {
	const preparer = "11111111-1111-4111-8111-111111111111"
	const approver = "22222222-2222-4222-8222-222222222222"
	b, err := NewDemoBook(testNow)
	if err != nil {
		t.Fatal(err)
	}
	period := "2026-11" // the demo leaves the previous month open
	status := func() CloseStatus {
		t.Helper()
		s, err := b.CloseStatus(period, testNow)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	step := func(s CloseStatus, key string) CloseStep {
		for _, st := range s.Steps {
			if st.Key == key {
				return st
			}
		}
		t.Fatalf("no step %s", key)
		return CloseStep{}
	}
	act := func(op Op[Signed[CloseReviewInput], CloseReview], user, note string) (CloseReview, error) {
		return op.Run(b, Signed[CloseReviewInput]{UserID: user, Input: CloseReviewInput{Period: period, Note: note}}, testNow)
	}

	if s, _ := b.CloseStatus("", testNow); s.Period != period {
		t.Fatalf("default period %s, want %s", s.Period, period)
	}
	s := status()
	if s.Status != CloseOpen || len(s.Steps) != 6 || !step(s, "trial_balance").Done || step(s, "adjustments").Done || step(s, "adjustments").Count != 4 {
		t.Fatalf("fresh status: %+v", s)
	}
	if _, err := act(OpApproveClose, approver, ""); !errors.Is(err, ErrCloseState) {
		t.Fatalf("approve an open period: %v", err)
	}
	if _, err := act(OpSubmitClose, preparer, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := act(OpSubmitClose, preparer, ""); !errors.Is(err, ErrCloseState) {
		t.Fatalf("submit twice: %v", err)
	}
	if _, err := act(OpReturnClose, approver, ""); !errors.Is(err, ErrBadText) {
		t.Fatalf("send back without a reason: %v", err)
	}
	if r, err := act(OpReturnClose, approver, "ค่าเสื่อมราคายังไม่ลง"); err != nil || r.Status != CloseOpen || r.Cycle != 2 {
		t.Fatalf("send back: %+v %v", r, err)
	}
	if _, err := act(OpSubmitClose, preparer, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := act(OpApproveClose, preparer, ""); !errors.Is(err, ErrSeparation) {
		t.Fatalf("preparer approves own close: %v", err)
	}
	if _, err := act(OpApproveClose, approver, ""); !errors.Is(err, ErrCloseBlocked) {
		t.Fatalf("approve with depreciation outstanding: %v", err)
	}
	if status().Status != CloseInReview {
		t.Fatal("a refused approval changed the review")
	}
	for _, f := range b.acc.assets {
		if _, err := b.PostAssetDepreciation(AssetDepreciationRequest{Code: f.Code, Period: period}, testNow); err != nil {
			t.Fatal(f.Code, err)
		}
	}
	r, err := act(OpApproveClose, approver, "")
	if err != nil || r.Status != CloseClosed || r.ApprovedBy != approver {
		t.Fatalf("approve: %+v %v", r, err)
	}
	s = status()
	if s.Status != CloseClosed || s.LockDate != "2026-11-30" || !step(s, "close").Done || !step(s, "review").Done || len(s.Review.History) != 4 {
		t.Fatalf("closed status: %+v", s)
	}
	if _, err := act(OpReturnClose, approver, "late"); !errors.Is(err, ErrCloseState) {
		t.Fatalf("send back a closed period: %v", err)
	}
	if s, _ := b.CloseStatus("", testNow); s.Period != "2026-12" || s.Ended {
		t.Fatalf("next period: %+v", s)
	}
}

// A restart replays the stored signed events through the same rules.
func TestCloseReviewReplays(t *testing.T) {
	const preparer = "11111111-1111-4111-8111-111111111111"
	const approver = "22222222-2222-4222-8222-222222222222"
	fresh, err := NewDemoBook(testNow)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []struct{ kind, user, note string }{
		{"submit_close", preparer, ""}, {"return_close", approver, "แก้รายการปรับปรุง"}, {"submit_close", preparer, ""},
	} {
		raw, _ := json.Marshal(Signed[CloseReviewInput]{UserID: e.user, Input: CloseReviewInput{Period: "2026-11", Note: e.note}})
		if err := replays[e.kind](fresh, raw, testNow); err != nil {
			t.Fatal(e.kind, err)
		}
	}
	s, err := fresh.CloseStatus("2026-11", testNow)
	if err != nil || s.Status != CloseInReview || s.Review.Cycle != 2 || s.Review.SubmittedBy != preparer || len(s.Review.History) != 3 {
		t.Fatalf("replayed: %+v %v", s, err)
	}
}
