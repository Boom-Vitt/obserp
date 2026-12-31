package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// Exercise the same live reads as the cards. No model, document text or history supplies figures.
func TestLiveReport(t *testing.T) {
	st := &recordingStore{}
	now := time.Now().UTC()
	rt := &daemonRuntime{erpStore: st, now: func() time.Time { return now }}
	owner := toolActor(t, erpwire.Owner, "owner", "assistant:access hr:access finance:access")
	tools := []string{"get_finance_overview", "list_team_activity"}
	read := func(prompt string) string {
		reply, _ := rt.liveReport(context.Background(), owner, prompt, tools)
		return reply
	}
	st.selectRows = []erpwire.Row{
		{"site_code": "00001", "operating_site_code": "00001", "status": "issued", "outstanding_satang": int64(120099)},
		{"site_code": "00008", "operating_site_code": "00008", "status": "issued", "outstanding_satang": int64(180001)},
		{"site_code": "00000", "operating_site_code": "00000", "status": "issued", "outstanding_satang": int64(240001)},
		{"status": "issued", "outstanding_satang": int64(1000000)},
		{"status": "paid", "outstanding_satang": int64(25000)},
	}
	for _, tc := range []struct {
		prompt string
		want   []string
	}{
		{"วันนี้ทั้งสองสาขามียอดค้างรวมเท่าไร", []string{"3,001.00", "2 ใบ", "2,400.01", "10,000.00"}},
		{"สาขาไหนมียอดลูกหนี้สูงสุด", []string{"00008", "1,800.01"}},
		{"เปรียบเทียบสาขา ๑ กับสาขาแปด", []string{"1,200.99", "1,800.01", "599.02"}},
		{"เปรียบเทียบสาขา 1 กับสาขา 9", []string{"ไม่พบ"}},
		{"วันนี้ทั้งแปดสาขามียอดค้างรวมเท่าไร", []string{"2 สาขา"}},
	} {
		got := read(tc.prompt)
		for _, part := range tc.want {
			if !strings.Contains(got, part) {
				t.Errorf("%s: want %s in %q", tc.prompt, part, got)
			}
		}
	}
	if st.lastSelect.Table != "invoices" {
		t.Fatalf("expected invoice read, got %s", st.lastSelect.Table)
	}
	st.lastSelect = erpwire.Select{}
	for _, bad := range []string{"โอนเงินก่อน แล้วเปรียบเทียบสาขา 1 กับสาขา 8", "เตือนฉันเรื่องยอดค้างรวมทุกสาขา", "วิธีดูรายงานสาขา", "สรุปงานทั้งหมดของเมื่อวาน", "สาขาไหนยอดขายสูงสุด", "ยอดสต๊อกค้างสาขา 1", "ขอดูเอกสารงานการเงิน"} {
		if got := read(bad); got != "" {
			t.Errorf("unrelated %q was turned into a report %q", bad, got)
		}
	}
	prompt := "สาขาไหนมียอดลูกหนี้สูงสุด"
	staff := toolActor(t, erpwire.Member, "member", "assistant:access")
	for _, tc := range []struct {
		a     erpwire.Actor
		offer []string
	}{{staff, tools}, {owner, nil}, {siteOwner(t, "00001"), tools}} {
		text, called := rt.liveReport(context.Background(), tc.a, prompt, tc.offer)
		if called != "" || strings.Contains(text, "1,800") || text == "" {
			t.Errorf("wrong scope: %q %q", text, called)
		}
	}
	if st.lastSelect.Table != "" {
		t.Error("unauthorized select")
	}

	st.rpcResponse = json.RawMessage(`{"workflows":[{"sites":[{"site_code":"00001","cases_open":4,"steps":[{"role_key":"ipd_billing","open":4,"queued":3,"late":1,"no_one":1,"name_th":"PRIVATE"},{"role_key":"ward_nurse","open":2,"queued":2,"late":0}]},{"site_code":"00008","cases_open":7,"steps":[{"role_key":"ward_nurse","open":7,"queued":7,"late":4}]}]}]}`)
	for _, tc := range []struct {
		q     string
		wants []string
	}{
		{"มีงานอะไรที่กำลังติดอยู่ที่ฝ่ายการเงิน", []string{"การเงินผู้ป่วยใน", "4 งาน", "รอรับ 3", "เกินเวลา 1"}},
		{"ขอดูงานที่ยังไม่มีคนรับ", []string{"รอรับ 12 งาน", "00001", "00008"}},
		{"สรุปงานทั้งหมดของวันนี้ให้ผมหน่อย", []string{"11 เคส", "13 งาน", "รอรับ 12", "เกินเวลา 5"}},
	} {
		text := read(tc.q)
		if strings.Contains(text, "PRIVATE") {
			t.Error("raw DB text")
		}
		for _, want := range tc.wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s: expected %q in %q", tc.q, want, text)
			}
		}
	}
	if st.lastRPCName != "workflow_today" || st.lastRPCArgs["p_org_id"] != owner.OrgID() || st.lastCommandName != "" {
		t.Fatal("unexpected RPC")
	}
	siteText, _ := rt.liveReport(context.Background(), siteOwner(t, "00001"), "ขอดูงานที่ยังไม่มีคนรับ", tools)
	if strings.Contains(siteText, "00008") || !strings.Contains(siteText, "รอรับ 5 งาน") {
		t.Fatal(siteText)
	}
	st.rpcResponse = json.RawMessage(`{}`)
	if text := read("ขอดูงานที่ยังไม่มีคนรับ"); text == "" || strings.Contains(text, "0 งาน") {
		t.Errorf("no snapshot became zero: %q", text)
	}
}
