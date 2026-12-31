package main

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

// Seat classes. Text turns share the chat server (mlx_server.py decodes 12 at once); an image
// turn, or any turn on another model than the resident chat model, has the server alone because it
// swaps the weights; speech has whisper alone.
const (
	aiSeatText  = "text"
	aiSeatImage = "image"
	aiSeatASR   = "asr"
)

var aiSeatLimit = map[string]int{aiSeatText: 12, "omlx": datafactory.OMLXSeats, aiSeatImage: 1, aiSeatASR: 1}

// aiQueueCap includes active requests. With 12 text seats full, 20 more turns can wait.
const aiQueueCap = 32

// aiActorPlaces caps one user's seated and waiting requests, so one user cannot fill the line
// (review 1 B3). A user also holds at most one seat while others wait: their next request waits
// in order behind their seated one, and other users pass it.
const aiActorPlaces = 3

const aiBusyMessageTH = "AI กำลังทำงานอื่นอยู่ ลองใหม่อีกสักครู่"

type aiBusyError struct{}

func (*aiBusyError) Error() string { return "ai_busy" }

type aiTicket struct {
	ctx   context.Context
	actor string // "" for a request without a user (tests), which skips the per-user rules
	class string
	model string
	ready chan struct{}
	moved chan struct{}
	place atomic.Int32 // 1 = next; promote writes it, the waiter reads it
}

// aiQueue seats requests first come first served. A request holds its seat once, by its Done
// channel (which WithValue keeps), until it releases it or its context ends. A nested call must
// pass that ctx (or a WithValue of it): a derived Done channel would wait behind its own user's
// seat. The zero value is ready.
type aiQueue struct {
	mu      sync.Mutex
	seated  map[<-chan struct{}]*aiTicket
	waiting []*aiTicket

	view     atomic.Pointer[aiQueueView]      // promote publishes it; status reads it without a lock
	resident atomic.Pointer[managedAIRuntime] // the automatic chat server, for the seated fast path
}

type aiQueueView struct {
	users map[string]aiQueueStatus
	full  bool
}

type aiQueueStatus struct {
	Place  int  `json:"place"`
	Seated bool `json:"seated"`
	Full   bool `json:"full"`
}

// status is the user's earliest place in line (0 = none), whether they hold a seat, and whether a
// new request of theirs would get ai_busy. It takes no lock.
func (q *aiQueue) status(actor string) aiQueueStatus {
	v := q.view.Load()
	if v == nil {
		return aiQueueStatus{}
	}
	if s, ok := v.users[actor]; ok {
		return s
	}
	return aiQueueStatus{Full: v.full}
}

// handleAIQueue answers GET /api/v2/ai/queue, which the UI polls about every second while a KB
// question, voice clip or OCR scan waits (they stay plain JSON). It reads published snapshots only,
// so neither a busy queue nor a model start holds it up.
func (rt *daemonRuntime) handleAIQueue(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		_, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		ai, asr := rt.aiSeats.status(actor.UserID()), rt.asrSeats.status(actor.UserID())
		if ai.Place == 0 || asr.Place > 0 && asr.Place < ai.Place {
			ai.Place = asr.Place
		}
		rpcutil.WriteJSON(w, http.StatusOK, aiQueueStatus{Place: ai.Place, Seated: ai.Seated || asr.Seated, Full: ai.Full || asr.Full})
	}
}

// acquire waits for a seat. moved, if set, hears the request's place in line (1 = next) each time
// it changes. A request without a Done channel (a background task) is not queued.
func (q *aiQueue) acquire(ctx context.Context, actor, class, model string, moved func(int)) (func(), error) {
	key := ctx.Done()
	if key == nil {
		return func() {}, nil
	}
	q.mu.Lock()
	if t, ok := q.seated[key]; ok {
		t.model = model
		q.mu.Unlock()
		return func() {}, nil
	}
	if len(q.seated)+len(q.waiting) >= aiQueueCap || actor != "" && q.count(actor) >= aiActorPlaces {
		q.mu.Unlock()
		return nil, &aiBusyError{}
	}
	t := &aiTicket{ctx: ctx, actor: actor, class: class, model: model, ready: make(chan struct{}), moved: make(chan struct{}, 1)}
	q.waiting = append(q.waiting, t)
	q.promote()
	q.mu.Unlock()

	last := 0
	for {
		select {
		case <-t.ready:
			var once sync.Once
			release := func() {
				once.Do(func() {
					q.mu.Lock()
					if q.seated[key] == t {
						delete(q.seated, key)
					}
					q.promote()
					q.mu.Unlock()
				})
			}
			context.AfterFunc(ctx, release)
			return release, nil
		case <-t.moved:
			if n := int(t.place.Load()); n > 0 && n != last && moved != nil {
				last = n
				moved(n)
			}
		case <-ctx.Done():
			q.mu.Lock()
			if q.seated[key] == t { // seated as it gave up
				delete(q.seated, key)
			}
			for i, w := range q.waiting {
				if w == t {
					q.waiting = append(q.waiting[:i], q.waiting[i+1:]...)
					break
				}
			}
			q.promote()
			q.mu.Unlock()
			return nil, ctx.Err()
		}
	}
}

// promote seats waiting requests in order while they fit; a request whose user already holds a
// seat keeps its place and lets other users pass. It then publishes places and the status view.
// Guarded by q.mu.
func (q *aiQueue) promote() {
	if q.seated == nil {
		q.seated = map[<-chan struct{}]*aiTicket{}
	}
	holds := map[string]bool{}
	for _, s := range q.seated {
		holds[s.actor] = true
	}
	blocked := false
	line := q.waiting[:0]
	for _, t := range q.waiting {
		key := t.ctx.Done()
		if _, dup := q.seated[key]; dup {
			close(t.ready)
			continue
		}
		if !blocked && (t.actor == "" || !holds[t.actor]) {
			if q.fits(t.class) {
				q.seated[key] = t
				holds[t.actor] = true
				close(t.ready)
				continue
			}
			blocked = true // the first request that does not fit holds the line, so classes stay in order
		}
		line = append(line, t)
	}
	clear(q.waiting[len(line):])
	q.waiting = line

	view := &aiQueueView{users: map[string]aiQueueStatus{}, full: len(q.seated)+len(line) >= aiQueueCap}
	for _, s := range q.seated {
		v := view.users[s.actor]
		v.Seated = true
		view.users[s.actor] = v
	}
	for i, t := range line {
		if t.place.Swap(int32(i+1)) != int32(i+1) {
			select {
			case t.moved <- struct{}{}:
			default:
			}
		}
		if v := view.users[t.actor]; v.Place == 0 {
			v.Place = i + 1
			view.users[t.actor] = v
		}
	}
	for actor, v := range view.users {
		v.Full = view.full || actor != "" && q.count(actor) >= aiActorPlaces
		view.users[actor] = v
	}
	q.view.Store(view)
}

func (q *aiQueue) fits(class string) bool {
	n := 0
	for _, s := range q.seated {
		if s.class != class {
			return false
		}
		n++
	}
	return n < aiSeatLimit[class]
}

// count is the user's seated and waiting requests. Guarded by q.mu.
func (q *aiQueue) count(actor string) int {
	n := 0
	for _, s := range q.seated {
		if s.actor == actor {
			n++
		}
	}
	for _, t := range q.waiting {
		if t.actor == actor {
			n++
		}
	}
	return n
}

// othersOn counts live seats on model held by requests other than req.
func (q *aiQueue) othersOn(req context.Context, model string) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := 0
	for key, t := range q.seated {
		if key != req.Done() && t.ctx.Err() == nil && strings.EqualFold(t.model, model) {
			n++
		}
	}
	return n
}
