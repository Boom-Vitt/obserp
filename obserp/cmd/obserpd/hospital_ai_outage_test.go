package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/hospital"
)

func TestHospitalHISIngestDuringLocalAIOutage(t *testing.T) {
	t.Parallel()
	var probes atomic.Int32
	offline := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			probes.Add(1)
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(offline.Close)
	env := &daemonEnv{AIProvider: "llamacpp", AIBaseURL: offline.URL, Hospital: "1"}
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	cookie := loginFixtureDaemon(t, ts, ts.Client())

	before := probes.Load()
	code, chat, raw := hospitalCall(t, ts, cookie, http.MethodPost, "/api/v2/ai/chat", map[string]string{"message": "Summarize the shift handover"})
	if probes.Load() == before || code != http.StatusServiceUnavailable || chat["error"] != "local_ai_unavailable" {
		t.Fatalf("local AI probes=%d, chat=%d %.300s", probes.Load()-before, code, raw)
	}

	const amount = 12_345
	req := hisIngestRequest{Batch: &hospital.Batch{
		HospitalID: "PARKSIDE", SendingApp: "HIS", MsgControlID: "M1",
		BusinessDate: hospital.BusinessDate(rt.now().AddDate(0, 0, -1)), // The fixture seeds today's HIS totals.
		Charges: []hospital.Charge{{
			TxnRef: "T1", EncounterRef: "E1", CostCenter: "WARD5",
			Payers: []hospital.PayerAmount{{PayerType: hospital.PayerSelfPay, AmountSatang: amount}},
		}},
	}}
	code, posted, raw := hospitalCall(t, ts, cookie, http.MethodPost, "/api/v2/hospital/his-ingest", req)
	tie, _ := posted["tie_out"].(map[string]any)
	if code != http.StatusOK || posted["status"] != hospital.StatusPosted || hospitalInt(t, posted["posted_satang"]) != amount ||
		tie["tied"] != true || hospitalInt(t, tie["his_net_satang"]) != amount || hospitalInt(t, tie["erp_gl_satang"]) != amount {
		t.Fatalf("HIS ingest during AI outage = %d %.500s", code, raw)
	}
}
