package finance

import (
	"context"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/etax"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

type queuedRead struct {
	*stubFinanceStore
	once     sync.Once
	observed chan struct{}
}
type queuedContext struct{}

func (s *queuedRead) Read(ctx context.Context, a erpwire.Actor, read func(erpwire.ReadTx) error) error {
	err := s.stubFinanceStore.Read(ctx, a, read)
	if ctx.Value(queuedContext{}) == true {
		s.once.Do(func() { close(s.observed) })
	}
	return err
}

func testQueuedApprovals(t *testing.T, store *stubFinanceStore, cfg etax.SigningConfig, key *rsa.PrivateKey, now time.Time, path, tx, rc string) {
	for _, reason := range []string{"revoked", "payment_reversed", "payment_amount", "revoked_during_sign"} {
		t.Run(reason, func(t *testing.T) {
			cfg.StateDir = filepath.Join(t.TempDir(), "queue")
			cfg.JournalID = ""
			id, err := etax.InitializeJournal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			cfg.JournalID = id
			started, release := make(chan struct{}), make(chan struct{})
			var revoked atomic.Bool
			device := &trialToken{key: key, delay: func(n int32) {
				if n == 1 {
					close(started)
					<-release
				}
				if n == 2 && reason == "revoked_during_sign" {
					revoked.Store(true)
				}
			}}
			s, err := etax.OpenSigner(cfg, device)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			owner := makeFinanceActor(t, now, erpwire.Owner, "finance:access", "finance:approve")
			reader := makeFinanceActor(t, now, erpwire.Owner, "finance:access")
			observed := &queuedRead{stubFinanceStore: store, observed: make(chan struct{})}
			h := NewHandler(observed, func(r *http.Request) (context.Context, erpwire.Actor, error) {
				if r.Context().Value(queuedContext{}) == true && revoked.Load() {
					return r.Context(), reader, nil
				}
				return r.Context(), owner, nil
			}, func() time.Time { return now })
			h.EnableETaxSigning(s)
			post := func(body string, queued bool) <-chan int {
				result := make(chan int, 1)
				go func() {
					ctx := context.WithValue(context.Background(), queuedContext{}, queued)
					req := httptest.NewRequestWithContext(ctx, http.MethodPost, path+"/sign", strings.NewReader(body))
					req.Header.Set(rpcutil.OperatingSiteHeader, "*")
					w := httptest.NewRecorder()
					h.ServeHTTP(w, req)
					result <- w.Code
				}()
				return result
			}
			first := post(tx, false)
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				close(release)
				t.Fatal("first document never reached the token")
			}
			second := post(rc, true)
			select {
			case <-observed.observed:
			case <-time.After(3 * time.Second):
				close(release)
				t.Fatal("receipt never completed the first read")
			}
			status, calls := 403, int32(1)
			switch reason {
			case "revoked":
				revoked.Store(true)
			case "payment_amount":
				payment := store.rows["invoice_receipts"][0]
				original := payment["amount_satang"]
				payment["amount_satang"] = 10701
				defer func() { payment["amount_satang"] = original }()
				status = 404
			case "payment_reversed":
				store.rows["payments"] = []erpwire.Row{{"id": "reversed"}}
				defer delete(store.rows, "payments")
				status = 404
			case "revoked_during_sign":
				calls = 2
			}
			close(release)
			if a, b := <-first, <-second; a != 200 || b != status || device.calls.Load() != calls {
				t.Fatalf("first %d receipt %d calls %d", a, b, device.calls.Load())
			}
		})
	}
}
