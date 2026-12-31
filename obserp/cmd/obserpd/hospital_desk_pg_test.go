package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

func TestHospitalDeskQueueOnPostgres(t *testing.T) {
	t.Parallel()
	ctx, tdb, pool := startCRMTestPostgres(t)
	password := uuid.NewString()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := os.ReadFile("testdata/hospital_desk_queue.sql")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "select set_config('fixture.desk_password_hash',$1,true)", hash); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, string(seed)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	env := *tdb.env
	env.Hospital = "1"
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{Env: &env, CookieMasterKey: testDaemonKey(72)}), "")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := httptest.NewServer(rt.server)
	defer server.Close()
	client := server.Client()
	cookies := map[string]*http.Cookie{}
	request := func(t *testing.T, actor, path string, want int) map[string]json.RawMessage {
		t.Helper()
		if actor != "" && cookies[actor] == nil {
			res := doSameOriginReq(t, client, http.MethodPost, server.URL, "/api/auth/login", map[string]string{"email": actor + "@desk-fixture.invalid", "password": password}, nil)
			readAllClose(t, res)
			cookies[actor] = findSessionCookie(res, rt.vault.Name())
			if res.StatusCode != 200 || cookies[actor] == nil {
				t.Fatalf("login %s status %d", actor, res.StatusCode)
			}
		}
		res := doSameOriginReq(t, client, http.MethodGet, server.URL, path, nil, cookies[actor])
		body := readAllClose(t, res)
		if res.StatusCode != want {
			t.Fatalf("HTTP %d, want %d", res.StatusCode, want)
		}
		var payload map[string]json.RawMessage
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatal(err)
		}
		if want != 200 && (payload["items"] != nil || payload["item"] != nil) {
			t.Fatal("denial returned queue data")
		}
		t.Logf("actor=%q http=%d", actor, res.StatusCode)
		return payload
	}
	ref := func(n int) string { return fmt.Sprintf("e6130000-0000-4000-8000-%012d", n) }
	type row map[string]string
	inspect := func(t *testing.T, r row) string {
		t.Helper()
		if len(r) != 4 || uuid.Validate(r["queue_ref"]) != nil || r["destination"] != "Reception" || !slices.Contains([]string{"booked", "completed"}, r["status"]) {
			t.Fatal("unexpected desk fields or values")
		}
		if _, err := time.Parse(time.RFC3339Nano, r["scheduled_at"]); err != nil {
			t.Fatal(err)
		}
		return r["queue_ref"]
	}
	// The owner (also a practitioner) sees, without a shift, every appointment in a mapped room of its workspace
	// that starts on today's Bangkok date, in start order: 107 (unmapped room) and 106 (other workspace) never.
	var today []int
	bangkok := time.FixedZone("ICT", 7*3600)
	day := time.Now().In(bangkok).Format(time.DateOnly)
	rows, err := pool.Query(ctx, "select right(id::text,3)::int, starts_at from clinic_appointments where id=any($1::uuid[]) order by starts_at, id",
		[]string{ref(101), ref(102), ref(103), ref(104), ref(105)})
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n int
		var start time.Time
		if err := rows.Scan(&n, &start); err != nil {
			t.Fatal(err)
		}
		if start.In(bangkok).Format(time.DateOnly) == day {
			today = append(today, n)
		}
	}
	if rows.Close(); rows.Err() != nil || len(today) == 0 {
		t.Fatalf("no fixture appointment today: %v", rows.Err())
	}
	onToday := func(n int) int {
		if slices.Contains(today, n) {
			return 200
		}
		return 404
	}
	const base = "/api/v2/commercial/clinic"
	for _, tc := range []struct {
		actor  string
		status int
		ids    []int
	}{
		{"north", 200, []int{101, 102}}, {"south", 200, []int{103}}, {"foreign", 200, []int{106}}, {"empty", 200, []int{}},
		{"no-binding", 403, nil}, {"off-duty", 403, nil}, {"no-shift", 403, nil}, {"ambiguous-shift", 403, nil},
		{"wrong-shift-site", 403, nil}, {"draft-binding", 403, nil}, {"maker", 200, today}, {"checker", 403, nil}, {"", 401, nil},
	} {
		t.Run("list/"+tc.actor, func(t *testing.T) {
			body := request(t, tc.actor, base, tc.status)
			if tc.status != 200 {
				return
			}
			var items []row
			if err := json.Unmarshal(body["items"], &items); err != nil || items == nil || len(items) != len(tc.ids) || len(body) != 1 {
				t.Fatal("unexpected list envelope or count")
			}
			for i, r := range items {
				if inspect(t, r) != ref(tc.ids[i]) {
					t.Fatal("unexpected queue membership or order")
				}
			}
			t.Logf("rows=%d exact_fixture_refs=true", len(items))
		})
	}
	for _, tc := range []struct {
		reason, actor string
		id, status    int
	}{
		{"current", "north", 102, 200}, {"other-branch", "north", 103, 404}, {"next-shift", "north", 104, 404},
		{"previous-shift", "north", 105, 404}, {"cross-org", "north", 106, 404}, {"unmapped-room", "north", 107, 404},
		{"unknown", "north", 999, 404}, {"missing-assignment", "no-binding", 102, 403}, {"off-duty", "off-duty", 102, 403},
		{"empty-queue", "empty", 102, 404}, {"foreign-positive", "foreign", 106, 200},
		{"owner-both-branches", "maker", 103, onToday(103)}, {"owner-unmapped-room", "maker", 107, 404},
		{"owner-cross-org", "maker", 106, 404}, {"admin-without-clinic", "checker", 102, 403},
	} {
		t.Run("lookup/"+tc.reason, func(t *testing.T) {
			body := request(t, tc.actor, base+"/queue/"+ref(tc.id), tc.status)
			if tc.status != 200 {
				return
			}
			var item row
			if err := json.Unmarshal(body["item"], &item); err != nil || len(body) != 1 || inspect(t, item) != ref(tc.id) {
				t.Fatal("unexpected direct response")
			}
			if tc.actor == "north" {
				var scheduled time.Time
				if err := pool.QueryRow(ctx, "select starts_at from clinic_appointments where id=$1", ref(tc.id)).Scan(&scheduled); err != nil {
					t.Fatal(err)
				}
				got, _ := time.Parse(time.RFC3339Nano, item["scheduled_at"])
				if !got.Equal(scheduled) || item["status"] != "booked" {
					t.Fatal("direct response differs from appointment")
				}
			}
		})
	}
	t.Run("chart-role-boundary", func(t *testing.T) {
		request(t, "north", base+"/charts", 403)
		request(t, "maker", base+"/charts", 200)
	})
}
