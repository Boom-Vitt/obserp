//go:build linux || darwin

package main

import (
	"bytes"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Boom-Vitt/obserp/internal/etax"
	"github.com/Boom-Vitt/obserp/internal/modules/finance"
	"github.com/google/uuid"
)

// Every certificate path denotes exactly one DER certificate. Never use
// ambient system trust, an inline secret, or an operator-selectable test mode.
type eTaxConfig struct {
	RecoveryOnly   bool     `json:"recovery_only"`
	OrgID          string   `json:"org_id"`
	SellerTaxID    string   `json:"seller_tax_id"`
	StateDir       string   `json:"state_dir"`
	JournalID      string   `json:"journal_id"`
	ArchiveKeyFile string   `json:"archive_key_file"`
	Certificate    string   `json:"certificate"`
	Roots          []string `json:"roots"`
	Intermediates  []string `json:"intermediates"`
	History        []string `json:"historical_certificates"`
	Module         string   `json:"module"`
	ModuleSHA256   string   `json:"module_sha256"`
	TokenSerial    string   `json:"token_serial"`
	KeyIDHex       string   `json:"key_id_hex"`
}

type eTaxProvision struct {
	recoveryOnly bool
	cfg          etax.SigningConfig
	module       *os.File
	serial       string
	keyID        []byte
	public       *rsa.PublicKey
}

func (p *eTaxProvision) close() error {
	clear(p.cfg.ArchiveKey)
	if p.module == nil {
		return nil
	}
	return p.module.Close()
}

// The immediate private directory belongs to the service account. All
// ancestors must prevent other users from replacing its path components.
func trustedETaxParent(path string, private bool) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return false
	}
	parent := filepath.Dir(path)
	for dir := parent; ; dir = filepath.Dir(dir) {
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() {
			return false
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			return false
		}
		owner := st.Uid == uint32(os.Geteuid())
		if dir == parent && private && (!owner || fi.Mode().Perm()&0077 != 0) {
			return false
		}
		if !owner && st.Uid != 0 {
			return false
		}
		if fi.Mode().Perm()&0022 != 0 && !(dir != parent && st.Uid == 0 && fi.Mode()&os.ModeSticky != 0) {
			return false
		}
		if dir == "/" {
			return true
		}
	}
}

// Only the native library may be system-owned and readable by others.
func openETaxFile(path string, module bool) (*os.File, error) {
	if !trustedETaxParent(path, !module) {
		return nil, errETaxProvision
	}
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() {
		return nil, errETaxProvision
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errETaxProvision
	}
	info, err := f.Stat()
	if err == nil && os.SameFile(before, info) && info.Mode().IsRegular() && info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0 {
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink == 1 {
			owner := st.Uid == uint32(os.Geteuid())
			if module && (owner || st.Uid == 0) && info.Mode().Perm()&0022 == 0 ||
				!module && owner && info.Mode().Perm() & ^os.FileMode(0600) == 0 {
				return f, nil
			}
		}
	}
	_ = f.Close()
	return nil, errETaxProvision
}

func readETaxFile(path string, limit int64) ([]byte, error) {
	f, err := openETaxFile(path, false)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(b) == 0 || int64(len(b)) > limit {
		clear(b)
		return nil, errETaxProvision
	}
	return b, nil
}

func eTaxCertificate(path string) (*x509.Certificate, error) {
	b, err := readETaxFile(path, 1<<20)
	if err != nil {
		return nil, err
	}
	c, err := x509.ParseCertificate(b)
	if err != nil {
		return nil, errETaxProvision
	}
	return c, nil
}

func eTaxAuthorities(files []string) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	for _, path := range files {
		c, err := eTaxCertificate(path)
		if err != nil || !c.IsCA || !c.BasicConstraintsValid || c.KeyUsage&x509.KeyUsageCertSign == 0 {
			return nil, errETaxProvision
		}
		pool.AddCert(c)
	}
	return pool, nil
}

func validETaxUUID(s string) bool {
	u, err := uuid.Parse(s)
	return err == nil && u != uuid.Nil && u.String() == s
}

func loadETaxProvision(path string, initialize bool) (*eTaxProvision, error) {
	b, err := readETaxFile(path, 1<<20)
	if err != nil {
		return nil, err
	}
	defer clear(b)
	var c eTaxConfig
	if json.Unmarshal(b, &c, json.RejectUnknownMembers(true)) != nil || !validETaxUUID(c.OrgID) ||
		!trustedETaxParent(c.StateDir, true) || len(c.Roots) == 0 || initialize && c.RecoveryOnly {
		return nil, errETaxProvision
	}
	if !c.RecoveryOnly && (c.TokenSerial == "" || len(c.TokenSerial) > 16 || strings.TrimSpace(c.TokenSerial) != c.TokenSerial || strings.ContainsRune(c.TokenSerial, 0)) {
		return nil, errETaxProvision
	}
	if initialize {
		if _, err := os.Lstat(c.StateDir); c.JournalID != "" || !os.IsNotExist(err) {
			return nil, errETaxProvision
		}
	} else {
		if !validETaxUUID(c.JournalID) {
			return nil, errETaxProvision
		}
		f, err := openETaxFile(filepath.Join(c.StateDir, "etax-hardware.sqlite"), false)
		if err != nil {
			return nil, errETaxProvision
		}
		_ = f.Close()
	}
	keyID, err := hex.DecodeString(c.KeyIDHex)
	if !c.RecoveryOnly && (err != nil || len(keyID) == 0) {
		return nil, errETaxProvision
	}
	leaf, err := eTaxCertificate(c.Certificate)
	if err != nil || etax.CheckSellerCertificate(leaf, c.SellerTaxID) != nil || leaf.IsCA || leaf.SerialNumber.Sign() <= 0 ||
		leaf.KeyUsage&(x509.KeyUsageDigitalSignature|x509.KeyUsageContentCommitment) == 0 {
		return nil, errETaxProvision
	}
	pub, ok := leaf.PublicKey.(*rsa.PublicKey)
	if !ok || pub.N.BitLen() < 2048 {
		return nil, errETaxProvision
	}
	roots, err := eTaxAuthorities(c.Roots)
	if err != nil {
		return nil, err
	}
	intermediates, err := eTaxAuthorities(c.Intermediates)
	if err != nil {
		return nil, err
	}
	// Recovery verifies the pinned leaf and chain at each archived
	// SigningTime. Initialization and issuance always require current trust.
	if !c.RecoveryOnly {
		chains, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}})
		if err != nil || len(chains) == 0 || len(chains[0]) < 2 {
			return nil, errETaxProvision
		}
	}
	cfg := etax.SigningConfig{OrgID: c.OrgID, SellerTaxID: c.SellerTaxID, StateDir: c.StateDir, JournalID: c.JournalID,
		CertificateDER: leaf.Raw, Roots: roots, Intermediates: intermediates}
	// Historical chains are verified at the original signing time on replay.
	for _, path := range c.History {
		old, err := eTaxCertificate(path)
		if err != nil || etax.CheckSellerCertificate(old, c.SellerTaxID) != nil || old.IsCA {
			return nil, errETaxProvision
		}
		cfg.HistoricalCertificates = append(cfg.HistoricalCertificates, old.Raw)
	}
	var module *os.File
	if !c.RecoveryOnly {
		module, err = openETaxFile(c.Module, true)
		if err != nil {
			return nil, err
		}
		h := sha256.New()
		const maxModuleBytes = 512 << 20
		n, err := io.Copy(h, io.LimitReader(module, maxModuleBytes+1))
		if err != nil || n == 0 || n > maxModuleBytes || hex.EncodeToString(h.Sum(nil)) != c.ModuleSHA256 {
			_ = module.Close()
			return nil, errETaxProvision
		}
	}
	cfg.ArchiveKey, err = readETaxFile(c.ArchiveKeyFile, 32)
	if err != nil || len(cfg.ArchiveKey) != 32 || bytes.Equal(cfg.ArchiveKey, make([]byte, 32)) {
		clear(cfg.ArchiveKey)
		if module != nil {
			_ = module.Close()
		}
		return nil, errETaxProvision
	}
	return &eTaxProvision{recoveryOnly: c.RecoveryOnly, cfg: cfg, module: module, serial: c.TokenSerial, keyID: keyID, public: pub}, nil
}

func initializeETax(path string) (string, error) {
	if !etaxAvailable() {
		return "", errETaxProvision
	}
	p, err := loadETaxProvision(path, true)
	if err != nil {
		return "", err
	}
	defer p.close()
	return etax.InitializeJournal(p.cfg)
}

func enableETaxSigning(path string, h *finance.Handler) (func() error, error) {
	if !etaxAvailable() || h == nil {
		return nil, errETaxProvision
	}
	p, err := loadETaxProvision(path, false)
	if err != nil {
		return nil, err
	}
	if p.recoveryOnly {
		return enableETaxRecovery(p, h)
	}
	// Load the exact file descriptor just hashed, never reopen a replaceable
	// pathname. Keep it alive until the driver has been finalized.
	driverPath := fmt.Sprintf("/proc/self/fd/%d", p.module.Fd())
	token, err := etax.OpenPKCS11(driverPath, p.serial, p.keyID, p.public)
	if err != nil {
		_ = p.close()
		return nil, errETaxProvision
	}
	signer, err := etax.OpenSigner(p.cfg, token)
	clear(p.cfg.ArchiveKey)
	if err != nil {
		_ = token.Close()
		_ = p.close()
		return nil, errETaxProvision
	}
	h.EnableETaxSigning(signer)
	return func() error {
		// Stop admission and drain pending signatures before unloading.
		drainErr := signer.Close()
		return errors.Join(drainErr, token.Close(), p.close())
	}, nil
}

// Recovery is an explicit operator choice. A failed device or invalid
// signing configuration must never switch the service into another mode.
func enableETaxRecovery(p *eTaxProvision, h *finance.Handler) (func() error, error) {
	defer p.close()
	if !p.recoveryOnly || p.module != nil || p.cfg.TestOnly || h == nil {
		return nil, errETaxProvision
	}
	archive, err := etax.OpenArchive(p.cfg)
	if err != nil {
		return nil, errETaxProvision
	}
	h.EnableETaxRecovery(archive)
	return archive.Close, nil
}
