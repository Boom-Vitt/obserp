package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestKBPostgresHTTPProof runs the knowledge assistant against the real schema:
// audience row security, published-only indexing through the chunk triggers,
// refusal, history and feedback across a daemon restart. It needs a bundle whose
// postgres/migrations holds this branch's db/migrations.
func TestKBPostgresHTTPProof(t *testing.T) {
	t.Parallel()
	env := testEnv()
	bundleDir := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	if os.Getenv("OBSERP_PG_BIN") == "" || bundleDir == "" {
		t.Skip("set OBSERP_PG_BIN and OBSERP_NATIVE_TEST_BUNDLE to run the KB PostgreSQL proof")
	}
	layout, err := bundle.Discover(bundleDir)
	if err != nil || layout.Postgres == "" {
		t.Skipf("bundle %q lacks portable Postgres: %v", bundleDir, err)
	}
	tdb := useTestDatabase(t)
	env.PublicOrigin = ""
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"
	kbNoModel(t, env)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	admin, err := pgxpool.New(ctx, tdb.adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`UPDATE private.authentication_policy SET totp_required = false WHERE singleton`)

	org := uuid.NewString()
	password := "KB-PG-Proof-2026!"
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO public.organizations (id, name, slug) VALUES ($1::uuid, 'KB Proof', $2)`, org, "kb-proof-"+org[:8])
	users := map[string]string{"owner": uuid.NewString(), "member": uuid.NewString(), "accountant": uuid.NewString()}
	for role, id := range users {
		exec(`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			VALUES ($1::uuid, $2, $3, now(), '{"segment":"business"}'::jsonb)`, id, role+"@kb.test", hash)
		exec(`INSERT INTO public.memberships (org_id, user_id, role) VALUES ($1::uuid, $2::uuid, $3::public.role_enum)`, org, id, role)
	}
	leave, salary, draft := uuid.NewString(), uuid.NewString(), uuid.NewString()
	exec(`INSERT INTO public.kb_articles (id, org_id, title, category, body, status, audience_roles, suggested_question) VALUES
		($1::uuid, $4::uuid, 'นโยบายการลาพักร้อน', 'ฝ่ายบุคคล', 'พนักงานที่ทำงานครบ 1 ปี มีสิทธิ์ลาพักร้อนได้ปีละ 10 วันทำงาน', 'published', '{}', 'ลาพักร้อนได้กี่วัน'),
		($2::uuid, $4::uuid, 'โครงสร้างเงินเดือนผู้บริหาร', 'ฝ่ายบุคคล', 'กระบอกเงินเดือนผู้บริหาร M1 อยู่ที่ 80,000-120,000 บาท', 'published', '{accountant}', null),
		($3::uuid, $4::uuid, 'ร่าง: ทำงานจากที่บ้าน', 'ฝ่ายบุคคล', 'ร่างนโยบายทำงานจากที่บ้านสัปดาห์ละ 2 วัน', 'draft', '{}', null)`, leave, salary, draft, org)

	// One graph edge (shared tag) from the open leave article to the restricted salary article.
	exec(`UPDATE public.kb_articles SET tags = '{สิทธิ์พนักงาน}' WHERE id IN ($1::uuid, $2::uuid)`, leave, salary)

	start := func() (*daemonRuntime, *httptest.Server) {
		rt, err := buildDaemon(ctx, tdb.config(daemonConfig{Env: env, CookieMasterKey: testDaemonKey(72)}), "")
		if err != nil {
			t.Fatalf("buildDaemon: %v", err)
		}
		return rt, httptest.NewServer(rt.server)
	}
	rt, ts := start()
	client := &http.Client{Timeout: 30 * time.Second}
	login := func(role string) *http.Cookie {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": role + "@kb.test", "password": password}, nil)
		body := readAllClose(t, res)
		cookie := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != http.StatusOK || cookie == nil {
			t.Fatalf("login %s: %d %s", role, res.StatusCode, body)
		}
		return cookie
	}
	chunks := func(id string) (n int) {
		t.Helper()
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM public.knowledge_chunks WHERE source_kind = 'kb_article' AND source_id = $1::uuid`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	member := login("member")

	first := kbAsk(t, ts, client, member, "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", "")
	if first.Refused || !kbCites(first, leave) || chunks(leave) == 0 {
		t.Fatalf("member should get the leave article cited: %+v chunks=%d", first, chunks(leave))
	}
	if chunks(draft) != 0 {
		t.Fatal("a draft article was indexed")
	}
	for _, r := range first.Related {
		if r.ArticleID == salary || r.ArticleID == draft {
			t.Fatalf("related leaked an article the member may not read: %+v", first.Related)
		}
	}
	if resp := kbAsk(t, ts, client, member, "กระบอกเงินเดือนผู้บริหาร M1 เท่าไร", first.ConversationID); !resp.Refused || len(resp.Citations) != 0 {
		t.Fatalf("restricted article reached a member: %+v", resp)
	}
	if res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/kb/articles/"+salary, nil, member); res.StatusCode != http.StatusNotFound {
		t.Fatalf("member fetched the restricted article: %d", res.StatusCode)
	}
	accountant := login("accountant")
	if resp := kbAsk(t, ts, client, accountant, "กระบอกเงินเดือนผู้บริหาร M1 เท่าไร", ""); resp.Refused || !kbCites(resp, salary) ||
		len(resp.Related) != 1 || resp.Related[0].ArticleID != leave || resp.Related[0].Relation != "tag:สิทธิ์พนักงาน" {
		t.Fatalf("accountant should get the restricted article and its tag-linked neighbour: %+v", resp)
	}
	// The member's index pass could not see the restricted article; its chunks still never reach the member.
	if resp := kbAsk(t, ts, client, member, "กระบอกเงินเดือนผู้บริหาร M1 เท่าไร", ""); !resp.Refused {
		t.Fatalf("indexed restricted chunks reached a member: %+v", resp)
	}

	// Archive drops the chunks (trigger), republish with new text indexes again.
	exec(`UPDATE public.kb_articles SET status = 'archived' WHERE id = $1::uuid`, leave)
	if chunks(leave) != 0 {
		t.Fatal("archiving left chunks")
	}
	if resp := kbAsk(t, ts, client, member, "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", ""); !resp.Refused {
		t.Fatalf("archived article still answers: %+v", resp)
	}
	exec(`UPDATE public.kb_articles SET status = 'published', body = 'พนักงานมีสิทธิ์ลาพักร้อนได้ปีละ 12 วันทำงานตั้งแต่ปีแรก' WHERE id = $1::uuid`, leave)
	if resp := kbAsk(t, ts, client, member, "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", ""); resp.Refused || !strings.Contains(resp.Answer, "12 วันทำงาน") {
		t.Fatalf("republished article not re-indexed: %+v", resp)
	}

	for _, helpful := range []bool{false, true} {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/kb/feedback", map[string]any{"message_id": first.MessageID, "helpful": helpful}, member)
		if body := readAllClose(t, res); res.StatusCode != http.StatusNoContent {
			t.Fatalf("feedback: %d %s", res.StatusCode, body)
		}
	}
	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/suggestions", nil, member)
	if body := string(readAllClose(t, res)); res.StatusCode != 200 || !strings.Contains(body, leave) || strings.Contains(body, salary) || strings.Contains(body, draft) {
		t.Fatalf("member suggestions: %d %s", res.StatusCode, body)
	}

	// History and feedback survive a daemon restart.
	ts.Close()
	rt.Close()
	rt, ts = start()
	defer rt.Close()
	defer ts.Close()
	member = login("member")
	res = doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations/"+first.ConversationID, nil, member)
	body := string(readAllClose(t, res))
	if res.StatusCode != 200 || strings.Count(body, `"role":"user"`) != 2 || strings.Count(body, `"role":"assistant"`) != 2 ||
		!strings.Contains(body, first.MessageID) || strings.Index(body, "ลาพักร้อนกี่วัน") > strings.Index(body, "กระบอกเงินเดือน") {
		t.Fatalf("history after restart: %d %s", res.StatusCode, body)
	}
	var helpful bool
	var rows int
	if err := admin.QueryRow(ctx, `SELECT count(*), bool_and(helpful) FROM public.kb_message_feedback WHERE message_id = $1::uuid`, first.MessageID).Scan(&rows, &helpful); err != nil || rows != 1 || !helpful {
		t.Fatalf("feedback rows=%d helpful=%v err=%v", rows, helpful, err)
	}
	if res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations/"+first.ConversationID, nil, login("accountant")); res.StatusCode != http.StatusNotFound {
		t.Fatalf("another member read the conversation: %d", res.StatusCode)
	}
	if got := kbListConversations(t, ts, client, member, ""); len(got) != 4 || got[len(got)-1].ConversationID != first.ConversationID || got[0].UpdatedAt < got[len(got)-1].UpdatedAt {
		t.Fatalf("member conversations: %+v", got)
	}
	accountantList := kbListConversations(t, ts, client, login("accountant"), "")
	if len(accountantList) != 1 || accountantList[0].ConversationID == first.ConversationID {
		t.Fatalf("accountant conversations: %+v", accountantList)
	}

	// Deleting a thread: only its owner can, and the foreign keys take its messages and feedback,
	// which members cannot delete themselves.
	deleteConv := func(cookie *http.Cookie) int {
		res := doSameOriginReq(t, client, http.MethodDelete, ts.URL, "/api/v2/ai/kb/conversations/"+first.ConversationID, nil, cookie)
		readAllClose(t, res)
		return res.StatusCode
	}
	if got := deleteConv(login("accountant")); got != http.StatusNotFound {
		t.Fatalf("another member deleted the conversation: %d", got)
	}
	if got := deleteConv(member); got != http.StatusNoContent {
		t.Fatalf("delete own conversation: %d", got)
	}
	var left int
	if err := admin.QueryRow(ctx, `SELECT (SELECT count(*) FROM public.kb_conversations WHERE id = $1::uuid)
		+ (SELECT count(*) FROM public.kb_messages WHERE conversation_id = $1::uuid)
		+ (SELECT count(*) FROM public.kb_message_feedback WHERE message_id = $2::uuid)`, first.ConversationID, first.MessageID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("rows left after delete: %d err=%v", left, err)
	}
	if got := kbListConversations(t, ts, client, member, ""); len(got) != 3 || slices.ContainsFunc(got, func(c kbConversationSummary) bool { return c.ConversationID == first.ConversationID }) {
		t.Fatalf("member conversations after delete: %+v", got)
	}

	// Past the old 2,000-article read (no ORDER BY: id order under the app role, else heap or newest first):
	// an old hit written first and its tag neighbour written last, both with the highest ids, 2,100
	// published articles apart, so any of those orders drops at least one of them.
	dental, clinic := "ffffffff-ffff-4fff-8fff-000000000001", "ffffffff-ffff-4fff-8fff-000000000002"
	exec(`INSERT INTO public.kb_articles (id, org_id, title, category, body, status, tags, updated_at) VALUES
		($1::uuid, $2::uuid, 'สวัสดิการทันตกรรม', 'สวัสดิการ', 'พนักงานเบิกค่าทันตกรรมได้ปีละ 3,000 บาท', 'published', '{ทันตกรรม,สิทธิ์พนักงาน}', now() - interval '1 day')`, dental, org)
	exec(`INSERT INTO public.kb_articles (org_id, title, category, body, status)
		SELECT $1::uuid, 'ประกาศทั่วไป ' || n, 'ธุรการ', 'ประกาศภายในฉบับที่ ' || n, 'published' FROM generate_series(1, 2100) n`, org)
	exec(`INSERT INTO public.kb_articles (id, org_id, title, category, body, status, tags) VALUES
		($1::uuid, $2::uuid, 'รายชื่อคลินิกในเครือ', 'สวัสดิการ', 'คลินิกที่รับสิทธิ์ของบริษัท', 'published', '{ทันตกรรม}')`, clinic, org)
	// Indexed here: the ask's head start would not finish 2,100 articles.
	exec(`INSERT INTO public.knowledge_chunks (org_id, source_kind, source_id, source_sha256, ordinal, span_start, span_end)
		SELECT a.org_id, 'kb_article', a.id, encode(sha256(convert_to(s.body, 'UTF8')), 'hex'), 0, 0, least(char_length(s.body), 2000)
		FROM public.kb_articles a CROSS JOIN LATERAL private.knowledge_source('kb_article', a.id) s
		WHERE a.org_id = $1::uuid AND a.status = 'published'
			AND NOT EXISTS (SELECT 1 FROM public.knowledge_chunks c WHERE c.source_kind = 'kb_article' AND c.source_id = a.id)`, org)
	linked := func(resp kbAskResponse) bool {
		return kbCites(resp, dental) && slices.ContainsFunc(resp.Related, func(r kbRelated) bool { return r.ArticleID == clinic })
	}
	const dentalQ = "เบิกค่าทันตกรรมได้ปีละเท่าไร"
	if resp := kbAsk(t, ts, client, member, dentalQ, ""); linked(resp) {
		t.Fatalf("setup: the 2,000-article read still links the neighbour: %+v", resp)
	}
	rt.env.KBNeighbourRead = "1"
	if resp := kbAsk(t, ts, client, member, dentalQ, ""); !linked(resp) ||
		slices.ContainsFunc(resp.Related, func(r kbRelated) bool { return r.ArticleID == salary }) {
		t.Fatalf("neighbour read past 2,000 articles: %+v", resp)
	}
}
