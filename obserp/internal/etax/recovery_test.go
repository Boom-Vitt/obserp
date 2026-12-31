package etax

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestRejectOtherSeller(t *testing.T) {
	d := mixedSale()
	token, cert := mockCertificate(t, time.Now())
	template := *cert
	template.RawSubject = nil
	template.Subject = pkix.Name{CommonName: "Trial", SerialNumber: d.Buyer.TaxID}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, token.key.Public(), token.key)
	if err != nil {
		t.Fatal(err)
	}
	wrong, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	cfg := signingConfig(t, d, wrong)
	if s, err := OpenSigner(cfg, token); err == nil {
		defer s.Close()
		if _, err = s.Sign(context.Background(), approved(t, d), d); err == nil || token.calls != 0 {
			t.Fatal("signed using buyer's trusted certificate")
		}
	}
}

func TestNoReplacementJournal(t *testing.T) {
	d := mixedSale()
	token, cert := mockCertificate(t, time.Now())
	cfg := signingConfig(t, d, cert)
	s := openTestSigner(t, cfg, token)
	if _, err := s.Sign(context.Background(), approved(t, d), d); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.StateDir, "etax-test.sqlite")
	if err := os.Rename(path, path+".offline"); err != nil {
		t.Fatal(err)
	}
	if reopened, err := OpenSigner(cfg, token); err == nil {
		defer reopened.Close()
		_, _ = reopened.Sign(context.Background(), approved(t, d), d)
		t.Fatalf("created replacement journal, sign calls %d", token.calls)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("recreated missing journal")
	}
}

func TestReplayAfterExpiryAndRotation(t *testing.T) {
	d := mixedSale()
	token, c := mockCertificate(t, time.Now())
	cfg := signingConfig(t, d, c)
	s := openTestSigner(t, cfg, token)
	a := approved(t, d)
	ctx := context.Background()
	first, err := s.Sign(ctx, a, d)
	if err != nil {
		t.Fatal(err)
	}
	s.cert.NotAfter = time.Now()
	if replay, err := s.Sign(ctx, a, d); err != nil || first != replay {
		t.Errorf("expired replay: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	replacement, newCert := mockCertificate(t, time.Now())
	cfg.HistoricalCertificates = [][]byte{c.Raw}
	cfg.CertificateDER = newCert.Raw
	cfg.Roots.AddCert(newCert)
	rotated := openTestSigner(t, cfg, replacement)
	if replay, err := rotated.Sign(ctx, a, d); err != nil || replay != first || replacement.calls != 0 || token.calls != 1 {
		t.Fatalf("rotation replay: %v", err)
	}
	archived, err := rotated.Recover(ctx, Recovery{OrgID: cfg.OrgID, InvoiceID: a.InvoiceID, Kind: d.Kind, Branch: d.Seller.BranchCode, ExpectedSHA256: a.ExpectedSHA256})
	if err != nil || archived.XML != first.XML || archived.Status != "test_archived" || replacement.calls != 0 {
		t.Fatal("rotation recovery failed", err)
	}

}

type queuedToken struct {
	*testToken
	entered chan struct{}
	release chan struct{}
	first   sync.Once
}

func (q *queuedToken) SignSHA512(digest []byte) ([]byte, error) {
	q.first.Do(func() { close(q.entered); <-q.release })
	return q.testToken.SignSHA512(digest)
}

func TestQueuedSale(t *testing.T) {
	for _, action := range []string{"cancel", "time", "expire"} {
		t.Run(action, func(t *testing.T) {
			d := mixedSale()
			token, c := mockCertificate(t, time.Now())
			q := &queuedToken{testToken: token, entered: make(chan struct{}), release: make(chan struct{})}
			cfg := signingConfig(t, d, c)
			s := openTestSigner(t, cfg, q)
			first := approved(t, d)
			firstDone := make(chan struct{})
			go func() { defer close(firstDone); _, _ = s.Sign(context.Background(), first, d) }()
			<-q.entered
			d2 := d
			d2.Number = "DEMO-QUEUED"
			second := approved(t, d2)
			second.InvoiceID = "aaaaaaaa-1111-4111-8111-111111111111"
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			var r SignedResult
			var err error
			go func() { defer close(done); r, err = s.Sign(ctx, second, d2) }()
			time.Sleep(50 * time.Millisecond)
			if action == "cancel" {
				cancel()
			}
			if action == "expire" {
				s.cert.NotAfter = time.Now().Add(-time.Millisecond)
			}
			released := time.Now()
			close(q.release)
			<-firstDone
			<-done
			if action == "time" {
				var result struct {
					At string `xml:"Signature>Object>QualifyingProperties>SignedProperties>SignedSignatureProperties>SigningTime"`
				}
				if err != nil || xml.Unmarshal([]byte(r.XML), &result) != nil {
					t.Fatal(err)
				}
				at, err := time.Parse(time.RFC3339Nano, result.At)
				if err != nil || at.Before(released) {
					t.Fatal("recorded signing time before device was available")
				}
			} else if token.calls != 1 || err == nil || r.XML != "" {
				t.Fatalf("%s while queued: calls=%d err=%v", action, token.calls, err)
			}
		})
	}
}

func TestJournalIdentityAndArchive(t *testing.T) {
	token, c := mockCertificate(t, time.Now())
	d := mixedSale()
	cfg := signingConfig(t, d, c)
	ctx := context.Background()
	approval := approved(t, d)
	approval.Site = "WEST"
	s := openTestSigner(t, cfg, token)
	first, err := s.Sign(ctx, approval, d)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*SigningConfig){
		func(c *SigningConfig) { c.JournalID = "11111111-1111-4111-8111-111111111111" },
		func(c *SigningConfig) { c.OrgID = "aaaaaaaa-1111-4111-8111-111111111111" },
		func(c *SigningConfig) { c.ArchiveKey = bytes.Repeat([]byte{1}, 32) },
		func(c *SigningConfig) { c.ArchiveKey = nil },
	} {
		bad := cfg
		change(&bad)
		if opened, err := OpenSigner(bad, token); err == nil {
			_ = opened.Close()
			t.Fatal("accepted a mismatched journal")
		}
	}
	fresh := cfg
	fresh.JournalID = ""
	if _, err := InitializeJournal(fresh); err == nil {
		t.Fatal("reinitialized existing journal")
	}
	old := cfg.StateDir
	if err = os.Rename(old, old+".mounted"); err != nil {
		t.Fatal(err)
	}
	if opened, err := OpenSigner(cfg, token); err == nil {
		_ = opened.Close()
		t.Fatal("opened unmounted state directory")
	}
	if _, err = InitializeJournal(fresh); err != nil {
		t.Fatal(err)
	}
	if opened, err := OpenSigner(cfg, token); err == nil {
		_ = opened.Close()
		t.Fatal("trusted a replacement journal")
	}
	if err = os.Rename(old, old+".replacement"); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(old+".mounted", old); err != nil {
		t.Fatal(err)
	}
	s = openTestSigner(t, cfg, token)
	q := Recovery{OrgID: cfg.OrgID, InvoiceID: approval.InvoiceID, Kind: d.Kind, Site: "WEST", Branch: d.Seller.BranchCode, ExpectedSHA256: approval.ExpectedSHA256}
	other := q
	other.Site = "EAST"
	if result, err := s.Recover(ctx, other); err == nil || result.XML != "" {
		t.Fatal("cross-site recovery")
	}
	if result, err := s.Recover(ctx, q); err != nil || result.XML != first.XML || result.Status != "test_archived" {
		t.Fatal("original not recovered from encrypted archive", err)
	}
	if _, err = s.db.Exec("UPDATE signing_jobs SET artifact=zeroblob(length(artifact))"); err != nil {
		t.Fatal(err)
	}
	if result, err := s.Recover(ctx, q); !errors.Is(err, ErrReview) || result.XML != "" || token.calls != 1 {
		t.Fatal("archive tampering")
	}
}
