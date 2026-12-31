package erpmodules

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestHelpdeskResolveTicketReplay(t *testing.T) {
	b := NewBook()
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	for _, category := range []string{"general", "hr", "finance", "it", "facility", "housekeeping", "biomedical"} {
		if _, err := b.CreateTicket(TicketRequest{category, "medium", "Office", "Cannot print"}, now); err != nil {
			t.Fatal(err)
		}
	}
	req := ResolveTicketRequest{No: "HD-00001", Resolution: "Restart the print queue"}
	at := now.Add(25 * time.Hour)
	for _, bad := range []string{" ", "a\x00b", strings.Repeat("ก", 2001)} {
		if _, err := b.ResolveTicket(ResolveTicketRequest{No: req.No, Resolution: bad}, at); !errors.Is(err, ErrBadText) {
			t.Errorf("invalid text accepted: %v", err)
		}
	}
	if _, err := b.ResolveTicket(ResolveTicketRequest{No: "HD-404", Resolution: "Fixed"}, at); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown ticket: %v", err)
	}
	payload, _ := json.Marshal(req)
	if _, err := replay(b, storedEvent{kind: "resolve_ticket", payload: payload, at: at}); err != nil {
		t.Fatal(err)
	}
	got, err := b.Ticket(req.No)
	if err != nil || got.Resolution != req.Resolution || got.Status != "resolved" || !got.ResolvedAt.Equal(at) || !got.RespondedAt.Equal(at) {
		t.Fatalf("replay: %+v %v", got, err)
	}
	if st := ticketStatus(got, at); st.Escalated || !st.ResolveBreached || !st.ResponseBreached {
		t.Fatalf("bad SLA: %+v", st)
	}
	if _, err := b.ResolveTicket(req, at.Add(time.Hour)); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate: %v", err)
	}
}

func TestHelpdeskResolutionSurvivesPGReload(t *testing.T) {
	_, open := startPG(t)
	pool := open()
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	load := func() *PGStore {
		s, err := OpenPGStore(t.Context(), pool, "org-a", false, now)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	store := load()
	ticket, err := Apply(t.Context(), store, OpCreateTicket, TicketRequest{"hr", "medium", "Office", "Update address"}, now)
	if err != nil {
		t.Fatal(err)
	}
	want, err := Apply(t.Context(), store, OpResolveTicket, ResolveTicketRequest{No: ticket.No, Resolution: "Submit the profile form"}, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	overview, err := load().Overview(t.Context(), now.Add(2*time.Hour))
	if err != nil || len(overview.Operations.Tickets) != 1 || overview.Operations.Tickets[0].Ticket != want {
		t.Fatalf("reloaded tickets: %+v, %v", overview.Operations.Tickets, err)
	}
}
