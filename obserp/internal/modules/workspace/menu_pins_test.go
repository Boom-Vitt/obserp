package workspace

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestMenuPinsAreStoredPerMember(t *testing.T) {
	now := time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC)
	orgID := "22222222-2222-4222-8222-222222222222"
	owner := makeWorkspaceOrgActor(t, now, orgID, erpwire.Owner)
	peer, err := erpwire.BindActor(
		erpwire.VerifiedIdentity{UserID: "33333333-3333-4333-8333-333333333333", Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true},
		erpwire.Membership{UserID: "33333333-3333-4333-8333-333333333333", OrgID: orgID, Role: erpwire.Member},
		false, now,
	)
	if err != nil {
		t.Fatal(err)
	}
	store := &stubWorkspaceStore{rows: map[string][]erpwire.Row{}}
	as := func(actor erpwire.Actor) *Handler {
		return NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
			return r.Context(), actor, nil
		}, func() time.Time { return now })
	}
	call := func(h *Handler, method, body string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, "/api/v2/workspace/menu-pins", bytes.NewBufferString(body)))
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}

	if code, body := call(as(owner), http.MethodGet, ""); code != http.StatusOK || body != `{"keys":[]}` {
		t.Fatalf("empty GET = %d %s", code, body)
	}
	if code, body := call(as(owner), http.MethodPut, `{"keys":["finance","clients","finance"]}`); code != http.StatusOK || body != `{"keys":["finance","clients"]}` {
		t.Fatalf("PUT = %d %s", code, body)
	}
	for _, row := range store.rows["menu_pins"] {
		if row["org_id"] != orgID || row["user_id"] != owner.UserID() {
			t.Fatalf("pin not stamped with the verified member: %v", row)
		}
	}
	if code, body := call(as(owner), http.MethodGet, ""); code != http.StatusOK || body != `{"keys":["finance","clients"]}` {
		t.Fatalf("GET after PUT = %d %s", code, body)
	}

	// Another member neither sees nor replaces my pins.
	if code, body := call(as(peer), http.MethodPut, `{"keys":["chat"]}`); code != http.StatusOK || body != `{"keys":["chat"]}` {
		t.Fatalf("peer PUT = %d %s", code, body)
	}
	if code, body := call(as(owner), http.MethodGet, ""); body != `{"keys":["finance","clients"]}` {
		t.Fatalf("owner pins changed by peer: %d %s", code, body)
	}

	// Unpinning everything is a replace with an empty list.
	if code, body := call(as(owner), http.MethodPut, `{"keys":[]}`); code != http.StatusOK || body != `{"keys":[]}` {
		t.Fatalf("clear = %d %s", code, body)
	}

	tooMany := `{"keys":["a1","a2","a3","a4","a5","a6","a7","a8","a9","b1","b2","b3","b4","b5","b6","b7","b8","b9","c1","c2","c3","c4","c5","c6","c7"]}`
	for _, bad := range []string{`{"keys":["Bad Key"]}`, `{"keys":["../x"]}`, tooMany, `{"keys":"finance"}`} {
		if code, _ := call(as(owner), http.MethodPut, bad); code != http.StatusBadRequest {
			t.Fatalf("PUT %s = %d, want 400", bad, code)
		}
	}
	if code, _ := call(as(owner), http.MethodPost, `{"keys":[]}`); code != http.StatusMethodNotAllowed {
		t.Fatalf("POST = %d, want 405", code)
	}

	signedOut := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
		return r.Context(), erpwire.Actor{}, erpwire.ErrUnauthenticated
	}, func() time.Time { return now })
	if code, _ := call(signedOut, http.MethodGet, ""); code != http.StatusUnauthorized {
		t.Fatalf("signed-out GET = %d, want 401", code)
	}
}
