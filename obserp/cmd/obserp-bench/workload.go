package main

import "sync"

// The workload is a synthetic Thai hospital back office: billing, receivables,
// doctor fee payable and pharmacy stock. It holds no patient identity, no
// clinical content and no card data. Every amount is integer satang (int64).

const (
	numBranches      = 7
	branchLongstay   = 6
	doctorsPerBranch = 40
	numSKUs          = 400
	whtBps           = 300 // withholding applied to doctor fee payouts in this workload
)

var (
	branchNames  = [numBranches]string{"DGH1", "DGH3", "DGH8", "DGH9", "Riverside2", "Seaside", "Longstay"}
	branchWeight = [numBranches]uint64{15, 15, 15, 25, 10, 10, 10}
)

const (
	visitOPD = iota
	visitIPD
)

const (
	payerSelf = iota
	payerInsurer
	payerSSO
	payerNHSO
	numPayers
)

var payerWeight = [numPayers]uint64{payerSelf: 35, payerInsurer: 25, payerSSO: 30, payerNHSO: 10}

const (
	catRoom = iota
	catPharmacy
	catLab
	catImaging
	catProcedure
	catDoctorFee
	numCategories
)

const (
	acctARPatient = iota
	acctARInsurer
	acctARSSO
	acctARNHSO
	acctInventory
	acctDFPayable
	acctRevRoom
	acctRevPharmacy
	acctRevLab
	acctRevImaging
	acctRevProcedure
	acctRevDFShare
	acctCOGS
	numAccounts
)

var chart = [numAccounts]struct{ Code, Name string }{
	acctARPatient:    {"1130", "AR - Patient (Self-Pay)"},
	acctARInsurer:    {"1131", "AR - Private Insurer (GOP)"},
	acctARSSO:        {"1132", "AR - Social Security Office"},
	acctARNHSO:       {"1133", "AR - NHSO (UCEP)"},
	acctInventory:    {"1140", "Inventory - Pharmacy"},
	acctDFPayable:    {"2150", "Doctor Fee Payable 40(6)"},
	acctRevRoom:      {"4100", "Revenue - Room and Board"},
	acctRevPharmacy:  {"4110", "Revenue - Pharmacy"},
	acctRevLab:       {"4120", "Revenue - Laboratory"},
	acctRevImaging:   {"4130", "Revenue - Imaging"},
	acctRevProcedure: {"4140", "Revenue - Procedures"},
	acctRevDFShare:   {"4150", "Revenue - Hospital Share of Doctor Fee"},
	acctCOGS:         {"5100", "Cost of Goods Sold - Pharmacy"},
}

var (
	payerAccount   = [numPayers]uint8{acctARPatient, acctARInsurer, acctARSSO, acctARNHSO}
	revenueAccount = [numCategories]uint8{acctRevRoom, acctRevPharmacy, acctRevLab, acctRevImaging, acctRevProcedure, acctRevDFShare}

	categoryWeight = [2][numCategories]uint64{
		visitOPD: {catPharmacy: 35, catLab: 20, catImaging: 10, catProcedure: 10, catDoctorFee: 25},
		visitIPD: {catRoom: 20, catPharmacy: 30, catLab: 15, catImaging: 8, catProcedure: 10, catDoctorFee: 17},
	}
	// grossSatang is the [low, high] price of one line. Pharmacy is priced per SKU.
	grossSatang = [2][numCategories][2]int64{
		visitOPD: {catLab: {15_000, 350_000}, catImaging: {50_000, 800_000}, catProcedure: {30_000, 800_000}, catDoctorFee: {30_000, 150_000}},
		visitIPD: {catRoom: {180_000, 1_200_000}, catLab: {15_000, 350_000}, catImaging: {80_000, 1_800_000}, catProcedure: {300_000, 12_000_000}, catDoctorFee: {100_000, 3_000_000}},
	}
)

// chargeLine is one billing line. Patient + Payer always equals Gross.
type chargeLine struct {
	ID, Invoice                        int64
	Gross, Patient, Payer, DoctorShare int64 // satang
	Doctor, SKU, Qty                   int32
	Branch, Visit, Category, PayerKind uint8
}

// glLine is one side of a journal entry. Each invoice is one balanced entry.
type glLine struct {
	Entry           int64
	Debit, Credit   int64 // satang
	Line            int32
	Branch, Account uint8
}

// stockMove is one FEFO issue from one lot.
type stockMove struct {
	Invoice       int64
	Cost          int64 // satang
	SKU, Lot, Qty int32
	Branch        uint8
}

// batch is what one worker commits atomically.
type batch struct {
	charges []chargeLine
	gl      []glLine
	moves   []stockMove
	picks   []pick // scratch
}

func (b *batch) reset() {
	b.charges, b.gl, b.moves = b.charges[:0], b.gl[:0], b.moves[:0]
}

func shelfIndex(branch uint8, sku int32) int { return int(branch)*numSKUs + int(sku) }

// rng is splitmix64. It is written out instead of using math/rand so one seed
// gives the same satang totals on every Go version and machine.
type rng uint64

func (r *rng) next() uint64 {
	*r += 0x9E3779B97F4A7C15
	z := uint64(*r)
	z = (z ^ z>>30) * 0xBF58476D1CE4E5B9
	z = (z ^ z>>27) * 0x94D049BB133111EB
	return z ^ z>>31
}

// between returns a value in [low, high].
func (r *rng) between(low, high int64) int64 {
	return low + int64(r.next()%uint64(high-low+1))
}

func (r *rng) weighted(weights []uint64) uint8 {
	var total uint64
	for _, weight := range weights {
		total += weight
	}
	roll := r.next() % total
	for i, weight := range weights {
		if roll < weight {
			return uint8(i)
		}
		roll -= weight
	}
	panic("unreachable")
}

// streamRNG gives item n its own stream, so any worker can post any invoice
// and the result does not depend on scheduling.
func streamRNG(seed uint64, n int64) rng {
	r := rng(seed ^ uint64(n)*0xD6E8FEB86659FD93)
	return rng(r.next())
}

// split takes bps basis points of amount and returns the exact remainder, so
// part + rest == amount. Amounts here stay far below the 9e14 satang at which
// amount*bps would overflow int64.
func split(amount, bps int64) (part, rest int64) {
	part = amount * bps / 10000
	return part, amount - part
}

// withholding rounds half up to a whole satang with integer arithmetic.
func withholding(amount int64) int64 {
	return (amount*whtBps + 5000) / 10000
}

func doctorBps(doctor int32) int64 {
	return 7000 + 500*int64(doctor%4)
}

type lot struct {
	no, expiry, qty int32 // expiry is a day number
}

type pick struct{ lot, qty int32 }

// shelf is one SKU at one branch. Lots stay sorted by expiry and issue from
// the front: first expired, first out.
type shelf struct {
	mu               sync.Mutex
	lots             []lot
	lastLot, horizon int32
	received, issued int64
}

func (s *shelf) receive(expiry, qty int32) {
	s.lastLot++
	at := len(s.lots)
	for at > 0 && s.lots[at-1].expiry > expiry {
		at--
	}
	s.lots = append(s.lots, lot{})
	copy(s.lots[at+1:], s.lots[at:])
	s.lots[at] = lot{s.lastLot, expiry, qty}
	s.horizon = max(s.horizon, expiry)
	s.received += int64(qty)
}

// issue takes qty from the earliest expiry first and appends what it took.
// An empty shelf receives a new lot that expires after every earlier one.
func (s *shelf) issue(qty int32, picks []pick) []pick {
	s.mu.Lock()
	defer s.mu.Unlock()
	for qty > 0 {
		if len(s.lots) == 0 {
			s.receive(s.horizon+90, 120)
		}
		take := min(qty, s.lots[0].qty)
		picks = append(picks, pick{s.lots[0].no, take})
		s.lots[0].qty -= take
		s.issued += int64(take)
		qty -= take
		if s.lots[0].qty == 0 {
			s.lots = s.lots[1:]
		}
	}
	return picks
}

type invoice struct {
	branch, visit, payer uint8
	coverageBps          int64 // the payer's share of every line
	lines                int64
}

func drawInvoice(r *rng) invoice {
	inv := invoice{branch: r.weighted(branchWeight[:]), lines: r.between(2, 6)}
	ipdPercent := uint64(15)
	if inv.branch == branchLongstay {
		ipdPercent = 60
	}
	if r.next()%100 < ipdPercent {
		inv.visit, inv.lines = visitIPD, r.between(8, 24)
	}
	inv.payer = r.weighted(payerWeight[:])
	switch inv.payer {
	case payerInsurer:
		inv.coverageBps = 7000 + 1000*r.between(0, 3)
	case payerSSO, payerNHSO:
		inv.coverageBps = 10000
	}
	return inv
}

type workload struct {
	seed uint64
	// first[n] is the id of invoice n's first charge line. The last entry is the row count.
	first   []int64
	skus    [numSKUs]struct{ price, cost int64 } // satang per unit; cost is the standard cost
	shelves []shelf
}

func newWorkload(seed uint64, rows int64) *workload {
	w := &workload{seed: seed, shelves: make([]shelf, numBranches*numSKUs)}
	for i := range w.skus {
		r := streamRNG(seed^0x5C0FFEE, int64(i))
		price := r.between(100, 15_000)
		w.skus[i].price, w.skus[i].cost = price, max(1, price*r.between(35, 80)/100)
	}
	for i := range w.shelves {
		// Opening lots arrive out of expiry order, so FEFO differs from FIFO.
		for _, expiry := range [...]int32{180, 60, 120} {
			w.shelves[i].receive(expiry, 40)
		}
	}
	for id := int64(0); id < rows; {
		w.first = append(w.first, id)
		r := streamRNG(seed, int64(len(w.first)-1))
		id += drawInvoice(&r).lines
	}
	w.first = append(w.first, rows) // the last invoice is cut to fit the row count
	return w
}

func (w *workload) invoices() int64 { return int64(len(w.first) - 1) }

// post turns invoice n into its charge lines, one balanced journal entry and
// the pharmacy stock moves, all appended to b.
func (w *workload) post(n int64, b *batch) {
	r := streamRNG(w.seed, n)
	inv := drawInvoice(&r)
	var line int32
	gl := func(account uint8, debit, credit int64) {
		if debit+credit == 0 {
			return
		}
		line++
		b.gl = append(b.gl, glLine{Entry: n, Line: line, Branch: inv.branch, Account: account, Debit: debit, Credit: credit})
	}
	for id := w.first[n]; id < w.first[n+1]; id++ {
		c := chargeLine{ID: id, Invoice: n, Branch: inv.branch, Visit: inv.visit, PayerKind: inv.payer}
		c.Category = r.weighted(categoryWeight[inv.visit][:])
		if c.Category == catPharmacy {
			c.SKU, c.Qty = int32(r.between(0, numSKUs-1)), int32(r.between(1, 20))
			c.Gross = int64(c.Qty) * w.skus[c.SKU].price
		} else {
			bounds := grossSatang[inv.visit][c.Category]
			c.Gross = r.between(bounds[0], bounds[1])
		}
		c.Payer, c.Patient = split(c.Gross, inv.coverageBps)
		gl(acctARPatient, c.Patient, 0)
		gl(payerAccount[inv.payer], c.Payer, 0)
		if c.Category == catDoctorFee {
			c.Doctor = int32(inv.branch)*doctorsPerBranch + int32(r.between(1, doctorsPerBranch))
			var hospital int64
			c.DoctorShare, hospital = split(c.Gross, doctorBps(c.Doctor))
			gl(acctDFPayable, 0, c.DoctorShare)
			gl(acctRevDFShare, 0, hospital)
		} else {
			gl(revenueAccount[c.Category], 0, c.Gross)
		}
		if c.Category == catPharmacy {
			var cost int64
			b.picks = w.shelves[shelfIndex(c.Branch, c.SKU)].issue(c.Qty, b.picks[:0])
			for _, p := range b.picks {
				move := stockMove{Invoice: n, Branch: c.Branch, SKU: c.SKU, Lot: p.lot, Qty: p.qty, Cost: int64(p.qty) * w.skus[c.SKU].cost}
				b.moves = append(b.moves, move)
				cost += move.Cost
			}
			gl(acctCOGS, cost, 0)
			gl(acctInventory, 0, cost)
		}
		b.charges = append(b.charges, c)
	}
}
