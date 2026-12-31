package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestHospitalRoleTrialSameQuestionDifferentSOPs(t *testing.T) {
	const question = "ส่งมอบเวรต้องใช้แบบฟอร์มอะไร"
	ward := fixtureKBArticle(41, "ส่งมอบเวรหอผู้ป่วย", "การส่งเวร", question, "ส่งมอบเวรด้วยแบบฟอร์ม WARD-41 ให้หัวหน้าเวร", "ส่งมอบเวร")
	hr := fixtureKBArticle(42, "ส่งมอบเวรฝ่ายบุคคล", "การส่งเวร", question, "ส่งมอบเวรด้วยแบบฟอร์ม HR-42 ให้ผู้จัดการฝ่ายบุคคล", "ส่งมอบเวร")
	// Stand-ins for the pilot only. The fixture maps employee to member and HR to accountant.
	ward["audience_roles"] = []string{string(erpwire.Member)}
	hr["audience_roles"] = []string{string(fixtureKBRestrictedRole)}
	env := testEnv()
	kbNoModel(t, env)
	_, ts := startBoundTestDaemon(t, daemonConfig{
		Env: env,
		ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, _ map[string]http.Handler) {
			rt.memERP.tables["kb_articles"] = []erpwire.Row{ward, hr}
		},
	})
	client := ts.Client()
	for _, tc := range []struct {
		email        string
		want, hidden erpwire.Row
		hiddenForm   string
	}{
		{fixtureKBEmployeeEmail, ward, hr, "HR-42"},
		{fixtureKBHREmail, hr, ward, "WARD-41"},
	} {
		t.Run(stringValue(tc.want["title"]), func(t *testing.T) {
			user := kbClient{t, ts, client, kbLogin(t, ts, client, tc.email), tc.email}
			got := kbAsk(t, ts, client, user.cookie, question, "")
			id, title, body := stringValue(tc.want["id"]), stringValue(tc.want["title"]), stringValue(tc.want["body"])
			if got.Refused || got.AnswerSource != "fallback" || len(got.Citations) != 1 || len(got.Related) != 0 {
				t.Fatalf("want a single cited SOP and no related articles, got %+v", got)
			}
			cite := got.Citations[0]
			if cite.ArticleID != id || cite.Title != title || cite.URL != kbArticleURL(id) {
				t.Fatalf("want citation for %s, got %+v", title, cite)
			}
			for _, text := range []string{got.Answer, cite.Snippet} {
				if !strings.Contains(text, body) || strings.Contains(text, tc.hiddenForm) || strings.Contains(text, stringValue(tc.hidden["title"])) {
					t.Fatalf("want only %s content, got %q", title, text)
				}
			}
			user.call(http.MethodGet, "/api/v2/kb/articles/"+id, nil, http.StatusOK)
			user.call(http.MethodGet, "/api/v2/kb/articles/"+stringValue(tc.hidden["id"]), nil, http.StatusNotFound)
		})
	}
}
