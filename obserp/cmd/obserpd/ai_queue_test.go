package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

type queuedTurn struct {
	cancel  context.CancelFunc
	seated  chan error
	release chan func()
	moved   chan int
}

func queueTurn(t *testing.T, q *aiQueue, class string) *queuedTurn {
	t.Helper()
	return queueTurnAs(t, q, "", class)
}

func queueTurnAs(t *testing.T, q *aiQueue, actor, class string) *queuedTurn {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	turn := &queuedTurn{cancel: cancel, seated: make(chan error, 1), release: make(chan func(), 1), moved: make(chan int, 64)}
	go func() {
		release, err := q.acquire(ctx, actor, class, "model-"+class, func(n int) { turn.moved <- n })
		turn.release <- release
		turn.seated <- err
	}()
	return turn
}

func (q *queuedTurn) waitSeated(t *testing.T) func() {
	t.Helper()
	select {
	case err := <-q.seated:
		if err != nil {
			t.Fatalf("not seated: %v", err)
		}
		return <-q.release
	case <-time.After(2 * time.Second):
		t.Fatal("not seated")
	}
	return nil
}

func (q *queuedTurn) refused(t *testing.T) {
	t.Helper()
	select {
	case err := <-q.seated:
		var busy *aiBusyError
		if !errors.As(err, &busy) {
			t.Fatalf("got %v, want ai_busy", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waited instead of ai_busy")
	}
}

func (q *queuedTurn) waiting(t *testing.T) {
	t.Helper()
	select {
	case err := <-q.seated:
		t.Fatalf("seated out of turn (err=%v)", err)
	case <-time.After(30 * time.Millisecond):
	}
}

func (q *queuedTurn) position(t *testing.T, want int) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case n := <-q.moved:
			if n == want {
				return
			}
		case <-deadline:
			t.Fatalf("queue position never reached %d", want)
		}
	}
}

func TestAIQueueTextAndExclusiveImageFIFO(t *testing.T) {
	var q aiQueue
	var text []func()
	for range aiSeatLimit[aiSeatText] {
		text = append(text, queueTurn(t, &q, aiSeatText).waitSeated(t))
	}
	nextText := queueTurn(t, &q, aiSeatText)
	nextText.waiting(t)
	nextText.position(t, 1)
	image := queueTurn(t, &q, aiSeatImage)
	image.position(t, 2)
	afterImage := queueTurn(t, &q, aiSeatText)
	afterImage.position(t, 3)

	text[0]()
	text[0]() // a release is idempotent: it frees one seat, not two
	text = append(text[1:], nextText.waitSeated(t))
	image.position(t, 1)
	afterImage.position(t, 2)
	text[0]()
	text = text[1:]
	afterImage.waiting(t) // a free text seat does not let it pass the image turn ahead of it

	var more []*queuedTurn
	for i := range aiQueueCap - len(text) - 2 {
		turn := queueTurn(t, &q, aiSeatText)
		turn.position(t, 3+i)
		more = append(more, turn)
	}
	refused := queueTurn(t, &q, aiSeatText)
	select {
	case err := <-refused.seated:
		var busy *aiBusyError
		if !errors.As(err, &busy) {
			t.Fatalf("overflow turn: %v, want ai_busy", err)
		}
		if code, msg, ok := modelLoadRefused(err); !ok || code != "ai_busy" || msg != aiBusyMessageTH {
			t.Fatalf("overflow turn maps to %q %q %v", code, msg, ok)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("overflow turn waited instead of ai_busy")
	}

	// A turn that gives up leaves the line; the ones behind it move up.
	more[0].cancel()
	more[1].position(t, 3)
	for _, release := range text {
		release()
	}
	releaseImage := image.waitSeated(t)
	afterImage.waiting(t) // the image turn has the server alone
	releaseImage()
	afterImage.waitSeated(t)
	for _, turn := range more[1:aiSeatLimit[aiSeatText]] {
		turn.waitSeated(t)
	}
	more[aiSeatLimit[aiSeatText]].waiting(t)
}

// A request already seated (an image turn reads the page, then answers) passes at once, also
// through a context derived with WithValue; only the first acquire frees the seat.
func TestAIQueueSeatsARequestOnce(t *testing.T) {
	var q aiQueue
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release, err := q.acquire(ctx, "", aiSeatImage, "vision", nil)
	if err != nil {
		t.Fatal(err)
	}
	again := make(chan func(), 1)
	go func() {
		inner, err := q.acquire(context.WithValue(ctx, chatTurnDocsKey{}, nil), "", aiSeatImage, "vision", nil)
		if err != nil {
			inner = nil
		}
		again <- inner
	}()
	select {
	case inner := <-again:
		if inner == nil {
			t.Fatal("a seated request was refused its own seat")
		}
		inner() // only the first acquire owns the seat
	case <-time.After(2 * time.Second):
		t.Fatal("a seated request waited for its own seat")
	}
	if q.othersOn(context.Background(), "vision") != 1 || q.othersOn(ctx, "vision") != 0 {
		t.Fatal("seat not counted once for its request")
	}
	next := queueTurn(t, &q, aiSeatText)
	next.waiting(t)
	release()
	next.waitSeated(t)
}

// Review 1 B3: one user's turns took all places, and two turns of one user could finish out
// of order. A user has one seat and three places; others pass a flooder's queued turns, and the
// flooder's own turns go in the order sent.
func TestAIQueueUsersShareWithAFlooder(t *testing.T) {
	var q aiQueue
	releaseF1 := queueTurnAs(t, &q, "flood", aiSeatText).waitSeated(t)
	f2 := queueTurnAs(t, &q, "flood", aiSeatText)
	f2.position(t, 1) // a free text seat does not seat a second turn of the same user
	f3 := queueTurnAs(t, &q, "flood", aiSeatText)
	f3.position(t, 2)
	for range 3 {
		queueTurnAs(t, &q, "flood", aiSeatText).refused(t)
	}
	var users []func()
	for i := range aiSeatLimit[aiSeatText] - 1 {
		users = append(users, queueTurnAs(t, &q, fmt.Sprint("user", i+1), aiSeatText).waitSeated(t))
	}
	next := queueTurnAs(t, &q, "newcomer", aiSeatText)
	next.position(t, 3)
	if got := q.status("newcomer"); got != (aiQueueStatus{Place: 3}) {
		t.Fatalf("newcomer reads %+v", got)
	}
	if got := q.status("flood"); got != (aiQueueStatus{Place: 1, Seated: true, Full: true}) {
		t.Fatalf("flooder reads %+v", got)
	}
	users[0]()
	next.waitSeated(t) // the next other user passes the flooder's queued turns
	f2.waiting(t)
	releaseF1()
	f2.waitSeated(t)
	f3.position(t, 1)
	users[1]()
	f3.waiting(t) // a free seat, but the flooder's earlier turn still answers
}

// Review 1 B1: the UI polls GET /api/v2/ai/queue every second while kb, voice or OCR waits. It reads
// a published snapshot, so neither a busy queue nor a model start (aiMu) holds the answer up.
func TestAIQueueEndpointReadsWithoutLocks(t *testing.T) {
	actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner)
	rt := &daemonRuntime{env: *testEnv()}
	rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) { return r.Context(), actor, nil }
	for i := range aiSeatLimit[aiSeatText] {
		queueTurnAs(t, &rt.aiSeats, fmt.Sprint("other", i), aiSeatText).waitSeated(t)
	}
	queueTurnAs(t, &rt.aiSeats, actor.UserID(), aiSeatText).position(t, 1)
	queueTurnAs(t, &rt.asrSeats, actor.UserID(), aiSeatASR).waitSeated(t)
	rt.aiSeats.mu.Lock()
	defer rt.aiSeats.mu.Unlock()
	rt.asrSeats.mu.Lock()
	defer rt.asrSeats.mu.Unlock()
	rt.aiMu.Lock()
	defer rt.aiMu.Unlock()
	got := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		rt.handleAIQueue(time.Now)(w, httptest.NewRequest(http.MethodGet, "/api/v2/ai/queue", nil))
		got <- w
	}()
	select {
	case w := <-got:
		if body := strings.TrimSpace(w.Body.String()); w.Code != http.StatusOK || body != `{"place":1,"seated":true,"full":false}` {
			t.Fatalf("queue read %d %s", w.Code, body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the queue read waited for a lock")
	}
}
