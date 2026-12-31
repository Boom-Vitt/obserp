package hospital

import (
	"errors"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var (
	rxDrugA = strings.Repeat("1", 24)
	rxDrugB = strings.Repeat("2", 24)
)

func newTestStock(t *testing.T, lots ...Lot) *Stock {
	t.Helper()
	s, err := NewStock(lots)
	if err != nil {
		t.Fatalf("NewStock: %v", err)
	}
	return s
}

func TestHospitalValidDrugCode(t *testing.T) {
	cases := []struct {
		name string
		code string
		want bool
	}{
		{"24 digits", strings.Repeat("7", 24), true},
		{"23 digits", strings.Repeat("7", 23), false},
		{"25 digits", strings.Repeat("7", 25), false},
		{"empty", "", false},
		{"letter", strings.Repeat("7", 23) + "x", false},
		{"sign", "-" + strings.Repeat("7", 23), false},
		{"space", strings.Repeat("7", 23) + " ", false},
		{"24 bytes of Thai digits", strings.Repeat("๑", 8), false},
		{"24 Thai digits", strings.Repeat("๑", 24), false},
	}
	for _, c := range cases {
		if got := ValidDrugCode(c.code); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestHospitalNewStockValidation(t *testing.T) {
	good := Lot{LotNo: "L1", DrugCode: rxDrugA, Expiry: "2027-01-31", QtyBase: 5}
	cases := []struct {
		name string
		lots []Lot
		want error
	}{
		{"empty lot number", []Lot{{DrugCode: rxDrugA, Expiry: "2027-01-31"}}, ErrLotInvalid},
		{"duplicate lot number", []Lot{good, good}, ErrLotInvalid},
		{"unknown status", []Lot{{LotNo: "L1", DrugCode: rxDrugA, Expiry: "2027-01-31", Status: "EXPIRED"}}, ErrLotInvalid},
		{"short drug code", []Lot{{LotNo: "L1", DrugCode: "123", Expiry: "2027-01-31"}}, ErrDrugCode},
		{"negative quantity", []Lot{{LotNo: "L1", DrugCode: rxDrugA, Expiry: "2027-01-31", QtyBase: -1}}, ErrStockQuantity},
		{"impossible date", []Lot{{LotNo: "L1", DrugCode: rxDrugA, Expiry: "2027-02-30"}}, ErrBadISODate},
		{"unpadded date", []Lot{{LotNo: "L1", DrugCode: rxDrugA, Expiry: "2027-1-31"}}, ErrBadISODate},
		{"empty date", []Lot{{LotNo: "L1", DrugCode: rxDrugA}}, ErrBadISODate},
		{"qty past safe range", []Lot{{LotNo: "L1", DrugCode: rxDrugA, Expiry: "2027-01-31", QtyBase: MaxSatang + 1}}, ErrStockQuantity},
		{"drug lots sum past safe range", []Lot{
			{LotNo: "L1", DrugCode: rxDrugA, Expiry: "2027-01-31", QtyBase: MaxSatang},
			{LotNo: "L2", DrugCode: rxDrugA, Expiry: "2027-02-28", QtyBase: 1},
		}, ErrStockQuantity},
	}
	for _, c := range cases {
		if s, err := NewStock(c.lots); !errors.Is(err, c.want) || s != nil {
			t.Errorf("%s: got stock %v, err %v; want %v", c.name, s != nil, err, c.want)
		}
	}
	if _, err := NewStock([]Lot{{LotNo: "L1", DrugCode: rxDrugA, Expiry: "2027-02-30"}}); err == nil || strings.Contains(err.Error(), "2027") {
		t.Errorf("error echoes the input: %v", err)
	}

	in := []Lot{good}
	s := newTestStock(t, in...)
	in[0].QtyBase = 999
	s.Lots()[0].QtyBase = 999
	want := []Lot{{LotNo: "L1", DrugCode: rxDrugA, Expiry: "2027-01-31", QtyBase: 5, Status: LotAvailable}}
	if got := s.Lots(); !reflect.DeepEqual(got, want) {
		t.Errorf("stock shares memory with its caller or lost the default status: %+v", got)
	}
}

func TestHospitalStockIssueFEFO(t *testing.T) {
	s := newTestStock(t,
		Lot{LotNo: "L-B", DrugCode: rxDrugA, Expiry: "2027-03-31", QtyBase: 10},
		Lot{LotNo: "L-A", DrugCode: rxDrugA, Expiry: "2027-03-31", QtyBase: 10},
		Lot{LotNo: "L-C", DrugCode: rxDrugA, Expiry: "2027-01-31", QtyBase: 5},
		Lot{LotNo: "D-1", DrugCode: rxDrugB, Expiry: "2026-12-31", QtyBase: 100},
	)
	picks, err := s.Issue(rxDrugA, 18, "ENC-1", "2026-12-02")
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	// Earliest expiry first, then lot number breaks the 2027-03-31 tie.
	wantPicks := []Pick{{"L-C", "2027-01-31", 5}, {"L-A", "2027-03-31", 10}, {"L-B", "2027-03-31", 3}}
	if !reflect.DeepEqual(picks, wantPicks) {
		t.Errorf("picks = %+v, want %+v", picks, wantPicks)
	}
	wantLots := []Lot{
		{LotNo: "L-C", DrugCode: rxDrugA, Expiry: "2027-01-31", QtyBase: 0, Status: LotAvailable},
		{LotNo: "L-A", DrugCode: rxDrugA, Expiry: "2027-03-31", QtyBase: 0, Status: LotAvailable},
		{LotNo: "L-B", DrugCode: rxDrugA, Expiry: "2027-03-31", QtyBase: 7, Status: LotAvailable},
		{LotNo: "D-1", DrugCode: rxDrugB, Expiry: "2026-12-31", QtyBase: 100, Status: LotAvailable},
	}
	if got := s.Lots(); !reflect.DeepEqual(got, wantLots) {
		t.Errorf("lots = %+v, want %+v", got, wantLots)
	}
	picks, err = s.Issue(rxDrugA, 7, "ENC-2", "2026-12-02")
	if want := []Pick{{"L-B", "2027-03-31", 7}}; err != nil || !reflect.DeepEqual(picks, want) {
		t.Errorf("second issue = %+v, %v; want %+v", picks, err, want)
	}
}

func TestHospitalStockNeverIssuesExpiredOrRecalled(t *testing.T) {
	s := newTestStock(t,
		Lot{LotNo: "EXPIRED", DrugCode: rxDrugA, Expiry: "2026-12-01", QtyBase: 50},
		Lot{LotNo: "LAST-DAY", DrugCode: rxDrugA, Expiry: "2026-12-02", QtyBase: 4},
		Lot{LotNo: "RECALLED", DrugCode: rxDrugA, Expiry: "2026-12-15", QtyBase: 50, Status: LotRecalled},
		Lot{LotNo: "GOOD", DrugCode: rxDrugA, Expiry: "2027-06-30", QtyBase: 6},
	)
	picks, err := s.Issue(rxDrugA, 10, "ENC-1", "2026-12-02")
	want := []Pick{{"LAST-DAY", "2026-12-02", 4}, {"GOOD", "2027-06-30", 6}}
	if err != nil || !reflect.DeepEqual(picks, want) {
		t.Fatalf("picks = %+v, %v; want %+v", picks, err, want)
	}
	// 100 units remain on hand, none of them usable.
	if _, err := s.Issue(rxDrugA, 1, "ENC-2", "2026-12-02"); !errors.Is(err, ErrInsufficientStock) {
		t.Errorf("issue from expired and recalled stock: err = %v", err)
	}
	for _, l := range s.Lots() {
		if (l.LotNo == "EXPIRED" || l.LotNo == "RECALLED") && l.QtyBase != 50 {
			t.Errorf("lot %s was touched: qty %d", l.LotNo, l.QtyBase)
		}
	}
}

func TestHospitalStockIssueRejectsBadInput(t *testing.T) {
	s := newTestStock(t, Lot{LotNo: "L1", DrugCode: rxDrugA, Expiry: "2027-01-31", QtyBase: 5})
	cases := []struct {
		name      string
		drug      string
		qty       int64
		encounter string
		date      string
		want      error
	}{
		{"zero quantity", rxDrugA, 0, "ENC-1", "2026-12-02", ErrStockQuantity},
		{"negative quantity", rxDrugA, -1, "ENC-1", "2026-12-02", ErrStockQuantity},
		{"no encounter ref", rxDrugA, 1, "", "2026-12-02", ErrStockEncounterRef},
		{"bad date", rxDrugA, 1, "ENC-1", "02/12/2026", ErrBadISODate},
		{"drug not stocked", rxDrugB, 1, "ENC-1", "2026-12-02", ErrInsufficientStock},
		{"qty past safe range", rxDrugA, MaxSatang + 1, "ENC-1", "2026-12-02", ErrStockQuantity},
	}
	for _, c := range cases {
		if picks, err := s.Issue(c.drug, c.qty, c.encounter, c.date); !errors.Is(err, c.want) || picks != nil {
			t.Errorf("%s: got %+v, %v; want %v", c.name, picks, err, c.want)
		}
	}
}

func TestHospitalStockInsufficientLeavesStateUnchanged(t *testing.T) {
	s := newTestStock(t,
		Lot{LotNo: "L1", DrugCode: rxDrugA, Expiry: "2027-01-31", QtyBase: 5},
		Lot{LotNo: "L2", DrugCode: rxDrugA, Expiry: "2027-02-28", QtyBase: 10},
	)
	before := s.Lots()
	if picks, err := s.Issue(rxDrugA, 16, "ENC-1", "2026-12-02"); !errors.Is(err, ErrInsufficientStock) || picks != nil {
		t.Fatalf("got %+v, %v; want ErrInsufficientStock", picks, err)
	}
	if got := s.Lots(); !reflect.DeepEqual(got, before) {
		t.Errorf("lots changed: %+v, want %+v", got, before)
	}
	for _, lot := range []string{"L1", "L2"} {
		if n, err := s.Recall(lot); err != nil || n.IssuedQtyBase != 0 || len(n.Issued) != 0 {
			t.Errorf("failed issue left a trace on %s: %+v, %v", lot, n, err)
		}
	}
}

func TestHospitalStockRecallTrace(t *testing.T) {
	s := newTestStock(t,
		Lot{LotNo: "L1", DrugCode: rxDrugA, Expiry: "2027-01-31", QtyBase: 20},
		Lot{LotNo: "L2", DrugCode: rxDrugA, Expiry: "2027-02-28", QtyBase: 20},
	)
	for _, issue := range []struct {
		encounter string
		qty       int64
	}{{"ENC-B", 5}, {"ENC-A", 3}, {"ENC-B", 4}} {
		if _, err := s.Issue(rxDrugA, issue.qty, issue.encounter, "2026-12-02"); err != nil {
			t.Fatalf("Issue: %v", err)
		}
	}
	want := RecallNotice{
		LotNo: "L1", DrugCode: rxDrugA, QuarantinedQtyBase: 8, IssuedQtyBase: 12,
		Issued: []RecallIssue{{"ENC-A", 3}, {"ENC-B", 9}},
	}
	got, err := s.Recall("L1")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("recall = %+v, %v; want %+v", got, err, want)
	}

	// The recalled lot still holds 8 units, yet the next issue must come from L2.
	picks, err := s.Issue(rxDrugA, 2, "ENC-C", "2026-12-02")
	if wantPicks := []Pick{{"L2", "2027-02-28", 2}}; err != nil || !reflect.DeepEqual(picks, wantPicks) {
		t.Errorf("issue after recall = %+v, %v; want %+v", picks, err, wantPicks)
	}
	if again, err := s.Recall("L1"); err != nil || !reflect.DeepEqual(again, want) {
		t.Errorf("second recall = %+v, %v; want %+v", again, err, want)
	}
	if l := s.Lots()[0]; l.LotNo != "L1" || l.Status != LotRecalled || l.QtyBase != 8 {
		t.Errorf("recalled lot = %+v", l)
	}

	wantL2 := RecallNotice{
		LotNo: "L2", DrugCode: rxDrugA, QuarantinedQtyBase: 18, IssuedQtyBase: 2,
		Issued: []RecallIssue{{"ENC-C", 2}},
	}
	if got, err := s.Recall("L2"); err != nil || !reflect.DeepEqual(got, wantL2) {
		t.Errorf("recall L2 = %+v, %v; want %+v", got, err, wantL2)
	}
	if n, err := s.Recall("NO-SUCH-LOT"); !errors.Is(err, ErrUnknownLot) || !reflect.DeepEqual(n, RecallNotice{}) {
		t.Errorf("unknown lot = %+v, %v", n, err)
	}
}

func TestHospitalStockExpiryAlerts(t *testing.T) {
	s := newTestStock(t,
		Lot{LotNo: "PAST-WINDOW", DrugCode: rxDrugA, Location: "MAIN", Expiry: "2027-01-02", QtyBase: 1},
		Lot{LotNo: "B-EDGE", DrugCode: rxDrugA, Location: "MAIN", Expiry: "2027-01-01", QtyBase: 2},
		Lot{LotNo: "A-EDGE", DrugCode: rxDrugB, Location: "WARD-3", Expiry: "2027-01-01", QtyBase: 3},
		Lot{LotNo: "RECALLED", DrugCode: rxDrugA, Location: "MAIN", Expiry: "2026-12-10", QtyBase: 4, Status: LotRecalled},
		Lot{LotNo: "EMPTY", DrugCode: rxDrugA, Location: "MAIN", Expiry: "2026-12-05", QtyBase: 0},
		Lot{LotNo: "TODAY", DrugCode: rxDrugA, Location: "MAIN", Expiry: "2026-12-02", QtyBase: 5},
		Lot{LotNo: "YESTERDAY", DrugCode: rxDrugB, Location: "MAIN", Expiry: "2026-12-01", QtyBase: 6},
	)
	// 2026-12-02 plus 30 days is 2027-01-01.
	want := []ExpiryAlert{
		{LotNo: "YESTERDAY", DrugCode: rxDrugB, Location: "MAIN", Expiry: "2026-12-01", DaysLeft: -1, QtyBase: 6, Expired: true, Status: LotAvailable},
		{LotNo: "TODAY", DrugCode: rxDrugA, Location: "MAIN", Expiry: "2026-12-02", DaysLeft: 0, QtyBase: 5, Status: LotAvailable},
		{LotNo: "RECALLED", DrugCode: rxDrugA, Location: "MAIN", Expiry: "2026-12-10", DaysLeft: 8, QtyBase: 4, Status: LotRecalled},
		{LotNo: "A-EDGE", DrugCode: rxDrugB, Location: "WARD-3", Expiry: "2027-01-01", DaysLeft: 30, QtyBase: 3, Status: LotAvailable},
		{LotNo: "B-EDGE", DrugCode: rxDrugA, Location: "MAIN", Expiry: "2027-01-01", DaysLeft: 30, QtyBase: 2, Status: LotAvailable},
	}
	got, err := s.ExpiryAlerts("2026-12-02", 30)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("30 days = %+v, %v; want %+v", got, err, want)
	}

	past := ExpiryAlert{LotNo: "PAST-WINDOW", DrugCode: rxDrugA, Location: "MAIN", Expiry: "2027-01-02", DaysLeft: 31, QtyBase: 1, Status: LotAvailable}
	if got, err := s.ExpiryAlerts("2026-12-02", 31); err != nil || !reflect.DeepEqual(got, append(slices.Clone(want), past)) {
		t.Errorf("31 days = %+v, %v", got, err)
	}
	if got, err := s.ExpiryAlerts("2026-12-02", 0); err != nil || !reflect.DeepEqual(got, want[:2]) {
		t.Errorf("0 days = %+v, %v; want %+v", got, err, want[:2])
	}
	if got, err := s.ExpiryAlerts("2026-12-02", -1); !errors.Is(err, ErrExpiryWindow) || got != nil {
		t.Errorf("negative window = %+v, %v", got, err)
	}
	if got, err := s.ExpiryAlerts("2026-12-2", 30); !errors.Is(err, ErrBadISODate) || got != nil {
		t.Errorf("bad date = %+v, %v", got, err)
	}
}

func TestHospitalStockConcurrentIssue(t *testing.T) {
	s := newTestStock(t,
		Lot{LotNo: "L1", DrugCode: rxDrugA, Expiry: "2027-01-31", QtyBase: 100},
		Lot{LotNo: "L2", DrugCode: rxDrugA, Expiry: "2027-02-28", QtyBase: 100},
		Lot{LotNo: "L3", DrugCode: rxDrugA, Expiry: "2027-03-31", QtyBase: 100},
	)
	var issued, refused atomic.Int64
	var wg sync.WaitGroup
	for i := range 64 {
		wg.Go(func() {
			picks, err := s.Issue(rxDrugA, 7, "ENC-"+strconv.Itoa(i%8), "2026-12-02")
			if err != nil {
				if !errors.Is(err, ErrInsufficientStock) {
					t.Errorf("Issue: %v", err)
				}
				refused.Add(1)
			}
			for _, p := range picks {
				issued.Add(p.QtyBase)
			}
			s.Lots()
			if _, err := s.ExpiryAlerts("2026-12-02", 365); err != nil {
				t.Errorf("ExpiryAlerts: %v", err)
			}
		})
	}
	wg.Wait()

	// 300 units serve exactly 42 issues of 7; the other 22 must be refused whole.
	if issued.Load() != 294 || refused.Load() != 22 {
		t.Errorf("issued %d units, refused %d issues; want 294 and 22", issued.Load(), refused.Load())
	}
	var onHand, traced int64
	for _, lot := range []string{"L1", "L2", "L3"} {
		n, err := s.Recall(lot)
		if err != nil {
			t.Fatalf("Recall: %v", err)
		}
		onHand += n.QuarantinedQtyBase
		traced += n.IssuedQtyBase
	}
	if onHand != 6 || traced != 294 {
		t.Errorf("on hand %d, traced %d; want 6 and 294", onHand, traced)
	}
}

func TestHospitalColdChainAlerts(t *testing.T) {
	at := func(minute int) time.Time { return time.Date(2026, 12, 2, 8, minute, 0, 0, time.UTC) }
	// Two fridges interleaved and out of time order.
	readings := []TempReading{
		{"FRIDGE-B", at(15), 8001},
		{"FRIDGE-A", at(0), 2000},
		{"FRIDGE-A", at(50), 8500},
		{"FRIDGE-B", at(5), 5000},
		{"FRIDGE-A", at(10), 1999},
		{"FRIDGE-B", at(35), -500},
		{"FRIDGE-A", at(20), 8001},
		{"FRIDGE-B", at(25), 5000},
		{"FRIDGE-A", at(30), 8000},
		{"FRIDGE-A", at(40), 9000},
	}
	before := slices.Clone(readings)
	want := []ColdChainAlert{
		{Location: "FRIDGE-A", StartedAt: at(10), EndedAt: at(30), DurationSeconds: 1200, MinMilliC: 1999, MaxMilliC: 8001, Readings: 2},
		{Location: "FRIDGE-A", StartedAt: at(40), EndedAt: at(50), DurationSeconds: 600, MinMilliC: 8500, MaxMilliC: 9000, Readings: 2, Open: true},
		{Location: "FRIDGE-B", StartedAt: at(15), EndedAt: at(25), DurationSeconds: 600, MinMilliC: 8001, MaxMilliC: 8001, Readings: 1},
		{Location: "FRIDGE-B", StartedAt: at(35), EndedAt: at(35), DurationSeconds: 0, MinMilliC: -500, MaxMilliC: -500, Readings: 1, Open: true},
	}
	if got := ColdChainAlerts(readings); !reflect.DeepEqual(got, want) {
		t.Errorf("alerts = %+v\nwant     %+v", got, want)
	}
	if !reflect.DeepEqual(readings, before) {
		t.Error("ColdChainAlerts reordered the caller's readings")
	}

	for milliC, wantAlerts := range map[int64]int{1999: 1, 2000: 0, 5000: 0, 8000: 0, 8001: 1} {
		if got := ColdChainAlerts([]TempReading{{"FRIDGE-A", at(0), milliC}}); len(got) != wantAlerts {
			t.Errorf("%d milli-C: %d alerts, want %d", milliC, len(got), wantAlerts)
		}
	}
	if got := ColdChainAlerts(nil); len(got) != 0 {
		t.Errorf("no readings: %+v", got)
	}
}

func TestHospitalUnitConversion(t *testing.T) {
	box := UnitConversion{DrugCode: rxDrugA, PackUnit: "BOX", BaseUnit: "TAB", BasePerPack: 30, PackCostSatang: 10000}
	if err := box.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if got, err := box.ToBase(3); err != nil || got != 90 {
		t.Errorf("ToBase(3) = %d, %v; want 90", got, err)
	}
	if got, err := box.ToBase(0); err != nil || got != 0 {
		t.Errorf("ToBase(0) = %d, %v; want 0", got, err)
	}
	for _, c := range []struct{ base, packs, rem int64 }{{0, 0, 0}, {29, 0, 29}, {90, 3, 0}, {95, 3, 5}} {
		if packs, rem, err := box.ToPacks(c.base); err != nil || packs != c.packs || rem != c.rem {
			t.Errorf("ToPacks(%d) = %d, %d, %v; want %d, %d", c.base, packs, rem, err, c.packs, c.rem)
		}
	}

	costs := []struct {
		packCost, base, want int64
	}{
		{10000, 0, 0},
		{10000, 1, 333},   // 333.33
		{10000, 7, 2333},  // 2333.33, not 7 x 333 = 2331
		{10000, 15, 5000}, // exact
		{10000, 20, 6667}, // 6666.67
		{10000, 30, 10000},
		{10000, 45, 15000},
		{15, 1, 1}, // 0.5 rounds up
		{14, 1, 0}, // 0.47 rounds down
		{45, 1, 2}, // 1.5 rounds up
	}
	for _, c := range costs {
		u := box
		u.PackCostSatang = c.packCost
		if got, err := u.CostOfBase(c.base); err != nil || got != c.want {
			t.Errorf("pack cost %d, %d units = %d, %v; want %d", c.packCost, c.base, got, err, c.want)
		}
	}

	for name, err := range map[string]error{
		"negative packs":          func() error { _, err := box.ToBase(-1); return err }(),
		"negative base":           func() error { _, _, err := box.ToPacks(-1); return err }(),
		"cost of a negative base": func() error { _, err := box.CostOfBase(-1); return err }(),
	} {
		if !errors.Is(err, ErrStockQuantity) {
			t.Errorf("%s: err = %v, want ErrStockQuantity", name, err)
		}
	}
}

func TestHospitalUnitConversionOverflow(t *testing.T) {
	box := UnitConversion{DrugCode: rxDrugA, PackUnit: "BOX", BaseUnit: "TAB", BasePerPack: 30, PackCostSatang: 10000}
	// MaxSatang is 9007199254740991, so 300239975158033 packs of 30 is the last that fits.
	if got, err := box.ToBase(300239975158033); err != nil || got != 9007199254740990 {
		t.Errorf("largest ToBase = %d, %v; want 9007199254740990", got, err)
	}
	for _, packs := range []int64{300239975158034, math.MaxInt64} {
		if got, err := box.ToBase(packs); !errors.Is(err, ErrAmountRange) || got != 0 {
			t.Errorf("ToBase(%d) = %d, %v; want ErrAmountRange", packs, got, err)
		}
	}

	dear := UnitConversion{DrugCode: rxDrugA, PackUnit: "VIAL", BaseUnit: "VIAL", BasePerPack: 1, PackCostSatang: MaxSatang}
	if got, err := dear.CostOfBase(1); err != nil || got != MaxSatang {
		t.Errorf("CostOfBase(1) = %d, %v; want MaxSatang", got, err)
	}
	for _, base := range []int64{2, math.MaxInt64} {
		if got, err := dear.CostOfBase(base); !errors.Is(err, ErrAmountRange) || got != 0 {
			t.Errorf("CostOfBase(%d) = %d, %v; want ErrAmountRange", base, got, err)
		}
	}
}

func TestHospitalUnitConversionValidate(t *testing.T) {
	good := UnitConversion{DrugCode: rxDrugA, PackUnit: "BOX", BaseUnit: "TAB", BasePerPack: 30, PackCostSatang: 10000}
	cases := []struct {
		name   string
		mutate func(*UnitConversion)
		want   error
	}{
		{"bad drug code", func(u *UnitConversion) { u.DrugCode = "ABC" }, ErrDrugCode},
		{"no pack unit", func(u *UnitConversion) { u.PackUnit = "" }, ErrUnitConversion},
		{"no base unit", func(u *UnitConversion) { u.BaseUnit = "" }, ErrUnitConversion},
		{"zero pack size", func(u *UnitConversion) { u.BasePerPack = 0 }, ErrUnitConversion},
		{"negative pack size", func(u *UnitConversion) { u.BasePerPack = -30 }, ErrUnitConversion},
		{"negative cost", func(u *UnitConversion) { u.PackCostSatang = -1 }, ErrAmountRange},
		{"cost past the safe range", func(u *UnitConversion) { u.PackCostSatang = MaxSatang + 1 }, ErrAmountRange},
	}
	for _, c := range cases {
		u := good
		c.mutate(&u)
		if err := u.Validate(); !errors.Is(err, c.want) {
			t.Errorf("%s: Validate = %v, want %v", c.name, err, c.want)
		}
		// An invalid conversion must fail every method instead of dividing by zero.
		if _, err := u.ToBase(1); !errors.Is(err, c.want) {
			t.Errorf("%s: ToBase = %v, want %v", c.name, err, c.want)
		}
		if _, _, err := u.ToPacks(1); !errors.Is(err, c.want) {
			t.Errorf("%s: ToPacks = %v, want %v", c.name, err, c.want)
		}
		if _, err := u.CostOfBase(1); !errors.Is(err, c.want) {
			t.Errorf("%s: CostOfBase = %v, want %v", c.name, err, c.want)
		}
	}
}
