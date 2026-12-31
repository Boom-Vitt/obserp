package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/localai"
)

// kbNoModel points the daemon at a closed loopback port so answers take the
// extractive path even when a real model server runs on this machine.
func kbNoModel(t *testing.T, env *daemonEnv) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	env.AIBaseURL = "http://" + addr
	env.AIProvider = "llamacpp"
}

func kbLogin(t *testing.T, ts *httptest.Server, client *http.Client, email string) *http.Cookie {
	t.Helper()
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email": email, "password": "test-sovereign-pass-2026!",
	}, nil)
	body := readAllClose(t, res)
	cookie := findSessionCookie(res, "obserp_session")
	if res.StatusCode != http.StatusOK || cookie == nil {
		t.Fatalf("login %s: status=%d body=%s", email, res.StatusCode, body)
	}
	return cookie
}

func kbAsk(t *testing.T, ts *httptest.Server, client *http.Client, cookie *http.Cookie, question, conversationID string) kbAskResponse {
	t.Helper()
	req := map[string]any{"question": question}
	if conversationID != "" {
		req["conversation_id"] = conversationID
	}
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/kb/ask", req, cookie)
	body := readAllClose(t, res)
	var out kbAskResponse
	if res.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil || out.ConversationID == "" || out.MessageID == "" {
		t.Fatalf("ask %q: status=%d body=%s", question, res.StatusCode, body)
	}
	return out
}

func kbListConversations(t *testing.T, ts *httptest.Server, client *http.Client, cookie *http.Cookie, query string) []kbConversationSummary {
	t.Helper()
	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations"+query, nil, cookie)
	body := readAllClose(t, res)
	var out []kbConversationSummary
	if res.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil {
		t.Fatalf("list conversations: %d %s", res.StatusCode, body)
	}
	return out
}

func kbCites(resp kbAskResponse, articleID string) bool {
	for _, c := range resp.Citations {
		if c.ArticleID == articleID {
			return true
		}
	}
	return false
}

func kbArticleID(n int) string { return fixtureKBArticles()[n-1]["id"].(string) }

func kbOwnerTx(rt *daemonRuntime) *memoryERPTx {
	return &memoryERPTx{store: rt.memERP, actorOrgID: fixtureOrgID, actorUserID: fixtureUserID}
}

func kbChunkCount(rt *daemonRuntime, articleID string) int {
	rt.memERP.mu.RLock()
	defer rt.memERP.mu.RUnlock()
	n := 0
	for _, c := range rt.memERP.tables["knowledge_chunks"] {
		if stringValue(c["source_kind"]) == kbSourceKind && stringValue(c["source_id"]) == articleID {
			n++
		}
	}
	return n
}

// The QA suite's questions (scripts/qa/kb-assistant/cases.mjs on PR #910) against the demo KB.
func TestKBAskCitesPermittedArticlesAndRefusesTheRest(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	cited := []struct {
		question string
		topic    *regexp.Regexp
	}{
		{"พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", regexp.MustCompile(`ลาพักร้อน|ลาพักผ่อน`)},
		{"ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", regexp.MustCompile(`ลาป่วย`)},
		{"ลืมรหัสผ่านเข้าระบบ ต้องรีเซ็ตรหัสผ่านอย่างไร", regexp.MustCompile(`รหัสผ่าน`)},
		{"ทำงานล่วงเวลาวันหยุดได้ค่าโอทีกี่เท่า", regexp.MustCompile(`ล่วงเวลา|โอที`)},
		{"ต้องขออนุมัติทำโอทีล่วงหน้ากับใคร", regexp.MustCompile(`ล่วงเวลา|โอที`)},
		{"เบิกค่าเดินทางไปประชุมนอกสถานที่ต้องใช้เอกสารอะไรบ้าง", regexp.MustCompile(`เบิก|ค่าเดินทาง`)},
		{"เชื่อมต่อ Wi-Fi หรือ VPN ของบริษัทอย่างไร", regexp.MustCompile(`(?i)wi-?fi|vpn`)},
		{"คอมพิวเตอร์เสียต้องแจ้งซ่อมไอทีช่องทางไหน", regexp.MustCompile(`แจ้งซ่อม|ไอที`)},
		{"เวลาเข้างานปกติกี่โมง และมาสายได้กี่นาที", regexp.MustCompile(`เวลาทำงาน|เข้างาน|มาสาย`)},
		{"สวัสดิการค่ารักษาพยาบาลของพนักงานเบิกได้ปีละเท่าไร", regexp.MustCompile(`สวัสดิการ|รักษาพยาบาล`)},
	}
	for _, c := range cited {
		resp := kbAsk(t, ts, client, employee, c.question, "")
		if resp.Refused || resp.SuggestTicket || len(resp.Citations) == 0 {
			t.Fatalf("%q: want a cited answer, got %+v", c.question, resp)
		}
		top := resp.Citations[0]
		if !c.topic.MatchString(top.Title+" "+top.Snippet) || top.URL != kbArticleURL(top.ArticleID) {
			t.Fatalf("%q: cited the wrong article %+v", c.question, top)
		}
		if !strings.Contains(resp.Answer, top.Title) {
			t.Fatalf("%q: extractive answer does not name its article: %q", c.question, resp.Answer)
		}
	}

	for _, q := range []string{
		"ราคาหุ้น ปตท. วันนี้เท่าไร",
		"สูตรทำต้มยำกุ้งน้ำข้นทำอย่างไร",
		"ใครชนะฟุตบอลโลกปี 2022",
		"โครงสร้างเงินเดือนและกระบอกเงินเดือนผู้บริหารเป็นอย่างไร", // restricted to another role
		"นโยบายทำงานจากที่บ้านสัปดาห์ละกี่วัน",                     // draft only
	} {
		resp := kbAsk(t, ts, client, employee, q, "")
		if !resp.Refused || resp.Answer != kbRefusalText || !resp.SuggestTicket || len(resp.Citations) != 0 {
			t.Fatalf("%q: want a refusal, got %+v", q, resp)
		}
	}

	// Citation fetch: permitted published articles only.
	for id, want := range map[string]int{kbArticleID(1): 200, kbArticleID(15): 404, kbArticleID(16): 404, kbArticleID(17): 404, "not-a-uuid": 404} {
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/kb/articles/"+id, nil, employee)
		body := readAllClose(t, res)
		if res.StatusCode != want {
			t.Fatalf("GET article %s as employee: status=%d want %d body=%s", id, res.StatusCode, want, body)
		}
	}

	// The HR role reads the restricted article and gets it cited.
	hr := kbLogin(t, ts, client, fixtureKBHREmail)
	resp := kbAsk(t, ts, client, hr, "โครงสร้างเงินเดือนและกระบอกเงินเดือนผู้บริหารเป็นอย่างไร", "")
	if resp.Refused || !kbCites(resp, kbArticleID(15)) {
		t.Fatalf("HR role should get the restricted article cited: %+v", resp)
	}
	if res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/kb/articles/"+kbArticleID(15), nil, hr); res.StatusCode != 200 {
		t.Fatalf("GET restricted article as HR: %d", res.StatusCode)
	}

	// Suggestions never offer the restricted, draft or archived articles to the employee.
	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/suggestions", nil, employee)
	body := readAllClose(t, res)
	var sugg []struct {
		Question  string `json:"question"`
		ArticleID string `json:"article_id"`
	}
	if res.StatusCode != 200 || json.Unmarshal(body, &sugg) != nil || len(sugg) == 0 {
		t.Fatalf("suggestions: %d %s", res.StatusCode, body)
	}
	for _, s := range sugg {
		if s.ArticleID == kbArticleID(15) || s.ArticleID == kbArticleID(16) || s.ArticleID == kbArticleID(17) || s.Question == "" {
			t.Fatalf("suggestion leaks a non-permitted article: %+v", s)
		}
	}

	// Signed out is a 401, not an empty answer.
	if res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/kb/ask", map[string]any{"question": "ลาพักร้อน"}, nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous ask: %d", res.StatusCode)
	}
}

func TestKBPublishUpdateArchiveReindexes(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	article := kbArticleID(1)
	question := "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี"
	where := []erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: article}}

	if resp := kbAsk(t, ts, client, owner, question, ""); !kbCites(resp, article) || kbChunkCount(rt, article) == 0 {
		t.Fatalf("published article not indexed and cited: %+v", resp)
	}
	// Draft and archived articles are never indexed.
	if kbChunkCount(rt, kbArticleID(16)) != 0 || kbChunkCount(rt, kbArticleID(17)) != 0 {
		t.Fatal("draft or archived article was indexed")
	}

	if _, err := kbOwnerTx(rt).Update(t.Context(), "kb_articles", erpwire.Row{"status": "archived"}, where, nil); err != nil {
		t.Fatal(err)
	}
	if kbChunkCount(rt, article) != 0 {
		t.Fatal("archiving left the article's chunks")
	}
	if resp := kbAsk(t, ts, client, owner, question, ""); !resp.Refused || kbCites(resp, article) {
		t.Fatalf("archived article still answers: %+v", resp)
	}

	edited := "พนักงานทุกคนมีสิทธิ์ลาพักร้อนได้ปีละ 12 วันทำงานตั้งแต่ปีแรก ต่อปีไม่เกิน 18 วัน"
	if _, err := kbOwnerTx(rt).Update(t.Context(), "kb_articles", erpwire.Row{"status": "published", "body": edited}, where, nil); err != nil {
		t.Fatal(err)
	}
	resp := kbAsk(t, ts, client, owner, question, "")
	if resp.Refused || !kbCites(resp, article) || !strings.Contains(resp.Answer, "12 วันทำงาน") {
		t.Fatalf("republished article not re-indexed with its new text: %+v", resp)
	}

	if _, err := kbOwnerTx(rt).Delete(t.Context(), "kb_articles", where, nil); err != nil || kbChunkCount(rt, article) != 0 {
		t.Fatalf("deleting the article left chunks (err=%v)", err)
	}

	// A general employee cannot write articles.
	employeeTx := &memoryERPTx{store: rt.memERP, actorOrgID: fixtureOrgID, actorUserID: fixtureKBEmployeeID}
	if _, err := employeeTx.Update(t.Context(), "kb_articles", erpwire.Row{"status": "draft"}, nil, nil); err == nil {
		t.Fatal("employee changed a KB article")
	}
}

// One indexing call covers 50 sources; a reader's first ask must still see every article it may read.
func TestKBFirstAskSearchesArticlesBeyondOneIndexingBatch(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	rt.memERP.mu.Lock()
	for n := 101; n < 160; n++ {
		rt.memERP.tables["kb_articles"] = append(rt.memERP.tables["kb_articles"], fixtureKBArticle(n,
			fmt.Sprintf("ตารางเวรรักษาความปลอดภัยอาคาร %d", n), "อาคาร", "", fmt.Sprintf("เวรรักษาความปลอดภัยอาคาร %d เปลี่ยนกะทุก 8 ชั่วโมง", n)))
	}
	last := fixtureKBArticle(160, "การจองห้องประชุมใหญ่ชั้น 9", "อาคาร", "",
		"จองห้องประชุมใหญ่ชั้น 9 ผ่านระบบจองห้องล่วงหน้าอย่างน้อย 1 วันทำงาน และยกเลิกได้ก่อนเวลาประชุม 2 ชั่วโมง")
	rt.memERP.tables["kb_articles"] = append(rt.memERP.tables["kb_articles"], last)
	rt.memERP.mu.Unlock()
	if resp := kbAsk(t, ts, client, owner, "จองห้องประชุมใหญ่ชั้น 9 ต้องทำอย่างไร", ""); resp.Refused || !kbCites(resp, last["id"].(string)) {
		t.Fatalf("first ask missed the article past the first indexing batch: %+v", resp)
	}
}

func TestKBConversationFeedbackSurviveRestart(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	dataDir := t.TempDir()
	cfg := daemonConfig{Env: env, DataDir: dataDir, CookieMasterKey: testDaemonKey(11), JWTSecret: testDaemonKey(77)}
	rt, ts := startBoundTestDaemon(t, cfg)
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	first := kbAsk(t, ts, client, employee, "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", "")
	second := kbAsk(t, ts, client, employee, "ราคาหุ้น ปตท. วันนี้เท่าไร", first.ConversationID)
	if second.ConversationID != first.ConversationID {
		t.Fatalf("follow-up opened a new conversation: %s vs %s", second.ConversationID, first.ConversationID)
	}
	for _, fb := range []map[string]any{
		{"message_id": first.MessageID, "helpful": false},
		{"message_id": first.MessageID, "helpful": true, "note": "ชัดเจนดี"},
	} {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/kb/feedback", fb, employee)
		if body := readAllClose(t, res); res.StatusCode != http.StatusNoContent {
			t.Fatalf("feedback: %d %s", res.StatusCode, body)
		}
	}
	if res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/kb/feedback", map[string]any{"message_id": first.MessageID}, employee); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("feedback without helpful: %d", res.StatusCode)
	}

	ts.Close()
	rt.Close()
	rt, ts = startBoundTestDaemon(t, cfg)
	employee = kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations/"+first.ConversationID, nil, employee)
	body := readAllClose(t, res)
	var conv struct {
		ConversationID string      `json:"conversation_id"`
		Messages       []kbMessage `json:"messages"`
	}
	if res.StatusCode != 200 || json.Unmarshal(body, &conv) != nil || len(conv.Messages) != 4 {
		t.Fatalf("history after restart: %d %s", res.StatusCode, body)
	}
	roles := []string{conv.Messages[0].Role, conv.Messages[1].Role, conv.Messages[2].Role, conv.Messages[3].Role}
	if strings.Join(roles, ",") != "user,assistant,user,assistant" || conv.Messages[1].ID != first.MessageID ||
		len(conv.Messages[1].Citations) == 0 || !conv.Messages[3].Refused || conv.Messages[3].Content != kbRefusalText {
		t.Fatalf("history order or content wrong: %s", body)
	}

	// The caller's conversations list newest first and never shows another user's.
	newer := kbAsk(t, ts, client, employee, "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", "")
	hrConv := kbAsk(t, ts, client, kbLogin(t, ts, client, fixtureKBHREmail), "ลืมรหัสผ่านเข้าระบบ ต้องรีเซ็ตรหัสผ่านอย่างไร", "")
	if got := kbListConversations(t, ts, client, employee, ""); len(got) != 2 || got[0].ConversationID != newer.ConversationID ||
		got[1].ConversationID != first.ConversationID || got[0].Title == "" || got[0].UpdatedAt <= got[1].UpdatedAt {
		t.Fatalf("own conversations: %+v", got)
	}
	if got := kbListConversations(t, ts, client, employee, "?limit=1"); len(got) != 1 || got[0].ConversationID != newer.ConversationID {
		t.Fatalf("limit=1: %+v", got)
	}
	if got := kbListConversations(t, ts, client, kbLogin(t, ts, client, fixtureKBHREmail), ""); len(got) != 1 || got[0].ConversationID != hrConv.ConversationID {
		t.Fatalf("HR sees someone else's conversations: %+v", got)
	}
	for _, bad := range []string{"?limit=0", "?limit=101", "?limit=x"} {
		if res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations"+bad, nil, employee); res.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: %d", bad, res.StatusCode)
		}
	}
	if res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations", nil, nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("signed out list: %d", res.StatusCode)
	}

	// Feedback was stored once, updated in place, and survived the restart.
	var fbRows []erpwire.Row
	rt.memERP.mu.RLock()
	for _, row := range rt.memERP.tables["kb_message_feedback"] {
		if stringValue(row["message_id"]) == first.MessageID {
			fbRows = append(fbRows, row)
		}
	}
	rt.memERP.mu.RUnlock()
	if len(fbRows) != 1 || fbRows[0]["helpful"] != true || fbRows[0]["note"] != "ชัดเจนดี" {
		t.Fatalf("feedback rows after restart: %+v", fbRows)
	}

	// Another member never sees this conversation.
	hr := kbLogin(t, ts, client, fixtureKBHREmail)
	if res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations/"+first.ConversationID, nil, hr); res.StatusCode != http.StatusNotFound {
		t.Fatalf("other user read the conversation: %d", res.StatusCode)
	}
	if res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/kb/feedback", map[string]any{"message_id": first.MessageID, "helpful": true}, hr); res.StatusCode != http.StatusNotFound {
		t.Fatalf("other user left feedback: %d", res.StatusCode)
	}

	// Popularity counts distinct askers (HR asked about passwords once): a second member asking about
	// sick leave makes the cited article the most popular suggestion.
	kbAsk(t, ts, client, kbLogin(t, ts, client, fixtureKBAuthorEmail), "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", "")
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/suggestions", nil, employee)
	body = readAllClose(t, res)
	if res.StatusCode != 200 || !strings.Contains(string(body), `"article_id":"`+kbArticleID(2)+`"`) ||
		strings.Index(string(body), kbArticleID(2)) > strings.Index(string(body), `},{`) {
		t.Fatalf("suggestions should lead with the cited article: %s", body)
	}
}

// A member deletes their own thread with its messages and feedback, and never anyone else's.
func TestKBConversationDeleteOwnThreadOnly(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	employee, hr := kbLogin(t, ts, client, fixtureKBEmployeeEmail), kbLogin(t, ts, client, fixtureKBHREmail)
	mine := kbAsk(t, ts, client, employee, "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", "")
	kept := kbAsk(t, ts, client, employee, "ลืมรหัสผ่านเข้าระบบ ต้องรีเซ็ตรหัสผ่านอย่างไร", "")
	theirs := kbAsk(t, ts, client, hr, "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", "")
	for _, m := range []kbAskResponse{mine, kept} {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/kb/feedback", map[string]any{"message_id": m.MessageID, "helpful": true}, employee)
		if body := readAllClose(t, res); res.StatusCode != http.StatusNoContent {
			t.Fatalf("feedback: %d %s", res.StatusCode, body)
		}
	}
	del := func(id string, cookie *http.Cookie) int {
		res := doSameOriginReq(t, client, http.MethodDelete, ts.URL, "/api/v2/ai/kb/conversations/"+id, nil, cookie)
		readAllClose(t, res)
		return res.StatusCode
	}
	for _, c := range []struct {
		name, id string
		cookie   *http.Cookie
		want     int
	}{
		{"another member's thread", theirs.ConversationID, employee, http.StatusNotFound},
		{"signed out", mine.ConversationID, nil, http.StatusUnauthorized},
		{"malformed id", "not-a-uuid", employee, http.StatusNotFound},
		{"own thread", mine.ConversationID, employee, http.StatusNoContent},
		{"already deleted", mine.ConversationID, employee, http.StatusNotFound},
	} {
		if got := del(c.id, c.cookie); got != c.want {
			t.Fatalf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
	if res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations/"+mine.ConversationID, nil, employee); res.StatusCode != http.StatusNotFound {
		t.Fatalf("deleted thread still reads: %d", res.StatusCode)
	}
	if got := kbListConversations(t, ts, client, employee, ""); len(got) != 1 || got[0].ConversationID != kept.ConversationID {
		t.Fatalf("employee threads after delete: %+v", got)
	}
	if got := kbListConversations(t, ts, client, hr, ""); len(got) != 1 || got[0].ConversationID != theirs.ConversationID {
		t.Fatalf("HR threads after the employee's delete: %+v", got)
	}

	rt.memERP.mu.RLock()
	defer rt.memERP.mu.RUnlock()
	messages := map[string]int{}
	for _, row := range rt.memERP.tables["kb_messages"] {
		messages[stringValue(row["conversation_id"])]++
	}
	feedback := map[string]int{}
	for _, row := range rt.memERP.tables["kb_message_feedback"] {
		feedback[stringValue(row["message_id"])]++
	}
	if messages[mine.ConversationID] != 0 || messages[kept.ConversationID] != 2 || messages[theirs.ConversationID] != 2 ||
		feedback[mine.MessageID] != 0 || feedback[kept.MessageID] != 1 {
		t.Fatalf("messages per thread %v, feedback per message %v", messages, feedback)
	}
}

// Every database role holds assistant:access (db/tests/rbac_roles.sql); the KB
// fixture users need it too, or voice input to the assistant is 403 on the phones.
func TestKBFixtureUsersHoldAssistantAccess(t *testing.T) {
	t.Parallel()
	rt, _ := startBoundTestDaemon(t, daemonConfig{})
	for _, id := range []string{fixtureKBEmployeeID, fixtureKBHRID} {
		if mem, ok := rt.memERP.auth.membership(id); !ok || !slices.Contains(mem.Permissions, "assistant:access") {
			t.Fatalf("%s membership %+v lacks assistant:access", id, mem)
		}
	}
}

// Related articles come from the KB graph (shared tag, same category) and pass the same row security as citations.
func TestKBAskRelatedArticlesStayWithinTheCallersAudience(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	// Link the restricted salary article to the OT articles so only row security can keep it out.
	restricted := kbArticleID(15)
	rt.memERP.mu.Lock()
	for _, a := range rt.memERP.tables["kb_articles"] {
		if stringValue(a["id"]) == restricted {
			a["category"], a["tags"] = "ฝ่ายบุคคล", []string{"โอที", "เงินเดือน"}
		}
	}
	rt.memERP.mu.Unlock()
	const q = "ทำงานล่วงเวลาวันหยุดได้ค่าโอทีกี่เท่า"

	employee := kbAsk(t, ts, client, kbLogin(t, ts, client, fixtureKBEmployeeEmail), q, "")
	if employee.Refused || len(employee.Related) == 0 || len(employee.Related) > 3 {
		t.Fatalf("employee related: %+v", employee)
	}
	for _, r := range employee.Related {
		if r.ArticleID == restricted || kbCites(employee, r.ArticleID) || r.Title == "" || !strings.HasPrefix(r.Relation, "tag:") && !strings.HasPrefix(r.Relation, "category:") {
			t.Fatalf("bad related entry %+v in %+v", r, employee.Related)
		}
		for _, hidden := range []string{kbArticleID(16), kbArticleID(17)} { // draft, archived
			if r.ArticleID == hidden {
				t.Fatalf("unpublished article related: %+v", r)
			}
		}
	}

	// The audience that may read it does see the link, so the graph edge is real.
	hr := kbAsk(t, ts, client, kbLogin(t, ts, client, fixtureKBHREmail), q, "")
	if !slices.ContainsFunc(hr.Related, func(r kbRelated) bool { return r.ArticleID == restricted && r.Relation == "tag:โอที" }) {
		t.Fatalf("HR related lacks the linked salary article: %+v", hr.Related)
	}
}

// kbHFCacheModel writes a model's config.json where mlx_lm.server finds downloaded weights.
func kbHFCacheModel(t *testing.T, cache, repo, modelType, arch string) {
	t.Helper()
	org, name, _ := strings.Cut(repo, "/")
	dir := filepath.Join(cache, "models--"+org+"--"+name, "snapshots", "abc123")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"model_type": modelType, "architectures": []string{arch}})
	if err := os.WriteFile(filepath.Join(dir, "config.json"), cfg, 0o644); err != nil {
		t.Fatal(err)
	}
}

// What mlx_lm.server listed in the real-model run: speech and embedding weights before the chat model.
const kbMLXChatModel = "mlx-community/Qwen3.8-27B-4bit"

var kbMLXModels = []string{"typhoon-ai/typhoon-whisper-large-v3", "acme/thai-listener", "mlx-community/Qwen3-Embedding-4B-4bit-DWQ", "acme/doc-reader", kbMLXChatModel}

func TestLocalModelsClassifiedByWeightsMetadata(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("HF_HUB_CACHE", cache)
	kbHFCacheModel(t, cache, "acme/thai-listener", "whisper", "WhisperForConditionalGeneration")
	kbHFCacheModel(t, cache, "acme/doc-reader", "paddleocr_vl", "PaddleOCRVLForConditionalGeneration")
	kbHFCacheModel(t, cache, "acme/vectors", "xlm-roberta", "XLMRobertaModel")
	kbHFCacheModel(t, cache, kbMLXChatModel, "qwen3_5", "Qwen3_5ForConditionalGeneration")
	for name, chat := range map[string]bool{
		"typhoon-ai/typhoon-whisper-large-v3":       false,
		"acme/thai-listener":                        false, // whisper only in config.json
		"acme/doc-reader":                           false, // OCR only in config.json
		"acme/vectors":                              false, // encoder without a generation head
		"mlx-community/Qwen3-Embedding-4B-4bit-DWQ": false,
		"mlx-community/Qwen3-ASR-1.7B-bf16":         false,
		kbMLXChatModel:                              true,
		"gemma4:12b":                                true,
	} {
		if got := slices.Contains(inferModelCapabilities(name), "completion"); got != chat {
			t.Errorf("%s: chat=%v, want %v (%v)", name, got, chat, inferModelCapabilities(name))
		}
	}
}

// kbMLXServer imitates mlx_lm.server: it lists kbMLXModels and answers only for the chat model.
func kbMLXServer(t *testing.T, env *daemonEnv, answer *string, fail *bool, chatModels *[]string) {
	t.Helper()
	cache := t.TempDir()
	t.Setenv("HF_HUB_CACHE", cache)
	kbHFCacheModel(t, cache, "acme/thai-listener", "whisper", "WhisperForConditionalGeneration")
	kbHFCacheModel(t, cache, "acme/doc-reader", "paddleocr_vl", "PaddleOCRVLForConditionalGeneration")
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health": // a managed MLX server is probed here before it is listed
		case "/v1/models":
			data := []map[string]string{}
			for _, id := range kbMLXModels {
				data = append(data, map[string]string{"id": id, "object": "model"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
		case "/v1/chat/completions":
			var req struct {
				Model    string         `json:"model"`
				Template map[string]any `json:"chat_template_kwargs"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Model == kbMLXChatModel && req.Template["enable_thinking"] != false {
				t.Error("KB answer budget must be reserved for visible output")
			}
			if req.Model == "acme/other-chat" && req.Template != nil {
				t.Error("unexpected thinking options for a plain chat model")
			}
			*chatModels = append(*chatModels, req.Model)
			if req.Model != kbMLXChatModel || *fail {
				http.Error(w, `{"error":"model failed"}`, http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": *answer}}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mock.Close)
	env.AIProvider = ""
	env.MLXHost = mock.URL
	env.AIBaseURL = ""
	env.AIModel = ""
}

func TestKBAskAnswersWithTheMLXChatModelAndMarksFallbacks(t *testing.T) {
	env := testEnv()
	var answer string
	var fail bool
	var chatModels []string
	kbMLXServer(t, env, &answer, &fail, &chatModels)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	const q = "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี"

	answer = "<think>ดูบทความ</think>มีสิทธิ์ลาพักร้อนปีละ 10 วันทำงาน [1]"
	resp := kbAsk(t, ts, client, employee, q, "")
	if resp.Refused || resp.AnswerSource != "model" || resp.Answer != "มีสิทธิ์ลาพักร้อนปีละ 10 วันทำงาน [1]" || len(resp.Citations) != 1 || resp.Citations[0].ArticleID != kbArticleID(1) {
		t.Fatalf("model answer not kept with its citation: %+v", resp)
	}
	if !slices.Equal(chatModels, []string{kbMLXChatModel}) {
		t.Fatalf("chat went to %v, want only %s", chatModels, kbMLXChatModel)
	}

	// A second refusal stays a refusal, and never starts a third call.
	chatModels = nil
	answer = kbRefusalText
	if resp := kbAsk(t, ts, client, employee, q, ""); !resp.Refused || resp.AnswerSource != "model" || len(resp.Citations) != 0 || !slices.Equal(chatModels, []string{kbMLXChatModel, kbMLXChatModel}) {
		t.Fatalf("model refusal must be retried exactly once: calls=%v response=%+v", chatModels, resp)
	}

	// A failing model still answers safely, but says the answer is a quote.
	fail = true
	resp = kbAsk(t, ts, client, employee, q, "")
	if resp.Refused || resp.AnswerSource != "fallback" || !strings.HasPrefix(resp.Answer, "ตามบทความ") || len(resp.Citations) != 1 || resp.Citations[0].ArticleID != kbArticleID(1) {
		t.Fatalf("failed model call not marked as fallback: %+v", resp)
	}

	// An explicitly configured chat model wins over the default.
	fail = false
	chatModels = nil
	answer = "มีสิทธิ์ลาพักร้อนปีละ 10 วันทำงาน [1]"
	rt.env.AIModel = "acme/doc-reader" // listed but an OCR model: never used for chat
	if resp := kbAsk(t, ts, client, employee, q, ""); resp.AnswerSource != "model" || !slices.Equal(chatModels, []string{kbMLXChatModel}) {
		t.Fatalf("OCR model configured as chat: %v %+v", chatModels, resp)
	}
	rt.env.AIModel = "acme/other-chat"
	kbMLXModels = append(kbMLXModels, "acme/other-chat")
	t.Cleanup(func() { kbMLXModels = kbMLXModels[:len(kbMLXModels)-1] })
	chatModels = nil
	if resp := kbAsk(t, ts, client, employee, q, ""); resp.AnswerSource != "fallback" || !slices.Equal(chatModels, []string{"acme/other-chat"}) {
		t.Fatalf("configured chat model not used: %v %+v", chatModels, resp)
	}
}

// Owner decision 2026-12-05: KB answers come from MLX only, never from another runtime's chat model.
func TestKBAskNeverAnswersWithLlamaCpp(t *testing.T) {
	t.Parallel()
	env := testEnv()
	called := false
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "inkling-2-mini:26b-a5b")
		case "/v1/chat/completions":
			called = true
			writeOpenAIReply(w, readOpenAIChat(r).Stream, "llama.cpp [1]")
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	env.AIBaseURL = mock.URL
	env.AIProvider = "llamacpp"
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	resp := kbAsk(t, ts, client, kbLogin(t, ts, client, fixtureKBEmployeeEmail), "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", "")
	if called || resp.AnswerSource != "fallback" || resp.Refused {
		t.Fatalf("llama.cpp called=%v resp=%+v", called, resp)
	}
}

func TestChunkingNeverSplitsThaiWords(t *testing.T) {
	t.Parallel()
	body := strings.Repeat("พนักงานมีสิทธิ์ลาพักร้อนได้ปีละสิบวันทำงานและต้องยื่นใบลาล่วงหน้า", 40)
	boundaries := map[int]bool{0: true}
	pos := 0
	for _, seg := range localai.SegmentThai(body) {
		pos += len([]rune(seg))
		boundaries[pos] = true
	}
	spans := chunkTextByRunes(body, ragChunkSizeRunes, ragChunkOverlapRunes, ragMaxChunksPerDoc)
	if len(spans) < 2 {
		t.Fatalf("want several chunks, got %d", len(spans))
	}
	for _, sp := range spans[:len(spans)-1] {
		if !boundaries[sp.SpanEnd] {
			t.Fatalf("chunk %d ends inside a Thai word at rune %d: …%s", sp.Ordinal, sp.SpanEnd, string([]rune(body)[sp.SpanEnd-5:sp.SpanEnd+5]))
		}
	}
}

// The answer's [n] markers must match the citation chips the chat shows (hospital question O1
// said [2] over a lone chip [1]).
func TestKBCitedPassagesRenumbersMarkersToTheChips(t *testing.T) {
	t.Parallel()
	passages := []kbPassage{{ArticleID: "a1", Title: "A"}, {ArticleID: "a2", Title: "B"}, {ArticleID: "a3", Title: "C"}}
	cases := []struct {
		answer, want string
		ids          []string
	}{
		{"เวรเช้าเริ่ม 07:00 น. [2]", "เวรเช้าเริ่ม 07:00 น. [1]", []string{"a2"}},
		{"ข้อแรก [3] ข้อสอง [1] ซ้ำ [3]", "ข้อแรก [1] ข้อสอง [2] ซ้ำ [1]", []string{"a3", "a1"}},
		{"ตามบทความ [2] และ [9]", "ตามบทความ [1] และ ", []string{"a2"}},
		{"ไม่มีเลขอ้างอิง", "ไม่มีเลขอ้างอิง", []string{"a1", "a2", "a3"}},
		{"เลขเกิน [7]", "เลขเกิน ", []string{"a1", "a2", "a3"}},
	}
	for _, c := range cases {
		answer, cited := kbCitedPassages(c.answer, passages)
		ids := make([]string, 0, len(cited))
		for _, p := range cited {
			ids = append(ids, p.ArticleID)
		}
		if answer != c.want || strings.Join(ids, ",") != strings.Join(c.ids, ",") {
			t.Errorf("kbCitedPassages(%q) = %q %v, want %q %v", c.answer, answer, ids, c.want, c.ids)
		}
	}
}

func TestKBGraphSwitchDisablesRelatedAndGraphHop(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	const q = "ทำงานล่วงเวลาวันหยุดได้ค่าโอทีกี่เท่า"

	onResp := kbAsk(t, ts, client, employee, q, "")
	if len(onResp.Citations) == 0 || len(onResp.Related) == 0 {
		t.Fatalf("expected citations and related with graph on, got %+v", onResp)
	}

	askWithGraphHeader := func() kbAskResponse {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"question": q})
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/kb/ask", strings.NewReader(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", ts.URL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Obserp-KB-Graph", "0")
		req.AddCookie(employee)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body := readAllClose(t, res)
		var resp kbAskResponse
		if res.StatusCode != http.StatusOK || json.Unmarshal(body, &resp) != nil {
			t.Fatalf("graph-off header ask: %d %s", res.StatusCode, body)
		}
		return resp
	}

	hdrIgnored := askWithGraphHeader()
	if len(hdrIgnored.Citations) == 0 || len(hdrIgnored.Related) == 0 {
		t.Fatalf("X-Obserp-KB-Graph: 0 must be ignored without OBSERP_KB_EVAL=1: %+v", hdrIgnored)
	}

	rt.env.KBEval = "1"
	hdrOff := askWithGraphHeader()
	if len(hdrOff.Citations) == 0 || len(hdrOff.Related) != 0 {
		t.Fatalf("X-Obserp-KB-Graph: 0 with OBSERP_KB_EVAL=1 should keep citations and drop related: %+v", hdrOff)
	}

	rt.env.KBEval = ""
	rt.env.KBGraph = "0"
	envOff := kbAsk(t, ts, client, employee, q, "")
	if len(envOff.Citations) == 0 || len(envOff.Related) != 0 {
		t.Fatalf("OBSERP_KB_GRAPH=0 should keep citations and drop related: %+v", envOff)
	}

	// Verify kbAppendCodeHop appends an HDG-referenced permitted article without displacing [1..3].
	base := []kbPassage{
		{ArticleID: "a1", Title: "A1", Content: "ดูอำนาจอนุมัติที่ FIN-007"},
		{ArticleID: "a2", Title: "A2", Content: "B"},
		{ArticleID: "a3", Title: "A3", Content: "C"},
	}
	articles := []erpwire.Row{
		{"id": "a1", "title": "A1", "body": "x", "tags": []string{"HDG-PUR-001"}},
		{"id": "a4", "title": "FIN-007 Approval", "body": "เกิน 2,000,000 บาท", "tags": []string{"HDG-FIN-007"}},
	}
	hopped := kbAppendCodeHop(base, "ขั้นตอนขอซื้อ", articles)
	if len(hopped) != 4 || hopped[0].ArticleID != "a1" || hopped[1].ArticleID != "a2" || hopped[2].ArticleID != "a3" || hopped[3].ArticleID != "a4" {
		t.Fatalf("kbAppendCodeHop displaced or missed hop: %+v", hopped)
	}

	// Verify kbVectorTop keeps exact cosine top-3 without dropping low-lift passages and uses bodyByID <= 1600 runes.
	top := kbVectorTop([]kbHit{
		{Leg: "vector", SourceKind: kbSourceKind, SourceID: "v4", Title: "V4", Content: "chunk4", Score: 0.55},
		{Leg: "vector", SourceKind: kbSourceKind, SourceID: "v2", Title: "V2", Content: "chunk2", Score: 0.59},
		{Leg: "lexical", SourceKind: kbSourceKind, SourceID: "l1", Title: "L1", Content: "lex", Score: 9.0},
		{Leg: "vector", SourceKind: kbSourceKind, SourceID: "v1", Title: "V1", Content: "chunk1", Score: 0.60},
		{Leg: "vector", SourceKind: kbSourceKind, SourceID: "v3", Title: "V3", Content: "chunk3", Score: 0.58},
	}, kbContextArticles, map[string]string{"v1": "full policy body <= 1600", "v3": strings.Repeat("ก", 1601)})
	if len(top) != 3 || top[0].ArticleID != "v1" || top[1].ArticleID != "v2" || top[2].ArticleID != "v3" {
		t.Fatalf("kbVectorTop wrong order: %+v", top)
	}
	if top[0].Content != "full policy body <= 1600" || top[2].Content != "chunk3" {
		t.Fatalf("kbVectorTop full body vs chunk rule mismatch: %+v", top)
	}
}

func assertGraphOnKeepsMainDirectOrder(t *testing.T, rt *daemonRuntime, actor erpwire.Actor, question string) ([]kbPassage, []kbPassage) {
	t.Helper()
	reqOff := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/v2/ai/kb/ask", nil)
	reqOff.Header.Set("X-Obserp-KB-Graph", "0")
	reqOn := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/v2/ai/kb/ask", nil)
	reqOn.Header.Set("X-Obserp-KB-Graph", "1")

	off, _, _, _, _, err := rt.kbRetrieveForAsk(t.Context(), reqOff, actor, question, nil)
	if err != nil {
		t.Fatalf("kbRetrieveForAsk off %q: %v", question, err)
	}
	on, _, _, _, _, err := rt.kbRetrieveForAsk(t.Context(), reqOn, actor, question, nil)
	if err != nil {
		t.Fatalf("kbRetrieveForAsk on %q: %v", question, err)
	}
	if len(on) < len(off) {
		t.Fatalf("%q: graph-on passages (%d) fewer than graph-off (%d)", question, len(on), len(off))
	}
	offIDs := make(map[string]bool, len(off))
	for i := range off {
		offIDs[off[i].ArticleID] = true
		if on[i].ArticleID != off[i].ArticleID || on[i].Title != off[i].Title || on[i].Content != off[i].Content ||
			on[i].sim != off[i].sim || on[i].score != off[i].score || on[i].coverage != off[i].coverage || on[i].isHop {
			t.Fatalf("%q: direct passage[%d] differed between graph-off (%+v) and graph-on (%+v)", question, i, off[i], on[i])
		}
	}
	for j := len(off); j < len(on); j++ {
		if !on[j].isHop {
			t.Fatalf("%q: appended passage[%d] must have isHop=true: %+v", question, j, on[j])
		}
		if !on[j].supported {
			t.Errorf("%q: the KB tool must keep admitted hop[%d] (%s)", question, j, on[j].ArticleID)
		}
		if offIDs[on[j].ArticleID] {
			t.Fatalf("%q: appended hop[%d] duplicated direct article %s", question, j, on[j].ArticleID)
		}
		if n := utf8.RuneCountInString(on[j].Content); n == 0 || n > kbMaxHopRunes {
			t.Fatalf("%q: appended hop[%d] rune length=%d, want 1..%d", question, j, n, kbMaxHopRunes)
		}
	}
	return off, on
}

// TestKBGraphOnDirectPassagesEqualMainAndHopsOnlyAppended verifies across vector, lexical-only,
// and degraded-embedder retrieval modes that enabling the graph leaves main's direct passages
// element-for-element identical in order and content and only appends bounded hops.
func TestKBGraphOnDirectPassagesEqualMainAndHopsOnlyAppended(t *testing.T) {
	env := testEnv()
	cache := t.TempDir()
	t.Setenv("HF_HUB_CACHE", cache)
	kbHFCacheModel(t, cache, "acme/thai-listener", "whisper", "WhisperForConditionalGeneration")
	kbHFCacheModel(t, cache, "acme/doc-reader", "paddleocr_vl", "PaddleOCRVLForConditionalGeneration")
	env.KBEval = "1"
	env.AIProvider = ""
	env.AIBaseURL = ""
	env.AIModel = ""

	const mockEmbedModel = "nomic-embed-text:latest"
	var failEmbed atomic.Bool
	var promptMu sync.Mutex
	var capturedSys, capturedUser string
	var citePrimaryAndHop atomic.Bool

	vecFor := func(text string) []float32 {
		v := make([]float32, 32)
		switch {
		case strings.Contains(text, "ALP-TOP") || strings.Contains(text, "Q-PRIMARY-CODE"):
			v[0] = 1.0
		case strings.Contains(text, "BET-TARGET"):
			v[8] = 1.0
		case strings.Contains(text, "ALP-SIB-1") || strings.Contains(text, "Q-SIBLING-CODE"):
			v[2] = 0.96
			v[3] = 0.28
		case strings.Contains(text, "ALP-SIB-2"):
			v[2], v[3] = 0.85, 0.5268
		case strings.Contains(text, "ALP-SIB-3"):
			v[2], v[3] = 0.80, 0.60
		case strings.Contains(text, "GAM-FOOTER") || strings.Contains(text, "Q-FOOTER"):
			v[4] = 1.0
		case strings.Contains(text, "TAG-MAIN") || strings.Contains(text, "Q-TAG-HOP"):
			v[5] = 1.0
		case strings.Contains(text, "TAG-COMPANION"):
			v[5], v[6] = 0.50, 0.866
		default:
			v[0], v[2], v[4], v[5], v[7] = 0.20, 0.20, 0.20, 0.20, 0.9165
		}
		return v
	}

	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/embeddings":
			if failEmbed.Load() {
				http.Error(w, `{"error":"embedder paused"}`, http.StatusServiceUnavailable)
				return
			}
			var req struct {
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			vecs := make([][]float32, len(req.Input))
			for i, txt := range req.Input {
				vecs[i] = vecFor(txt)
			}
			writeOpenAIEmbeddings(w, vecs)
		case "/v1/models":
			writeOpenAIModels(w, append([]string{mockEmbedModel}, kbMLXModels...)...) // first embedder listed wins
		case "/v1/chat/completions":
			var req struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			promptMu.Lock()
			capturedSys, capturedUser = "", ""
			for _, m := range req.Messages {
				switch m.Role {
				case "system":
					capturedSys = m.Content
				case "user":
					capturedUser = m.Content
				}
			}
			promptMu.Unlock()
			ans := "คำตอบจากบทความ [1]"
			if citePrimaryAndHop.Load() {
				ans = "คำตอบจากบทความ [1] และอัตราเหมาจ่าย [4]"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": ans}}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mock.Close)
	env.MLXHost = mock.URL

	longBet := strings.Repeat("รายละเอียดค่าบริการตรวจวินิจฉัยพิเศษประจำสาขา ", 25) + " อัตราเหมาจ่าย 9,500 บาท ตาม BET-TARGET"
	synth := []erpwire.Row{
		fixtureKBArticle(51, "คู่มือส่งต่อห้องปฏิบัติการพิเศษ", "คลินิก", "ส่งต่อห้องปฏิบัติการพิเศษอย่างไร",
			"ALP-TOP ขั้นตอนส่งตรวจต้องแนบใบขอส่งตรวจจากแพทย์และดูอัตราเหมาจ่ายใน BET-001", "เฉพาะทาง", "HDG-ALP-001"),
		fixtureKBArticle(52, "รายการตรวจพื้นฐานสาขา 1", "คลินิก", "ตรวจพื้นฐานสาขา 1",
			"ALP-SIB-1 รายการตรวจทั่วไปในแผนกผู้ป่วยนอก Q-SIBLING-CODE", "งานตรวจ", "HDG-ALP-011"),
		fixtureKBArticle(53, "รายการตรวจเฉพาะทางสาขา 1", "คลินิก", "ตรวจเฉพาะทางสาขา 1",
			"ALP-SIB-2 อัตราเบิกจ่ายให้อ้างอิง BET-001", "งานตรวจ", "HDG-ALP-012"),
		fixtureKBArticle(54, "รายการตรวจเร่งด่วนสาขา 1", "คลินิก", "ตรวจเร่งด่วนสาขา 1",
			"ALP-SIB-3 เก็บสิ่งส่งตรวจส่งห้องแล็บกลางภายใน 30 นาที", "งานตรวจ", "HDG-ALP-013"),
		fixtureKBArticle(55, "ตารางอัตราค่าบริการเฉพาะทาง", "การเงิน", "อัตราค่าบริการเฉพาะทางกี่บาท",
			longBet, "เฉพาะทาง", "HDG-BET-001"),
		fixtureKBArticle(56, "แนวทางบริการส่วนหน้า", "บริการ", "บริการส่วนหน้า",
			"GAM-FOOTER การลงทะเบียนผู้ป่วย Q-FOOTER\n\nดูเพิ่มเติม ALP-013", "ลงทะเบียน", "HDG-GAM-001"),
		fixtureKBArticle(57, "ขั้นตอนปฏิบัติจุดคัดกรอง", "คุณภาพ", "คัดกรองอย่างไร",
			"TAG-MAIN จุดคัดกรองกลางตรวจวัดสัญญาณชีพ Q-TAG-HOP", "คัดกรองเฉพาะจุดZ9", "HDG-QS-051"),
		fixtureKBArticle(58, "คู่มือจุดคัดกรองเสริมภาคสนาม", "คุณภาพ", "จุดคัดกรองเสริม Q-TAG-HOP",
			"TAG-COMPANION จุดคัดกรองเสริมใช้แบบฟอร์ม Q-TAG-HOP และป้ายคัดกรองสี", "คัดกรองเฉพาะจุดZ9", "HDG-QS-052"),
	}

	rt, ts := startBoundTestDaemon(t, daemonConfig{
		Env:            env,
		DataFactoryDir: t.TempDir(),
		ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, _ map[string]http.Handler) {
			rt.memERP.mu.Lock()
			rt.memERP.tables["kb_articles"] = append(rt.memERP.tables["kb_articles"], synth...)
			rt.memERP.mu.Unlock()

			rt.rolePlans.mu.Lock()
			rt.rolePlans.plan = []datafactory.LocalRoleBackend{{
				Role:    "embedding",
				Backend: "llamacpp",
				Model:   mockEmbedModel,
			}}
			rt.rolePlans.at = time.Now()
			rt.rolePlans.mu.Unlock()
		},
	})
	kbWaitFor(t, 15*time.Second, "all published KB articles indexed with vectors", func() bool {
		if !kbAllPublishedIndexed(rt) {
			return false
		}
		rt.memERP.mu.RLock()
		defer rt.memERP.mu.RUnlock()
		embedded := map[string]bool{}
		for _, c := range rt.memERP.tables["knowledge_chunks"] {
			if stringValue(c["source_kind"]) == kbSourceKind && stringValue(c["embedding_model"]) == mockEmbedModel {
				embedded[stringValue(c["source_id"])] = true
			}
		}
		for _, row := range synth {
			if !embedded[stringValue(row["id"])] {
				return false
			}
		}
		return true
	})

	actor := mustFrontierActor(t, fixtureKBEmployeeID, fixtureOrgID, fixtureOrgName, erpwire.Member)
	queries := []string{
		"Q-PRIMARY-CODE ขั้นตอนส่งตรวจห้องปฏิบัติการพิเศษและเหมาจ่าย",
		"Q-SIBLING-CODE รายการตรวจเฉพาะทางและการเบิกจ่าย",
		"Q-FOOTER การลงทะเบียนผู้ป่วยส่วนหน้า",
		"Q-TAG-HOP จุดคัดกรอง Q-TAG-HOP",
		"พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี",
	}

	// 1. Vector mode: graph-on keeps exact main direct passages + appended hops.
	for _, q := range queries {
		off, on := assertGraphOnKeepsMainDirectOrder(t, rt, actor, q)
		if q == "Q-SIBLING-CODE รายการตรวจเฉพาะทางและการเบิกจ่าย" {
			if len(off) != 3 || !slices.ContainsFunc(on[len(off):], func(p kbPassage) bool { return p.ArticleID == stringValue(synth[4]["id"]) }) {
				t.Fatalf("expected same-series sibling hop BET-001 appended for %q: off=%+v on=%+v", q, off, on)
			}
		}
	}

	// 2. End-to-end /api/v2/ai/kb/ask sends the expected numbered passages in order.
	wantUserPrompt := func(q string, passages []kbPassage) string {
		var b strings.Builder
		b.WriteString("บทความ:\n")
		for i, p := range passages {
			fmt.Fprintf(&b, "[%d] %s\n%s\n\n", i+1, p.Title, clipSnippet(p.Content, 1600))
		}
		b.WriteString("คำถาม: ")
		b.WriteString(q)
		return b.String()
	}
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	askGraph := func(q, graph string) kbAskResponse {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"question": q})
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/kb/ask", strings.NewReader(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", ts.URL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Obserp-KB-Graph", graph)
		req.AddCookie(employee)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body := readAllClose(t, res)
		var resp kbAskResponse
		if res.StatusCode != http.StatusOK || json.Unmarshal(body, &resp) != nil {
			t.Fatalf("ask graph=%s failed: %d %s", graph, res.StatusCode, body)
		}
		return resp
	}

	askQ := "Q-PRIMARY-CODE ขั้นตอนส่งตรวจห้องปฏิบัติการพิเศษและเหมาจ่าย"
	offPassages, onPassages := assertGraphOnKeepsMainDirectOrder(t, rt, actor, askQ)
	if len(offPassages) == 0 || len(onPassages) <= len(offPassages) {
		t.Fatalf("expected direct passages and appended hop for %q: off=%d on=%d", askQ, len(offPassages), len(onPassages))
	}
	wantOffUser := wantUserPrompt(askQ, offPassages)
	offResp := askGraph(askQ, "0")
	promptMu.Lock()
	offUser := capturedUser
	promptMu.Unlock()
	if offResp.Refused || offUser != wantOffUser {
		t.Fatalf("graph-off passages mismatch:\ngotUser =%q\nwantUser=%q", offUser, wantOffUser)
	}

	noHopQ := "Q-FOOTER การลงทะเบียนผู้ป่วยส่วนหน้า"
	noHopOff, noHopOn := assertGraphOnKeepsMainDirectOrder(t, rt, actor, noHopQ)
	if len(noHopOff) == 0 || len(noHopOn) != len(noHopOff) {
		t.Fatalf("expected zero appended hops for %q: off=%d on=%d", noHopQ, len(noHopOff), len(noHopOn))
	}
	wantNoHopUser := wantUserPrompt(noHopQ, noHopOn)
	noHopResp := askGraph(noHopQ, "1")
	promptMu.Lock()
	noHopUser := capturedUser
	promptMu.Unlock()
	if noHopResp.Refused || noHopUser != wantNoHopUser {
		t.Fatalf("graph-on passages without hops mismatch:\ngotUser =%q\nwantUser=%q", noHopUser, wantNoHopUser)
	}

	citePrimaryAndHop.Store(true)
	wantOnUser := wantUserPrompt(askQ, onPassages)
	onResp := askGraph(askQ, "1")
	promptMu.Lock()
	onSys, onUser := capturedSys, capturedUser
	promptMu.Unlock()
	if !strings.Contains(onSys, kbHopFiguresPromptTH) {
		t.Fatalf("graph-on hop prompt missing kbHopFiguresPromptTH: %q", onSys)
	}
	if onResp.Refused || onUser != wantOnUser || !kbCites(onResp, stringValue(synth[0]["id"])) || !kbCites(onResp, stringValue(synth[4]["id"])) {
		t.Fatalf("graph-on passages or citations mismatch:\ngotUser =%q\nwantUser=%q\ncitations=%+v", onUser, wantOnUser, onResp.Citations)
	}

	// 3. Lexical-only mode (when embedder returns 503): direct passages still equal main byte-for-byte.
	failEmbed.Store(true)
	for _, q := range queries {
		assertGraphOnKeepsMainDirectOrder(t, rt, actor, q)
	}

	// 4. Degraded MLX embedder mode: direct passages match main under kbDegradedCoverage.
	embedPath := t.TempDir()
	rtDeg, _ := startBoundTestDaemon(t, daemonConfig{
		Env:            env,
		DataFactoryDir: t.TempDir(),
		ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, _ map[string]http.Handler) {
			rt.memERP.mu.Lock()
			rt.memERP.tables["kb_articles"] = append(rt.memERP.tables["kb_articles"], synth...)
			rt.memERP.mu.Unlock()

			rt.rolePlans.mu.Lock()
			rt.rolePlans.plan = []datafactory.LocalRoleBackend{{
				Role:    "embedding",
				Backend: "mlx",
				Model:   "mlx-community/Qwen3-Embedding-4B-4bit-DWQ",
				Path:    embedPath,
			}}
			rt.rolePlans.at = time.Now()
			rt.rolePlans.mu.Unlock()
		},
	})
	assertGraphOnKeepsMainDirectOrder(t, rtDeg, actor, "สิทธิลาพักร้อนประจำปีมีเงื่อนไขพิเศษอะไรบ้าง")
	assertGraphOnKeepsMainDirectOrder(t, rtDeg, actor, "ขั้นตอนส่งตรวจห้องปฏิบัติการพิเศษ ALP-TOP")
}

func TestKBGraphHopsMultiCodeSameSeriesSiblingAndTagFallback(t *testing.T) {
	t.Parallel()
	longBody := strings.Repeat("ระเบียบการจัดซื้อและขั้นตอนตรวจสอบเอกสารประกอบประจำปี ", 25) +
		"\n\nอำนาจอนุมัติวงเงิน 500,000 บาท ผู้อำนวยการลงนาม\n\n" +
		strings.Repeat("รายละเอียดภาคผนวกแนบท้ายระเบียบ ", 15)
	if utf8.RuneCountInString(longBody) <= kbMaxHopRunes {
		t.Fatalf("expected longBody > %d runes", kbMaxHopRunes)
	}
	articles := []erpwire.Row{
		{
			"id": "faq-hr-06", "title": "การลาเพื่อดูแลครอบครัว", "category": "ฝ่ายบุคคล",
			"tags": []string{"การลา", "HDG-FAQ-HR-06"}, "body": "ใช้สิทธิ์ตาม HR-003 และสวัสดิการใน HR-007\n\nเลขที่เอกสาร HDG-FAQ-HR-06 · สาธิต",
		},
		{
			"id": "hr-003", "title": "การลากิจ", "category": "ฝ่ายบุคคล",
			"tags": []string{"การลา", "HDG-HR-003"}, "body": "ลากิจได้ปีละ 6 วันทำงาน",
		},
		{
			"id": "hr-007", "title": "สวัสดิการค่ารักษาพยาบาล", "category": "ฝ่ายบุคคล",
			"tags": []string{"สวัสดิการ", "HDG-HR-007"}, "body": "วงเงินครอบครัว 60,000 บาทต่อปี",
		},
		{
			"id": "hr-001", "title": "การลาพักร้อนประจำปี", "category": "ฝ่ายบุคคล",
			"tags": []string{"การลา", "HDG-HR-001"}, "body": "ดูเพิ่มเติม HR-005",
		},
		{
			"id": "br2-003", "title": "ระเบียบเวรสาขา 2", "category": "ประกาศสาขา",
			"tags": []string{"เวร", "HDG-BR2-003"}, "body": "ปรับเวรตามระเบียบกลาง HR-005",
		},
		{
			"id": "hr-005", "title": "ระเบียบการจัดเวร", "category": "เฉพาะเวร",
			"tags": []string{"เวร", "HDG-HR-005"}, "body": "แลกเวรล่วงหน้า 48 ชั่วโมง",
		},
		{
			"id": "qs-006", "title": "คู่มือรหัสฉุกเฉิน", "category": "คุณภาพ",
			"tags": []string{"HDG-QS-006"}, "body": "ประกอบด้วย QS-007 QS-008 และ QS-009",
		},
		{
			"id": "qs-007", "title": "Code Red", "category": "คุณภาพ",
			"tags": []string{"HDG-QS-007"}, "body": "อัคคีภัยและเส้นทางอพยพ",
		},
		{
			"id": "qs-008", "title": "Code Grey", "category": "คุณภาพ",
			"tags": []string{"HDG-QS-008"}, "body": "เหตุทะเลาะวิวาทภายในอาคาร",
		},
		{
			"id": "qs-009", "title": "Code Pink", "category": "คุณภาพ",
			"tags": []string{"HDG-QS-009"}, "body": "มาตรการปิดทางออกเมื่อพบทารกหาย",
		},
		{
			"id": "fin-001", "title": "หมวดพัสดุทั่วไป", "category": "การเงิน",
			"tags": []string{"การเงิน", "HDG-FIN-001"}, "body": "ข้อมูลทั่วไปหมวดพัสดุ",
		},
		{
			"id": "fin-002", "title": "ขั้นตอนขออนุมัติวงเงิน", "category": "การเงิน",
			"tags": []string{"การเงิน", "HDG-FIN-002"}, "body": "รายละเอียดผู้มีอำนาจลงนามให้ตรวจสอบใน FIN-007",
		},
		{
			"id": "fin-007", "title": "ตารางอำนาจอนุมัติ", "category": "การเงิน",
			"tags": []string{"การเงิน", "HDG-FIN-007"}, "body": longBody,
		},
		{
			"id": "qs-010", "title": "Code Blue", "category": "คุณภาพ",
			"tags": []string{"Code Blue", "HDG-QS-010"}, "body": "ทีมช่วยฟื้นคืนชีพมาตรฐาน",
		},
		{
			"id": "br2-001", "title": "ทีม Code Blue สาขา 2", "category": "ประกาศสาขา",
			"tags": []string{"Code Blue", "สาขา 2", "HDG-BR2-001"}, "body": "สาขา 2 เรียกแพทย์เวร ER และอายุรแพทย์",
		},
	}

	// 1. Multi-code primary article (FAQ-HR-06 -> HR-003 + HR-007) appends both hops as isHop=true.
	p1 := []kbPassage{{ArticleID: "faq-hr-06", Title: "FAQ-HR-06", Content: stringValue(articles[0]["body"]), sim: 0.78}}
	g1 := kbAppendGraphHops(p1, "ลูกป่วยใช้สิทธิ์อะไร", []string{"ลูกป่วย", "สิทธิ์"}, map[string]float64{"ลูกป่วย": 2, "สิทธิ์": 1}, articles)
	if len(g1) != 3 || g1[0].isHop || !g1[1].isHop || !g1[2].isHop || g1[1].ArticleID != "hr-003" || g1[2].ArticleID != "hr-007" {
		t.Fatalf("multi-code hop failed: %+v", g1)
	}
	// If HR-003 is already in direct passages, 2-ref FAQ-HR-06 still appends HR-007.
	p1b := append(slices.Clone(p1), kbPassage{ArticleID: "hr-003", Title: "HR-003", Content: stringValue(articles[1]["body"]), sim: 0.70})
	g1b := kbAppendGraphHops(p1b, "ลูกป่วย", []string{"ลูกป่วย"}, map[string]float64{"ลูกป่วย": 2}, articles)
	if !slices.ContainsFunc(g1b, func(p kbPassage) bool { return p.ArticleID == "hr-007" && p.isHop }) {
		t.Fatalf("expected 2-ref primary article to still append remaining HR-007 hop: %+v", g1b)
	}

	// 2. Same-series sibling in passages[1] appends explicit code target even when primary sim < 0.55 and cov=0; capped & chunk-selected.
	sibBase := []kbPassage{
		{ArticleID: "fin-001", Title: "FIN-001", Content: stringValue(articles[10]["body"]), sim: 0.52},
		{ArticleID: "fin-002", Title: "FIN-002", Content: stringValue(articles[11]["body"]), sim: 0.51},
	}
	sibGot := kbAppendGraphHops(sibBase, "เบิกค่าใช้จ่าย", []string{"อำนาจ", "อนุมัติ", "500,000"}, map[string]float64{"อำนาจ": 2, "อนุมัติ": 2, "500,000": 3}, articles)
	if len(sibGot) != 3 || sibGot[2].ArticleID != "fin-007" || !sibGot[2].isHop {
		t.Fatalf("expected same-series sibling hop FIN-007 appended at [2]: %+v", sibGot)
	}
	if n := utf8.RuneCountInString(sibGot[2].Content); n == 0 || n > kbMaxHopRunes || !strings.Contains(sibGot[2].Content, "500,000 บาท") {
		t.Fatalf("hop content not capped or missed key chunk: runes=%d content=%q", n, sibGot[2].Content)
	}

	// 3. Cross-series secondary passage (BR2-003) and footer "ดูเพิ่มเติม" keep unsupported HR-005 gated out.
	crossBase := []kbPassage{
		{ArticleID: "hr-001", Title: "HR-001", Content: stringValue(articles[3]["body"]), sim: 0.65},
		{ArticleID: "br2-003", Title: "BR2-003", Content: stringValue(articles[4]["body"]), sim: 0.60},
	}
	crossGot := kbAppendGraphHops(crossBase, "ไปเที่ยวต่างประเทศ", []string{"เที่ยว", "ต่างประเทศ"}, map[string]float64{"เที่ยว": 2, "ต่างประเทศ": 2}, articles)
	if slices.ContainsFunc(crossGot, func(p kbPassage) bool { return p.ArticleID == "hr-005" }) {
		t.Fatalf("footer/cross-series HR-005 leaked without support: %+v", crossGot)
	}

	// 4. >=3-code catalog (QS-006) with QS-009 already direct gates out unsupported QS-007/QS-008.
	catBase := []kbPassage{
		{ArticleID: "qs-006", Title: "QS-006", Content: stringValue(articles[6]["body"]), sim: 0.78},
		{ArticleID: "qs-009", Title: "QS-009", Content: stringValue(articles[9]["body"]), sim: 0.75},
	}
	catGot := kbAppendGraphHops(catBase, "ทารกหายทำอย่างไร", []string{"ทารก", "หาย"}, map[string]float64{"ทารก": 2, "หาย": 2}, articles)
	for _, blocked := range []string{"qs-007", "qs-008"} {
		if slices.ContainsFunc(catGot, func(p kbPassage) bool { return p.ArticleID == blocked }) {
			t.Fatalf("catalog sibling %s leaked when QS-009 was already direct: %+v", blocked, catGot)
		}
	}

	// 5. Rare shared-tag fallback activates when sim >= 0.55 and stays off when sim < 0.55.
	tagTerms := kbQueryTerms("ทีม Code Blue สาขา 2 มีใครบ้าง")
	tagWeights := map[string]float64{}
	for _, tm := range tagTerms {
		tagWeights[tm] = 1
	}
	tagBaseHigh := []kbPassage{{ArticleID: "qs-010", Title: "Code Blue", Content: "ทีมช่วยฟื้นคืนชีพมาตรฐาน", sim: 0.72}}
	if got := kbAppendGraphHops(tagBaseHigh, "ทีม Code Blue สาขา 2", tagTerms, tagWeights, articles); !slices.ContainsFunc(got, func(p kbPassage) bool { return p.ArticleID == "br2-001" && p.isHop }) {
		t.Fatalf("rare shared-tag fallback missed br2-001: %+v", got)
	}
	tagBaseLow := []kbPassage{{ArticleID: "qs-010", Title: "Code Blue", Content: "ทีมช่วยฟื้นคืนชีพมาตรฐาน", sim: 0.50}}
	if got := kbAppendGraphHops(tagBaseLow, "ทีม Code Blue สาขา 2", tagTerms, tagWeights, articles); len(got) != 1 {
		t.Fatalf("rare shared-tag fallback should not run below 0.55 vector score: %+v", got)
	}

	// 6. Article tagged with two HDG- codes is still reachable as a hop by its second code.
	dualArticles := append(slices.Clone(articles), erpwire.Row{
		"id": "fin-dual", "title": "ระเบียบเบิกจ่ายคู่ขนาน", "category": "การเงิน",
		"tags": []string{"HDG-FIN-091", "HDG-FIN-C09"}, "body": "ขั้นตอนเบิกจ่ายตามรหัสเอกสารที่สอง",
	})
	dualBase := []kbPassage{{ArticleID: "fin-001", Title: "FIN-001", Content: "รายละเอียดเพิ่มเติมให้อ้างอิง FIN-C09", sim: 0.70}}
	dualGot := kbAppendGraphHops(dualBase, "เบิกจ่าย", []string{"เบิกจ่าย"}, map[string]float64{"เบิกจ่าย": 1}, dualArticles)
	if len(dualGot) != 2 || dualGot[1].ArticleID != "fin-dual" || !dualGot[1].isHop {
		t.Fatalf("second HDG- tag FIN-C09 did not resolve hop fin-dual: %+v", dualGot)
	}
}

// The general assistant search (chat's search_knowledge_rag) reads published KB articles too,
// within the same audience rules as the knowledge assistant.
func TestGeneralRAGSearchReadsKBArticlesWithinAudience(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	kbAsk(t, ts, client, employee, "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", "") // indexes the articles
	search := func(q string) ragSearchResult {
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/rag/search?limit=12&q="+url.QueryEscape(q), nil, employee)
		var out ragSearchResult
		if body := readAllClose(t, res); res.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil {
			t.Fatalf("rag search %q: %d %s", q, res.StatusCode, body)
		}
		return out
	}
	has := func(r ragSearchResult, id string) bool {
		for _, h := range r.Hits {
			if h.SourceKind == kbSourceKind && h.SourceID == id {
				return true
			}
		}
		return false
	}
	if r := search("ลาป่วย ใบรับรองแพทย์"); !has(r, kbArticleID(2)) {
		t.Fatalf("general search missed the sick-leave article: %+v", r.Hits)
	}
	if r := search("โครงสร้างเงินเดือนผู้บริหาร กระบอกเงินเดือน"); has(r, kbArticleID(15)) {
		t.Fatalf("employee outside its audience found the restricted salary article: %+v", r.Hits)
	}
}

type syncedLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncedLogBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncedLogBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func (s *syncedLogBuffer) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf.Reset()
}

func TestKBAskDeterministicTemperatureZeroAndRetrievalDebugLog(t *testing.T) {
	env := testEnv()
	cache := t.TempDir()
	t.Setenv("HF_HUB_CACHE", cache)
	kbHFCacheModel(t, cache, "acme/thai-listener", "whisper", "WhisperForConditionalGeneration")
	kbHFCacheModel(t, cache, "acme/doc-reader", "paddleocr_vl", "PaddleOCRVLForConditionalGeneration")
	env.AIProvider = ""
	env.AIBaseURL = ""
	env.AIModel = ""

	var logs syncedLogBuffer
	prevOut := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(prevOut) })

	const mockEmbedModel = "nomic-embed-text:latest"
	var failEmbed atomic.Bool
	var callSeq atomic.Int64
	var reqMu sync.Mutex
	type chatCall struct {
		temp    float64
		hasSeed bool
	}
	var calls []chatCall

	vecFor := func(text string) []float32 {
		v := make([]float32, 32)
		switch {
		case strings.Contains(text, "DET-PRIM") || strings.Contains(text, "Q-DET-TEMP"):
			v[0] = 1.0
		case strings.Contains(text, "DET-HOP"):
			v[1] = 1.0
		default:
			v[2] = 1.0
		}
		return v
	}

	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/embeddings":
			if failEmbed.Load() {
				http.Error(w, `{"error":"embedder paused"}`, http.StatusServiceUnavailable)
				return
			}
			var req struct {
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			vecs := make([][]float32, len(req.Input))
			for i, txt := range req.Input {
				vecs[i] = vecFor(txt)
			}
			writeOpenAIEmbeddings(w, vecs)
		case "/v1/models":
			writeOpenAIModels(w, append([]string{mockEmbedModel}, kbMLXModels...)...) // first embedder listed wins
		case "/v1/chat/completions":
			var raw map[string]any
			if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			temp, _ := raw["temperature"].(float64)
			_, hasSeed := raw["seed"]
			reqMu.Lock()
			calls = append(calls, chatCall{temp: temp, hasSeed: hasSeed})
			reqMu.Unlock()
			n := callSeq.Add(1)
			ans := "สิทธิ์เบิกค่าเดินทางภายในประเทศ 1,200 บาทต่อวัน [1][2]"
			if temp != 0 {
				ans = fmt.Sprintf("sampled-%d %s", n, ans)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": ans}}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mock.Close)
	env.MLXHost = mock.URL

	primTitle := "SECRET_TITLE_ALPHA ค่าเดินทางในประเทศ"
	primBody := "SECRET_BODY_ALPHA เบิกจ่ายตามเกณฑ์และอ้างอิง DET-002 DET-PRIM"
	hopTitle := "SECRET_TITLE_BETA เกณฑ์เบิกค่าที่พัก"
	hopBody := "SECRET_BODY_BETA ค้างคืนวันละ 1,200 บาท DET-HOP"
	synth := []erpwire.Row{
		fixtureKBArticle(71, primTitle, "การเงิน", "Q-DET-TEMP", primBody, "เดินทาง", "HDG-DET-001"),
		fixtureKBArticle(72, hopTitle, "การเงิน", "เกณฑ์ค้างคืน", hopBody, "ที่พัก", "HDG-DET-002"),
	}

	rt, ts := startBoundTestDaemon(t, daemonConfig{
		Env:            env,
		DataFactoryDir: t.TempDir(),
		ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, _ map[string]http.Handler) {
			rt.memERP.mu.Lock()
			rt.memERP.tables["kb_articles"] = append(rt.memERP.tables["kb_articles"], synth...)
			rt.memERP.mu.Unlock()

			rt.rolePlans.mu.Lock()
			rt.rolePlans.plan = []datafactory.LocalRoleBackend{{
				Role:    "embedding",
				Backend: "llamacpp",
				Model:   mockEmbedModel,
			}}
			rt.rolePlans.at = time.Now()
			rt.rolePlans.mu.Unlock()
		},
	})
	kbWaitFor(t, 15*time.Second, "synthetic articles indexed with vectors", func() bool {
		if !kbAllPublishedIndexed(rt) {
			return false
		}
		rt.memERP.mu.RLock()
		defer rt.memERP.mu.RUnlock()
		embedded := map[string]bool{}
		for _, c := range rt.memERP.tables["knowledge_chunks"] {
			if stringValue(c["source_kind"]) == kbSourceKind && stringValue(c["embedding_model"]) == mockEmbedModel {
				embedded[stringValue(c["source_id"])] = true
			}
		}
		return embedded[stringValue(synth[0]["id"])] && embedded[stringValue(synth[1]["id"])]
	})

	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	const secretQuestion = "Q-DET-TEMP SECRET_QUESTION_TEXT ขอทราบค่าเบิก"

	// 1. Without OBSERP_KB_EVAL=1: no retrieval log is emitted, answer still runs at temperature 0.
	rt.env.KBEval = ""
	logs.Reset()
	noDebugResp := kbAsk(t, ts, client, employee, secretQuestion, "")
	if noDebugResp.Refused || noDebugResp.AnswerSource != "model" {
		t.Fatalf("unexpected KB answer without debug flag: %+v", noDebugResp)
	}
	if got := logs.String(); strings.Contains(got, "obserpd kb/ask retrieve:") {
		t.Fatalf("retrieval log leaked when OBSERP_KB_EVAL is unset:\n%s", got)
	}

	// 2. With OBSERP_KB_EVAL=1: same ask sent twice with same retrieved passages returns identical answer text at temperature 0 (no seed),
	// and logs article ids in order, scores, legs (vector/hop), and embedded=true with zero question, passage, or user text.
	rt.env.KBEval = "1"
	logs.Reset()
	reqMu.Lock()
	calls = nil
	reqMu.Unlock()
	r1 := kbAsk(t, ts, client, employee, secretQuestion, "")
	r2 := kbAsk(t, ts, client, employee, secretQuestion, "")
	if r1.Refused || r2.Refused || r1.Answer != r2.Answer || r1.Answer == "" {
		t.Fatalf("repeated same ask with same passages did not return identical deterministic answer: r1=%+v r2=%+v", r1, r2)
	}
	reqMu.Lock()
	recordedCalls := slices.Clone(calls)
	reqMu.Unlock()
	if len(recordedCalls) != 2 || recordedCalls[0].temp != 0 || recordedCalls[1].temp != 0 || recordedCalls[0].hasSeed || recordedCalls[1].hasSeed {
		t.Fatalf("expected temperature=0 with no seed for KB answers, got %+v", recordedCalls)
	}
	vecLog := logs.String()
	wantID0 := stringValue(synth[0]["id"])
	wantID1 := stringValue(synth[1]["id"])
	wantVecPrefix := fmt.Sprintf("obserpd kb/ask retrieve: embedded=true passages=[%s:vector:", wantID0)
	wantHopToken := fmt.Sprintf(" %s:hop:0.000000", wantID1)
	if !strings.Contains(vecLog, wantVecPrefix) || !strings.Contains(vecLog, wantHopToken) {
		t.Fatalf("missing ordered vector+hop retrieval log line (%q / %q) in:\n%s", wantVecPrefix, wantHopToken, vecLog)
	}
	for _, forbidden := range []string{secretQuestion, "SECRET_QUESTION_TEXT", primTitle, primBody, hopTitle, hopBody, fixtureKBEmployeeEmail, fixtureKBEmployeeID, fixtureOrgID} {
		if strings.Contains(vecLog, forbidden) {
			t.Fatalf("retrieval log leaked forbidden text/identifier %q:\n%s", forbidden, vecLog)
		}
	}

	// 3. Lexical-only ask (embedder down): logs embedded=false and text leg with no question or article text.
	failEmbed.Store(true)
	logs.Reset()
	const lexQuestion = "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี"
	lexResp := kbAsk(t, ts, client, employee, lexQuestion, "")
	if lexResp.Refused {
		t.Fatalf("lexical ask unexpected refusal: %+v", lexResp)
	}
	lexLog := logs.String()
	wantTextPrefix := fmt.Sprintf("obserpd kb/ask retrieve: embedded=false passages=[%s:text:", kbArticleID(1))
	if !strings.Contains(lexLog, wantTextPrefix) {
		t.Fatalf("missing lexical embedded=false text-leg log line (%q) in:\n%s", wantTextPrefix, lexLog)
	}
	if strings.Contains(lexLog, lexQuestion) || strings.Contains(lexLog, "ลาพักร้อน") {
		t.Fatalf("lexical retrieval log leaked question or article text:\n%s", lexLog)
	}

	// 4. Non-KB callers of callLocalAITextBudgeted still keep temperature 0.3 on the OpenAI protocol.
	reqMu.Lock()
	calls = nil
	reqMu.Unlock()
	if _, err := rt.callLocalAITextBudgeted(t.Context(), localAIBackend{Provider: "mlx", Protocol: "openai", Origin: mock.URL}, kbMLXChatModel, "sys", "usr", 200); err != nil {
		t.Fatalf("callLocalAITextBudgeted openai: %v", err)
	}
	reqMu.Lock()
	budgetedCalls := slices.Clone(calls)
	reqMu.Unlock()
	if len(budgetedCalls) != 1 || budgetedCalls[0].temp != 0.3 {
		t.Fatalf("expected non-KB callLocalAITextBudgeted temperature=0.3, got %+v", budgetedCalls)
	}
}

func TestKBAppendRelatedHopSetsHopLeg(t *testing.T) {
	t.Parallel()
	articles := []erpwire.Row{
		{"id": "a1", "title": "A1", "body": "one", "tags": []any{"shared"}, "category": "c"},
		{"id": "a2", "title": "A2", "body": "two", "tags": []any{"shared"}, "category": "c"},
	}
	out := kbAppendRelatedHop([]kbPassage{{ArticleID: "a1", Title: "A1", Content: "one", leg: "vector"}}, articles)
	if len(out) != 2 || out[1].ArticleID != "a2" || out[1].leg != "hop" || !out[1].isHop {
		t.Fatalf("related hop must append a2 with leg hop: %+v", out)
	}
}

// A follow-up in the same conversation ("แล้ว…") is retrieved with the question before it (AU2, item 271);
// a new topic in that conversation still cites its own article first.
func TestKBAskFollowUpKeepsThePreviousQuestion(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	leave := regexp.MustCompile(`ลาพักร้อน|ลาพักผ่อน`)

	first := kbAsk(t, ts, client, employee, "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", "")
	if len(first.Citations) == 0 || !leave.MatchString(first.Citations[0].Title+" "+first.Citations[0].Snippet) {
		t.Fatalf("first question not answered from the leave article: %+v", first)
	}
	// The topic survives a chain of follow-ups that never name it (AU2c, item 271).
	for i, q := range []string{"แล้วถ้าเป็นพนักงานใหม่ล่ะ", "แล้วปีถัดไปล่ะ", "แล้วถ้าลาไม่หมดล่ะ"} {
		follow := kbAsk(t, ts, client, employee, q, first.ConversationID)
		if follow.Refused || len(follow.Citations) == 0 || follow.Citations[0].ArticleID != first.Citations[0].ArticleID {
			t.Fatalf("follow-up %d %q lost the topic: %+v", i+1, q, follow)
		}
	}
	other := kbAsk(t, ts, client, employee, "เชื่อมต่อ Wi-Fi หรือ VPN ของบริษัทอย่างไร", first.ConversationID)
	if len(other.Citations) == 0 || !regexp.MustCompile(`(?i)wi-?fi|vpn`).MatchString(other.Citations[0].Title+" "+other.Citations[0].Snippet) {
		t.Fatalf("new topic in the same conversation cited %+v", other.Citations)
	}
}

// Two conversations asked in turn: each follow-up carries its own conversation's topic, never the other
// one's or that of the conversation asked in last (AU2c round 3, item 271). A new case is a new row.
func TestKBAskFollowUpStaysInItsOwnConversation(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	topics := map[string]*regexp.Regexp{"leave": regexp.MustCompile(`ลาพักร้อน|ลาพักผ่อน`), "wifi": regexp.MustCompile(`(?i)wi-?fi|vpn`)}
	cites := func(res kbAskResponse, topic string) bool {
		return !res.Refused && len(res.Citations) > 0 && topics[topic].MatchString(res.Citations[0].Title+" "+res.Citations[0].Snippet)
	}
	steps := []struct{ conv, q, topic string }{
		{"A", "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", "leave"},
		{"B", "เชื่อมต่อ Wi-Fi หรือ VPN ของบริษัทอย่างไร", "wifi"},
		{"A", "แล้วถ้าเป็นพนักงานใหม่ล่ะ", "leave"},
		{"B", "แล้วถ้าใช้ไม่ได้ล่ะ", "wifi"},
		{"A", "แล้วปีถัดไปล่ะ", "leave"},
		{"B", "แล้วต้องทำอย่างไรต่อ", "wifi"},
		{"B", "แล้วถ้าเป็นพนักงานใหม่ล่ะ", "wifi"}, // A's words, asked in B
		{"A", "แล้วถ้าลาไม่หมดล่ะ", "leave"},
	}
	ids := map[string]string{}
	for i, s := range steps {
		res := kbAsk(t, ts, client, employee, s.q, ids[s.conv])
		if ids[s.conv] == "" {
			ids[s.conv] = res.ConversationID
		}
		if res.ConversationID != ids[s.conv] || !cites(res, s.topic) {
			t.Fatalf("step %d in %s %q: want conversation %s citing the %s article first, got %s %+v", i+1, s.conv, s.q, ids[s.conv], s.topic, res.ConversationID, res.Citations)
		}
	}
	// Must still pass: a question outside any conversation carries no conversation's topic, neither that of
	// A (asked in last) nor B's, whichever conversation's follow-up words it uses (AU2c round 4). Each row
	// cites neither article on its own terms. A new case is a new row.
	for _, q := range []string{"แล้วถ้าเป็นพนักงานใหม่ล่ะ", "แล้วถ้าใช้ไม่ได้ล่ะ", "แล้วต้องทำอย่างไรต่อ"} {
		res := kbAsk(t, ts, client, employee, q, "")
		for topic := range topics {
			if cites(res, topic) {
				t.Fatalf("a new conversation %q carried the %s topic: %+v", q, topic, res.Citations)
			}
		}
	}
}

// A long earlier question must not crowd the new question's own terms out of retrieval (AU2c, item 271).
func TestKBAskFollowUpKeepsTheNewQuestionsOwnTerms(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	long := "พนักงานประจำมีสิทธิ์ลาพักร้อนประจำปีกี่วัน สะสมวันลาข้ามปีได้ไหม ต้องยื่นใบลาล่วงหน้ากี่วัน หัวหน้าอนุมัติผ่านระบบอย่างไร " +
		"ลาป่วยต้องมีใบรับรองแพทย์หรือไม่ ลากิจได้กี่วัน ลาคลอดได้ค่าจ้างไหม พนักงานทดลองงานลาได้หรือเปล่า"
	if n := len(tokenizeRAGTerms(long)); n < ragMaxQueryTerms {
		t.Fatalf("precondition: the long question has %d terms, want at least %d", n, ragMaxQueryTerms)
	}
	first := kbAsk(t, ts, client, employee, long, "")
	other := kbAsk(t, ts, client, employee, "เชื่อมต่อ Wi-Fi หรือ VPN ของบริษัทอย่างไร", first.ConversationID)
	if len(other.Citations) == 0 || !regexp.MustCompile(`(?i)wi-?fi|vpn`).MatchString(other.Citations[0].Title+" "+other.Citations[0].Snippet) {
		t.Fatalf("the new question's own terms were crowded out: %+v", other.Citations)
	}
}

// Carried terms come after the question's own, never replace them, and stop at kbMaxCarriedTerms.
func TestKBAskTermsKeepOwnTermsAndCapTheCarry(t *testing.T) {
	t.Parallel()
	own := kbQueryTerms("เชื่อมต่อ Wi-Fi หรือ VPN ของบริษัทอย่างไร")
	carry := kbQueryTerms("พนักงานประจำมีสิทธิ์ลาพักร้อนประจำปีกี่วัน สะสมวันลาข้ามปีได้ไหม ต้องยื่นใบลาล่วงหน้ากี่วัน")
	terms, carried := kbAskTerms("เชื่อมต่อ Wi-Fi หรือ VPN ของบริษัทอย่างไร", carry)
	if !slices.Equal(terms[:len(own)], own) || len(carried) != kbMaxCarriedTerms || len(terms) != len(own)+len(carried) {
		t.Fatalf("own %q carry %q: terms %q carried %q", own, carry, terms, carried)
	}
	for _, c := range carried {
		if slices.Contains(own, c) {
			t.Fatalf("carried %q repeats an own term", c)
		}
	}
}
