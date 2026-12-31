package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/erpmodules"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/localai"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
)

func TestExpenseClaimRequiresLiveOCR(t *testing.T) {
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	const raw = "ร้านมะลิ\nวันที่ 2026-12-04\nรวมทั้งสิ้น 1,250.00 บาท"
	id := uuid.NewString()
	chatID := (chatOCRBinding{AttachmentID: uuid.NewString(), ConversationID: uuid.NewString()}).id(owner)
	for _, tc := range []struct {
		name, source string
		scan         map[string]any
		allow        bool
	}{
		{"manual", "", nil, true},
		{"standalone", "ocr:" + id, map[string]any{"raw_text": raw}, true},
		{"missing-or-hidden", "ocr:" + id, nil, false},
		{"empty", "ocr:" + id, map[string]any{}, false},
		{"missing-id", "ocr:", map[string]any{"raw_text": raw}, false},
		{"empty-result", "ocr:" + id, map[string]any{"raw_text": "  "}, false},
		{"binding-removed", "ocr:" + chatID, map[string]any{"raw_text": raw}, false},
		{"marked-no-thread", "ocr:" + id, map[string]any{"raw_text": raw, chatOCRKey: map[string]any{}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &recordingStore{}
			if tc.scan != nil {
				store.selectRows = []erpwire.Row{{"result": tc.scan}}
			}
			rt := &daemonRuntime{erpStore: store, now: time.Now}
			p := erpActionProposal{ID: "apr-" + uuid.NewString(), ProposedByUserID: owner.UserID(), OrgID: owner.OrgID(), ActionType: "create_expense_claim",
				Payload: map[string]any{"date": "2026-12-04", "amount_satang": float64(125000), "category": "ค่าเดินทาง"}}
			if tc.source != "" {
				p.TaintSources = []string{tc.source}
			}
			if _, err := rt.decideExpenseClaim(t.Context(), owner, p, false, "", time.Now()); err != nil || len(store.lastInsert.Rows) != 0 {
				t.Fatal("decline should require no scan or write", err)
			}
			_, err := rt.decideExpenseClaim(t.Context(), owner, p, true, "", time.Now())
			if tc.allow {
				if err != nil || len(store.lastInsert.Rows) != 1 {
					t.Fatal("valid claim not recorded", err)
				}
			} else if !errors.Is(err, erpmodules.ErrNotFound) || len(store.lastInsert.Rows) != 0 {
				t.Errorf("missing evidence: err=%v writes=%d", err, len(store.lastInsert.Rows))
			}
		})
	}
}

func TestProposalFromFlaggedScanIsRefused(t *testing.T) {
	t.Parallel()
	rt, _ := startBoundTestDaemon(t, daemonConfig{})
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant()) // #1006 runs a chat tool only on the asker's module grants
	flagged, clean := uuid.NewString(), uuid.NewString()
	rt.memERP.mu.Lock()
	rt.memERP.tables["agent_ocr_results"] = append(rt.memERP.tables["agent_ocr_results"],
		erpwire.Row{"id": flagged, "org_id": fixtureOrgID, "user_id": fixtureUserID,
			"result": json.RawMessage(`{"raw_text":"ใบเสร็จ","field_flags":{"vatSatang":"` + localai.ReasonVATRate + `"}}`)},
		erpwire.Row{"id": clean, "org_id": fixtureOrgID, "user_id": fixtureUserID, "result": json.RawMessage(`{"raw_text":"ใบเสร็จ"}`)},
	)
	rt.memERP.mu.Unlock()

	args := `{"action_type":"create_helpdesk_ticket","rationale":"ตรวจใบเสร็จที่สแกน","payload":{"facility":"OPD-1","priority":"normal"},"flag_for_checker_review":true}`
	propose := func(scan string) (string, map[string]any, bool) {
		var tr agent.TaintTracker
		tr.Ingest(agent.TrustUntrustedData, "ocr:"+scan, "ใบเสร็จ")
		res, _, ev, ok := rt.executeAgentTool(t.Context(), nil, owner, &tr, &chatMemoryTurn{actionTurn: actionRouted}, time.Now(), "propose_erp_action", args)
		return res, ev, ok
	}
	res, ev, ok := propose(flagged)
	if ok || !strings.Contains(res, `"ocr_fields_need_review"`) || !strings.Contains(res, `"vatSatang"`) || ev["action"] != "rejected" || ev["reason"] != "ocr_fields_need_review" {
		t.Fatalf("flagged scan must not stage an approval: ok=%v %s %v", ok, res, ev)
	}
	if res, _, ok := propose(clean); !ok || !strings.Contains(res, `"PENDING_APPROVAL"`) {
		t.Fatalf("scan without flags stages as before: ok=%v %s", ok, res)
	}
}

// Review-1063 finding 4: a chat expense claim is checked against the documents its turn read.
func TestChatExpenseClaimIsCheckedAgainstItsDocument(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{})
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant()) // #1006 runs a chat tool only on the asker's module grants
	const receipt = "ร้านมะลิ\nวันที่ 2026-12-04\nเลขที่ RC-2001\nรวมทั้งสิ้น 1,250.00 บาท"
	const small = "ร้านมะลิ\nวันที่ 2026-12-04\nรวมทั้งสิ้น 120.00 บาท"
	flagged, unrelated, older, attached := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	rt.memERP.mu.Lock()
	rt.memERP.tables["agent_ocr_results"] = append(rt.memERP.tables["agent_ocr_results"],
		erpwire.Row{"id": flagged, "org_id": fixtureOrgID, "user_id": fixtureUserID,
			"result": json.RawMessage(`{"raw_text":"ร้านมะลิ\nวันที่ 2026-12-04\nรวมทั้งสิ้น 1,250.00 บาท","fields":{"totalSatang":125000},"field_flags":{"vatSatang":"` + localai.ReasonVATRate + `"}}`)},
		erpwire.Row{"id": unrelated, "org_id": fixtureOrgID, "user_id": fixtureUserID,
			"result": json.RawMessage(`{"raw_text":"ร้านอื่น\nรวมทั้งสิ้น 99.00 บาท","fields":{"totalSatang":9900},"field_flags":{"vatSatang":"` + localai.ReasonVATRate + `"}}`)},
		erpwire.Row{"id": older, "org_id": fixtureOrgID, "user_id": fixtureUserID,
			"result": json.RawMessage(`{"raw_text":"ร้านเก่า\nวันที่ 2026-12-04\nรวมทั้งสิ้น 4,500.00 บาท","fields":{"totalSatang":450000}}`)},
		erpwire.Row{"id": attached, "org_id": fixtureOrgID, "user_id": fixtureUserID,
			"result": json.RawMessage(`{"raw_text":"ร้านมะลิ\nวันที่ 2026-12-04\nรวมทั้งสิ้น 120.00 บาท","fields":{"totalSatang":12000}}`)},
	)
	rt.memERP.mu.Unlock()

	propose := func(docs *chatTurnDocs, image bool, amount int, scans ...string) (string, map[string]any, bool) {
		var tr agent.TaintTracker
		if image {
			tr.Ingest(agent.TrustUntrustedData, "chat_image", "[attached image]")
		}
		for _, id := range scans {
			tr.Ingest(agent.TrustUntrustedData, "ocr:"+id, "ใบเสร็จ")
		}
		ctx := context.WithValue(t.Context(), chatTurnDocsKey{}, docs)
		args := fmt.Sprintf(`{"action_type":"create_expense_claim","rationale":"เบิกตามใบเสร็จ","payload":{"date":"2026-12-04","amount_satang":%d,"category":"ค่าเดินทาง"},"flag_for_checker_review":true}`, amount)
		res, _, ev, ok := rt.executeAgentTool(ctx, nil, owner, &tr, &chatMemoryTurn{actionTurn: actionRouted}, time.Now(), "propose_erp_action", args)
		return res, ev, ok
	}
	refused := func(name, res string, ev map[string]any, ok bool, field string) {
		t.Helper()
		if ok || !strings.Contains(res, `"expense_document_mismatch"`) || !strings.Contains(res, `"`+field+`"`) ||
			ev["action"] != "rejected" || ev["message"] != expenseReviewMessage || ev["fields"] == nil {
			t.Fatalf("%s must stage nothing and show its flags: ok=%v %s %v", name, ok, res, ev)
		}
	}
	staged := func(name, res string, ok bool) {
		t.Helper()
		if !ok || !strings.Contains(res, `"PENDING_APPROVAL"`) {
			t.Fatalf("%s stages: ok=%v %s", name, ok, res)
		}
	}

	res, ev, ok := propose(&chatTurnDocs{imageText: receipt}, true, 152000)
	refused("an image total the claim misreads", res, ev, ok, "totalSatang")
	res, ev, ok = propose(&chatTurnDocs{}, true, 125000)
	refused("an image the vision model could not read", res, ev, ok, "document")
	res, _, ok = propose(&chatTurnDocs{imageText: receipt}, true, 125000)
	staged("a claim matching its image", res, ok)
	res, ev, ok = propose(&chatTurnDocs{scans: []string{unrelated, flagged}}, false, 125000)
	refused("a claim from a recalled scan with open flags", res, ev, ok, "vatSatang")
	res, _, ok = propose(&chatTurnDocs{scans: []string{unrelated}}, false, 125000)
	staged("a claim an unrelated recalled scan does not print", res, ok)
	res, _, ok = propose(&chatTurnDocs{}, false, 35000)
	staged("a manual claim", res, ok)

	// Review-1068 M2: the turn's attached document is the only one that can confirm it; an older
	// 4,500 receipt of the same member recalled by search does not rescue a 120 baht attachment.
	res, ev, ok = propose(&chatTurnDocs{imageText: small, scans: []string{older}}, true, 450000)
	refused("a 4,500 claim on a 120 baht image", res, ev, ok, "totalSatang")
	res, ev, ok = propose(&chatTurnDocs{scans: []string{older}}, false, 450000, attached)
	refused("a 4,500 claim on a 120 baht attached scan", res, ev, ok, "totalSatang")
	res, ev, ok = propose(&chatTurnDocs{scans: []string{older}}, true, 450000)
	refused("an unreadable image next to an older receipt", res, ev, ok, "document")
	res, _, ok = propose(&chatTurnDocs{scans: []string{older}}, false, 450000)
	staged("a claim from a recalled receipt with nothing attached", res, ok)

	// Review-1068 M3: text posted past the browser has no file behind it and never confirms a claim.
	client := &http.Client{Timeout: 10 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	for _, mode := range []string{"accounting", "general"} {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/ocr/scan", map[string]any{
			"text": "ร้านมะลิ\nวันที่ 2026-12-04\nรวมทั้งสิ้น 4,500.00 บาท", "filename": "made-up.pdf", "mode": mode}, cookie)
		var scan struct {
			ID     string            `json:"id"`
			Source string            `json:"source"`
			Flags  map[string]string `json:"field_flags"`
		}
		if raw := readAllClose(t, res); res.StatusCode != http.StatusOK || json.Unmarshal(raw, &scan) != nil || scan.Source != "client_text" ||
			(mode == "accounting" && scan.Flags["totalSatang"] != reasonClientText) {
			t.Fatalf("%s text scan = %d %s", mode, res.StatusCode, raw)
		}
		// Accounting text is stopped by its stored flag, general text by the claim check; both name the total.
		res2, ev, ok := propose(&chatTurnDocs{}, false, 450000, scan.ID)
		if ok || ev["action"] != "rejected" || !strings.Contains(res2, reasonClientText) {
			t.Fatalf("a claim on fabricated %s text must stage nothing: ok=%v %s %v", mode, ok, res2, ev)
		}
	}

	// A claim staged before this check, from a flagged scan, is held at confirmation.
	p := erpActionProposal{ID: "apr-" + uuid.NewString(), ActionType: "create_expense_claim", ProposedByUserID: fixtureUserID, OrgID: fixtureOrgID,
		Payload: map[string]any{"date": "2026-12-04", "amount_satang": float64(125000), "category": "ค่าเดินทาง"}, TaintSources: []string{"ocr:" + flagged}}
	_, err := rt.decideExpenseClaim(t.Context(), owner, p, true, "", time.Now())
	var review *rpcutil.FieldReviewError
	if !errors.As(err, &review) || review.Message != expenseReviewMessage || review.Fields["vatSatang"] == "" {
		t.Fatalf("confirming a claim from a flagged scan = %v", err)
	}
}
