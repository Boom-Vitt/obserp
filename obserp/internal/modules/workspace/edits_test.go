package workspace

import (
	"context"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWorkspaceEdits(t *testing.T) {
	now := time.Now()
	store := &stubWorkspaceStore{}
	actor := makeDriveActor(t, now, "22222222-2222-4222-8222-222222222222", []string{"drive:access", "meetings:access", "meetings:create"})
	h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }, func() time.Time { return now })
	id := "/44444444-4444-4444-8444-444444444444"
	for _, c := range []struct {
		method, path, body string
		code               int
	}{
		{"POST", "meetings", `{"title":"Shift handover","starts_at":"2027-02-03T18:00:00+07:00","ends_at":"2027-02-03T19:00:00+07:00"}`, 201},
		{"POST", "meetings", `{"title":"Invalid","starts_at":"2027-01-03T19:00:00Z","ends_at":"2027-01-03T19:00:00Z"}`, 400},
		{"POST", "meetings", `{"title":"Invalid","organizer_id":"other"}`, 400},
		{"PATCH", "meetings" + id, "{}", 403},
		{"DELETE", "meetings" + id, "", 403},
		{"PATCH", "drive" + id, `{"name":"name.txt"}`, 403},
		{"POST", "drive", "", 403},
		{"DELETE", "drive" + id, "", 403},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(c.method, "/api/v2/workspace/"+c.path, strings.NewReader(c.body)))
		if w.Code != c.code {
			t.Errorf("%s %s got %d want %d", c.method, c.path, w.Code, c.code)
		}
	}
	a := store.rows["video_meetings"]
	if len(a) != 1 || a[0]["organizer_id"] != actor.UserID() || a[0]["org_id"] != actor.OrgID() || a[0]["scheduled_date"] != "2027-02-03" || a[0]["allow_recording"] != false {
		t.Fatal("wrong meeting scope or fields")
	}
}
