package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// Set OBSERP_QA_OCR_PYTHON and OBSERP_QA_OCR_MODEL (a vision chat checkpoint such as
// ~/.data-factory/mlx-models/mlx-community--Qwen3.5-4B-MLX-4bit, or an OCR parser with
// OBSERP_QA_OCR_CHAT_MODEL) together for hardware QA.
// Trust provisioning uses the real validators and a disposable policy store.
func TestDirectReceiptScan(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("requires Apple Silicon")
	}
	if os.Getenv("OBSERP_RECEIPT_CHILD") == "" {
		cmd := exec.Command(os.Args[0], "-test.v", "-test.run=^TestDirectReceiptScan$")
		cmd.Env = append(os.Environ(), "OBSERP_RECEIPT_CHILD=1")
		out, err := cmd.CombinedOutput()
		t.Log(string(out))
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	bundle.ApplyHostInferencePolicy()
	t.Setenv("OBSERP_LOCAL_MODELS", "1")
	var accepts atomic.Int64
	sentinel := httptest.NewUnstartedServer(http.NotFoundHandler())
	sentinel.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			accepts.Add(1)
		}
	}
	sentinel.Start()
	defer sentinel.Close()
	env := testEnv()
	env.AIBaseURL, env.MLXHost = sentinel.URL, sentinel.URL
	defaultLlamaOrigin, defaultMLXOrigin, defaultVLLMOrigin = sentinel.URL, sentinel.URL, sentinel.URL
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	owner := loginFixtureDaemon(t, ts, ts.Client())
	const password = "Receipt-Fixture-42!"
	addFrontierTestUser(t, rt, fixtureOrgID, fixtureOrgName, "receipt-member@example.test", password, erpwire.Member)
	member := loginUserForFrontier(t, ts.Client(), ts.URL, "receipt-member@example.test", password)
	addFrontierTestUser(t, rt, "00000000-0000-4000-8000-000000000099", "Receipt QA", "receipt-other@example.test", password, erpwire.Owner)
	other := loginUserForFrontier(t, ts.Client(), ts.URL, "receipt-other@example.test", password)

	type sample struct {
		name, thai, english, amount string
		satang                      int64
	}
	samples := []sample{{"a", "ร้านมะลิ", "MALI", "128.50", 12850}, {"b", "ร้านมะนาว", "LIME", "973.25", 97325}}
	load := func(s sample) ([]byte, string) {
		png, err := os.ReadFile("testdata/direct_ocr/" + s.name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		return png, base64.StdEncoding.EncodeToString(png)
	}
	scan := func(cookie *http.Cookie, img, model string, status int) []byte {
		res := doSameOriginReq(t, ts.Client(), "POST", ts.URL, "/api/v2/ai/ocr/scan", map[string]any{
			"image_base64": img, "filename": "receipt.png", "mode": "accounting", "model": model,
		}, cookie)
		body := readAllClose(t, res)
		if res.StatusCode != status {
			t.Fatalf("scan HTTP %d, expected %d: %.200s", res.StatusCode, status, body)
		}
		return body
	}
	history := func() []byte {
		res := doSameOriginReq(t, ts.Client(), "GET", ts.URL, "/api/v2/ai/ocr/history", nil, owner)
		if res.StatusCode != 200 {
			t.Fatal(res.StatusCode)
		}
		return readAllClose(t, res)
	}
	before := history()
	const catalogModel = datafactory.DefaultMLXChat
	checkEngines := func(available bool) string {
		res := doSameOriginReq(t, ts.Client(), "GET", ts.URL, "/api/v2/ai/ocr/engines", nil, owner)
		var listing struct {
			Available bool
			Provider  string
			Engines   []ocrEngineInfo
		}
		if err := json.Unmarshal(readAllClose(t, res), &listing); err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != 200 || listing.Provider != "mlx" || listing.Available != available || listing.Engines == nil ||
			(available && len(listing.Engines) != 1) || (!available && len(listing.Engines) != 0) {
			t.Fatalf("incorrect engine listing: %+v", listing)
		}
		if available {
			return listing.Engines[0].ID
		}
		return ""
	}
	checkEngines(false)
	_, img := load(samples[0])
	scan(nil, img, "", 401)
	for _, tc := range []struct{ image, code string }{{"", "image_required"}, {"___", "invalid_base64_image"}, {"aGVsbG8=", "invalid_raster"}} {
		body := scan(owner, tc.image, "", 400)
		if !bytes.Contains(body, []byte(tc.code)) {
			t.Fatalf("expected %s", tc.code)
		}
	}
	for _, cookie := range []*http.Cookie{member, other} {
		scan(cookie, img, "obserp-df-000000000000-foreign", 403)
		scan(cookie, img, "cloud", 403)
	}
	for _, s := range samples {
		_, image := load(s)
		body := scan(owner, image, "", 422)
		if !bytes.Contains(body, []byte("mlx_vision_unavailable")) || bytes.Contains(body, []byte("raw_text")) {
			t.Fatalf("unexpected refusal: %s", body)
		}
	}
	// A once-installed model can outlive its trust grant in the planner cache.
	// Both the probe and the actual scan must revalidate the selected path.
	rt.rolePlans.mu.Lock()
	rt.rolePlans.plan = []datafactory.LocalRoleBackend{{Role: "ocr", Backend: "mlx", Model: catalogModel, Path: t.TempDir()}}
	rt.rolePlans.at = time.Now()
	rt.rolePlans.mu.Unlock()
	checkEngines(false)
	scan(owner, img, catalogModel, 422)
	scan(owner, img, "SuraponOCR/typhoon-ocr2-0.8b:latest", 422)
	if !bytes.Equal(before, history()) {
		t.Fatal("refused scan changed history")
	}
	t.Log("anonymous 401; member and foreign owner denied derived/cloud 403; malformed 400; both images unavailable 422; history unchanged")
	checkTransport := func() {
		if n := accepts.Load(); n != 0 {
			t.Fatalf("app opened %d legacy connections", n)
		}
		res, err := sentinel.Client().Get(sentinel.URL + "/positive-control")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if accepts.Load() != 1 {
			t.Fatal("transport positive control failed")
		}
		t.Log("legacy TCP accepts during app requests=0; independent positive control=1")
	}
	defer checkTransport()

	python, model := os.Getenv("OBSERP_QA_OCR_PYTHON"), os.Getenv("OBSERP_QA_OCR_MODEL")
	if python == "" && model == "" {
		return
	}
	if _, err := rt.dataFactory.TrustMLXRuntime(t.Context(), python); err != nil {
		t.Fatal(err)
	}
	// An OCR parser checkpoint (OpenThai2.2 OCR) needs a chat checkpoint to extract the fields:
	// OBSERP_QA_OCR_CHAT_MODEL names it.
	for _, dir := range []string{model, os.Getenv("OBSERP_QA_OCR_CHAT_MODEL")} {
		if dir == "" {
			continue
		}
		if _, err := rt.dataFactory.TrustMLXModelDir(dir); err != nil {
			t.Fatal(err)
		}
	}
	// Model installation normally precedes daemon startup. Drop the negative
	// inventory cached by the earlier requests to exercise that startup state.
	// TestMain hides the host's weights; this hardware run plans against the disposable trust store.
	rolePlanFor = func(ctx context.Context, store *datafactory.Store) []datafactory.LocalRoleBackend {
		return store.InstalledRolePlan(ctx, toAdvisorHardware(bundle.DetectHardware(ctx)))
	}
	rt.rolePlans.mu.Lock()
	rt.rolePlans.plan = nil
	rt.rolePlans.mu.Unlock()
	// Scans run on the resident MLX server, which the fixture daemon starts on demand only with an AI lifetime.
	rt.aiLifetime = t.Context()
	visionModel := checkEngines(true)
	for i, s := range samples {
		png, image := load(s)
		body := scan(owner, image, "", 200)
		var result struct {
			Provider, Model, Engine string
			Text                    string `json:"raw_text"`
			Hash                    string `json:"raster_sha256"`
			Fields                  struct {
				Total *int64 `json:"totalSatang"`
			}
		}
		if err := json.Unmarshal(body, &result); err != nil {
			t.Fatal(err)
		}
		if result.Provider != "mlx" || result.Engine != "vision" || result.Model != visionModel || result.Hash != fmt.Sprintf("%x", sha256.Sum256(png)) {
			t.Fatal("incorrect provider, checkpoint or raster identity")
		}
		other := samples[1-i]
		if !strings.Contains(result.Text, s.thai) || !strings.Contains(result.Text, s.english) || !strings.Contains(result.Text, s.amount) || strings.Contains(result.Text, other.english) || strings.Contains(result.Text, other.amount) || result.Fields.Total == nil || *result.Fields.Total != s.satang {
			t.Errorf("sample %s OCR mismatch: %q, fields %s", s.name, result.Text, body)
		} else {
			t.Logf("sample %s: Thai vendor, English vendor and printed amount matched; totalSatang=%d", s.name, s.satang)
		}
	}
}
