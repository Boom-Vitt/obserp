package etax

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"
)

// The encrypted artifact is authenticated against its immutable journal
// context. Never use a signer certificate obtained from the XML as a trust root.
func (s *Signer) aad(job, proof, scope, source, cert, signed string, ns int64, sig []byte) []byte {
	return []byte(fingerprint(s.binding, job, proof, scope, source, cert, signed, strconv.FormatInt(ns, 10), hashHex(sig)))
}

// Recovery identifies the original document after a current scoped read of
// the parent invoice. A reversal can change payment evidence, never this file.
type Recovery struct {
	OrgID, InvoiceID, Kind, Site, Branch, ExpectedSHA256 string
}

func (s *Signer) Recover(ctx context.Context, r Recovery) (SignedResult, error) {
	if !s.enter() {
		return SignedResult{}, ErrReview
	}
	defer s.active.RUnlock()
	if r.OrgID != s.org || !canonicalID(r.InvoiceID) || r.Kind != Receipt && r.Kind != TaxInvoice || !digits(r.Branch, 5) {
		return SignedResult{}, ErrConflict
	}
	job := fingerprint(s.mode, s.org, r.Kind, r.InvoiceID)
	result, err := s.replay(ctx, job, "", fingerprint(r.Site, r.Branch), r.ExpectedSHA256, "")
	if err != nil {
		return SignedResult{}, err
	}
	if result.XML == "" {
		return SignedResult{}, ErrReview
	}
	result.Status = "archived"
	if s.mode == "test" {
		result.Status = "test_archived"
	}
	return result, nil
}

func (s *Signer) replay(ctx context.Context, job, proof, scope, source, resume string) (SignedResult, error) {
	var empty SignedResult
	result := SignedResult{Mode: s.mode}
	var ns int64
	var sig, artifact []byte
	var stored, certHash string
	err := s.db.QueryRowContext(ctx, `SELECT state,resume,at_ns,signature,signed_sha256,artifact,proof,certificate_sha256
 FROM signing_jobs WHERE job=? AND scope=? AND source_sha256=? AND EXISTS(SELECT 1 FROM journal WHERE binding=?)`,
		job, scope, source, s.binding).Scan(&result.Status, &result.Resume, &ns, &sig, &result.SHA256, &artifact, &stored, &certHash)
	if errors.Is(err, sql.ErrNoRows) || proof != "" && stored != proof {
		return empty, ErrConflict
	}
	if err != nil {
		return empty, ErrReview
	}
	switch result.Status {
	case "waiting_pin", "waiting_token":
		if resume != "" || certHash != hashHex(s.cert.Raw) {
			return empty, ErrConflict
		}
		return result, nil
	case "verified", "test_verified":
		if (result.Status == "test_verified") != (s.mode == "test") {
			return empty, ErrReview
		}
	default:
		return empty, ErrReview
	}
	at := time.Unix(0, ns)
	cert := s.certs[certHash]
	if cert == nil || !s.trustedAt(cert, at) {
		return empty, ErrReview
	}
	signed, err := s.archive.Open(nil, nil, artifact, s.aad(job, stored, scope, source, certHash, result.SHA256, ns, sig))
	if err != nil || hashHex(signed) != result.SHA256 {
		return empty, ErrReview
	}
	// Parse only the exact envelope we created. Treat an unknown format as
	// requiring review, never as permission to sign again.
	head, _, ok := bytes.Cut(signed, []byte("<ds:Signature "))
	_, tail, closed := bytes.Cut(signed, []byte("</ds:Signature>"))
	input := append(bytes.Clone(head), tail...)
	if !ok || !closed || hashHex(input) != source || verifyXML(input, signed, cert, at) != nil {
		return empty, ErrReview
	}
	result.XML = string(signed)
	return result, nil
}
