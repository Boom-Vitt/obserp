//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math/big"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/etax"
	"github.com/Boom-Vitt/obserp/internal/modules/finance"
)

func TestETaxProvisionServer(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OBSERP_DATA", filepath.Join(home, "data"))
	t.Setenv("PGPASSFILE", filepath.Join(t.TempDir(), "empty"))
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	opts := registerETaxFlags(fs)
	if opts.path != "" || opts.initialize || fs.Lookup("etax-config") != nil || fs.Lookup("etax-initialize") != nil {
		t.Fatal("QA build exposed hardware configuration")
	}
	if (eTaxFlags{initialize: true}).valid(false, 0) || (eTaxFlags{path: "/test"}).valid(true, 0) || !(eTaxFlags{}).valid(false, 0) {
		t.Fatal("initialization must be explicit, separate from relay and disabled by default")
	}
	for _, tc := range []string{"full", "optional", "fixture", "mobile", "relay", "harness", "blank", "bundled", "untrusted host", "demo", "invalid pool", "remote auth", "fixture pack"} {
		t.Run(tc, func(t *testing.T) {
			cfg := daemonConfig{Env: &daemonEnv{DatabaseURL: "postgres://127.0.0.1/example?sslmode=disable"}, etaxConfig: "/nonexistent"}
			mode := "full"
			switch tc {
			case "optional":
				cfg.Env.MFAOptional = "1"
			case "fixture":
				cfg.MemoryFixture = true
			case "mobile":
				cfg.MobileMode = true
			case "relay":
				cfg.MobileRelayOnly = true
			case "harness":
				mode = "harness"
			case "blank":
				cfg.BlankStore = true
			case "bundled":
				cfg.Env.DatabaseURL = ""
			case "untrusted host":
				cfg.Env.DatabaseURL = "postgres://example.invalid/test"
			case "demo":
				cfg.Env.HospitalDemo = "test"
			case "invalid pool":
				cfg.Env.DatabaseURL += "&pool_health_check_period=0s"
			case "remote auth":
				cfg.Env.AuthDatabaseURL = "postgres://example.invalid/test?sslmode=disable"
			case "fixture pack":
				cfg.FixturePack = "hospital"
			}
			if allowedETaxServer(cfg, mode) != (tc == "full") {
				t.Fatal("wrong deployment gate")
			}
		})
	}
	// The fixture build must refuse even before creating data or opening a DB.
	cfg := daemonConfig{Env: &daemonEnv{}, MemoryFixture: true, etaxConfig: "/nonexistent", DataDir: filepath.Join(home, "data")}
	if rt, err := buildDaemon(context.Background(), cfg, ""); rt != nil || !errors.Is(err, errETaxProvision) {
		t.Fatal("fixture accepted signing")
	}
	if _, err := os.Stat(cfg.DataDir); !os.IsNotExist(err) {
		t.Fatal("opened profile before rejecting fixture")
	}
}

func TestETaxProvisionFiles(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, b []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	root := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test root"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{SerialNumber: "0105599111112"}, NotBefore: root.NotBefore, NotAfter: root.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature}
	cert := func(c *x509.Certificate) []byte {
		t.Helper()
		b, err := x509.CreateCertificate(rand.Reader, c, root, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	module := []byte("synthetic library contents, never executed")
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	base := eTaxConfig{OrgID: "11111111-1111-4111-8111-111111111111", SellerTaxID: leaf.Subject.SerialNumber, StateDir: filepath.Join(dir, "journal"),
		Certificate: write("seller.der", cert(leaf)), Roots: []string{write("root.der", cert(root))}, ArchiveKeyFile: write("key.bin", secret),
		Module: write("fixture.so", module), ModuleSHA256: fmt.Sprintf("%x", sha256.Sum256(module)), TokenSerial: "fixture", KeyIDHex: "01"}
	config := func(c eTaxConfig) []byte {
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, tc := range []string{"valid", "missing journal", "wrong seller", "tamper", "pin field", "duplicate", "short key", "zero key", "relative", "symlink", "hard link", "wide config", "wide key", "wide module", "wrong root", "expired", "invalid id", "mock field", "journal in init", "untrusted", "linked parent", "public directory", "history seller"} {
		t.Run(tc, func(t *testing.T) {
			c := base
			init := true
			switch tc {
			case "missing journal":
				init = false
				c.JournalID = c.OrgID
			case "wrong seller":
				c.SellerTaxID = "0105599222224"
			case "history seller":
				old := *leaf
				old.Subject.SerialNumber = "0105599222224"
				c.History = []string{write("other.der", cert(&old))}
			case "untrusted":
				another := *root
				another.Subject.CommonName = "Other root"
				c.Roots = []string{write("other-root.der", cert(&another))}
			case "linked parent":
				link := filepath.Join(dir, "alias")
				if err := os.Symlink(dir, link); err != nil {
					t.Fatal(err)
				}
				c.Module = filepath.Join(link, "fixture.so")
			case "public directory":
				if err := os.Chmod(dir, 0755); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(dir, 0700)
			case "tamper":
				c.ModuleSHA256 = fmt.Sprintf("%064x", 1)
			case "short key":
				c.ArchiveKeyFile = write("short", secret[:31])
			case "zero key":
				c.ArchiveKeyFile = write("zero", make([]byte, 32))
			case "relative":
				c.Module = "driver.so"
			case "symlink":
				c.Certificate = filepath.Join(dir, "link")
				if os.Symlink(base.Certificate, c.Certificate) != nil {
					t.Fatal("symlink")
				}
			case "hard link":
				c.ArchiveKeyFile = filepath.Join(dir, "hard")
				if os.Link(base.ArchiveKeyFile, c.ArchiveKeyFile) != nil {
					t.Fatal("link")
				}
				defer os.Remove(c.ArchiveKeyFile)
			case "wide key":
				if os.Chmod(c.ArchiveKeyFile, 0644) != nil {
					t.Fatal("chmod")
				}
				defer os.Chmod(c.ArchiveKeyFile, 0600)
			case "wide module":
				if os.Chmod(c.Module, 0666) != nil {
					t.Fatal("chmod")
				}
				defer os.Chmod(c.Module, 0600)
			case "wrong root":
				c.Roots = []string{c.Certificate}
			case "expired":
				old := *leaf
				old.NotAfter = now.Add(-time.Minute)
				c.Certificate = write("old.der", cert(&old))
			case "invalid id":
				c.KeyIDHex = "zz"
			case "journal in init":
				c.JournalID = c.OrgID
			}
			b := config(c)
			switch tc {
			case "pin field":
				b = append([]byte("{\"pin\":null,"), b[1:]...)
			case "duplicate":
				b = append([]byte("{\"org_id\":\"\","), b[1:]...)
			case "mock field":
				b = append([]byte("{\"test_only\":true,"), b[1:]...)
			}
			path := write("settings.json", b)
			if tc == "wide config" {
				if os.Chmod(path, 0644) != nil {
					t.Fatal("chmod")
				}
				defer os.Chmod(path, 0600)
			}
			p, err := loadETaxProvision(path, init)
			if p != nil {
				defer p.close()
			}
			if tc == "valid" {
				if err != nil || p == nil || p.cfg.TestOnly || !bytes.Equal(p.cfg.ArchiveKey, secret) {
					t.Fatalf("invalid binding %v", err)
				}
			} else if p != nil || !errors.Is(err, errETaxProvision) {
				t.Fatalf("accepted invalid settings %v", err)
			}
			if _, err := os.Lstat(base.StateDir); !os.IsNotExist(err) {
				t.Fatal("preflight created a journal")
			}
		})
	}
	t.Run("recovery without current certificate or driver", func(t *testing.T) {
		c := base
		c.StateDir = filepath.Join(dir, "archive")
		id, err := etax.InitializeJournal(etax.SigningConfig{StateDir: c.StateDir, OrgID: c.OrgID, SellerTaxID: c.SellerTaxID, ArchiveKey: secret})
		if err != nil {
			t.Fatal(err)
		}
		c.JournalID = id
		old := *leaf
		old.NotAfter = now.Add(-time.Minute)
		c.Certificate = write("expired.der", cert(&old))
		c.Module, c.TokenSerial, c.KeyIDHex, c.ModuleSHA256 = "", "", "", ""
		b := config(c)
		c.RecoveryOnly = true
		raw := config(c)
		p, err := loadETaxProvision(write("archive.json", raw), false)
		if err != nil || p == nil || p.module != nil {
			t.Fatal("recovery requires a live driver or unexpired leaf", err)
		}
		h := finance.NewHandler(nil, nil, nil)
		closeArchive, err := enableETaxRecovery(p, h)
		if err != nil {
			t.Fatal(err)
		}
		defer closeArchive()
		if !bytes.Equal(p.cfg.ArchiveKey, make([]byte, 32)) {
			t.Fatal("archive key not cleared")
		}
		post := func(path string) int {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("POST", "/api/v2/finance/invoices/"+c.OrgID+"/etax/"+path, nil))
			return w.Code
		}
		if post("sign") != 404 || post("recover") == 404 {
			t.Fatal("wrong routes in archive-only mode")
		}
		if p, err := loadETaxProvision(write("archive.json", b), false); err == nil || p != nil {
			t.Fatal("silently downgraded signing mode")
		}
	})
	t.Run("restart preflight", func(t *testing.T) {
		if err := os.Mkdir(base.StateDir, 0700); err != nil {
			t.Fatal(err)
		}
		// An inert file only. OpenSigner validates the actual binding later.
		write("journal/etax-hardware.sqlite", []byte("synthetic preflight"))
		if _, err := loadETaxProvision(write("settings.json", config(base)), true); !errors.Is(err, errETaxProvision) {
			t.Fatal("would reinitialize an existing journal")
		}
		base.JournalID = base.OrgID
		p, err := loadETaxProvision(write("settings.json", config(base)), false)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(base.Module, base.Module+".checked"); err != nil {
			t.Fatal(err)
		}
		write("fixture.so", []byte("different"))
		held := make([]byte, len(module))
		if _, err := p.module.ReadAt(held, 0); err != nil || !bytes.Equal(held, module) {
			t.Fatal("lost verified module")
		}
		if err := p.close(); err != nil || !bytes.Equal(p.cfg.ArchiveKey, make([]byte, 32)) {
			t.Fatal("archive key not cleared")
		}
	})
}
