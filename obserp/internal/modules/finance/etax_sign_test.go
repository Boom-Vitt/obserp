package finance

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/etax"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

type trialToken struct {
	key    *rsa.PrivateKey
	calls  atomic.Int32
	locked atomic.Bool
	delay  func(int32)
}

func (t *trialToken) SignSHA512(digest []byte) ([]byte, error) {
	n := t.calls.Add(1)
	if t.delay != nil {
		t.delay(n)
	}
	if t.locked.Load() {
		return nil, etax.ErrPINRequired
	}
	return rsa.SignPKCS1v15(rand.Reader, t.key, crypto.SHA512, digest)
}

func testETaxSigningHTTP(t *testing.T, store *stubFinanceStore, now time.Time, endpoint, tax, receipt string) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{SerialNumber: "0105599111112", CommonName: "HTTP TEST ONLY"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err = x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	token := &trialToken{key: key}
	owner := makeFinanceActor(t, now, erpwire.Owner, "finance:access", "finance:approve")
	actors := map[string]erpwire.Actor{
		"owner": owner, "reader": makeFinanceActor(t, now, erpwire.Owner, "finance:access"),
		"admin": makeFinanceActor(t, now, erpwire.Admin, "finance:access", "finance:approve"),
	}
	grant := erpwire.RoleGrant{RoleKey: "owner", Permissions: []string{"finance:access", "finance:approve"}, SiteCodes: []string{"EAST"}, ApprovalLimitSatang: 500000}
	actors["east"], err = erpwire.BindActor(erpwire.VerifiedIdentity{UserID: owner.UserID(), Assurance: erpwire.AAL2, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true},
		erpwire.Membership{Role: erpwire.Owner, UserID: owner.UserID(), OrgID: owner.OrgID(), Permissions: grant.Permissions, RoleGrants: []erpwire.RoleGrant{grant}, OperatingSite: "EAST"}, false, now)
	if err != nil {
		t.Fatal(err)
	}
	cfg := etax.SigningConfig{OrgID: owner.OrgID(), SellerTaxID: "0105599111112", StateDir: filepath.Join(t.TempDir(), "test"),
		CertificateDER: der, Roots: x509.NewCertPool(), TestOnly: true}
	cfg.Roots.AddCert(cert)
	cfg.ArchiveKey = make([]byte, 32)
	if _, err = rand.Read(cfg.ArchiveKey); err != nil {
		t.Fatal(err)
	}
	cfg.JournalID, err = etax.InitializeJournal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var resolves atomic.Int32
	var server *httptest.Server
	var baseURL string
	var do func(*http.Request) (*http.Response, error)
	var signer *etax.Signer
	stop := func() {
		if server != nil {
			server.Close()
		}
		if signer != nil {
			_ = signer.Close()
		}
	}
	defer stop()
	start := func(enabled bool, clock time.Time) {
		h := NewHandler(store, func(r *http.Request) (context.Context, erpwire.Actor, error) {
			if r.Header.Get("Test-Actor") == "revoked" {
				if resolves.Add(1) == 1 {
					return r.Context(), owner, nil
				}
				return r.Context(), actors["reader"], nil
			}
			return r.Context(), actors[r.Header.Get("Test-Actor")], nil
		}, func() time.Time { return clock })
		if enabled {
			signer, err = etax.OpenSigner(cfg, token)
			if err != nil {
				t.Fatal(err)
			}
			h.EnableETaxSigning(signer)
		}
		// The same integration test can also run across a real loopback socket.
		if os.Getenv("OBSERP_ETAX_TEST_LOOPBACK") == "1" {
			server = httptest.NewServer(h)
			baseURL, do = server.URL, server.Client().Do
		} else {
			baseURL = "http://example.test"
			do = func(req *http.Request) (*http.Response, error) {
				response := httptest.NewRecorder()
				h.ServeHTTP(response, req)
				return response.Result(), nil
			}
		}
	}
	post := func(who, site, path, body string, want int) etax.SignedResult {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, baseURL+endpoint+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Test-Actor", who)
		if site != "" {
			req.Header.Set(rpcutil.OperatingSiteHeader, site)
		}
		resp, err := do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want {
			t.Fatalf("HTTP %s: got %d want %d: %v", path, resp.StatusCode, want, err)
		}
		if want != 404 && resp.Header.Get("Cache-Control") != "private, no-store" {
			t.Fatal("cacheable signing result")
		}
		var result etax.SignedResult
		if want >= 400 {
			if strings.Contains(string(data), "01055") || strings.Contains(string(data), "xml") {
				t.Fatal("leaked document")
			}
			return result
		}
		if err = json.Unmarshal(data, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	start(false, now)
	post("owner", "*", "/sign", tax, 404)
	stop()
	start(true, now)
	prepare := func(body string) string {
		result := post("reader", "*", "", body, 200)
		if result.Status != "awaiting_signature" || result.XML == "" {
			t.Fatal("unexpected preparation")
		}
		return strings.Replace(body, "{", `{"authorize":true,"privacy_review":true,"signing_mode":"test","expected_sha256":"`+result.SHA256+`",`, 1)
	}
	tx, rc := prepare(tax), prepare(receipt)
	testQueuedApprovals(t, store, cfg, key, now, endpoint, tx, rc)
	sign := func(data string, want int) etax.SignedResult {
		t.Helper()
		return post("owner", "*", "/sign", data, want)
	}
	post("owner", "*", "", tx, 400)
	post("admin", "*", "/sign", tx, 403)
	post("reader", "*", "/sign", tx, 403)
	post("owner", "EAST", "/sign", tx, 409)
	post("east", "EAST", "/sign", tx, 403)
	post("owner", "", "/sign", tx, 400)
	sign(tax, 400)
	sign(strings.Replace(tx, `"authorize":true`, `"authorize":false`, 1), 400)
	sign(strings.Replace(tx, `"privacy_review":true`, `"privacy_review":false`, 1), 400)
	sign(strings.Replace(tx, "22222222-", "33333333-", 1), 409)
	sign(strings.Replace(tx, `"test"`, `"hardware"`, 1), 409)
	sign(strings.Replace(tx, "TX-00002", "TX-00003", 1), 409)
	sign(strings.Replace(tx, "10200", "10400", 1), 409)
	sign(strings.Replace(tx, `"building_number":"1"`, `"building_number":"เบาหวาน"`, 1), 422)
	sign(strings.Replace(tx, "{", `{"pin":"forbidden",`, 1), 400)
	sign(strings.Replace(tx, "{", `{"xml":"untrusted",`, 1), 400)
	sign(strings.Replace(rc, "RC-001", "RC-002", 1), 409)
	sign(strings.Replace(rc, "11:18", "11:17", 1), 409)
	sign(strings.Replace(rc, "11:18", "", 1), 422)
	if token.calls.Load() != 0 {
		t.Fatal("token used before consent")
	}
	check := func(r etax.SignedResult, code string) {
		if r.Mode != "test" || r.Status != "test_verified" || !strings.Contains(r.XML, ">"+code+"<") ||
			!strings.Contains(r.XML, "<ds:Signature ") || r.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(r.XML))) {
			t.Fatalf("wrong verified %s result", code)
		}
	}
	post("revoked", "*", "/sign", tx, 403)
	first := sign(tx, 200)
	check(first, "388")
	if first != sign(tx, 200) || token.calls.Load() != 1 {
		t.Fatal("re-signed 388")
	}
	token.locked.Store(true)
	wait := sign(rc, 202)
	if wait.Status != "waiting_pin" || wait.XML != "" || wait.SHA256 != "" || wait.Resume == "" {
		t.Fatal("PIN pending reported success")
	}
	stop()
	start(true, now.Add(time.Minute))
	token.locked.Store(false)
	if first != sign(tx, 200) || wait != sign(rc, 202) || token.calls.Load() != 2 {
		t.Fatal("retried on restart")
	}
	resume := strings.Replace(rc, "{", `{"resume":"`+wait.Resume+`",`, 1)
	post("reader", "*", "/sign", resume, 403)
	payment := store.rows["invoice_receipts"][0]
	payment["verification_state"] = "pending"
	sign(resume, 404)
	payment["verification_state"] = "verified"
	second := sign(resume, 200)
	check(second, "T01")
	payment["verification_state"] = "pending"
	var proof struct {
		ExpectedSHA256 string `json:"expected_sha256"`
	}
	if err = json.Unmarshal([]byte(rc), &proof); err != nil {
		t.Fatal(err)
	}
	recovery := `{"org_id":"` + owner.OrgID() + `","kind":"receipt","expected_sha256":"` + proof.ExpectedSHA256 + `"}`
	post("reader", "*", "/recover", recovery, 403)
	post("east", "EAST", "/recover", recovery, 403)
	post("owner", "EAST", "/recover", recovery, 409)
	post("owner", "*", "/recover", strings.Replace(recovery, "22222222-", "33333333-", 1), 409)
	invoice := store.rows["invoices"][0]
	invoice["operating_site_code"] = "EAST"
	post("owner", "*", "/recover", recovery, 404)
	invoice["operating_site_code"] = "WEST"
	invoice["branch_code"] = "00003"
	post("owner", "*", "/recover", recovery, 404)
	invoice["branch_code"] = "00002"
	if got := post("owner", "*", "/recover", recovery, 200); got.Status != "test_archived" || got.XML != second.XML || got.SHA256 != second.SHA256 {
		t.Fatal("changed payment lost original receipt")
	}
	payment["verification_state"] = "verified"
	if second != sign(rc, 200) || token.calls.Load() != 3 {
		t.Fatal("did not reuse receipt")
	}
}
