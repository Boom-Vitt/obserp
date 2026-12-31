package bundle

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestPullAllowedByOS(t *testing.T) {
	if PullAllowed("x/flux2-klein:4b", "linux", "amd64") || PullAllowed("phonon", "linux", "amd64") {
		t.Fatal("image and speech must not install on linux")
	}
	if PullAllowed("x/flux2-klein:4b", "darwin", "amd64") != true {
		t.Fatal("image generation is a macOS model")
	}
	if PullAllowed("phonon", "darwin", "amd64") {
		t.Fatal("speech is Apple Silicon only")
	}
	if !PullAllowed("phonon", "darwin", "arm64") {
		t.Fatal("speech must install on darwin/arm64")
	}
	if PullAllowed("llama3", "linux", "amd64") || PullAllowed("../qwen2.5:3b", "linux", "amd64") || PullAllowed("qwen2.5:3b\n", "linux", "amd64") {
		t.Fatal("names outside the catalog must be refused")
	}
}

func TestCatalogNewEntriesAndStatusRules(t *testing.T) {
	ids := CatalogIDs()
	wantIDs := []string{
		"gemma4:e2b",
		"mimo-v2.6",
		"gpt-oss:20b",
		"devstral-small-2",
		"suraponocr/typhoon-ocr2-0.8b:latest",
		"scb10x/typhoon-ocr-3b",
		"hf.co/mradermacher/typhoon-ocr2-2b-gguf:q4_k_m",
	}
	for _, id := range wantIDs {
		if !slices.Contains(ids, id) || !KnownModel(id) {
			t.Fatalf("missing catalog entry %s", id)
		}
		for _, osName := range []string{"darwin", "linux", "windows"} {
			if !PullAllowed(id, osName, "arm64") || !PullAllowed(id, osName, "amd64") {
				t.Fatalf("%s not allowed on %s", id, osName)
			}
		}
	}
	for _, id := range []string{"scb10x/typhoon-ocr-3b", "hf.co/mradermacher/typhoon-ocr2-2b-gguf:q4_k_m", "gpt-oss:20b"} {
		if !RequiresModelOptIn(id) {
			t.Fatalf("%s must require opt-in", id)
		}
	}
	for _, id := range []string{"gemma4:e2b", "mimo-v2.6", "devstral-small-2", "suraponocr/typhoon-ocr2-0.8b:latest"} {
		if RequiresModelOptIn(id) {
			t.Fatalf("%s should not require opt-in", id)
		}
	}

	var raw struct {
		Models []struct {
			ID              string        `json:"id"`
			Status          string        `json:"status"`
			EstRuntimeMemGB float64       `json:"estRuntimeMemGB"`
			MeasuredRuns    []MeasuredRun `json:"measuredRuns"`
		} `json:"models"`
	}
	if err := json.Unmarshal(ModelCatalogJSON(), &raw); err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]int, len(raw.Models))
	for i, m := range raw.Models {
		byID[m.ID] = i
		if m.Status != "provisional" {
			t.Fatalf("model %s status=%q, want provisional", m.ID, m.Status)
		}
	}
	for _, id := range []string{"gemma4:e2b", "mimo-v2.6", "gpt-oss:20b", "devstral-small-2", "scb10x/typhoon-ocr-3b", "hf.co/mradermacher/typhoon-ocr2-2b-gguf:q4_k_m"} {
		if idx, ok := byID[id]; !ok || len(raw.Models[idx].MeasuredRuns) != 0 {
			t.Fatalf("unmeasured model %s must have no measuredRuns", id)
		}
	}
	if raw.Models[byID["qwen3.5:4b"]].EstRuntimeMemGB != 4.5 ||
		raw.Models[byID["qwen3.5:9b-q4_k_m"]].EstRuntimeMemGB != 7.0 ||
		raw.Models[byID["hf.co/mradermacher/typhoon-ocr2-2b-gguf:q4_k_m"]].EstRuntimeMemGB != 3.0 ||
		raw.Models[byID["suraponocr/typhoon-ocr2-0.8b:latest"]].EstRuntimeMemGB != 1.8 {
		t.Fatal("expected updated realistic estRuntimeMemGB entries")
	}
}
