package hospital

import (
	"cmp"
	"errors"
	"slices"
	"sync"
	"time"
)

// LotStatus says whether a lot may still be issued.
type LotStatus string

// Lot statuses.
const (
	LotAvailable LotStatus = "AVAILABLE"
	LotRecalled  LotStatus = "RECALLED"
)

// Cold-chain storage range in thousandths of a degree Celsius; both ends are in range.
const (
	ColdChainMinMilliC = 2000
	ColdChainMaxMilliC = 8000
)

// Pharmacy stock and unit-conversion errors.
var (
	ErrBadISODate        = errors.New("hospital: date must be YYYY-MM-DD")
	ErrDrugCode          = errors.New("hospital: drug code must be 24 digits")
	ErrLotInvalid        = errors.New("hospital: lot needs a unique lot number and a known status")
	ErrStockQuantity     = errors.New("hospital: quantity out of range")
	ErrStockEncounterRef = errors.New("hospital: issue needs an encounter reference code")
	ErrExpiryWindow      = errors.New("hospital: expiry window must not be negative")
	ErrInsufficientStock = errors.New("hospital: not enough usable stock")
	ErrUnknownLot        = errors.New("hospital: unknown lot")
	ErrUnitConversion    = errors.New("hospital: unit conversion needs both units and a positive pack size")
)

// Lot is one received batch of a drug in base (dispensing) units.
type Lot struct {
	LotNo     string    `json:"lot_no"`
	DrugCode  string    `json:"drug_code"` // 24-digit national drug code
	Location  string    `json:"location"`
	Expiry    string    `json:"expiry"` // YYYY-MM-DD, last usable day
	QtyBase   int64     `json:"qty_base"`
	ColdChain bool      `json:"cold_chain"` // must stay at 2-8 C
	Status    LotStatus `json:"status"`
}

// Pick is the quantity one issue took from one lot.
type Pick struct {
	LotNo   string `json:"lot_no"`
	Expiry  string `json:"expiry"`
	QtyBase int64  `json:"qty_base"`
}

// RecallIssue is the quantity of a recalled lot issued against one encounter.
type RecallIssue struct {
	EncounterRef string `json:"encounter_ref"`
	QtyBase      int64  `json:"qty_base"`
}

// RecallNotice says what a recall blocked on hand and where the rest went.
type RecallNotice struct {
	LotNo              string        `json:"lot_no"`
	DrugCode           string        `json:"drug_code"`
	QuarantinedQtyBase int64         `json:"quarantined_qty_base"` // on-hand qty blocked by the recall
	IssuedQtyBase      int64         `json:"issued_qty_base"`
	Issued             []RecallIssue `json:"issued"` // per encounter_ref, sorted by encounter_ref, quantities summed
}

// ExpiryAlert flags a stocked lot that is expired or about to expire.
type ExpiryAlert struct {
	LotNo    string    `json:"lot_no"`
	DrugCode string    `json:"drug_code"`
	Location string    `json:"location"`
	Expiry   string    `json:"expiry"`
	DaysLeft int       `json:"days_left"` // negative once expired
	QtyBase  int64     `json:"qty_base"`
	Expired  bool      `json:"expired"`
	Status   LotStatus `json:"status"`
}

// Stock is an in-memory lot register with FEFO issue and recall tracing, safe for concurrent use.
type Stock struct {
	mu     sync.Mutex
	lots   []Lot                       // sorted by drug_code, expiry, lot_no: FEFO order within a drug
	issued map[string]map[string]int64 // lot_no -> encounter_ref -> base units issued
}

func parseISODate(s string) (time.Time, error) {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}, ErrBadISODate // the parse error would echo the input
	}
	return t, nil
}

// ValidDrugCode reports whether code is exactly 24 ASCII digits.
func ValidDrugCode(code string) bool {
	if len(code) != 24 {
		return false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

// NewStock validates and copies lots; an empty status means AVAILABLE.
func NewStock(lots []Lot) (*Stock, error) {
	s := &Stock{lots: slices.Clone(lots), issued: map[string]map[string]int64{}}
	seen := map[string]bool{}
	byDrug := map[string]int64{}
	for i := range s.lots {
		l := &s.lots[i]
		if l.Status == "" {
			l.Status = LotAvailable
		}
		if l.LotNo == "" || seen[l.LotNo] || (l.Status != LotAvailable && l.Status != LotRecalled) {
			return nil, ErrLotInvalid
		}
		seen[l.LotNo] = true
		if !ValidDrugCode(l.DrugCode) {
			return nil, ErrDrugCode
		}
		if l.QtyBase < 0 || l.QtyBase > MaxSatang {
			return nil, ErrStockQuantity
		}
		var err error
		if byDrug[l.DrugCode], err = addSatang(byDrug[l.DrugCode], l.QtyBase); err != nil {
			return nil, ErrStockQuantity
		}
		if _, err := parseISODate(l.Expiry); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(s.lots, func(a, b Lot) int {
		return cmp.Or(cmp.Compare(a.DrugCode, b.DrugCode), cmp.Compare(a.Expiry, b.Expiry), cmp.Compare(a.LotNo, b.LotNo))
	})
	return s, nil
}

// Issue takes qtyBase units of a drug first-expired-first-out, all or nothing.
func (s *Stock) Issue(drugCode string, qtyBase int64, encounterRef, date string) ([]Pick, error) {
	if qtyBase <= 0 || qtyBase > MaxSatang {
		return nil, ErrStockQuantity
	}
	if !refPattern.MatchString(encounterRef) {
		return nil, ErrStockEncounterRef
	}
	if _, err := parseISODate(date); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Plan every pick before touching a lot, so a shortfall changes nothing.
	var picks []Pick
	var from []*Lot
	need := qtyBase
	for i := range s.lots {
		l := &s.lots[i]
		// Validated YYYY-MM-DD strings order the same as the dates they name.
		if need == 0 || l.DrugCode != drugCode || l.Status != LotAvailable || l.QtyBase == 0 || l.Expiry < date {
			continue
		}
		take := min(need, l.QtyBase)
		picks = append(picks, Pick{LotNo: l.LotNo, Expiry: l.Expiry, QtyBase: take})
		from = append(from, l)
		need -= take
	}
	if need > 0 {
		return nil, ErrInsufficientStock
	}
	for i, l := range from {
		l.QtyBase -= picks[i].QtyBase
		if s.issued[l.LotNo] == nil {
			s.issued[l.LotNo] = map[string]int64{}
		}
		s.issued[l.LotNo][encounterRef] += picks[i].QtyBase
	}
	return picks, nil
}

// Recall blocks a lot from further issue and traces what was already issued from it.
func (s *Stock) Recall(lotNo string) (RecallNotice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.lots {
		l := &s.lots[i]
		if l.LotNo != lotNo {
			continue
		}
		l.Status = LotRecalled
		n := RecallNotice{LotNo: l.LotNo, DrugCode: l.DrugCode, QuarantinedQtyBase: l.QtyBase, Issued: []RecallIssue{}}
		for ref, qty := range s.issued[lotNo] {
			n.Issued = append(n.Issued, RecallIssue{EncounterRef: ref, QtyBase: qty})
			n.IssuedQtyBase += qty
		}
		slices.SortFunc(n.Issued, func(a, b RecallIssue) int { return cmp.Compare(a.EncounterRef, b.EncounterRef) })
		return n, nil
	}
	return RecallNotice{}, ErrUnknownLot
}

// ExpiryAlerts lists stocked lots that are expired or expire within withinDays of asOf.
func (s *Stock) ExpiryAlerts(asOf string, withinDays int) ([]ExpiryAlert, error) {
	if withinDays < 0 {
		return nil, ErrExpiryWindow
	}
	today, err := parseISODate(asOf)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	alerts := []ExpiryAlert{}
	for _, l := range s.lots {
		expiry, _ := parseISODate(l.Expiry) // validated by NewStock
		// Both are UTC midnights, so whole days divide exactly; a Duration would saturate on far dates.
		days := (expiry.Unix() - today.Unix()) / 86400
		if l.QtyBase == 0 || days > int64(withinDays) {
			continue
		}
		alerts = append(alerts, ExpiryAlert{
			LotNo: l.LotNo, DrugCode: l.DrugCode, Location: l.Location, Expiry: l.Expiry,
			DaysLeft: int(days), QtyBase: l.QtyBase, Expired: days < 0, Status: l.Status,
		})
	}
	slices.SortFunc(alerts, func(a, b ExpiryAlert) int {
		return cmp.Or(cmp.Compare(a.Expiry, b.Expiry), cmp.Compare(a.LotNo, b.LotNo))
	})
	return alerts, nil
}

// Lots returns a copy of every lot, sorted by drug code, expiry and lot number.
func (s *Stock) Lots() []Lot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.lots)
}

// TempReading is one storage temperature sample.
type TempReading struct {
	Location string    `json:"location"`
	At       time.Time `json:"at"`
	MilliC   int64     `json:"milli_c"` // thousandths of a degree Celsius
}

// ColdChainAlert is one run of out-of-range readings at a location.
type ColdChainAlert struct {
	Location        string    `json:"location"`
	StartedAt       time.Time `json:"started_at"`
	EndedAt         time.Time `json:"ended_at"` // first in-range reading after the excursion; for an open excursion, the last out-of-range reading
	DurationSeconds int64     `json:"duration_seconds"`
	MinMilliC       int64     `json:"min_milli_c"`
	MaxMilliC       int64     `json:"max_milli_c"`
	Readings        int       `json:"readings"` // out-of-range readings in the excursion
	Open            bool      `json:"open"`     // still out of range at the last reading
}

// ColdChainAlerts flags temperature excursions for pharmacist review; it never judges whether stock is still usable.
func ColdChainAlerts(readings []TempReading) []ColdChainAlert {
	sorted := slices.Clone(readings)
	slices.SortStableFunc(sorted, func(a, b TempReading) int {
		return cmp.Or(cmp.Compare(a.Location, b.Location), a.At.Compare(b.At))
	})
	alerts := []ColdChainAlert{}
	open := -1 // index of the excursion still running at the current location
	for _, r := range sorted {
		if open >= 0 && alerts[open].Location != r.Location {
			open = -1
		}
		out := r.MilliC < ColdChainMinMilliC || r.MilliC > ColdChainMaxMilliC
		switch {
		case out && open < 0:
			alerts = append(alerts, ColdChainAlert{
				Location: r.Location, StartedAt: r.At, EndedAt: r.At,
				MinMilliC: r.MilliC, MaxMilliC: r.MilliC, Readings: 1, Open: true,
			})
			open = len(alerts) - 1
		case out:
			a := &alerts[open]
			a.EndedAt = r.At
			a.MinMilliC, a.MaxMilliC = min(a.MinMilliC, r.MilliC), max(a.MaxMilliC, r.MilliC)
			a.Readings++
		case open >= 0:
			alerts[open].EndedAt, alerts[open].Open = r.At, false
			open = -1
		}
	}
	for i := range alerts {
		alerts[i].DurationSeconds = int64(alerts[i].EndedAt.Sub(alerts[i].StartedAt) / time.Second)
	}
	return alerts
}

// UnitConversion maps a purchase pack to dispensing base units and its cost.
type UnitConversion struct {
	DrugCode       string `json:"drug_code"`
	PackUnit       string `json:"pack_unit"` // e.g. "BOX"
	BaseUnit       string `json:"base_unit"` // e.g. "TAB"
	BasePerPack    int64  `json:"base_per_pack"`
	PackCostSatang int64  `json:"pack_cost_satang"`
}

// Validate checks the drug code, both units, the pack size and the pack cost.
func (u UnitConversion) Validate() error {
	if !ValidDrugCode(u.DrugCode) {
		return ErrDrugCode
	}
	if u.PackUnit == "" || u.BaseUnit == "" || u.BasePerPack <= 0 {
		return ErrUnitConversion
	}
	return checkAmount(u.PackCostSatang)
}

// ToBase converts whole packs to base units.
func (u UnitConversion) ToBase(packs int64) (int64, error) {
	if err := u.Validate(); err != nil {
		return 0, err
	}
	if packs < 0 {
		return 0, ErrStockQuantity
	}
	// Dividing the bound keeps the range check itself from overflowing.
	if packs > MaxSatang/u.BasePerPack {
		return 0, ErrAmountRange
	}
	return packs * u.BasePerPack, nil
}

// ToPacks splits base units into whole packs and loose base units.
func (u UnitConversion) ToPacks(base int64) (packs, remainder int64, err error) {
	if err := u.Validate(); err != nil {
		return 0, 0, err
	}
	if base < 0 {
		return 0, 0, ErrStockQuantity
	}
	return base / u.BasePerPack, base % u.BasePerPack, nil
}

// CostOfBase prices base units from the pack cost in one rounding, so per-unit rounding never accumulates.
func (u UnitConversion) CostOfBase(base int64) (int64, error) {
	if err := u.Validate(); err != nil {
		return 0, err
	}
	if base < 0 {
		return 0, ErrStockQuantity
	}
	cost, err := mulDivHalfUp(u.PackCostSatang, base, u.BasePerPack)
	if err == nil {
		err = checkAmount(cost)
	}
	if err != nil {
		return 0, err
	}
	return cost, nil
}
