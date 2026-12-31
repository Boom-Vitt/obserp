package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func kbQualityModel(t *testing.T, env *daemonEnv, complete func(system, user string, temperature float64) string) {
	t.Helper()
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
		case "/v1/models":
			writeOpenAIModels(w, kbMLXChatModel)
		case "/v1/chat/completions":
			var req struct {
				openAIChat
				Temperature float64 `json:"temperature"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeOpenAIReply(w, false, complete(req.text(0), req.text(1), req.Temperature))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mock.Close)
	env.AIProvider, env.AIBaseURL, env.MLXHost = "", "", mock.URL
}

func TestKBQualityRoutesERPRecords(t *testing.T) {
	env := testEnv()
	var modelCalls atomic.Int64
	const pendingLeave = "วันนี้มีใบลาที่รออนุมัติกี่ใบ"
	const pendingOrders = "มีใบสั่งซื้อที่ยังไม่ได้รับของกี่ใบ"
	const invoicePolicy = "สรุปใบแจ้งหนี้ INV-2026-000004 แล้วนโยบายการติดตามหนี้คืออะไร"
	kbQualityModel(t, env, func(system, user string, temperature float64) string {
		modelCalls.Add(1)
		if temperature != 0 {
			t.Errorf("route classifier temperature = %v, want 0", temperature)
		}
		switch user {
		case pendingLeave, pendingOrders, invoicePolicy:
			if strings.Contains(system, "DATA") {
				return "<think>records</think>\nDATA."
			}
		}
		return "ASK"
	})
	rt, _ := startBoundTestDaemon(t, daemonConfig{Env: env})
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	withoutAccess := mustFrontierActor(t, fixtureKBEmployeeID, fixtureOrgID, fixtureOrgName, erpwire.Member)
	rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
		if r.Header.Get("X-Test-Actor") == "owner" {
			return r.Context(), owner, nil
		}
		return r.Context(), withoutAccess, nil
	}
	route := rt.handleAIRoute(time.Now)
	for _, tc := range []struct {
		name, actor, question, want string
		calls                       int64
	}{
		{"hello", "owner", "Hi!", "erp", 0},
		{"introduction", "owner", "สวัสดีครับผมชื่อวรูม", "erp", 0},
		{"thanks", "owner", "ขอบคุณครับ", "erp", 0},
		{"mixed", "owner", "Hi, how do I file leave?", "kb", 1},
		{"hello without access", "member", "Hi", "kb", 0},
		{"RT01", "owner", pendingLeave, "erp", 1},
		{"fresh", "owner", pendingOrders, "erp", 1},
		{"RT21", "owner", invoicePolicy, "erp", 0},
		{"purchase order", "owner", "เช็กเลข PO-2026-0122", "erp", 0},
		{"article", "owner", "นโยบาย HR-012, FIN-007 และ PUR-C01 ว่าอย่างไร", "kb", 1},
		{"RT01 without access", "member", pendingLeave, "kb", 0},
		{"RT21 without access", "member", invoicePolicy, "kb", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := modelCalls.Load()
			body, err := json.Marshal(kbAskRequest{Question: tc.question})
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest(http.MethodPost, "/api/v2/ai/route", bytes.NewReader(body))
			r.Header.Set("X-Test-Actor", tc.actor)
			w := httptest.NewRecorder()
			route(w, r)
			var response map[string]string
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil || response["route"] != tc.want {
				t.Errorf("HTTP %d, body %s, want route %q", w.Code, w.Body, tc.want)
			}
			if got := modelCalls.Load() - before; got != tc.calls {
				t.Errorf("model calls = %d, want %d", got, tc.calls)
			}
		})
	}
}

func TestKBQualityRetriesRefusedFollowUp(t *testing.T) {
	env := testEnv()
	var followUpCalls atomic.Int64
	const resign = "ลาออกต้องแจ้งล่วงหน้ากี่วัน"
	const certificate = "แล้วหนังสือรับรองการทำงานล่ะ ใช้เวลากี่วัน"
	const certificateFact = "ฝ่ายบุคคลออกเอกสารภายใน 3 วันทำงาน"
	kbQualityModel(t, env, func(system, user string, _ float64) string {
		attempt := followUpCalls.Add(1)
		if !strings.Contains(user, "[1] การขอหนังสือรับรองการทำงาน\n"+certificateFact) ||
			!strings.Contains(user, "คำถาม: "+certificate+"\n(ถามต่อจากคำถามก่อนหน้า: "+resign+")") {
			t.Errorf("follow-up prompt missing the new article or conversation context: %q", user)
		}
		if attempt == 1 {
			return "<think>ตรวจบทความ</think>\n" + kbRefusalText + "."
		}
		if !strings.Contains(system, kbHopFiguresPromptTH) {
			t.Error("retry missing the instruction to preserve figures")
		}
		return certificateFact + " [1]"
	})
	rt, _ := startBoundTestDaemon(t, daemonConfig{Env: env})
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	question := certificate + "\n(ถามต่อจากคำถามก่อนหน้า: " + resign + ")"
	passages := []kbPassage{{ArticleID: "HR-017", Title: "การขอหนังสือรับรองการทำงาน", Content: certificateFact}}
	answer, cited, refused, source := rt.kbAnswerWithFallback(t.Context(), owner, question, passages, nil)
	if followUpCalls.Load() != 2 || refused || source != "model" || !slices.Equal(cited, passages) || answer != certificateFact+" [1]" {
		t.Fatalf("follow-up: calls=%d answer=%q cited=%+v refused=%v source=%q, want one retry citing HR-017 and the 3 working days", followUpCalls.Load(), answer, cited, refused, source)
	}
}

func TestKBQualityAnswersBothHops(t *testing.T) {
	const resignation = "พยาบาลวิชาชีพต้องแจ้งลาออกล่วงหน้า 60 วัน"
	for _, tc := range []struct {
		name, question, otherID, otherFact string
	}{
		{"MH03", "พยาบาลลาออก ต้องแจ้งกี่วัน และจะขอหนังสือรับรองใช้เวลากี่วัน", "HR-017", "ฝ่ายบุคคลออกหนังสือรับรองภายใน 3 วันทำงาน"},
		{"fresh", "แลกกะดึกต้องแจ้งล่วงหน้าเท่าไร และพยาบาลจะลาออกต้องแจ้งกี่วัน", "HR-005", "แลกกะดึกต้องขออนุมัติล่วงหน้าอย่างน้อย 48 ชั่วโมง"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := testEnv()
			kbQualityModel(t, env, func(system, user string, _ float64) string {
				if !strings.Contains(user, "[1] HR-014\n"+resignation) || !strings.Contains(user, "[2] "+tc.otherID+"\n"+tc.otherFact) {
					t.Errorf("each hop must reach the prompt with its own marker: %q", user)
				}
				if !strings.Contains(system, "ตอบแต่ละส่วน") || !strings.Contains(system, kbHopFiguresPromptTH) {
					return resignation + " [1]"
				}
				return resignation + " [1]\n" + tc.otherFact + " [2]"
			})
			rt, _ := startBoundTestDaemon(t, daemonConfig{Env: env})
			owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
			passages := []kbPassage{
				{ArticleID: "HR-014", Title: "HR-014", Content: resignation, isHop: true},
				{ArticleID: tc.otherID, Title: tc.otherID, Content: tc.otherFact, isHop: true},
			}
			answer, cited, refused, source := rt.kbAnswerWithFallback(t.Context(), owner, tc.question, passages, nil)
			ids := make([]string, 0, len(cited))
			for _, p := range cited {
				ids = append(ids, p.ArticleID)
			}
			if refused || source != "model" || !strings.Contains(answer, resignation+" [1]") || !strings.Contains(answer, tc.otherFact+" [2]") || !slices.Equal(ids, []string{"HR-014", tc.otherID}) {
				t.Errorf("answer=%q cited=%v refused=%v source=%q, want both figures and citations", answer, ids, refused, source)
			}
		})
	}
}

func TestKBQualityKeepsCitedPartialAnswer(t *testing.T) {
	env := testEnv()
	const partial = "เงินเดือนออกวันที่ 28 ของเดือน [1]\nช่วงเงินเดือนระดับ P4: " + kbRefusalText
	var calls atomic.Int64
	kbQualityModel(t, env, func(_, _ string, _ float64) string {
		calls.Add(1)
		return partial
	})
	rt, _ := startBoundTestDaemon(t, daemonConfig{Env: env})
	actor := mustFrontierActor(t, fixtureKBEmployeeID, fixtureOrgID, fixtureOrgName, erpwire.Member)
	passages := []kbPassage{{ArticleID: "HR-012", Title: "ปฏิทินตัดรอบเงินเดือน", Content: "เงินเดือนออกวันที่ 28 ของเดือน"}}
	answer, cited, refused, source := rt.kbAnswerWithFallback(t.Context(), actor, "P4 เงินเดือนสูงสุดเท่าไร และเงินเดือนออกวันที่เท่าไร", passages, nil)
	if calls.Load() != 1 || refused || source != "model" || answer != partial || !slices.Equal(cited, passages) {
		t.Fatalf("partial: calls=%d answer=%q cited=%+v refused=%v source=%q, want the supported figure and its citation", calls.Load(), answer, cited, refused, source)
	}
}

func TestKBQualityEmployeePromptExcludesConfidentialHop(t *testing.T) {
	env := testEnv()
	const payrollFact = "เงินเดือนออกวันที่ 28 ของเดือน"
	const payrollQuestion = "รอบเงินเดือนออกวันไหน"
	const secretFact = "กระบอกเงินเดือนระดับ P4 อยู่ที่ 38,000 ถึง 56,000 บาท"
	payroll := fixtureKBArticle(74, "ปฏิทินตัดรอบเงินเดือน", "ฝ่ายบุคคล", payrollQuestion, payrollQuestion+"\n"+payrollFact+" ดูเพิ่มเติม HR-C01", "HDG-HR-012")
	secret := fixtureKBArticle(75, "โครงสร้างเงินเดือน (ลับ)", "ฝ่ายบุคคล", "เงินเดือนสูงสุดของ P4 เท่าไร", secretFact, "HDG-HR-C01")
	secret["audience_roles"] = []string{string(fixtureKBRestrictedRole)}
	var calls atomic.Int64
	kbQualityModel(t, env, func(_, user string, _ float64) string {
		calls.Add(1)
		if strings.Contains(user, "38,000") || strings.Contains(user, "56,000") || strings.Contains(user, "โครงสร้างเงินเดือน (ลับ)") {
			t.Error("confidential HR-C01 text reached the employee prompt")
		}
		if !strings.Contains(user, payrollFact) {
			t.Error("public HR-012 text did not reach the employee prompt")
		}
		return payrollFact + " [1]"
	})
	rt, ts := startBoundTestDaemon(t, daemonConfig{
		Env: env,
		ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, _ map[string]http.Handler) {
			rt.memERP.tables["kb_articles"] = []erpwire.Row{payroll, secret}
		},
	})
	kbWaitFor(t, 10*time.Second, "fixture articles indexed", func() bool { return kbAllPublishedIndexed(rt) })
	client := ts.Client()
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	answer := kbAsk(t, ts, client, employee, payrollQuestion, "")
	if calls.Load() == 0 || answer.Refused || !kbCites(answer, stringValue(payroll["id"])) || kbCites(answer, stringValue(secret["id"])) {
		t.Fatalf("employee answer=%+v, want only the public payroll article", answer)
	}
}
