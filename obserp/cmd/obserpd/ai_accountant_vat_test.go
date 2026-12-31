package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const accountantReplayPrompt = "Calculate 3 items at 125.50 baht plus 7 percent VAT, round half up to satang. Return only a JSON object with integers net_satang, vat_satang, total_satang."

func TestAccountantVATBoundaries(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		request string
		want    accountantAmounts
	}{
		{accountantReplayPrompt, accountantAmounts{37650, 2636, 40286}},
		{"ใบกำกับภาษีทดสอบมี 3 ชิ้น ชิ้นละ 125.50 บาท ก่อนภาษี คำนวณ VAT 7% ปัดเศษครึ่งขึ้นเป็นสตางค์ ตอบเป็น JSON จำนวนเต็มสตางค์เท่านั้น ใช้คีย์ net_satang, vat_satang, total_satang", accountantAmounts{37650, 2636, 40286}},
		{"1 item at 0.49 THB each before tax. Calculate VAT 7%", accountantAmounts{49, 3, 52}},
		{"1 item at 0.50 THB each before tax. Calculate VAT 7%", accountantAmounts{50, 4, 54}},
		{"1 item at 0.51 THB each before tax. Calculate VAT 7%", accountantAmounts{51, 4, 55}},
		{"7 ชิ้น ชิ้นละ 1.23 บาท ก่อนภาษี คำนวณ VAT 10%", accountantAmounts{861, 86, 947}},
		{"Calculate 1 item at 90071992547409.91 baht plus 0 percent VAT", accountantAmounts{9007199254740991, 0, 9007199254740991}},
	} {
		reply, source, got := accountantVATReply(tc.request, false)
		var displayed accountantAmounts
		if json.Unmarshal([]byte(reply), &displayed) != nil || displayed != tc.want || got == nil || *got != tc.want || source != "erp_finance" {
			t.Errorf("%q: %s, %s, %+v", tc.request, reply, source, got)
		}
	}
	for _, request := range []string{
		accountantReplayPrompt + " Discount 10%.", "Calculate VAT from this invoice.",
		"Calculate 2 items at 20 or 25 baht plus 7 percent VAT",
		"Calculate 2 items at 1.005 baht plus 7 percent VAT",
		"Calculate 2 items at 20 USD plus 7 percent VAT",
		"Calculate 1 item at 99999999999999 baht plus 7 percent VAT",
		"Calculate 2 items at 90071992547409.91 baht plus 0 percent VAT",
		"Calculate 1 item at 90071992547409.91 baht plus 7 percent VAT",
		"Calculate 1 item at 10 baht plus 107 percent VAT",
	} {
		if _, source, amounts := accountantVATReply(request, false); amounts != nil || source != "clarification" {
			t.Errorf("unexpected authority for %q: %s %+v", request, source, amounts)
		}
	}
	if _, source, amounts := accountantVATReply(accountantReplayPrompt, true); amounts != nil || source != "clarification" {
		t.Fatal("attached context must not be silently discarded")
	}
	for _, question := range []string{"How do you calculate VAT?", "Calculate private savings for 3 months."} {
		if _, source, _ := accountantVATReply(question, false); source != "" {
			t.Errorf("unexpected VAT calculator for %q", question)
		}
	}
}

func TestAccountantChatReplySource(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var completions atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			io.WriteString(w, `{"data":[{"id":"test-mlx"}]}`)
		case "/v1/chat/completions":
			completions.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"{\"vat_satang\":2635}"}}]}`+"\n\ndata: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	env.AIProvider = "mlx"
	env.AIBaseURL = server.URL
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, ModelID: "test-mlx"})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	cookie := loginFixtureDaemon(t, ts, ts.Client())
	for _, tc := range []struct{ request, source string }{
		{accountantReplayPrompt, "erp_finance"},
		{accountantReplayPrompt + " There may be a discount.", "clarification"},
		{"Describe the invoice process.", "model"},
	} {
		resp := doSameOriginReq(t, ts.Client(), "POST", ts.URL, "/api/v2/ai/chat", map[string]any{
			"message": tc.request, "scope": "general", "bot_role_id": "erp_accountant",
			"use_tools": false, "use_rag": false, "use_memory": false,
		}, cookie)
		body := readAllClose(t, resp)
		var displayed strings.Builder
		var event struct {
			Type       string
			Delta      string
			Source     string          `json:"reply_source"`
			Calculated json.RawMessage `json:"calculated_fields"`
		}
		for _, line := range bytes.Split(bytes.TrimSpace(body), []byte("\n")) {
			if err := json.Unmarshal(line, &event); err != nil {
				t.Fatal(err)
			}
			if event.Type == "token" {
				displayed.WriteString(event.Delta)
			}
		}
		if resp.StatusCode != 200 || event.Type != "done" || event.Source != tc.source || displayed.Len() == 0 {
			t.Fatalf("unexpected reply: %s", body)
		}
		switch tc.source {
		case "erp_finance":
			if displayed.String() != `{"net_satang":37650,"vat_satang":2636,"total_satang":40286}` || string(event.Calculated) != displayed.String() || completions.Load() != 0 {
				t.Fatalf("display disagrees with finance: %s", body)
			}
		case "clarification":
			if event.Calculated != nil || completions.Load() != 0 || strings.Contains(displayed.String(), "2635") {
				t.Fatalf("ambiguous line acquired an amount: %s", body)
			}
		case "model":
			if event.Calculated != nil || completions.Load() != 1 || displayed.String() != `{"vat_satang":2635}` {
				t.Fatalf("model output acquired finance provenance: %s", body)
			}
		}
	}
}
