package datafactory

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMLXASRDefaultAndFallbackOrder(t *testing.T) {
	var asr []string
	for _, m := range AppleSiliconMLXCatalog {
		if m.Role == "asr" {
			if len(asr) == 0 && (m.EstSizeGB != 0.03 || m.MinRAMGB != 8 || !strings.Contains(m.Note, "CC BY-SA 4.0") || !strings.Contains(m.Note, "Apache-2.0")) {
				t.Errorf("wrong Paxa metadata: %+v", m)
			}
			asr = append(asr, m.Repo)
		}
	}
	want := []string{
		"paxalabs/paxa-poopeyasr-50m-4bit-mlx",
		"nectec/Pathumma-stt-th-fastconformer-rnnt-large",
		"iapp/OpenThai2.1-ASR-Edge-20261205-MLX",
		"typhoon-ai/typhoon-whisper-turbo",
		"mlx-community/Qwen3-ASR-1.7B-bf16",
	}
	if DefaultMLXASR != want[0] || strings.Join(asr, ",") != strings.Join(want, ",") {
		t.Fatalf("asr order %v, default %s; want %v", asr, DefaultMLXASR, want)
	}
}

func TestMLXTierPlanAppleSilicon(t *testing.T) {
	t.Setenv("OBSERP_AI_MEMORY_TIER", "")
	const heavy = "iapp/OpenThai2.2-Qwen4-35b-a3b-MLX-4bit"
	for _, ram := range []float64{16, 24, 32, 36, 48} {
		plan := MLXTierPlan(ram)
		first := map[string]string{}
		resident := map[string]float64{}
		repos := map[string]bool{}
		for _, m := range plan {
			if first[m.Role] == "" {
				first[m.Role] = m.Repo
			}
			resident[m.Role] = max(resident[m.Role], m.EstSizeGB)
			repos[m.Repo] = true
		}
		if len(plan) == 0 || plan[0].Repo != DefaultMLXChat || first["ocr"] != DefaultMLXOCR ||
			first["embedding"] != "mlx-community/Qwen3-Embedding-4B-4bit-DWQ" ||
			first["rerank"] != "mlx-community/Qwen3-Reranker-0.6B-4bit" || first["asr"] != DefaultMLXASR {
			t.Errorf("%.0f GB primary models: %v", ram, first)
		}
		if repos[heavy] != (ram >= 48) {
			t.Errorf("%.0f GB OpenThai chat availability = %v", ram, repos[heavy])
		}
		if ram == 48 {
			for _, repo := range []string{"lmstudio-community/Qwen3.5-9B-MLX-4bit", "nectec/Pathumma-stt-th-fastconformer-rnnt-large", "iapp/OpenThai2.1-ASR-Edge-20261205-MLX"} {
				if !repos[repo] {
					t.Errorf("48 GB plan lacks %s", repo)
				}
			}
			var total float64
			for _, gb := range resident {
				total += gb
			}
			if total > 38 {
				t.Errorf("48 GB plan keeps %.2f GB resident, over the 38 GB budget", total)
			}
		}
	}
	t.Setenv("OBSERP_AI_MEMORY_TIER", "low")
	for _, m := range MLXTierPlan(48) {
		if m.Repo == heavy {
			t.Fatal("low memory tier includes the 35B")
		}
	}
	if len(MLXTierPlan(4)) != 0 {
		t.Fatal("a 4 GB host gets no resident MLX models")
	}

	fallback := curatedFallbackModels(HardwareSummary{OS: "darwin", Arch: "arm64", RAMGB: 48})
	if fallback[0].RepoID != DefaultMLXChat || fallback[1].RepoID != DefaultMLXOCR || fallback[2].PipelineTag != "embedding" {
		t.Fatalf("advisor fallback should lead with the MLX plan: %+v", fallback[:3])
	}
}

func TestDiscoverAndLinkCachedMLXSnapshot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hub cache symlinks")
	}
	home := makePrivateTestDir(t)
	t.Setenv("HOME", home)
	t.Setenv("HF_HOME", "")
	t.Setenv("HF_HUB_CACHE", "")
	hub := filepath.Join(home, ".cache", "huggingface", "hub")

	// Hub layout: snapshots/<rev>/<file> are relative symlinks into blobs/.
	writeHubRepo := func(repo string, files map[string]string) string {
		dir := filepath.Join(hub, "models--"+strings.ReplaceAll(repo, "/", "--"))
		snap := filepath.Join(dir, "snapshots", "rev1")
		for _, d := range []string{filepath.Join(dir, "blobs"), filepath.Join(dir, "refs"), snap} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		_ = os.WriteFile(filepath.Join(dir, "refs", "main"), []byte("rev1\n"), 0o600)
		for name, body := range files {
			blob := filepath.Join(dir, "blobs", "sha-"+name)
			if err := os.WriteFile(blob, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join("..", "..", "blobs", "sha-"+name), filepath.Join(snap, name)); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	repoDir := writeHubRepo("mlx-community/Tiny-4bit", map[string]string{"config.json": `{"model_type":"qwen3"}`, "model.safetensors": "weights"})
	writeHubRepo("Qwen/Qwen3.5-9B", map[string]string{"config.json": "{}", "model.safetensors": "weights"})
	writeHubRepo("mlx-community/Partial-4bit", map[string]string{"config.json": "{}"})
	lms := filepath.Join(home, ".lmstudio", "models", "lmstudio-community", "Tiny-MLX-4bit")
	_ = os.MkdirAll(lms, 0o700)
	_ = os.WriteFile(filepath.Join(lms, "model.safetensors"), []byte("w"), 0o600)

	found, err := DiscoverLocalMLXModels()
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || found[0].Repo != "mlx-community/Tiny-4bit" || !found[0].Snapshot || found[1].Source != "lmstudio" {
		t.Fatalf("discovered %+v", found)
	}

	store := NewStore(filepath.Join(home, ".data-factory"))
	defer func() { _ = store.Close() }()
	target, err := store.LinkMLXSnapshot(found[0])
	if err != nil {
		t.Fatal(err)
	}
	if again, err := store.LinkMLXSnapshot(found[0]); err != nil || again != target {
		t.Fatalf("relink must be idempotent: %q %v", again, err)
	}
	linked, err := os.Lstat(filepath.Join(target, "model.safetensors"))
	blob, _ := os.Stat(filepath.Join(repoDir, "blobs", "sha-model.safetensors"))
	if err != nil || !linked.Mode().IsRegular() || !os.SameFile(linked, blob) {
		t.Fatalf("weights must be a hardlink to the cached blob, not a copy or symlink: %v", err)
	}
	if _, err := store.TrustMLXModelDir(target); err != nil {
		t.Fatalf("linked snapshot should pass the trust validator: %v", err)
	}
	if _, err := store.TrustMLXModelDir(found[0].Dir); err == nil {
		t.Fatal("raw symlinked hub snapshot must still be refused")
	}
	if _, err := store.LinkMLXSnapshot(LocalMLXModel{Repo: "../escape", Dir: found[0].Dir}); err == nil {
		t.Fatal("repo names that are not clean path segments must be refused")
	}
}
