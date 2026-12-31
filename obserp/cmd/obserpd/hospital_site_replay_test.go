package main

import (
	"net/http"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/hospital"
)

func TestHospitalSiteReplayAndCredit(t *testing.T) {
	t.Parallel()
	call, actors := hospitalTestAPI(t, false, daemonEnv{})
	org := actors["owner-a"].OrgID()
	actors["audit"] = businessTestActor(t, "internal_audit", actors["member-a"].UserID(), org, "hospital_finance:access")
	actors["billing"] = businessTestActor(t, "accountant", actors["accountant-a"].UserID(), org, "hospital_finance:access hospital_finance:create")

	batch := func(site, dept, ref, original string, amount int64) hisIngestRequest {
		c := hospital.Charge{TxnRef: ref, EncounterRef: "E-1", CostCenter: dept,
			Payers: []hospital.PayerAmount{{PayerType: hospital.PayerSelfPay, AmountSatang: amount}}}
		if original != "" {
			c.Type, c.ReversesTxnRef = hospital.ChargeTypeCredit, original
		}
		return hisIngestRequest{Batch: &hospital.Batch{HospitalID: site, SendingApp: "HIS", MsgControlID: ref,
			BusinessDate: "2026-12-21", Charges: []hospital.Charge{c}}}
	}
	post := func(who string, req hisIngestRequest, status string, amount int64) map[string]any {
		t.Helper()
		code, res := call(who, http.MethodPost, "/api/v2/hospital/his-ingest", req)
		if status == "forbidden" {
			if code != http.StatusForbidden || len(res) != 1 || res["error"] != status {
				t.Fatalf("%s %s: want bare 403, got %d %v", who, req.Batch.MsgControlID, code, res)
			}
		} else if code != http.StatusOK || res["status"] != status || hospitalInt(t, res["posted_satang"]) != amount {
			t.Fatalf("%s %s: want %s %d, got %d %v", who, req.Batch.MsgControlID, status, amount, code, res)
		}
		return res
	}
	check := func(who string, sites int, net, posted, duplicates int64) {
		t.Helper()
		code, ov := call(who, http.MethodGet, "/api/v2/hospital/overview", nil)
		group, _ := ov["consolidated"].(map[string]any)
		tie, _ := group["tie_out"].(map[string]any)
		if code != http.StatusOK || len(ov["entities"].([]any)) != sites || hospitalInt(t, group["receivable_satang"]) != net ||
			hospitalInt(t, tie["his_net_satang"]) != net || hospitalInt(t, tie["erp_gl_satang"]) != net ||
			hospitalInt(t, tie["messages_posted"]) != posted || hospitalInt(t, tie["duplicates_ignored"]) != duplicates ||
			hospitalInt(t, tie["messages_rejected"]) != 0 {
			t.Fatalf("%s overview = %d %v", who, code, ov)
		}
		if sites == 0 && (len(group["payer_mix"].([]any)) != 0 || len(tie["by_payer"].([]any)) != 0) {
			t.Fatalf("%s saw excluded payer totals: %v", who, group)
		}
	}

	// The same HIS references are independent at another site and in another organisation.
	post("owner-b", batch("DGH9", "ICU", "T1", "", 4004), hospital.StatusPosted, 4004)
	post("owner-a", batch("DGH1", "ICU", "T1", "", 3003), hospital.StatusPosted, 3003)
	icu := batch("DGH9", "ICU", "T1", "", 1001)
	post("billing", icu, hospital.StatusPosted, 1001)
	check("audit", 1, 1001, 1, 0)
	post("audit", icu, "forbidden", 0)

	// Site summaries are indivisible once another department has posted there.
	post("owner-a", batch("DGH9", "WARD5", "T2", "", 2002), hospital.StatusPosted, 2002)
	wardCredit := batch("DGH9", "", "C2", "T2", 102)
	post("billing", wardCredit, "forbidden", 0)
	post("owner-a", wardCredit, hospital.StatusPosted, -102)
	post("billing", wardCredit, "forbidden", 0)
	credit := batch("DGH9", "", "C1", "T1", 101)
	post("audit", credit, "forbidden", 0)
	post("billing", credit, hospital.StatusPosted, -101)
	replay := post("billing", credit, hospital.StatusDuplicate, 0)
	tie := replay["tie_out"].(map[string]any)
	payers, _ := tie["by_payer"].([]any)
	if replay["journal"] != nil || replay["gl_totals"] != nil || len(payers) != 0 || hospitalInt(t, tie["his_net_satang"]) != 0 {
		t.Fatalf("scoped credit replay included journal or site totals: %v", replay)
	}
	check("audit", 0, 0, 0, 0)
	check("owner-a", 2, 5803, 5, 1)
	check("owner-b", 1, 4004, 1, 0)
}
