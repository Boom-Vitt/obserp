package main

import (
	"net/http"
	"testing"
	"time"
)

const ticketPath = "/api/v2/erp/ops/helpdesk/tickets"
const fromTicket = kbManagePrefix + "from-ticket"

func TestHelpdeskKBReviewAndPublish(t *testing.T) {
	env := testEnv()
	kbNoModel(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	as := func(email string) kbClient { return kbClient{t, ts, client, kbLogin(t, ts, client, email), email} }
	owner, reader, reviewer := as(fixtureEmail), as(fixtureKBEmployeeEmail), as(fixtureKBApproverEmail)
	const summary = "Office network unavailable"
	const answer = "Reconnect the network cable"
	ticket := owner.call("POST", ticketPath, map[string]string{"summary": summary, "location": "Office", "category": "general", "priority": "medium"}, 200)
	no := ticket["no"].(string)
	input := map[string]string{"ticket_no": no, "department_id": fixtureDeptIT}
	owner.call("POST", fromTicket, input, 409)
	owner.call("POST", ticketPath+"/resolve", map[string]string{"no": no, "resolution": answer}, 200)
	if detail := owner.call("GET", ticketPath+"/detail?no="+no, nil, 200); detail["resolution"] != answer {
		t.Fatalf("resolution preview: %+v", detail)
	}
	owner.call("POST", fromTicket, map[string]string{"ticket_no": no, "department_id": fixtureDeptIT, "body": "spoofed"}, 400)
	owner.call("POST", fromTicket, map[string]string{"ticket_no": no, "department_id": "12345678-1234-4123-8123-123456789abc"}, 403)
	article := owner.call("POST", fromTicket, input, 201)
	if article["status"] != "in_review" || article["title"] != summary || article["body"] != answer || article["audience_everyone"] != true {
		t.Fatalf("review: %+v", article)
	}
	id := article["id"].(string)
	path := kbManagePrefix + "articles/" + id + "/publish"
	reader.call("GET", "/api/v2/kb/articles/"+id, nil, 404)
	owner.call("POST", path, map[string]string{}, 403)
	if kbChunkCount(rt, id) != 0 {
		t.Fatal("unapproved resolution indexed")
	}
	reviewer.call("POST", path, map[string]string{}, 200)
	kbWaitFor(t, 10*time.Second, "approved resolution indexed", func() bool { return kbChunkCount(rt, id) > 0 })
	if got := reader.call("GET", "/api/v2/kb/articles/"+id, nil, 200); got["body"] != answer {
		t.Fatalf("published: %+v", got)
	}
}

func TestHelpdeskKBMemberScopeAndPHI(t *testing.T) {
	auth := newMemoryAuthStore("fixture")
	addFixtureKBStaff(auth, "fixture")
	store := newMemoryERPStore(auth, "")
	call, actors := erpTestAPI(t, false, func(rt *daemonRuntime) { rt.erpStore = store })
	for name, keys := range map[string]string{
		"author":    "tickets:access tickets:edit tickets:create kb:author",
		"editor":    "tickets:access tickets:edit",
		"reader":    "tickets:access kb:ask",
		"noTickets": "kb:author",
	} {
		actors[name] = businessTestActor(t, "member", fixtureKBAuthorID, fixtureOrgID, keys)
	}
	actors["other"] = businessTestActor(t, "member", fixtureKBAuthorID, actors["owner-b"].OrgID(), "tickets:access tickets:edit kb:author")
	post := func(who, path string, in map[string]string, want int) map[string]any {
		t.Helper()
		code, out := call(who, "POST", path, in)
		if code != want {
			t.Fatalf("%s %s = %d %+v, want %d", who, path, code, out, want)
		}
		return out
	}
	original := len(store.tables["kb_articles"])
	for _, pair := range [][2]string{{"HN 651187", "Reset queue"}, {"Reset queue", "HN 651187"}, {"Print queue", "Restart spooler"}} {
		ticket := post("author", ticketPath, map[string]string{"summary": pair[0], "category": "it", "location": "Office", "priority": "high"}, 200)
		no := ticket["no"].(string)
		req := map[string]string{"no": no, "resolution": pair[1]}
		post("reader", ticketPath+"/resolve", req, 403)
		post("other", ticketPath+"/resolve", req, 404)
		post("editor", ticketPath+"/resolve", req, 200)
		input := map[string]string{"ticket_no": no, "department_id": fixtureDeptHR}
		post("editor", fromTicket, input, 403)
		post("noTickets", fromTicket, input, 403)
		post("other", fromTicket, input, 404)
		if pair[0] == "Print queue" {
			post("author", fromTicket, map[string]string{"ticket_no": no, "department_id": fixtureDeptIT}, 403)
			post("author", fromTicket, input, 201)
		} else {
			if res := post("author", fromTicket, input, 422); len(res) != 1 || res["error"] != "sensitive_data" || len(store.tables["kb_articles"]) != original {
				t.Fatalf("PHI escaped: %+v", res)
			}
		}
	}
}

func TestHelpdeskKBDisabledOnHarnessSurface(t *testing.T) {
	_, _, routes := startSurfaceDaemon(t, "harness")
	if _, ok := routes[fromTicket]; ok {
		t.Fatal("KB endpoint exposes ERP tickets in AI-only mode")
	}
}
