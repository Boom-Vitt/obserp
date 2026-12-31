package erpmodules

import (
	"fmt"
	"slices"
	"time"
)

// AccountType classifies a ledger account; a contra account keeps its parent's type.
type AccountType string

// Account types.
const (
	AccountAsset     AccountType = "asset"
	AccountLiability AccountType = "liability"
	AccountEquity    AccountType = "equity"
	AccountRevenue   AccountType = "revenue"
	AccountExpense   AccountType = "expense"
)

// Account is one ledger account of the chart.
type Account struct {
	Code   string      `json:"code"`
	NameTH string      `json:"name_th"`
	NameEN string      `json:"name_en"`
	Type   AccountType `json:"type"`
}

// Accounts the engines post to.
const (
	acctCash         = "1110"
	acctBank         = "1120"
	acctReceivable   = "1130"
	acctPatientAR    = "1131"
	acctWHTAsset     = "1160"
	acctOutputVAT    = "2130"
	acctSalesReturns = "4190"
	acctDepreciation = "5250"
)

// VATRateBps is the standard 7% Thai VAT.
const VATRateBps = 700

// chartOfAccounts is a Thai SME chart in the NPAEs layout (1 assets,
// 2 liabilities, 3 equity, 4 revenue, 5 expenses).
var chartOfAccounts = []Account{
	{"1110", "เงินสด", "Cash on hand", AccountAsset},
	{"1120", "เงินฝากธนาคาร - กระแสรายวัน", "Bank - current account", AccountAsset},
	{"1130", "ลูกหนี้การค้า", "Trade receivables", AccountAsset},
	{"1131", "ลูกหนี้ - ผู้ชำระเงินแทนลูกค้า", "Receivables - third-party payers", AccountAsset},
	{"1140", "สินค้าคงเหลือ", "Inventory", AccountAsset},
	{"1150", "ภาษีซื้อ", "Input VAT", AccountAsset},
	{"1160", "ภาษีเงินได้ถูกหัก ณ ที่จ่าย", "Withholding tax receivable", AccountAsset},
	{"1210", "เครื่องจักรและอุปกรณ์", "Machinery and equipment", AccountAsset},
	{"1211", "ค่าเสื่อมราคาสะสม - เครื่องจักรและอุปกรณ์", "Accumulated depreciation - machinery and equipment", AccountAsset},
	{"1220", "ยานพาหนะ", "Vehicles", AccountAsset},
	{"1221", "ค่าเสื่อมราคาสะสม - ยานพาหนะ", "Accumulated depreciation - vehicles", AccountAsset},
	{"1230", "อาคารและส่วนปรับปรุงอาคาร", "Buildings and improvements", AccountAsset},
	{"1231", "ค่าเสื่อมราคาสะสม - อาคาร", "Accumulated depreciation - buildings", AccountAsset},
	{"2110", "เจ้าหนี้การค้า", "Trade payables", AccountLiability},
	{"2120", "ค่าธรรมเนียมวิชาชีพค้างจ่าย", "Professional fees payable", AccountLiability},
	{"2130", "ภาษีขาย", "Output VAT", AccountLiability},
	{"2140", "ภาษีหัก ณ ที่จ่ายค้างจ่าย", "Withholding tax payable", AccountLiability},
	{"2150", "เงินสมทบประกันสังคมค้างจ่าย", "Social security payable", AccountLiability},
	{"2160", "ค่าใช้จ่ายค้างจ่าย", "Accrued expenses", AccountLiability},
	{"2170", "รายได้รับล่วงหน้า", "Unearned revenue", AccountLiability},
	{"3110", "ทุนที่ออกและชำระแล้ว", "Paid-up share capital", AccountEquity},
	{"3120", "กำไรสะสม", "Retained earnings", AccountEquity},
	{"4110", "รายได้จากการขาย", "Sales revenue", AccountRevenue},
	{"4120", "รายได้จากการให้บริการ", "Service revenue", AccountRevenue},
	{"4130", "รายได้จากการขายหน้าร้าน", "Point-of-sale revenue", AccountRevenue},
	{"4140", "รายได้ค่าบริการตามสัญญา", "Contract service revenue", AccountRevenue},
	{"4150", "รายได้จากการขายแพ็กเกจ", "Package sales revenue", AccountRevenue},
	{"4160", "รายได้จากลูกค้าองค์กร", "Corporate customer revenue", AccountRevenue},
	{"4190", "รับคืนและส่วนลดจ่าย", "Sales returns and allowances", AccountRevenue},
	{"4210", "รายได้อื่น", "Other income", AccountRevenue},
	{"5110", "ต้นทุนขายและบริการ", "Cost of sales and services", AccountExpense},
	{"5120", "ค่าธรรมเนียมวิชาชีพ", "Professional fees", AccountExpense},
	{"5210", "เงินเดือนและค่าจ้าง", "Salaries and wages", AccountExpense},
	{"5220", "เงินสมทบประกันสังคม - ส่วนนายจ้าง", "Social security - employer share", AccountExpense},
	{"5230", "ค่าซ่อมแซมและบำรุงรักษา", "Repairs and maintenance", AccountExpense},
	{"5240", "ค่าสาธารณูปโภค", "Utilities", AccountExpense},
	{"5250", "ค่าเสื่อมราคา", "Depreciation", AccountExpense},
	{"5260", "ค่าธรรมเนียมธนาคาร", "Bank charges", AccountExpense},
}

// hospitalAccountNames are the Thai and English names a hospital gives the same accounts.
var hospitalAccountNames = map[string][2]string{
	"1131": {"ลูกหนี้ค่ารักษาพยาบาล - ผู้จ่ายเงิน", "Patient receivables - payers"},
	"1140": {"สินค้าคงเหลือ - ยาและเวชภัณฑ์", "Inventory - drugs and medical supplies"},
	"1210": {"เครื่องมือแพทย์", "Medical equipment"},
	"1211": {"ค่าเสื่อมราคาสะสม - เครื่องมือแพทย์", "Accumulated depreciation - medical equipment"},
	"2120": {"ค่าธรรมเนียมแพทย์ค้างจ่าย", "Doctor fees payable"},
	"2170": {"รายได้รับล่วงหน้า - แพ็กเกจลองสเตย์", "Unearned revenue - longstay packages"},
	"4110": {"รายได้ค่ารักษาพยาบาลผู้ป่วยนอก", "Outpatient revenue"},
	"4120": {"รายได้ค่ารักษาพยาบาลผู้ป่วยใน", "Inpatient revenue"},
	"4130": {"รายได้ค่ายาและเวชภัณฑ์", "Pharmacy revenue"},
	"4140": {"รายได้ค่าบริการลองสเตย์", "Longstay service revenue"},
	"4150": {"รายได้คลินิกความงาม", "Aesthetic clinic revenue"},
	"4160": {"รายได้ตรวจสุขภาพองค์กร", "Corporate health check-up revenue"},
	"5110": {"ต้นทุนยาและเวชภัณฑ์", "Cost of drugs and supplies"},
	"5120": {"ค่าธรรมเนียมแพทย์", "Doctor fees"},
}

// UseHospitalNames renames the accounts of one overview for a server that runs the hospital module. Codes, types and
// amounts stay the same.
func (ov *AccountingOverview) UseHospitalNames() {
	for i, a := range ov.ChartOfAccounts {
		if n, ok := hospitalAccountNames[a.Code]; ok {
			ov.ChartOfAccounts[i].NameTH, ov.ChartOfAccounts[i].NameEN = n[0], n[1]
		}
	}
	for i, r := range ov.TrialBalance.Rows {
		if n, ok := hospitalAccountNames[r.Account]; ok {
			ov.TrialBalance.Rows[i].NameTH, ov.TrialBalance.Rows[i].NameEN = n[0], n[1]
		}
	}
}

func findAccount(code string) (Account, bool) {
	i := slices.IndexFunc(chartOfAccounts, func(a Account) bool { return a.Code == code })
	if i < 0 {
		return Account{}, false
	}
	return chartOfAccounts[i], true
}

// Accounting refusals.
var (
	ErrUnbalanced         = refusal(ErrRejected, "unbalanced_entry", "total debits must equal total credits")
	ErrPeriodClosed       = refusal(ErrRejected, "period_closed", "the date falls in a closed accounting period")
	ErrPeriodNotEnded     = refusal(ErrRejected, "period_not_ended", "only a period that has already ended can be closed")
	ErrBadPeriod          = refusal(ErrInvalid, "invalid_period", "periods are YYYY-MM from 2000 to 2099")
	ErrJournalLines       = refusal(ErrInvalid, "invalid_lines", "an entry needs 2-100 lines, each with exactly one positive side")
	ErrWriteOff           = refusal(ErrRejected, "receivable_write_off", "lowering receivables from third-party payers without money received needs a second person's approval")
	ErrJournalShape       = refusal(ErrInvalid, "invalid_entry", "send lines for a new entry or reverses for a reversal, not both")
	ErrUnknownAccount     = refusal(ErrInvalid, "unknown_account", "a line names an account outside the chart")
	ErrUnknownEntry       = refusal(ErrNotFound, "unknown_entry", "no journal entry has that id")
	ErrAlreadyReversed    = refusal(ErrConflict, "already_reversed", "the entry has already been reversed")
	ErrEntryReconciled    = refusal(ErrConflict, "entry_reconciled", "the entry is matched to a bank statement line")
	ErrEntryReversed      = refusal(ErrRejected, "entry_reversed", "a reversed entry cannot back a bank statement line")
	ErrUnknownBankLine    = refusal(ErrNotFound, "unknown_bank_line", "no bank statement line has that id")
	ErrBankLineReconciled = refusal(ErrConflict, "bank_line_reconciled", "the bank statement line is already reconciled")
	ErrAmountMismatch     = refusal(ErrRejected, "amount_mismatch", "the entry's bank movement differs from the statement line")
	ErrUnknownInvoice     = refusal(ErrNotFound, "unknown_invoice", "no invoice has that number")
	ErrOverCredit         = refusal(ErrRejected, "credit_exceeds_invoice", "the credit exceeds what is left to credit on the invoice")
	ErrBadAsset           = refusal(ErrInvalid, "invalid_asset", "an asset needs an asset account, a cost above its salvage value and a life of 1-600 months")
)

// JournalLine is one side of a posting; exactly one of the amounts is positive.
type JournalLine struct {
	Account      string `json:"account"`
	DebitSatang  int64  `json:"debit_satang"`
	CreditSatang int64  `json:"credit_satang"`
}

// JournalEntry is a posted entry. It never changes: a correction is a new
// entry that reverses it, linked both ways.
type JournalEntry struct {
	ID          string        `json:"id"`
	Date        string        `json:"date"`
	Memo        string        `json:"memo,omitempty"`
	Lines       []JournalLine `json:"lines"`
	TotalSatang int64         `json:"total_satang"`
	PostedAt    time.Time     `json:"posted_at"`
	ReversalOf  string        `json:"reversal_of,omitempty"`
	ReversedBy  string        `json:"reversed_by,omitempty"`
}

// JournalRequest posts a manual entry, or with Reverses, the reversal of a posted one.
type JournalRequest struct {
	Date     string        `json:"date"`
	Memo     string        `json:"memo,omitempty"`
	Lines    []JournalLine `json:"lines,omitempty"`
	Reverses string        `json:"reverses,omitempty"`
}

// PeriodCloseRequest locks a fiscal month.
type PeriodCloseRequest struct {
	Period string `json:"period"` // YYYY-MM
}

// PeriodLock reports the lock date after a close: no entry may be dated on or before it.
type PeriodLock struct {
	Period        string `json:"period"`
	LockDate      string `json:"lock_date"`
	AlreadyClosed bool   `json:"already_closed"`
}

// BankLine is one line of the bank statement.
type BankLine struct {
	ID           string `json:"id"`
	Date         string `json:"date"`
	Description  string `json:"description"`
	AmountSatang int64  `json:"amount_satang"` // deposits positive, withdrawals negative
	EntryID      string `json:"entry_id,omitempty"`
	ReconciledOn string `json:"reconciled_on,omitempty"`
}

// BankReconcileRequest matches one statement line to one posted entry.
type BankReconcileRequest struct {
	BankLineID string `json:"bank_line_id"`
	EntryID    string `json:"entry_id"`
}

// FixedAsset is one capitalised asset, depreciated straight line by month.
type FixedAsset struct {
	Code             string `json:"code"`
	Name             string `json:"name"`
	Account          string `json:"account"`
	AcquiredOn       string `json:"acquired_on"`
	CostSatang       int64  `json:"cost_satang"`
	SalvageSatang    int64  `json:"salvage_satang"`
	UsefulLifeMonths int    `json:"useful_life_months"`
}

// DepreciationStatus is an asset's depreciation as of a date.
type DepreciationStatus struct {
	FixedAsset
	PostedSatang       int64 `json:"posted_satang"`
	MonthlySatang      int64 `json:"monthly_satang"`
	FinalMonthSatang   int64 `json:"final_month_satang"` // absorbs the division remainder
	MonthsDepreciated  int   `json:"months_depreciated"`
	AccumulatedSatang  int64 `json:"accumulated_satang"`
	NetBookValueSatang int64 `json:"net_book_value_satang"`
}

// Invoice is a posted customer invoice.
type Invoice struct {
	No                string `json:"no"`
	Customer          string `json:"customer"`
	Date              string `json:"date"`
	RevenueAccount    string `json:"revenue_account"`
	NetSatang         int64  `json:"net_satang"`
	VATSatang         int64  `json:"vat_satang"`
	TotalSatang       int64  `json:"total_satang"`
	CreditedSatang    int64  `json:"credited_satang"` // net credited so far
	CreditedVATSatang int64  `json:"credited_vat_satang"`
	EntryID           string `json:"entry_id"`
}

// CreditNote is a posted credit against one invoice.
type CreditNote struct {
	No          string `json:"no"`
	InvoiceNo   string `json:"invoice_no"`
	Date        string `json:"date"`
	Reason      string `json:"reason"`
	NetSatang   int64  `json:"net_satang"`
	VATSatang   int64  `json:"vat_satang"`
	TotalSatang int64  `json:"total_satang"`
	EntryID     string `json:"entry_id"`
}

// TrialBalanceRow is one account's posted totals; the balance is debit minus credit.
type TrialBalanceRow struct {
	Account       string      `json:"account"`
	NameTH        string      `json:"name_th"`
	NameEN        string      `json:"name_en"`
	Type          AccountType `json:"type"`
	DebitSatang   int64       `json:"debit_satang"`
	CreditSatang  int64       `json:"credit_satang"`
	BalanceSatang int64       `json:"balance_satang"`
}

// TrialBalance lists every account with postings, in chart order.
type TrialBalance struct {
	Rows              []TrialBalanceRow `json:"rows"`
	TotalDebitSatang  int64             `json:"total_debit_satang"`
	TotalCreditSatang int64             `json:"total_credit_satang"`
	Balanced          bool              `json:"balanced"`
}

// AccountingOverview is the finance part of the overview.
type AccountingOverview struct {
	ChartOfAccounts []Account            `json:"chart_of_accounts"`
	LockDate        string               `json:"lock_date"`
	JournalCount    int                  `json:"journal_count"`
	JournalEntries  []JournalEntry       `json:"journal_entries"` // newest first
	TrialBalance    TrialBalance         `json:"trial_balance"`
	BankLines       []BankLine           `json:"bank_lines"`
	BankAccount     string               `json:"bank_account"`
	FixedAssets     []DepreciationStatus `json:"fixed_assets"`
	Invoices        []Invoice            `json:"invoices"`
	CreditNotes     []CreditNote         `json:"credit_notes"`
	VATRateBps      int64                `json:"vat_rate_bps"`
}

type accounting struct {
	lockDate             string              // entries dated on or before it are refused
	entries              []JournalEntry      // append-only
	byID                 map[string]int      // entry id to index
	totals               map[string][2]int64 // account to debit and credit totals
	posted               int64               // sum of entry totals, kept within MaxSatang so every derived sum is exact
	used                 int                 // journalBudget spent: each entry's lines plus entryOverheadLines
	bank                 []BankLine
	assets               []FixedAsset
	initialDepreciation  map[string]int64
	depreciationPostings map[string][]AssetDepreciationPosting
	invoices             []Invoice
	credits              []CreditNote
}

// post validates and posts one entry; nothing changes unless every check passes.
func (a *accounting) post(date, memo string, lines []JournalLine, reversalOf string, now time.Time) (JournalEntry, error) {
	if err := checkDate(date); err != nil {
		return JournalEntry{}, err
	}
	if memo != "" {
		if err := checkText(memo, 200); err != nil {
			return JournalEntry{}, err
		}
	}
	if len(lines) < 2 || len(lines) > maxEntryLines {
		return JournalEntry{}, ErrJournalLines
	}
	var debit, credit int64
	for _, l := range lines {
		if _, ok := findAccount(l.Account); !ok {
			return JournalEntry{}, ErrUnknownAccount
		}
		if l.DebitSatang < 0 || l.CreditSatang < 0 || (l.DebitSatang > 0) == (l.CreditSatang > 0) {
			return JournalEntry{}, ErrJournalLines
		}
		var err error
		if debit, err = addSatang(debit, l.DebitSatang); err != nil {
			return JournalEntry{}, err
		}
		if credit, err = addSatang(credit, l.CreditSatang); err != nil {
			return JournalEntry{}, err
		}
	}
	if debit != credit {
		return JournalEntry{}, ErrUnbalanced
	}
	if date <= a.lockDate {
		return JournalEntry{}, ErrPeriodClosed
	}
	if a.posted+debit > MaxSatang {
		return JournalEntry{}, ErrBookFull
	}
	cost := len(lines) + entryOverheadLines
	if a.used+cost > journalBudget {
		return JournalEntry{}, ErrBookFull
	}
	e := JournalEntry{
		ID: fmt.Sprintf("JE-%06d", len(a.entries)+1), Date: date, Memo: memo, Lines: slices.Clone(lines),
		TotalSatang: debit, PostedAt: stamp(now), ReversalOf: reversalOf,
	}
	for _, l := range lines {
		t := a.totals[l.Account]
		a.totals[l.Account] = [2]int64{t[0] + l.DebitSatang, t[1] + l.CreditSatang}
	}
	a.posted += debit
	a.used += cost
	a.byID[e.ID] = len(a.entries)
	a.entries = append(a.entries, e)
	return e, nil
}

// PostJournal posts a balanced manual entry, or the reversal of a posted one.
// Posted entries are immutable; the reversal mirrors every line on its own
// date, which must be in an open period like any other entry.
func (b *Book) PostJournal(req JournalRequest, now time.Time) (JournalEntry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := &b.acc
	if req.Reverses == "" {
		return a.post(req.Date, req.Memo, req.Lines, "", now)
	}
	// A manual reversal would leave the originating matched bill or released payment live.
	for _, v := range b.sc.bills {
		if _, linked := b.proc.orders[v.PONo]; linked && (v.BillEntry == req.Reverses || v.PaymentEntry == req.Reverses) {
			return JournalEntry{}, ErrStage
		}
	}
	if len(req.Lines) > 0 {
		return JournalEntry{}, ErrJournalShape
	}
	i, ok := a.byID[req.Reverses]
	if !ok {
		return JournalEntry{}, ErrUnknownEntry
	}
	orig := a.entries[i]
	if orig.ReversedBy != "" {
		return JournalEntry{}, ErrAlreadyReversed
	}
	if a.matched(orig.ID) {
		return JournalEntry{}, ErrEntryReconciled
	}
	lines := make([]JournalLine, len(orig.Lines))
	for j, l := range orig.Lines {
		lines[j] = JournalLine{Account: l.Account, DebitSatang: l.CreditSatang, CreditSatang: l.DebitSatang}
	}
	memo := req.Memo
	if memo == "" {
		memo = "Reversal of " + orig.ID
	}
	rev, err := a.post(req.Date, memo, lines, orig.ID, now)
	if err != nil {
		return JournalEntry{}, err
	}
	a.entries[i].ReversedBy = rev.ID
	return rev, nil
}

// ReceivableWriteOffSatang is how much lines lower patient receivables beyond the money received: cash, bank, and
// withholding tax up to 5% of the amount rounded up, the top domestic service rate. Moving it to another account is a write-off.
// Money the entry credits to other accounts did not pay this one, so a write-off cannot hide beside another receipt.
func ReceivableWriteOffSatang(lines []JournalLine) int64 {
	net := map[string]int64{} // debit less credit; post refuses sums past the safe range
	for _, l := range lines {
		net[l.Account] += l.DebitSatang - l.CreditSatang
	}
	lowered := -net[acctPatientAR]
	if lowered <= 0 {
		return 0
	}
	money := net[acctCash] + net[acctBank]
	for account, n := range net {
		if account != acctCash && account != acctBank && account != acctPatientAR {
			money += min(0, n)
		}
	}
	return max(0, lowered-max(0, money)-min(max(0, net[acctWHTAsset]), (lowered-1)/20+1))
}

// CheckManualJournal refuses an entry one person may not post alone. Callers ask before PostJournal, never inside it:
// replaying a stored book must accept what it once posted, and an approved draft may write off.
func (b *Book) CheckManualJournal(req JournalRequest) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	lines := req.Lines
	if i, ok := b.acc.byID[req.Reverses]; ok {
		lines = nil
		for _, l := range b.acc.entries[i].Lines {
			lines = append(lines, JournalLine{Account: l.Account, DebitSatang: l.CreditSatang, CreditSatang: l.DebitSatang})
		}
	} else if req.Reverses != "" {
		return ErrUnknownEntry // if it is posted after this check, the reversal would run unchecked
	}
	if ReceivableWriteOffSatang(lines) > 0 {
		return ErrWriteOff
	}
	return nil
}

// periodEnd returns the last day of a YYYY-MM period.
func periodEnd(period string) (string, error) {
	t, err := time.Parse("2006-01", period)
	if err != nil || t.Format("2006-01") != period || t.Year() < 2000 || t.Year() > 2099 {
		return "", ErrBadPeriod
	}
	return t.AddDate(0, 1, -1).Format(time.DateOnly), nil
}

// ClosePeriod locks a month that has ended, and with it every earlier month:
// the book keeps one lock date, as Odoo does, and refuses entries on or before
// it. Closing a month that is already locked changes nothing.
func (b *Book) ClosePeriod(req PeriodCloseRequest, now time.Time) (PeriodLock, error) {
	end, err := periodEnd(req.Period)
	if err != nil {
		return PeriodLock{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if end >= BusinessDate(now) {
		return PeriodLock{}, ErrPeriodNotEnded
	}
	lock := PeriodLock{Period: req.Period, LockDate: b.acc.lockDate, AlreadyClosed: end <= b.acc.lockDate}
	if !lock.AlreadyClosed {
		b.acc.lockDate, lock.LockDate = end, end
	}
	return lock, nil
}

func (a *accounting) matched(entryID string) bool {
	return slices.ContainsFunc(a.bank, func(l BankLine) bool { return l.EntryID == entryID })
}

// ReconcileBank matches a statement line to a posted entry whose net movement
// on the bank account equals the line to the satang. Each side matches once.
func (b *Book) ReconcileBank(req BankReconcileRequest, now time.Time) (BankLine, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := &b.acc
	li := slices.IndexFunc(a.bank, func(l BankLine) bool { return l.ID == req.BankLineID })
	if li < 0 {
		return BankLine{}, ErrUnknownBankLine
	}
	if a.bank[li].EntryID != "" {
		return BankLine{}, ErrBankLineReconciled
	}
	ei, ok := a.byID[req.EntryID]
	if !ok {
		return BankLine{}, ErrUnknownEntry
	}
	e := a.entries[ei]
	if a.matched(e.ID) {
		return BankLine{}, ErrEntryReconciled
	}
	if e.ReversedBy != "" {
		return BankLine{}, ErrEntryReversed
	}
	var net int64 // at most 100 lines inside the safe range, so no overflow
	for _, l := range e.Lines {
		if l.Account == acctBank {
			net += l.DebitSatang - l.CreditSatang
		}
	}
	if net != a.bank[li].AmountSatang {
		return BankLine{}, ErrAmountMismatch
	}
	a.bank[li].EntryID, a.bank[li].ReconciledOn = e.ID, BusinessDate(now)
	return a.bank[li], nil
}

func (f FixedAsset) validate() error {
	if err := checkRef(f.Code); err != nil {
		return err
	}
	if err := checkText(f.Name, 120); err != nil {
		return err
	}
	if err := checkDate(f.AcquiredOn); err != nil {
		return err
	}
	acct, ok := findAccount(f.Account)
	if !ok || acct.Type != AccountAsset || f.CostSatang <= 0 || f.CostSatang > MaxSatang ||
		f.SalvageSatang < 0 || f.SalvageSatang >= f.CostSatang || f.UsefulLifeMonths < 1 || f.UsefulLifeMonths > 600 {
		return ErrBadAsset
	}
	return nil
}

// Depreciation is straight line by whole months from the month of acquisition;
// a month counts once it has ended on or before asOf. The last month absorbs
// the division remainder, so the full life depreciates exactly cost minus salvage.
func (f FixedAsset) Depreciation(asOf string) DepreciationStatus {
	base := f.CostSatang - f.SalvageSatang
	life := int64(f.UsefulLifeMonths)
	monthly := base / life
	done := monthIndex(asOf) - monthIndex(f.AcquiredOn)
	if addDays(asOf, 1)[8:] == "01" { // asOf is a month end, so its own month has ended
		done++
	}
	done = min(max(done, 0), f.UsefulLifeMonths)
	accumulated := monthly * int64(done)
	if done == f.UsefulLifeMonths {
		accumulated = base
	}
	return DepreciationStatus{
		FixedAsset: f, MonthlySatang: monthly, FinalMonthSatang: base - monthly*(life-1),
		MonthsDepreciated: done, AccumulatedSatang: accumulated, NetBookValueSatang: f.CostSatang - accumulated,
	}
}

// issueInvoice books a customer invoice: receivable against revenue, plus 7%
// output VAT when the service is VATable (medical care is exempt).
func (a *accounting) issueInvoice(customer, date, revenueAccount string, net int64, vatable bool, now time.Time) (Invoice, error) {
	if err := checkText(customer, 120); err != nil {
		return Invoice{}, err
	}
	if acct, ok := findAccount(revenueAccount); !ok || acct.Type != AccountRevenue {
		return Invoice{}, ErrUnknownAccount
	}
	if net <= 0 || net > MaxSatang {
		return Invoice{}, ErrBadAmount
	}
	var vat int64
	if vatable {
		var err error
		if vat, err = mulDiv(net, VATRateBps, bpsDenominator); err != nil {
			return Invoice{}, err
		}
	}
	total, err := addSatang(net, vat)
	if err != nil {
		return Invoice{}, err
	}
	inv := Invoice{
		No: fmt.Sprintf("INV-%05d", len(a.invoices)+1), Customer: customer, Date: date, RevenueAccount: revenueAccount,
		NetSatang: net, VATSatang: vat, TotalSatang: total,
	}
	lines := []JournalLine{{Account: acctReceivable, DebitSatang: total}, {Account: revenueAccount, CreditSatang: net}}
	if vat > 0 {
		lines = append(lines, JournalLine{Account: acctOutputVAT, CreditSatang: vat})
	}
	e, err := a.post(date, "Invoice "+inv.No, lines, "", now)
	if err != nil {
		return Invoice{}, err
	}
	inv.EntryID = e.ID
	a.invoices = append(a.invoices, inv)
	return inv, nil
}

// issueCreditNote credits part or all of an invoice's net amount. VAT follows
// at 7% but never past what is left on the invoice, and the credit that
// settles the invoice takes the VAT remainder, so crediting an invoice in full
// reverses it to the satang.
func (a *accounting) issueCreditNote(invoiceNo, date, reason string, net int64, now time.Time) (CreditNote, error) {
	i := slices.IndexFunc(a.invoices, func(inv Invoice) bool { return inv.No == invoiceNo })
	if i < 0 {
		return CreditNote{}, ErrUnknownInvoice
	}
	if err := checkText(reason, 200); err != nil {
		return CreditNote{}, err
	}
	if net <= 0 || net > MaxSatang {
		return CreditNote{}, ErrBadAmount
	}
	inv := &a.invoices[i]
	left, vatLeft := inv.NetSatang-inv.CreditedSatang, inv.VATSatang-inv.CreditedVATSatang
	if net > left {
		return CreditNote{}, ErrOverCredit
	}
	vat := vatLeft
	if net < left {
		v, err := mulDiv(net, VATRateBps, bpsDenominator)
		if err != nil {
			return CreditNote{}, err
		}
		vat = min(v, vatLeft)
	}
	cn := CreditNote{
		No: fmt.Sprintf("CN-%05d", len(a.credits)+1), InvoiceNo: inv.No, Date: date, Reason: reason,
		NetSatang: net, VATSatang: vat, TotalSatang: net + vat,
	}
	lines := []JournalLine{{Account: acctSalesReturns, DebitSatang: net}}
	if vat > 0 {
		lines = append(lines, JournalLine{Account: acctOutputVAT, DebitSatang: vat})
	}
	lines = append(lines, JournalLine{Account: acctReceivable, CreditSatang: cn.TotalSatang})
	e, err := a.post(date, "Credit note "+cn.No+" for "+inv.No, lines, "", now)
	if err != nil {
		return CreditNote{}, err
	}
	cn.EntryID = e.ID
	inv.CreditedSatang += net
	inv.CreditedVATSatang += vat
	a.credits = append(a.credits, cn)
	return cn, nil
}

func (a *accounting) overview(today string) AccountingOverview {
	ov := AccountingOverview{
		ChartOfAccounts: append([]Account{}, chartOfAccounts...),
		LockDate:        a.lockDate,
		JournalCount:    len(a.entries),
		JournalEntries:  newest(a.entries, overviewLimit),
		TrialBalance:    TrialBalance{Rows: []TrialBalanceRow{}},
		BankLines:       append([]BankLine{}, a.bank...),
		BankAccount:     acctBank,
		FixedAssets:     []DepreciationStatus{},
		Invoices:        append([]Invoice{}, a.invoices...),
		CreditNotes:     append([]CreditNote{}, a.credits...),
		VATRateBps:      VATRateBps,
	}
	tb := &ov.TrialBalance
	for _, acct := range chartOfAccounts {
		t, ok := a.totals[acct.Code]
		if !ok {
			continue
		}
		tb.Rows = append(tb.Rows, TrialBalanceRow{
			Account: acct.Code, NameTH: acct.NameTH, NameEN: acct.NameEN, Type: acct.Type,
			DebitSatang: t[0], CreditSatang: t[1], BalanceSatang: t[0] - t[1],
		})
		// Each column sums to at most a.posted, which stays within MaxSatang.
		tb.TotalDebitSatang += t[0]
		tb.TotalCreditSatang += t[1]
	}
	tb.Balanced = tb.TotalDebitSatang == tb.TotalCreditSatang
	for _, f := range a.assets {
		status := f.Depreciation(today)
		status.PostedSatang = a.postedDepreciation(f)
		ov.FixedAssets = append(ov.FixedAssets, status)
	}
	return ov
}

// seedAccounting posts closed history (capital, asset purchases, depreciation
// to date), locks it, then posts the open months: payroll, revenue, payer
// remittances, invoices, a credit note, and a bank statement to reconcile.
func seedAccounting(b *Book, now time.Time) error {
	a := &b.acc
	today := BusinessDate(now)
	month := firstOfMonth(today)
	prev := addMonths(month, -1) // first day of the previous month, still open
	lock := addDays(prev, -1)    // the month before it is closed
	dr := func(acct string, s int64) JournalLine { return JournalLine{Account: acct, DebitSatang: s} }
	cr := func(acct string, s int64) JournalLine { return JournalLine{Account: acct, CreditSatang: s} }
	post := func(date, memo string, lines ...JournalLine) (string, error) {
		e, err := a.post(date, memo, lines, "", now)
		return e.ID, err
	}

	if _, err := post(addMonths(month, -30), "Paid-up share capital", dr(acctBank, 150_000_000_00), cr("3110", 150_000_000_00)); err != nil {
		return err
	}
	assets := []FixedAsset{
		{Code: "FA-MRI-01", Name: "MRI 1.5T scanner", Account: "1210", AcquiredOn: addMonths(month, -26), CostSatang: 45_000_000_00, SalvageSatang: 4_500_000_00, UsefulLifeMonths: 120},
		{Code: "FA-CT-01", Name: "CT scanner 128-slice", Account: "1210", AcquiredOn: addMonths(month, -14), CostSatang: 28_000_000_00, UsefulLifeMonths: 96},
		{Code: "FA-VENT-06", Name: "ICU ventilators (6 units)", Account: "1210", AcquiredOn: addDays(addMonths(month, -7), 9), CostSatang: 5_400_000_33, UsefulLifeMonths: 84},
		{Code: "FA-AMB-01", Name: "Advanced life support ambulance", Account: "1220", AcquiredOn: addMonths(month, -9), CostSatang: 2_850_000_00, SalvageSatang: 285_000_00, UsefulLifeMonths: 60},
	}
	var depEquipment, depVehicles int64
	for _, f := range assets {
		if err := f.validate(); err != nil {
			return err
		}
		if _, err := post(f.AcquiredOn, "Acquisition of "+f.Code, dr(f.Account, f.CostSatang), cr(acctBank, f.CostSatang)); err != nil {
			return err
		}
		a.assets = append(a.assets, f)
		dep := f.Depreciation(lock).AccumulatedSatang
		a.initialDepreciation[f.Code] = dep
		if f.Account == "1220" {
			depVehicles += dep
		} else {
			depEquipment += dep
		}
	}
	if _, err := post(lock, "Depreciation to the last closed month", dr(acctDepreciation, depEquipment+depVehicles),
		cr("1211", depEquipment), cr("1221", depVehicles)); err != nil {
		return err
	}
	a.lockDate = lock

	open := []struct {
		date, memo string
		lines      []JournalLine
	}{
		{addDays(prev, 1), "Drug and supply purchases", []JournalLine{dr("1140", 1_190_250_00), cr("2110", 1_190_250_00)}},
		{addDays(prev, 2), "Payroll accrual", []JournalLine{dr("5210", 1_265_000_00), dr("5220", 15_750_00),
			cr("2140", 48_300_00), cr("2150", 31_500_00), cr("2160", 1_200_950_00)}},
		{addDays(prev, 24), "Outpatient and inpatient revenue recognised", []JournalLine{dr(acctPatientAR, 8_920_450_00),
			cr("4110", 3_120_000_00), cr("4120", 4_985_450_00), cr("4130", 815_000_00)}},
	}
	for _, e := range open {
		if _, err := post(e.date, e.memo, e.lines...); err != nil {
			return err
		}
	}
	sso, err := post(addDays(prev, 11), "SSO remittance received", dr(acctBank, 3_456_789_50), cr(acctPatientAR, 3_456_789_50))
	if err != nil {
		return err
	}
	if _, err := post(addDays(prev, 20), "Payment to Siam Medical Supply", dr("2110", 845_000_00), cr(acctBank, 845_000_00)); err != nil {
		return err
	}
	fee, err := post(today, "Bank service charge", dr("5260", 350_00), cr(acctBank, 350_00))
	if err != nil {
		return err
	}
	if _, err := a.issueInvoice("Thai Logistics Group (demo)", addDays(prev, 7), "4160", 486_000_00, false, now); err != nil {
		return err
	}
	aesthetic, err := a.issueInvoice("Aesthetic Partners Co., Ltd. (demo)", addDays(prev, 14), "4150", 120_000_00, true, now)
	if err != nil {
		return err
	}
	if _, err := a.issueCreditNote(aesthetic.No, addDays(prev, 26), "Two package sessions cancelled", 20_000_00, now); err != nil {
		return err
	}

	a.bank = []BankLine{
		{ID: "BSL-0001", Date: addDays(prev, 11), Description: "SSO remittance", AmountSatang: 3_456_789_50, EntryID: sso, ReconciledOn: addDays(prev, 12)},
		{ID: "BSL-0002", Date: addDays(prev, 20), Description: "Transfer to Siam Medical Supply", AmountSatang: -845_000_00},
		{ID: "BSL-0003", Date: today, Description: "Monthly service charge", AmountSatang: -350_00, EntryID: fee, ReconciledOn: today},
		{ID: "BSL-0004", Date: today, Description: "Insurer GOP remittance - awaiting advice", AmountSatang: 1_250_000_00},
	}
	return nil
}
