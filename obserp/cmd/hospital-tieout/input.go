package main

import (
	"encoding/csv"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/hospital"
)

const controlHeader = "hospital_id,business_date,messages,payer_type,amount_satang"

func readControl(r io.Reader) (hospital.DayControl, error) {
	const maxBytes = 4096
	var empty hospital.DayControl
	raw, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil || len(raw) > maxBytes {
		return empty, errors.New("cannot read HIS control or file exceeds 4096 bytes")
	}
	data := strings.ReplaceAll(string(raw), "\r\n", "\n")
	body, ok := strings.CutPrefix(data, controlHeader+"\n")
	if !ok {
		return empty, errors.New("invalid HIS control header")
	}

	reader := csv.NewReader(strings.NewReader(body))
	reader.FieldsPerRecord = 5
	rows, err := reader.ReadAll()
	// encoding/csv skips blank lines. Require one physical line per payer.
	lines := 1 + strings.Count(strings.TrimSuffix(body, "\n"), "\n")
	if err != nil || len(rows) == 0 || strings.Contains(body, "\r") || len(rows) != lines {
		return empty, errors.New("invalid HIS control CSV")
	}
	var control hospital.DayControl
	for i, row := range rows {
		messages, err := strconv.ParseUint(row[2], 10, 31)
		if err != nil {
			return empty, errors.New("invalid HIS message count")
		}
		if i == 0 {
			control = hospital.DayControl{HospitalID: row[0], BusinessDate: row[1], Messages: int(messages)}
		} else if row[0] != control.HospitalID || row[1] != control.BusinessDate || int(messages) != control.Messages {
			return empty, errors.New("inconsistent HIS control site, date or message count")
		}
		amount, err := strconv.ParseInt(row[4], 10, 64)
		if err != nil {
			return empty, errors.New("invalid HIS control satang")
		}
		control.ByPayer = append(control.ByPayer, hospital.PayerAmount{
			PayerType: hospital.PayerType(row[3]), AmountSatang: amount,
		})
	}
	if err := control.Validate(); err != nil {
		return empty, err
	}
	return control, nil
}
