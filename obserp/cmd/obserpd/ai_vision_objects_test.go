package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
)

func setupMLXVisionDaemon(t *testing.T, handler http.HandlerFunc) (*daemonRuntime, *httptest.Server, *http.Client, *http.Cookie) {
	t.Helper()
	mlxSrv := httptest.NewServer(handler)
	t.Cleanup(mlxSrv.Close)

	modelDir := t.TempDir()
	// VisionReady checks for a vision_config in config.json + processor config.
	if err := os.WriteFile(filepath.Join(modelDir, "config.json"), []byte(`{"vision_config":{"model_type":"qwen2_vl"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modelDir, "preprocessor_config.json"), []byte(`{"image_processor_type":"Qwen2VLImageProcessor"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	env := testEnv()
	env.AIProvider = ""
	env.AIBaseURL = ""
	env.MLXHost = ""

	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir()})
	rt.aiAutoDisabled = true
	modelID := "mlx-community/Qwen3.8-27B-4bit"
	rt.rolePlans.mu.Lock()
	running := rt.rolePlans.running
	rt.rolePlans.mu.Unlock()
	if running != nil {
		<-running
	}
	rt.rolePlans.mu.Lock()
	rt.rolePlans.plan = []datafactory.LocalRoleBackend{
		{Role: "chat", Backend: "mlx", Model: modelID, Path: modelDir, Reason: "mlx_model_loaded"},
		{Role: "vision", Backend: "mlx", Model: modelID, Path: modelDir, Reason: "mlx_model_loaded"},
	}
	rt.rolePlans.at = time.Now()
	rt.rolePlans.mu.Unlock()
	rt.aiMu.Lock() // The background KB indexer can already be reading the managed runtime.
	rt.aiManaged = &managedAIRuntime{
		Provider:  "mlx",
		ModelID:   modelID,
		Origin:    mlxSrv.URL,
		automatic: true,
	}
	rt.aiMu.Unlock()

	client := &http.Client{Timeout: 20 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	return rt, ts, client, cookie
}

func TestVisionIdentifyAuthRequired(t *testing.T) {
	t.Parallel()
	_, ts := startBoundTestDaemon(t, daemonConfig{})
	client := &http.Client{Timeout: 5 * time.Second}
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/vision/identify", map[string]any{
		"image_base64": makeValidPNGDataURL(32, 32),
	}, nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("unauthenticated POST /api/v2/ai/vision/identify = %d %s, want 401", res.StatusCode, body)
	}
}

func TestVisionIdentifyValidImageReturnsStructuredObjects(t *testing.T) {
	t.Parallel()
	var seenPrompt atomic.Value
	var callCount atomic.Int32
	_, ts, client, cookie := setupMLXVisionDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "mlx-community/Qwen3.8-27B-4bit")
		case "/v1/chat/completions":
			n := callCount.Add(1)
			raw, _ := io.ReadAll(r.Body)
			seenPrompt.Store(string(raw))
			if n == 1 {
				// Return fenced JSON to verify fence stripping and normalization.
				reply := "```json\n" + `{
					"summary": "พบอุปกรณ์สำนักงาน 2 รายการบนโต๊ะทำงาน",
					"summary_th": "พบอุปกรณ์สำนักงาน 2 รายการบนโต๊ะทำงาน",
					"summary_en": "Two office equipment items detected on a desk.",
					"scene_type": "office_desk",
					"objects": [
						{"label": "Laptop", "category": "electronics", "count": 1, "confidence": 0.96, "notes": "Silver aluminum laptop, open", "attributes": ["silver", "open"]},
						{"name": "Cardboard Box", "category": "packaging", "count": 3, "confidence": 1.4, "notes": "Stacked shipping cartons"}
					]
				}` + "\n```"
				writeOpenAIReply(w, false, reply)
				return
			}
			writeOpenAIReply(w, false, `{
				"summary": "พบชั้นวางสินค้าในคลัง",
				"summary_th": "พบชั้นวางสินค้าในคลัง",
				"summary_en": "Warehouse storage shelves detected.",
				"scene_type": "warehouse",
				"objects": [
					{"label": "Storage Pallet", "category": "logistics", "count": 2, "confidence": 0.88, "notes": "Wooden pallets"}
				]
			}`)
		default:
			http.NotFound(w, r)
		}
	})

	// 1. JSON base64 request with optional prompt & context.
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/vision/identify", map[string]any{
		"image_base64": makeValidPNGDataURL(32, 32),
		"filename":     "desk-photo.png",
		"prompt":       "Count office gear and shipping boxes",
		"context":      "Quarterly inventory check",
	}, cookie)
	body := readAllClose(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("JSON identify = %d %s", res.StatusCode, body)
	}
	var out struct {
		Summary   string `json:"summary"`
		SummaryTH string `json:"summary_th"`
		SummaryEN string `json:"summary_en"`
		SceneType string `json:"scene_type"`
		Model     string `json:"model"`
		ElapsedMS int64  `json:"elapsed_ms"`
		Filename  string `json:"filename"`
		Objects   []struct {
			Label      string   `json:"label"`
			Category   string   `json:"category"`
			Count      int      `json:"count"`
			Confidence float64  `json:"confidence"`
			Notes      string   `json:"notes"`
			Attributes []string `json:"attributes"`
		} `json:"objects"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode JSON response: %v (%s)", err, body)
	}
	if out.Summary == "" || out.SummaryTH == "" || out.SummaryEN == "" || out.SceneType != "office_desk" {
		t.Fatalf("unexpected summaries/scene: %+v", out)
	}
	if out.Model == "" || out.ElapsedMS < 0 || out.Filename != "desk-photo.png" {
		t.Fatalf("unexpected metadata: %+v", out)
	}
	if len(out.Objects) != 2 {
		t.Fatalf("got %d objects, want 2: %+v", len(out.Objects), out.Objects)
	}
	if out.Objects[0].Label != "Laptop" || out.Objects[0].Category != "electronics" || out.Objects[0].Count != 1 || out.Objects[0].Confidence != 0.96 {
		t.Fatalf("unexpected first object: %+v", out.Objects[0])
	}
	// Second object used "name" alias and out-of-range confidence (clamped to 1.0).
	if out.Objects[1].Label != "Cardboard Box" || out.Objects[1].Count != 3 || out.Objects[1].Confidence != 1.0 {
		t.Fatalf("unexpected second object normalization: %+v", out.Objects[1])
	}
	reqStr, _ := seenPrompt.Load().(string)
	if !strings.Contains(reqStr, "Count office gear") || !strings.Contains(reqStr, "Quarterly inventory check") {
		t.Fatalf("prompt/context not forwarded to vision model: %s", reqStr)
	}

	// 2. Multipart file upload request.
	pngBytes, err := base64.StdEncoding.DecodeString(stripBase64DataURL(makeValidPNGDataURL(24, 24)))
	if err != nil {
		t.Fatal(err)
	}
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, err := mw.CreateFormFile("image", "warehouse.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(pngBytes)
	_ = mw.WriteField("prompt", "Check pallets")
	_ = mw.Close()

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/vision/identify", &mpBuf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Origin", ts.URL)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(cookie)
	mpRes, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	mpBody := readAllClose(t, mpRes)
	if mpRes.StatusCode != http.StatusOK || !strings.Contains(string(mpBody), "Storage Pallet") {
		t.Fatalf("multipart identify = %d %s", mpRes.StatusCode, mpBody)
	}
}

func TestVisionIdentifyInvalidAndNonImageReturns400(t *testing.T) {
	t.Parallel()
	_, ts, client, cookie := setupMLXVisionDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			t.Errorf("vision model should not be called for invalid image: %s", r.URL.Path)
			http.Error(w, "unexpected", http.StatusInternalServerError)
			return
		}
		writeOpenAIModels(w, "mlx-community/Qwen3.8-27B-4bit")
	})

	cases := []struct {
		name    string
		payload map[string]any
		wantErr string
	}{
		{"missing image", map[string]any{"prompt": "hello"}, "image_required"},
		{"bad base64", map[string]any{"image_base64": "%%%not-base64%%%"}, "invalid_base64_image"},
		{"non-image text bytes", map[string]any{"image_base64": base64.StdEncoding.EncodeToString([]byte("just plain text"))}, "invalid_raster"},
		{"pdf bytes rejected", map[string]any{"image_base64": base64.StdEncoding.EncodeToString([]byte("%PDF-1.7\n1 0 obj\n"))}, "invalid_raster"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/vision/identify", tc.payload, cookie)
			body := string(readAllClose(t, res))
			if res.StatusCode != http.StatusBadRequest || !strings.Contains(body, tc.wantErr) {
				t.Fatalf("%s = %d %s, want 400 %s", tc.name, res.StatusCode, body, tc.wantErr)
			}
		})
	}
}

func TestVisionIdentifyPHIBlockedFailClosed(t *testing.T) {
	t.Parallel()
	var modelCalls atomic.Int32
	_, ts, client, cookie := setupMLXVisionDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			modelCalls.Add(1)
			// Simulate model outputting a patient identifier in notes/summary.
			writeOpenAIReply(w, false, `{
				"summary": "พบเอกสารผู้ป่วย นายสมชาย ใจดี HN 65-12345",
				"summary_th": "พบเอกสารผู้ป่วย นายสมชาย ใจดี HN 65-12345",
				"summary_en": "Patient record HN 65-12345",
				"scene_type": "document",
				"objects": [{"label": "Patient Chart", "category": "document", "count": 1, "confidence": 0.9, "notes": "HN 65-12345"}]
			}`)
			return
		}
		writeOpenAIModels(w, "mlx-community/Qwen3.8-27B-4bit")
	})

	// 1. PHI in filename is blocked before calling the model.
	res1 := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/vision/identify", map[string]any{
		"image_base64": makeValidPNGDataURL(32, 32),
		"filename":     "HN 651187 photo.png",
	}, cookie)
	body1 := string(readAllClose(t, res1))
	if res1.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body1, "patient_data_blocked") || strings.Contains(body1, "651187") {
		t.Fatalf("PHI filename = %d %s", res1.StatusCode, body1)
	}

	// 2. PHI in prompt is blocked before calling the model.
	res2 := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/vision/identify", map[string]any{
		"image_base64": makeValidPNGDataURL(32, 32),
		"prompt":       "ตรวจผู้ป่วย 1101700230708 HN 66-99887",
	}, cookie)
	body2 := string(readAllClose(t, res2))
	if res2.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body2, "patient_data_blocked") || strings.Contains(body2, "1101700230708") {
		t.Fatalf("PHI prompt = %d %s", res2.StatusCode, body2)
	}
	if modelCalls.Load() != 0 {
		t.Fatalf("model was called %d times on PHI inputs, want 0", modelCalls.Load())
	}

	// 3. PHI returned by model is blocked fail-closed and never echoed.
	res3 := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/vision/identify", map[string]any{
		"image_base64": makeValidPNGDataURL(32, 32),
		"filename":     "desk.png",
	}, cookie)
	body3 := string(readAllClose(t, res3))
	if res3.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body3, "patient_data_blocked") || strings.Contains(body3, "65-12345") || strings.Contains(body3, "สมชาย") {
		t.Fatalf("PHI output = %d %s", res3.StatusCode, body3)
	}
}

func TestVisionIdentifyUnavailableAndBadJSONFailClosed(t *testing.T) {
	t.Parallel()
	// 1. No vision backend available -> fail-closed 503.
	env := testEnv()
	emptyMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer emptyMock.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = emptyMock.URL

	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir()})
	client := &http.Client{Timeout: 10 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)

	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/vision/identify", map[string]any{
		"image_base64": makeValidPNGDataURL(32, 32),
	}, cookie)
	body := string(readAllClose(t, res))
	if res.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, "vision_engine_unavailable") {
		t.Fatalf("unavailable vision = %d %s, want 503 vision_engine_unavailable", res.StatusCode, body)
	}

	// 2. Cloud model refused -> 403.
	resCloud := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/vision/identify", map[string]any{
		"image_base64": makeValidPNGDataURL(32, 32),
		"model":        "cloud-vision-pro",
	}, cookie)
	bodyCloud := string(readAllClose(t, resCloud))
	if resCloud.StatusCode != http.StatusForbidden || !strings.Contains(bodyCloud, "cloud_model_refused") {
		t.Fatalf("cloud model = %d %s, want 403 cloud_model_refused", resCloud.StatusCode, bodyCloud)
	}

	// 3. Unparseable model output -> fail-closed 502.
	_, ts2, client2, cookie2 := setupMLXVisionDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			writeOpenAIReply(w, false, "Sorry, I cannot output JSON right now.")
			return
		}
		writeOpenAIModels(w, "mlx-community/Qwen3.8-27B-4bit")
	})
	resBad := doSameOriginReq(t, client2, http.MethodPost, ts2.URL, "/api/v2/ai/vision/identify", map[string]any{
		"image_base64": makeValidPNGDataURL(32, 32),
	}, cookie2)
	bodyBad := string(readAllClose(t, resBad))
	if resBad.StatusCode != http.StatusBadGateway || !strings.Contains(bodyBad, "vision_invalid_response") {
		t.Fatalf("bad JSON output = %d %s, want 502 vision_invalid_response", resBad.StatusCode, bodyBad)
	}
}
