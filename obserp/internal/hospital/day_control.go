package hospital

import "errors"

// DayControl comes from an independent HIS close, excluding transport replays.
// Include every supported payer, even when its net after credits and voids is zero.
type DayControl struct {
	HospitalID   string        `json:"hospital_id"`
	BusinessDate string        `json:"business_date"`
	Messages     int           `json:"messages"`
	ByPayer      []PayerAmount `json:"by_payer"`
}

type PayerDifference struct {
	PayerType      PayerType `json:"payer_type"`
	ExpectedSatang int64     `json:"expected_satang"`
	HISSatang      int64     `json:"his_satang"`
	GLSatang       int64     `json:"gl_satang"`
}

type DayComparison struct {
	Matched           bool              `json:"matched"`
	MessagesExpected  int               `json:"messages_expected"`
	MessagesPosted    int               `json:"messages_posted"`
	MessagesRejected  int               `json:"messages_rejected"`
	DuplicatesIgnored int               `json:"duplicates_ignored"`
	Differences       []PayerDifference `json:"differences"`
}

// Even offsetting payer balances must fit the bridge's absolute volume limit.
type dayTotal struct{ net, volume int64 }

func (t *dayTotal) add(amount int64) bool {
	if amount < -MaxSatang || amount > MaxSatang {
		return false
	}
	t.net += amount
	if amount < 0 {
		amount = -amount
	}
	t.volume += amount
	return t.volume <= MaxSatang
}

func (c DayControl) Validate() error {
	_, err := c.expectedByPayer()
	return err
}

func (c DayControl) expectedByPayer() (map[PayerType]int64, error) {
	date, err := parseISODate(c.BusinessDate)
	if err != nil || date.Year() == 0 || !refPattern.MatchString(c.HospitalID) || c.HospitalID == EntityGroup {
		return nil, errors.New("hospital: invalid day control site or date")
	}
	if c.Messages < 1 || c.Messages > maxLedgerMessages {
		return nil, errors.New("hospital: invalid day control message count")
	}
	expected := map[PayerType]int64{}
	var total dayTotal
	for _, p := range c.ByPayer {
		_, seen := expected[p.PayerType]
		if arAccount[p.PayerType] == "" || seen {
			return nil, errors.New("hospital: unknown or repeated day control payer")
		}
		if !total.add(p.AmountSatang) {
			return nil, ErrAmountRange
		}
		expected[p.PayerType] = p.AmountSatang
	}
	if len(expected) != len(PayerTypes) {
		return nil, errors.New("hospital: include every day control payer, including zero balances")
	}
	if total.volume == 0 {
		return nil, errors.New("hospital: missing day control payer balances")
	}
	return expected, nil
}

// CompareDay rejects invalid evidence. Valid discrepancies and rejected messages
// require review even when the ledger's internal HIS and GL totals agree.
func CompareDay(control DayControl, ledger TieOutReport) (DayComparison, error) {
	expected, err := control.expectedByPayer()
	if err != nil {
		return DayComparison{}, err
	}
	if control.HospitalID != ledger.HospitalID || control.BusinessDate != ledger.BusinessDate {
		return DayComparison{}, errors.New("hospital: site or business date differs from day control")
	}
	if ledger.MessagesPosted < 1 || ledger.MessagesPosted > maxLedgerMessages ||
		ledger.MessagesRejected < 0 || ledger.DuplicatesIgnored < 0 ||
		int64(ledger.MessagesRejected) > MaxSatang || int64(ledger.DuplicatesIgnored) > MaxSatang {
		return DayComparison{}, errors.New("hospital: invalid ledger counts")
	}
	actual := map[PayerType]PayerTieOut{}
	var his, gl dayTotal
	tied := true
	for _, p := range ledger.ByPayer {
		_, seen := actual[p.PayerType]
		if arAccount[p.PayerType] == "" || seen {
			return DayComparison{}, errors.New("hospital: unknown or repeated ledger payer")
		}
		if !his.add(p.HISSatang) || !gl.add(p.GLSatang) {
			return DayComparison{}, ErrAmountRange
		}
		if diff, err := addSatang(p.HISSatang, -p.GLSatang); err != nil || diff != p.DiffSatang {
			return DayComparison{}, errors.New("hospital: invalid ledger payer difference")
		}
		tied = tied && p.HISSatang == p.GLSatang
		actual[p.PayerType] = p
	}
	diff, err := addSatang(his.net, -gl.net)
	if err != nil || (his.volume == 0 && gl.volume == 0) || his.net != ledger.HISNetSatang ||
		gl.net != ledger.ERPGLSatang || diff != ledger.DiffSatang || tied != ledger.Tied {
		return DayComparison{}, errors.New("hospital: missing or inconsistent ledger totals")
	}

	result := DayComparison{
		MessagesExpected: control.Messages, MessagesPosted: ledger.MessagesPosted,
		MessagesRejected: ledger.MessagesRejected, DuplicatesIgnored: ledger.DuplicatesIgnored,
		Differences: []PayerDifference{},
	}
	for _, payer := range PayerTypes {
		want, row := expected[payer], actual[payer]
		if want != row.HISSatang || want != row.GLSatang {
			result.Differences = append(result.Differences, PayerDifference{payer, want, row.HISSatang, row.GLSatang})
		}
	}
	result.Matched = control.Messages == ledger.MessagesPosted && ledger.MessagesRejected == 0 && len(result.Differences) == 0
	return result, nil
}
