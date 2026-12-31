package etax

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func approved(t *testing.T, d Document) Approval {
	t.Helper()
	b, err := UnsignedXML(d)
	if err != nil {
		t.Fatal(err)
	}
	return Approval{
		OrgID: "22222222-2222-4222-8222-222222222222", InvoiceID: "11111111-2222-4444-8888-666666666666",
		ActorID:        "11111111-1111-4111-8111-111111111111",
		ExpectedSHA256: fmt.Sprintf("%x", sha256.Sum256(b)), Mode: "test", Recheck: func() error { return nil }, PrivacyReviewed: true, Authorize: true,
	}
}

func openTestSigner(t *testing.T, cfg SigningConfig, device Token) *Signer {
	t.Helper()
	s, err := OpenSigner(cfg, device)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func signingConfig(t *testing.T, d Document, c *x509.Certificate) SigningConfig {
	t.Helper()
	roots := x509.NewCertPool()
	roots.AddCert(c)
	cfg := SigningConfig{StateDir: filepath.Join(t.TempDir(), "journal"), OrgID: approved(t, d).OrgID,
		SellerTaxID: d.Seller.TaxID, CertificateDER: c.Raw, Roots: roots, TestOnly: true, ArchiveKey: make([]byte, 32)}
	if _, err := rand.Read(cfg.ArchiveKey); err != nil {
		t.Fatal(err)
	}
	id, err := InitializeJournal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.JournalID = id
	return cfg
}

func TestApprovalJob(t *testing.T) {
	ctx := context.Background()
	device, c := mockCertificate(t, time.Now())
	d := mixedSale()
	a := approved(t, d)
	cfg := signingConfig(t, d, c)
	s := openTestSigner(t, cfg, device)
	for _, mutate := range []func(*Approval){
		func(a *Approval) { a.OrgID = "33333333-2222-4222-8222-222222222222" },
		func(a *Approval) { a.Mode = "hardware" },
		func(a *Approval) { a.ExpectedSHA256 = "wrong" },
		func(a *Approval) { a.PrivacyReviewed = false },
		func(a *Approval) { a.Authorize = false },
		func(a *Approval) { a.ActorID = "" },
		func(a *Approval) { a.Resume = "stale" },
	} {
		bad := a
		mutate(&bad)
		if _, err := s.Sign(ctx, bad, d); err == nil {
			t.Fatal("accepted invalid approval")
		}
	}
	if device.calls != 0 {
		t.Fatal("called token before authorization")
	}
	first, err := s.Sign(ctx, a, d)
	if err != nil || first.Status != "test_verified" || first.Mode != "test" || first.XML == "" || first.SHA256 == "" {
		t.Fatalf("first signing: %s %v", first.Status, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTestSigner(t, cfg, device)
	again, err := s.Sign(ctx, a, d)
	if err != nil || again != first || device.calls != 1 {
		t.Fatalf("restart did not reuse original: %v, calls %d", err, device.calls)
	}
	other := a
	other.InvoiceID = "33333333-2222-4444-8888-666666666666"
	if _, err = s.Sign(ctx, other, d); !errors.Is(err, ErrConflict) {
		t.Fatalf("same document number, different invoice: %v", err)
	}
	changed := d
	changed.Number = "DEMO-2"
	if _, err = s.Sign(ctx, approved(t, changed), changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("same invoice, new number: %v", err)
	}
	if device.calls != 1 {
		t.Fatal("signed a duplicate")
	}
	if _, err = s.db.Exec("UPDATE signing_jobs SET signature = x'00'"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Sign(ctx, a, d); err == nil || device.calls != 1 {
		t.Fatal("trusted or re-signed damaged evidence")
	}
	for _, entry := range mustFiles(t, cfg.StateDir) {
		data, err := os.ReadFile(filepath.Join(cfg.StateDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{a.ActorID, a.OrgID, a.InvoiceID, d.Number, d.Buyer.TaxID, d.Seller.Name, "<ds:", "PRIVATE KEY"} {
			if bytes.Contains(data, []byte(secret)) {
				t.Fatal("sensitive journal data")
			}
		}
	}
}

func mustFiles(t *testing.T, dir string) []os.DirEntry {
	t.Helper()
	f, err := os.ReadDir(dir)
	if err != nil || len(f) == 0 {
		t.Fatal("no journal", err)
	}
	return f
}

func TestSignWaitingAndRestart(t *testing.T) {
	ctx := context.Background()
	d := sale(Receipt)
	a := approved(t, d)
	a.PaymentID = "aaaaaaaa-2222-4444-8888-666666666666"
	device, c := mockCertificate(t, time.Now())
	cfg := signingConfig(t, d, c)
	s := openTestSigner(t, cfg, device)
	device.err = ErrPINRequired
	paused, err := s.Sign(ctx, a, d)
	if err != nil || paused.Status != "waiting_pin" || paused.Resume == "" || paused.XML != "" || paused.SHA256 != "" {
		t.Fatalf("did not pause %s %v", paused.Status, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTestSigner(t, cfg, device)
	replay, err := s.Sign(ctx, a, d)
	if err != nil || replay != paused || device.calls != 1 {
		t.Fatal("repeated PIN operation")
	}
	a.Resume = paused.Resume
	wrong := a
	wrong.PaymentID = a.InvoiceID
	if _, err = s.Sign(ctx, wrong, d); !errors.Is(err, ErrConflict) {
		t.Fatal("changed payment")
	}
	device.err = ErrTokenUnavailable
	removed, err := s.Sign(ctx, a, d)
	if err != nil || removed.Status != "waiting_token" || removed.Resume == "" || removed.Resume == a.Resume || removed.XML != "" || device.calls != 2 {
		t.Fatalf("device removal: %s %v", removed.Status, err)
	}
	device.err = nil
	if _, err = s.Sign(ctx, a, d); !errors.Is(err, ErrConflict) || device.calls != 2 {
		t.Fatal("stale resume retried")
	}
	a.Resume = removed.Resume
	a.ActorID = "aaaaaaaa-1111-4111-8111-111111111111"
	result, err := s.Sign(ctx, a, d)
	if err != nil || result.Status != "test_verified" || device.calls != 3 {
		t.Fatalf("resume: %s %v", result.Status, err)
	}
	var attempts, actors int
	err = s.db.QueryRow("SELECT count(*), count(DISTINCT actor_hash) FROM signing_history WHERE state='signing'").Scan(&attempts, &actors)
	if err != nil || attempts != 3 || actors != 2 {
		t.Fatalf("approval history: attempts=%d actors=%d err=%v", attempts, actors, err)
	}
}

func TestSignUncertain(t *testing.T) {
	d := mixedSale()
	a := approved(t, d)
	for _, cause := range []string{"unknown outcome", "wrong key", "crash"} {
		t.Run(cause, func(t *testing.T) {
			device, c := mockCertificate(t, time.Now())
			cfg := signingConfig(t, d, c)
			s := openTestSigner(t, cfg, device)
			switch cause {
			case "wrong key":
				device, _ = mockCertificate(t, time.Now())
				s.token = device
			case "crash":
				// Simulate abrupt storage loss, bypassing the graceful drain.
				device.afterSign = func() { _ = s.db.Close() }
			default:
				device.err = errors.New("sensitive device details")
			}
			if result, err := s.Sign(context.Background(), a, d); !errors.Is(err, ErrReview) || result.XML != "" {
				t.Fatal("unsafe success", err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s = openTestSigner(t, cfg, device)
			if _, err := s.Sign(context.Background(), a, d); !errors.Is(err, ErrReview) || device.calls != 1 {
				t.Fatal("unsafe retry", err)
			}
		})
	}
}

func TestSignDisconnectedAfterToken(t *testing.T) {
	device, cert := mockCertificate(t, time.Now())
	d := mixedSale()
	a := approved(t, d)
	cfg := signingConfig(t, d, cert)
	s := openTestSigner(t, cfg, device)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	device.afterSign = cancel
	first, err := s.Sign(ctx, a, d)
	if err != nil || ctx.Err() == nil || first.XML == "" {
		t.Fatal("lost result after signing", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := openTestSigner(t, cfg, device).Sign(context.Background(), a, d)
	if err != nil || first != again || device.calls != 1 {
		t.Fatal("duplicate on client retry", err)
	}
}

func TestSignConcurrent(t *testing.T) {
	device, c := mockCertificate(t, time.Now())
	d := mixedSale()
	cfg := signingConfig(t, d, c)
	signers := []*Signer{openTestSigner(t, cfg, device), openTestSigner(t, cfg, device)}
	a := approved(t, d)
	var wg sync.WaitGroup
	results := make(chan string, 16)
	for i := range 16 {
		wg.Go(func() {
			r, err := signers[i%2].Sign(context.Background(), a, d)
			if err == nil {
				results <- r.SHA256
			} else if !errors.Is(err, ErrReview) {
				t.Errorf("concurrent sign: %v", err)
			}
		})
	}
	wg.Wait()
	close(results)
	if device.calls != 1 || len(results) < 1 {
		t.Fatalf("calls %d, results %d", device.calls, len(results))
	}
	want := <-results
	for h := range results {
		if h == "" || h != want {
			t.Fatal("different artifacts")
		}
	}
}

func TestSigningCertificateAndMode(t *testing.T) {
	d := mixedSale()
	a := approved(t, d)
	for _, cause := range []string{"expired", "wrong issuer", "different seller", "no roots", "fallback"} {
		t.Run(cause, func(t *testing.T) {
			now := time.Now()
			if cause == "expired" {
				now = now.Add(-2 * time.Hour)
			}
			token, c := mockCertificate(t, now)
			cfg := signingConfig(t, d, c)
			switch cause {
			case "wrong issuer":
				cfg.Roots = x509.NewCertPool()
			case "different seller":
				cfg.SellerTaxID = d.Buyer.TaxID
			case "no roots":
				cfg.Roots = nil
			case "fallback":
				cfg.TestOnly = false
			}
			s, err := OpenSigner(cfg, token)
			if err == nil {
				defer s.Close()
				_, err = s.Sign(context.Background(), a, d)
			}
			if err == nil || token.calls != 0 {
				t.Fatal("called token without validated certificate and mode")
			}
		})
	}
}

func TestHardwareBinding(t *testing.T) {
	d := mixedSale()
	mock, cert := mockCertificate(t, time.Now())
	cfg := signingConfig(t, d, cert)
	// An empty driver cannot access a device. Check the mode and key pins
	// independently of the platform's PKCS#11 loader.
	offline := &PKCS11Token{public: &mock.key.PublicKey}
	if _, err := OpenSigner(cfg, offline); !errors.Is(err, ErrTokenUnavailable) {
		t.Fatal("hardware in trial mode")
	}
	cfg.TestOnly = false
	other, _ := mockCertificate(t, time.Now())
	if _, err := OpenSigner(cfg, &PKCS11Token{public: &other.key.PublicKey}); !errors.Is(err, ErrTokenUnavailable) {
		t.Fatal("certificate does not match device")
	}
	a := approved(t, d)
	a.Mode = "hardware"
	cfg.JournalID = ""
	cfg.StateDir = filepath.Join(t.TempDir(), "journal")
	var err error
	cfg.JournalID, err = InitializeJournal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := openTestSigner(t, cfg, offline)
	if _, err := s.Sign(context.Background(), a, d); !errors.Is(err, ErrCertificate) {
		t.Fatal("self-signed test leaf accepted as hardware trust anchor")
	}
}
