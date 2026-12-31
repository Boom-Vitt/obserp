package etax

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

var (
	ErrConflict = errors.New("etax: source or authorization changed")
	ErrReview   = errors.New("etax: check signing outcome before proceeding")
)

// SigningConfig is an operator-provisioned binding of one organization and
// seller to a pinned leaf certificate, issuer trust store and private journal.
// Reuse the same state directory on restart and certificate rotation.
type SigningConfig struct {
	StateDir, OrgID, SellerTaxID string
	JournalID                    string
	ArchiveKey                   []byte
	HistoricalCertificates       [][]byte
	CertificateDER               []byte
	Roots, Intermediates         *x509.CertPool
	TestOnly                     bool
}

type Signer struct {
	db                *sql.DB
	token             Token
	org, seller, mode string
	cert              *x509.Certificate
	trust             x509.VerifyOptions
	certs             map[string]*x509.Certificate
	archive           cipher.AEAD
	binding           string
	stopping          chan struct{}
	stopOnce          sync.Once
	active            sync.RWMutex
}

// Approval accompanies a fresh, authorized read of the issued document.
// Never use an HTTP body to populate the actor or the document itself.
type Approval struct {
	OrgID, ActorID, InvoiceID, PaymentID string
	ExpectedSHA256, Mode, Resume         string
	PrivacyReviewed, Authorize           bool
	Site                                 string
	Recheck                              func() error
}

type SignedResult struct {
	Status string `json:"status"`
	Mode   string `json:"signing_mode"`
	Resume string `json:"resume,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	XML    string `json:"xml,omitempty"`
}

// OpenSigner never substitutes a test device for hardware. The caller owns
// the token and must close it separately after stopping incoming requests.
func OpenSigner(cfg SigningConfig, device Token) (*Signer, error) {
	if device == nil {
		return nil, ErrTokenUnavailable
	}
	return openService(cfg, device)
}

// OpenArchive accepts only historical reads. It needs neither a live device
// nor an unexpired leaf. Trust is checked at each artifact's signing time.
func OpenArchive(cfg SigningConfig) (*Signer, error) { return openService(cfg, nil) }

func openService(cfg SigningConfig, device Token) (*Signer, error) {
	cert, err := x509.ParseCertificate(bytes.Clone(cfg.CertificateDER))
	if err != nil || cfg.Roots == nil || CheckSellerCertificate(cert, cfg.SellerTaxID) != nil {
		return nil, ErrCertificate
	}
	hw, real := device.(*PKCS11Token)
	if device != nil && (cfg.TestOnly && real || !cfg.TestOnly && !real) {
		return nil, ErrTokenUnavailable
	}
	if real && (hw == nil || hw.public == nil || !hw.public.Equal(cert.PublicKey)) {
		return nil, ErrTokenUnavailable
	}
	s := &Signer{org: cfg.OrgID, seller: cfg.SellerTaxID, cert: cert, token: device, mode: cfg.mode(), binding: cfg.binding(), stopping: make(chan struct{})}
	s.certs = map[string]*x509.Certificate{hashHex(cert.Raw): cert}
	for _, der := range cfg.HistoricalCertificates {
		old, err := x509.ParseCertificate(bytes.Clone(der))
		if err != nil || CheckSellerCertificate(old, cfg.SellerTaxID) != nil {
			return nil, ErrCertificate
		}
		s.certs[hashHex(old.Raw)] = old
	}
	s.trust = x509.VerifyOptions{Roots: cfg.Roots.Clone(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}
	if cfg.Intermediates != nil {
		s.trust.Intermediates = cfg.Intermediates.Clone()
	}
	if !cfg.validJournal() {
		return nil, ErrReview
	}
	block, err := aes.NewCipher(cfg.ArchiveKey)
	if err != nil {
		return nil, ErrReview
	}
	s.archive, err = cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, ErrReview
	}
	s.db, err = cfg.openJournal(device == nil)
	if err != nil {
		return nil, ErrReview
	}
	return s, nil
}

// Close immediately stops admission and then waits for the device and
// durable outcome. The HTTP shutdown deadline must not cut this wait short.
func (s *Signer) Close() error {
	s.stopOnce.Do(func() { close(s.stopping) })
	s.active.Lock()
	defer s.active.Unlock()
	return s.db.Close()
}

func (s *Signer) stopped() bool {
	select {
	case <-s.stopping:
		return true
	default:
		return false
	}
}

func (s *Signer) enter() bool {
	if s.stopped() {
		return false
	}
	s.active.RLock()
	if s.stopped() {
		s.active.RUnlock()
		return false
	}
	return true
}

func canonicalID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u != uuid.Nil && u.String() == id
}

func hashHex(b []byte) string            { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func fingerprint(parts ...string) string { return hashHex([]byte(strings.Join(parts, "\x00"))) }

func (s *Signer) trustedAt(cert *x509.Certificate, at time.Time) bool {
	if _, err := checkCertificate(cert, at); err != nil {
		return false
	}
	opts := s.trust
	opts.CurrentTime = at
	chains, err := cert.Verify(opts)
	return err == nil && len(chains) > 0 && (s.mode == "test" || len(chains[0]) > 1)
}

// Queue for the process-owned device. Abandon canceled waiters before they
// can claim a document. The journal is still authoritative across restarts.
var deviceQueue = make(chan struct{}, 1)

// Sign makes one synchronous attempt. Each SQL write commits independently:
// a crash anywhere after the claim blocks automatic retry, even on restart.
func (s *Signer) Sign(ctx context.Context, a Approval, d Document) (SignedResult, error) {
	var empty SignedResult
	if s.token == nil {
		return empty, ErrTokenUnavailable
	}
	if a.Recheck == nil || !a.Authorize || !a.PrivacyReviewed || a.OrgID != s.org || a.Mode != s.mode ||
		d.Seller.TaxID != s.seller || !canonicalID(a.ActorID) || !canonicalID(a.InvoiceID) ||
		(d.Kind == Receipt && !canonicalID(a.PaymentID)) || (d.Kind == TaxInvoice && a.PaymentID != "") {
		return empty, ErrConflict
	}
	input, err := UnsignedXML(d)
	if err != nil {
		return empty, err
	}
	if hashHex(input) != a.ExpectedSHA256 {
		return empty, ErrConflict
	}
	job := fingerprint(s.mode, s.org, d.Kind, a.InvoiceID)
	number := fingerprint(s.mode, s.org, d.Kind, d.Seller.BranchCode, strings.ToUpper(d.Number))
	certHash := hashHex(s.cert.Raw)
	scope := fingerprint(a.Site, d.Seller.BranchCode)
	proof := fingerprint(job, number, a.PaymentID, a.ExpectedSHA256, scope)
	select {
	case deviceQueue <- struct{}{}:
		defer func() { <-deviceQueue }()
	case <-s.stopping:
		return empty, ErrReview
	case <-ctx.Done():
		return empty, ErrConflict
	}
	if !s.enter() {
		return empty, ErrReview
	}
	defer s.active.RUnlock()
	if ctx.Err() != nil {
		return empty, ErrConflict
	}
	actor := fingerprint(s.org, a.ActorID)
	at := time.Now().UTC()
	if d.CreatedAt.After(at) {
		return empty, ErrConflict
	}
	if !s.trustedAt(s.cert, at) {
		// Expiration stops new work but cannot invalidate a historical signature.
		if prior, e := s.replay(ctx, job, proof, scope, a.ExpectedSHA256, a.Resume); e == nil && prior.XML != "" {
			return prior, nil
		}
		return empty, ErrCertificate
	}
	var claim sql.Result
	if a.Resume == "" {
		claim, err = s.db.ExecContext(ctx, `INSERT INTO signing_jobs
   (job,number_key,proof,scope,source_sha256,certificate_sha256,actor_hash,at_ns,state)
   SELECT ?,?,?,?,?,?,?,?,'signing' FROM journal WHERE binding=?
   ON CONFLICT(job) DO UPDATE SET actor_hash=excluded.actor_hash,at_ns=excluded.at_ns,state='signing'
     WHERE state='cancelled' AND proof=excluded.proof AND certificate_sha256=excluded.certificate_sha256
   ON CONFLICT DO NOTHING`, job, number, proof, scope, a.ExpectedSHA256, certHash, actor, at.UnixNano(), s.binding)
	} else {
		claim, err = s.db.ExecContext(ctx, `UPDATE signing_jobs SET actor_hash=?, at_ns=?, state='signing', resume=''
   WHERE job=? AND proof=? AND resume=? AND state IN ('waiting_pin','waiting_token')
   AND certificate_sha256=? AND EXISTS(SELECT 1 FROM journal WHERE binding=?)`, actor, at.UnixNano(), job, proof, a.Resume, certHash, s.binding)
	}
	if err != nil {
		return empty, ErrReview
	}
	n, err := claim.RowsAffected()
	if err != nil {
		return empty, ErrReview
	}
	if n == 0 {
		return s.replay(ctx, job, proof, scope, a.ExpectedSHA256, a.Resume)
	}

	// Freeze and record SigningTime after device initialization. Reject
	// excessive delay at the last check immediately before C_Sign.
	var blocked error
	ready := func() (time.Time, error) {
		if ctx.Err() != nil || s.stopped() {
			blocked = ErrConflict
			return time.Time{}, blocked
		}
		at = time.Now().UTC()
		if !s.trustedAt(s.cert, at) {
			blocked = ErrCertificate
			return time.Time{}, blocked
		}
		stamp, e := s.db.ExecContext(ctx, "UPDATE signing_jobs SET at_ns=? WHERE job=? AND state='signing'", at.UnixNano(), job)
		if e != nil {
			return time.Time{}, ErrReview
		}
		if n, e := stamp.RowsAffected(); e != nil || n != 1 {
			return time.Time{}, ErrReview
		}
		return at, nil
	}
	// Do the last live read after journal I/O and canonicalization so neither
	// can extend the gap between the authorization decision and C_Sign.
	authorize := func() error {
		blocked = a.Recheck()
		// Local safety bound, not an RD timestamp tolerance.
		now := time.Now()
		if !s.trustedAt(s.cert, now) {
			blocked = ErrCertificate
		}
		if now.Before(at) || now.Sub(at) > time.Second || ctx.Err() != nil || s.stopped() {
			blocked = ErrConflict
		}
		return blocked
	}
	signed, sig, err := signWhenReady(input, s.token, s.cert, ready, authorize)
	result := SignedResult{Mode: s.mode}
	var artifact []byte
	switch {
	case blocked != nil:
		result.Status = "cancelled"
	case errors.Is(err, ErrPINRequired):
		result.Status, result.Resume = "waiting_pin", uuid.NewString()
	case errors.Is(err, ErrTokenUnavailable):
		result.Status, result.Resume = "waiting_token", uuid.NewString()
	case err != nil:
		result.Status = "review"
	default:
		result.Status = "verified"
		if s.mode == "test" {
			result.Status = "test_verified"
		}
		result.SHA256 = hashHex(signed)
		aad := s.aad(job, proof, scope, a.ExpectedSHA256, certHash, result.SHA256, at.UnixNano(), sig)
		if !s.trustedAt(s.cert, time.Now()) {
			// Valid at SigningTime but the certificate expired before the
			// response. Retain sealed evidence which normal replay cannot open.
			result.Status = "review"
			aad = append(aad, ":review"...)
		} else {
			result.XML = string(signed)
		}
		artifact = s.archive.Seal(nil, nil, signed, aad)
	}
	// The request may have been disconnected after the hardware operation.
	// Do not cancel persistence or return XML before the durable commit.
	done, err := s.db.Exec(`UPDATE signing_jobs SET state=?, resume=?, signature=?, signed_sha256=?, artifact=?
          WHERE job=? AND proof=? AND state='signing'`, result.Status, result.Resume, sig, result.SHA256, artifact, job, proof)
	if err != nil {
		return empty, ErrReview
	}
	if n, err := done.RowsAffected(); err != nil || n != 1 || result.Status == "review" {
		return empty, ErrReview
	}
	if blocked != nil {
		return empty, blocked
	}
	return result, nil
}
