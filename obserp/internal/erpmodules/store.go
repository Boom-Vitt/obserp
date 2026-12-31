// Package erpmodules is the Odoo-parity back office served under /api/v2/erp/*:
// accounting and finance, supply chain and procurement, operations
// (maintenance, helpdesk, projects, manufacturing, fleet), and HR with
// subscriptions and controlled documents.
//
// Every amount is int64 satang and every rate is integer basis points; nothing
// here uses floating point. A refusal is an *Error whose message is fixed text,
// so no response echoes request content.
//
// shortcut: each organisation's book lives in memory, like internal/hospital,
// and the overview says "persistence":"memory"; move the books to PostgreSQL
// before they hold real records.
package erpmodules

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/money"
)

// MaxSatang bounds every amount and quantity, so JSON clients never lose precision.
const MaxSatang = int64(money.MaxSafeSatang)

const bpsDenominator = 10_000

// maxRecords caps every list a request can grow, so one tenant cannot exhaust memory.
const maxRecords = 50_000

// The journal is bounded by the memory its entries hold, not by their count, because one entry can be 2 or 100
// lines. Each entry costs its lines plus entryOverheadLines (measured 2026-12-06: about 250 bytes per entry and
// 35 per line). The budget is the most the old 50,000-entry cap admitted, 50,000 entries of maxEntryLines, so
// the worst case stays near 185 MB while 2-20 line entries fit 4 to 12 times as many.
const (
	maxEntryLines      = 100
	entryOverheadLines = 7
	journalBudget      = maxRecords * (maxEntryLines + entryOverheadLines)
)

// overviewLimit is how many of the newest records a growing list shows.
const overviewLimit = 50

var bangkok = time.FixedZone("ICT", 7*60*60)

// BusinessDate is the Thai calendar date of an instant; Thailand has no daylight saving.
func BusinessDate(t time.Time) string { return t.In(bangkok).Format(time.DateOnly) }

// Refusal kinds. The HTTP layer maps each kind to one status.
var (
	ErrInvalid  = errors.New("erpmodules: invalid request")            // 400
	ErrNotFound = errors.New("erpmodules: not found")                  // 404
	ErrConflict = errors.New("erpmodules: conflicting state")          // 409
	ErrRejected = errors.New("erpmodules: refused by a business rule") // 422
	ErrFull     = errors.New("erpmodules: book is full")               // 507
)

// Error is a refusal with a stable machine code and a fixed message.
type Error struct {
	Kind error
	Code string
	Msg  string
}

func (e *Error) Error() string { return e.Msg }
func (e *Error) Unwrap() error { return e.Kind }

func refusal(kind error, code, msg string) *Error { return &Error{Kind: kind, Code: code, Msg: msg} }

// Refusals shared by every domain.
var (
	ErrBadDate      = refusal(ErrInvalid, "invalid_date", "dates must be real YYYY-MM-DD days from 2000 to 2099")
	ErrBadReference = refusal(ErrInvalid, "invalid_reference", "references are 1-40 letters, digits or . _ / - and start with a letter or digit")
	ErrBadText      = refusal(ErrInvalid, "invalid_text", "text must be printable, not blank, and within its length limit")
	ErrBadAmount    = refusal(ErrInvalid, "invalid_amount", "amounts must be whole satang inside the safe range")
	ErrBadQuantity  = refusal(ErrInvalid, "invalid_quantity", "quantities must be positive whole numbers inside their limit")
	ErrBadChoice    = refusal(ErrInvalid, "invalid_choice", "a field holds a value outside its allowed set")
	ErrBookFull     = refusal(ErrFull, "book_full", "this organisation's book has reached its record limit")
)

// Book is one organisation's ERP back office. One mutex guards every domain, so
// a cross-domain rule (a manufacturing reservation limiting a stock issue) sees
// one consistent state.
type Book struct {
	mu   sync.Mutex
	demo bool
	acc  accounting
	sc   supplyChain
	ops  operations
	hr   people

	proc          procurement
	poMakers      map[string]string
	payrollDrafts map[string]Signed[PayrollRequest]
	approvalMu    sync.Mutex
	approvals     map[string]ApprovalResult
	closeReviews  map[string]CloseReview // by YYYY-MM
}

// NewBook returns an empty book. The chart of accounts is reference data, so
// manual journal entries work from the first request.
func NewBook() *Book {
	return &Book{
		proc:     newProcurement(),
		poMakers: map[string]string{}, payrollDrafts: map[string]Signed[PayrollRequest]{},
		acc: accounting{
			byID: map[string]int{}, totals: map[string][2]int64{},
			initialDepreciation: map[string]int64{}, depreciationPostings: map[string][]AssetDepreciationPosting{},
		},
		sc:           supplyChain{reserved: map[[2]string]int64{}},
		approvals:    map[string]ApprovalResult{},
		closeReviews: map[string]CloseReview{},
	}
}

// NewDemoBook returns a book seeded with a coherent hospital-group
// demonstration, dated around now so expiry, SLA and review alerts are live.
// The seed goes through the same validated operations as live requests; every
// name and amount is synthetic.
func NewDemoBook(now time.Time) (*Book, error) {
	b := NewBook()
	b.demo = true
	b.proc.budgets[budgetKey{"DGH9", "ICU", now.In(bangkok).Year()}] = budgetBalance{Limit: 10000000}
	// Supply chain precedes operations: manufacturing orders reserve its stock.
	for _, seed := range []func(*Book, time.Time) error{seedAccounting, seedSupplyChain, seedOperations, seedPeople} {
		if err := seed(b, now); err != nil {
			return nil, err
		}
	}
	return b, nil
}

// Overview is the live snapshot served by GET /api/v2/erp/overview.
type Overview struct {
	AsOf        string             `json:"as_of"`
	Demo        bool               `json:"demo"`
	Persistence string             `json:"persistence"`
	Accounting  AccountingOverview `json:"accounting"`
	SupplyChain SupplyOverview     `json:"supply_chain"`
	Operations  OperationsOverview `json:"operations"`
	HR          HROverview         `json:"hr"`
}

// Overview builds the snapshot as of an instant. Every list is a copy, so the
// caller may encode it after the lock is released.
func (b *Book) Overview(now time.Time) (Overview, error) {
	return b.ScopedOverview(now, nil)
}

func (b *Book) ScopedOverview(now time.Time, allowed func(module, dept string) bool) (Overview, error) {
	if allowed == nil {
		return b.ScopedSiteOverview(now, nil)
	}
	return b.ScopedSiteOverview(now, func(module, site, dept string) bool { return allowed(module, dept) })
}

func (b *Book) ScopedSiteOverview(now time.Time, allowed func(module, site, dept string) bool) (Overview, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	today := BusinessDate(now)
	hr, err := b.hr.overview(today)
	if err != nil {
		// Stored data that cannot be summarised is a bug, not a refusal: drop the refusal type.
		return Overview{}, fmt.Errorf("erpmodules: overview: %v", err)
	}
	ov := Overview{
		AsOf:        today,
		Demo:        b.demo,
		Persistence: "memory",
		Accounting:  b.acc.overview(today),
		SupplyChain: b.sc.overview(today),
		Operations:  b.ops.overview(now),
		HR:          hr,
	}
	if allowed != nil {
		ov.scopeDepartments(func(module, dept string) bool { return allowed(module, "", dept) })
		b.scopeProcurement(&ov, allowed)
		count := 0
		for _, m := range b.sc.moves {
			if allowed("inventory", "", m.Department) && b.visibleLot(m.LotNo, allowed) {
				count++
			}
		}
		ov.SupplyChain.MovementCount = count
	}
	return ov, nil
}

var refPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,39}$`)

func checkRef(s string) error {
	if !refPattern.MatchString(s) {
		return ErrBadReference
	}
	return nil
}

// checkText accepts up to maxRunes printable runes, so free text cannot carry
// control characters into logs or exports.
func checkText(s string, maxRunes int) error {
	if !utf8.ValidString(s) || strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > maxRunes ||
		strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return ErrBadText
	}
	return nil
}

// parseDate accepts only canonical YYYY-MM-DD days from 2000 to 2099. The parse
// error is dropped because it would echo the input.
func parseDate(s string) (time.Time, error) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil || t.Format(time.DateOnly) != s || t.Year() < 2000 || t.Year() > 2099 {
		return time.Time{}, ErrBadDate
	}
	return t, nil
}

func checkDate(s string) error {
	_, err := parseDate(s)
	return err
}

// day parses a date that was validated or computed here. Validated dates also
// order correctly as strings, which the engines rely on.
func day(s string) time.Time {
	t, _ := time.Parse(time.DateOnly, s)
	return t
}

func addDays(date string, n int) string { return day(date).AddDate(0, 0, n).Format(time.DateOnly) }

// daysBetween is to minus from in whole days. Both are UTC midnights, so the
// division is exact; a Duration would saturate on far dates.
func daysBetween(from, to string) int { return int((day(to).Unix() - day(from).Unix()) / 86400) }

// addMonths moves a date by whole months and clamps to the last day of a
// shorter month, so Jan 31 plus one month is Feb 28 or 29.
func addMonths(date string, n int) string {
	t := day(date)
	first := time.Date(t.Year(), t.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(t.Day(), last)-1).Format(time.DateOnly)
}

func monthIndex(date string) int {
	t := day(date)
	return t.Year()*12 + int(t.Month()) - 1
}

func firstOfMonth(date string) string { return date[:8] + "01" }

// stamp is an instant as stored: Bangkok time, whole seconds.
func stamp(now time.Time) time.Time { return now.In(bangkok).Truncate(time.Second) }

// mulDiv returns a*b/c rounded half away from zero and refuses a result
// outside the safe range.
func mulDiv(a, b, c int64) (int64, error) {
	if c <= 0 {
		return 0, ErrBadAmount
	}
	n := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	d := big.NewInt(c)
	q, r := new(big.Int).QuoRem(n, d, new(big.Int))
	if r.Abs(r).Lsh(r, 1).Cmp(d) >= 0 {
		q.Add(q, big.NewInt(int64(n.Sign())))
	}
	if !q.IsInt64() || q.Int64() > MaxSatang || q.Int64() < -MaxSatang {
		return 0, ErrBadAmount
	}
	return q.Int64(), nil
}

// addSatang adds two amounts and refuses operands or a sum outside the safe range.
func addSatang(a, b int64) (int64, error) {
	if a > MaxSatang || a < -MaxSatang || b > MaxSatang || b < -MaxSatang {
		return 0, ErrBadAmount
	}
	if s := a + b; s <= MaxSatang && s >= -MaxSatang {
		return s, nil
	}
	return 0, ErrBadAmount
}

// overBps reports whether actual exceeds base by more than bps basis points.
func overBps(actual, base, bps int64) bool {
	lhs := new(big.Int).Mul(big.NewInt(actual), big.NewInt(bpsDenominator))
	rhs := new(big.Int).Mul(big.NewInt(base), big.NewInt(bpsDenominator+bps))
	return lhs.Cmp(rhs) > 0
}

// room refuses a new record once a list holds maxRecords.
func room(n int) error {
	if n >= maxRecords {
		return ErrBookFull
	}
	return nil
}

// ratioBps is part/total in basis points, truncated; 0 when total is not positive.
func ratioBps(part, total int64) int64 {
	if total <= 0 {
		return 0
	}
	n := new(big.Int).Mul(big.NewInt(part), big.NewInt(bpsDenominator))
	return n.Quo(n, big.NewInt(total)).Int64()
}

// newest copies up to n of the last records, newest first, never nil.
func newest[T any](s []T, n int) []T {
	out := append([]T{}, s[max(0, len(s)-n):]...)
	slices.Reverse(out)
	return out
}
