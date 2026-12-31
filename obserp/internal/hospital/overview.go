package hospital

import "time"

// bangkok is the business time zone; Thailand has no daylight saving.
var bangkok = time.FixedZone("ICT", 7*60*60)

// BusinessDate is the Thai calendar date of an instant.
func BusinessDate(t time.Time) string { return t.In(bangkok).Format(time.DateOnly) }

// Entity kinds and states.
const (
	EntityHospital   = "HOSPITAL"
	EntityLongstay   = "LONGSTAY"
	EntityGroup      = "GROUP"
	EntityLive       = "LIVE"
	EntityPreOpening = "PRE_OPENING"
)

const expiryAlertDays = 90

// Scope is the firewall this module stays inside, shown as a badge by the UI.
var Scope = []string{"NON_CLINICAL_BACK_OFFICE", "ZERO_PHI", "NON_SAMD", "ZERO_PAN"}

// Entity is one company of the hospital group.
type Entity struct {
	ID     string `json:"id"`
	NameEN string `json:"name_en,omitempty"`
	NameTH string `json:"name_th,omitempty"`
	Kind   string `json:"kind"`
	Status string `json:"status,omitempty"`
	Beds   int    `json:"beds,omitempty"`
	// Simulated marks projected figures of a site that is not open yet.
	Simulated bool `json:"simulated,omitempty"`
}

// WIPSummary is the latest month-end IPD accrual of an entity.
type WIPSummary struct {
	Period       string `json:"period"`
	Encounters   int    `json:"encounters"`
	TotalSatang  int64  `json:"total_satang"`
	AccrualDate  string `json:"accrual_date"`
	ReversalDate string `json:"reversal_date"`
}

// EntitySummary is the executive view of one entity, read from its GL.
type EntitySummary struct {
	Entity
	RevenueSatang        int64         `json:"revenue_satang"` // excluding VAT
	ExemptRevenueSatang  int64         `json:"exempt_revenue_satang"`
	VatableRevenueSatang int64         `json:"vatable_revenue_satang"`
	OutputVATSatang      int64         `json:"output_vat_satang"`
	ReceivableSatang     int64         `json:"receivable_satang"`
	PayerMix             []PayerAmount `json:"payer_mix"`
	TieOut               TieOutReport  `json:"tie_out"`
	IPDWIP               *WIPSummary   `json:"ipd_wip,omitempty"`
	// MixedVAT is per VAT registrant, so the consolidated summary has none.
	MixedVAT *VATResult `json:"mixed_vat,omitempty"`
}

// StockLevel is the on-hand quantity of one drug in both units, at cost.
type StockLevel struct {
	DrugCode    string `json:"drug_code"`
	Name        string `json:"name,omitempty"`
	PackUnit    string `json:"pack_unit"`
	BaseUnit    string `json:"base_unit"`
	BasePerPack int64  `json:"base_per_pack"`
	QtyBase     int64  `json:"qty_base"`
	Packs       int64  `json:"packs"`
	LooseBase   int64  `json:"loose_base"`
	ValueSatang *int64 `json:"value_satang,omitempty"` // absent for a caller without finance or purchases access
}

// PharmacySummary is the stock-control view: levels, expiry, recalls, cold chain.
type PharmacySummary struct {
	Lots            int              `json:"lots"`
	StockLevels     []StockLevel     `json:"stock_levels"`
	ExpiryAlerts    []ExpiryAlert    `json:"expiry_alerts"`
	Recalls         []RecallNotice   `json:"recalls"`
	ColdChainAlerts []ColdChainAlert `json:"cold_chain_alerts"`
	// RealStock marks stock read from the organisation's inventory, which stays real while the book is seeded.
	// Always sent, so a client can tell "seeded stock" (false) from an older server that does not say.
	RealStock bool `json:"real_stock"`
}

// Overview is the executive summary served by GET /api/v2/hospital/overview.
type Overview struct {
	AsOf            string           `json:"as_of"`
	Demo            bool             `json:"demo"`
	Persistence     string           `json:"persistence"`
	Scope           []string         `json:"scope"`
	Entities        []EntitySummary  `json:"entities"`
	Consolidated    EntitySummary    `json:"consolidated"`
	DoctorFees      *DFResult        `json:"doctor_fees,omitempty"`
	Pharmacy        PharmacySummary  `json:"pharmacy"`
	Longstay        *LongstayRun     `json:"longstay,omitempty"`
	WorkflowRecords []WorkflowRecord `json:"workflow_records"`
	// SampleHL7 is a ready-to-send DFT^P03 for the live import demonstration.
	SampleHL7 string `json:"sample_hl7,omitempty"`
}

// Book is one organisation's hospital back office: the HIS ledger plus the
// stock, contracts and packages the overview reports on.
type Book struct {
	Ledger *Ledger

	demo          bool
	entities      []Entity
	inputVAT      map[string]VATRequest // per entity: the period's input VAT
	doctors       *DFRequest
	stock         *Stock
	conversions   []UnitConversion
	drugNames     map[string]string
	readings      []TempReading
	longstay      []LongstayContract
	longstayUnits int
	sampleHL7     string
	workflows     workflowBook
}

// NewBook returns an empty book.
func NewBook() *Book { return &Book{Ledger: NewLedger(), workflows: newWorkflowBook()} }

// Overview builds the executive summary as of an instant.
func (b *Book) Overview(asOf time.Time) (Overview, error) {
	return b.ScopedOverview(asOf, nil, nil)
}

func (b *Book) ScopedOverview(asOf time.Time, allowed, vatAllowed SiteAccess) (Overview, error) {
	today := BusinessDate(asOf)
	ov := Overview{AsOf: today, Demo: b.demo, Persistence: "memory", Scope: Scope, Entities: []EntitySummary{}, SampleHL7: b.sampleHL7}
	ov.WorkflowRecords = b.workflowRecords()
	entities := b.entities
	if !b.demo {
		for _, id := range b.Ledger.Hospitals() {
			entities = append(entities, Entity{ID: id, Kind: EntityHospital, Status: EntityLive})
		}
	}

	group := EntitySummary{Entity: Entity{ID: EntityGroup, NameEN: "Group consolidated", NameTH: "งบรวมเครือ", Kind: EntityGroup}}
	group.TieOut = TieOutReport{HospitalID: EntityGroup, BusinessDate: today, Tied: true}
	mix := map[PayerType]int64{}
	tie := map[PayerType]*PayerTieOut{}
	for _, e := range entities {
		s, err := b.entitySummary(e, today)
		if err != nil {
			return Overview{}, err
		}
		if !b.Ledger.SiteReadable(e.ID, vatAllowed) {
			s.MixedVAT = nil
		}
		if !b.Ledger.SiteReadable(e.ID, allowed) {
			continue
		}
		ov.Entities = append(ov.Entities, s)

		group.RevenueSatang += s.RevenueSatang
		group.ExemptRevenueSatang += s.ExemptRevenueSatang
		group.VatableRevenueSatang += s.VatableRevenueSatang
		group.OutputVATSatang += s.OutputVATSatang
		group.ReceivableSatang += s.ReceivableSatang
		for _, p := range s.PayerMix {
			mix[p.PayerType] += p.AmountSatang
		}
		t := &group.TieOut
		t.HISNetSatang += s.TieOut.HISNetSatang
		t.ERPGLSatang += s.TieOut.ERPGLSatang
		t.DiffSatang += s.TieOut.DiffSatang
		t.MessagesPosted += s.TieOut.MessagesPosted
		t.DuplicatesIgnored += s.TieOut.DuplicatesIgnored
		t.MessagesRejected += s.TieOut.MessagesRejected
		t.Tied = t.Tied && s.TieOut.Tied
		for _, p := range s.TieOut.ByPayer {
			if tie[p.PayerType] == nil {
				tie[p.PayerType] = &PayerTieOut{PayerType: p.PayerType}
			}
			tie[p.PayerType].HISSatang += p.HISSatang
			tie[p.PayerType].GLSatang += p.GLSatang
			tie[p.PayerType].DiffSatang += p.DiffSatang
		}
		if w := s.IPDWIP; w != nil {
			if group.IPDWIP == nil {
				group.IPDWIP = &WIPSummary{Period: w.Period, AccrualDate: w.AccrualDate, ReversalDate: w.ReversalDate}
			}
			group.IPDWIP.Encounters += w.Encounters
			group.IPDWIP.TotalSatang += w.TotalSatang
		}
	}
	group.PayerMix, group.TieOut.ByPayer = []PayerAmount{}, []PayerTieOut{}
	for _, p := range PayerTypes {
		if mix[p] != 0 {
			group.PayerMix = append(group.PayerMix, PayerAmount{PayerType: p, AmountSatang: mix[p]})
		}
		if tie[p] != nil {
			group.TieOut.ByPayer = append(group.TieOut.ByPayer, *tie[p])
		}
	}
	ov.Consolidated = group

	if b.doctors != nil {
		fees, err := CalculateDF(*b.doctors)
		if err != nil {
			return Overview{}, err
		}
		ov.DoctorFees = &fees
	}
	var err error
	if ov.Pharmacy, err = b.pharmacySummary(today); err != nil {
		return Overview{}, err
	}
	if len(b.longstay) > 0 {
		run, err := BillLongstay(b.longstay, today[:7], b.longstayUnits)
		if err != nil {
			return Overview{}, err
		}
		ov.Longstay = &run
	}
	return ov, nil
}

// entitySummary reads one entity's position from its trial balance.
func (b *Book) entitySummary(e Entity, today string) (EntitySummary, error) {
	s := EntitySummary{Entity: e, PayerMix: []PayerAmount{}}
	balance := map[string]int64{}
	for _, row := range b.Ledger.TrialBalance(e.ID, today) {
		balance[row.Account] = row.BalanceSatang
	}
	for _, p := range PayerTypes {
		if v := balance[arAccount[p]]; v != 0 {
			s.PayerMix = append(s.PayerMix, PayerAmount{PayerType: p, AmountSatang: v})
			s.ReceivableSatang += v
		}
	}
	s.OutputVATSatang = -balance[AcctOutputVAT]

	// Revenue accounts carry credit balances; a class in net debit counts as zero.
	req := b.inputVAT[e.ID]
	req.Revenue = nil
	req.OutputVATSatang = max(s.OutputVATSatang, 0)
	for _, class := range append([]RevenueClass{RevMedical}, vatableClasses...) {
		if amount := -balance[revenueAccount[class]]; amount > 0 {
			req.Revenue = append(req.Revenue, VATRevenue{Class: class, AmountSatang: amount})
		}
	}
	if len(req.Revenue) == 0 {
		req = VATRequest{OutputVATSatang: max(s.OutputVATSatang, 0)}
	}
	vat, err := ApportionVAT(req)
	if err != nil {
		return EntitySummary{}, err
	}
	s.MixedVAT = &vat
	s.RevenueSatang, s.ExemptRevenueSatang, s.VatableRevenueSatang = vat.TotalRevenueSatang, vat.ExemptRevenueSatang, vat.VatableRevenueSatang

	day := b.Ledger.LatestDay(e.ID)
	if day == "" {
		day = today
	}
	s.TieOut = b.Ledger.TieOut(e.ID, day)
	if w, ok := b.Ledger.LatestWIP(e.ID); ok {
		s.IPDWIP = &WIPSummary{Period: w.Period, Encounters: w.Encounters, TotalSatang: w.TotalSatang, AccrualDate: w.Accrual.Date, ReversalDate: w.Reversal.Date}
	}
	return s, nil
}

func (b *Book) pharmacySummary(today string) (PharmacySummary, error) {
	ph := PharmacySummary{StockLevels: []StockLevel{}, ExpiryAlerts: []ExpiryAlert{}, Recalls: []RecallNotice{}, ColdChainAlerts: ColdChainAlerts(b.readings)}
	if b.stock == nil {
		return ph, nil
	}
	lots := b.stock.Lots()
	ph.Lots = len(lots)
	onHand := map[string]int64{}
	for _, lot := range lots {
		onHand[lot.DrugCode] += lot.QtyBase
		if lot.Status == LotRecalled {
			notice, err := b.stock.Recall(lot.LotNo) // recalling again only reads the notice
			if err != nil {
				return ph, err
			}
			ph.Recalls = append(ph.Recalls, notice)
		}
	}
	for _, u := range b.conversions {
		level := StockLevel{DrugCode: u.DrugCode, Name: b.drugNames[u.DrugCode], PackUnit: u.PackUnit, BaseUnit: u.BaseUnit, BasePerPack: u.BasePerPack, QtyBase: onHand[u.DrugCode]}
		var err error
		if level.Packs, level.LooseBase, err = u.ToPacks(level.QtyBase); err != nil {
			return ph, err
		}
		value, err := u.CostOfBase(level.QtyBase)
		if err != nil {
			return ph, err
		}
		level.ValueSatang = &value
		ph.StockLevels = append(ph.StockLevels, level)
	}
	var err error
	ph.ExpiryAlerts, err = b.stock.ExpiryAlerts(today, expiryAlertDays)
	return ph, err
}
