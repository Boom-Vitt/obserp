package etax

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"errors"
	"testing"
	"time"
)

func TestCloseDrainsSigning(t *testing.T) {
	d := mixedSale()
	a := approved(t, d)
	tok, c := mockCertificate(t, time.Now())
	token := &queuedToken{testToken: tok, entered: make(chan struct{}), release: make(chan struct{})}
	cfg := signingConfig(t, d, c)
	s := openTestSigner(t, cfg, token)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, e := s.Sign(ctx, a, d); done <- e }()
	select {
	case <-token.entered:
	case <-time.After(5 * time.Second):
		close(token.release)
		t.Fatal("no device call")
	}
	cancel()
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case <-closed:
		close(token.release)
		<-done
		t.Fatal("journal closed before signing completed")
	case <-time.After(50 * time.Millisecond):
	}
	next := make(chan error, 1)
	go func() { _, e := s.Sign(context.Background(), a, d); next <- e }()
	select {
	case err := <-next:
		if err == nil {
			t.Error("admitted work while closing")
		}
	case <-time.After(500 * time.Millisecond):
		t.Error("did not reject new work immediately")
	}
	// Exceed serveDaemonHTTP's three-second graceful shutdown deadline.
	select {
	case <-closed:
		close(token.release)
		<-done
		t.Fatal("closed while device still active")
	case <-time.After(3100 * time.Millisecond):
	}
	close(token.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenArchive(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err = reopened.Sign(context.Background(), a, d); !errors.Is(err, ErrTokenUnavailable) {
		t.Fatal("archive could sign")
	}
	if _, err = reopened.db.Exec("UPDATE signing_jobs SET state='review'"); err == nil {
		t.Fatal("archive permits writes")
	}
	r, err := reopened.Recover(context.Background(), Recovery{OrgID: a.OrgID, InvoiceID: a.InvoiceID, Kind: d.Kind, Branch: d.Seller.BranchCode, ExpectedSHA256: a.ExpectedSHA256})
	if err != nil || r.XML == "" || tok.calls != 1 {
		t.Fatal("signature lost or repeated", err)
	}
}

func TestExpiryHoldsEncryptedSignature(t *testing.T) {
	d := mixedSale()
	a := approved(t, d)
	tok, c := mockCertificate(t, time.Now())
	leaf := *c
	leaf.NotAfter = time.Now().Add(2 * time.Second)
	der, err := x509.CreateCertificate(rand.Reader, &leaf, &leaf, tok.key.Public(), tok.key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	cfg := signingConfig(t, d, cert)
	s := openTestSigner(t, cfg, tok)
	earlier := d
	earlier.Number = "EARLIER"
	earlierApproval := approved(t, earlier)
	earlierApproval.InvoiceID = "00000000-0000-4000-8000-000000000001"
	signed, err := s.Sign(context.Background(), earlierApproval, earlier)
	if err != nil {
		t.Fatal(err)
	}
	tok.afterSign = func() { time.Sleep(time.Until(cert.NotAfter.Add(25 * time.Millisecond))) }
	if result, err := s.Sign(context.Background(), a, d); !errors.Is(err, ErrReview) || result.XML != "" {
		t.Fatal("delivered despite expiry", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenArchive(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q := Recovery{OrgID: a.OrgID, InvoiceID: earlierApproval.InvoiceID, Kind: d.Kind, Branch: d.Seller.BranchCode, ExpectedSHA256: earlierApproval.ExpectedSHA256}
	if recovered, err := s.Recover(context.Background(), q); err != nil || recovered.XML != signed.XML {
		t.Fatal("earlier valid document unavailable in recovery mode", err)
	}
	q.InvoiceID, q.ExpectedSHA256 = a.InvoiceID, a.ExpectedSHA256
	if r, err := s.Recover(context.Background(), q); !errors.Is(err, ErrReview) || r.XML != "" || tok.calls != 2 {
		t.Fatal("released held signature")
	}
	// Demonstrate that quarantined evidence can be verified for manual
	// reconciliation, without making it retrievable through the service.
	var job, proof, scope, source, certHash, signedHash string
	var ns int64
	var sig, artifact []byte
	if err := s.db.QueryRow("SELECT job,proof,scope,source_sha256,certificate_sha256,signed_sha256,at_ns,signature,artifact FROM signing_jobs WHERE state='review'").Scan(&job, &proof, &scope, &source, &certHash, &signedHash, &ns, &sig, &artifact); err != nil {
		t.Fatal(err)
	}
	aad := s.aad(job, proof, scope, source, certHash, signedHash, ns, sig)
	if _, err = s.archive.Open(nil, nil, artifact, aad); err == nil {
		t.Fatal("normal reader can open quarantine")
	}
	held, err := s.archive.Open(nil, nil, artifact, append(aad, ":review"...))
	if err != nil || hashHex(held) != signedHash {
		t.Fatal("missing sealed evidence", err)
	}
	input, err := UnsignedXML(d)
	if err != nil || verifyXML(input, held, cert, time.Unix(0, ns)) != nil {
		t.Fatal("cannot verify held signature")
	}
}

func TestSlowDatabaseAuthorization(t *testing.T) {
	d := mixedSale()
	token, c := mockCertificate(t, time.Now())
	s := openTestSigner(t, signingConfig(t, d, c), token)
	a := approved(t, d)
	a.Recheck = func() error { time.Sleep(1100 * time.Millisecond); return nil }
	result, err := s.Sign(context.Background(), a, d)
	if err == nil || token.calls != 0 || result.XML != "" {
		t.Fatal("stale SigningTime reached device")
	}
}

func TestRotationDoesNotRebindPausedApproval(t *testing.T) {
	d := mixedSale()
	a := approved(t, d)
	old, leaf := mockCertificate(t, time.Now())
	cfg := signingConfig(t, d, leaf)
	old.err = ErrPINRequired
	s := openTestSigner(t, cfg, old)
	wait, err := s.Sign(context.Background(), a, d)
	if err != nil || wait.Resume == "" {
		t.Fatal("missing pending approval", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	replacement, next := mockCertificate(t, time.Now())
	cfg.Roots.AddCert(next)
	cfg.CertificateDER = next.Raw
	cfg.HistoricalCertificates = [][]byte{leaf.Raw}
	s = openTestSigner(t, cfg, replacement)
	a.Resume = wait.Resume
	if r, err := s.Sign(context.Background(), a, d); !errors.Is(err, ErrConflict) || replacement.calls != 0 || r.XML != "" {
		t.Fatal("approval was transferred to another key")
	}
}
