package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/Boom-Vitt/obserp/internal/hospital"
)

const testHeader = "hospital_id,business_date,messages,payer_type,amount_satang\n"

func TestReadControl(t *testing.T) {
	csv := testHeader + "H1,2026-12-20,3,SELF_PAY,105\nH1,2026-12-20,3,\"SSO\",-7\n" + otherPayers
	want := hospital.DayControl{
		HospitalID: "H1", BusinessDate: "2026-12-20", Messages: 3,
		ByPayer: []hospital.PayerAmount{
			{PayerType: hospital.PayerSelfPay, AmountSatang: 105},
			{PayerType: hospital.PayerSSO, AmountSatang: -7},
			{PayerType: hospital.PayerInsurer}, {PayerType: hospital.PayerNHSO},
			{PayerType: hospital.PayerCSMBS}, {PayerType: hospital.PayerCorporate},
		},
	}
	for _, data := range []string{csv, strings.ReplaceAll(csv+"\n", "\n", "\r\n")} {
		got, err := readControl(strings.NewReader(data))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, %v, want %+v", got, err, want)
		}
	}
}

const otherPayers = "H1,2026-12-20,3,INSURER_GOP,0\nH1,2026-12-20,3,NHSO_UCEP,0\n" +
	"H1,2026-12-20,3,CSMBS,0\nH1,2026-12-20,3,CORPORATE,0"

func TestReadControlRejectsInvalidFile(t *testing.T) {
	const row = "H1,2026-12-20,3,SELF_PAY,105\n"
	const valid = testHeader + row + otherPayers + "\nH1,2026-12-20,3,SSO,0\n"
	for name, data := range map[string]string{
		"empty":            "",
		"header only":      testHeader,
		"zero row missing": testHeader + row + otherPayers,
		"wrong header":     strings.Replace(valid, "amount_satang", "amount", 1),
		"empty site":       testHeader + ",2026-12-20,3,SSO,1",
		"invalid date":     testHeader + "H1,2026-02-29,3,SSO,1",
		"signed count":     testHeader + "H1,2026-12-20,+3,SSO,1",
		"mixed sites":      valid + "H2,2026-12-20,3,SSO,1",
		"mixed dates":      valid + "H1,2026-12-21,3,SSO,1",
		"mixed counts":     valid + "H1,2026-12-20,4,SSO,1",
		"duplicate payer":  valid + row,
		"unknown payer":    valid + "H1,2026-12-20,3,PRIVATE,1",
		"extra field":      valid + "H1,2026-12-20,3,SSO,1,PRIVATE",
		"blank line":       valid + "\r\n",
		"bare CR":          strings.TrimSuffix(valid, "\n") + "\r",
		"broken quote":     valid + "H1,2026-12-20,3,\"SSO,1",
		"trailing data":    valid + "PRIVATE",
		"decimal":          valid + "H1,2026-12-20,3,SSO,1.01",
		"overflow":         valid + "H1,2026-12-20,3,SSO,9223372036854775808",
		"bad number":       valid + "H1,2026-12-20,3,SSO,PRIVATE",
		"oversize":         testHeader + "H1,2026-12-20,3,SSO," + strings.Repeat("0", 4096) + "1",
	} {
		t.Run(name, func(t *testing.T) {
			got, err := readControl(strings.NewReader(data))
			if err == nil || strings.Contains(err.Error(), "PRIVATE") || !reflect.DeepEqual(got, hospital.DayControl{}) {
				t.Fatalf("expected sanitized failure without partial control, got %+v, %v", got, err)
			}
		})
	}
	if _, err := readControl(iotest.ErrReader(errors.New("PRIVATE"))); err == nil || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("expected sanitized read error, got %v", err)
	}
}
