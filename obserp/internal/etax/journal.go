package etax

import (
	"bytes"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/asn1"
	"net/url"
	"os"
	"path/filepath"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
	"github.com/ncruces/go-sqlite3/driver"
)

// CheckSellerCertificate accepts only one exact corporate ID in the signed
// subject serialNumber. Do not infer ownership from a CN or a vendor prefix.
func CheckSellerCertificate(c *x509.Certificate, seller string) error {
	if c == nil || !phiguard.CompanyTaxID(seller) {
		return ErrCertificate
	}
	var subject pkix.RDNSequence
	if rest, err := asn1.Unmarshal(c.RawSubject, &subject); err != nil || len(rest) != 0 {
		return ErrCertificate
	}
	found := false
	for _, rdn := range subject {
		for _, attr := range rdn {
			if attr.Type.Equal(asn1.ObjectIdentifier{2, 5, 4, 5}) {
				id, ok := attr.Value.(string)
				if found || !ok || id != seller {
					return ErrCertificate
				}
				found = true
			}
		}
	}
	if !found {
		return ErrCertificate
	}
	return nil
}

func (cfg SigningConfig) mode() string {
	if cfg.TestOnly {
		return "test"
	}
	return "hardware"
}

func (cfg SigningConfig) validJournal() bool {
	return filepath.IsAbs(cfg.StateDir) && filepath.Clean(cfg.StateDir) == cfg.StateDir &&
		canonicalID(cfg.OrgID) && phiguard.CompanyTaxID(cfg.SellerTaxID) &&
		len(cfg.ArchiveKey) == 32 && !bytes.Equal(cfg.ArchiveKey, make([]byte, 32))
}

func (cfg SigningConfig) journalFile() string {
	return filepath.Join(cfg.StateDir, "etax-"+cfg.mode()+".sqlite")
}

func (cfg SigningConfig) binding() string {
	return fingerprint("etax-v1", cfg.JournalID, cfg.journalFile(), cfg.OrgID, cfg.SellerTaxID, cfg.mode(), hashHex(cfg.ArchiveKey))
}

func (cfg SigningConfig) connect(readOnly bool) (*sql.DB, error) {
	// Never allow SQLite to recreate the file, even if a mount disappears between checks.
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(cfg.journalFile()), RawQuery: "mode=rw&_pragma=busy_timeout(3000)&_pragma=synchronous(FULL)"}
	if readOnly {
		uri.RawQuery = "mode=ro&_pragma=busy_timeout(3000)&_pragma=query_only(ON)"
	}
	db, err := driver.Open(uri.String())
	if err != nil {
		return nil, ErrReview
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// InitializeJournal is an explicit one-time operator action. Never call it
// from normal startup or as recovery from a failed OpenSigner.
func InitializeJournal(cfg SigningConfig) (string, error) {
	if !cfg.validJournal() || cfg.JournalID != "" || os.Mkdir(cfg.StateDir, 0700) != nil {
		return "", ErrReview
	}
	f, err := os.OpenFile(cfg.journalFile(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil || f.Close() != nil {
		return "", ErrReview
	}
	db, err := cfg.connect(false)
	if err != nil {
		return "", ErrReview
	}
	defer db.Close()
	cfg.JournalID = uuid.NewString()
	_, err = db.Exec(`
 CREATE TABLE journal(binding TEXT PRIMARY KEY) STRICT;
 CREATE TABLE signing_jobs(
     job TEXT PRIMARY KEY, number_key TEXT NOT NULL UNIQUE, proof TEXT NOT NULL, scope TEXT NOT NULL,
     source_sha256 TEXT NOT NULL, certificate_sha256 TEXT NOT NULL, actor_hash TEXT NOT NULL,
     at_ns INTEGER NOT NULL, state TEXT NOT NULL, resume TEXT NOT NULL DEFAULT '',
     signature BLOB, signed_sha256 TEXT NOT NULL DEFAULT '', artifact BLOB
 ) STRICT;
 CREATE TABLE signing_history(
     job TEXT NOT NULL, actor_hash TEXT NOT NULL, at_ns INTEGER NOT NULL, state TEXT NOT NULL
 ) STRICT;
 CREATE TRIGGER remember_signing_state BEFORE UPDATE OF state ON signing_jobs
 BEGIN
     INSERT INTO signing_history VALUES (OLD.job, OLD.actor_hash, OLD.at_ns, OLD.state);
 END;`)
	if err != nil {
		return "", ErrReview
	}
	if _, err := db.Exec("INSERT INTO journal VALUES (?)", cfg.binding()); err != nil {
		return "", ErrReview
	}
	return cfg.JournalID, nil
}

func (cfg SigningConfig) openJournal(readOnly bool) (*sql.DB, error) {
	if !cfg.validJournal() || !canonicalID(cfg.JournalID) {
		return nil, ErrReview
	}
	dir, err := os.Lstat(cfg.StateDir)
	if err != nil || !dir.IsDir() || dir.Mode().Perm()&0077 != 0 {
		return nil, ErrReview
	}
	f, err := os.Lstat(cfg.journalFile())
	if err != nil || !f.Mode().IsRegular() || f.Mode().Perm()&0077 != 0 {
		return nil, ErrReview
	}
	db, err := cfg.connect(readOnly)
	if err != nil {
		return nil, ErrReview
	}
	var binding string
	if err = db.QueryRow("SELECT binding FROM journal").Scan(&binding); err != nil || binding != cfg.binding() {
		_ = db.Close()
		return nil, ErrReview
	}
	return db, nil
}
