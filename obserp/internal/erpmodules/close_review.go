package erpmodules

import (
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// A month's close moves open -> in_review -> closed, as the database's
// accounting_periods do: the preparer sends it for review, an independent
// approver sends it back with a reason (a new cycle) or approves it, and the
// approval closes the month through ClosePeriod. Each step is a signed event,
// so the book's write log is the audit trail and the state survives restarts.
const (
	CloseOpen     = "open"
	CloseInReview = "in_review"
	CloseClosed   = "closed"
)

var (
	ErrCloseState   = refusal(ErrConflict, "close_state", "the period is not in a state that allows this step")
	ErrCloseBlocked = refusal(ErrRejected, "close_blocked", "finish the earlier close steps before approving")
)

// CloseReviewInput names the month; Note is the reason for a send-back.
type CloseReviewInput struct {
	Period string `json:"period"`
	Note   string `json:"note,omitempty"`
}

// CloseEvent is one signed step of a month's review.
type CloseEvent struct {
	Action string    `json:"action"` // submitted, returned, approved
	By     string    `json:"by"`
	At     time.Time `json:"at"`
	Note   string    `json:"note,omitempty"`
}

// CloseReview is a month's review state and its history.
type CloseReview struct {
	Period      string       `json:"period"`
	Status      string       `json:"status"`
	Cycle       int          `json:"cycle"`
	SubmittedBy string       `json:"submitted_by,omitempty"`
	ApprovedBy  string       `json:"approved_by,omitempty"`
	Note        string       `json:"note,omitempty"`
	History     []CloseEvent `json:"history"`
}

// CloseStep is one line of the close checklist, read from the book.
type CloseStep struct {
	Key   string `json:"key"`
	Done  bool   `json:"done"`
	Count int    `json:"count,omitempty"` // items still open, or entries counted
}

// CloseStatus is the mobile close view of one month.
type CloseStatus struct {
	Period    string      `json:"period"`
	PeriodEnd string      `json:"period_end"`
	Ended     bool        `json:"ended"`
	LockDate  string      `json:"lock_date"`
	Status    string      `json:"status"`
	Steps     []CloseStep `json:"steps"`
	Review    CloseReview `json:"review"`
	// Trial balance through the period end, in satang.
	DebitSatang  int64 `json:"debit_satang"`
	CreditSatang int64 `json:"credit_satang"`
}

var (
	OpSubmitClose  = newOp("submit_close", (*Book).submitClose, func(r CloseReview) string { return "" })
	OpReturnClose  = newOp("return_close", (*Book).returnClose, func(r CloseReview) string { return "" })
	OpApproveClose = newOp("approve_close", (*Book).approveClose, func(r CloseReview) string { return "" })
)

// review returns the month's review, open in cycle 1 when none is stored.
func (b *Book) review(period string) CloseReview {
	r, ok := b.closeReviews[period]
	if !ok {
		r = CloseReview{Period: period, Status: CloseOpen, Cycle: 1}
	}
	r.History = append([]CloseEvent(nil), r.History...)
	if end, err := periodEnd(period); err == nil && end <= b.acc.lockDate {
		r.Status = CloseClosed // closed on the desktop lock before any review
	}
	return r
}

func (b *Book) record(r CloseReview, action string, req Signed[CloseReviewInput], now time.Time) (CloseReview, error) {
	if err := room(len(r.History)); err != nil {
		return CloseReview{}, err
	}
	r.History = append(r.History, CloseEvent{Action: action, By: req.UserID, At: stamp(now), Note: req.Input.Note})
	b.closeReviews[r.Period] = r
	return r, nil
}

func (b *Book) submitClose(req Signed[CloseReviewInput], now time.Time) (CloseReview, error) {
	end, err := periodEnd(req.Input.Period)
	if err != nil {
		return CloseReview{}, err
	}
	if req.UserID == "" {
		return CloseReview{}, ErrSeparation
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if end >= BusinessDate(now) {
		return CloseReview{}, ErrPeriodNotEnded
	}
	r := b.review(req.Input.Period)
	if r.Status != CloseOpen || req.Input.Note != "" {
		return CloseReview{}, ErrCloseState
	}
	r.Status, r.SubmittedBy, r.Note = CloseInReview, req.UserID, ""
	return b.record(r, "submitted", req, now)
}

func (b *Book) returnClose(req Signed[CloseReviewInput], now time.Time) (CloseReview, error) {
	if _, err := periodEnd(req.Input.Period); err != nil {
		return CloseReview{}, err
	}
	if err := checkText(req.Input.Note, 200); err != nil {
		return CloseReview{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.review(req.Input.Period)
	if r.Status != CloseInReview {
		return CloseReview{}, ErrCloseState
	}
	if !req.independent(erpwire.ApprovePeriodClose, r.SubmittedBy, false, now) {
		return CloseReview{}, ErrSeparation
	}
	r.Status, r.Cycle, r.Note = CloseOpen, r.Cycle+1, req.Input.Note
	return b.record(r, "returned", req, now)
}

func (b *Book) approveClose(req Signed[CloseReviewInput], now time.Time) (CloseReview, error) {
	end, err := periodEnd(req.Input.Period)
	if err != nil {
		return CloseReview{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.review(req.Input.Period)
	if r.Status != CloseInReview || req.Input.Note != "" {
		return CloseReview{}, ErrCloseState
	}
	if !req.independent(erpwire.ApprovePeriodClose, r.SubmittedBy, false, now) {
		return CloseReview{}, ErrSeparation
	}
	st := b.closeStatus(req.Input.Period, end, BusinessDate(now))
	for _, s := range st.Steps[:4] {
		if !s.Done {
			return CloseReview{}, ErrCloseBlocked
		}
	}
	// The lock date closes every earlier month too, so the month before must already be closed.
	if prevEnd, _ := periodEnd(addMonths(req.Input.Period+"-01", -1)[:7]); prevEnd > b.acc.lockDate {
		return CloseReview{}, ErrCloseBlocked
	}
	if end > b.acc.lockDate {
		b.acc.lockDate = end
	}
	r.Status, r.ApprovedBy = CloseClosed, req.UserID
	return b.record(r, "approved", req, now)
}

// CloseStatus reads a month's close checklist. An empty period means the
// first month after the lock date, the one the next close is about.
func (b *Book) CloseStatus(period string, now time.Time) (CloseStatus, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	today := BusinessDate(now)
	if period == "" {
		period = addMonths(firstOfMonth(today), -1)[:7]
		if b.acc.lockDate != "" {
			period = addDays(b.acc.lockDate, 1)[:7]
		}
	}
	end, err := periodEnd(period)
	if err != nil {
		return CloseStatus{}, err
	}
	return b.closeStatus(period, end, today), nil
}

func (b *Book) closeStatus(period, end, today string) CloseStatus {
	a := &b.acc
	r := b.review(period)
	st := CloseStatus{Period: period, PeriodEnd: end, Ended: end < today, LockDate: a.lockDate, Status: r.Status, Review: r}

	// 1. Documents prepared in the period but not yet posted: payroll waiting for approval.
	pending := 0
	for p := range b.payrollDrafts {
		if p == period {
			pending++
		}
	}
	// 2. Adjusting entries: depreciation every asset owes through the period end.
	owed := 0
	for _, f := range a.assets {
		if f.Depreciation(end).AccumulatedSatang > a.postedDepreciation(f) {
			owed++
		}
	}
	// 3. Trial balance through the period end.
	for _, e := range a.entries {
		if e.Date <= end {
			st.DebitSatang += e.TotalSatang
			st.CreditSatang += e.TotalSatang - imbalance(e)
		}
	}
	balanced := st.DebitSatang == st.CreditSatang
	ready := pending == 0 && owed == 0 && balanced
	st.Steps = []CloseStep{
		{Key: "documents", Done: pending == 0, Count: pending},
		{Key: "adjustments", Done: owed == 0, Count: owed},
		{Key: "trial_balance", Done: balanced},
		// 4. Draft statements are derived from a balanced, adjusted ledger.
		{Key: "statements", Done: ready},
		{Key: "review", Done: r.Status == CloseClosed},
		{Key: "close", Done: end <= a.lockDate},
	}
	return st
}

// imbalance is debit minus credit of one posted entry; the rules keep it zero.
func imbalance(e JournalEntry) int64 {
	var d int64
	for _, l := range e.Lines {
		d += l.DebitSatang - l.CreditSatang
	}
	return d
}
