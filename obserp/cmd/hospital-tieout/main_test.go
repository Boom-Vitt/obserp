package main

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/hospital"
)

func TestDayClose(t *testing.T) {
	file, err := os.ReadFile("testdata/his.csv")
	if err != nil {
		t.Fatal(err)
	}
	control := string(file)
	// Obtain the ERP evidence from the actual bridge, independently from the control.
	l := hospital.NewLedger()
	ingest := func(ref string, pt hospital.PayerType, amount int64) hospital.TieOutReport {
		t.Helper()
		result, err := l.Ingest(hospital.Batch{
			HospitalID: "TEST", BusinessDate: "2026-12-21", MsgControlID: ref, SendingApp: "SANDBOX",
			Charges: []hospital.Charge{{TxnRef: ref, EncounterRef: "DEMO", CostCenter: "LAB",
				Payers: []hospital.PayerAmount{{PayerType: pt, AmountSatang: amount}}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return result.TieOut
	}
	ingest("A", hospital.PayerSelfPay, 10001)
	missing := ingest("A", hospital.PayerSelfPay, 10001)
	complete := ingest("B", hospital.PayerInsurer, 25002)
	for _, tc := range []struct {
		name   string
		ledger hospital.TieOutReport
		code   int
	}{{"missing despite internal balance", missing, 1}, {"corrected with one replay", complete, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := json.Marshal(tc.ledger)
			if err != nil {
				t.Fatal(err)
			}
			got, out, log := invoke(t, control, string(report))
			var result hospital.DayComparison
			if got != tc.code || log != "" || json.Unmarshal([]byte(out), &result) != nil ||
				result.Matched != (tc.code == 0) || result.DuplicatesIgnored != 1 || len(result.Differences) != tc.code {
				t.Fatalf("code %d, result %q, log %q", got, out, log)
			}
		})
	}
}

func TestRejectPartialReport(t *testing.T) {
	const control = testHeader + "TEST,2026-12-21,1,SELF_PAY,99\nTEST,2026-12-21,1,INSURER_GOP,0\n" +
		"TEST,2026-12-21,1,SSO,0\nTEST,2026-12-21,1,NHSO_UCEP,0\nTEST,2026-12-21,1,CSMBS,0\nTEST,2026-12-21,1,CORPORATE,0\n"
	const report = `{"business_date":"2026-12-21","hospital_id":"TEST","his_net_satang":99,"erp_gl_satang":99,"diff_satang":0,"tied":true,"messages_posted":1,"duplicates_ignored":0,"messages_rejected":0,"by_payer":[{"payer_type":"SELF_PAY","his_satang":99,"gl_satang":99,"diff_satang":0}]}`
	if code, out, log := invoke(t, control, " \n"+report+"\n"); code != 0 {
		t.Fatalf("reordered report: %d %s %s", code, out, log)
	}
	for name, bad := range map[string]string{
		"null":                strings.Replace(report, `"messages_rejected":0`, `"messages_rejected":null`, 1),
		"missing":             strings.Replace(report, `"messages_rejected":0,`, "", 1),
		"missing payer field": strings.Replace(report, `,"diff_satang":0}`, "}", 1),
		"repeated":            strings.Replace(report, `"messages_rejected":0`, `"messages_rejected":1,"messages_rejected":0`, 1),
		"wrong case":          strings.Replace(report, "messages_rejected", "Messages_Rejected", 1),
		"other field":         `{"PRIVATE_MARKER":42,` + report[1:],
		"trailing":            report + " {}",
		"oversized":           report + strings.Repeat(" ", 16384),
		"wrong day":           strings.Replace(report, "2026-12-21", "2026-12-20", 1),
		"fraction":            strings.Replace(report, "99", "99.0", 1),
	} {
		t.Run(name, func(t *testing.T) {
			code, out, log := invoke(t, control, bad)
			if code != 2 || out != "" || log == "" || strings.Contains(log, "PRIVATE_MARKER") {
				t.Fatalf("invalid evidence: %d %q %q", code, out, log)
			}
		})
	}
	if code, out, log := invoke(t, "PRIVATE_MARKER", report); code != 2 || out != "" || strings.Contains(log, "PRIVATE_MARKER") {
		t.Fatal("invalid control accepted or exposed")
	}
	var log bytes.Buffer
	if run(nil, &bytes.Buffer{}, &log) != 2 || log.Len() == 0 {
		t.Fatal("missing usage")
	}
	if run([]string{"PRIVATE_MARKER/no", "none"}, &bytes.Buffer{}, &log) != 2 || strings.Contains(log.String(), "PRIVATE_MARKER") {
		t.Fatal("unexpected file error")
	}
}

func invoke(t *testing.T, control, report string) (int, string, string) {
	t.Helper()
	dir := t.TempDir()
	args := []string{filepath.Join(dir, "day.csv"), filepath.Join(dir, "ledger.json")}
	for i, v := range []string{control, report} {
		if err := os.WriteFile(args[i], []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out, log bytes.Buffer
	code := run(args, &out, &log)
	return code, out.String(), log.String()
}
